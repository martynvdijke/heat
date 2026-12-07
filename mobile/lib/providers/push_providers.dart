import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../src/notifications/push_service.dart';
import 'session_providers.dart';

/// The app-wide push service. It is created with the same authenticated API
/// client every other call uses, so device registration carries the current
/// session cookie or player token.
final pushServiceProvider = Provider<PushService>((ref) {
  final service = PushService(ref.watch(apiClientProvider));
  ref.onDispose(service.dispose);
  return service;
});
