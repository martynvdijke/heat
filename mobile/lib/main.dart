import 'package:firebase_messaging/firebase_messaging.dart';
import 'package:flutter/material.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'app.dart';
import 'services/api_client.dart';
import 'services/session_store.dart';
import 'src/notifications/push_service.dart';

Future<void> main() async {
  WidgetsFlutterBinding.ensureInitialized();
  // Registered before the app starts so a data message that wakes the
  // background isolate finds a handler. The handler only logs; the tray draws
  // notification messages by itself.
  FirebaseMessaging.onBackgroundMessage(firebaseMessagingBackgroundHandler);

  final prefs = await SharedPreferences.getInstance();
  final store = SessionStore(prefs);
  await store.load();

  // Verify a stored session before trusting it. A 401 clears the credentials;
  // an unreachable server keeps them, so the app still starts offline.
  if (store.baseUrl != null &&
      store.baseUrl!.isNotEmpty &&
      (store.isRaceDirector || store.isPlayer)) {
    final valid = await ApiClient(store: store).validateStoredSession();
    if (valid == false) await store.clearAuth();
  }

  runApp(HeatApp(store: store));
}
