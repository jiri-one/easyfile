import 'dart:async';

import 'package:flutter/foundation.dart';

import '../backend/backend.dart';
import '../backend/models.dart';
import 'order.dart';

class PanelController extends ChangeNotifier {
  PanelController(
    this.backend,
    Location initial, {
    this.hidden = false,
    this.sort = ColumnId.name,
    this.descending = false,
  }) : _history = [initial];

  final Backend backend;
  final List<Location> _history;
  int _position = 0;
  bool hidden;
  ColumnId sort;
  bool descending;
  Listing? _listing;
  Rows _rows = Rows(const [], 0);
  Completer<void>? _request;
  final _counting = <String, Completer<void>>{};
  bool _dirty = false;
  bool _disposed = false;
  Object? error;
  int cursor = 0;
  int page = 10;
  int? _anchor;
  final selected = <String>{};
  final sizes = <String, int>{};
  int selectedBytes = 0;
  String search = '';
  bool get noMatch =>
      search.isNotEmpty && current?.searchKey.contains(fold(search)) != true;
  String? editing;
  bool editingPath = false;

  bool get canBack => _position > 0;
  bool get canForward => _position + 1 < _history.length;
  Location get folder => _history[_position];
  List<Location> get history => _history.reversed.toSet().toList();
  bool get offline =>
      !folder.isLocal &&
      backend.connection(folder.fs)?.state != ConnectionState.online;
  bool get loading => _request != null;
  bool get ready => !offline && error == null && _listing != null;
  Space? get space => _listing?.space;
  List<FileItem> get items => _rows.items;
  int get totalBytes => _rows.bytes + sizes.values.fold(0, (a, b) => a + b);
  int get first => folder.isRoot ? 0 : 1;
  int get length => first + items.length;
  bool get onParent => first == 1 && cursor == 0;
  FileItem? item(int index) =>
      index < first || index >= length ? null : items[index - first];
  FileItem? get current => item(cursor);
  FileRef file(FileItem row) =>
      (entry: row.entry, location: folder.child(row.entry.name));
  List<FileRef> get files => selected.isEmpty
      ? [if (current case final row?) file(row)]
      : [
          for (final row in items)
            if (selected.contains(row.entry.name)) file(row),
        ];

  void _stop() {
    _request?.complete();
    _request = null;
    _dirty = false;
    for (final c in _counting.values) {
      c.complete();
    }
    _counting.clear();
  }

  void _reset() {
    _stop();
    sizes.clear();
    _listing = null;
    _rows = Rows(const [], 0);
    selected.clear();
    selectedBytes = 0;
    _anchor = null;
    cursor = 0;
    search = '';
    editing = null;
    editingPath = false;
    error = null;
  }

  Future<void> go(Location destination, {String? focus}) {
    if (folder != destination) {
      _reset();
      _history.removeRange(_position + 1, _history.length);
      _history.add(destination);
      _position++;
    }
    return reload(focus: focus);
  }

  Future<void> up() => go(folder.parent, focus: folder.name);

  Future<void> travel(int delta) {
    final position = (_position + delta).clamp(0, _history.length - 1);
    final previous = folder;
    _reset();
    _position = position;
    return reload(focus: previous.parent == folder ? previous.name : null);
  }

  void changed() {
    if (editing != null || loading) {
      _dirty = true;
    } else {
      reload();
    }
  }

  Future<void> reload({String? focus, bool cached = false}) async {
    if (_disposed) return;
    _stop();
    error = null;
    if (offline) {
      _reset();
      notifyListeners();
      return;
    }
    final request = _request = Completer<void>();
    notifyListeners();
    try {
      final listing = cached && _listing != null
          ? _listing!
          : await backend.client.list(folder, abort: request.future);
      if (request != _request) return;
      final rows = await Rows.prepare(
        listing.entries,
        hidden,
        sort,
        descending,
      );
      if (request != _request) return;
      final name = focus ?? current?.entry.name;
      _listing = listing;
      _rows = rows;
      if (!cached) sizes.clear();
      final keep = <String>{};
      selectedBytes = 0;
      var index = 0;
      for (final row in items) {
        if (name == row.entry.name) cursor = first + index;
        if (selected.contains(row.entry.name)) {
          keep.add(row.entry.name);
          selectedBytes += _size(row);
        }
        index++;
      }
      selected.retainAll(keep);
      cursor = cursor.clamp(0, length > 0 ? length - 1 : 0);
      _anchor = null;
    } catch (e) {
      if (request == _request) error = e;
    } finally {
      if (request == _request) {
        _request = null;
        notifyListeners();
        if (_dirty && editing == null) changed();
      }
    }
  }

  Future<void> order(ColumnId column) {
    descending = sort == column && !descending;
    sort = column;
    return reload(cached: true);
  }

  void cancel() {
    if (editing != null || editingPath) {
      endEdit();
      return;
    }
    if (search.isNotEmpty) {
      search = '';
    } else {
      _stop();
      if (_listing == null && canBack) {
        travel(-1);
        return;
      }
    }
    notifyListeners();
  }

  void edit({bool path = false}) {
    editingPath = path;
    editing = path ? null : current?.entry.name;
    search = '';
    notifyListeners();
  }

  void endEdit() {
    editingPath = false;
    editing = null;
    notifyListeners();
    if (_dirty) changed();
  }

  int _size(FileItem row) => sizes[row.entry.name] ?? row.bytes;

  void _select(FileItem row, bool value) {
    final name = row.entry.name;
    if (value ? selected.add(name) : selected.remove(name)) {
      selectedBytes += value ? _size(row) : -_size(row);
    }
  }

  void move(int next, {bool range = false}) {
    if (length == 0) return;
    next = next.clamp(0, length - 1);
    if (range) {
      final anchor = _anchor ??= cursor;
      final low = anchor < next ? anchor : next;
      final high = anchor < next ? next : anchor;
      for (
        var i = cursor < next ? cursor : next;
        i <= (cursor < next ? next : cursor);
        i++
      ) {
        if (item(i) case final row?) _select(row, i >= low && i <= high);
      }
    } else {
      _anchor = null;
    }
    cursor = next;
    notifyListeners();
  }

  void toggle({bool advance = false, bool count = false}) {
    _anchor = null;
    final row = current;
    if (row != null) {
      final name = row.entry.name;
      _select(row, !selected.contains(name));
      if (count &&
          row.entry.isFolder &&
          !sizes.containsKey(name) &&
          !_counting.containsKey(name)) {
        _count(name);
      }
    }
    if (advance && cursor + 1 < length) cursor++;
    notifyListeners();
  }

  Future<void> _count(String name) async {
    final c = _counting[name] = Completer<void>();
    try {
      final size = await backend.client.size(
        folder.child(name),
        abort: c.future,
      );
      if (_counting[name] != c) return;
      sizes[name] = size.bytes;
      if (selected.contains(name)) selectedBytes += size.bytes;
    } catch (e) {
      if (_counting[name] == c) error = e;
    } finally {
      if (_counting[name] == c) {
        _counting.remove(name);
        notifyListeners();
      }
    }
  }

  bool counting(String name) => _counting.containsKey(name);

  void select(bool? value, {String? pattern}) {
    _anchor = null;
    final matcher = pattern == null
        ? null
        : RegExp(
            '^${RegExp.escape(pattern).replaceAll(r'\*', '.*').replaceAll(r'\?', '.')}\$',
            caseSensitive: false,
            unicode: true,
          );
    for (final item in items) {
      final name = item.entry.name;
      if (matcher == null || matcher.hasMatch(name)) {
        _select(item, value ?? !selected.contains(name));
      }
    }
    notifyListeners();
  }

  void find(String query, {int step = 0}) {
    search = query;
    if (query.isNotEmpty) {
      final text = fold(query);
      int? contains;
      for (var i = 0; i < items.length; i++) {
        final index = step == 0
            ? i
            : (cursor - first + (i + 1) * step) % items.length;
        final key = items[index].searchKey;
        if (key.startsWith(text) || (step != 0 && key.contains(text))) {
          contains = index;
          break;
        }
        if (contains == null && key.contains(text)) contains = index;
      }
      if (contains != null) cursor = first + contains;
    }
    notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    _stop();
    super.dispose();
  }
}
