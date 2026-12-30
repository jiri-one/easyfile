import 'dart:async';

import 'package:flutter/foundation.dart';

import '../backend/address.dart';
import '../backend/backend.dart';
import '../backend/models.dart';
import 'plan.dart';
import 'rows.dart';

class CompareController extends ChangeNotifier {
  CompareController(this.backend, this.query);

  final Backend backend;
  CompareQuery query;
  final rows = Differences();
  final _pending = <Difference>[];
  Completer<void>? _abort;
  StreamSubscription<CompareEvent>? _stream;
  Timer? _timer;
  bool _published = false;
  CompareDone? _summary;
  CompareProgress? progress;
  Object? error;
  Plan? _plan;

  bool get running => _abort != null;
  CompareDone? get done => running ? null : _summary;
  Plan? get plan {
    final counts = done;
    if (counts == null || busy) return null;
    return _plan ??= Plan(query, counts, rows.items, rows.choice, permanent);
  }

  bool permanent(Location folder) =>
      switch (backend.connection(folder.fs)?.kind) {
        ConnectionKind.ftp || ConnectionKind.sftp => true,
        _ => false,
      };

  Future<void> compare({bool? content, String? leaveOut}) async {
    if (busy) return;
    _cancel();
    query = CompareQuery(
      query.left,
      query.right,
      content: content ?? query.content,
      leaveOut: leaveOut ?? query.leaveOut,
    );
    _pending.clear();
    rows.clear();
    error = null;
    _summary = null;
    progress = null;
    _plan = null;
    _published = false;
    final abort = _abort = Completer<void>();
    notifyListeners();
    try {
      final events = await backend.client.compare(query, abort: abort.future);
      if (_abort != abort) {
        await events.listen(null).cancel();
        return;
      }
      _stream = events.listen(
        _receive,
        onError: _finish,
        onDone: _finish,
        cancelOnError: true,
      );
    } catch (e) {
      if (_abort == abort) _finish(e);
    }
  }

  void _receive(CompareEvent event) {
    if (_summary != null) return _finish(const FormatException());
    switch (event) {
      case Difference():
        if (!event.path.split('/').every(validName)) {
          return _finish(const FormatException());
        }
        _pending.add(event);
      case CompareProgress():
        progress = event;
      case CompareDone():
        _summary = event;
    }
    _schedule();
  }

  void _schedule() {
    _timer ??= Timer(const Duration(milliseconds: 250), _flush);
  }

  void _finish([Object? failure]) {
    if (failure != null || _summary == null) {
      error = failure is BackendError
          ? failure
          : const BackendError(ErrorCode.offline, '');
      _summary = null;
    }
    _stream?.cancel();
    _stream = null;
    if (!_published || _timer == null) _flush();
  }

  void _flush() {
    _timer?.cancel();
    _timer = null;
    if (_pending.isNotEmpty) {
      rows.insert(_pending);
      _pending.clear();
    }
    if (_stream == null) _abort = null;
    _published = true;
    notifyListeners();
  }

  void _cancel() {
    _timer?.cancel();
    _timer = null;
    _abort?.complete();
    _abort = null;
    _stream?.cancel();
    _stream = null;
  }

  void stop() {
    _cancel();
    _summary = null;
    _flush();
  }

  void change(void Function(Differences) update) {
    if (busy) return;
    update(rows);
    _plan = null;
    notifyListeners();
  }

  final _jobs = <String, Job>{};
  final _early = <String, Job>{};
  final _forgotten = <String>{};
  StreamSubscription<String>? _removed;
  bool _starting = false;
  bool _closed = false;
  Object? jobError;
  bool get busy => _starting || _jobs.isNotEmpty;
  Iterable<Job> get jobs => _jobs.values.where(
    (job) => job.state.isFinished || !_forgotten.contains(job.id),
  );
  bool get finished =>
      !_starting && _jobs.isNotEmpty && jobs.every((j) => j.state.isFinished);

  Future<void> start(Plan approved) async {
    if (approved != plan || _closed) return;
    _starting = true;
    jobError = null;
    backend.addListener(_updated);
    _removed = backend.removedJobs.listen((id) {
      if (_starting || _jobs.containsKey(id)) _forgotten.add(id);
      if (_jobs.containsKey(id)) _flush();
    });
    notifyListeners();
    try {
      for (final spec in approved.jobs) {
        final job = await backend.client.start(spec);
        _jobs[job.id] = _early.remove(job.id) ?? job;
        if (!_closed) _updated();
      }
    } catch (error) {
      jobError = error;
    } finally {
      _starting = false;
      _early.clear();
      if (!_closed) {
        if (_jobs.isEmpty) _unfollow();
        _updated(initial: true);
      }
    }
  }

  void _updated({bool initial = false}) {
    var changed = initial;
    for (final job in backend.jobs) {
      final previous = _jobs[job.id];
      if (previous == null) {
        // The job can finish and disappear before the POST tells us its id.
        if (_starting && job.state.isFinished) _early[job.id] = job;
        continue;
      }
      if (previous.state.isFinished || identical(previous, job)) continue;
      _jobs[job.id] = job;
      changed = true;
    }
    if (!changed) return;
    if (initial || finished) {
      _flush();
    } else {
      _schedule();
    }
  }

  void _unfollow() {
    backend.removeListener(_updated);
    _removed?.cancel();
    _removed = null;
    _forgotten.clear();
  }

  void refresh() {
    if (!finished || _closed) return;
    for (final job in jobs) {
      jobError ??= job.errors.firstOrNull;
    }
    _unfollow();
    _jobs.clear();
    compare();
  }

  @override
  void dispose() {
    _closed = true;
    _cancel();
    _unfollow();
    super.dispose();
  }
}
