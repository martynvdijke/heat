import 'dart:async';
import 'dart:convert';
import 'dart:math';
import 'package:web_socket_channel/web_socket_channel.dart';
import '../models/ws_envelope.dart';
import 'session_store.dart';

/// Connection state of the shared live timing socket.
enum WsStatus { connecting, connected, reconnecting, offline }

class WsClient {
  final SessionStore store;
  final List<String> topics;
  final void Function(WsEnvelope) onMessage;
  final void Function(WsStatus)? onStatus;

  WebSocketChannel? _channel;
  StreamSubscription? _sub;
  Timer? _reconnectTimer;
  int _attempt = 0;
  int _lastSeq = 0;
  bool _closed = false;
  WsStatus _status = WsStatus.offline;

  WsClient({
    required this.store,
    required this.topics,
    required this.onMessage,
    this.onStatus,
  });

  int get lastSeq => _lastSeq;
  WsStatus get status => _status;

  void _setStatus(WsStatus status) {
    if (_status == status) return;
    _status = status;
    onStatus?.call(status);
  }

  void connect() {
    _closed = false;
    _setStatus(WsStatus.connecting);
    _doConnect();
  }

  void _doConnect() {
    if (_closed) return;
    final rawBase = store.baseUrl;
    if (rawBase == null || rawBase.isEmpty) {
      _setStatus(WsStatus.offline);
      return;
    }
    final url = store.wsUrl();
    final token = store.playerToken;
    final protocols = token != null && token.isNotEmpty
        ? ['heat', 'heat.token.$token']
        : ['heat'];
    try {
      final channel = WebSocketChannel.connect(Uri.parse(url), protocols: protocols);
      _channel = channel;
      _sub?.cancel();
      _sub = channel.stream.listen(
        (data) {
          _attempt = 0;
          _setStatus(WsStatus.connected);
          final raw = data is String ? data : data.toString();
          try {
            final j = jsonDecode(raw) as Map<String, dynamic>;
            final env = WsEnvelope.fromJson(j);
            if (env.seq != 0) {
              if (WsEnvelope.hasGap(_lastSeq, env.seq)) {
                channel.sink.add(jsonEncode({'type': 'resync', 'topics': topics}));
              }
              _lastSeq = mathMax(_lastSeq, env.seq);
            }
            onMessage(env);
          } catch (_) {}
        },
        onError: (_) => _scheduleReconnect(),
        onDone: () => _scheduleReconnect(),
      );
      // Subscribe once the socket is open; web_socket_channel queues sends,
      // but waiting for ready lets us report Connected accurately.
      unawaited(
        channel.ready.then((_) {
          if (_closed || !identical(_channel, channel)) return;
          _setStatus(WsStatus.connected);
          channel.sink.add(jsonEncode({'type': 'subscribe', 'topics': topics}));
        }).catchError((Object _) {}),
      );
    } catch (_) {
      _scheduleReconnect();
    }
  }

  int mathMax(int a, int b) => a > b ? a : b;

  void _scheduleReconnect() {
    if (_closed) return;
    _sub?.cancel();
    _attempt++;
    // After a few failed attempts report Offline, but keep retrying quietly.
    _setStatus(_attempt >= 3 ? WsStatus.offline : WsStatus.reconnecting);
    const base = 500;
    const cap = 30000;
    final exp = min(cap, (base * pow(2, _attempt)).toInt());
    final jitter = Random().nextInt(exp + 1);
    _reconnectTimer?.cancel();
    _reconnectTimer = Timer(Duration(milliseconds: jitter), _doConnect);
  }

  void dispose() {
    _closed = true;
    _reconnectTimer?.cancel();
    _sub?.cancel();
    _channel?.sink.close();
    _channel = null;
    _setStatus(WsStatus.offline);
  }
}
