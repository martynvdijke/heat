import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:url_launcher/url_launcher.dart';

import '../app_navigator.dart';
import '../theme/app_theme.dart';
import '../providers/session_providers.dart';
import '../providers/push_providers.dart';
import '../services/device_pairing_client.dart';
import '../services/session_store.dart';

/// Explicit result state of the server connectivity check.
enum ServerCheckStatus { idle, checking, success, error }

class OnboardingScreen extends ConsumerStatefulWidget {
  const OnboardingScreen({super.key});
  @override
  ConsumerState<OnboardingScreen> createState() => _OnboardingScreenState();
}

class _OnboardingScreenState extends ConsumerState<OnboardingScreen> {
  final _urlCtrl = TextEditingController();
  final _userCtrl = TextEditingController();
  final _passCtrl = TextEditingController();
  final _tokenCtrl = TextEditingController();
  late final TextEditingController _deviceCtrl;
  String _mode = 'director';
  bool _checking = false;
  ServerCheckStatus _serverStatus = ServerCheckStatus.idle;
  String? _status;
  bool? _oidcEnabled;
  int _ssoGeneration = 0;
  bool _ssoWaiting = false;
  int? _selectedRacerId;
  String? _selectedRacerName;
  List<Map<String, dynamic>> _racers = [];
  bool _obscurePassword = true;
  bool _pairingActive = false;
  bool _pairingWaiting = false;
  String? _pairingError;
  DevicePairingStart? _pairingStart;
  int _pairingGeneration = 0;

  @override
  void initState() {
    super.initState();
    final s = ref.read(sessionStoreProvider);
    // First run: default to the hosted instance. Otherwise respect the URL the
    // user already saved.
    final saved = s.baseUrl;
    _urlCtrl.text = (saved != null && saved.isNotEmpty)
        ? saved
        : kDefaultBaseUrl;
    _deviceCtrl = TextEditingController(text: _defaultDeviceName());
  }

  String _defaultDeviceName() {
    switch (defaultTargetPlatform) {
      case TargetPlatform.android:
        return 'Android device';
      case TargetPlatform.iOS:
        return 'iOS device';
      case TargetPlatform.macOS:
        return 'Mac';
      case TargetPlatform.windows:
        return 'Windows PC';
      case TargetPlatform.linux:
        return 'Linux PC';
      case TargetPlatform.fuchsia:
        return 'Fuchsia device';
    }
  }

  @override
  void dispose() {
    _urlCtrl.dispose();
    _userCtrl.dispose();
    _passCtrl.dispose();
    _tokenCtrl.dispose();
    _deviceCtrl.dispose();
    super.dispose();
  }

  /// Persists the server the user is about to talk to.
  Future<void> _persistBase() async {
    final base = _normalizedBase(_urlCtrl.text);
    if (base.isEmpty) return;
    await ref.read(sessionStoreProvider).setBaseUrl(base);
  }

  String _normalizedBase(String raw) {
    var v = raw.trim();
    if (v.endsWith('/')) v = v.substring(0, v.length - 1);
    return v;
  }

  void _setStatus(ServerCheckStatus status, String message) {
    if (!mounted) return;
    setState(() {
      _serverStatus = status;
      _status = message;
    });
  }

  Future<void> _checkReachability() async {
    final base = _normalizedBase(_urlCtrl.text);
    if (base.isEmpty) {
      _setStatus(ServerCheckStatus.error, 'Enter server URL');
      return;
    }
    setState(() {
      _checking = true;
      _serverStatus = ServerCheckStatus.checking;
      _status = null;
    });
    await _persistBase();
    if (!mounted) return;
    final api = ref.read(apiClientProvider);
    try {
      try {
        await api.fetchRaceState();
      } catch (_) {
        await api.fetchRacers();
      }
      if (!mounted) return;
      final enabled = await api.checkOidcEnabled();
      if (!mounted) return;
      List<Map<String, dynamic>> racers = [];
      try {
        final list = await api.fetchRacers();
        racers = list.map((r) => {'id': r.id, 'name': r.name}).toList();
      } catch (_) {}
      if (!mounted) return;
      setState(() {
        _serverStatus = ServerCheckStatus.success;
        _status = 'Server reachable';
        _oidcEnabled = enabled;
        _racers = racers;
        _checking = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _serverStatus = ServerCheckStatus.error;
        _status = 'Cannot reach server: $e';
        _checking = false;
      });
    }
  }

  /// Enables Android push after a successful sign-in. Best effort: a server
  /// without FCM configuration, or a denied permission, never affects login.
  Future<void> _enablePush() async {
    try {
      await ref.read(pushServiceProvider).ensureEnabled();
    } catch (e) {
      debugPrint('Push could not be enabled: $e');
    }
  }

  void _goAfterLogin() {
    if (!mounted) return;
    Navigator.of(context).pushReplacementNamed(consumePostLoginRoute());
  }

  Future<void> _loginDirector() async {
    final username = _userCtrl.text.trim();
    final password = _passCtrl.text;
    if (username.isEmpty || password.isEmpty) {
      _setStatus(ServerCheckStatus.error, 'Enter username and password');
      return;
    }
    setState(() {
      _checking = true;
      _status = null;
      _serverStatus = ServerCheckStatus.idle;
    });
    try {
      await _persistBase();
      await ref.read(apiClientProvider).loginRaceDirector(username, password);
      unawaited(_enablePush());
      _goAfterLogin();
    } catch (e) {
      _setStatus(ServerCheckStatus.error, 'Login failed: $e');
    } finally {
      if (mounted) setState(() => _checking = false);
    }
  }

  Future<void> _loginPlayerPick() async {
    if (_selectedRacerId == null) {
      _setStatus(ServerCheckStatus.error, 'Pick a racer');
      return;
    }
    setState(() {
      _checking = true;
      _status = null;
      _serverStatus = ServerCheckStatus.idle;
    });
    try {
      await _persistBase();
      var deviceName = _deviceCtrl.text.trim();
      if (deviceName.isEmpty) deviceName = _defaultDeviceName();
      await ref
          .read(apiClientProvider)
          .loginPlayer(_selectedRacerId!, deviceName);
      unawaited(_enablePush());
      _goAfterLogin();
    } catch (e) {
      _setStatus(ServerCheckStatus.error, 'Player login failed: $e');
    } finally {
      if (mounted) setState(() => _checking = false);
    }
  }

  Future<void> _validateToken() async {
    final t = _tokenCtrl.text.trim();
    if (t.isEmpty) {
      _setStatus(ServerCheckStatus.error, 'Paste a player token');
      return;
    }
    setState(() {
      _checking = true;
      _status = null;
      _serverStatus = ServerCheckStatus.idle;
    });
    try {
      await _persistBase();
      final data = await ref.read(apiClientProvider).validatePlayerToken(t);
      final rid = (data['racer_id'] as num).toInt();
      final rname = data['racer_name'] as String;
      await ref.read(sessionStoreProvider).setPlayerToken(t, rid, rname);
      unawaited(_enablePush());
      _goAfterLogin();
    } catch (e) {
      _setStatus(ServerCheckStatus.error, 'Invalid token: $e');
    } finally {
      if (mounted) setState(() => _checking = false);
    }
  }

  void _cancelSso() {
    _ssoGeneration++;
    setState(() {
      _checking = false;
      _ssoWaiting = false;
      _serverStatus = ServerCheckStatus.idle;
      _status = 'Sign-in cancelled';
    });
  }

  Future<void> _openSso() async {
    final base = _normalizedBase(_urlCtrl.text);
    if (base.isEmpty) {
      _setStatus(ServerCheckStatus.error, 'Enter server URL');
      return;
    }
    final generation = ++_ssoGeneration;
    final store = ref.read(sessionStoreProvider);
    setState(() {
      _checking = true;
      _ssoWaiting = false;
      _serverStatus = ServerCheckStatus.checking;
      _status = 'Opening your browser…';
    });
    await store.setBaseUrl(base);
    try {
      final start = await ref.read(apiClientProvider).startOIDCMobileLogin();
      final authUrl = start['auth_url'] as String?;
      final deviceCode = start['device_code'] as String?;
      if (authUrl == null || deviceCode == null) {
        throw Exception('Server did not return an OIDC login URL');
      }
      final opened = await launchUrl(
        Uri.parse(authUrl),
        mode: LaunchMode.externalApplication,
      );
      if (!opened) throw Exception('Could not open the browser');
      if (!mounted || generation != _ssoGeneration) return;
      setState(() {
        _ssoWaiting = true;
        _status = 'Complete sign-in in your browser, then return to the app.';
      });

      // The browser owns the OIDC cookies; poll until the callback hands the
      // session back (or fails). 2s * 150 ≈ 5 minutes.
      for (var attempt = 0; attempt < 150; attempt++) {
        await Future<void>.delayed(const Duration(seconds: 2));
        if (!mounted || generation != _ssoGeneration) return;
        final result = await ref
            .read(apiClientProvider)
            .pollOIDCMobileLogin(deviceCode);
        switch (result['status']) {
          case 'ok':
            final session = result['session'] as String?;
            if (session == null || session.isEmpty) {
              throw Exception('Server returned an empty session');
            }
            await store.setSessionCookie(session);
            unawaited(_enablePush());
            _goAfterLogin();
            return;
          case 'error':
            throw Exception(result['error'] ?? 'Sign-in failed');
        }
      }
      throw Exception('Sign-in timed out');
    } catch (e) {
      if (mounted && generation == _ssoGeneration) {
        _setStatus(ServerCheckStatus.error, 'SSO login failed: $e');
      }
    } finally {
      if (mounted && generation == _ssoGeneration) {
        setState(() {
          _checking = false;
          _ssoWaiting = false;
        });
      }
    }
  }

  /// Starts the 6-character device pairing flow: ask the server for a code,
  /// show it, then poll until the browser approves, denies, or it expires.
  Future<void> _startPairing() async {
    final base = _normalizedBase(_urlCtrl.text);
    if (base.isEmpty) {
      _setStatus(ServerCheckStatus.error, 'Enter server URL');
      return;
    }
    final generation = ++_pairingGeneration;
    setState(() {
      _pairingActive = true;
      _pairingWaiting = true;
      _pairingStart = null;
      _pairingError = null;
    });
    await _persistBase();
    try {
      var deviceName = _deviceCtrl.text.trim();
      if (deviceName.isEmpty) deviceName = _defaultDeviceName();
      final start = await ref
          .read(devicePairingClientProvider)
          .start(base, deviceName: deviceName);
      if (!mounted || generation != _pairingGeneration) return;
      setState(() {
        _pairingStart = start;
        _pairingWaiting = true;
        _pairingError = null;
      });
      unawaited(_pollPairing(generation, base, start));
    } catch (e) {
      if (!mounted || generation != _pairingGeneration) return;
      setState(() {
        _pairingWaiting = false;
        _pairingError = 'Could not start device sign-in: $e';
      });
    }
  }

  Future<void> _pollPairing(
    int generation,
    String base,
    DevicePairingStart start,
  ) async {
    final client = ref.read(devicePairingClientProvider);
    final deadline = start.deadlineFrom(DateTime.now());
    var wait = Duration(seconds: start.interval);
    while (true) {
      await Future<void>.delayed(wait);
      if (!mounted || generation != _pairingGeneration) return;
      if (DateTime.now().isAfter(deadline)) {
        _failPairing(
          generation,
          'This pairing code expired. Start again for a new code.',
        );
        return;
      }
      try {
        final result = await client.poll(base, start.deviceCode);
        if (!mounted || generation != _pairingGeneration) return;
        switch (result.status) {
          case DevicePairingPollStatus.approved:
            final approved = result.approved;
            if (approved == null) {
              _failPairing(generation, 'The server returned no sign-in token.');
              return;
            }
            await _completePairing(generation, approved);
            return;
          case DevicePairingPollStatus.pending:
            wait = Duration(
              seconds: result.retryAfterSeconds ?? start.interval,
            );
          case DevicePairingPollStatus.slowDown:
            wait = Duration(
              seconds: result.retryAfterSeconds ?? wait.inSeconds + 5,
            );
          case DevicePairingPollStatus.accessDenied:
            _failPairing(
              generation,
              result.message ?? 'Sign-in was denied in the browser.',
            );
            return;
          case DevicePairingPollStatus.expired:
            _failPairing(
              generation,
              result.message ??
                  'This pairing code expired. Start again for a new code.',
            );
            return;
          case DevicePairingPollStatus.invalidGrant:
            _failPairing(
              generation,
              result.message ??
                  'This pairing request is no longer valid. Start again.',
            );
            return;
        }
      } catch (_) {
        if (!mounted || generation != _pairingGeneration) return;
        // Transient network failure: back off and keep polling until deadline.
        wait = Duration(seconds: wait.inSeconds < 8 ? wait.inSeconds + 2 : 10);
      }
    }
  }

  Future<void> _completePairing(
    int generation,
    DevicePairingApproved approved,
  ) async {
    try {
      final store = ref.read(sessionStoreProvider);
      if (approved.isPlayer) {
        await store.setPlayerToken(
          approved.token,
          approved.racerId!,
          approved.racerName!,
        );
      } else {
        await store.setSessionCookie(approved.token);
      }
      if (!mounted || generation != _pairingGeneration) return;
      _pairingGeneration++;
      setState(() {
        _pairingActive = false;
        _pairingWaiting = false;
        _pairingStart = null;
        _pairingError = null;
      });
      unawaited(_enablePush());
      _goAfterLogin();
    } catch (e) {
      _failPairing(generation, 'Could not save the sign-in: $e');
    }
  }

  void _failPairing(int generation, String message) {
    if (!mounted || generation != _pairingGeneration) return;
    setState(() {
      _pairingWaiting = false;
      _pairingError = message;
    });
  }

  void _cancelPairing() {
    _pairingGeneration++;
    setState(() {
      _pairingActive = false;
      _pairingWaiting = false;
      _pairingStart = null;
      _pairingError = null;
    });
  }

  Future<void> _openPairingUrl(DevicePairingStart start) async {
    final target = start.verificationUriComplete.isNotEmpty
        ? start.verificationUriComplete
        : start.verificationUri;
    try {
      final opened = await launchUrl(
        Uri.parse(target),
        mode: LaunchMode.externalApplication,
      );
      if (!opened && mounted) {
        setState(() {
          _pairingError =
              'Could not open the browser. Open ${start.verificationUri} and enter the code.';
        });
      }
    } catch (_) {
      if (!mounted) return;
      setState(() {
        _pairingError =
            'Could not open the browser. Open ${start.verificationUri} and enter the code.';
      });
    }
  }

  Future<void> _copyPairingCode(DevicePairingStart start) async {
    await Clipboard.setData(ClipboardData(text: start.userCode));
    if (!mounted) return;
    ScaffoldMessenger.maybeOf(context)
        ?.showSnackBar(const SnackBar(content: Text('Pairing code copied')));
  }

  Widget _pairingCard() {
    final start = _pairingStart;
    return Container(
      key: const Key('pairingCard'),
      padding: const EdgeInsets.all(14),
      decoration: BoxDecoration(
        color: AppTheme.surface,
        borderRadius: BorderRadius.circular(AppTheme.radiusLg),
        border: Border.all(color: AppTheme.borderCol),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          const Row(
            children: [
              Icon(Icons.link, size: 16, color: AppTheme.textSecondary),
              SizedBox(width: 8),
              Text(
                'SIGN IN WITH A CODE',
                style: TextStyle(
                  fontSize: 11,
                  fontWeight: FontWeight.w800,
                  letterSpacing: 1.4,
                  color: AppTheme.textSecondary,
                ),
              ),
            ],
          ),
          const SizedBox(height: 10),
          if (start == null && _pairingWaiting)
            const Padding(
              padding: EdgeInsets.symmetric(vertical: 12),
              child: Row(
                mainAxisAlignment: MainAxisAlignment.center,
                children: [
                  SizedBox(
                    height: 16,
                    width: 16,
                    child: CircularProgressIndicator(strokeWidth: 2),
                  ),
                  SizedBox(width: 10),
                  Text(
                    'Requesting a pairing code…',
                    style: TextStyle(
                      fontSize: 13,
                      color: AppTheme.textSecondary,
                    ),
                  ),
                ],
              ),
            ),
          if (start != null) ...[
            Text(
              'On a signed-in phone or computer, open ${start.verificationUri} and enter this code.',
              key: const Key('pairingInstructions'),
              style: const TextStyle(
                fontSize: 12,
                color: AppTheme.textSecondary,
                height: 1.4,
              ),
            ),
            const SizedBox(height: 12),
            Container(
              padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 12),
              decoration: BoxDecoration(
                color: AppTheme.surface2,
                borderRadius: BorderRadius.circular(10),
                border: Border.all(color: AppTheme.borderCol),
              ),
              child: SelectableText(
                start.displayCode,
                key: const Key('pairingCode'),
                textAlign: TextAlign.center,
                style: const TextStyle(
                  fontSize: 32,
                  fontWeight: FontWeight.w900,
                  letterSpacing: 6,
                  fontFamily: 'monospace',
                  color: AppTheme.textPrimary,
                ),
              ),
            ),
            const SizedBox(height: 10),
            if (_pairingError == null)
              Text(
                _pairingWaiting
                    ? 'Waiting for approval in the browser…'
                    : 'Approve this code in your browser to finish signing in.',
                key: const Key('pairingStatusText'),
                style: const TextStyle(
                  fontSize: 12,
                  color: AppTheme.textSecondary,
                ),
              ),
            const SizedBox(height: 12),
            Row(
              children: [
                Expanded(
                  child: SizedBox(
                    height: 44,
                    child: ElevatedButton.icon(
                      key: const Key('pairingOpenButton'),
                      onPressed: () => _openPairingUrl(start),
                      icon: const Icon(Icons.open_in_new, size: 15),
                      label: const Text('OPEN BROWSER'),
                    ),
                  ),
                ),
                const SizedBox(width: 8),
                Expanded(
                  child: SizedBox(
                    height: 44,
                    child: OutlinedButton.icon(
                      key: const Key('pairingCopyButton'),
                      onPressed: () => _copyPairingCode(start),
                      icon: const Icon(Icons.copy, size: 15),
                      label: const Text('COPY CODE'),
                    ),
                  ),
                ),
              ],
            ),
          ],
          if (_pairingError != null) ...[
            const SizedBox(height: 10),
            Container(
              key: const Key('pairingError'),
              padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 8),
              decoration: BoxDecoration(
                color: AppTheme.stateDnf.withValues(alpha: 0.10),
                borderRadius: BorderRadius.circular(8),
                border: Border.all(
                  color: AppTheme.stateDnf.withValues(alpha: 0.24),
                ),
              ),
              child: Row(
                children: [
                  const Icon(
                    Icons.error_outline,
                    size: 14,
                    color: AppTheme.stateDnf,
                  ),
                  const SizedBox(width: 8),
                  Expanded(
                    child: Text(
                      _pairingError!,
                      style: const TextStyle(
                        fontSize: 12,
                        color: AppTheme.stateDnf,
                      ),
                    ),
                  ),
                ],
              ),
            ),
          ],
          const SizedBox(height: 8),
          SizedBox(
            height: 40,
            child: OutlinedButton(
              key: const Key('pairingCancelButton'),
              onPressed: _cancelPairing,
              child: const Text('CANCEL'),
            ),
          ),
        ],
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final reachable = _serverStatus == ServerCheckStatus.success;
    final error = _serverStatus == ServerCheckStatus.error;
    final checking = _serverStatus == ServerCheckStatus.checking;
    return Scaffold(
      backgroundColor: AppTheme.bg,
      body: SafeArea(
        child: SingleChildScrollView(
          padding: const EdgeInsets.fromLTRB(20, 20, 20, 24),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              // Header
              Row(
                children: [
                  Container(
                    width: 40,
                    height: 40,
                    decoration: BoxDecoration(
                      color: AppTheme.accent,
                      borderRadius: BorderRadius.circular(10),
                    ),
                    child: const Icon(Icons.flag, color: AppTheme.onAccent),
                  ),
                  const SizedBox(width: 12),
                  const Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(
                        'HEAT',
                        style: TextStyle(
                          fontSize: 16,
                          fontWeight: FontWeight.w900,
                          letterSpacing: 2.4,
                          color: AppTheme.textPrimary,
                        ),
                      ),
                      Text(
                        'SETUP  ·  RACE CONTROL',
                        style: TextStyle(
                          fontSize: 10,
                          fontWeight: FontWeight.w700,
                          letterSpacing: 1.4,
                          color: AppTheme.textDim,
                        ),
                      ),
                    ],
                  ),
                ],
              ),
              const SizedBox(height: 20),
              // Server card
              Container(
                padding: const EdgeInsets.all(16),
                decoration: BoxDecoration(
                  color: AppTheme.surface2,
                  borderRadius: BorderRadius.circular(AppTheme.radiusLg),
                  border: Border.all(color: AppTheme.borderCol),
                ),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    Row(
                      children: [
                        Container(
                          width: 28,
                          height: 28,
                          decoration: BoxDecoration(
                            color: AppTheme.surface3,
                            borderRadius: BorderRadius.circular(8),
                            border: Border.all(color: AppTheme.borderCol),
                          ),
                          child: const Icon(
                            Icons.dns_outlined,
                            size: 16,
                            color: AppTheme.textSecondary,
                          ),
                        ),
                        const SizedBox(width: 10),
                        const Text(
                          'SERVER',
                          style: TextStyle(
                            fontSize: 11,
                            fontWeight: FontWeight.w800,
                            letterSpacing: 1.4,
                            color: AppTheme.textSecondary,
                          ),
                        ),
                        const Spacer(),
                        if (reachable)
                          Semantics(
                            label: 'Server online',
                            child: Container(
                              key: const Key('serverOnlineChip'),
                              padding: const EdgeInsets.symmetric(
                                horizontal: 8,
                                vertical: 4,
                              ),
                              decoration: BoxDecoration(
                                color: AppTheme.stateRacing.withValues(
                                  alpha: 0.14,
                                ),
                                borderRadius: BorderRadius.circular(99),
                                border: Border.all(
                                  color: AppTheme.stateRacing.withValues(
                                    alpha: 0.24,
                                  ),
                                ),
                              ),
                              child: Row(
                                mainAxisSize: MainAxisSize.min,
                                children: [
                                  Container(
                                    width: 6,
                                    height: 6,
                                    decoration: const BoxDecoration(
                                      color: AppTheme.stateRacing,
                                      shape: BoxShape.circle,
                                    ),
                                  ),
                                  const SizedBox(width: 6),
                                  const Text(
                                    'ONLINE',
                                    style: TextStyle(
                                      fontSize: 10,
                                      fontWeight: FontWeight.w800,
                                      letterSpacing: 0.8,
                                      color: AppTheme.stateRacing,
                                    ),
                                  ),
                                ],
                              ),
                            ),
                          ),
                      ],
                    ),
                    const SizedBox(height: 12),
                    const Text(
                      'Use the default instance below, or enter another self-hosted Heat server.',
                      key: Key('serverHelperText'),
                      style: TextStyle(fontSize: 11, color: AppTheme.textDim),
                    ),
                    const SizedBox(height: 12),
                    TextField(
                      key: const Key('serverUrlField'),
                      controller: _urlCtrl,
                      style: const TextStyle(
                        fontSize: 14,
                        color: AppTheme.textPrimary,
                      ),
                      keyboardType: TextInputType.url,
                      decoration: const InputDecoration(
                        labelText: 'Server URL',
                        border: OutlineInputBorder(),
                      ),
                    ),
                    const SizedBox(height: 12),
                    SizedBox(
                      height: 48,
                      child: ElevatedButton(
                        key: const Key('connectButton'),
                        onPressed: _checking ? null : _checkReachability,
                        child: _checking
                            ? const SizedBox(
                                height: 16,
                                width: 16,
                                child: CircularProgressIndicator(
                                  strokeWidth: 2,
                                  color: AppTheme.onAccent,
                                ),
                              )
                            : const Row(
                                mainAxisAlignment: MainAxisAlignment.center,
                                children: [
                                  Icon(Icons.wifi_tethering, size: 16),
                                  SizedBox(width: 8),
                                  Text('CHECK CONNECTION'),
                                ],
                              ),
                      ),
                    ),
                    if (_status != null) ...[
                      const SizedBox(height: 10),
                      AnimatedContainer(
                        key: const Key('serverStatusBanner'),
                        duration: const Duration(milliseconds: 200),
                        padding: const EdgeInsets.symmetric(
                          horizontal: 10,
                          vertical: 8,
                        ),
                        decoration: BoxDecoration(
                          color: reachable
                              ? AppTheme.stateRacing.withValues(alpha: 0.10)
                              : error
                              ? AppTheme.stateDnf.withValues(alpha: 0.10)
                              : AppTheme.surface,
                          borderRadius: BorderRadius.circular(8),
                          border: Border.all(
                            color: reachable
                                ? AppTheme.stateRacing.withValues(alpha: 0.22)
                                : error
                                ? AppTheme.stateDnf.withValues(alpha: 0.22)
                                : AppTheme.borderCol,
                          ),
                        ),
                        child: Row(
                          children: [
                            Icon(
                              reachable
                                  ? Icons.check_circle
                                  : error
                                  ? Icons.error_outline
                                  : Icons.info_outline,
                              size: 14,
                              color: reachable
                                  ? AppTheme.stateRacing
                                  : error
                                  ? AppTheme.stateDnf
                                  : AppTheme.textSecondary,
                            ),
                            const SizedBox(width: 8),
                            Expanded(
                              child: Text(
                                _status!,
                                style: TextStyle(
                                  fontSize: 12,
                                  color: reachable
                                      ? AppTheme.stateRacing
                                      : error
                                      ? AppTheme.stateDnf
                                      : AppTheme.textSecondary,
                                ),
                              ),
                            ),
                            if (checking)
                              const SizedBox(
                                width: 14,
                                height: 14,
                                child: CircularProgressIndicator(
                                  strokeWidth: 2,
                                  color: AppTheme.textSecondary,
                                ),
                              ),
                          ],
                        ),
                      ),
                    ],
                  ],
                ),
              ),
              const SizedBox(height: 16),
              // Auth card
              Container(
                padding: const EdgeInsets.all(16),
                decoration: BoxDecoration(
                  color: AppTheme.surface2,
                  borderRadius: BorderRadius.circular(AppTheme.radiusLg),
                  border: Border.all(color: AppTheme.borderCol),
                ),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    const Text(
                      'SIGN IN',
                      style: TextStyle(
                        fontSize: 11,
                        fontWeight: FontWeight.w800,
                        letterSpacing: 1.4,
                        color: AppTheme.textSecondary,
                      ),
                    ),
                    const SizedBox(height: 12),
                    SegmentedButton<String>(
                      segments: const [
                        ButtonSegment(
                          value: 'director',
                          label: Text('Race Director'),
                          icon: Icon(Icons.shield_outlined, size: 16),
                        ),
                        ButtonSegment(
                          value: 'player',
                          label: Text('Player Token'),
                          icon: Icon(
                            Icons.sports_motorsports_outlined,
                            size: 16,
                          ),
                        ),
                      ],
                      selected: {_mode},
                      onSelectionChanged: (s) =>
                          setState(() => _mode = s.first),
                    ),
                    // Stable key for E2E to switch to Player mode (tapping SegmentedButton segment is not key-addressable).
                    InkWell(
                      key: const Key('playerLoginMode'),
                      onTap: () => setState(() => _mode = 'player'),
                      child: const SizedBox(width: 1, height: 1),
                    ),
                    const SizedBox(height: 16),
                    AnimatedSwitcher(
                      duration: const Duration(milliseconds: 220),
                      child: _mode == 'director'
                          ? _directorPane()
                          : _playerPane(),
                    ),
                    const SizedBox(height: 16),
                    Container(height: 1, color: AppTheme.borderCol),
                    const SizedBox(height: 12),
                    if (!_pairingActive)
                      SizedBox(
                        height: 44,
                        child: OutlinedButton.icon(
                          key: const Key('devicePairingButton'),
                          onPressed: _checking ? null : _startPairing,
                          icon: const Icon(Icons.qr_code_2, size: 16),
                          label: const Text('SIGN IN WITH CODE'),
                        ),
                      )
                    else
                      _pairingCard(),
                  ],
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }

  Widget _directorPane() {
    return Column(
      key: const ValueKey('director'),
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        TextField(
          key: const Key('usernameField'),
          controller: _userCtrl,
          style: const TextStyle(fontSize: 14, color: AppTheme.textPrimary),
          decoration: const InputDecoration(
            labelText: 'Username',
            hintText: 'director',
            border: OutlineInputBorder(),
          ),
        ),
        const SizedBox(height: 12),
        TextField(
          key: const Key('passwordField'),
          controller: _passCtrl,
          style: const TextStyle(fontSize: 14, color: AppTheme.textPrimary),
          decoration: InputDecoration(
            labelText: 'Password',
            border: const OutlineInputBorder(),
            suffixIcon: IconButton(
              key: const Key('passwordVisibility'),
              tooltip: _obscurePassword ? 'Show password' : 'Hide password',
              icon: Icon(
                _obscurePassword
                    ? Icons.visibility_outlined
                    : Icons.visibility_off_outlined,
                size: 18,
                color: AppTheme.textSecondary,
              ),
              onPressed: () =>
                  setState(() => _obscurePassword = !_obscurePassword),
            ),
          ),
          obscureText: _obscurePassword,
        ),
        const SizedBox(height: 12),
        SizedBox(
          height: 48,
          child: ElevatedButton(
            onPressed: _checking ? null : _loginDirector,
            child: const Text('SIGN IN AS RACE DIRECTOR'),
          ),
        ),
        if (_oidcEnabled == true) ...[
          const SizedBox(height: 10),
          SizedBox(
            height: 48,
            child: OutlinedButton(
              key: const Key('ssoButton'),
              onPressed: _checking ? null : _openSso,
              child: _ssoWaiting
                  ? const Row(
                      mainAxisAlignment: MainAxisAlignment.center,
                      children: [
                        SizedBox(
                          height: 14,
                          width: 14,
                          child: CircularProgressIndicator(strokeWidth: 2),
                        ),
                        SizedBox(width: 8),
                        Text('WAITING FOR BROWSER'),
                      ],
                    )
                  : const Row(
                      mainAxisAlignment: MainAxisAlignment.center,
                      children: [
                        Icon(Icons.open_in_new, size: 14),
                        SizedBox(width: 8),
                        Text('SIGN IN WITH SSO'),
                      ],
                    ),
            ),
          ),
          const SizedBox(height: 8),
          const Text(
            'SSO opens in your browser. Finish signing in there and return here — the app picks up the session automatically.',
            style: TextStyle(fontSize: 11, color: AppTheme.textDim),
          ),
          if (_ssoWaiting)
            TextButton(
              key: const Key('cancelSsoButton'),
              onPressed: _cancelSso,
              child: const Text('CANCEL SIGN-IN'),
            ),
        ],
      ],
    );
  }

  Widget _playerPane() {
    return Column(
      key: const ValueKey('player'),
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (_racers.isNotEmpty) ...[
          DropdownButtonFormField<int>(
            key: const Key('racerField'),
            decoration: const InputDecoration(
              labelText: 'Pick racer',
              border: OutlineInputBorder(),
            ),
            dropdownColor: AppTheme.surface2,
            style: const TextStyle(fontSize: 14, color: AppTheme.textPrimary),
            items: _racers
                .map(
                  (r) => DropdownMenuItem<int>(
                    value: r['id'] as int,
                    child: Text(r['name'] as String),
                  ),
                )
                .toList(),
            onChanged: (v) => setState(() {
              _selectedRacerId = v;
              _selectedRacerName =
                  _racers.firstWhere((e) => e['id'] == v)['name'] as String;
            }),
          ),
          const SizedBox(height: 12),
        ] else ...[
          Container(
            key: const Key('playerEmptyHint'),
            padding: const EdgeInsets.all(10),
            decoration: BoxDecoration(
              color: AppTheme.surface,
              borderRadius: BorderRadius.circular(8),
              border: Border.all(color: AppTheme.borderCol),
            ),
            child: const Row(
              children: [
                Icon(Icons.info_outline, size: 14, color: AppTheme.textDim),
                SizedBox(width: 8),
                Expanded(
                  child: Text(
                    'No racers loaded yet. Check the connection above to load the racer list, or paste an existing token below.',
                    style: TextStyle(
                      fontSize: 11,
                      color: AppTheme.textSecondary,
                      height: 1.35,
                    ),
                  ),
                ),
              ],
            ),
          ),
          const SizedBox(height: 12),
        ],
        TextField(
          key: const Key('deviceNameField'),
          controller: _deviceCtrl,
          style: const TextStyle(fontSize: 14, color: AppTheme.textPrimary),
          decoration: const InputDecoration(
            labelText: 'Device name',
            hintText: 'Shown in your sessions',
            border: OutlineInputBorder(),
          ),
        ),
        const SizedBox(height: 12),
        SizedBox(
          height: 48,
          child: ElevatedButton(
            key: const Key('loginButton'),
            onPressed: _checking ? null : _loginPlayerPick,
            child: Text(
              _selectedRacerName == null
                  ? 'LOGIN AS SELECTED RACER'
                  : 'LOGIN AS $_selectedRacerName',
            ),
          ),
        ),
        const SizedBox(height: 16),
        Container(height: 1, color: AppTheme.borderCol),
        const SizedBox(height: 12),
        const Text(
          'Or paste existing token:',
          style: TextStyle(
            fontSize: 10,
            fontWeight: FontWeight.w700,
            letterSpacing: 1.0,
            color: AppTheme.textDim,
          ),
        ),
        const SizedBox(height: 8),
        TextField(
          controller: _tokenCtrl,
          style: const TextStyle(
            fontSize: 13,
            color: AppTheme.textPrimary,
            fontFeatures: [FontFeature.tabularFigures()],
          ),
          decoration: const InputDecoration(
            labelText: 'Player token',
            hintText: 'paste token',
            border: OutlineInputBorder(),
          ),
        ),
        const SizedBox(height: 10),
        SizedBox(
          height: 48,
          child: OutlinedButton(
            onPressed: _checking ? null : _validateToken,
            child: const Text('VALIDATE TOKEN & CONTINUE'),
          ),
        ),
      ],
    );
  }
}
