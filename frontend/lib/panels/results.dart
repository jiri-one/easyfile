import 'dart:async';
import 'dart:math';

import '../backend/backend.dart';
import '../backend/models.dart';
import 'order.dart';

class SearchResults {
  SearchResults(this.backend, this.query, this.compare, this.changed) {
    _jobs = backend.finishedJobs.listen(_completed);
  }

  // Rows start to leave soon even where every file takes a moment.
  static const _batch = 256;

  final Backend backend;
  final SearchQuery query;
  final void Function() changed;
  Comparator<FileItem> compare;
  late final StreamSubscription<Job> _jobs;
  StreamSubscription<Found>? _subscription;
  Timer? _timer;
  int _generation = 0;
  final _pending = <FileItem>[];
  Rows rows = Rows([], 0);
  Object? error;
  String? focus;

  bool get running => _subscription != null;

  void start(Stream<Found> results) {
    stop();
    _generation++;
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

  void _remove(Set<FileItem> gone) {
    _pending.removeWhere(gone.contains);
    final kept = rows.items.where((row) => !gone.contains(row)).toList();
    if (kept.length == rows.items.length) return;
    rows = Rows(kept, kept.fold(0, (n, item) => n + item.bytes));
    changed();
  }

  /// Removes the rows of the paths that no longer exist, returns the others.
  Future<List<FileItem>> _check(Map<String, List<FileItem>> found) async {
    final generation = _generation;
    final left = <FileItem>[];
    final paths = found.keys.toList();
    for (var i = 0; i < paths.length; i += _batch) {
      final part = paths.sublist(i, min(i + _batch, paths.length));
      final errors = await backend.client.check(query.folder.fs, part);
      if (generation != _generation) return const [];
      final gone = <FileItem>{};
      for (final path in part) {
        if (errors[path]?.code == ErrorCode.notFound) {
          gone.addAll(found[path]!);
        } else {
          left.addAll(found[path]!);
        }
      }
      _remove(gone);
    }
    return left;
  }

  Future<void> _completed(Job job) async {
    if (job.kind != JobKind.move &&
        job.kind != JobKind.delete &&
        job.kind != JobKind.trash) {
      return;
    }
    if (job.state != JobState.done) return;
    final sources = {
      for (final source in job.sources)
        if (source.fs == query.folder.fs &&
            !job.errors.any((e) => e.path == source.path))
          source.path,
    };
    if (sources.isEmpty) return;
    final affected = <String, List<FileItem>>{};
    for (final row in rows.items.followedBy(_pending)) {
      var path = row.id;
      while (path.isNotEmpty) {
        if (sources.contains(path)) {
          (affected[path] ??= []).add(row);
          break;
        }
        final slash = path.lastIndexOf('/');
        if (slash < 1) break;
        path = path.substring(0, slash);
      }
    }

    if (job.kind != JobKind.move) {
      _remove({for (final rows in affected.values) ...rows});
      return;
    }
    try {
      final left = await _check(affected);
      // A merged folder can contain both skipped and moved files.
      await _check({
        for (final row in left)
          if (!sources.contains(row.id)) row.id: [row],
      });
    } on Exception {
      // What cannot be checked stays.
    }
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
    _generation++;
    _subscription?.cancel();
    _jobs.cancel();
    _timer?.cancel();
  }
}
