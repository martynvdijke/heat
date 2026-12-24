import 'dart:async';

import 'package:firebase_messaging/firebase_messaging.dart';
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'app_navigator.dart';
import 'src/telemetry/telemetry.dart';
import 'theme/app_theme.dart';
import 'services/session_store.dart';
import 'providers/session_providers.dart';
import 'providers/push_providers.dart';
import 'src/notifications/push_service.dart';
import 'screens/onboarding_screen.dart';
import 'screens/home_screen.dart';
import 'screens/hud_screen.dart';
import 'screens/snapshot_screen.dart';
import 'screens/standings_screen.dart';
import 'screens/upgrades_screen.dart';
import 'screens/settings_screen.dart';

class HeatApp extends ConsumerWidget {
  final SessionStore store;
  const HeatApp({super.key, required this.store});

  /// One messenger key for the whole app, so a push that arrives while the app
  /// is open can show a banner above whatever screen is visible.
  static final GlobalKey<ScaffoldMessengerState> messengerKey = appMessengerKey;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final hasBase = store.baseUrl != null && store.baseUrl!.isNotEmpty;
    final authed = store.isRaceDirector || store.isPlayer;
    return ProviderScope(
      overrides: [sessionStoreProvider.overrideWithValue(store)],
      child: _PushBootstrap(
        child: _TelemetryBootstrap(
          baseUrl: store.baseUrl,
          child: MaterialApp(
            title: 'Heat',
            theme: AppTheme.dark,
            debugShowCheckedModeBanner: false,
            scaffoldMessengerKey: appMessengerKey,
            navigatorKey: appNavigatorKey,
            initialRoute: (hasBase && authed) ? '/home' : '/onboarding',
            routes: {
              '/onboarding': (_) => const OnboardingScreen(),
              '/home': (_) => const HomeScreen(),
              '/hud': (_) => const HudScreen(),
              '/snapshot': (_) => const SnapshotScreen(),
              '/standings': (_) => const StandingsScreen(),
              '/upgrades': (_) => const UpgradesScreen(),
              '/settings': (_) => const SettingsScreen(),
            },
          ),
        ),
      ),
    );
  }
}

/// Restores Firebase for a device that already had notifications on, shows
/// foreground messages as an in-app banner, and routes notification taps to
/// the right screen. It never blocks startup and never throws when the server
/// has no push configuration.
class _PushBootstrap extends ConsumerStatefulWidget {
  const _PushBootstrap({required this.child});

  final Widget child;

  @override
  ConsumerState<_PushBootstrap> createState() => _PushBootstrapState();
}

class _PushBootstrapState extends ConsumerState<_PushBootstrap> {
  StreamSubscription<RemoteMessage>? _foreground;
  StreamSubscription<RemoteMessage>? _opened;
  String? _lastHandledId;

  @override
  void initState() {
    super.initState();
    final service = ref.read(pushServiceProvider);
    // Subscribed up front: the stream stays silent until Firebase starts, so a
    // login that happens later in the session is still displayed in-app.
    _foreground = service.foregroundMessages.listen(_showBanner);
    _opened = service.openedMessages.listen(_handleOpened);
    unawaited(_restore(service));
  }

  Future<void> _restore(PushService service) async {
    // prepare() only starts Firebase when notifications were already on, so
    // this is safe before sign-in and lets a notification tap that launched
    // the app route to its screen (or queue the route until sign-in).
    await service.prepare();
    final initial = await service.initialMessage();
    if (initial != null) _handleOpened(initial);
    // For a signed-in device, enable notifications once when the user has not
    // made a choice yet; an explicit opt-out is respected without prompting.
    final store = ref.read(sessionStoreProvider);
    if (store.isRaceDirector || store.isPlayer) {
      await service.ensureEnabled();
    }
  }

  void _handleOpened(RemoteMessage message) {
    final id = message.messageId;
    if (id != null && id == _lastHandledId) return;
    _lastHandledId = id;
    pendingPushRoute = pushRouteForData(message.data);
    _consumePendingRoute();
  }

  void _consumePendingRoute() {
    final route = pendingPushRoute;
    if (route == null) return;
    final store = ref.read(sessionStoreProvider);
    final ready = store.baseUrl != null &&
        store.baseUrl!.isNotEmpty &&
        (store.isRaceDirector || store.isPlayer);
    if (!ready) return;
    final nav = appNavigatorKey.currentState;
    if (nav == null) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted) _consumePendingRoute();
      });
      return;
    }
    pendingPushRoute = null;
    nav.pushNamed(route);
  }

  void _showBanner(RemoteMessage message) {
    final notification = message.notification;
    final title = notification?.title ?? '';
    final body = notification?.body ?? '';
    if (title.isEmpty && body.isEmpty) return;
    appMessengerKey.currentState?.showSnackBar(
      SnackBar(
        content: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          mainAxisSize: MainAxisSize.min,
          children: [
            if (title.isNotEmpty)
              Text(title, style: const TextStyle(fontWeight: FontWeight.w700)),
            if (body.isNotEmpty) Text(body),
          ],
        ),
      ),
    );
  }

  @override
  void dispose() {
    _foreground?.cancel();
    _opened?.cancel();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => widget.child;
}

/// Kicks off telemetry once, without blocking the first frame and without
/// ever throwing when the server is unreachable.
class _TelemetryBootstrap extends StatefulWidget {
  const _TelemetryBootstrap({required this.baseUrl, required this.child});

  final String? baseUrl;
  final Widget child;

  @override
  State<_TelemetryBootstrap> createState() => _TelemetryBootstrapState();
}

class _TelemetryBootstrapState extends State<_TelemetryBootstrap> {
  @override
  void initState() {
    super.initState();
    final baseUrl = widget.baseUrl;
    if (baseUrl != null && baseUrl.trim().isNotEmpty) {
      unawaited(
        Telemetry.instance.startFromServer(baseUrl).catchError((Object _) {}),
      );
    }
  }

  @override
  Widget build(BuildContext context) => widget.child;
}
