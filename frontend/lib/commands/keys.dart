import 'package:material_ui/material_ui.dart';

import '../l10n/app_localizations.dart';
import '../services.dart';
import '../ui/ui.dart';
import 'command.dart';

Future<void> showKeys(BuildContext context) => showFileDialog<void>(context, (
  context,
) {
  final t = AppLocalizations.of(context);
  final settings = Services.of(context).settings;
  return FileDialog(
    title: t.cmdKeys,
    scrollable: false,
    child: ListView(
      children: [
        for (final cmd in Command.values) Text(cmd.tooltip(context, settings)),
      ],
    ),
  );
});
