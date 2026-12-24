import 'package:flutter/material.dart';

/// App-wide navigator handle so services (such as the API client's 401
/// handler) can send the user back to onboarding without a BuildContext.
final GlobalKey<NavigatorState> appNavigatorKey = GlobalKey<NavigatorState>();

/// App-wide messenger handle so background events (expired session, push
/// banners) can show a snackbar above whatever screen is visible.
final GlobalKey<ScaffoldMessengerState> appMessengerKey =
    GlobalKey<ScaffoldMessengerState>();

/// A screen a notification asked to open before a session was ready. It is
/// consumed once the next successful sign-in lands on the home screen.
String? pendingPushRoute;

/// Maps a push payload's data map to the screen it should open.
///
/// Known server payloads: `round_final` (standings), `race_winner` / `podium`
/// (standings), `test` (home). A payload may also carry an explicit `route`.
String pushRouteForData(Map<String, dynamic> data) {
  final explicit = (data['route'] ?? '').toString().trim();
  if (explicit.startsWith('/')) return explicit;
  final type = (data['type'] ?? '').toString().toLowerCase();
  if (type.contains('round') ||
      type.contains('result') ||
      type.contains('winner') ||
      type.contains('podium') ||
      type.contains('standing')) {
    return '/standings';
  }
  if (type.contains('live') ||
      type.contains('flag') ||
      type.contains('race') ||
      type.contains('start') ||
      type.contains('safety')) {
    return '/hud';
  }
  return '/home';
}

/// Returns the pending notification route (if any) for a post-login jump and
/// clears it so it is only used once.
String consumePostLoginRoute() {
  final route = pendingPushRoute ?? '/home';
  pendingPushRoute = null;
  return route;
}
