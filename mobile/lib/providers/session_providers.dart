import 'package:flutter/material.dart';
import 'package:flutter_riverpod/legacy.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:shared_preferences/shared_preferences.dart';

import '../app_navigator.dart';
import '../services/session_store.dart';
import '../services/api_client.dart';
import '../services/device_pairing_client.dart';
import 'ws_providers.dart';

final sharedPrefsProvider = FutureProvider<SharedPreferences>(
  (ref) async => SharedPreferences.getInstance(),
);

final devicePairingClientProvider = Provider<DevicePairingClient>(
  (ref) => DevicePairingClient(),
);

final sessionStoreProvider = Provider<SessionStore>((ref) {
  throw UnimplementedError('Override in app.dart with real prefs');
});

final apiClientProvider = Provider<ApiClient>((ref) {
  final s = ref.watch(sessionStoreProvider);
  final client = ApiClient(store: s);
  var handling = false;
  // A rejected session anywhere in the app clears local credentials, drops
  // stale live race data and returns to onboarding with a clear message.
  // Network failures never reach this path.
  client.onUnauthorized = () async {
    if (handling) return;
    handling = true;
    try {
      await s.clearAuth();
      ref.read(wsConnectionProvider).disconnect();
      ref.read(liveProvider.notifier).reset();
      appMessengerKey.currentState?.showSnackBar(
        const SnackBar(content: Text('Session expired — sign in again')),
      );
      appNavigatorKey.currentState?.pushNamedAndRemoveUntil(
        '/onboarding',
        (_) => false,
      );
    } finally {
      handling = false;
    }
  };
  return client;
});

final baseUrlProvider = StateProvider<String?>(
  (ref) => ref.watch(sessionStoreProvider).baseUrl,
);
