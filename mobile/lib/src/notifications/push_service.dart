import 'dart:async';

import 'package:firebase_core/firebase_core.dart';
import 'package:firebase_messaging/firebase_messaging.dart';
import 'package:flutter/foundation.dart';
import 'package:shared_preferences/shared_preferences.dart';

import '../../services/api_client.dart';
import 'push_config.dart';

/// Shared-preferences key for the user's notification choice.
const String notificationsEnabledKey = 'notifications.enabled';

/// The app's version, passed by the Flutter tool from pubspec.yaml.
const String _appVersion = String.fromEnvironment(
  'FLUTTER_BUILD_NAME',
  defaultValue: 'unknown',
);

/// Registered before `runApp`. It only logs: a notification payload is drawn by
/// the system tray, and data messages are handled when the app opens.
@pragma('vm:entry-point')
Future<void> firebaseMessagingBackgroundHandler(RemoteMessage message) async {
  debugPrint('Push message received in the background: ${message.messageId}');
}

/// The Firebase Cloud Messaging operations [PushService] needs, split out so
/// the notification opt-in rules can be tested without a Firebase app.
abstract class PushMessaging {
  /// Whether Firebase has already been started in this process.
  bool get ready;

  /// Starts Firebase with the server-supplied configuration.
  Future<bool> start(PushConfig config);

  /// Messages that arrive while the app is in the foreground.
  Stream<RemoteMessage> get onMessage;

  /// Messages whose notification was tapped while the app was running.
  Stream<RemoteMessage> get onMessageOpenedApp;

  /// Rotated registration tokens.
  Stream<String> get onTokenRefresh;

  /// Asks the operating system for notification permission.
  Future<AuthorizationStatus> requestPermission();

  /// The current registration token, or null when unavailable.
  Future<String?> getToken();

  /// Deletes the local registration token.
  Future<void> deleteToken();
}

class _FirebasePushMessaging implements PushMessaging {
  const _FirebasePushMessaging();

  @override
  bool get ready => Firebase.apps.isNotEmpty;

  @override
  Future<bool> start(PushConfig config) async {
    try {
      await Firebase.initializeApp(
        options: FirebaseOptions(
          apiKey: config.apiKey,
          appId: config.appId,
          messagingSenderId: config.messagingSenderId,
          projectId: config.projectId,
        ),
      );
      return true;
    } on FirebaseException catch (error) {
      // A second call while the first one still runs is harmless.
      if (error.code == 'duplicate-app') return true;
      debugPrint('Firebase could not start: ${error.message ?? error.code}');
      return false;
    } catch (error) {
      debugPrint('Firebase could not start: $error');
      return false;
    }
  }

  @override
  Stream<RemoteMessage> get onMessage => FirebaseMessaging.onMessage;

  @override
  Stream<RemoteMessage> get onMessageOpenedApp =>
      FirebaseMessaging.onMessageOpenedApp;

  @override
  Stream<String> get onTokenRefresh =>
      // ignore: deprecated_member_use
      FirebaseMessaging.instance.onTokenRefresh;

  @override
  Future<AuthorizationStatus> requestPermission() async {
    final settings = await FirebaseMessaging.instance.requestPermission();
    return settings.authorizationStatus;
  }

  @override
  Future<String?> getToken() async {
    // The backend registers FCM registration tokens, which the newer
    // FID-based API does not return.
    // ignore: deprecated_member_use
    return FirebaseMessaging.instance.getToken();
  }

  @override
  Future<void> deleteToken() async {
    // The backend registers FCM registration tokens, which the newer
    // FID-based API does not return.
    // ignore: deprecated_member_use
    await FirebaseMessaging.instance.deleteToken();
  }
}

/// Starts Firebase Cloud Messaging from configuration fetched at runtime, so
/// no google-services.json is needed in the build.
class PushService {
  PushService(this._api, {PushMessaging? messaging})
    : _messaging = messaging ?? const _FirebasePushMessaging();

  final ApiClient _api;
  final PushMessaging _messaging;

  final _foreground = StreamController<RemoteMessage>.broadcast();
  final _opened = StreamController<RemoteMessage>.broadcast();

  StreamSubscription<RemoteMessage>? _foregroundSub;
  StreamSubscription<RemoteMessage>? _openedSub;
  StreamSubscription<String>? _tokenRefreshSub;
  Future<bool>? _starting;
  Future<bool>? _ensuring;

  /// Messages that arrive while the app is in the foreground.
  Stream<RemoteMessage> get foregroundMessages => _foreground.stream;

  /// Messages whose notification was tapped while the app was running.
  Stream<RemoteMessage> get openedMessages => _opened.stream;

  String get platform => defaultTargetPlatform == TargetPlatform.android
      ? 'android'
      : defaultTargetPlatform.name.toLowerCase();

  String get deviceName => defaultTargetPlatform == TargetPlatform.android
      ? 'Android device'
      : 'Mobile device';

  /// Reads `/api/push/config`; a missing or unreachable endpoint means push is
  /// not offered on this server, which is never an error the UI has to show.
  Future<PushConfig?> fetchConfig() async {
    try {
      return await _api.fetchPushConfig();
    } catch (error) {
      debugPrint('Push configuration could not be read: $error');
      return null;
    }
  }

  /// Restores Firebase for a device that had notifications switched on, so a
  /// tap that launched the app and token rotation keep working after a restart.
  Future<bool> prepare() async {
    if (_messaging.ready) {
      _listen();
      return true;
    }
    if (!await _readEnabled()) return false;
    final config = await fetchConfig();
    if (config == null || !config.usable) return false;
    if (!await _initialize(config)) return false;
    // Registration happens after startup, never before permission has been
    // checked along the enable path.
    final token = await _token();
    if (token != null) await _register(token);
    return true;
  }

  /// Whether this server offers push at all, for the settings switch.
  Future<bool> available() async {
    final config = await fetchConfig();
    return config?.usable ?? false;
  }

  /// Turns notifications on: starts Firebase, asks for permission, registers
  /// this device's token and remembers the choice. Returns false when the
  /// server has no usable configuration, permission is denied or the token
  /// cannot be obtained.
  Future<bool> enable() => _enable();

  /// Ensures notifications are on for a signed-in device. An explicit opt-out
  /// is respected without prompting; a previously enabled device is prepared;
  /// a device that never chose is enabled automatically once. Concurrent
  /// calls share one attempt.
  Future<bool> ensureEnabled() {
    final pending = _ensuring;
    if (pending != null) return pending;
    final future = _ensureEnabled();
    _ensuring = future;
    return future.whenComplete(() {
      if (identical(_ensuring, future)) _ensuring = null;
    });
  }

  Future<bool> _ensureEnabled() async {
    final choice = await _readChoice();
    if (choice == false) return false;
    if (choice == true) return prepare();
    return _enable(auto: true);
  }

  Future<bool> _enable({bool auto = false}) async {
    final config = await fetchConfig();
    if (config == null || !config.usable) return false;
    if (!await _initialize(config)) return false;

    var status = AuthorizationStatus.authorized;
    try {
      status = await _messaging.requestPermission();
    } catch (error) {
      debugPrint('Notification permission could not be requested: $error');
    }
    if (status == AuthorizationStatus.denied) {
      if (auto) {
        debugPrint(
          'Notification permission denied during automatic setup; '
          'remembering the opt-out.',
        );
      }
      await _writeEnabled(false);
      return false;
    }

    final token = await _token();
    if (token == null) return false;
    if (!await _register(token)) return false;
    await _writeEnabled(true);
    return true;
  }

  /// Turns notifications off: removes the token from the server and from
  /// Firebase, then remembers the choice as an explicit opt-out.
  Future<void> disable() async {
    await _unregister();
    await _writeEnabled(false);
  }

  /// Unregisters this device when signing out without recording an opt-out, so
  /// the next sign-in can enable notifications again.
  Future<void> unregisterForSignOut() => _unregister();

  Future<void> _unregister() async {
    final token = await _token();
    if (token != null) {
      try {
        await _api.unregisterPushDevice(token);
      } catch (error) {
        debugPrint('Push token could not be removed from the server: $error');
      }
    }
    await _tokenRefreshSub?.cancel();
    _tokenRefreshSub = null;
    try {
      if (_messaging.ready) await _messaging.deleteToken();
    } catch (error) {
      debugPrint('Push token could not be deleted: $error');
    }
  }

  /// The stored choice, or null when the user has never chosen.
  Future<bool?> storedChoice() => _readChoice();

  /// The stored choice, but only true while the server still offers push.
  Future<bool> isEnabled({PushConfig? config}) async {
    if (!await _readEnabled()) return false;
    final resolved = config ?? await fetchConfig();
    return resolved?.usable ?? false;
  }

  /// The notification that launched the app, if it was opened from one.
  Future<RemoteMessage?> initialMessage() async {
    if (!_messaging.ready) return null;
    try {
      return await FirebaseMessaging.instance.getInitialMessage();
    } catch (error) {
      debugPrint('Launching notification could not be read: $error');
      return null;
    }
  }

  void dispose() {
    _foregroundSub?.cancel();
    _openedSub?.cancel();
    _tokenRefreshSub?.cancel();
    _foreground.close();
    _opened.close();
  }

  Future<bool> _initialize(PushConfig config) {
    final pending = _starting;
    if (pending != null) return pending;
    final future = _start(config);
    _starting = future;
    return future;
  }

  Future<bool> _start(PushConfig config) async {
    final started = await _messaging.start(config);
    if (!started) {
      _starting = null;
      return false;
    }
    _listen();
    return true;
  }

  void _listen() {
    _foregroundSub ??= _messaging.onMessage.listen(_foreground.add);
    _openedSub ??= _messaging.onMessageOpenedApp.listen(_opened.add);
    _tokenRefreshSub ??= _messaging.onTokenRefresh.listen(
      (token) => unawaited(_register(token)),
    );
  }

  Future<String?> _token() async {
    if (!_messaging.ready) return null;
    try {
      final token = await _messaging.getToken();
      final value = token?.trim() ?? '';
      return value.isEmpty ? null : value;
    } catch (error) {
      debugPrint('Push token could not be read: $error');
      return null;
    }
  }

  Future<bool> _register(String token) async {
    try {
      await _api.registerPushDevice(
        token: token,
        platform: platform,
        deviceName: deviceName,
        appVersion: _appVersion,
      );
      return true;
    } catch (error) {
      debugPrint('Push token could not be registered: $error');
      return false;
    }
  }

  /// null means the user never chose, false an explicit opt-out, true on.
  Future<bool?> _readChoice() async {
    try {
      final prefs = await SharedPreferences.getInstance();
      return prefs.getBool(notificationsEnabledKey);
    } catch (_) {
      return false;
    }
  }

  Future<bool> _readEnabled() async => await _readChoice() == true;

  Future<void> _writeEnabled(bool value) async {
    try {
      final prefs = await SharedPreferences.getInstance();
      await prefs.setBool(notificationsEnabledKey, value);
    } catch (error) {
      debugPrint('Notification setting could not be saved: $error');
    }
  }
}
