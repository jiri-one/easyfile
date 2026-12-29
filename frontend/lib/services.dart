import 'package:flutter/widgets.dart';

import 'backend/backend.dart';
import 'platform/host.dart';
import 'settings/settings.dart';

class Services extends InheritedWidget {
  const Services({
    super.key,
    required this.backend,
    required this.settings,
    required this.host,
    required super.child,
  });

  final Backend backend;
  final Settings settings;
  final Host host;

  static Services of(BuildContext context) =>
      context.getInheritedWidgetOfExactType<Services>()!;

  @override
  bool updateShouldNotify(Services oldWidget) => false;
}
