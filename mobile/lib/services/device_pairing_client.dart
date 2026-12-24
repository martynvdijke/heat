import 'package:dio/dio.dart';

/// Error raised while starting or polling a device pairing request.
class PairingException implements Exception {
  final String message;
  final int? statusCode;

  const PairingException(this.message, {this.statusCode});

  @override
  String toString() => message;
}

/// Response of `POST /auth/device/start`.
class DevicePairingStart {
  final String deviceCode;
  final String userCode;
  final String verificationUri;
  final String verificationUriComplete;
  final int expiresIn;
  final int interval;

  const DevicePairingStart({
    required this.deviceCode,
    required this.userCode,
    required this.verificationUri,
    required this.verificationUriComplete,
    required this.expiresIn,
    required this.interval,
  });

  factory DevicePairingStart.fromJson(Map<String, dynamic> json) {
    String requiredString(String key) {
      final value = json[key];
      if (value is! String || value.trim().isEmpty) {
        throw PairingException('The server returned no $key.');
      }
      return value.trim();
    }

    final userCode = requiredString('user_code').toUpperCase();
    if (userCode.length != 6) {
      throw PairingException('The server returned an invalid pairing code.');
    }
    final expires = (json['expires_in'] as num?)?.toInt() ?? 600;
    final interval = (json['interval'] as num?)?.toInt() ?? 2;
    return DevicePairingStart(
      deviceCode: requiredString('device_code'),
      userCode: userCode,
      verificationUri: requiredString('verification_uri'),
      verificationUriComplete:
          (json['verification_uri_complete'] as String?)?.trim().isNotEmpty ==
              true
          ? (json['verification_uri_complete'] as String).trim()
          : requiredString('verification_uri'),
      expiresIn: expires <= 0 ? 600 : expires,
      interval: interval <= 0 ? 2 : interval,
    );
  }

  /// Grouped display form, e.g. `K7M-4QX`. The wire code stays `K7M4QX`.
  String get displayCode => userCode.length == 6
      ? '${userCode.substring(0, 3)}-${userCode.substring(3)}'
      : userCode;

  DateTime deadlineFrom(DateTime now) => now.add(Duration(seconds: expiresIn));
}

/// Credential and identity returned by a successful poll.
class DevicePairingApproved {
  final String token;
  final String tokenType;
  final String? cookieName;
  final String? csrf;
  final int? expiresIn;
  final int? racerId;
  final String? racerName;
  final Map<String, dynamic> user;

  const DevicePairingApproved({
    required this.token,
    required this.tokenType,
    this.cookieName,
    this.csrf,
    this.expiresIn,
    this.racerId,
    this.racerName,
    this.user = const {},
  });

  factory DevicePairingApproved.fromJson(Map<String, dynamic> json) {
    final token = (json['token'] ?? json['session'] ?? '').toString().trim();
    if (token.isEmpty) {
      throw const PairingException('The server returned no sign-in token.');
    }
    final racerIdValue = json['racer_id'];
    final racerId = racerIdValue is num
        ? racerIdValue.toInt()
        : int.tryParse('$racerIdValue');
    final racerName = (json['racer_name'] as String?)?.trim();
    final user = json['user'] is Map
        ? Map<String, dynamic>.from(json['user'] as Map)
        : <String, dynamic>{};
    return DevicePairingApproved(
      token: token,
      tokenType: (json['token_type'] as String?)?.trim().isNotEmpty == true
          ? (json['token_type'] as String).trim()
          : (racerId != null ? 'Bearer' : 'Cookie'),
      cookieName: (json['cookie_name'] as String?)?.trim(),
      csrf: (json['csrf'] as String?)?.trim(),
      expiresIn: (json['expires_in'] as num?)?.toInt(),
      racerId: racerId,
      racerName: racerName,
      user: user,
    );
  }

  /// A racer approval issues a player token instead of an admin session cookie.
  bool get isPlayer =>
      racerId != null && racerName != null && racerName!.isNotEmpty;
}

enum DevicePairingPollStatus {
  approved,
  pending,
  slowDown,
  accessDenied,
  expired,
  invalidGrant,
}

class DevicePairingPollResult {
  final DevicePairingPollStatus status;
  final DevicePairingApproved? approved;
  final int? retryAfterSeconds;
  final String? message;

  const DevicePairingPollResult({
    required this.status,
    this.approved,
    this.retryAfterSeconds,
    this.message,
  });

  bool get isApproved =>
      status == DevicePairingPollStatus.approved && approved != null;
}

/// Client for the server's 6-character Device Pairing v1 endpoints. Both
/// endpoints are public JSON: no session cookie or CSRF header is sent.
class DevicePairingClient {
  final Dio _dio;

  DevicePairingClient({Dio? dio})
    : _dio =
          dio ??
          Dio(
            BaseOptions(
              connectTimeout: const Duration(seconds: 5),
              receiveTimeout: const Duration(seconds: 10),
            ),
          );

  static String _normalizeBase(String serverUrl) {
    var base = serverUrl.trim();
    while (base.endsWith('/')) {
      base = base.substring(0, base.length - 1);
    }
    return base;
  }

  static String _errorDescription(Map<String, dynamic>? data, String fallback) {
    final description = data?['error_description'];
    if (description is String && description.trim().isNotEmpty) {
      return description.trim();
    }
    final error = data?['error'];
    if (error is String && error.trim().isNotEmpty) {
      return error.trim();
    }
    return fallback;
  }

  static int? _retryAfter(Response<dynamic> response) {
    final raw = response.headers.value('retry-after');
    if (raw == null) return null;
    return int.tryParse(raw.trim());
  }

  static Map<String, dynamic>? _asMap(Object? data) =>
      data is Map ? Map<String, dynamic>.from(data) : null;

  /// Starts a pairing request and returns the code the user enters in the
  /// browser, plus the verification URL.
  Future<DevicePairingStart> start(
    String serverUrl, {
    String? deviceName,
  }) async {
    final base = _normalizeBase(serverUrl);
    if (base.isEmpty) {
      throw const PairingException('Enter a server URL first.');
    }
    final Response<dynamic> res;
    try {
      res = await _dio.post(
        '$base/auth/device/start',
        data: {'device_name': (deviceName ?? '').trim()},
        options: Options(
          headers: {'Accept': 'application/json'},
          contentType: 'application/json',
          validateStatus: (_) => true,
        ),
      );
    } on DioException catch (e) {
      throw PairingException(
        'Could not reach the server: ${e.message ?? e.type.name}',
      );
    }
    final data = _asMap(res.data);
    if (res.statusCode != 200 || data == null) {
      throw PairingException(
        _errorDescription(
          data,
          'Could not start device sign-in (HTTP ${res.statusCode}).',
        ),
        statusCode: res.statusCode,
      );
    }
    return DevicePairingStart.fromJson(data);
  }

  /// Polls once. Protocol errors become typed results; transport failures
  /// propagate so the UI can back off and retry until the deadline.
  Future<DevicePairingPollResult> poll(
    String serverUrl,
    String deviceCode,
  ) async {
    final base = _normalizeBase(serverUrl);
    if (base.isEmpty) {
      throw const PairingException('Enter a server URL first.');
    }
    final Response<dynamic> res;
    try {
      res = await _dio.post(
        '$base/auth/device/poll',
        data: {'device_code': deviceCode},
        options: Options(
          headers: {'Accept': 'application/json'},
          contentType: 'application/json',
          validateStatus: (_) => true,
        ),
      );
    } on DioException catch (e) {
      throw PairingException(
        'Could not reach the server: ${e.message ?? e.type.name}',
      );
    }
    final data = _asMap(res.data);
    final retryAfter = _retryAfter(res);
    if (res.statusCode == 200) {
      if (data == null) {
        throw const PairingException(
          'The server returned an invalid pairing response.',
        );
      }
      return DevicePairingPollResult(
        status: DevicePairingPollStatus.approved,
        approved: DevicePairingApproved.fromJson(data),
      );
    }
    final error = (data?['error'] ?? '').toString().trim();
    final message = _errorDescription(
      data,
      'Device sign-in failed (HTTP ${res.statusCode}).',
    );
    switch (error) {
      case 'authorization_pending':
        return DevicePairingPollResult(
          status: DevicePairingPollStatus.pending,
          retryAfterSeconds: retryAfter ?? 2,
          message: message,
        );
      case 'slow_down':
        return DevicePairingPollResult(
          status: DevicePairingPollStatus.slowDown,
          retryAfterSeconds: retryAfter ?? 5,
          message: message,
        );
      case 'access_denied':
        return DevicePairingPollResult(
          status: DevicePairingPollStatus.accessDenied,
          message: message,
        );
      case 'expired_token':
        return DevicePairingPollResult(
          status: DevicePairingPollStatus.expired,
          message: message,
        );
      case 'invalid_grant':
        return DevicePairingPollResult(
          status: DevicePairingPollStatus.invalidGrant,
          message: message,
        );
      default:
        if (res.statusCode == 429 || res.statusCode == 503) {
          return DevicePairingPollResult(
            status: DevicePairingPollStatus.slowDown,
            retryAfterSeconds: retryAfter ?? 5,
            message: message,
          );
        }
        throw PairingException(message, statusCode: res.statusCode);
    }
  }
}
