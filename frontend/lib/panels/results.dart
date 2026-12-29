import 'dart:async';

import '../backend/backend.dart';
import '../backend/models.dart';
import 'order.dart';

class SearchResults {
  SearchResults(this.backend, this.query, this.compare, this.changed) {
    _jobs = backend.finishedJobs.listen(_completed);
  }

  final Backend backend;
  final SearchQuery query;
  final void Function() changed;
  Comparator<FileItem> compare;
  late final StreamSubscription<Job> _jobs;
  StreamSubscription<Found>? _subscription;
  Timer? _timer;
  final _pending = <FileItem>[];
  Rows rows = Rows([], 0);
  Object? error;
  String? focus;

  bool get running => _subscription != null;

  void start(Stream<Found> results) {
    stop();
    rows = Rows([], 0);
    error = null;
    focus = null;
    _subscription = results.listen(
      (match) {
        _pending.add(FileItem(match.entry, match));
        _timer ??= Timer(const Duration(milliseconds: 64), _flush);
      },
      onDone: _finish,
      onError: (Object e) {
        error = e;
        _finish();
      },
      cancelOnError: true,
    );
    changed();
  }

  void _flush() {
    _timer?.cancel();
    _timer = null;
    if (_pending.isNotEmpty) {
      _pending.sort(compare);
      final previous = rows.items;
      final merged = <FileItem>[];
      var i = 0;
      var total = rows.bytes;
      for (final item in _pending) {
        while (i < previous.length && compare(previous[i], item) < 0) {
          merged.add(previous[i++]);
        }
        merged.add(item);
        total += item.bytes;
      }
      merged.addAll(previous.skip(i));
      rows = Rows(merged, total);
      _pending.clear();
    }
    changed();
  }

  void sort(Comparator<FileItem> order) {
    compare = order;
    rows = Rows([...rows.items]..sort(compare), rows.bytes);
    _flush();
  }

  void renamed(FileItem row, String name) {
    final path = Location(row.id).parent.child(name).path;
    final old = row.entry;
    final entry = Entry(
      name: name,
      kind: old.kind,
      size: old.size,
      modified: old.modified,
      mode: old.mode,
      target: old.target,
      targetKind: old.targetKind,
    );
    final match = row.match!;
    final next = FileItem(entry, (
      entry: entry,
      path: path,
      offset: match.offset,
      line: match.line,
      text: match.text,
    ));
    rows = Rows(
      [for (final item in rows.items) item == row ? next : item]..sort(compare),
      rows.bytes,
    );
    focus = path;
    changed();
  }

  void _completed(Job job) {
    if (job.kind != JobKind.move &&
        job.kind != JobKind.delete &&
        job.kind != JobKind.trash) {
      return;
    }
    if (job.state != JobState.done) return;
    final removed = {
      for (final source in job.sources)
        if (source.fs == query.folder.fs &&
            !job.errors.any((e) => e.path == source.path))
          source.path,
    };
    if (removed.isEmpty) return;
    bool keep(FileItem row) {
      var path = row.id;
      while (path.isNotEmpty) {
        if (removed.contains(path)) return false;
        final slash = path.lastIndexOf('/');
        if (slash < 1) break;
        path = path.substring(0, slash);
      }
      return true;
    }

    _pending.retainWhere(keep);
    final retained = rows.items.where(keep).toList();
    if (retained.length == rows.items.length) return;
    rows = Rows(retained, retained.fold(0, (n, item) => n + item.bytes));
    changed();
  }

  void _finish() {
    _subscription = null;
    _flush();
  }

  void stop() {
    if (!running) return;
    _subscription?.cancel();
    _finish();
  }

  void dispose() {
    _subscription?.cancel();
    _jobs.cancel();
    _timer?.cancel();
  }
}
