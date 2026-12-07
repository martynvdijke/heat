import 'package:firebase_messaging/firebase_messaging.dart';
import 'package:flutter/material.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'app.dart';
import 'src/notifications/push_service.dart';

Future<void> main() async {
  WidgetsFlutterBinding.ensureInitialized();
  // Registered before the app starts so a data message that wakes the
  // background isolate finds a handler. The handler only logs; the tray draws
  // notification messages by itself.
  FirebaseMessaging.onBackgroundMessage(firebaseMessagingBackgroundHandler);
  final prefs = await SharedPreferences.getInstance();
  runApp(HeatApp(prefs: prefs));
}
