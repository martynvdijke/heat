import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:wakelock_plus/wakelock_plus.dart';

import '../models/standing.dart';
import '../providers/ws_providers.dart';
import '../providers/session_providers.dart';
import '../services/ws_client.dart';
import '../theme/app_theme.dart';
import '../widgets/connection_status.dart';

class HudScreen extends ConsumerStatefulWidget {
  const HudScreen({super.key});
  @override
  ConsumerState<HudScreen> createState() => _HudScreenState();
}

class _HudScreenState extends ConsumerState<HudScreen>
    with SingleTickerProviderStateMixin {
  late AnimationController _pulse;
  String? _busyAction;

  @override
  void initState() {
    super.initState();
    unawaited(WakelockPlus.enable().catchError((Object _) {}));
    _pulse = AnimationController(
      vsync: this,
      duration: const Duration(milliseconds: 900),
    )..repeat(reverse: true);
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      ref.read(wsConnectionProvider).ensureStarted();
    });
  }

  @override
  void dispose() {
    unawaited(WakelockPlus.disable().catchError((Object _) {}));
    _pulse.dispose();
    super.dispose();
  }

  void _snack(String message) {
    if (!mounted) return;
    ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(message)));
  }

  Future<void> _raceAction(String action, {int? totalLaps}) async {
    if (_busyAction != null) return;
    setState(() => _busyAction = action);
    try {
      await ref
          .read(apiClientProvider)
          .postRaceAction(action, totalLaps: totalLaps);
    } catch (e) {
      _snack('Race action failed: $e');
    } finally {
      if (mounted) setState(() => _busyAction = null);
    }
  }

  Future<void> _startRace() async {
    if (_busyAction != null) return;
    final laps = await showDialog<int>(
      context: context,
      builder: (_) => const _LapChooserDialog(),
    );
    if (laps == null || !mounted) return;
    await _raceAction('start', totalLaps: laps);
  }

  Future<void> _stopRace() async {
    if (_busyAction != null) return;
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        backgroundColor: AppTheme.surface2,
        title: const Text('Stop race?'),
        content: const Text(
          'This ends the current race and publishes the results. It cannot be undone.',
          style: TextStyle(fontSize: 13, color: AppTheme.textSecondary),
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('Cancel'),
          ),
          TextButton(
            key: const Key('confirmStopButton'),
            onPressed: () => Navigator.pop(ctx, true),
            child: const Text(
              'Stop race',
              style: TextStyle(color: AppTheme.accent2, fontWeight: FontWeight.w800),
            ),
          ),
        ],
      ),
    );
    if (confirmed != true || !mounted) return;
    await _raceAction('stop');
  }

  Future<void> _pickFlag() async {
    if (_busyAction != null) return;
    final flag = await showDialog<String>(
      context: context,
      builder: (_) => const _FlagDialog(),
    );
    if (flag == null || !mounted) return;
    setState(() => _busyAction = 'flag');
    try {
      await ref.read(apiClientProvider).postFlag(flag);
    } catch (e) {
      _snack('Flag failed: $e');
    } finally {
      if (mounted) setState(() => _busyAction = null);
    }
  }

  @override
  Widget build(BuildContext context) {
    final live = ref.watch(liveProvider);
    final store = ref.watch(sessionStoreProvider);
    final isRD = store.isRaceDirector;
    final myId = store.playerRacerId;
    final rs = live.raceState;
    final standings = live.standings;
    final stateStr = rs?.state ?? 'unknown';
    final isRacing = stateStr == 'racing';

    final emptyHint = switch (live.connection) {
      WsStatus.connected => 'Connected — timing feed will appear here',
      WsStatus.connecting => 'Connecting to live timing…',
      WsStatus.reconnecting => 'Reconnecting to live timing…',
      WsStatus.offline => 'Offline — timing feed unavailable',
    };

    return Scaffold(
      backgroundColor: AppTheme.bg,
      appBar: AppBar(
        title: Row(
          children: [
            Container(
              width: 28,
              height: 28,
              decoration: BoxDecoration(
                color: AppTheme.accent,
                borderRadius: BorderRadius.circular(6),
              ),
              child: const Icon(
                Icons.leaderboard,
                size: 16,
                color: AppTheme.onAccent,
              ),
            ),
            const SizedBox(width: 10),
            const Text('LIVE RACE'),
            const SizedBox(width: 10),
            Container(width: 1, height: 14, color: AppTheme.borderStrong),
            const SizedBox(width: 10),
            Text(
              '${standings.length} RACERS',
              style: const TextStyle(
                fontSize: 10,
                fontWeight: FontWeight.w700,
                letterSpacing: 1.2,
                color: AppTheme.textDim,
              ),
            ),
          ],
        ),
      ),
      body: SafeArea(
        child: Column(
          children: [
            ConnectionBanner(
              key: const Key('hudConnectionStatus'),
              status: live.connection,
            ),
            // State banner + lap counter strip
            _RaceStateBanner(
              state: stateStr,
              flag: live.flag,
              elapsedMs: rs?.elapsedMs,
              pulse: _pulse,
            ),
            _LapStrip(
              current: rs?.currentLap,
              total: rs?.totalLaps,
              isRacing: isRacing,
            ),
            if (isRD)
              _RdControlBar(
                busy: _busyAction,
                onStart: _startRace,
                onPause: () => _raceAction('pause'),
                onResume: () => _raceAction('resume'),
                onStop: _stopRace,
                onFlag: _pickFlag,
              ),
            // Column header
            Container(
              padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
              color: AppTheme.bgElevated,
              child: Row(
                children: [
                  const SizedBox(
                    width: 36,
                    child: Text(
                      'POS',
                      style: TextStyle(
                        fontSize: 9,
                        fontWeight: FontWeight.w800,
                        letterSpacing: 1.0,
                        color: AppTheme.textDim,
                      ),
                    ),
                  ),
                  const SizedBox(width: 8),
                  const Expanded(
                    child: Text(
                      'DRIVER',
                      style: TextStyle(
                        fontSize: 9,
                        fontWeight: FontWeight.w800,
                        letterSpacing: 1.0,
                        color: AppTheme.textDim,
                      ),
                    ),
                  ),
                  SizedBox(
                    width: 36,
                    child: Text(
                      'LAP',
                      textAlign: TextAlign.center,
                      style: TextStyle(
                        fontSize: 9,
                        fontWeight: FontWeight.w800,
                        letterSpacing: 1.0,
                        color: AppTheme.textDim,
                      ),
                    ),
                  ),
                  const SizedBox(width: 8),
                  const SizedBox(
                    width: 76,
                    child: Text(
                      'GAP',
                      textAlign: TextAlign.right,
                      style: TextStyle(
                        fontSize: 9,
                        fontWeight: FontWeight.w800,
                        letterSpacing: 1.0,
                        color: AppTheme.textDim,
                      ),
                    ),
                  ),
                ],
              ),
            ),
            const Divider(height: 1),
            Expanded(
              key: const Key('hudLeaderboard'),
              child: standings.isEmpty
                  ? Center(
                      child: Semantics(
                        label: 'Waiting for standings. $emptyHint',
                        child: Column(
                          mainAxisSize: MainAxisSize.min,
                          children: [
                            Container(
                              width: 56,
                              height: 56,
                              decoration: BoxDecoration(
                                color: AppTheme.surface2,
                                borderRadius: BorderRadius.circular(14),
                                border: Border.all(color: AppTheme.borderCol),
                              ),
                              child: const Icon(
                                Icons.timer_outlined,
                                color: AppTheme.textDim,
                              ),
                            ),
                            const SizedBox(height: 12),
                            const Text(
                              'Waiting for standings',
                              style: TextStyle(
                                fontSize: 13,
                                fontWeight: FontWeight.w700,
                                color: AppTheme.textSecondary,
                              ),
                            ),
                            const SizedBox(height: 4),
                            Text(
                              emptyHint,
                              style: const TextStyle(
                                fontSize: 11,
                                color: AppTheme.textDim,
                              ),
                            ),
                          ],
                        ),
                      ),
                    )
                  : AnimatedListSwitcher(standings: standings, myId: myId),
            ),
          ],
        ),
      ),
    );
  }
}

/// Safely parses a `#rrggbb`, `#aarrggbb` or 3-digit hex car colour. Bad input
/// falls back to a muted neutral instead of throwing.
Color parseCarColor(String? raw, {Color fallback = AppTheme.textDim}) {
  if (raw == null) return fallback;
  var h = raw.trim();
  if (h.startsWith('#')) h = h.substring(1);
  if (h.length == 3) {
    h = h.split('').map((c) => '$c$c').join();
  }
  if (h.length == 6) h = 'FF$h';
  if (h.length != 8) return fallback;
  final value = int.tryParse(h, radix: 16);
  if (value == null) return fallback;
  return Color(value);
}

/// Animated reordering via AnimatedSwitcher keyed rows + implicit motion.
class AnimatedListSwitcher extends StatelessWidget {
  final List<Standing> standings;
  final int? myId;
  const AnimatedListSwitcher({
    super.key,
    required this.standings,
    required this.myId,
  });

  @override
  Widget build(BuildContext context) {
    return ListView.separated(
      itemCount: standings.length,
      separatorBuilder: (context, _) => const Divider(height: 1),
      itemBuilder: (context, i) {
        final s = standings[i];
        final isMe = myId != null && s.racerId == myId;
        final pos = s.position;
        final isPodium = pos <= 3;
        final color = parseCarColor(s.carColor);
        final gapLabel = s.gap.trim().isEmpty ? 'no gap' : s.gap.trim();
        return Semantics(
          container: true,
          label: 'Position $pos, ${s.name}, lap ${s.lap}, gap $gapLabel${isMe ? ', you' : ''}',
          excludeSemantics: true,
          child: AnimatedContainer(
            duration: const Duration(milliseconds: 320),
            curve: Curves.easeOutCubic,
            decoration: BoxDecoration(
              color: isMe
                  ? AppTheme.accent.withValues(alpha: 0.10)
                  : AppTheme.surface,
              border: isMe
                  ? const Border(
                      left: BorderSide(color: AppTheme.accent, width: 3),
                    )
                  : null,
            ),
            padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 10),
            child: Row(
              children: [
                // Pos badge
                Container(
                  width: 30,
                  height: 28,
                  alignment: Alignment.center,
                  decoration: BoxDecoration(
                    color: isPodium ? _podiumBg(pos) : AppTheme.surface2,
                    borderRadius: BorderRadius.circular(6),
                    border: Border.all(
                      color: isPodium ? _podiumBorder(pos) : AppTheme.borderCol,
                    ),
                  ),
                  child: Text(
                    '$pos',
                    style: TextStyle(
                      fontFeatures: const [FontFeature.tabularFigures()],
                      fontWeight: FontWeight.w900,
                      fontSize: 14,
                      letterSpacing: -0.3,
                      color: isPodium ? _podiumFg(pos) : AppTheme.textPrimary,
                    ),
                  ),
                ),
                const SizedBox(width: 10),
                if (s.carColor != null && s.carColor!.trim().isNotEmpty)
                  Container(
                    width: 10,
                    height: 10,
                    margin: const EdgeInsets.only(right: 8),
                    decoration: BoxDecoration(
                      color: color,
                      shape: BoxShape.circle,
                      border: Border.all(color: AppTheme.borderStrong, width: 1),
                      boxShadow: [
                        BoxShadow(
                          color: color.withValues(alpha: 0.5),
                          blurRadius: 6,
                        ),
                      ],
                    ),
                  ),
                Expanded(
                  child: Text(
                    s.name,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: TextStyle(
                      fontSize: 13,
                      fontWeight: isMe ? FontWeight.w800 : FontWeight.w600,
                      color: AppTheme.textPrimary,
                      letterSpacing: 0.1,
                    ),
                  ),
                ),
                const SizedBox(width: 8),
                Container(
                  width: 36,
                  height: 26,
                  alignment: Alignment.center,
                  decoration: BoxDecoration(
                    color: AppTheme.surface2,
                    borderRadius: BorderRadius.circular(6),
                    border: Border.all(color: AppTheme.borderCol),
                  ),
                  child: Text(
                    'L${s.lap}',
                    style: const TextStyle(
                      fontSize: 11,
                      fontWeight: FontWeight.w800,
                      fontFeatures: [FontFeature.tabularFigures()],
                      letterSpacing: 0.4,
                      color: AppTheme.textSecondary,
                    ),
                  ),
                ),
                const SizedBox(width: 10),
                SizedBox(width: 76, child: _GapCell(gap: s.gap)),
                if (isMe) ...[
                  const SizedBox(width: 8),
                  Container(
                    padding: const EdgeInsets.symmetric(
                      horizontal: 6,
                      vertical: 3,
                    ),
                    decoration: BoxDecoration(
                      color: AppTheme.accent,
                      borderRadius: BorderRadius.circular(99),
                    ),
                    child: const Text(
                      'YOU',
                      style: TextStyle(
                        fontSize: 9,
                        fontWeight: FontWeight.w900,
                        letterSpacing: 0.8,
                        color: AppTheme.onAccent,
                      ),
                    ),
                  ),
                ],
              ],
            ),
          ),
        );
      },
    );
  }

  Color _podiumBg(int pos) {
    switch (pos) {
      case 1:
        return AppTheme.podiumGold.withValues(alpha: 0.18);
      case 2:
        return AppTheme.podiumSilver.withValues(alpha: 0.16);
      case 3:
        return AppTheme.podiumBronze.withValues(alpha: 0.16);
      default:
        return AppTheme.surface2;
    }
  }

  Color _podiumBorder(int pos) {
    switch (pos) {
      case 1:
        return AppTheme.podiumGold.withValues(alpha: 0.45);
      case 2:
        return AppTheme.podiumSilver.withValues(alpha: 0.45);
      case 3:
        return AppTheme.podiumBronze.withValues(alpha: 0.45);
      default:
        return AppTheme.borderCol;
    }
  }

  Color _podiumFg(int pos) {
    switch (pos) {
      case 1:
        return AppTheme.podiumGold;
      case 2:
        return const Color(0xFFE8EEF1);
      case 3:
        return AppTheme.podiumBronzeFg;
      default:
        return AppTheme.textPrimary;
    }
  }
}

class _GapCell extends StatelessWidget {
  final String gap;
  const _GapCell({required this.gap});
  @override
  Widget build(BuildContext context) {
    final trimmed = gap.trim();
    final isLead = trimmed.toUpperCase() == 'LEAD';
    if (trimmed.isEmpty) {
      return const Text(
        '—',
        textAlign: TextAlign.right,
        style: TextStyle(color: AppTheme.textDim, fontSize: 12),
      );
    }
    if (isLead) {
      return Container(
        alignment: Alignment.centerRight,
        child: Container(
          padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 3),
          decoration: BoxDecoration(
            color: AppTheme.stateRacing.withValues(alpha: 0.14),
            borderRadius: BorderRadius.circular(99),
            border: Border.all(
              color: AppTheme.stateRacing.withValues(alpha: 0.28),
            ),
          ),
          child: const Text(
            'LEAD',
            style: TextStyle(
              fontSize: 10,
              fontWeight: FontWeight.w900,
              letterSpacing: 0.8,
              color: AppTheme.stateRacing,
            ),
          ),
        ),
      );
    }
    // normalize +N display tabular
    return Text(
      trimmed,
      textAlign: TextAlign.right,
      style: const TextStyle(
        fontSize: 12,
        fontWeight: FontWeight.w700,
        fontFeatures: [FontFeature.tabularFigures()],
        color: AppTheme.textSecondary,
      ),
    );
  }
}

/// Race-director controls. Every button is at least 48dp tall and disabled
/// while an action is in flight, so double taps cannot post twice.
class _RdControlBar extends StatelessWidget {
  final String? busy;
  final VoidCallback onStart;
  final VoidCallback onPause;
  final VoidCallback onResume;
  final VoidCallback onStop;
  final VoidCallback onFlag;

  const _RdControlBar({
    required this.busy,
    required this.onStart,
    required this.onPause,
    required this.onResume,
    required this.onStop,
    required this.onFlag,
  });

  @override
  Widget build(BuildContext context) {
    final idle = busy == null;
    return Container(
      key: const Key('hudRdControls'),
      width: double.infinity,
      padding: const EdgeInsets.fromLTRB(12, 8, 12, 10),
      decoration: const BoxDecoration(
        color: AppTheme.bgElevated,
        border: Border(bottom: BorderSide(color: AppTheme.borderCol)),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          const Text(
            'RACE CONTROL',
            style: TextStyle(
              fontSize: 9,
              fontWeight: FontWeight.w800,
              letterSpacing: 1.4,
              color: AppTheme.textDim,
            ),
          ),
          const SizedBox(height: 6),
          Wrap(
            spacing: 8,
            runSpacing: 8,
            children: [
              _RdActionButton(
                key: const Key('rdStart'),
                icon: Icons.play_arrow,
                label: 'Start',
                color: AppTheme.accent,
                loading: busy == 'start',
                onPressed: idle ? onStart : null,
              ),
              _RdActionButton(
                key: const Key('rdPause'),
                icon: Icons.pause,
                label: 'Pause',
                color: AppTheme.statePaused,
                loading: busy == 'pause',
                onPressed: idle ? onPause : null,
              ),
              _RdActionButton(
                key: const Key('rdResume'),
                icon: Icons.play_circle_outline,
                label: 'Resume',
                color: AppTheme.stateRacing,
                loading: busy == 'resume',
                onPressed: idle ? onResume : null,
              ),
              _RdActionButton(
                key: const Key('rdStop'),
                icon: Icons.stop,
                label: 'Stop',
                color: AppTheme.accent2,
                loading: busy == 'stop',
                onPressed: idle ? onStop : null,
              ),
              _RdActionButton(
                key: const Key('rdFlag'),
                icon: Icons.flag,
                label: 'Flag',
                color: AppTheme.textPrimary,
                loading: busy == 'flag',
                onPressed: idle ? onFlag : null,
              ),
            ],
          ),
        ],
      ),
    );
  }
}

class _RdActionButton extends StatelessWidget {
  final IconData icon;
  final String label;
  final Color color;
  final bool loading;
  final VoidCallback? onPressed;

  const _RdActionButton({
    super.key,
    required this.icon,
    required this.label,
    required this.color,
    required this.loading,
    required this.onPressed,
  });

  @override
  Widget build(BuildContext context) {
    return OutlinedButton(
      onPressed: onPressed,
      style: OutlinedButton.styleFrom(
        minimumSize: const Size(72, 48),
        padding: const EdgeInsets.symmetric(horizontal: 10),
        foregroundColor: color,
        side: BorderSide(color: color.withValues(alpha: 0.40)),
        shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(8)),
      ),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          if (loading)
            SizedBox(
              width: 14,
              height: 14,
              child: CircularProgressIndicator(strokeWidth: 2, color: color),
            )
          else
            Icon(icon, size: 16, color: color),
          const SizedBox(width: 6),
          Text(
            label,
            style: TextStyle(
              fontSize: 11,
              fontWeight: FontWeight.w800,
              letterSpacing: 0.6,
              color: color,
            ),
          ),
        ],
      ),
    );
  }
}

class _LapChooserDialog extends StatefulWidget {
  const _LapChooserDialog();

  @override
  State<_LapChooserDialog> createState() => _LapChooserDialogState();
}

class _LapChooserDialogState extends State<_LapChooserDialog> {
  int _laps = 10;
  static const _presets = [5, 10, 15, 20, 25, 30];

  @override
  Widget build(BuildContext context) {
    return AlertDialog(
      key: const Key('lapsDialog'),
      backgroundColor: AppTheme.surface2,
      title: const Text('Start race'),
      content: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          const Text(
            'How many laps?',
            style: TextStyle(fontSize: 12, color: AppTheme.textSecondary),
          ),
          const SizedBox(height: 12),
          Wrap(
            spacing: 8,
            runSpacing: 8,
            children: [
              for (final n in _presets)
                ChoiceChip(
                  key: Key('lapOption_$n'),
                  label: Text('$n'),
                  selected: _laps == n,
                  showCheckmark: false,
                  selectedColor: AppTheme.accent,
                  backgroundColor: AppTheme.surface3,
                  side: const BorderSide(color: AppTheme.borderCol),
                  labelStyle: TextStyle(
                    fontSize: 12,
                    fontWeight: FontWeight.w800,
                    color: _laps == n ? AppTheme.onAccent : AppTheme.textSecondary,
                  ),
                  onSelected: (_) => setState(() => _laps = n),
                ),
            ],
          ),
        ],
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('Cancel'),
        ),
        ElevatedButton(
          key: const Key('lapsConfirmButton'),
          onPressed: () => Navigator.pop(context, _laps),
          child: const Text('START RACE'),
        ),
      ],
    );
  }
}

class _FlagOption {
  final String value;
  final String label;
  final IconData icon;
  final Color color;
  const _FlagOption(this.value, this.label, this.icon, this.color);
}

class _FlagDialog extends StatelessWidget {
  const _FlagDialog();

  static const _options = [
    _FlagOption('green', 'Green flag', Icons.flag, AppTheme.stateRacing),
    _FlagOption('yellow', 'Yellow flag', Icons.warning_amber, AppTheme.statePaused),
    _FlagOption('red', 'Red flag', Icons.dangerous, AppTheme.stateDnf),
    _FlagOption('safety', 'Safety car', Icons.directions_car, AppTheme.accent),
    _FlagOption('chequered', 'Chequered flag', Icons.sports_score, AppTheme.textPrimary),
    _FlagOption('blue', 'Blue flag', Icons.flag_outlined, AppTheme.accentBlue),
    _FlagOption('clear', 'Clear flag', Icons.clear_all, AppTheme.textDim),
  ];

  @override
  Widget build(BuildContext context) {
    return SimpleDialog(
      backgroundColor: AppTheme.surface2,
      title: const Text('Race flag', style: TextStyle(fontSize: 15, fontWeight: FontWeight.w800)),
      children: [
        for (final o in _options)
          SimpleDialogOption(
            key: Key('flagOption_${o.value}'),
            padding: const EdgeInsets.symmetric(horizontal: 20),
            onPressed: () => Navigator.pop(context, o.value),
            child: SizedBox(
              height: 48,
              child: Row(
                children: [
                  Icon(o.icon, size: 18, color: o.color),
                  const SizedBox(width: 12),
                  Text(
                    o.label,
                    style: const TextStyle(
                      fontSize: 13,
                      fontWeight: FontWeight.w600,
                      color: AppTheme.textPrimary,
                    ),
                  ),
                ],
              ),
            ),
          ),
      ],
    );
  }
}

class _RaceStateBanner extends StatelessWidget {
  final String state;
  final String? flag;
  final int? elapsedMs;
  final AnimationController pulse;
  const _RaceStateBanner({
    required this.state,
    required this.flag,
    required this.elapsedMs,
    required this.pulse,
  });
  @override
  Widget build(BuildContext context) {
    final lc = state.toLowerCase();
    final isRacing = lc == 'racing';
    final isPaused = lc == 'paused';
    final bg = AppTheme.stateBg(lc);
    final fg = AppTheme.stateColor(lc);
    return AnimatedContainer(
      duration: const Duration(milliseconds: 300),
      padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
      decoration: BoxDecoration(
        color: bg,
        border: Border(bottom: BorderSide(color: fg.withValues(alpha: 0.22))),
      ),
      child: Row(
        children: [
          Semantics(
            container: true,
            label: 'Race state: $lc',
            excludeSemantics: true,
            child: Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                if (isRacing)
                  FadeTransition(
                    opacity: Tween(begin: 0.5, end: 1.0).animate(
                      CurvedAnimation(parent: pulse, curve: Curves.easeInOut),
                    ),
                    child: Container(
                      width: 8,
                      height: 8,
                      decoration: BoxDecoration(
                        color: AppTheme.stateRacing,
                        shape: BoxShape.circle,
                        boxShadow: [
                          BoxShadow(
                            color: AppTheme.stateRacing.withValues(alpha: 0.6),
                            blurRadius: 8,
                          ),
                        ],
                      ),
                    ),
                  )
                else
                  Container(
                    width: 8,
                    height: 8,
                    decoration: BoxDecoration(color: fg, shape: BoxShape.circle),
                  ),
                const SizedBox(width: 10),
                Text(
                  state.toUpperCase(),
                  style: TextStyle(
                    fontSize: 12,
                    fontWeight: FontWeight.w900,
                    letterSpacing: 1.4,
                    color: fg,
                  ),
                ),
              ],
            ),
          ),
          if (flag != null && flag!.isNotEmpty) ...[
            const SizedBox(width: 10),
            Container(
              padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
              decoration: BoxDecoration(
                color: AppTheme.surface2,
                borderRadius: BorderRadius.circular(99),
                border: Border.all(color: AppTheme.borderCol),
              ),
              child: Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  const Icon(
                    Icons.flag,
                    size: 12,
                    color: AppTheme.textSecondary,
                  ),
                  const SizedBox(width: 4),
                  Text(
                    flag!,
                    style: const TextStyle(
                      fontSize: 11,
                      fontWeight: FontWeight.w700,
                      color: AppTheme.textSecondary,
                    ),
                  ),
                ],
              ),
            ),
          ],
          const Spacer(),
          if (elapsedMs != null)
            _LiveElapsed(elapsedMs: elapsedMs!, running: isRacing),
          if (isPaused) ...[
            const SizedBox(width: 8),
            Container(width: 1, height: 14, color: fg.withValues(alpha: 0.3)),
            const SizedBox(width: 8),
            Icon(Icons.pause, size: 14, color: fg),
          ],
        ],
      ),
    );
  }
}

/// Displays the race clock; between server frames it ticks locally every second
/// while the race is running.
class _LiveElapsed extends StatefulWidget {
  final int elapsedMs;
  final bool running;
  const _LiveElapsed({required this.elapsedMs, required this.running});

  @override
  State<_LiveElapsed> createState() => _LiveElapsedState();
}

class _LiveElapsedState extends State<_LiveElapsed> {
  Timer? _timer;
  late int _baseMs;
  int _ticks = 0;

  @override
  void initState() {
    super.initState();
    _baseMs = widget.elapsedMs;
    _syncTimer();
  }

  @override
  void didUpdateWidget(covariant _LiveElapsed oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.elapsedMs != widget.elapsedMs ||
        oldWidget.running != widget.running) {
      _baseMs = widget.elapsedMs;
      _ticks = 0;
    }
    if (oldWidget.running != widget.running) _syncTimer();
  }

  void _syncTimer() {
    _timer?.cancel();
    _timer = null;
    if (widget.running) {
      _timer = Timer.periodic(const Duration(seconds: 1), (_) {
        if (mounted) setState(() => _ticks++);
      });
    }
  }

  @override
  void dispose() {
    _timer?.cancel();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final ms = _baseMs + (widget.running ? _ticks * 1000 : 0);
    return Text(
      _fmtElapsed(ms),
      style: const TextStyle(
        fontSize: 11,
        fontWeight: FontWeight.w700,
        fontFeatures: [FontFeature.tabularFigures()],
        letterSpacing: 0.6,
        color: AppTheme.textDim,
      ),
    );
  }

  String _fmtElapsed(int ms) {
    final s = ms ~/ 1000;
    final m = s ~/ 60;
    final sec = s % 60;
    final tenths = (ms % 1000) ~/ 100;
    return '${m.toString().padLeft(2, '0')}:${sec.toString().padLeft(2, '0')}.$tenths';
  }
}

class _LapStrip extends StatelessWidget {
  final int? current;
  final int? total;
  final bool isRacing;
  const _LapStrip({
    required this.current,
    required this.total,
    required this.isRacing,
  });
  @override
  Widget build(BuildContext context) {
    final lapText = (current == null || total == null)
        ? '-- / --'
        : '${current.toString().padLeft(2, '0')} / ${total.toString().padLeft(2, '0')}';
    final progress = (current != null && total != null && total! > 0)
        ? (current! / total!).clamp(0.0, 1.0)
        : 0.0;
    return Semantics(
      container: true,
      label: current == null || total == null
          ? 'Lap count unavailable'
          : 'Lap $current of $total',
      excludeSemantics: true,
      child: Container(
        padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
        color: AppTheme.surface,
        child: Row(
          children: [
            const Text(
              'LAP',
              style: TextStyle(
                fontSize: 10,
                fontWeight: FontWeight.w800,
                letterSpacing: 1.4,
                color: AppTheme.textDim,
              ),
            ),
            const SizedBox(width: 10),
            Text(
              lapText,
              style: const TextStyle(
                fontSize: 18,
                fontWeight: FontWeight.w900,
                fontFeatures: [FontFeature.tabularFigures()],
                letterSpacing: 0.6,
                color: AppTheme.textPrimary,
              ),
            ),
            const SizedBox(width: 12),
            Expanded(
              child: ClipRRect(
                borderRadius: BorderRadius.circular(99),
                child: SizedBox(
                  height: 6,
                  child: LinearProgressIndicator(
                    value: progress,
                    backgroundColor: AppTheme.surface3,
                    valueColor: AlwaysStoppedAnimation(
                      isRacing ? AppTheme.accent : AppTheme.textDim,
                    ),
                  ),
                ),
              ),
            ),
            const SizedBox(width: 10),
            Text(
              '${(progress * 100).toStringAsFixed(0)}%',
              style: const TextStyle(
                fontSize: 11,
                fontWeight: FontWeight.w700,
                fontFeatures: [FontFeature.tabularFigures()],
                color: AppTheme.textDim,
              ),
            ),
          ],
        ),
      ),
    );
  }
}
