import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:heat/models/round_snapshot.dart';
import 'package:heat/models/season.dart';
import 'package:heat/providers/session_providers.dart';
import 'package:heat/screens/standings_screen.dart';
import 'package:heat/services/session_store.dart';
import 'package:heat/theme/app_theme.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'test_fakes.dart';

Future<FakeApiClient> _pumpWidget(
  WidgetTester tester,
  Widget home,
  void Function(FakeApiClient api) setup,
) async {
  SharedPreferences.setMockInitialValues({'base_url': 'https://heat.example.org'});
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
      child: MaterialApp(theme: AppTheme.dark, home: home),
    ),
  );
  await tester.pumpAndSettle();
  return api;
}

void main() {
  testWidgets('standings error boxes retry and then show data', (tester) async {
    var failedOnce = false;
    await _pumpWidget(tester, const StandingsScreen(), (api) {
      api.onFetchSeasons = () async {
        if (!failedOnce) {
          failedOnce = true;
          throw Exception('offline');
        }
        return const [
          Season(id: 1, name: 'Season 2026', status: 'active', moduleIds: []),
        ];
      };
      api.onFetchRacerStatsList = () async => const [];
      api.onFetchRacers = () async => const [];
    });

    expect(find.byKey(const Key('retrySeasons')), findsOneWidget);
    expect(find.textContaining('offline'), findsOneWidget);
    expect(find.text('Season 2026'), findsNothing);

    await tester.tap(find.byKey(const Key('retrySeasons')));
    await tester.pumpAndSettle();
    expect(find.text('Season 2026'), findsOneWidget);
    expect(find.byKey(const Key('retrySeasons')), findsNothing);
  });

  testWidgets('racer detail shows an error state with retry instead of a spinner', (tester) async {
    var calls = 0;
    await _pumpWidget(
      tester,
      const RacerDetailScreen(racerId: 7, racerName: 'Alice'),
      (api) {
        api.onFetchRacerStatsById = (id) async {
          calls++;
          if (calls == 1) throw Exception('stats unavailable');
          return {
            'stats': {
              'id': 1,
              'racer_id': 7,
              'races': 10,
              'wins': 3,
              'gold': 3,
              'silver': 2,
              'bronze': 1,
              'fastest_laps': 1,
              'points': 42,
              'dnf': 1,
              'dns': 0,
              'spins': 2,
              'overheated': 0,
            },
          };
        };
      },
    );

    expect(find.byKey(const Key('retryRacerStats')), findsOneWidget);
    expect(find.textContaining('stats unavailable'), findsOneWidget);

    await tester.tap(find.byKey(const Key('retryRacerStats')));
    await tester.pumpAndSettle();
    expect(find.text('42'), findsOneWidget);
    expect(find.byKey(const Key('retryRacerStats')), findsNothing);
  });

  testWidgets('season rounds show an empty state', (tester) async {
    await _pumpWidget(
      tester,
      const SeasonRoundsScreen(seasonId: 1, seasonName: 'Season 2026'),
      (api) {
        api.onFetchRoundsForSeason = (id) async => const [];
      },
    );
    expect(find.text('No rounds in this season yet.'), findsOneWidget);
  });

  testWidgets('season rounds open their scores', (tester) async {
    await _pumpWidget(
      tester,
      const SeasonRoundsScreen(seasonId: 1, seasonName: 'Season 2026'),
      (api) {
        api.onFetchRoundsForSeason = (id) async => const [
          RoundSnapshot(
            id: 9,
            seasonId: 1,
            raceName: 'Monaco GP',
            round: 2,
            status: 'final',
            scores: [
              RoundScore(
                id: 1,
                snapshotId: 9,
                racerId: 7,
                racerName: 'Bob',
                points: 25,
                position: 1,
                dnf: false,
                dns: false,
                spins: 0,
                overheated: false,
              ),
            ],
          ),
        ];
      },
    );

    expect(find.text('Monaco GP'), findsOneWidget);
    await tester.tap(find.byKey(const Key('roundTile_9')));
    await tester.pumpAndSettle();
    expect(find.byKey(const Key('roundScoresScreen')), findsOneWidget);
    expect(find.text('Bob'), findsOneWidget);
    expect(find.text('25'), findsOneWidget);
  });
}
