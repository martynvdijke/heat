import 'package:flutter_riverpod/legacy.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:shared_preferences/shared_preferences.dart';
import '../app_navigator.dart';
import '../services/session_store.dart';
import '../services/api_client.dart';

final sharedPrefsProvider = FutureProvider<SharedPreferences>((ref) async => SharedPreferences.getInstance());

final sessionStoreProvider = Provider<SessionStore>((ref) {
  throw UnimplementedError('Override in app.dart with real prefs');
});

final apiClientProvider = Provider<ApiClient>((ref) {
  final s = ref.watch(sessionStoreProvider);
  final client = ApiClient(store: s);
  // A rejected session anywhere in the app clears the local credentials and
  // returns to onboarding. Network failures never reach this path.
  client.onUnauthorized = () async {
    await s.clearAuth();
    appNavigatorKey.currentState?.pushNamedAndRemoveUntil(
      '/onboarding',
      (_) => false,
    );
  };
  return client;
});

final baseUrlProvider = StateProvider<String?>((ref) => ref.watch(sessionStoreProvider).baseUrl);
