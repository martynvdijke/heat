import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'session_providers.dart';
import '../models/racer.dart';
import '../models/racer_stats.dart';
import '../models/round_snapshot.dart';
import '../models/season.dart';
import '../models/upgrade.dart';

/// Owned + available upgrade cards together with the current season id used
/// when buying a card.
class UpgradesSnapshot {
  final int seasonId;
  final int points;
  final MyUpgrades upgrades;
  const UpgradesSnapshot({
    required this.seasonId,
    this.points = 0,
    required this.upgrades,
  });
}

int _pointsFromMe(Map<String, dynamic> me) {
  final standing = me['standing'];
  if (standing is Map && standing['points'] is num) {
    return (standing['points'] as num).toInt();
  }
  final stats = me['stats'];
  if (stats is Map && stats['points'] is num) {
    return (stats['points'] as num).toInt();
  }
  return 0;
}

// The screens show their own error state with a Retry action, so disable
// Riverpod's automatic retry: otherwise the failure stays in a retrying
// loading state instead of showing the error immediately.
Duration? _noAutoRetry(int retryCount, Object error) => null;

final myUpgradesProvider = FutureProvider<UpgradesSnapshot>((ref) async {
  final api = ref.watch(apiClientProvider);
  final meFuture = api.fetchMe();
  final upgradesFuture = api.fetchMyUpgrades();
  final me = await meFuture;
  final upgrades = await upgradesFuture;
  final season = me['season'];
  final seasonId = season is Map ? (season['id'] as num?)?.toInt() ?? 0 : 0;
  return UpgradesSnapshot(
    seasonId: seasonId,
    points: _pointsFromMe(me),
    upgrades: upgrades,
  );
}, retry: _noAutoRetry);

final racersProvider = FutureProvider<List<Racer>>(
  (ref) => ref.watch(apiClientProvider).fetchRacers(),
  retry: _noAutoRetry,
);
final seasonsProvider = FutureProvider<List<Season>>(
  (ref) => ref.watch(apiClientProvider).fetchSeasons(),
  retry: _noAutoRetry,
);
final racerStatsListProvider = FutureProvider<List<RacerStats>>(
  (ref) => ref.watch(apiClientProvider).fetchRacerStatsList(),
  retry: _noAutoRetry,
);
final seasonRoundsProvider = FutureProvider.family<List<RoundSnapshot>, int>(
  (ref, seasonId) =>
      ref.watch(apiClientProvider).fetchRoundsForSeason(seasonId),
  retry: _noAutoRetry,
);
