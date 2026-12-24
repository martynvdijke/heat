import 'package:flutter/material.dart';

import '../services/ws_client.dart';
import '../theme/app_theme.dart';

String connectionLabel(WsStatus status) => switch (status) {
  WsStatus.connected => 'Connected',
  WsStatus.connecting => 'Connecting…',
  WsStatus.reconnecting => 'Reconnecting…',
  WsStatus.offline => 'Offline',
};

Color connectionColor(WsStatus status) => switch (status) {
  WsStatus.connected => AppTheme.stateRacing,
  WsStatus.connecting => AppTheme.statePaused,
  WsStatus.reconnecting => AppTheme.statePaused,
  WsStatus.offline => AppTheme.stateDnf,
};

IconData connectionIcon(WsStatus status) => switch (status) {
  WsStatus.connected => Icons.wifi,
  WsStatus.connecting => Icons.wifi_tethering,
  WsStatus.reconnecting => Icons.sync,
  WsStatus.offline => Icons.wifi_off,
};

/// Compact live-connection pill used in the home header.
class ConnectionStatusPill extends StatelessWidget {
  final WsStatus status;
  const ConnectionStatusPill({super.key, required this.status});

  @override
  Widget build(BuildContext context) {
    final color = connectionColor(status);
    final label = connectionLabel(status);
    return Semantics(
      container: true,
      label: 'Live connection: $label',
      excludeSemantics: true,
      child: Container(
        padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
        decoration: BoxDecoration(
          color: AppTheme.surface2,
          borderRadius: BorderRadius.circular(99),
          border: Border.all(color: color.withValues(alpha: 0.35)),
        ),
        child: Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            Container(
              width: 6,
              height: 6,
              decoration: BoxDecoration(color: color, shape: BoxShape.circle),
            ),
            const SizedBox(width: 6),
            Text(
              label.toUpperCase(),
              style: TextStyle(
                fontSize: 10,
                fontWeight: FontWeight.w800,
                letterSpacing: 1.0,
                color: color,
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// Slim status strip shown at the top of the live HUD.
class ConnectionBanner extends StatelessWidget {
  final WsStatus status;
  const ConnectionBanner({super.key, required this.status});

  @override
  Widget build(BuildContext context) {
    final color = connectionColor(status);
    final label = connectionLabel(status);
    return Semantics(
      container: true,
      label: 'Connection: $label',
      excludeSemantics: true,
      child: Container(
        padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 6),
        color: AppTheme.surface,
        child: Row(
          children: [
            Icon(connectionIcon(status), size: 14, color: color),
            const SizedBox(width: 6),
            Text(
              label.toUpperCase(),
              style: TextStyle(
                fontSize: 10,
                fontWeight: FontWeight.w800,
                letterSpacing: 1.2,
                color: color,
              ),
            ),
            const Spacer(),
            Text(
              status == WsStatus.connected ? 'LIVE TIMING' : 'WAITING FOR TIMING',
              style: const TextStyle(
                fontSize: 9,
                fontWeight: FontWeight.w700,
                letterSpacing: 0.8,
                color: AppTheme.textDim,
              ),
            ),
          ],
        ),
      ),
    );
  }
}
