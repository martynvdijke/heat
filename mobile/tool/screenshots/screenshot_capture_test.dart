// ignore_for_file: invalid_use_of_visible_for_testing_member, deprecated_member_use, depend_on_referenced_packages

import 'dart:io';
import 'dart:typed_data';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:heat/models/racer.dart';
import 'package:heat/models/racer_stats.dart';
import 'package:heat/models/round_snapshot.dart';
import 'package:heat/models/season.dart';
import 'package:heat/models/upgrade.dart';
import 'package:heat/models/ws_envelope.dart';
import 'package:heat/providers/app_providers.dart';
import 'package:heat/providers/push_providers.dart';
import 'package:heat/providers/session_providers.dart';
import 'package:heat/providers/ws_providers.dart';
import 'package:heat/screens/home_screen.dart';
import 'package:heat/screens/hud_screen.dart';
import 'package:heat/screens/onboarding_screen.dart';
import 'package:heat/screens/settings_screen.dart';
import 'package:heat/screens/snapshot_screen.dart';
import 'package:heat/screens/standings_screen.dart';
import 'package:heat/screens/upgrades_screen.dart';
import 'package:heat/services/session_store.dart';
import 'package:heat/services/ws_client.dart';
import 'package:heat/theme/app_theme.dart';
import 'package:shared_preferences/shared_preferences.dart';
import '../../test/test_fakes.dart';

class _NoopWsConnection implements WsConnection {
  @override
  void ensureStarted() {}
  @override
  void disconnect() {}
}

Future<void> _loadFonts() async {
  final root = Platform.environment['FLUTTER_ROOT'] ?? '/opt/flutter';
  final dir = '$root/bin/cache/artifacts/material_fonts';
  Future<ByteData> bytes(String name) async {
    final data = await File('$dir/$name').readAsBytes();
    return ByteData.sublistView(Uint8List.fromList(data));
  }

  const robotoFiles = [
    'Roboto-Regular.ttf',
    'Roboto-Medium.ttf',
    'Roboto-Bold.ttf',
    'Roboto-Black.ttf',
    'Roboto-Light.ttf',
    'Roboto-Italic.ttf',
  ];
  for (final family in ['Roboto', 'Ahem']) {
    final loader = FontLoader(family);
    for (final f in robotoFiles) {
      loader.addFont(bytes(f));
    }
    await loader.load();
  }

  final icons = FontLoader('MaterialIcons')..addFont(bytes('MaterialIcons-Regular.otf'));
  await icons.load();
}

void _phoneView(WidgetTester tester) {
  tester.view.physicalSize = const Size(1080, 1920);
  tester.view.devicePixelRatio = 2.625;
  addTearDown(tester.view.reset);
}

const _racers = <Racer>[
  Racer(id: 7, name: 'Alice van Dijk', carColor: '#e63946', carName: 'Rosso', points: 48, rank: 1, position: 1),
  Racer(id: 12, name: 'Bob Jansen', carColor: '#2ec4b6', carName: 'Turbo', points: 41, rank: 2, position: 2),
  Racer(id: 19, name: 'Carla Smit', carColor: '#ffb703', carName: 'Geel', points: 36, rank: 3, position: 3),
  Racer(id: 23, name: 'Daan Visser', carColor: '#7c5cff', carName: 'Paars', points: 29, rank: 4, position: 4),
  Racer(id: 31, name: 'Eva Bos', carColor: '#4ea8ff', carName: 'Blauw', points: 22, rank: 5, position: 5),
];

const _seasons = <Season>[
  Season(id: 3, name: '2026 Championship', startDate: '2026-01-10', endDate: '2026-06-20', status: 'active', moduleIds: [1]),
  Season(id: 2, name: '2025 Classics', startDate: '2025-01-11', endDate: '2025-11-30', status: 'archived', moduleIds: []),
];

const _stats = <RacerStats>[
  RacerStats(id: 1, racerId: 7, races: 8, wins: 4, gold: 5, silver: 2, bronze: 1, fastestLaps: 3, points: 48, dnf: 1, dns: 0, spins: 2, overheated: 0),
  RacerStats(id: 2, racerId: 12, races: 8, wins: 2, gold: 3, silver: 3, bronze: 1, fastestLaps: 2, points: 41, dnf: 0, dns: 0, spins: 1, overheated: 1),
  RacerStats(id: 3, racerId: 19, races: 8, wins: 2, gold: 2, silver: 2, bronze: 3, fastestLaps: 1, points: 36, dnf: 2, dns: 0, spins: 3, overheated: 1),
  RacerStats(id: 4, racerId: 23, races: 8, wins: 0, gold: 1, silver: 1, bronze: 2, fastestLaps: 1, points: 29, dnf: 1, dns: 1, spins: 4, overheated: 2),
  RacerStats(id: 5, racerId: 31, races: 8, wins: 0, gold: 0, silver: 0, bronze: 1, fastestLaps: 0, points: 22, dnf: 2, dns: 1, spins: 5, overheated: 1),
];

const _rounds = <RoundSnapshot>[
  RoundSnapshot(
    id: 101,
    seasonId: 3,
    raceName: 'Monza',
    raceDate: '2026-01-24',
    round: 1,
    status: 'final',
    scores: [
      RoundScore(id: 1, snapshotId: 101, racerId: 7, racerName: 'Alice van Dijk', points: 10, position: 1, dnf: false, dns: false, spins: 0, overheated: false),
      RoundScore(id: 2, snapshotId: 101, racerId: 12, racerName: 'Bob Jansen', points: 6, position: 2, dnf: false, dns: false, spins: 0, overheated: false),
    ],
  ),
  RoundSnapshot(
    id: 102,
    seasonId: 3,
    raceName: 'Spa',
    raceDate: '2026-02-21',
    round: 2,
    status: 'draft',
    scores: [],
  ),
];

UpgradesSnapshot _upgrades() => const UpgradesSnapshot(
  seasonId: 3,
  points: 20,
  upgrades: MyUpgrades(
    owned: [
      PlayerUpgrade(
        id: 11,
        racerId: 7,
        upgradeId: 3,
        seasonId: 3,
        equipped: true,
        roundBought: 2,
        upgrade: UpgradeCard(id: 3, name: 'Turbo', description: 'Extra speed down the straight.', cardType: 'upgrade', cost: 12, effects: '{}', extensionId: 0),
      ),
      PlayerUpgrade(
        id: 12,
        racerId: 7,
        upgradeId: 4,
        seasonId: 3,
        equipped: false,
        roundBought: 3,
        upgrade: UpgradeCard(id: 4, name: 'Aero Kit', description: 'Stability in the fast corners.', cardType: 'upgrade', cost: 9, effects: '{}', extensionId: 0),
      ),
    ],
    available: [
      UpgradeCard(id: 5, name: 'Brakes', description: 'Shorter pit stops.', cardType: 'upgrade', cost: 8, effects: '{}', extensionId: 0),
      UpgradeCard(id: 6, name: 'Hard Tyres', description: 'Longer stints without overheating.', cardType: 'upgrade', cost: 14, effects: '{}', extensionId: 0),
    ],
  ),
);

Future<SessionStore> _store(Map<String, Object> values) async {
  SharedPreferences.setMockInitialValues(values);
  final prefs = await SharedPreferences.getInstance();
  return SessionStore(prefs);
}

TextStyle? _font(TextStyle? s) => s?.copyWith(fontFamily: 'Roboto');

ButtonStyle? _buttonFont(ButtonStyle? s) {
  if (s == null) return null;
  final resolved = s.textStyle?.resolve(<WidgetState>{});
  return s.copyWith(
    textStyle: WidgetStatePropertyAll(_font(resolved) ?? const TextStyle(fontFamily: 'Roboto')),
  );
}

/// Component-level text styles in the app don't specify a font family, which
/// makes flutter_test render them in the placeholder Ahem font. Apply Roboto
/// (loaded in setUpAll) to those theme slots so screenshots use real glyphs.
ThemeData _screenshotTheme(ThemeData t) => t.copyWith(
  textTheme: t.textTheme.apply(fontFamily: 'Roboto'),
  primaryTextTheme: t.primaryTextTheme.apply(fontFamily: 'Roboto'),
  appBarTheme: t.appBarTheme.copyWith(titleTextStyle: _font(t.appBarTheme.titleTextStyle)),
  elevatedButtonTheme: ElevatedButtonThemeData(style: _buttonFont(t.elevatedButtonTheme.style)),
  outlinedButtonTheme: OutlinedButtonThemeData(style: _buttonFont(t.outlinedButtonTheme.style)),
  textButtonTheme: TextButtonThemeData(style: _buttonFont(t.textButtonTheme.style)),
  filledButtonTheme: FilledButtonThemeData(style: _buttonFont(t.filledButtonTheme.style)),
  segmentedButtonTheme: SegmentedButtonThemeData(style: _buttonFont(t.segmentedButtonTheme.style)),
  chipTheme: t.chipTheme.copyWith(labelStyle: _font(t.chipTheme.labelStyle)),
);

Widget _app(Widget home, ProviderContainer container) => UncontrolledProviderScope(
  container: container,
  child: MaterialApp(
    theme: _screenshotTheme(AppTheme.dark),
    debugShowCheckedModeBanner: false,
    home: home,
  ),
);

void main() {
  setUpAll(() async {
    TestWidgetsFlutterBinding.ensureInitialized();
    await _loadFonts();
  });

  testWidgets('01 onboarding', (tester) async {
    _phoneView(tester);
    final store = await _store({});
    final api = FakeApiClient(store: store);
    final container = ProviderContainer(overrides: [
      sessionStoreProvider.overrideWithValue(store),
      apiClientProvider.overrideWithValue(api),
    ]);
    addTearDown(container.dispose);
    await tester.pumpWidget(_app(const OnboardingScreen(), container));
    await tester.pumpAndSettle();
    await expectLater(find.byType(MaterialApp), matchesGoldenFile('goldens/01_onboarding.png'));
  });

  testWidgets('02 onboarding player connected', (tester) async {
    _phoneView(tester);
    final store = await _store({});
    final api = FakeApiClient(store: store);
    api.onFetchRaceState = () async => throw Exception('skip');
    api.onFetchRacers = () async => _racers;
    api.onFetchSeasons = () async => _seasons;
    final container = ProviderContainer(overrides: [
      sessionStoreProvider.overrideWithValue(store),
      apiClientProvider.overrideWithValue(api),
    ]);
    addTearDown(container.dispose);
    await tester.pumpWidget(_app(const OnboardingScreen(), container));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const Key('connectButton')));
    await tester.pumpAndSettle();
    final playerMode = find.text('Player Token');
    if (tester.any(playerMode)) {
      await tester.tap(playerMode);
      await tester.pumpAndSettle();
    }
    await expectLater(find.byType(MaterialApp), matchesGoldenFile('goldens/02_onboarding_player.png'));
  });

  testWidgets('03 home', (tester) async {
    _phoneView(tester);
    final store = await _store({'base_url': 'https://heat.example.org', 'session_cookie': 'sid', 'admin_username': 'director'});
    final container = ProviderContainer(overrides: [
      sessionStoreProvider.overrideWithValue(store),
      wsConnectionProvider.overrideWithValue(_NoopWsConnection()),
    ]);
    addTearDown(container.dispose);
    container.read(liveProvider.notifier).setConnection(WsStatus.connected);
    await tester.pumpWidget(_app(const HomeScreen(), container));
    await tester.pump(const Duration(milliseconds: 100));
    await expectLater(find.byType(MaterialApp), matchesGoldenFile('goldens/03_home.png'));
  });

  testWidgets('04 hud race director', (tester) async {
    _phoneView(tester);
    final store = await _store({'base_url': 'https://heat.example.org', 'session_cookie': 'sid', 'admin_username': 'director'});
    final api = FakeApiClient(store: store);
    final container = ProviderContainer(overrides: [
      sessionStoreProvider.overrideWithValue(store),
      apiClientProvider.overrideWithValue(api),
      wsConnectionProvider.overrideWithValue(_NoopWsConnection()),
    ]);
    addTearDown(container.dispose);
    final live = container.read(liveProvider.notifier);
    live.setConnection(WsStatus.connected);
    live.apply(const WsEnvelope(
      type: 'standings',
      seq: 1,
      payload: [
        {'racer_id': 7, 'name': 'Alice van Dijk', 'car_color': '#e63946', 'position': 1, 'lap': 4, 'gap': 'LEAD'},
        {'racer_id': 12, 'name': 'Bob Jansen', 'car_color': '#2ec4b6', 'position': 2, 'lap': 4, 'gap': '+1.2'},
        {'racer_id': 19, 'name': 'Carla Smit', 'car_color': '#ffb703', 'position': 3, 'lap': 4, 'gap': '+2.8'},
        {'racer_id': 23, 'name': 'Daan Visser', 'car_color': '#7c5cff', 'position': 4, 'lap': 4, 'gap': '+5.4'},
        {'racer_id': 31, 'name': 'Eva Bos', 'car_color': '#4ea8ff', 'position': 5, 'lap': 3, 'gap': '+1 lap'},
      ],
    ));
    live.apply(const WsEnvelope(
      type: 'race_state',
      seq: 2,
      payload: {'state': 'racing', 'elapsed_ms': 214500, 'current_lap': 4, 'total_laps': 10},
    ));
    await tester.pumpWidget(_app(const HudScreen(), container));
    await tester.pump(const Duration(milliseconds: 400));
    await expectLater(find.byType(MaterialApp), matchesGoldenFile('goldens/04_hud.png'));
  });

  testWidgets('05 standings', (tester) async {
    _phoneView(tester);
    final store = await _store({'base_url': 'https://heat.example.org', 'player_token': 't', 'player_racer_id': 7, 'player_racer_name': 'Alice van Dijk'});
    final api = FakeApiClient(store: store);
    final container = ProviderContainer(overrides: [
      sessionStoreProvider.overrideWithValue(store),
      apiClientProvider.overrideWithValue(api),
      seasonsProvider.overrideWith((ref) async => _seasons),
      racerStatsListProvider.overrideWith((ref) async => _stats),
      racersProvider.overrideWith((ref) async => _racers),
    ]);
    addTearDown(container.dispose);
    await tester.pumpWidget(_app(const StandingsScreen(), container));
    await tester.pumpAndSettle();
    await expectLater(find.byType(MaterialApp), matchesGoldenFile('goldens/05_standings.png'));
  });

  testWidgets('06 season rounds', (tester) async {
    _phoneView(tester);
    final store = await _store({'base_url': 'https://heat.example.org', 'player_token': 't', 'player_racer_id': 7, 'player_racer_name': 'Alice van Dijk'});
    final api = FakeApiClient(store: store);
    final container = ProviderContainer(overrides: [
      sessionStoreProvider.overrideWithValue(store),
      apiClientProvider.overrideWithValue(api),
      seasonRoundsProvider.overrideWith((ref, id) async => _rounds),
    ]);
    addTearDown(container.dispose);
    await tester.pumpWidget(_app(const SeasonRoundsScreen(seasonId: 3, seasonName: '2026 Championship'), container));
    await tester.pumpAndSettle();
    await expectLater(find.byType(MaterialApp), matchesGoldenFile('goldens/06_season_rounds.png'));
  });

  testWidgets('07 upgrades', (tester) async {
    _phoneView(tester);
    final store = await _store({});
    final api = FakeApiClient(store: store);
    final container = ProviderContainer(overrides: [
      sessionStoreProvider.overrideWithValue(store),
      apiClientProvider.overrideWithValue(api),
      myUpgradesProvider.overrideWith((ref) async => _upgrades()),
    ]);
    addTearDown(container.dispose);
    await tester.pumpWidget(_app(const UpgradesScreen(), container));
    await tester.pumpAndSettle();
    await expectLater(find.byType(MaterialApp), matchesGoldenFile('goldens/07_upgrades.png'));
  });

  testWidgets('08 settings', (tester) async {
    _phoneView(tester);
    mockSecureStorage();
    final store = await _store({'base_url': 'https://heat.example.org', 'player_token': 't', 'player_racer_id': 7, 'player_racer_name': 'Alice van Dijk'});
    final push = FakePushService(store: store, isAvailable: true, initiallyEnabled: true);
    final api = FakeApiClient(store: store);
    final container = ProviderContainer(overrides: [
      sessionStoreProvider.overrideWithValue(store),
      pushServiceProvider.overrideWithValue(push),
      apiClientProvider.overrideWithValue(api),
    ]);
    addTearDown(container.dispose);
    await tester.pumpWidget(_app(const SettingsScreen(), container));
    await tester.pumpAndSettle();
    await expectLater(find.byType(MaterialApp), matchesGoldenFile('goldens/08_settings.png'));
  });

  testWidgets('09 snapshot', (tester) async {
    _phoneView(tester);
    final store = await _store({'base_url': 'https://heat.example.org', 'player_token': 't', 'player_racer_id': 7, 'player_racer_name': 'Alice van Dijk'});
    final api = FakeApiClient(store: store);
    api.onFetchSeasons = () async => _seasons;
    final container = ProviderContainer(overrides: [
      sessionStoreProvider.overrideWithValue(store),
      apiClientProvider.overrideWithValue(api),
    ]);
    addTearDown(container.dispose);
    await tester.pumpWidget(_app(const SnapshotScreen(), container));
    await tester.pumpAndSettle();
    await expectLater(find.byType(MaterialApp), matchesGoldenFile('goldens/09_snapshot.png'));
  });
}
