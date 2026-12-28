import 'dart:async';

import 'package:firebase_messaging/firebase_messaging.dart';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'package:heat/models/race_state.dart';
import 'package:heat/models/racer.dart';
import 'package:heat/models/racer_stats.dart';
import 'package:heat/models/round_snapshot.dart';
import 'package:heat/models/season.dart';
import 'package:heat/services/api_client.dart';
import 'package:heat/services/session_store.dart';
import 'package:heat/src/notifications/push_config.dart';
import 'package:heat/src/notifications/push_service.dart';

/// Installs an in-memory secure storage so sign-out and token writes finish
/// without a platform channel.
void mockSecureStorage() => FlutterSecureStorage.setMockInitialValues({});

/// Network-free ApiClient for widget tests. Override responders per test.
class FakeApiClient extends ApiClient {
  FakeApiClient({required super.store});

  final List<({String action, int? totalLaps})> raceActions = [];
  final List<String> flags = [];
  final List<({int upgradeId, int seasonId})> boughtUpgrades = [];
  final List<({int id, bool equipped})> toggledUpgrades = [];
  final List<({String username, String password})> directorLogins = [];
  final List<({int racerId, String deviceName})> playerLogins = [];
  int logoutCalls = 0;
  Duration? raceActionDelay;

  Future<RaceState> Function()? onFetchRaceState;
  Future<List<Racer>> Function()? onFetchRacers;
  Future<List<Season>> Function()? onFetchSeasons;
  Future<List<RacerStats>> Function()? onFetchRacerStatsList;
  Future<Map<String, dynamic>> Function(int id)? onFetchRacerStatsById;
  Future<List<RoundSnapshot>> Function(int seasonId)? onFetchRoundsForSeason;
  Future<String?> Function(XFileLike file)? onUploadImage;
  Future<Map<String, dynamic>> Function({
    required String raceName,
    required int seasonId,
  })? onCreateRoundSnapshot;
  Future<RoundSnapshot> Function(int id)? onFetchRoundSnapshot;
  int uploadImageCalls = 0;
  final List<String> uploadedImageNames = [];
  Future<bool> Function()? onCheckOidcEnabled;
  Future<Map<String, dynamic>> Function(String token)? onValidatePlayerToken;

  @override
  Future<void> postRaceAction(String action, {int? totalLaps}) async {
    final delay = raceActionDelay;
    if (delay != null) await Future<void>.delayed(delay);
    raceActions.add((action: action, totalLaps: totalLaps));
  }

  @override
  Future<void> postFlag(String flag) async {
    flags.add(flag);
  }

  @override
  Future<void> buyUpgrade({required int upgradeId, required int seasonId}) async {
    boughtUpgrades.add((upgradeId: upgradeId, seasonId: seasonId));
  }

  @override
  Future<void> toggleUpgrade({required int id, required bool equipped}) async {
    toggledUpgrades.add((id: id, equipped: equipped));
  }

  @override
  Future<void> loginRaceDirector(String username, String password) async {
    directorLogins.add((username: username, password: password));
    await store.setSessionCookie('fake-session');
  }

  @override
  Future<Map<String, dynamic>> loginPlayer(int racerId, String deviceName) async {
    playerLogins.add((racerId: racerId, deviceName: deviceName));
    await store.setPlayerToken('fake-token', racerId, 'Test Racer');
    return {
      'token': 'fake-token',
      'racer_id': racerId,
      'racer_name': 'Test Racer',
    };
  }

  @override
  Future<Map<String, dynamic>> validatePlayerToken(String token) async {
    final responder = onValidatePlayerToken;
    if (responder != null) return responder(token);
    return {'racer_id': 1, 'racer_name': 'Alice'};
  }

  @override
  Future<bool> checkOidcEnabled() async {
    final responder = onCheckOidcEnabled;
    if (responder != null) return responder();
    return false;
  }

  @override
  Future<RaceState> fetchRaceState() async {
    final responder = onFetchRaceState;
    if (responder != null) return responder();
    return const RaceState(state: 'stopped', elapsedMs: 0, currentLap: 0, totalLaps: 10);
  }

  @override
  Future<List<Racer>> fetchRacers() async {
    final responder = onFetchRacers;
    if (responder != null) return responder();
    return const [];
  }

  @override
  Future<List<Season>> fetchSeasons() async {
    final responder = onFetchSeasons;
    if (responder != null) return responder();
    return const [];
  }

  @override
  Future<List<RacerStats>> fetchRacerStatsList() async {
    final responder = onFetchRacerStatsList;
    if (responder != null) return responder();
    return const [];
  }

  @override
  Future<Map<String, dynamic>> fetchRacerStatsById(int id) async {
    final responder = onFetchRacerStatsById;
    if (responder != null) return responder(id);
    return {};
  }

  @override
  Future<List<RoundSnapshot>> fetchRoundsForSeason(int seasonId) async {
    final responder = onFetchRoundsForSeason;
    if (responder != null) return responder(seasonId);
    return const [];
  }

  @override
  Future<String?> uploadImage(XFileLike file) async {
    uploadImageCalls++;
    uploadedImageNames.add(file.name);
    final responder = onUploadImage;
    if (responder != null) return responder(file);
    return null;
  }

  @override
  Future<Map<String, dynamic>> createRoundSnapshot({
    required String raceName,
    required int seasonId,
  }) async {
    final responder = onCreateRoundSnapshot;
    if (responder != null) {
      return responder(raceName: raceName, seasonId: seasonId);
    }
    return {'id': 1};
  }

  @override
  Future<RoundSnapshot> fetchRoundSnapshot(int id) async {
    final responder = onFetchRoundSnapshot;
    if (responder != null) return responder(id);
    return RoundSnapshot(
      id: id,
      seasonId: 1,
      raceName: 'Test Round',
      round: id,
      status: 'draft',
      scores: const [],
    );
  }

  @override
  Future<void> logout() async {
    logoutCalls++;
    await store.clearAuth();
  }

  @override
  Future<String> exportMe() async => '{}';

  @override
  Future<String> exportAccount() async => '{}';

  @override
  Future<void> deleteMe(String confirmation) async {}

  @override
  Future<void> deleteAccount(String confirmation) async {}
}

/// Push service that never touches Firebase or the network.
class FakePushService extends PushService {
  FakePushService({
    required SessionStore store,
    this.isAvailable = false,
    this.initiallyEnabled = false,
    this.enableResult = true,
  }) : super(ApiClient(store: store));

  bool isAvailable;
  bool initiallyEnabled;
  bool enableResult;
  int enableCalls = 0;
  int disableCalls = 0;
  int prepareCalls = 0;
  int ensureEnabledCalls = 0;
  int unregisterCalls = 0;
  RemoteMessage? initial;

  final StreamController<RemoteMessage> foregroundController =
      StreamController<RemoteMessage>.broadcast();
  final StreamController<RemoteMessage> openedController =
      StreamController<RemoteMessage>.broadcast();

  @override
  Stream<RemoteMessage> get foregroundMessages => foregroundController.stream;

  @override
  Stream<RemoteMessage> get openedMessages => openedController.stream;

  @override
  Future<bool> prepare() async {
    prepareCalls++;
    return true;
  }

  @override
  Future<bool> available() async => isAvailable;

  @override
  Future<bool> isEnabled({PushConfig? config}) async => initiallyEnabled;

  @override
  Future<bool> enable() async {
    enableCalls++;
    if (!enableResult) return false;
    initiallyEnabled = true;
    return true;
  }

  @override
  Future<void> disable() async {
    disableCalls++;
    initiallyEnabled = false;
  }

  @override
  Future<bool> ensureEnabled() async {
    ensureEnabledCalls++;
    return initiallyEnabled;
  }

  @override
  Future<void> unregisterForSignOut() async {
    unregisterCalls++;
    initiallyEnabled = false;
  }

  @override
  Future<bool?> storedChoice() async => initiallyEnabled;

  @override
  Future<RemoteMessage?> initialMessage() async => initial;

  @override
  void dispose() {
    foregroundController.close();
    openedController.close();
  }
}
