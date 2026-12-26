import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import '../providers/ws_providers.dart';
import '../theme/app_theme.dart';
import '../widgets/connection_status.dart';

class HomeScreen extends ConsumerStatefulWidget {
  const HomeScreen({super.key});

  @override
  ConsumerState<HomeScreen> createState() => _HomeScreenState();
}

class _HomeScreenState extends ConsumerState<HomeScreen> {
  @override
  void initState() {
    super.initState();
    // The shared socket starts with the home screen and keeps running while
    // the user moves between screens. Defer until after the first frame:
    // starting the socket updates liveProvider, which Riverpod forbids during
    // a widget lifecycle callback.
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      ref.read(wsConnectionProvider).ensureStarted();
    });
  }

  @override
  Widget build(BuildContext context) {
    final connection = ref.watch(liveProvider.select((s) => s.connection));
    return Scaffold(
      body: SafeArea(
        child: CustomScrollView(
          slivers: [
            SliverToBoxAdapter(
              child: Container(
                padding: const EdgeInsets.fromLTRB(20, 24, 20, 20),
                decoration: const BoxDecoration(
                  color: AppTheme.bg,
                  border: Border(bottom: BorderSide(color: AppTheme.borderCol)),
                ),
                child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                  Row(children: [
                    Container(
                      width: 36, height: 36,
                      decoration: BoxDecoration(
                        color: AppTheme.accent,
                        borderRadius: BorderRadius.circular(8),
                      ),
                      child: const Icon(Icons.flag, size: 20, color: AppTheme.onAccent),
                    ),
                    const SizedBox(width: 10),
                    const Text('HEAT', style: TextStyle(fontSize: 20, fontWeight: FontWeight.w900, letterSpacing: 2.5, color: AppTheme.textPrimary)),
                    const SizedBox(width: 10),
                    Container(width: 1, height: 18, color: AppTheme.borderStrong),
                    const SizedBox(width: 10),
                    const Text('RACE CONTROL', style: TextStyle(fontSize: 10, fontWeight: FontWeight.w700, letterSpacing: 2.0, color: AppTheme.textDim)),
                    const Spacer(),
                    ConnectionStatusPill(
                      key: const Key('homeConnectionStatus'),
                      status: connection,
                    ),
                  ]),
                  const SizedBox(height: 16),
                  const Text('Companion', style: TextStyle(fontSize: 11, fontWeight: FontWeight.w700, letterSpacing: 2.2, color: AppTheme.textDim)),
                  const SizedBox(height: 4),
                  Text('Telemetry & timing', style: Theme.of(context).textTheme.headlineMedium?.copyWith(fontSize: 22)),
                ]),
              ),
            ),
            SliverPadding(
              padding: const EdgeInsets.fromLTRB(16, 16, 16, 24),
              sliver: SliverList.list(children: [
                _NavCard(
                  accent: AppTheme.accent,
                  icon: Icons.sports_score,
                  title: 'LIVE RACE HUD',
                  subtitle: 'Leaderboard · laps · gaps · flag',
                  hint: 'HUD',
                  onTap: () => Navigator.pushNamed(context, '/hud'),
                ),
                const SizedBox(height: 10),
                _NavCard(
                  accent: AppTheme.accentTeal,
                  icon: Icons.camera_alt_outlined,
                  title: 'ROUND SNAPSHOT',
                  subtitle: 'Capture & submit results',
                  hint: 'SHOT',
                  onTap: () => Navigator.pushNamed(context, '/snapshot'),
                ),
                const SizedBox(height: 10),
                _NavCard(
                  key: const Key('navStandings'),
                  accent: AppTheme.accentPurple,
                  icon: Icons.leaderboard_outlined,
                  title: 'STANDINGS & STATS',
                  subtitle: 'Seasons · charts · .ics export',
                  hint: 'PTS',
                  onTap: () => Navigator.pushNamed(context, '/standings'),
                ),
                const SizedBox(height: 10),
                _NavCard(
                  key: const Key('navUpgrades'),
                  accent: AppTheme.accentBlue,
                  icon: Icons.style_outlined,
                  title: 'UPGRADE CARDS',
                  subtitle: 'Owned · equip · buy',
                  hint: 'CARDS',
                  onTap: () => Navigator.pushNamed(context, '/upgrades'),
                ),
                const SizedBox(height: 10),
                _NavCard(
                  accent: AppTheme.textDim,
                  icon: Icons.settings_outlined,
                  title: 'SETTINGS',
                  subtitle: 'Server · legal · delete account',
                  hint: 'CFG',
                  onTap: () => Navigator.pushNamed(context, '/settings'),
                  muted: true,
                ),
                const SizedBox(height: 24),
                Container(
                  padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
                  decoration: BoxDecoration(color: AppTheme.surface, borderRadius: BorderRadius.circular(8), border: Border.all(color: AppTheme.borderCol)),
                  child: Row(children: [
                    const Icon(Icons.info_outline, size: 14, color: AppTheme.textDim),
                    const SizedBox(width: 8),
                    Expanded(child: Text('All data comes from the configured server. Check Settings if you are offline.', style: Theme.of(context).textTheme.bodySmall)),
                  ]),
                ),
              ]),
            ),
          ],
        ),
      ),
    );
  }
}

class _NavCard extends StatelessWidget {
  final Color accent;
  final IconData icon;
  final String title;
  final String subtitle;
  final String hint;
  final VoidCallback onTap;
  final bool muted;
  const _NavCard({super.key, required this.accent, required this.icon, required this.title, required this.subtitle, required this.hint, required this.onTap, this.muted = false});

  @override
  Widget build(BuildContext context) {
    return Semantics(
      button: true,
      label: '$title. $subtitle',
      excludeSemantics: true,
      child: Material(
        color: AppTheme.surface2,
        borderRadius: BorderRadius.circular(AppTheme.radiusMd),
        clipBehavior: Clip.antiAlias,
        child: InkWell(
          onTap: onTap,
          splashColor: accent.withValues(alpha: 0.16),
          highlightColor: accent.withValues(alpha: 0.07),
          child: Container(
            constraints: const BoxConstraints(minHeight: 48),
            padding: const EdgeInsets.all(16),
            decoration: BoxDecoration(
              borderRadius: BorderRadius.circular(AppTheme.radiusMd),
              border: Border.all(color: AppTheme.borderCol),
            ),
            child: Row(children: [
              Container(
                width: 44, height: 44,
                decoration: BoxDecoration(
                  color: muted ? AppTheme.surface3 : accent.withValues(alpha: 0.14),
                  borderRadius: BorderRadius.circular(10),
                  border: Border.all(color: muted ? AppTheme.borderCol : accent.withValues(alpha: 0.22)),
                ),
                child: Icon(icon, size: 20, color: muted ? AppTheme.textDim : accent),
              ),
              const SizedBox(width: 14),
              Expanded(child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                Text(title, style: const TextStyle(fontSize: 13, fontWeight: FontWeight.w800, letterSpacing: 1.0, color: AppTheme.textPrimary)),
                const SizedBox(height: 2),
                Text(subtitle, style: const TextStyle(fontSize: 12, color: AppTheme.textSecondary)),
              ])),
              Container(
                padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
                decoration: BoxDecoration(color: AppTheme.bgElevated, borderRadius: BorderRadius.circular(6), border: Border.all(color: AppTheme.borderCol)),
                child: Text(hint, style: const TextStyle(fontSize: 9, fontWeight: FontWeight.w800, letterSpacing: 1.0, color: AppTheme.textDim)),
              ),
              const SizedBox(width: 8),
              const Icon(Icons.chevron_right, size: 18, color: AppTheme.textDim),
            ]),
          ),
        ),
      ),
    );
  }
}
