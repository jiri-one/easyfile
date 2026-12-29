import 'package:material_ui/material_ui.dart';

import '../backend/address.dart';
import '../backend/models.dart';
import '../l10n/app_localizations.dart';
import '../operations/choose.dart';
import '../services.dart';
import '../ui/ui.dart';
import 'connections.dart';

Future<Location?> chooseStart(BuildContext context) async {
  final t = AppLocalizations.of(context);
  final services = Services.of(context);
  final settings = services.settings;
  final places = await services.backend.client.places();
  if (!context.mounted) return null;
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
  var edit = false;
  final chosen = await choose<Location>(
    context,
    t.panelChoose,
    locations.toList(),
    (item) => switch (local[item]) {
      PlaceKind.home => t.panelHome,
      PlaceKind.root => t.panelFileSystem,
      _ => connections[item]?.name ?? folderName(t, item),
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
    action: (context) => FileButton(t.cmdConnections, () {
      edit = true;
      Navigator.pop(context);
    }),
  );
  if (!context.mounted) return null;
  if (edit) {
    final place = await showConnections(context);
    return place != null || !context.mounted ? place : chooseStart(context);
  }
  final shown = connections[chosen];
  if (shown == null) return chosen;
  final current = services.backend.connection(shown.id);
  // Edited since it was shown, it can lead to another machine.
  return current?.address != shown.address || current?.path != shown.path
      ? chooseStart(context)
      : openConnection(context, current!);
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
