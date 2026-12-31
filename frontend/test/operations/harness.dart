import 'dart:async';

import 'package:easyfile/backend/backend.dart';
import 'package:easyfile/backend/client.dart';
import 'package:easyfile/backend/models.dart';
import 'package:easyfile/l10n/app_localizations.dart';
import 'package:easyfile/platform/host.dart';
import 'package:easyfile/services.dart';
import 'package:easyfile/settings/settings.dart';
import 'package:easyfile/ui/ui.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

class FakeClient implements BackendClient {
  @override
  void close() {}

  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

class Live extends Backend {
  Live(super.client);

  @override
  List<Job> jobs = [];
  @override
  List<Connection> connections = [];
  @override
  Connection? connection(String id) =>
      connections.where((c) => c.id == id).firstOrNull;
  final paired = StreamController<Device>.broadcast();
  @override
  Stream<Device> get pairedDevices => paired.stream;

  void update() => notifyListeners();

  @override
  void dispose() {
    paired.close();
    super.dispose();
  }
}

class FakeHost implements Host {
  @override
  final font = ValueNotifier<DesktopFont?>(null);

  bool restricted = false;
  bool settingsOpened = false;
  @override
  Future<bool> backgroundRestricted() async => restricted;
  @override
  Future<void> openAppSettings() async => settingsOpened = true;

  List<Location>? opened;
  Program? program;
  String? copied;
  @override
  Future<void> copyText(String text) async => copied = text;

  @override
  FileType typeOf(Entry entry) => (mime: 'text/plain', description: 'Text');

  @override
  Future<List<Program>> programsFor(String mime) async => [
    (id: 'edit', name: 'Editor'),
  ];
  @override
  Future<List<Program>> allPrograms() async => [
    (id: 'abc', name: 'ABC'),
    (id: 'edit', name: 'Editor'),
  ];

  @override
  Future<void> open(
    BackendClient client,
    List<Location> files, {
    Program? program,
    bool edit = false,
  }) async {
    opened = files;
    this.program = program;
  }

  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

FileRef ref(
  String path, {
  String fs = local,
  int size = 10,
  EntryKind kind = EntryKind.file,
}) {
  final location = Location(path, fs: fs);
  return (
    location: location,
    entry: Entry(name: location.name, kind: kind, size: size),
  );
}

Json entryJson(
  String name, {
  int size = 10,
  int modified = 1700000000000000000,
  String kind = 'file',
}) => {
  'name': name,
  'kind': kind,
  'size': size,
  'modified': modified,
  'mode': 420,
};

Future<BuildContext> mount(
  WidgetTester tester,
  Backend backend, {
  Host? host,
  Settings? settings,
  Widget? child,
  String language = 'en',
  double scale = 1,
  Key? picture,
}) async {
  late BuildContext context;
  await tester.pumpWidget(
    Services(
      backend: backend,
      settings: settings ?? Settings(),
      host: host ?? FakeHost(),
      child: MaterialApp(
        theme: fileTheme(
          phone:
              tester.view.physicalSize.width / tester.view.devicePixelRatio <
              600,
        ),
        locale: Locale(language),
        localizationsDelegates: AppLocalizations.localizationsDelegates,
        supportedLocales: AppLocalizations.supportedLocales,
        builder: (context, navigator) => RepaintBoundary(
          key: picture,
          child: MediaQuery.withClampedTextScaling(
            minScaleFactor: scale,
            maxScaleFactor: scale,
            child: FileInput(child: navigator!),
          ),
        ),
        home: Scaffold(
          body: Builder(
            builder: (current) {
              context = current;
              return child ?? const SizedBox.shrink();
            },
          ),
        ),
      ),
    ),
  );
  await tester.pumpAndSettle();
  return context;
}

Job job(
  JobState state, {
  String id = '1',
  JobKind kind = JobKind.copy,
  int started = 1,
  int finished = 0,
  int done = 50,
  int count = 0,
  int? conflictCount,
  String? error,
  String? name,
  String? undo,
  Location? base,
  String from = 'nas',
  bool flushing = false,
}) => Job.fromJson({
  'id': id,
  'kind': kind.name,
  'undo': ?undo,
  'state': state.name,
  'machine': local,
  'base': ?base?.toJson(),
  'speed': 10,
  if (flushing) 'flushing': true,
  'current': name ?? 'test.txt',
  'started': started,
  'finished': finished,
  'errorCount': error == null ? 0 : 1,
  'sources': [Location('/source/${name ?? 'test.txt'}', fs: from).toJson()],
  'dest': const Location('/target').toJson(),
  'files': {'done': 0, 'total': 1},
  'bytes': {'done': done, 'total': 100},
  'conflictCount': ?conflictCount,
  'conflicts': [
    for (var i = 0; i < count; i++)
      {
        'path': '$i/${name ?? 'test.txt'}',
        'source': entryJson('test.txt', size: 10240000),
        'dest': entryJson('test.txt', modified: 1710000000000000000),
      },
  ],
  if (error != null)
    'errors': [
      {'code': error, 'message': 'detail', 'path': '/source/test.txt'},
    ],
});
