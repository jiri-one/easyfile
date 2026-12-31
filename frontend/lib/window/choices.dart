import 'package:material_ui/material_ui.dart';

import '../backend/models.dart';
import '../commands/command.dart';
import '../l10n/app_localizations.dart';
import '../operations/choose.dart';
import '../operations/common.dart';
import '../services.dart';
import '../ui/ui.dart';

Future<Command?> commandMenu(
  BuildContext context,
  Command menu,
  bool Function(Command) enabled,
  Location folder,
) {
  final settings = Services.of(context).settings;
  final t = AppLocalizations.of(context);
  const files = [
    Command.open,
    Command.reveal,
    Command.openWith,
    Command.view,
    Command.edit,
    Command.rename,
    Command.copy,
    Command.move,
    Command.clipboard,
    Command.cut,
    Command.paste,
    Command.trash,
    Command.permanent,
    Command.pack,
    Command.unpack,
    Command.properties,
  ];
  const main = [
    Command.placesLeft,
    Command.placesRight,
    Command.connections,
    Command.jobs,
    Command.access,
    Command.bin,
    Command.settings,
    Command.keys,
    Command.search,
    Command.compare,
    Command.undo,
    Command.pin,
    Command.bookmark,
    Command.bookmarks,
    Command.history,
    Command.editPath,
    Command.copyLocation,
    Command.back,
    Command.forward,
    Command.home,
    Command.root,
    Command.reload,
    Command.newTab,
    Command.closeTab,
    Command.previousTab,
    Command.nextTab,
    Command.swap,
    Command.mkdir,
    Command.newText,
    Command.fileMenu,
    Command.terminal,
    Command.hidden,
    Command.all,
    Command.none,
    Command.invert,
    Command.addPattern,
    Command.removePattern,
    Command.tabs,
    Command.line,
    Command.functions,
    Command.status,
    Command.zoomIn,
    Command.zoomOut,
    Command.zoomReset,
    Command.quit,
  ];
  final entries = (menu == Command.menu ? main : files).where(enabled).toList();
  return choose(
    context,
    menu.label(t),
    entries,
    (cmd) => cmd.label(t),
    icon: (cmd) => cmd.icon,
    trailing: (cmd) => cmd.bindings(settings).join(', '),
    checked: (cmd) => switch (cmd) {
      Command.tabs => settings.showTabs,
      Command.line => settings.showCommandLine,
      Command.functions => settings.showFunctionKeys,
      Command.status => settings.showStatus,
      Command.hidden => settings.showHidden,
      Command.pin => settings.pinned.contains(folder),
      Command.bookmark => settings.bookmarks.contains(folder),
      _ => false,
    },
  );
}

Future<String?> askPattern(BuildContext context, Command command) async {
  final text = TextEditingController(text: '*')
    ..selection = const TextSelection(baseOffset: 0, extentOffset: 1);
  try {
    return await showSheet<String>(context, (context) {
      final t = AppLocalizations.of(context);
      void finish() => Navigator.pop(context, text.text);
      return FileDialog(
        title: command.label(t),
        actions: [
          FileButton(t.dialogCancel, () => Navigator.pop(context)),
          FileButton(t.dialogOK, finish, primary: true),
        ],
        child: FileField(
          t.panelPattern,
          controller: text,
          autofocus: true,
          onSubmitted: (_) => finish(),
        ),
      );
    });
  } finally {
    text.dispose();
  }
}
