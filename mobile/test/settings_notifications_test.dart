import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:heat/providers/push_providers.dart';
import 'package:heat/providers/session_providers.dart';
import 'package:heat/screens/settings_screen.dart';
import 'package:heat/services/session_store.dart';
import 'package:heat/theme/app_theme.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'test_fakes.dart';

Future<({FakePushService push, FakeApiClient api, SessionStore store})> _pumpSettings(
  WidgetTester tester, {
  bool available = true,
  bool enabled = false,
}) async {
  mockSecureStorage();
  SharedPreferences.setMockInitialValues({
    'base_url': 'https://heat.example.org',
    'player_token': 'token',
    'player_racer_id': 7,
    'player_racer_name': 'Alice',
  });
  final prefs = await SharedPreferences.getInstance();
  final store = SessionStore(prefs);
  final push = FakePushService(
    store: store,
    isAvailable: available,
    initiallyEnabled: enabled,
  );
  final api = FakeApiClient(store: store);
  await tester.pumpWidget(
    ProviderScope(
      overrides: [
        sessionStoreProvider.overrideWithValue(store),
        pushServiceProvider.overrideWithValue(push),
        apiClientProvider.overrideWithValue(api),
      ],
      child: MaterialApp(
        theme: AppTheme.dark,
        home: const SettingsScreen(),
        routes: {
          '/onboarding': (_) => const Scaffold(body: Text('Onboarding')),
        },
      ),
    ),
  );
  await tester.pumpAndSettle();
  return (push: push, api: api, store: store);
}

SwitchListTile _toggle(WidgetTester tester) =>
    tester.widget<SwitchListTile>(find.byKey(const Key('notificationsToggle')));

void main() {
  testWidgets('notifications toggle enables and disables push', (tester) async {
    final h = await _pumpSettings(tester, available: true, enabled: false);
    expect(_toggle(tester).value, isFalse);
    expect(_toggle(tester).onChanged, isNotNull);

    await tester.tap(find.byKey(const Key('notificationsToggle')));
    await tester.pumpAndSettle();
    expect(h.push.enableCalls, 1);
    expect(_toggle(tester).value, isTrue);
    expect(find.textContaining('On —'), findsOneWidget);

    await tester.tap(find.byKey(const Key('notificationsToggle')));
    await tester.pumpAndSettle();
    expect(h.push.disableCalls, 1);
    expect(_toggle(tester).value, isFalse);
    expect(find.textContaining('Off —'), findsOneWidget);
  });

  testWidgets('notifications toggle is disabled with a reason when unavailable', (tester) async {
    await _pumpSettings(tester, available: false);
    expect(_toggle(tester).value, isFalse);
    expect(_toggle(tester).onChanged, isNull);
    expect(find.textContaining('not available on this server'), findsOneWidget);
  });

  testWidgets('sign out asks for confirmation before logging out', (tester) async {
    final h = await _pumpSettings(tester);
    expect(h.api.logoutCalls, 0);

    await tester.scrollUntilVisible(
      find.byKey(const Key('signOutButton')),
      240,
      scrollable: find.byType(Scrollable).first,
    );
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const Key('signOutButton')));
    await tester.pumpAndSettle();
    expect(find.text('Sign out?'), findsOneWidget);
    expect(h.api.logoutCalls, 0);
    expect(h.store.isPlayer, isTrue);

    await tester.tap(find.byKey(const Key('confirmSignOutButton')));
    await tester.pumpAndSettle();
    expect(h.api.logoutCalls, 1);
    expect(h.push.unregisterCalls, 1);
    expect(h.store.isPlayer, isFalse);
    expect(find.text('Onboarding'), findsOneWidget);
  });
}
