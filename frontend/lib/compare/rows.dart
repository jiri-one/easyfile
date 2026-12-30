import 'dart:math';

import '../backend/models.dart';
import '../panels/order.dart';
import 'plan.dart';

enum SortBy { path, leftSize, leftTime, change, rightSize, rightTime }

class Differences {
  final _keys = <Difference, String>{};
  final _overrides = <Difference, Change>{};
  final selected = <Difference>{};
  var items = <Difference>[];
  int cursor = 0;
  int page = 1;
  Difference? _anchor;
  SortBy sort = SortBy.path;
  bool descending = false;
  Direction direction = Direction.both;
  bool extras = false;

  Difference? get current => items.elementAtOrNull(cursor);
  Change choice(Difference row) =>
      _overrides[row] ?? proposal(row, direction, extras);

  void clear() {
    items.clear();
    _keys.clear();
    _overrides.clear();
    selected.clear();
    _anchor = null;
    cursor = 0;
  }

  void insert(List<Difference> batch) {
    final keep = current;
    for (final row in batch) {
      final names = row.path.split('/');
      final isFolder =
          row.left?.kind == EntryKind.dir || row.right?.kind == EntryKind.dir;
      _keys[row] = [
        for (final (i, name) in names.indexed)
          '${i < names.length - 1 || isFolder ? '0' : '1'}${nameKeyFor(name)}\x00$name',
      ].join('\x00');
    }
    batch.sort(_order);
    final merged = <Difference>[];
    var i = 0;
    for (final row in batch) {
      while (i < items.length && _order(items[i], row) < 0) {
        merged.add(items[i++]);
      }
      merged.add(row);
    }
    merged.addAll(items.skip(i));
    items = merged;
    if (keep != null) cursor = items.indexOf(keep);
  }

  void order(SortBy column) {
    descending = column == sort && !descending;
    sort = column;
    _sort();
  }

  void _sort() {
    final keep = current;
    items.sort(_order);
    if (keep != null) cursor = items.indexOf(keep);
    _anchor = null;
  }

  int _order(Difference a, Difference b) {
    int? value(Difference row) => switch (sort) {
      SortBy.path => null,
      SortBy.leftSize =>
        row.left == null ? null : row.tree?.bytes ?? row.left!.size,
      SortBy.leftTime => row.left?.modified,
      SortBy.change => choice(row).index,
      SortBy.rightSize =>
        row.right == null ? null : row.tree?.bytes ?? row.right!.size,
      SortBy.rightTime => row.right?.modified,
    };
    var result = 0;
    if (sort != SortBy.path) {
      result = (value(a) ?? -1).compareTo(value(b) ?? -1);
    }
    if (result == 0) result = _keys[a]!.compareTo(_keys[b]!);
    return descending ? -result : result;
  }

  void move(int next, {bool range = false}) {
    if (items.isEmpty) return;
    next = next.clamp(0, items.length - 1);
    if (range) {
      final anchor = items.indexOf(_anchor ??= items[cursor]);
      for (var i = min(cursor, next); i <= max(cursor, next); i++) {
        if (i >= min(anchor, next) && i <= max(anchor, next)) {
          selected.add(items[i]);
        } else {
          selected.remove(items[i]);
        }
      }
    } else {
      _anchor = null;
    }
    cursor = next;
  }

  void toggle({bool advance = false}) {
    final row = current;
    if (row == null) return;
    _anchor = null;
    if (!selected.remove(row)) selected.add(row);
    if (advance) move(cursor + 1);
  }

  void select(bool all) {
    _anchor = null;
    selected.clear();
    if (all) selected.addAll(items);
  }

  void reset(Direction value) {
    direction = value;
    extras = false;
    _overrides.clear();
    if (sort == SortBy.change) _sort();
  }

  void toggleExtras() {
    if (direction == Direction.both) return;
    extras = !extras;
    if (sort == SortBy.change) _sort();
  }

  void set(Change value, {bool toggle = false}) {
    final targets = selected.isEmpty ? [?current] : selected;
    final eligible = targets.where((item) => allows(item, value));
    final clear = toggle && eligible.every((item) => choice(item) == value);
    for (final row in eligible) {
      _overrides[row] = clear ? Change.skip : value;
    }
    if (sort == SortBy.change) _sort();
  }
}
