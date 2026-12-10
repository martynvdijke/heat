import 'package:flutter/material.dart';

/// App-wide navigator handle so services (such as the API client's 401
/// handler) can send the user back to onboarding without a BuildContext.
final GlobalKey<NavigatorState> appNavigatorKey = GlobalKey<NavigatorState>();
