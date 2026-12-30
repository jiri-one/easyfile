import 'package:material_ui/material_ui.dart';

import 'app.dart';
import 'platform/host.dart';

/// E-ink flickers with every step of an animation and every blink of the text cursor.
class StillBinding extends WidgetsFlutterBinding {
  StillBinding() {
    EditableText.debugDeterministicCursor = true;
  }

  @override
  bool get disableAnimations => true;
}

Future<void> main() async {
  StillBinding();
  runApp(EasyFile(await createHost()));
}
