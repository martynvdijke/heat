import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:heat/models/race_state.dart';
import 'package:heat/models/racer.dart';
import 'package:heat/providers/session_providers.dart';
import 'package:heat/screens/onboarding_screen.dart';
import 'package:heat/services/session_store.dart';
import 'package:heat/theme/app_theme.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'test_fakes.dart';

Future<FakeApiClient> _pumpOnboarding(
  WidgetTester tester,
  void Function(FakeApiClient api) setup,
) async {
  SharedPreferences.setMockInitialValues({});
  final prefs = await SharedPreferences.getInstance();
  final store = SessionStore(prefs);
  final api = FakeApiClient(store: store);
  setup(api);
  await tester.pumpWidget(
    ProviderScope(
      overrides: [
        sessionStoreProvider.overrideWithValue(store),
        apiClientProvider.overrideWithValue(api),
      ],
      child: MaterialApp(theme: AppTheme.dark, home: const OnboardingScreen()),
    ),
  );
  await tester.pumpAndSettle();
  return api;
}

void main() {
  testWidgets('reachability uses typed state, not message text', (tester) async {
    var fail = true;
    await _pumpOnboarding(tester, (api) {
      api.onFetchRaceState = () async {
        if (fail) throw Exception('server not reachable');
        return const RaceState(state: 'stopped', elapsedMs: 0, currentLap: 0, totalLaps: 10);
      };
      api.onFetchRacers = () async {
        if (fail) throw Exception('server not reachable');
        return const <Racer>[];
      };
      api.onCheckOidcEnabled = () async => false;
    });

    await tester.tap(find.byKey(const Key('connectButton')));
    await tester.pumpAndSettle();

    // The old string check treated any message containing "reachable" as
    // success; the typed state must keep this as an error.
    expect(find.textContaining('Cannot reach server'), findsOneWidget);
    expect(find.byIcon(Icons.error_outline), findsOneWidget);
    expect(find.text('ONLINE'), findsNothing);
    expect(find.byKey(const Key('serverOnlineChip')), findsNothing);

    fail = false;
    await tester.tap(find.byKey(const Key('connectButton')));
    await tester.pumpAndSettle();

    expect(find.text('Server reachable'), findsOneWidget);
    expect(find.text('ONLINE'), findsOneWidget);
    expect(find.byKey(const Key('serverOnlineChip')), findsOneWidget);
    expect(find.byIcon(Icons.check_circle), findsOneWidget);
  });

  testWidgets('director login validates fields and toggles password visibility', (tester) async {
    final api = await _pumpOnboarding(tester, (_) {});

    expect(tester.widget<TextField>(find.byKey(const Key('passwordField'))).obscureText, isTrue);
    await tester.ensureVisible(find.byKey(const Key('passwordVisibility')));
    await tester.tap(find.byKey(const Key('passwordVisibility')));
    await tester.pump();
    expect(tester.widget<TextField>(find.byKey(const Key('passwordField'))).obscureText, isFalse);

    await tester.ensureVisible(find.text('SIGN IN AS RACE DIRECTOR'));
    await tester.tap(find.text('SIGN IN AS RACE DIRECTOR'));
    await tester.pump();
    expect(find.text('Enter username and password'), findsOneWidget);
    expect(api.directorLogins, isEmpty);
  });

  testWidgets('player mode explains empty racer list and allows editing device name', (tester) async {
    final api = await _pumpOnboarding(tester, (_) {});
    await tester.tap(find.text('Player Token'));
    await tester.pumpAndSettle();

    expect(find.byKey(const Key('playerEmptyHint')), findsOneWidget);
    expect(find.textContaining('No racers loaded yet'), findsOneWidget);

    final deviceField = tester.widget<TextField>(find.byKey(const Key('deviceNameField')));
    expect(deviceField.controller!.text, isNotEmpty);
    expect(deviceField.controller!.text.toLowerCase(), isNot('android'));

    await tester.enterText(find.byKey(const Key('deviceNameField')), 'Pit phone');
    await tester.ensureVisible(find.byKey(const Key('loginButton')));
    await tester.tap(find.byKey(const Key('loginButton')));
    await tester.pump();
    expect(find.text('Pick a racer'), findsOneWidget);
    expect(api.playerLogins, isEmpty);
  });
}
