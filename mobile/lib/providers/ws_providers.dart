import 'package:flutter_riverpod/legacy.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../models/race_state.dart';
import '../models/racer.dart';
import '../models/standing.dart';
import '../models/ws_envelope.dart';
import '../services/ws_client.dart';
import 'session_providers.dart';

class LiveState {
  final List<Racer> racers;
  final List<Standing> standings;
  final RaceState? raceState;
  final String? flag;
  final int lastSeq;
  final WsStatus connection;
  const LiveState({
    this.racers = const [],
    this.standings = const [],
    this.raceState,
    this.flag,
    this.lastSeq = 0,
    this.connection = WsStatus.offline,
  });

  LiveState copyWith({
    List<Racer>? racers,
    List<Standing>? standings,
    RaceState? raceState,
    String? flag,
    int? lastSeq,
    WsStatus? connection,
  }) => LiveState(
    racers: racers ?? this.racers,
    standings: standings ?? this.standings,
    raceState: raceState ?? this.raceState,
    flag: flag ?? this.flag,
    lastSeq: lastSeq ?? this.lastSeq,
    connection: connection ?? this.connection,
  );
}

class LiveNotifier extends StateNotifier<LiveState> {
  LiveNotifier() : super(const LiveState());

  void setConnection(WsStatus status) {
    // Provider teardown can dispose this notifier before WsConnection closes
    // its client, whose status callback still fires on disconnect.
    if (!mounted) return;
    if (state.connection == status) return;
    state = state.copyWith(connection: status);
  }

  /// Clears all race data and drops the connection indicator, so state from a
  /// previous session never leaks into the next one.
  void reset() {
    state = const LiveState();
  }

  void apply(WsEnvelope env) {
    if (WsEnvelope.hasGap(state.lastSeq, env.seq) && env.seq != 0) {
      // gap handled by WsClient resync; just note
    }
    final seq = env.seq != 0 ? env.seq : state.lastSeq;
    switch (env.type) {
      case 'racers':
        if (env.payload is List) {
          final list = (env.payload as List)
              .map((e) => Racer.fromJson(e as Map<String, dynamic>))
              .toList();
          state = state.copyWith(racers: list, lastSeq: seq);
        }
        break;
      case 'standings':
        if (env.payload is List) {
          final list = (env.payload as List)
              .map((e) => Standing.fromJson(e as Map<String, dynamic>))
              .toList();
          state = state.copyWith(standings: list, lastSeq: seq);
        }
        break;
      case 'race_state':
        if (env.payload is Map<String, dynamic>) {
          state = state.copyWith(
            raceState: RaceState.fromJson(env.payload as Map<String, dynamic>),
            lastSeq: seq,
          );
        }
        break;
      case 'flag':
        final flag = env.payload is Map
            ? (env.payload as Map)['flag']
            : env.payload;
        state = state.copyWith(flag: flag?.toString(), lastSeq: seq);
        break;
      case 'hello':
      case 'resync':
        if (env.payload is Map<String, dynamic>) {
          final snap = env.payload as Map<String, dynamic>;
          _applySnapshot(snap, seq);
        }
        break;
      default:
        if (env.topic == 'racers' && env.payload is List) {
          final list = (env.payload as List)
              .map((e) => Racer.fromJson(e as Map<String, dynamic>))
              .toList();
          state = state.copyWith(racers: list, lastSeq: seq);
        } else if (env.topic == 'standings' && env.payload is List) {
          final list = (env.payload as List)
              .map((e) => Standing.fromJson(e as Map<String, dynamic>))
              .toList();
          state = state.copyWith(standings: list, lastSeq: seq);
        } else if (env.topic == 'race_state' &&
            env.payload is Map<String, dynamic>) {
          state = state.copyWith(
            raceState: RaceState.fromJson(env.payload as Map<String, dynamic>),
            lastSeq: seq,
          );
        }
    }
  }

  void _applySnapshot(Map<String, dynamic> snap, int seq) {
    List<Racer>? racers;
    List<Standing>? standings;
    RaceState? rs;
    if (snap['racers'] is List) {
      racers = (snap['racers'] as List)
          .map((e) => Racer.fromJson(e as Map<String, dynamic>))
          .toList();
    }
    if (snap['standings'] is List) {
      standings = (snap['standings'] as List)
          .map((e) => Standing.fromJson(e as Map<String, dynamic>))
          .toList();
    }
    if (snap['race_state'] is Map<String, dynamic>) {
      rs = RaceState.fromJson(snap['race_state'] as Map<String, dynamic>);
    }
    state = state.copyWith(
      racers: racers,
      standings: standings,
      raceState: rs,
      lastSeq: seq,
    );
  }
}

final liveProvider = StateNotifierProvider<LiveNotifier, LiveState>(
  (ref) => LiveNotifier(),
);

/// Owns the single WebSocket connection for the signed-in session. It lives
/// in a provider so navigating away from the HUD keeps live data flowing and
/// returning to the HUD does not reconnect cold.
class WsConnection {
  WsConnection(this._ref);

  final Ref _ref;
  WsClient? _client;
  bool _started = false;

  void ensureStarted() {
    if (_started) return;
    final store = _ref.read(sessionStoreProvider);
    final hasBase = store.baseUrl != null && store.baseUrl!.isNotEmpty;
    final authed = store.isRaceDirector || store.isPlayer;
    if (!hasBase || !authed) {
      _ref.read(liveProvider.notifier).setConnection(WsStatus.offline);
      return;
    }
    _started = true;
    final notifier = _ref.read(liveProvider.notifier);
    final client = WsClient(
      store: store,
      topics: const ['racers', 'standings', 'race_state', 'flags'],
      onMessage: notifier.apply,
      onStatus: notifier.setConnection,
    );
    _client = client;
    client.connect();
  }

  /// Closes the socket. Callers that end a session also reset [liveProvider]
  /// so stale race data and the connection indicator are cleared together.
  void disconnect() {
    _client?.dispose();
    _client = null;
    _started = false;
  }
}

final wsConnectionProvider = Provider<WsConnection>((ref) {
  final connection = WsConnection(ref);
  ref.onDispose(connection.disconnect);
  return connection;
});
