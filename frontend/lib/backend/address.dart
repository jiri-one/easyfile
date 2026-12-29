import '../l10n/app_localizations.dart';
import 'backend.dart';
import 'models.dart';

bool validName(String name) =>
    name.isNotEmpty &&
    name != '.' &&
    name != '..' &&
    !name.contains('/') &&
    !name.contains('\x00');

String folderName(AppLocalizations t, Location folder) =>
    folder.isRoot && folder.path.startsWith('/storage/emulated/')
    ? t.panelStorage
    : folder.name;

/// Folders as people read and type them: `/srv` on this machine, `NAS:/srv`
/// on a connection.
extension Addresses on Backend {
  Connection? _named(String name) {
    final found = connections.where((c) => c.id == name || c.name == name);
    return found.length == 1 ? found.single : null;
  }

  String machine(String fs) => connection(fs)?.name ?? fs;

  String address(Location place) {
    if (place.isLocal) return place.path;
    final name = machine(place.fs);
    final readable =
        name != local &&
        !name.startsWith('/') &&
        !name.contains(':/') &&
        _named(name)?.id == place.fs;
    return '${readable ? name : place.fs}:${place.path}';
  }

  /// The short form for tabs and pinned places.
  String title(AppLocalizations t, Location place) => [
    if (!place.isLocal) '${machine(place.fs)}:',
    folderName(t, place),
  ].join(' ');

  /// Reads an address. Without a machine it belongs to the one of [base].
  Location? locate(String address, Location base) {
    if (address.isEmpty || address.contains('\x00')) return null;
    var fs = base.fs;
    var path = address;
    final colon = address.indexOf(':/');
    if (colon > 0 && !address.substring(0, colon).contains('/')) {
      final name = address.substring(0, colon);
      final known = name == local || name == base.fs;
      final match = known ? name : _named(name)?.id;
      if (match == null) return null;
      fs = match;
      path = address.substring(colon + 1);
    }
    var place = path.startsWith('/') ? Location('/', fs: fs) : base;
    for (final part in path.split('/')) {
      if (part.isEmpty || part == '.') continue;
      place = part == '..' ? place.parent : place.child(part);
    }
    return place;
  }
}
