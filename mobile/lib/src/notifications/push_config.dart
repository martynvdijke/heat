/// The server's answer to `GET /api/push/config`.
///
/// The Firebase client configuration is handed over here instead of being
/// baked into the build, so the app ships without a google-services.json.
class PushConfig {
  const PushConfig({
    required this.enabled,
    this.apiKey = '',
    this.appId = '',
    this.messagingSenderId = '',
    this.projectId = '',
  });

  /// The server's master switch for Android push, already accounting for a
  /// complete Firebase app configuration.
  final bool enabled;

  final String apiKey;
  final String appId;
  final String messagingSenderId;
  final String projectId;

  /// Push can only start when the server switched it on and supplied every
  /// field Firebase needs; a half-filled answer is treated as absent.
  bool get usable =>
      enabled &&
      apiKey.isNotEmpty &&
      appId.isNotEmpty &&
      messagingSenderId.isNotEmpty &&
      projectId.isNotEmpty;

  factory PushConfig.fromJson(Map<String, dynamic> json) {
    final firebase = json['firebase'];
    final config = firebase is Map ? firebase : const <String, dynamic>{};
    return PushConfig(
      enabled: json['enabled'] == true,
      apiKey: (config['api_key'] ?? '').toString().trim(),
      appId: (config['app_id'] ?? '').toString().trim(),
      messagingSenderId: (config['messaging_sender_id'] ?? '').toString().trim(),
      projectId: (config['project_id'] ?? '').toString().trim(),
    );
  }
}
