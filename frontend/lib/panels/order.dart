import 'dart:isolate';

import '../backend/models.dart';

enum ColumnId { name, ext, size, modified }

final _parts = RegExp(r'ch|[áčďéěíňóřšťúůýž]|\d+');
final _zeroes = RegExp(r'^0+');

String nameKeyFor(String name) {
  const special = {
    'á': 'a',
    'č': 'c{',
    'ď': 'd',
    'é': 'e',
    'ě': 'e',
    'ch': 'h{',
    'í': 'i',
    'ň': 'n',
    'ó': 'o',
    'ř': 'r{',
    'š': 's{',
    'ť': 't',
    'ú': 'u',
    'ů': 'u',
    'ý': 'y',
    'ž': 'z{',
  };
  return name.toLowerCase().replaceAllMapped(_parts, (match) {
    final part = match[0]!;
    if (special[part] case final key?) return key;
    final number = part.replaceFirst(_zeroes, '');
    return '0${number.length.toString().padLeft(3, '0')}$number';
  });
}

final _accents = RegExp(
  '[àáâäãåčćçďèéêëěìíîïľĺňñńòóôöõřŕšśťùúûüůýÿžź\u0300-\u036f]',
);
String fold(String name) =>
    name.toLowerCase().replaceAllMapped(_accents, (match) {
      const from = 'àáâäãåčćçďèéêëěìíîïľĺňñńòóôöõřŕšśťùúûüůýÿžź';
      const to = 'aaaaaacccdeeeeeiiiillnnnooooorrsstuuuuuyyzz';
      final index = from.indexOf(match[0]!);
      return index < 0 ? '' : to[index];
    });

class FileItem {
  FileItem(this.entry, [this.match])
    : nameKey = nameKeyFor(entry.name),
      searchKey = fold(entry.name) {
    final name = entry.name;
    final dot = entry.isFolder ? -1 : name.lastIndexOf('.');
    if (dot > 0 && dot < name.length - 1) {
      stem = name.substring(0, dot);
      extension = name.substring(dot + 1);
    } else {
      stem = name;
      extension = '';
    }
  }

  final Entry entry;
  final Found? match;
  String get id => match?.path ?? entry.name;
  final String nameKey;
  late final String stem;
  late final String extension;
  late final String extensionKey = nameKeyFor(extension);
  final String searchKey;
  int get bytes => entry.isFolder ? 0 : entry.size;
}

class Rows {
  Rows(this.items, this.bytes);
  final List<FileItem> items;
  final int bytes;

  bool matches(Rows other) =>
      items.length == other.items.length &&
      items.indexed.every((row) => row.$2.entry == other.items[row.$1].entry);

  static Future<Rows> prepare(
    List<Entry> entries,
    bool hidden,
    ColumnId sort,
    bool descending,
  ) async {
    Rows build() {
      final rows = <FileItem>[];
      var total = 0;
      for (final entry in entries) {
        if (!hidden && entry.isHidden) continue;
        final row = FileItem(entry);
        rows.add(row);
        total += row.bytes;
      }
      rows.sort(compare(sort, descending));
      return Rows(rows, total);
    }

    if (entries.length < 2000) return build();
    return Isolate.run(build);
  }

  static Comparator<FileItem> compare(ColumnId sort, bool descending) =>
      (a, b) {
        if (a.entry.isFolder != b.entry.isFolder) {
          return a.entry.isFolder ? -1 : 1;
        }
        var order = switch (sort) {
          ColumnId.name => 0,
          ColumnId.ext => a.extensionKey.compareTo(b.extensionKey),
          ColumnId.size => a.bytes.compareTo(b.bytes),
          ColumnId.modified => a.entry.modified.compareTo(b.entry.modified),
        };
        if (order == 0) order = a.nameKey.compareTo(b.nameKey);
        if (order == 0) order = a.entry.name.compareTo(b.entry.name);
        if (order == 0) order = a.id.compareTo(b.id);
        return descending ? -order : order;
      };
}
