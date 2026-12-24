import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:heat/providers/session_providers.dart';
import 'package:heat/providers/ws_providers.dart';
import 'package:heat/screens/home_screen.dart';
import 'package:heat/services/session_store.dart';
import 'package:heat/services/ws_client.dart';
import 'package:heat/theme/app_theme.dart';
import 'package:shared_preferences/shared_preferences.dart';

class _NoopWsConnection implements WsConnection {
  int started = 0;
  @override
  void ensureStarted() => started++;
  @override
  void disconnect() {}
}

void main() {
  testWidgets('home shows the real connection status and accessible nav cards', (tester) async {
    SharedPreferences.setMockInitialValues({
      'base_url': 'https://heat.example.org',
      'session_cookie': 'abc',
    });
    final prefs = await SharedPreferences.getInstance();
    final store = SessionStore(prefs);
    final connection = _NoopWsConnection();
    final container = ProviderContainer(
      overrides: [
        sessionStoreProvider.overrideWithValue(store),
        wsConnectionProvider.overrideWithValue(connection),
      ],
    );
    addTearDown(container.dispose);
    container.read(liveProvider.notifier).setConnection(WsStatus.connected);

    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: MaterialApp(theme: AppTheme.dark, home: const HomeScreen()),
      ),
    );
    await tester.pump();

    expect(connection.started, 1);
    expect(find.byKey(const Key('homeConnectionStatus')), findsOneWidget);
    expect(find.text('CONNECTED'), findsOneWidget);

    final semantics = tester.ensureSemantics();
    expect(find.bySemanticsLabel(RegExp('Live connection: Connected')), findsOneWidget);
    expect(
      find.bySemanticsLabel(RegExp('LIVE RACE HUD')),
      findsOneWidget,
    );
    expect(
      find.descendant(
        of: find.byKey(const Key('navStandings')),
        matching: find.byType(InkWell),
      ),
      findsOneWidget,
    );
    semantics.dispose();
  });

  testWidgets('home reflects an offline connection', (tester) async {
    SharedPreferences.setMockInitialValues({
      'base_url': 'https://heat.example.org',
      'session_cookie': 'abc',
    });
    final prefs = await SharedPreferences.getInstance();
    final store = SessionStore(prefs);
    final container = ProviderContainer(
      overrides: [
        sessionStoreProvider.overrideWithValue(store),
        wsConnectionProvider.overrideWithValue(_NoopWsConnection()),
      ],
    );
    addTearDown(container.dispose);

    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: MaterialApp(theme: AppTheme.dark, home: const HomeScreen()),
      ),
    );
    await tester.pump();
    expect(find.text('OFFLINE'), findsOneWidget);
  });
}
