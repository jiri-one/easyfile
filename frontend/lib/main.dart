import 'package:material_ui/material_ui.dart';

import 'app.dart';
import 'platform/host.dart';

Future<void> main() async {
  WidgetsFlutterBinding.ensureInitialized();
  runApp(EasyFile(await createHost()));
}
