import 'dart:async';
import 'dart:convert';
import 'dart:typed_data';

import 'package:dio/dio.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:heat/services/device_pairing_client.dart';

typedef _StubResponse = ResponseBody Function(RequestOptions options);

class _StubAdapter implements HttpClientAdapter {
  _StubAdapter(this.handler);

  final _StubResponse handler;
  final List<RequestOptions> requests = [];

  @override
  Future<ResponseBody> fetch(
    RequestOptions options,
    Stream<Uint8List>? requestStream,
    Future<void>? cancelFuture,
  ) async {
    requests.add(options);
    return handler(options);
  }

  @override
  void close({bool force = false}) {}
}

ResponseBody _jsonBody(
  int status,
  Object body, {
  Map<String, List<String>>? headers,
}) {
  return ResponseBody.fromString(
    jsonEncode(body),
    status,
    headers: {
      Headers.contentTypeHeader: [Headers.jsonContentType],
      ...?headers,
    },
  );
}

DevicePairingClient _client(_StubAdapter adapter) {
  final dio = Dio(BaseOptions(baseUrl: 'https://heat.test'));
  dio.httpClientAdapter = adapter;
  return DevicePairingClient(dio: dio);
}

void main() {
  group('DevicePairingStart.fromJson', () {
    test('parses the start response and formats the grouped display code', () {
      final start = DevicePairingStart.fromJson({
        'device_code': 'abcDEF0123456789-_',
        'user_code': 'k7m4qx',
        'verification_uri': 'https://heat.test/auth/device',
        'verification_uri_complete':
            'https://heat.test/auth/device?code=K7M4QX',
        'expires_in': 600,
        'interval': 2,
      });
      expect(start.deviceCode, 'abcDEF0123456789-_');
      expect(start.userCode, 'K7M4QX');
      expect(start.displayCode, 'K7M-4QX');
      expect(start.expiresIn, 600);
      expect(start.interval, 2);
      expect(start.verificationUri, 'https://heat.test/auth/device');
      expect(start.verificationUriComplete, contains('code=K7M4QX'));
      final deadline = start.deadlineFrom(DateTime.utc(2026, 1, 1));
      expect(deadline, DateTime.utc(2026, 1, 1, 0, 10));
    });

    test('rejects missing fields and malformed codes', () {
      expect(
        () => DevicePairingStart.fromJson({'user_code': 'K7M4QX'}),
        throwsA(isA<PairingException>()),
      );
      expect(
        () => DevicePairingStart.fromJson({
          'device_code': 'd',
          'user_code': 'K7M4Q',
          'verification_uri': 'https://heat.test/auth/device',
        }),
        throwsA(isA<PairingException>()),
      );
      expect(
        () => DevicePairingStart.fromJson({
          'device_code': 'd',
          'user_code': 'K7M4QX',
          'verification_uri': 'https://heat.test/auth/device',
          'verification_uri_complete': '',
        }),
        returnsNormally,
      );
    });
  });

  group('DevicePairingApproved.fromJson', () {
    test('admin approval uses the cookie session token', () {
      final approved = DevicePairingApproved.fromJson({
        'token': 'session-token',
        'token_type': 'Cookie',
        'cookie_name': 'session',
        'session': 'session-token',
        'expires_in': 7776000,
        'user': {'id': 1, 'name': 'director', 'role': 'race_director'},
      });
      expect(approved.token, 'session-token');
      expect(approved.tokenType, 'Cookie');
      expect(approved.cookieName, 'session');
      expect(approved.isPlayer, isFalse);
      expect(approved.user['name'], 'director');
    });

    test('racer approval carries a player token and identity', () {
      final approved = DevicePairingApproved.fromJson({
        'token': 'player-token',
        'token_type': 'Bearer',
        'racer_id': 7,
        'racer_name': 'A. PROST',
        'user': {'id': 7, 'username': 'A. PROST', 'role': 'racer'},
      });
      expect(approved.isPlayer, isTrue);
      expect(approved.racerId, 7);
      expect(approved.racerName, 'A. PROST');
      expect(approved.tokenType, 'Bearer');
    });

    test('falls back to the session field and rejects an empty token', () {
      expect(DevicePairingApproved.fromJson({'session': 'sess'}).token, 'sess');
      expect(
        () => DevicePairingApproved.fromJson({'token': '  '}),
        throwsA(isA<PairingException>()),
      );
    });
  });

  group('DevicePairingClient', () {
    test('start posts unauthenticated JSON and parses the code', () async {
      late _StubAdapter adapter;
      adapter = _StubAdapter((options) {
        return _jsonBody(200, {
          'device_code': 'device-123',
          'user_code': 'K7M4QX',
          'verification_uri': 'https://heat.test/auth/device',
          'verification_uri_complete':
              'https://heat.test/auth/device?code=K7M4QX',
          'expires_in': 600,
          'interval': 2,
        });
      });
      final client = _client(adapter);
      final start = await client.start(
        'https://heat.test/',
        deviceName: ' Pit TV ',
      );
      expect(start.userCode, 'K7M4QX');
      expect(adapter.requests.single.method, 'POST');
      expect(adapter.requests.single.uri.path, '/auth/device/start');
      expect(adapter.requests.single.data, {'device_name': 'Pit TV'});
      expect(adapter.requests.single.headers.containsKey('Cookie'), isFalse);
      expect(
        adapter.requests.single.headers.containsKey('Authorization'),
        isFalse,
      );
    });

    test('start surfaces server errors as PairingException', () async {
      final adapter = _StubAdapter(
        (_) => _jsonBody(429, {
          'error': 'rate_limited',
          'error_description': 'Too many pairing requests.',
        }),
      );
      final client = _client(adapter);
      await expectLater(
        client.start('https://heat.test'),
        throwsA(
          isA<PairingException>()
              .having((e) => e.statusCode, 'statusCode', 429)
              .having(
                (e) => e.message,
                'message',
                contains('Too many pairing requests'),
              ),
        ),
      );
    });

    test(
      'poll maps approved, pending, slow_down and terminal errors',
      () async {
        var status = 400;
        var body = <String, dynamic>{};
        var headers = <String, List<String>>{};
        final adapter = _StubAdapter(
          (_) => _jsonBody(status, body, headers: headers),
        );
        final client = _client(adapter);

        body = {
          'error': 'authorization_pending',
          'error_description': 'Waiting',
        };
        headers = {
          'retry-after': ['2'],
        };
        var result = await client.poll('https://heat.test', 'device-123');
        expect(result.status, DevicePairingPollStatus.pending);
        expect(result.retryAfterSeconds, 2);

        body = {'error': 'slow_down', 'error_description': 'Slow down'};
        headers = {
          'retry-after': ['5'],
        };
        result = await client.poll('https://heat.test', 'device-123');
        expect(result.status, DevicePairingPollStatus.slowDown);
        expect(result.retryAfterSeconds, 5);

        body = {'error': 'access_denied'};
        headers = {};
        result = await client.poll('https://heat.test', 'device-123');
        expect(result.status, DevicePairingPollStatus.accessDenied);

        body = {'error': 'expired_token'};
        result = await client.poll('https://heat.test', 'device-123');
        expect(result.status, DevicePairingPollStatus.expired);

        body = {'error': 'invalid_grant'};
        result = await client.poll('https://heat.test', 'device-123');
        expect(result.status, DevicePairingPollStatus.invalidGrant);

        status = 200;
        body = {
          'token': 'session-token',
          'token_type': 'Cookie',
          'cookie_name': 'session',
          'session': 'session-token',
          'expires_in': 7776000,
          'user': {'id': 1, 'username': 'director', 'role': 'race_director'},
        };
        result = await client.poll('https://heat.test', 'device-123');
        expect(result.isApproved, isTrue);
        expect(result.approved!.token, 'session-token');
        expect(adapter.requests.last.uri.path, '/auth/device/poll');
        expect(adapter.requests.last.data, {'device_code': 'device-123'});
      },
    );

    test(
      'poll treats 429 as slow_down and unknown errors as exceptions',
      () async {
        final adapter = _StubAdapter(
          (_) => _jsonBody(
            429,
            {'error': 'rate_limited'},
            headers: {
              'retry-after': ['60'],
            },
          ),
        );
        final client = _client(adapter);
        final result = await client.poll('https://heat.test', 'device-123');
        expect(result.status, DevicePairingPollStatus.slowDown);
        expect(result.retryAfterSeconds, 60);

        final broken = _StubAdapter((_) => _jsonBody(500, {'error': 'boom'}));
        await expectLater(
          _client(broken).poll('https://heat.test', 'device-123'),
          throwsA(isA<PairingException>()),
        );
      },
    );
  });
}
