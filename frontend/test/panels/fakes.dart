import 'dart:async';
import 'dart:typed_data';

import 'package:flutter/foundation.dart' show ValueNotifier;
import 'package:flutter_test/flutter_test.dart';
import 'package:easyfile/backend/backend.dart';
import 'package:easyfile/backend/client.dart';
import 'package:easyfile/backend/models.dart';
import 'package:easyfile/platform/host.dart';

Entry file(String name, {int size = 10, int modified = 0}) =>
    Entry(name: name, kind: EntryKind.file, size: size, modified: modified);
Entry dir(String name) => Entry(name: name, kind: EntryKind.dir);

class TestBackend extends Backend {
  TestBackend(super.client);
  final completed = StreamController<Job>.broadcast();
  @override
  Stream<Job> get finishedJobs => completed.stream;
  final peers = <String, Connection>{};
  Set<Location> folders = {};

  @override
  Connection? connection(String id) => peers[id];
  @override
  List<Connection> get connections => peers.values.toList();
  @override
  set watched(Set<Location> value) => folders = value;
  @override
  void dispose() {
    completed.close();
    super.dispose();
  }
}

class TestClient extends Fake implements BackendClient {
  List<Entry> entries = [dir('Projects'), file('notes.txt'), file('data.csv')];
  final requests = <Location>[];
  final connected = <String>[];
  final aborted = <Location>[];
  final delayed = <Location, Completer<Listing>>{};
  final errors = <Location, Object>{};
  final existing = <Location>{};
  Space? space;
  JobSpec? lastJob;
  final queries = <SearchQuery>[];
  final reads = <int>[];
  Stream<Found> results = const Stream.empty();
  Completer<Stream<Found>>? slowSearch;
  Completer<void>? slowStart;
  final checks = <int>[];
  final slowChecks = <int, Completer<void>>{};

  @override
  Future<Connection> connect(
    String id, {
    String? code,
    String? password,
    bool save = false,
    String? hostKey,
  }) async {
    connected.add(id);
    throw const BackendError(ErrorCode.offline, '');
  }

  @override
  Future<Stream<Found>> search(SearchQuery query, {Future<void>? abort}) async {
    queries.add(query);
    return slowSearch?.future ?? results;
  }

  @override
  Future<Uint8List> read(Location file, {int start = 0, int? end}) async {
    reads.add(start);
    return Uint8List.fromList(
      List.generate((end ?? start) - start, (i) => i % 80 == 79 ? 10 : 65),
    );
  }

  Location? renamed;
  String? newPath;

  @override
  Future<Details> stat(Location file) async {
    if (errors[file] case final error?) throw error;
    if (!existing.contains(file)) {
      throw BackendError(ErrorCode.notFound, file.path);
    }
    return Details.fromJson({
      'entry': {
        'name': file.name,
        'kind': 'file',
        'size': 10,
        'modified': 0,
        'mode': 0,
      },
      'owner': '',
      'group': '',
    });
  }

  @override
  Future<Map<String, BackendError>> check(String fs, List<String> paths) async {
    checks.add(paths.length);
    await slowChecks[checks.length]?.future;
    final wrong = <String, BackendError>{};
    for (final path in paths) {
      try {
        await stat(Location(path, fs: fs));
      } on BackendError catch (error) {
        wrong[path] = error;
      }
    }
    return wrong;
  }

  @override
  Future<Job> start(JobSpec spec, {List<String> after = const []}) async {
    lastJob = spec;
    await slowStart?.future;
    return _running(spec.kind);
  }

  Job _running(JobKind kind) => Job.fromJson({
    'id': 'test',
    'kind': kind.name,
    'state': 'running',
    'machine': 'local',
    'speed': 0,
    'current': '',
    'started': 0,
    'finished': 0,
    'errorCount': 0,
  });

  Undo? last;
  bool busy = false;

  @override
  Future<Undo?> undoable() async =>
      busy ? throw const BackendError(ErrorCode.busy, '') : last;

  @override
  Future<Job> undo() async {
    last = null;
    return _running(JobKind.trash);
  }

  @override
  Future<Listing> list(Location folder, {Future<void>? abort}) async {
    requests.add(folder);
    abort?.then((_) => aborted.add(folder));
    if (delayed[folder] case final c?) return c.future;
    if (errors[folder] case final error?) throw error;
    return Listing(path: folder.path, entries: entries, space: space);
  }

  @override
  Future<void> rename(Location from, String to, {bool replace = false}) async {
    renamed = from;
    newPath = to;
    entries = [
      for (final entry in entries)
        entry.name == from.name ? file(Location(to).name) : entry,
    ];
  }

  @override
  Future<TreeSize> size(Location folder, {Future<void>? abort}) async =>
      TreeSize.fromJson({'files': 2, 'dirs': 1, 'bytes': 123});
  List<Place> placeList = [
    Place.fromJson({'kind': 'home', 'path': '/home'}),
  ];
  @override
  Future<List<Place>> places([String fs = local]) async => placeList;
  @override
  void close() {}
}

class TestHost extends Fake implements Host {
  @override
  final font = ValueNotifier<DesktopFont?>(null);

  List<Location>? opened;
  ClipboardFiles? clipboard;
  final texts = <String>[];
  Completer<void>? slowText;
  String? command;
  @override
  Stream<String> get requestedFolders => const Stream.empty();
  @override
  Stream<WindowState> get windowState => const Stream.empty();
  @override
  FileType typeOf(Entry entry) => (mime: 'text/plain', description: 'Text');
  @override
  Future<List<Program>> programsFor(String mime) async => [];
  @override
  Future<List<Program>> allPrograms() async => [(id: 'viewer', name: 'Viewer')];
  @override
  Future<void> open(
    BackendClient client,
    List<Location> files, {
    Program? program,
    bool edit = false,
  }) async {
    opened = files;
  }

  @override
  Future<void> copyText(String text) async {
    texts.add(text);
    await slowText?.future;
  }

  @override
  Future<void> copyFiles(BackendClient client, ClipboardFiles files) async {
    clipboard = files;
  }

  @override
  Future<ClipboardFiles?> pasteFiles() async => clipboard;
  @override
  Future<void> openTerminal(
    Location folder, {
    Connection? connection,
    String? command,
    String? terminal,
  }) async {
    this.command = command;
  }
}
