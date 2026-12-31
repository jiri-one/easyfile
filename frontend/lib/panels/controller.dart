import 'dart:async';

import 'package:flutter/foundation.dart';

import '../backend/backend.dart';
import '../backend/models.dart';
import 'order.dart';
import 'results.dart';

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
  SearchResults? _results;
  bool get temporary => _results != null;
  bool get results => _position == 0 && temporary;
  SearchQuery? get query => results ? _results!.query : null;
  bool get searching => results && (loading || _results!.running);
  Object? get searchError => results ? _results!.error : null;
  void showResults(SearchQuery query, Stream<Found> stream) {
    _results = SearchResults(
      backend,
      query,
      Rows.compare(sort, descending),
      _showResults,
    )..start(stream);
    _showResults();
  }

  void _showResults() {
    if (!results || _disposed) return;
    final set = _results!;
    final initial = items.isEmpty;
    final id = set.focus ?? current?.id;
    set.focus = null;
    _install(set.rows, id);
    if (initial && id == null && items.isNotEmpty) cursor = first;
    notifyListeners();
  }

  Future<void> repeat() async {
    final results = _results!..stop();
    _stop();
    final request = _request = Completer<void>();
    notifyListeners();
    try {
      final stream = await backend.client.search(
        results.query,
        abort: request.future,
      );
      if (request == _request) {
        _request = null;
        results.start(stream);
      } else {
        await stream.listen(null).cancel();
      }
    } catch (_) {
      if (request != _request) return;
      _request = null;
      notifyListeners();
      rethrow;
    }
  }

  void renamed(FileItem row, String value) {
    if (results) {
      _results!.renamed(row, value);
    } else {
      _focusAfterRename = value;
      _pending = null;
      _pause?.cancel();
      _pause = null;
    }
    endEdit();
  }

  Rows _rows = Rows(const [], 0);
  Completer<void>? _request;
  final _counting = <String, Completer<void>>{};
  bool _quiet = false;
  bool? _pending;
  Timer? _pause;
  bool _disposed = false;
  Object? error;
  final position = ValueNotifier(0);
  int get cursor => position.value;
  set cursor(int value) => position.value = value;
  int Function(bool down)? turn;
  int? _anchor;
  final selected = <String>{};
  final sizes = <String, int>{};
  int selectedBytes = 0;
  String search = '';
  bool get noMatch =>
      search.isNotEmpty && current?.searchKey.contains(fold(search)) != true;
  String? message;
  Timer? _messageEnd;
  String? editing;
  String? _focusAfterRename;
  bool editingPath = false;

  bool get canBack => _position > 0;
  bool get canForward => _position + 1 < _history.length;
  Location get folder => _history[_position];
  List<Location> get history => _history.reversed.toSet().toList();
  bool get offline =>
      !folder.isLocal &&
      backend.connection(folder.fs)?.state != ConnectionState.online;
  bool get loading => _request != null && !_quiet;
  bool get ready => !offline && error == null && (results || _listing != null);
  Space? get space => _listing?.space;
  List<FileItem> get items => _rows.items;
  int get totalBytes => _rows.bytes + sizes.values.fold(0, (a, b) => a + b);
  int get first => folder.isRoot && !results ? 0 : 1;
  int get length => first + items.length;
  bool get onParent => first == 1 && cursor == 0;
  FileItem? item(int index) =>
      index < first || index >= length ? null : items[index - first];
  FileItem? get current => item(cursor);
  FileRef file(FileItem row) => (
    entry: row.entry,
    location: row.match == null
        ? folder.child(row.entry.name)
        : Location(row.id, fs: folder.fs),
  );
  List<FileRef> get files => selected.isEmpty
      ? [if (current case final row?) file(row)]
      : [
          for (final row in items)
            if (selected.contains(row.id)) file(row),
        ];

  void _stop() {
    _request?.complete();
    _request = null;
    _quiet = false;
    _pending = null;
    _stopCounting();
  }

  void _stopCounting() {
    for (final c in _counting.values) {
      c.complete();
    }
    _counting.clear();
  }

  void _reset() {
    if (results) _results!.focus = current?.id;
    _stop();
    sizes.clear();
    _focusAfterRename = null;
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
    message = null;
    _messageEnd?.cancel();
  }

  /// The entry of [parent] that leads to the current folder.
  String? _within(Location parent) {
    final prefix = parent.path == '/' ? '/' : '${parent.path}/';
    return folder.fs == parent.fs && folder.path.startsWith(prefix)
        ? folder.path.substring(prefix.length).split('/').first
        : null;
  }

  Future<void> go(Location destination, {String? focus}) {
    focus ??= _within(destination);
    if (folder != destination || results) {
      _reset();
      _history.removeRange(_position + 1, _history.length);
      _history.add(destination);
      _position++;
    }
    return reload(focus: focus);
  }

  Future<void> up() => go(results ? folder : folder.parent);

  Future<void> travel(int delta) {
    final position = (_position + delta).clamp(0, _history.length - 1);
    final focus = _within(_history[position]);
    _reset();
    _position = position;
    return reload(focus: focus);
  }

  /// A [quiet] change draws only a visible difference, once a second at most, because an e-ink
  /// screen flickers with every drawing and an arriving film changes its folder all the time.
  void changed({bool quiet = false}) {
    if (results) return;
    if (editing != null || _request != null || quiet && _pause != null) {
      _pending = quiet && (_pending ?? true);
      return;
    }
    if (quiet) {
      _pause = Timer(const Duration(seconds: 1), () {
        _pause = null;
        _resume();
      });
    }
    _reload(connectAgain: false, quiet: quiet);
  }

  void _resume() {
    if (_pending case final quiet? when editing == null && _request == null) {
      changed(quiet: quiet);
    }
  }

  (bool, ColumnId, bool) get _order => (hidden, sort, descending);

  Future<Rows> _prepare(Listing listing) =>
      Rows.prepare(listing.entries, hidden, sort, descending);

  Future<void> rearrange() async {
    final listing = _listing;
    if (listing == null || _disposed) return;
    final order = _order;
    final rows = await _prepare(listing);
    if (_disposed || listing != _listing || order != _order) return;
    _install(rows, current?.id);
    notifyListeners();
  }

  Future<void> reload({String? focus, bool connectAgain = true}) =>
      _reload(focus: focus, connectAgain: connectAgain);

  Future<void> _reload({
    String? focus,
    required bool connectAgain,
    bool quiet = false,
  }) async {
    if (_disposed) return;
    if (results) {
      _showResults();
      return;
    }
    quiet = quiet && ready;
    if (!quiet) _stop();
    _quiet = quiet;
    _pending = null;
    error = null;
    if (offline) {
      _reset();
      notifyListeners();
      backend.connect(folder.fs, again: connectAgain);
      return;
    }
    final request = _request = Completer<void>();
    if (!quiet) notifyListeners();
    try {
      final listing = await backend.client.list(folder, abort: request.future);
      while (request == _request) {
        final order = _order;
        final rows = await _prepare(listing);
        if (request != _request) return;
        if (order != _order) continue;
        if (editing != null) {
          // A row that moves loses the name that is being typed.
          _pending = quiet && (_pending ?? true);
          break;
        }
        quiet = quiet && rows.matches(_rows);
        final space = _listing?.space;
        _listing = listing;
        if (quiet) {
          quiet = listing.space == space;
          break;
        }
        _stopCounting();
        sizes.clear();
        _install(rows, focus ?? _focusAfterRename ?? current?.id);
        _focusAfterRename = null;
        break;
      }
    } catch (e) {
      if (request == _request) {
        error = e;
        quiet = false;
      }
    } finally {
      if (request == _request) {
        _request = null;
        if (!quiet) notifyListeners();
        _resume();
      }
    }
  }

  void _install(Rows rows, String? id) {
    _rows = rows;
    if (id != null ||
        editing != null ||
        selected.isNotEmpty ||
        sizes.isNotEmpty) {
      final keep = <String>{};
      final editor = editing;
      editing = null;
      selectedBytes = 0;
      for (final (index, row) in items.indexed) {
        if (row.id == id) cursor = first + index;
        if (row.id == editor) editing = editor;
        if (selected.contains(row.id)) {
          keep.add(row.id);
          selectedBytes += _size(row);
        }
      }
      selected.retainAll(keep);
      if (sizes.isNotEmpty) {
        sizes.keys
            .toSet()
            .difference(items.map((r) => r.id).toSet())
            .forEach(sizes.remove);
      }
    }
    cursor = cursor.clamp(0, length > 0 ? length - 1 : 0);
    _anchor = null;
  }

  Future<void> order(ColumnId column) async {
    descending = sort == column && !descending;
    sort = column;
    if (results) {
      _results!.sort(Rows.compare(sort, descending));
    } else {
      await rearrange();
    }
  }

  void cancel() {
    if (editing != null || editingPath) {
      endEdit();
      return;
    }
    if (search.isNotEmpty) {
      search = '';
    } else if (searching) {
      _stop();
      _results!.stop();
    } else {
      loading ? _stop() : _stopCounting();
      if (_listing == null && canBack) {
        travel(-1);
        return;
      }
    }
    notifyListeners();
  }

  void tell(String text) {
    if (_disposed) return;
    message = text;
    _messageEnd?.cancel();
    _messageEnd = Timer(const Duration(seconds: 3), () {
      message = null;
      notifyListeners();
    });
    notifyListeners();
  }

  void edit({bool path = false, FileItem? row}) {
    editingPath = path;
    editing = path ? null : (row ?? current)?.id;
    search = '';
    notifyListeners();
  }

  void endEdit() {
    editingPath = false;
    editing = null;
    notifyListeners();
    _resume();
  }

  int _size(FileItem row) => sizes[row.id] ?? row.bytes;

  void _select(FileItem row, bool value) {
    final name = row.id;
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
    final wasFolder = current?.entry.isFolder;
    cursor = next;
    if (range || search.isNotEmpty || wasFolder != current?.entry.isFolder) {
      search = '';
      notifyListeners();
    }
  }

  void toggle({bool advance = false, bool count = false}) {
    _anchor = null;
    final row = current;
    if (row != null) {
      final name = row.id;
      _select(row, !selected.contains(name));
      if (count &&
          row.entry.isFolder &&
          !sizes.containsKey(name) &&
          !_counting.containsKey(name)) {
        _count(name, file(row).location);
      }
    }
    if (advance && cursor + 1 < length) cursor++;
    notifyListeners();
  }

  Future<void> _count(String name, Location location) async {
    final c = _counting[name] = Completer<void>();
    try {
      final size = await backend.client.size(location, abort: c.future);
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
    if (_disposed) return;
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
        _select(item, value ?? !selected.contains(item.id));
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
    _pause?.cancel();
    _messageEnd?.cancel();
    position.dispose();
    _results?.dispose();
    _stop();
    super.dispose();
  }
}
