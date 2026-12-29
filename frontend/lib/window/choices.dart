import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../backend/models.dart' hide ConnectionState;
import '../commands/command.dart';
import '../l10n/app_localizations.dart';
import '../operations/common.dart';
import '../panels/edit.dart';
import '../services.dart';
import '../ui/ui.dart';

Future<T?> choose<T>(
  BuildContext context,
  String title,
  List<T> items,
  String Function(T) label, {
  IconData? Function(T)? icon,
  String Function(T)? trailing,
  bool Function(T)? checked,
}) => showSheet<T>(context, (context) {
  final t = AppLocalizations.of(context);
  return FileDialog(
    title: title,
    scrollable: false,
    child: items.isEmpty
        ? Text(t.panelNoPlaces)
        : CallbackShortcuts(
            bindings: {
              const SingleActivator(LogicalKeyboardKey.arrowUp): () =>
                  FocusManager.instance.primaryFocus?.previousFocus(),
              const SingleActivator(LogicalKeyboardKey.arrowDown): () =>
                  FocusManager.instance.primaryFocus?.nextFocus(),
            },
            child: ListView(
              shrinkWrap: true,
              children: [
                for (final item in items)
                  FileRow(
                    autofocus: item == items.first,
                    onPressed: () => Navigator.pop(context, item),
                    child: Row(
                      children: [
                        if (icon != null)
                          SizedBox(
                            width: 32,
                            child: icon(item) == null
                                ? null
                                : Icon(icon(item), size: 22),
                          ),
                        Expanded(
                          child: Text(
                            label(item),
                            maxLines: 3,
                            overflow: TextOverflow.ellipsis,
                          ),
                        ),
                        if (checked?.call(item) == true)
                          const Icon(Icons.check),
                        if (trailing != null &&
                            !isPhone(context) &&
                            trailing(item).isNotEmpty)
                          Flexible(
                            child: Align(
                              alignment: Alignment.centerRight,
                              child: Text(
                                trailing(item),
                                style: const TextStyle(color: secondaryInk),
                                textAlign: TextAlign.right,
                              ),
                            ),
                          ),
                      ],
                    ),
                  ),
              ],
            ),
          ),
  );
});

Future<Location?> choosePlace(
  BuildContext context,
  String title,
  List<Location> places,
) => choose(
  context,
  title,
  places,
  displayPath,
  icon: (folder) => folder.isLocal ? Icons.folder_outlined : Icons.lan_outlined,
);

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
    Command.undo,
    Command.pin,
    Command.bookmark,
    Command.bookmarks,
    Command.history,
    Command.editPath,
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
