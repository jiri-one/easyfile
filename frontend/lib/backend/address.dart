import '../l10n/app_localizations.dart';
import 'backend.dart';
import 'models.dart';

bool validName(String name) =>
    name.isNotEmpty &&
    name != '.' &&
    name != '..' &&
    !name.contains('/') &&
    !name.contains('\x00');

final _nameEscapes = RegExp(
  r'\u{10ff00}([\u{10ff00}-\u{10ffff}])|[\u{10ff80}-\u{10ffff}]',
  unicode: true,
);

String displayName(String name) {
  if (!name.contains('\udbff')) return name;
  return name.replaceAllMapped(_nameEscapes, (match) {
    final literal = match[1];
    if (literal != null) return literal;
    final byte = match[0]!.runes.single - 0x10ff00;
    return r'\x' + byte.toRadixString(16);
  });
}

String editedPath(String original, String text) {
  if (!original.contains('\udbff')) return text;
  // A typed backslash can be part of a real name.
  final parts = text.split('/');
  for (final (index, name) in original.split('/').indexed) {
    if (parts.elementAtOrNull(index) != displayName(name)) break;
    parts[index] = name;
  }
  return parts.join('/');
}

String folderName(AppLocalizations t, Location folder) =>
    folder.isRoot && folder.path.startsWith('/storage/emulated/')
    ? t.panelStorage
    : displayName(folder.name);

/// Folders as people read and type them: `/srv` on this machine, `NAS:/srv`
/// on a connection.
extension Addresses on Backend {
  Connection? _named(String name) {
    final found = connections.where((c) => c.id == name || c.name == name);
    return found.length == 1 ? found.single : null;
  }

  String machine(String fs) => connection(fs)?.name ?? fs;

  String address(Location place) {
    final path = displayName(place.path);
    if (place.isLocal) return path;
    final name = machine(place.fs);
    final readable =
        name != local &&
        !name.startsWith('/') &&
        !name.contains(':/') &&
        _named(name)?.id == place.fs;
    return '${readable ? name : place.fs}:$path';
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
    if (fs == base.fs) path = editedPath(base.path, path);
    var place = path.startsWith('/') ? Location('/', fs: fs) : base;
    for (final part in path.split('/')) {
      if (part.isEmpty || part == '.') continue;
      place = part == '..' ? place.parent : place.child(part);
    }
    return place;
  }
}
