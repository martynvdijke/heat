import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:heat/app_navigator.dart';
import 'package:heat/models/ws_envelope.dart';
import 'package:heat/providers/session_providers.dart';
import 'package:heat/providers/ws_providers.dart';
import 'package:heat/services/session_store.dart';
import 'package:heat/services/ws_client.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'test_fakes.dart';

void main() {
  test('push payload types route to the right screen', () {
    expect(pushRouteForData({'type': 'round_final'}), '/standings');
    expect(pushRouteForData({'type': 'race_winner'}), '/standings');
    expect(pushRouteForData({'type': 'podium'}), '/standings');
    expect(pushRouteForData({'type': 'live'}), '/hud');
    expect(pushRouteForData({'type': 'flag'}), '/hud');
    expect(pushRouteForData({'type': 'race_started'}), '/hud');
    expect(pushRouteForData({'type': 'test'}), '/home');
    expect(pushRouteForData({'route': '/upgrades'}), '/upgrades');
    expect(pushRouteForData({}), '/home');
  });

  test('a pending push route is consumed once after login', () {
    pendingPushRoute = '/standings';
    expect(consumePostLoginRoute(), '/standings');
    expect(consumePostLoginRoute(), '/home');
  });

  testWidgets('a 401 clears the session and live data, then shows a message', (tester) async {
    mockSecureStorage();
    SharedPreferences.setMockInitialValues({
      'base_url': 'https://heat.example.org',
      'player_token': 'token',
      'player_racer_id': 7,
      'player_racer_name': 'Alice',
    });
    final prefs = await SharedPreferences.getInstance();
    final store = SessionStore(prefs);
    final container = ProviderContainer(
      overrides: [sessionStoreProvider.overrideWithValue(store)],
    );
    addTearDown(container.dispose);

    container.read(liveProvider.notifier).apply(
      const WsEnvelope(
        type: 'standings',
        seq: 1,
        payload: [
          {'racer_id': 1, 'name': 'Alice', 'position': 1, 'lap': 3, 'gap': 'LEAD'},
        ],
      ),
    );
    container.read(liveProvider.notifier).setConnection(WsStatus.connected);
    expect(container.read(liveProvider).standings, isNotEmpty);

    pendingPushRoute = null;
    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: MaterialApp(
          navigatorKey: appNavigatorKey,
          scaffoldMessengerKey: appMessengerKey,
          home: const Scaffold(body: Text('Current screen')),
          routes: {
            '/onboarding': (_) => const Scaffold(body: Text('Onboarding here')),
          },
        ),
      ),
    );

    final api = container.read(apiClientProvider);
    expect(api.onUnauthorized, isNotNull);
    api.onUnauthorized!();
    await tester.pump();
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 500));

    expect(store.isPlayer, isFalse);
    expect(store.isRaceDirector, isFalse);
    final live = container.read(liveProvider);
    expect(live.standings, isEmpty);
    expect(live.connection, WsStatus.offline);
    expect(find.text('Session expired — sign in again'), findsOneWidget);
    expect(find.text('Onboarding here'), findsOneWidget);
  });
}
