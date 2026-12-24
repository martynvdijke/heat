import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'package:shared_preferences/shared_preferences.dart';

/// Hosted Heat instance used on first run. Users may point the app at any
/// other self-hosted server instead.
const String kDefaultBaseUrl = 'https://heat.vandijke.xyz';

class SessionStore {
  static const _kBaseUrl = 'base_url';
  static const _kSessionCookie = 'session_cookie';
  static const _kPlayerToken = 'player_token';
  static const _kPlayerRacerId = 'player_racer_id';
  static const _kPlayerRacerName = 'player_racer_name';

  final SharedPreferences prefs;
  final FlutterSecureStorage _secure;

  // Auth secrets are cached in memory so the existing synchronous getters keep
  // working. They are hydrated from secure storage by [load].
  String? _sessionCookie;
  String? _playerToken;
  int? _playerRacerId;
  String? _playerRacerName;
  bool _loaded = false;

  SessionStore(this.prefs, {FlutterSecureStorage? secure})
    : _secure = secure ?? const FlutterSecureStorage();

  /// Reads the auth secrets from secure storage, migrating any values left in
  /// SharedPreferences by older versions. Safe to call more than once.
  Future<void> load() async {
    if (_loaded) return;
    try {
      _sessionCookie = await _secure.read(key: _kSessionCookie);
      _playerToken = await _secure.read(key: _kPlayerToken);
      _playerRacerId = int.tryParse(
        await _secure.read(key: _kPlayerRacerId) ?? '',
      );
      _playerRacerName = await _secure.read(key: _kPlayerRacerName);
      if (_sessionCookie == null && _playerToken == null) {
        await _migrateLegacy();
      } else {
        // Secure storage already holds the credentials; drop any stale copies.
        await _removeLegacy();
      }
    } catch (_) {
      // Secure storage unavailable on this platform: keep working from the
      // legacy SharedPreferences values rather than losing the session.
      _sessionCookie = prefs.getString(_kSessionCookie);
      _playerToken = prefs.getString(_kPlayerToken);
      _playerRacerId = prefs.getInt(_kPlayerRacerId);
      _playerRacerName = prefs.getString(_kPlayerRacerName);
    }
    _loaded = true;
  }

  /// Moves plaintext SharedPreferences credentials into secure storage once,
  /// then deletes the legacy keys.
  Future<void> _migrateLegacy() async {
    final legacyCookie = prefs.getString(_kSessionCookie);
    final legacyToken = prefs.getString(_kPlayerToken);
    if ((legacyCookie == null || legacyCookie.isEmpty) &&
        (legacyToken == null || legacyToken.isEmpty)) {
      return;
    }
    if (legacyCookie != null && legacyCookie.isNotEmpty) {
      await _secure.write(key: _kSessionCookie, value: legacyCookie);
      _sessionCookie = legacyCookie;
    }
    if (legacyToken != null && legacyToken.isNotEmpty) {
      await _secure.write(key: _kPlayerToken, value: legacyToken);
      _playerToken = legacyToken;
      final rid = prefs.getInt(_kPlayerRacerId);
      final rname = prefs.getString(_kPlayerRacerName);
      if (rid != null) {
        await _secure.write(key: _kPlayerRacerId, value: '$rid');
        _playerRacerId = rid;
      }
      if (rname != null && rname.isNotEmpty) {
        await _secure.write(key: _kPlayerRacerName, value: rname);
        _playerRacerName = rname;
      }
    }
    await _removeLegacy();
  }

  Future<void> _removeLegacy() async {
    await prefs.remove(_kSessionCookie);
    await prefs.remove(_kPlayerToken);
    await prefs.remove(_kPlayerRacerId);
    await prefs.remove(_kPlayerRacerName);
  }

  String? get baseUrl => prefs.getString(_kBaseUrl);

  // Fall back to SharedPreferences only for callers (and tests) that never
  // awaited [load]; the legacy keys are normally gone after migration.
  String? get sessionCookie =>
      _sessionCookie ?? prefs.getString(_kSessionCookie);
  String? get playerToken => _playerToken ?? prefs.getString(_kPlayerToken);
  int? get playerRacerId => _playerRacerId ?? prefs.getInt(_kPlayerRacerId);
  String? get playerRacerName =>
      _playerRacerName ?? prefs.getString(_kPlayerRacerName);

  bool get isRaceDirector => sessionCookie != null && sessionCookie!.isNotEmpty;
  bool get isPlayer => playerToken != null && playerToken!.isNotEmpty;

  Future<void> setBaseUrl(String v) => prefs.setString(_kBaseUrl, v);

  Future<void> setSessionCookie(String v) async {
    _sessionCookie = v;
    _playerToken = null;
    _playerRacerId = null;
    _playerRacerName = null;
    try {
      await _secure.write(key: _kSessionCookie, value: v);
      await _secure.delete(key: _kPlayerToken);
      await _secure.delete(key: _kPlayerRacerId);
      await _secure.delete(key: _kPlayerRacerName);
      await _removeLegacy();
    } catch (_) {
      // Fall back to SharedPreferences when secure storage is unavailable.
      await prefs.setString(_kSessionCookie, v);
      await prefs.remove(_kPlayerToken);
      await prefs.remove(_kPlayerRacerId);
      await prefs.remove(_kPlayerRacerName);
    }
  }

  Future<void> setPlayerToken(
    String token,
    int racerId,
    String racerName,
  ) async {
    _sessionCookie = null;
    _playerToken = token;
    _playerRacerId = racerId;
    _playerRacerName = racerName;
    try {
      await _secure.write(key: _kPlayerToken, value: token);
      await _secure.write(key: _kPlayerRacerId, value: '$racerId');
      await _secure.write(key: _kPlayerRacerName, value: racerName);
      await _secure.delete(key: _kSessionCookie);
      await _removeLegacy();
    } catch (_) {
      await prefs.setString(_kPlayerToken, token);
      await prefs.setInt(_kPlayerRacerId, racerId);
      await prefs.setString(_kPlayerRacerName, racerName);
      await prefs.remove(_kSessionCookie);
    }
  }

  Future<void> clearAuth() async {
    _sessionCookie = null;
    _playerToken = null;
    _playerRacerId = null;
    _playerRacerName = null;
    // Clear legacy fallbacks first so reads report signed out immediately.
    await _removeLegacy();
    try {
      await _secure.delete(key: _kSessionCookie);
      await _secure.delete(key: _kPlayerToken);
      await _secure.delete(key: _kPlayerRacerId);
      await _secure.delete(key: _kPlayerRacerName);
    } catch (_) {
      // Ignore: the local and legacy credentials are already gone.
    }
  }

  String? originForCsrf() {
    final b = baseUrl;
    if (b == null) return null;
    final uri = Uri.tryParse(b);
    if (uri == null) return null;
    return '${uri.scheme}://${uri.host}${uri.hasPort ? ':${uri.port}' : ''}';
  }

  String wsUrl() {
    final b = baseUrl ?? '';
    final uri = Uri.parse(b);
    final scheme = uri.scheme == 'https' ? 'wss' : 'ws';
    final port = uri.hasPort ? ':${uri.port}' : '';
    return '$scheme://${uri.host}$port/ws';
  }
}
