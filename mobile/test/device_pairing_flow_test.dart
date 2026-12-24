import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:heat/providers/session_providers.dart';
import 'package:heat/providers/push_providers.dart';
import 'package:heat/screens/onboarding_screen.dart';
import 'package:heat/services/device_pairing_client.dart';
import 'package:heat/services/session_store.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'test_fakes.dart';

class FakePairingClient extends DevicePairingClient {
  DevicePairingStart? startResult;
  Object? startError;
  final List<DevicePairingPollResult> pollResults = [];
  int startCalls = 0;
  int pollCalls = 0;
  String? lastServerUrl;
  String? lastDeviceName;
  String? lastDeviceCode;

  @override
  Future<DevicePairingStart> start(
    String serverUrl, {
    String? deviceName,
  }) async {
    startCalls++;
    lastServerUrl = serverUrl;
    lastDeviceName = deviceName;
    final error = startError;
    if (error != null) throw error;
    return startResult!;
  }

  @override
  Future<DevicePairingPollResult> poll(
    String serverUrl,
    String deviceCode,
  ) async {
    pollCalls++;
    lastDeviceCode = deviceCode;
    if (pollResults.isEmpty) {
      return const DevicePairingPollResult(
        status: DevicePairingPollStatus.pending,
        retryAfterSeconds: 2,
      );
    }
    return pollResults.removeAt(0);
  }
}

class _Harness {
  final SessionStore store;
  final FakePairingClient pairing;
  _Harness(this.store, this.pairing);
}

Future<_Harness> _pumpOnboarding(
  WidgetTester tester, {
  required FakePairingClient pairing,
  List<DevicePairingPollResult> polls = const [],
}) async {
  SharedPreferences.setMockInitialValues({'base_url': 'https://heat.test'});
  mockSecureStorage();
  final prefs = await SharedPreferences.getInstance();
  final store = SessionStore(prefs);
  await store.load();
  pairing.startResult ??= const DevicePairingStart(
    deviceCode: 'device-code-123',
    userCode: 'K7M4QX',
    verificationUri: 'https://heat.test/auth/device',
    verificationUriComplete: 'https://heat.test/auth/device?code=K7M4QX',
    expiresIn: 600,
    interval: 2,
  );
  pairing.pollResults.addAll(polls);
  final api = FakeApiClient(store: store);
  final push = FakePushService(store: store);
  await tester.pumpWidget(
    ProviderScope(
      overrides: [
        sessionStoreProvider.overrideWithValue(store),
        apiClientProvider.overrideWithValue(api),
        devicePairingClientProvider.overrideWithValue(pairing),
        pushServiceProvider.overrideWithValue(push),
      ],
      child: MaterialApp(
        routes: {'/home': (_) => const Scaffold(body: Text('HOME'))},
        home: const OnboardingScreen(),
      ),
    ),
  );
  await tester.pumpAndSettle();
  return _Harness(store, pairing);
}

Future<void> _tapPairingButton(WidgetTester tester) async {
  await tester.ensureVisible(find.byKey(const Key('devicePairingButton')));
  await tester.tap(find.byKey(const Key('devicePairingButton')));
  await tester.pump();
  await tester.pump();
}

void main() {
  testWidgets('shows the 6-character code, copies it, and cancels', (
    tester,
  ) async {
    String? copied;
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(SystemChannels.platform, (call) async {
          if (call.method == 'Clipboard.setData') {
            copied = (call.arguments as Map)['text'] as String?;
          }
          return null;
        });
    addTearDown(() {
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
          .setMockMethodCallHandler(SystemChannels.platform, null);
    });

    final harness = await _pumpOnboarding(tester, pairing: FakePairingClient());
    expect(find.byKey(const Key('devicePairingButton')), findsOneWidget);

    await _tapPairingButton(tester);

    expect(harness.pairing.startCalls, 1);
    expect(harness.pairing.lastServerUrl, 'https://heat.test');
    expect(harness.pairing.lastDeviceName, isNotNull);
    expect(harness.pairing.lastDeviceName, isNotEmpty);
    expect(find.byKey(const Key('pairingCard')), findsOneWidget);
    expect(find.text('K7M-4QX'), findsOneWidget);
    expect(find.byKey(const Key('pairingInstructions')), findsOneWidget);
    expect(
      find.textContaining('https://heat.test/auth/device'),
      findsOneWidget,
    );
    expect(find.byKey(const Key('pairingOpenButton')), findsOneWidget);
    expect(find.byKey(const Key('pairingCopyButton')), findsOneWidget);
    expect(find.byKey(const Key('pairingCancelButton')), findsOneWidget);

    await tester.ensureVisible(find.byKey(const Key('pairingCopyButton')));
    await tester.tap(find.byKey(const Key('pairingCopyButton')));
    await tester.pump();
    expect(copied, 'K7M4QX');
    expect(find.text('Pairing code copied'), findsOneWidget);

    await tester.ensureVisible(find.byKey(const Key('pairingCancelButton')));
    await tester.tap(find.byKey(const Key('pairingCancelButton')));
    await tester.pump();
    // Flush the in-flight poll timer so no timer remains pending.
    await tester.pump(const Duration(seconds: 3));
    expect(find.byKey(const Key('pairingCard')), findsNothing);
    expect(find.byKey(const Key('devicePairingButton')), findsOneWidget);
    expect(harness.pairing.pollCalls, 0);
  });

  testWidgets('polls until approved and stores the admin session cookie', (
    tester,
  ) async {
    final pairing = FakePairingClient();
    final harness = await _pumpOnboarding(
      tester,
      pairing: pairing,
      polls: const [
        DevicePairingPollResult(
          status: DevicePairingPollStatus.pending,
          retryAfterSeconds: 2,
        ),
        DevicePairingPollResult(
          status: DevicePairingPollStatus.approved,
          approved: DevicePairingApproved(
            token: 'session-token',
            tokenType: 'Cookie',
            cookieName: 'session',
            user: {'id': 1, 'username': 'director'},
          ),
        ),
      ],
    );

    await _tapPairingButton(tester);
    expect(find.byKey(const Key('pairingStatusText')), findsOneWidget);

    // First poll after the initial 2-second interval: pending, then wait again.
    await tester.pump(const Duration(seconds: 2));
    await tester.pump();
    expect(pairing.pollCalls, 1);
    expect(harness.store.isRaceDirector, isFalse);

    // Second poll: approved, session stored, app navigates to home.
    await tester.pump(const Duration(seconds: 2));
    await tester.pumpAndSettle();
    expect(pairing.pollCalls, 2);
    expect(harness.store.sessionCookie, 'session-token');
    expect(harness.store.isRaceDirector, isTrue);
    expect(find.text('HOME'), findsOneWidget);
  });

  testWidgets('approved racer approval stores the player token', (
    tester,
  ) async {
    final pairing = FakePairingClient();
    final harness = await _pumpOnboarding(
      tester,
      pairing: pairing,
      polls: const [
        DevicePairingPollResult(
          status: DevicePairingPollStatus.approved,
          approved: DevicePairingApproved(
            token: 'player-token',
            tokenType: 'Bearer',
            racerId: 7,
            racerName: 'A. PROST',
            user: {'id': 7, 'username': 'A. PROST', 'role': 'racer'},
          ),
        ),
      ],
    );

    await _tapPairingButton(tester);
    await tester.pump(const Duration(seconds: 2));
    await tester.pumpAndSettle();

    expect(harness.store.isPlayer, isTrue);
    expect(harness.store.playerToken, 'player-token');
    expect(harness.store.playerRacerId, 7);
    expect(harness.store.playerRacerName, 'A. PROST');
    expect(find.text('HOME'), findsOneWidget);
  });

  testWidgets('denied approval shows an error and stays on onboarding', (
    tester,
  ) async {
    final pairing = FakePairingClient();
    await _pumpOnboarding(
      tester,
      pairing: pairing,
      polls: const [
        DevicePairingPollResult(
          status: DevicePairingPollStatus.accessDenied,
          message: 'The sign-in request was denied.',
        ),
      ],
    );

    await _tapPairingButton(tester);
    await tester.pump(const Duration(seconds: 2));
    await tester.pump();

    expect(find.byKey(const Key('pairingError')), findsOneWidget);
    expect(find.textContaining('denied'), findsOneWidget);
    expect(find.text('HOME'), findsNothing);
    expect(find.byKey(const Key('pairingCard')), findsOneWidget);

    await tester.ensureVisible(find.byKey(const Key('pairingCancelButton')));
    await tester.tap(find.byKey(const Key('pairingCancelButton')));
    await tester.pump();
    expect(find.byKey(const Key('pairingCard')), findsNothing);
  });

  testWidgets('slow_down backs off before retrying', (tester) async {
    final pairing = FakePairingClient();
    final harness = await _pumpOnboarding(
      tester,
      pairing: pairing,
      polls: const [
        DevicePairingPollResult(
          status: DevicePairingPollStatus.slowDown,
          retryAfterSeconds: 5,
        ),
        DevicePairingPollResult(
          status: DevicePairingPollStatus.approved,
          approved: DevicePairingApproved(
            token: 'session-token',
            tokenType: 'Cookie',
          ),
        ),
      ],
    );

    await _tapPairingButton(tester);
    await tester.pump(const Duration(seconds: 2));
    await tester.pump();
    expect(pairing.pollCalls, 1);

    // Must wait the slow_down delay (5s), not the normal 2s.
    await tester.pump(const Duration(seconds: 2));
    expect(pairing.pollCalls, 1);
    await tester.pump(const Duration(seconds: 3));
    await tester.pumpAndSettle();
    expect(pairing.pollCalls, 2);
    expect(harness.store.sessionCookie, 'session-token');
    expect(find.text('HOME'), findsOneWidget);
  });

  testWidgets('start errors are shown without leaving onboarding', (
    tester,
  ) async {
    final pairing = FakePairingClient()
      ..startError = const PairingException('Could not reach the server.');
    await _pumpOnboarding(tester, pairing: pairing);

    await _tapPairingButton(tester);
    await tester.pump();

    expect(find.byKey(const Key('pairingError')), findsOneWidget);
    expect(
      find.textContaining('Could not start device sign-in'),
      findsOneWidget,
    );
    expect(find.text('HOME'), findsNothing);
  });
}
