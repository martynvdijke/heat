import 'dart:async';

import 'package:firebase_messaging/firebase_messaging.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:heat/services/api_client.dart';
import 'package:heat/services/session_store.dart';
import 'package:heat/src/notifications/push_config.dart';
import 'package:heat/src/notifications/push_service.dart';
import 'package:shared_preferences/shared_preferences.dart';

const _usableConfig = PushConfig(
  enabled: true,
  apiKey: 'key',
  appId: 'app',
  messagingSenderId: 'sender',
  projectId: 'project',
);

class _FakeApi extends ApiClient {
  _FakeApi(SessionStore store, {this.config = _usableConfig})
    : super(store: store);

  final PushConfig? config;
  int configCalls = 0;
  final List<String> registered = [];
  final List<String> unregistered = [];

  @override
  Future<PushConfig> fetchPushConfig() async {
    configCalls++;
    final value = config;
    if (value == null) throw Exception('unreachable');
    return value;
  }

  @override
  Future<void> registerPushDevice({
    required String token,
    required String platform,
    required String deviceName,
    required String appVersion,
  }) async {
    registered.add(token);
  }

  @override
  Future<void> unregisterPushDevice(String token) async {
    unregistered.add(token);
  }
}

class _FakeMessaging implements PushMessaging {
  _FakeMessaging({this.permission = AuthorizationStatus.authorized});

  AuthorizationStatus permission;
  String? tokenValue = 'token-1';
  bool startResult = true;
  Completer<void>? startGate;

  bool _ready = false;
  int startCalls = 0;
  int permissionCalls = 0;
  int getTokenCalls = 0;
  int deleteTokenCalls = 0;

  @override
  bool get ready => _ready;

  @override
  Future<bool> start(PushConfig config) async {
    startCalls++;
    if (startGate != null) await startGate!.future;
    if (!startResult) return false;
    _ready = true;
    return true;
  }

  @override
  Stream<RemoteMessage> get onMessage => const Stream.empty();

  @override
  Stream<RemoteMessage> get onMessageOpenedApp => const Stream.empty();

  @override
  Stream<String> get onTokenRefresh => const Stream.empty();

  @override
  Future<AuthorizationStatus> requestPermission() async {
    permissionCalls++;
    return permission;
  }

  @override
  Future<String?> getToken() async {
    getTokenCalls++;
    return _ready ? tokenValue : null;
  }

  @override
  Future<void> deleteToken() async {
    deleteTokenCalls++;
  }
}

Future<
  ({
    SessionStore store,
    _FakeApi api,
    _FakeMessaging messaging,
    PushService service,
  })
>
_build({
  Map<String, Object> prefs = const {},
  PushConfig? config = _usableConfig,
  _FakeMessaging? messaging,
}) async {
  SharedPreferences.setMockInitialValues(prefs);
  final shared = await SharedPreferences.getInstance();
  final store = SessionStore(shared);
  final api = _FakeApi(store, config: config);
  final fakeMessaging = messaging ?? _FakeMessaging();
  final service = PushService(api, messaging: fakeMessaging);
  return (store: store, api: api, messaging: fakeMessaging, service: service);
}

void main() {
  test(
    'never-chosen device auto-enables once, registers and persists true',
    () async {
      final f = await _build();
      expect(await f.service.storedChoice(), isNull);

      expect(await f.service.ensureEnabled(), isTrue);

      expect(f.messaging.startCalls, 1);
      expect(f.messaging.permissionCalls, 1);
      expect(f.api.registered, ['token-1']);
      final prefs = await SharedPreferences.getInstance();
      expect(prefs.getBool(notificationsEnabledKey), isTrue);
      f.service.dispose();
    },
  );

  test(
    'explicit opt-out stays off without prompting or fetching config',
    () async {
      final f = await _build(prefs: {notificationsEnabledKey: false});
      expect(await f.service.storedChoice(), isFalse);

      expect(await f.service.ensureEnabled(), isFalse);
      // A second call stays off too.
      expect(await f.service.ensureEnabled(), isFalse);

      expect(f.api.configCalls, 0);
      expect(f.messaging.startCalls, 0);
      expect(f.messaging.permissionCalls, 0);
      expect(f.messaging.getTokenCalls, 0);
      expect(f.api.registered, isEmpty);
      final prefs = await SharedPreferences.getInstance();
      expect(prefs.getBool(notificationsEnabledKey), isFalse);
      f.service.dispose();
    },
  );

  test(
    'previously enabled device prepares and registers without prompting',
    () async {
      final f = await _build(prefs: {notificationsEnabledKey: true});
      expect(await f.service.storedChoice(), isTrue);

      expect(await f.service.ensureEnabled(), isTrue);

      expect(f.api.configCalls, 1);
      expect(f.messaging.startCalls, 1);
      expect(f.messaging.permissionCalls, 0);
      expect(f.api.registered, ['token-1']);
      final prefs = await SharedPreferences.getInstance();
      expect(prefs.getBool(notificationsEnabledKey), isTrue);
      f.service.dispose();
    },
  );

  test(
    'denied permission persists false opt-out and does not register',
    () async {
      final messaging = _FakeMessaging(permission: AuthorizationStatus.denied);
      final f = await _build(messaging: messaging);

      expect(await f.service.ensureEnabled(), isFalse);

      expect(messaging.permissionCalls, 1);
      expect(messaging.getTokenCalls, 0);
      expect(f.api.registered, isEmpty);
      final prefs = await SharedPreferences.getInstance();
      expect(prefs.getBool(notificationsEnabledKey), isFalse);
      expect(await f.service.storedChoice(), isFalse);

      // The recorded opt-out prevents another automatic prompt.
      expect(await f.service.ensureEnabled(), isFalse);
      expect(messaging.permissionCalls, 1);
      f.service.dispose();
    },
  );

  test('concurrent ensureEnabled calls share one attempt', () async {
    final messaging = _FakeMessaging();
    messaging.startGate = Completer<void>();
    final f = await _build(messaging: messaging);

    final first = f.service.ensureEnabled();
    final second = f.service.ensureEnabled();
    messaging.startGate!.complete();
    final results = await Future.wait([first, second]);

    expect(results, [isTrue, isTrue]);
    expect(messaging.startCalls, 1);
    expect(messaging.permissionCalls, 1);
    expect(f.api.registered, ['token-1']);
    f.service.dispose();
  });

  test(
    'unavailable config leaves the choice unset and does not prompt',
    () async {
      final f = await _build(config: null);

      expect(await f.service.ensureEnabled(), isFalse);
      expect(f.messaging.permissionCalls, 0);
      expect(await f.service.storedChoice(), isNull);
      f.service.dispose();
    },
  );

  test(
    'unregisterForSignOut removes device without writing an opt-out',
    () async {
      final f = await _build(prefs: {notificationsEnabledKey: true});
      expect(await f.service.prepare(), isTrue);
      f.api.registered.clear();

      await f.service.unregisterForSignOut();

      expect(f.api.unregistered, ['token-1']);
      expect(f.messaging.deleteTokenCalls, 1);
      final prefs = await SharedPreferences.getInstance();
      expect(prefs.getBool(notificationsEnabledKey), isTrue);
      f.service.dispose();
    },
  );

  test('disable unregisters device and records an explicit opt-out', () async {
    final f = await _build(prefs: {notificationsEnabledKey: true});
    expect(await f.service.prepare(), isTrue);

    await f.service.disable();

    expect(f.api.unregistered, ['token-1']);
    expect(f.messaging.deleteTokenCalls, 1);
    final prefs = await SharedPreferences.getInstance();
    expect(prefs.getBool(notificationsEnabledKey), isFalse);
    expect(await f.service.ensureEnabled(), isFalse);
    f.service.dispose();
  });
}
