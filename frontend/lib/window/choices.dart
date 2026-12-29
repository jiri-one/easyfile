import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../backend/address.dart';
import '../backend/models.dart' hide ConnectionState;
import '../commands/command.dart';
import '../connections/connections.dart';
import '../l10n/app_localizations.dart';
import '../operations/common.dart';
import '../services.dart';
import '../ui/ui.dart';

Future<T?> choose<T>(
  BuildContext context,
  String title,
  List<T> items,
  String Function(T) label, {
  IconData? Function(T)? icon,
  String Function(T)? detail,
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
                          child: Wrap(
                            spacing: 12,
                            crossAxisAlignment: WrapCrossAlignment.center,
                            children: [
                              Text(
                                label(item),
                                maxLines: 3,
                                overflow: TextOverflow.ellipsis,
                              ),
                              if (detail != null)
                                Text(
                                  detail(item),
                                  maxLines: 2,
                                  overflow: TextOverflow.ellipsis,
                                  style: const TextStyle(
                                    color: secondaryInk,
                                    fontWeight: FontWeight.normal,
                                  ),
                                ),
                            ],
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

Future<Location?> chooseStart(BuildContext context, List<Place> places) async {
  final t = AppLocalizations.of(context);
  final services = Services.of(context);
  final settings = services.settings;
  final local = {for (final p in places) Location(p.path): p.kind};
  final connections = {
    for (final peer in services.backend.connections)
      Location(peer.path.isEmpty ? '/' : peer.path, fs: peer.id): peer,
  };
  final locations = {
    for (final place in local.entries)
      if (place.value == PlaceKind.home) place.key,
    ...settings.pinned,
    ...connections.keys,
    ...settings.bookmarks,
    ...local.keys,
  };
  final chosen = await choose<Location>(
    context,
    t.panelChoose,
    locations.toList(),
    (item) => switch (local[item]) {
      PlaceKind.home => t.panelHome,
      PlaceKind.root => t.panelFileSystem,
      _ => connections[item]?.name ?? item.name,
    },
    detail: (item) =>
        connections[item]?.address ?? services.backend.address(item),
    icon: (item) => switch (local[item]) {
      PlaceKind.home => Icons.home_outlined,
      PlaceKind.root => Icons.account_tree_outlined,
      PlaceKind.disk => Icons.storage_outlined,
      PlaceKind.removable => Icons.usb_outlined,
      PlaceKind.network => Icons.lan_outlined,
      PlaceKind.storage => Icons.phone_android_outlined,
      null when connections.containsKey(item) => Icons.computer_outlined,
      null when settings.pinned.contains(item) => Icons.push_pin_outlined,
      null => Icons.bookmark_outline,
    },
  );
  final connection = connections[chosen];
  return connection == null || !context.mounted
      ? chosen
      : openConnection(context, connection);
}

Future<Location?> choosePlace(
  BuildContext context,
  String title,
  List<Location> places,
) => choose(
  context,
  title,
  places,
  Services.of(context).backend.address,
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
