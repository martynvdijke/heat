import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../services/gallery_saver.dart';

final photoPickerProvider = Provider<PhotoPicker>(
  (ref) => pickSnapshotPhoto,
);

final galleryPhotoSaverProvider = Provider<GalleryPhotoSaver>(
  (ref) => savePhotoToGallery,
);
