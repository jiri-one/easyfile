import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/foundation.dart';

import 'client.dart';
import 'models.dart';

class Backend extends ChangeNotifier {
  Backend(this.client);

  final BackendClient client;
  final _jobs = <String, Job>{};
  final _reported = <String, int>{};
  final _connections = <String, Connection>{};
  final _tried = <String>{};
  final _changes = StreamController<Location>.broadcast();
  final _finished = StreamController<Job>.broadcast();
  final _removed = StreamController<String>.broadcast();
  final _paired = StreamController<Device>.broadcast();
  Set<Location> _watched = {};
  WebSocket? _socket;
  BackendError? _eventError;
  Timer? _retry;
  bool _closed = false;
  int _delay = 1;
  bool _reconnect = false;

  bool get online => _socket != null;
  BackendError? get eventError => _eventError;
  List<Job> get jobs =>
      _jobs.values.toList()..sort((a, b) => a.started.compareTo(b.started));
  List<Connection> get connections => _connections.values.toList();
  Connection? connection(String id) => _connections[id];

  /// Without [again] a place that failed or was disconnected is left alone.
  void connect(String id, {bool again = true}) {
    if (connection(id)?.state != ConnectionState.offline) return;
    if (_tried.add(id) || again) client.connect(id).ignore();
  }

  Stream<Location> get changes => _changes.stream;
  void refresh(Location folder) {
    if (!_closed) _changes.add(folder);
  }

  Stream<Job> get finishedJobs => _finished.stream;
  Stream<String> get removedJobs => _removed.stream;
  Stream<Device> get pairedDevices => _paired.stream;

  set watched(Set<Location> folders) {
    if (setEquals(folders, _watched)) return;
    _watched = Set.of(folders);
    _watch();
  }

  void _watch() => _socket?.add(jsonEncode({'watch': _watched.toList()}));

  Future<void> start() async {
    try {
      final socket = await client.events();
      if (_closed) {
        await socket.close();
        return;
      }
      _socket = socket;
      _eventError = null;
      _delay = 1;
      // Reconnecting replays completed jobs, including deletions of names since reused.
      _reported.removeWhere((id, _) => !_jobs.containsKey(id));
      _jobs.clear();
      _connections.clear();
      _watch();
      if (_reconnect) _watched.forEach(_changes.add);
      notifyListeners();
      await for (final message in socket) {
        if (_closed) return;
        _receive(
          BackendEvent.fromJson(
            jsonDecode(message as String) as Json,
            jobs: _jobs,
          ),
        );
      }
    } on BackendError catch (error) {
      _eventError = error;
    } on IOException {
      // The service can be restarted while the app stays open.
    } finally {
      _socket = null;
      // Nobody closed these, so they may open again by themselves.
      for (final c in _connections.values) {
        if (c.state != ConnectionState.offline) _tried.remove(c.id);
      }
      _connections.clear();
      if (!_closed) {
        _reconnect = true;
        _retry = Timer(Duration(seconds: _delay), start);
        _delay = (_delay * 2).clamp(1, 30);
        notifyListeners();
      }
    }
  }

  void _receive(BackendEvent? event) {
    switch (event) {
      case JobEvent(:final job):
        _jobs[job.id] = job;
        if (job.state.isFinished && _reported[job.id] != job.finished) {
          _reported[job.id] = job.finished;
          _finished.add(job);
        }
      case JobRemoved(:final id):
        _jobs.remove(id);
        _reported.remove(id);
        _removed.add(id);
      case ConnectionEvent(:final connection):
        _connections[connection.id] = connection;
        if (connection.state != ConnectionState.offline) {
          _tried.add(connection.id);
        }
      case ConnectionRemoved(:final id):
        _connections.remove(id);
      case FolderChanged(:final location):
        return _changes.add(location);
      case DevicePaired(:final device):
        return _paired.add(device);
      case null:
        return;
    }
    notifyListeners();
  }

  @override
  void dispose() {
    _closed = true;
    _retry?.cancel();
    _socket?.close();
    _changes.close();
    _finished.close();
    _removed.close();
    _paired.close();
    client.close();
    super.dispose();
  }
}
