import 'dart:convert';
import 'dart:typed_data';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:heat/models/round_snapshot.dart';
import 'package:heat/models/season.dart';
import 'package:heat/providers/session_providers.dart';
import 'package:heat/providers/snapshot_providers.dart';
import 'package:heat/screens/snapshot_screen.dart';
import 'package:heat/services/gallery_saver.dart';
import 'package:heat/services/session_store.dart';
import 'package:heat/theme/app_theme.dart';
import 'package:image_picker/image_picker.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'test_fakes.dart';

// 1x1 transparent PNG so the preview can decode during widget tests.
final _photoBytes = Uint8List.fromList(
  base64Decode(
    'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=',
  ),
);

XFile _fakePhoto({String path = '/tmp/heat-camera-test.jpg'}) =>
    XFile.fromData(_photoBytes, path: path, mimeType: 'image/png');

Future<FakeApiClient> _pumpSnapshot(
  WidgetTester tester,
  void Function(FakeApiClient api) setup, {
  PhotoPicker? picker,
  GalleryPhotoSaver? saver,
}) async {
  SharedPreferences.setMockInitialValues({
    'base_url': 'https://heat.example.org',
    'session_cookie': 'abc',
  });
  final prefs = await SharedPreferences.getInstance();
  final store = SessionStore(prefs);
  final api = FakeApiClient(store: store);
  setup(api);
  await tester.pumpWidget(
    ProviderScope(
      overrides: [
        sessionStoreProvider.overrideWithValue(store),
        apiClientProvider.overrideWithValue(api),
        photoPickerProvider.overrideWithValue(picker ?? (_) async => null),
        galleryPhotoSaverProvider.overrideWithValue(saver ?? (_) async {}),
      ],
      child: MaterialApp(theme: AppTheme.dark, home: const SnapshotScreen()),
    ),
  );
  await tester.pumpAndSettle();
  return api;
}

void main() {
  testWidgets('season load shows error then empty state on retry', (tester) async {
    var fail = true;
    await _pumpSnapshot(tester, (api) {
      api.onFetchSeasons = () async {
        if (fail) {
          fail = false;
          throw Exception('offline');
        }
        return const <Season>[];
      };
    });

    expect(find.byKey(const Key('snapshotSeasonsError')), findsOneWidget);
    expect(find.textContaining('Could not load seasons'), findsOneWidget);
    expect(find.byKey(const Key('cameraButton')), findsOneWidget);
    expect(find.byKey(const Key('galleryButton')), findsOneWidget);

    await tester.tap(find.byKey(const Key('retrySnapshotSeasons')));
    await tester.pumpAndSettle();
    expect(find.byKey(const Key('snapshotSeasonsError')), findsNothing);
    expect(find.byKey(const Key('snapshotNoSeasons')), findsOneWidget);
    expect(find.textContaining('No active season'), findsOneWidget);
  });

  testWidgets('shows active seasons to choose from', (tester) async {
    await _pumpSnapshot(tester, (api) {
      api.onFetchSeasons = () async => const [
        Season(id: 2, name: '2026 Season', status: 'active', moduleIds: []),
        Season(id: 1, name: '2025 Season', status: 'archived', moduleIds: []),
      ];
    });
    expect(find.byKey(const Key('snapshotSeasonField')), findsOneWidget);
    expect(find.byKey(const Key('snapshotSeasonsError')), findsNothing);
  });

  testWidgets('camera capture saves the photo to the gallery once', (tester) async {
    final saved = <String>[];
    await _pumpSnapshot(
      tester,
      (api) {},
      picker: (_) async => _fakePhoto(path: '/tmp/heat-camera/IMG_1.jpg'),
      saver: (path) async => saved.add(path),
    );

    await tester.tap(find.byKey(const Key('cameraButton')));
    await tester.pumpAndSettle();

    expect(saved, ['/tmp/heat-camera/IMG_1.jpg']);
    expect(find.byKey(const Key('removePhoto')), findsOneWidget);
    expect(find.byType(Image), findsOneWidget);
  });

  testWidgets('gallery pick does not re-save the photo', (tester) async {
    final saved = <String>[];
    await _pumpSnapshot(
      tester,
      (api) {},
      picker: (_) async => _fakePhoto(path: '/tmp/DCIM/IMG_1.jpg'),
      saver: (path) async => saved.add(path),
    );

    await tester.tap(find.byKey(const Key('galleryButton')));
    await tester.pumpAndSettle();

    expect(saved, isEmpty);
    expect(find.byKey(const Key('removePhoto')), findsOneWidget);
    expect(find.byType(Image), findsOneWidget);
  });

  testWidgets('gallery save failure still allows preview and upload', (tester) async {
    var saveCalls = 0;
    final api = await _pumpSnapshot(
      tester,
      (api) {
        api.onFetchSeasons = () async => const [
          Season(id: 2, name: '2026 Season', status: 'active', moduleIds: []),
        ];
        api.onCreateRoundSnapshot = ({required raceName, required seasonId}) async =>
            {'id': 7};
        api.onFetchRoundSnapshot = (id) async => RoundSnapshot(
          id: id,
          seasonId: 2,
          raceName: 'Monaco GP',
          round: 4,
          status: 'draft',
          scores: const [],
        );
        api.onUploadImage = (_) async => 'https://heat.example.org/upload/1.jpg';
      },
      picker: (_) async => _fakePhoto(path: '/tmp/heat-camera/IMG_2.jpg'),
      saver: (_) async {
        saveCalls++;
        throw Exception('permission denied');
      },
    );

    await tester.tap(find.byKey(const Key('cameraButton')));
    await tester.pumpAndSettle();

    expect(saveCalls, 1);
    expect(find.byKey(const Key('removePhoto')), findsOneWidget);
    expect(find.byType(Image), findsOneWidget);

    await tester.tap(find.byKey(const Key('snapshotSeasonField')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('2026 Season').last);
    await tester.pumpAndSettle();
    await tester.enterText(find.byType(TextField), 'Monaco GP');
    await tester.ensureVisible(find.text('CREATE SNAPSHOT'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('CREATE SNAPSHOT'));
    await tester.pumpAndSettle();

    expect(api.uploadImageCalls, 1);
    expect(api.uploadedImageNames, ['IMG_2.jpg']);
    expect(find.textContaining('Uploaded: https://heat.example.org/upload/1.jpg'), findsOneWidget);
  });
}
