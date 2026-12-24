import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:heat/models/season.dart';
import 'package:heat/providers/session_providers.dart';
import 'package:heat/screens/snapshot_screen.dart';
import 'package:heat/services/session_store.dart';
import 'package:heat/theme/app_theme.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'test_fakes.dart';

Future<FakeApiClient> _pumpSnapshot(
  WidgetTester tester,
  void Function(FakeApiClient api) setup,
) async {
  SharedPreferences.setMockInitialValues({
    'base_url': 'https://heat.example.org',
    'session_cookie': 'abc',
  });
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
      child: MaterialApp(theme: AppTheme.dark, home: const SnapshotScreen()),
    ),
  );
  await tester.pumpAndSettle();
  return api;
}

void main() {
  testWidgets('season load shows error then empty state on retry', (tester) async {
    var fail = true;
    await _pumpSnapshot(tester, (api) {
      api.onFetchSeasons = () async {
        if (fail) {
          fail = false;
          throw Exception('offline');
        }
        return const <Season>[];
      };
    });

    expect(find.byKey(const Key('snapshotSeasonsError')), findsOneWidget);
    expect(find.textContaining('Could not load seasons'), findsOneWidget);
    expect(find.byKey(const Key('cameraButton')), findsOneWidget);
    expect(find.byKey(const Key('galleryButton')), findsOneWidget);

    await tester.tap(find.byKey(const Key('retrySnapshotSeasons')));
    await tester.pumpAndSettle();
    expect(find.byKey(const Key('snapshotSeasonsError')), findsNothing);
    expect(find.byKey(const Key('snapshotNoSeasons')), findsOneWidget);
    expect(find.textContaining('No active season'), findsOneWidget);
  });

  testWidgets('shows active seasons to choose from', (tester) async {
    await _pumpSnapshot(tester, (api) {
      api.onFetchSeasons = () async => const [
        Season(id: 2, name: '2026 Season', status: 'active', moduleIds: []),
        Season(id: 1, name: '2025 Season', status: 'archived', moduleIds: []),
      ];
    });
    expect(find.byKey(const Key('snapshotSeasonField')), findsOneWidget);
    expect(find.byKey(const Key('snapshotSeasonsError')), findsNothing);
  });
}
