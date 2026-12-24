import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:heat/models/upgrade.dart';
import 'package:heat/providers/app_providers.dart';
import 'package:heat/providers/session_providers.dart';
import 'package:heat/screens/upgrades_screen.dart';
import 'package:heat/services/session_store.dart';
import 'package:heat/theme/app_theme.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'test_fakes.dart';

UpgradesSnapshot _snapshot({int seasonId = 3, int points = 20}) => UpgradesSnapshot(
  seasonId: seasonId,
  points: points,
  upgrades: MyUpgrades(
    owned: [
      PlayerUpgrade(
        id: 11,
        racerId: 7,
        upgradeId: 3,
        seasonId: 3,
        equipped: true,
        roundBought: 2,
        upgrade: const UpgradeCard(
          id: 3,
          name: 'Turbo',
          description: 'Extra speed down the straight.',
          cardType: 'upgrade',
          cost: 12,
          effects: '{}',
          extensionId: 0,
        ),
      ),
    ],
    available: const [
      UpgradeCard(
        id: 5,
        name: 'Brakes',
        description: 'Shorter pit stops.',
        cardType: 'upgrade',
        cost: 8,
        effects: '{}',
        extensionId: 0,
      ),
    ],
  ),
);

Future<FakeApiClient> _pump(WidgetTester tester, UpgradesSnapshot snapshot) async {
  SharedPreferences.setMockInitialValues({});
  final prefs = await SharedPreferences.getInstance();
  final store = SessionStore(prefs);
  final api = FakeApiClient(store: store);
  await tester.pumpWidget(
    ProviderScope(
      overrides: [
        sessionStoreProvider.overrideWithValue(store),
        apiClientProvider.overrideWithValue(api),
        myUpgradesProvider.overrideWith((ref) async => snapshot),
      ],
      child: MaterialApp(theme: AppTheme.dark, home: const UpgradesScreen()),
    ),
  );
  await tester.pumpAndSettle();
  return api;
}

void main() {
  testWidgets('shows owned and available upgrade cards', (tester) async {
    await _pump(tester, _snapshot());

    expect(find.byKey(const Key('upgradesScreen')), findsOneWidget);
    expect(find.text('Turbo'), findsOneWidget);
    expect(find.text('Brakes'), findsOneWidget);
    expect(find.text('Unequip'), findsOneWidget);
    expect(find.byKey(const Key('toggleUpgrade_11')), findsOneWidget);
    expect(find.byKey(const Key('buyUpgrade_5')), findsOneWidget);
  });

  testWidgets('disables buying when there is no active season', (tester) async {
    await _pump(tester, _snapshot(seasonId: 0));

    final buy = tester.widget<ButtonStyleButton>(
      find.byKey(const Key('buyUpgrade_5')),
    );
    expect(buy.onPressed, isNull);
    expect(find.textContaining('No active season'), findsOneWidget);
  });

  testWidgets('shows empty states', (tester) async {
    await _pump(
      tester,
      const UpgradesSnapshot(
        seasonId: 3,
        upgrades: MyUpgrades(owned: [], available: []),
      ),
    );

    expect(find.text('No upgrades owned yet.'), findsOneWidget);
    expect(find.text('No upgrades available to buy.'), findsOneWidget);
  });

  testWidgets('shows points balance and confirms before buying', (tester) async {
    final api = await _pump(tester, _snapshot(points: 20));
    expect(
      find.descendant(
        of: find.byKey(const Key('pointsBalance')),
        matching: find.text('20'),
      ),
      findsOneWidget,
    );

    await tester.tap(find.byKey(const Key('buyUpgrade_5')));
    await tester.pumpAndSettle();
    expect(find.byKey(const Key('buyConfirmDialog')), findsOneWidget);
    expect(find.textContaining('Spend 8 points'), findsOneWidget);
    expect(api.boughtUpgrades, isEmpty);

    await tester.tap(find.byKey(const Key('confirmBuyButton')));
    await tester.pumpAndSettle();
    expect(api.boughtUpgrades.length, 1);
    expect(api.boughtUpgrades.single.upgradeId, 5);
    expect(api.boughtUpgrades.single.seasonId, 3);
  });

  testWidgets('explains insufficient points without buying', (tester) async {
    final api = await _pump(tester, _snapshot(points: 3));
    expect(find.byKey(const Key('insufficientPoints_5')), findsOneWidget);
    expect(find.textContaining('Need 5 more points'), findsOneWidget);

    await tester.tap(find.byKey(const Key('buyUpgrade_5')));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));
    expect(find.textContaining('Not enough points'), findsOneWidget);
    expect(find.byKey(const Key('buyConfirmDialog')), findsNothing);
    expect(api.boughtUpgrades, isEmpty);
  });
}
