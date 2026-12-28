import 'package:gal/gal.dart';
import 'package:image_picker/image_picker.dart';

/// Picks one photo from [source] using the app's shared sizing and quality.
typedef PhotoPicker = Future<XFile?> Function(ImageSource source);

/// Saves the photo at [path] to the device gallery.
typedef GalleryPhotoSaver = Future<void> Function(String path);

Future<XFile?> pickSnapshotPhoto(ImageSource source) {
  final picker = ImagePicker();
  return picker.pickImage(
    source: source,
    maxWidth: 2048,
    maxHeight: 2048,
    imageQuality: 85,
  );
}

/// Copies a captured photo into the device gallery. Gal asks for the storage
/// permission on Android 9 and below when it is still needed.
Future<void> savePhotoToGallery(String path) => Gal.putImage(path);
