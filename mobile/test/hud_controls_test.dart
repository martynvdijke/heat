import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:heat/models/ws_envelope.dart';
import 'package:heat/providers/session_providers.dart';
import 'package:heat/providers/ws_providers.dart';
import 'package:heat/screens/hud_screen.dart';
import 'package:heat/services/session_store.dart';
import 'package:heat/services/ws_client.dart';
import 'package:heat/theme/app_theme.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'test_fakes.dart';

class _NoopWsConnection implements WsConnection {
  @override
  void ensureStarted() {}
  @override
  void disconnect() {}
}

Future<({FakeApiClient api, ProviderContainer container})> _pumpHud(
  WidgetTester tester, {
  WsStatus connection = WsStatus.connected,
  List<Map<String, dynamic>> standings = const [],
}) async {
  SharedPreferences.setMockInitialValues({
    'base_url': 'https://heat.example.org',
    'session_cookie': 'abc',
  });
  final prefs = await SharedPreferences.getInstance();
  final store = SessionStore(prefs);
  final api = FakeApiClient(store: store);
  final container = ProviderContainer(
    overrides: [
      sessionStoreProvider.overrideWithValue(store),
      apiClientProvider.overrideWithValue(api),
      wsConnectionProvider.overrideWithValue(_NoopWsConnection()),
    ],
  );
  addTearDown(container.dispose);
  final notifier = container.read(liveProvider.notifier);
  notifier.setConnection(connection);
  if (standings.isNotEmpty) {
    notifier.apply(WsEnvelope(type: 'standings', seq: 1, payload: standings));
  }
  notifier.apply(
    const WsEnvelope(
      type: 'race_state',
      seq: 2,
      payload: <String, dynamic>{
        'state': 'stopped',
        'elapsed_ms': 1000,
        'current_lap': 1,
        'total_laps': 10,
      },
    ),
  );
  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: MaterialApp(theme: AppTheme.dark, home: const HudScreen()),
    ),
  );
  await tester.pump();
  return (api: api, container: container);
}

Future<void> _dismissHud(WidgetTester tester) async {
  await tester.pumpWidget(const SizedBox.shrink());
  await tester.pump();
}

OutlinedButton _button(WidgetTester tester, String key) => tester.widget<OutlinedButton>(
  find.descendant(of: find.byKey(Key(key)), matching: find.byType(OutlinedButton)),
);

void main() {
  test('car colour parsing is safe for bad input and robust for LEAD gaps', () {
    expect(parseCarColor('#ff0000'), const Color(0xFFFF0000));
    expect(parseCarColor('00ff00'), const Color(0xFF00FF00));
    expect(parseCarColor('#0f0'), const Color(0xFF00FF00));
    expect(parseCarColor('not-a-colour'), AppTheme.textDim);
    expect(parseCarColor(''), AppTheme.textDim);
    expect(parseCarColor(null), AppTheme.textDim);
  });

  testWidgets('race director start asks for laps before posting', (tester) async {
    final h = await _pumpHud(tester);
    expect(find.byKey(const Key('hudRdControls')), findsOneWidget);
    expect(find.byKey(const Key('rdStart')), findsOneWidget);

    await tester.tap(find.byKey(const Key('rdStart')));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 250));
    expect(find.byKey(const Key('lapsDialog')), findsOneWidget);

    await tester.tap(find.byKey(const Key('lapOption_15')));
    await tester.pump();
    await tester.tap(find.byKey(const Key('lapsConfirmButton')));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 250));

    expect(h.api.raceActions.length, 1);
    expect(h.api.raceActions.single.action, 'start');
    expect(h.api.raceActions.single.totalLaps, 15);
    await _dismissHud(tester);
  });

  testWidgets('pending race action disables controls and posts once', (tester) async {
    final h = await _pumpHud(tester);
    h.api.raceActionDelay = const Duration(milliseconds: 300);

    await tester.tap(find.byKey(const Key('rdPause')));
    await tester.pump();
    expect(_button(tester, 'rdPause').onPressed, isNull);
    await tester.tap(find.byKey(const Key('rdPause')), warnIfMissed: false);
    await tester.pump(const Duration(milliseconds: 100));
    expect(h.api.raceActions, isEmpty);

    await tester.pump(const Duration(milliseconds: 300));
    expect(h.api.raceActions.length, 1);
    expect(h.api.raceActions.single.action, 'pause');
    await _dismissHud(tester);
  });

  testWidgets('stopping a race asks for confirmation', (tester) async {
    final h = await _pumpHud(tester);
    await tester.tap(find.byKey(const Key('rdStop')));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 250));
    expect(find.text('Stop race?'), findsOneWidget);
    expect(h.api.raceActions, isEmpty);

    await tester.tap(find.byKey(const Key('confirmStopButton')));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 250));
    expect(h.api.raceActions.length, 1);
    expect(h.api.raceActions.single.action, 'stop');
    await _dismissHud(tester);
  });

  testWidgets('flag control posts the chosen flag', (tester) async {
    final h = await _pumpHud(tester);
    await tester.tap(find.byKey(const Key('rdFlag')));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 250));
    expect(find.byKey(const Key('flagOption_yellow')), findsOneWidget);

    await tester.tap(find.byKey(const Key('flagOption_yellow')));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 250));
    expect(h.api.flags, ['yellow']);
    await _dismissHud(tester);
  });

  testWidgets('shows real connection status and tolerates bad car colours', (tester) async {
    await _pumpHud(
      tester,
      connection: WsStatus.reconnecting,
      standings: [
        {
          'racer_id': 1,
          'name': 'Alice',
          'car_color': '#zzzzzz',
          'position': 1,
          'lap': 2,
          'gap': 'lead',
        },
      ],
    );
    expect(find.text('RECONNECTING…'), findsOneWidget);
    expect(find.text('LEAD'), findsOneWidget);
    expect(find.text('Alice'), findsOneWidget);
    await _dismissHud(tester);
  });

  testWidgets('connected state is reported when the socket is up', (tester) async {
    await _pumpHud(tester, connection: WsStatus.connected);
    expect(find.text('CONNECTED'), findsOneWidget);
    expect(find.text('LIVE TIMING'), findsOneWidget);
    await _dismissHud(tester);
  });
}
