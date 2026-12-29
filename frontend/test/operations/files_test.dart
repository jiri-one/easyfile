import 'dart:async';

import 'package:easyfile/backend/models.dart';
import 'package:easyfile/operations/operations.dart';
import 'package:easyfile/platform/host.dart';
import 'package:easyfile/settings/settings.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'harness.dart';

class _Client extends FakeClient {
  final created = <Location>[];
  final jobs = <JobSpec>[];
  final targets = <(String, String, List<String>)>[];
  final results = StreamController<Found>();
  final count = Completer<TreeSize>();
  (Location, String, String, bool)? query;
  (Location, int)? saved;
  bool aborted = false;

  @override
  Future<void> createFolder(Location folder) async {
    if (folder.name == 'used') {
      throw const BackendError(ErrorCode.exists, 'collision');
    }
    created.add(folder);
  }

  @override
  Future<void> createFile(Location file) async => created.add(file);

  @override
  Future<Job> start(JobSpec spec) async {
    jobs.add(spec);
    return job(JobState.scanning);
  }

  @override
  Future<Details> stat(Location file) async => Details.fromJson({
    'entry': entryJson(file.name, kind: file.name == 'folder' ? 'dir' : 'file'),
    'owner': 'owner',
    'group': 'group',
  });

  @override
  Future<TreeSize> size(Location folder, {Future<void>? abort}) {
    abort!.then((_) => aborted = true);
    return count.future;
  }

  @override
  Future<void> setMode(Location file, int mode) async => saved = (file, mode);

  @override
  Future<Stream<Found>> search(SearchQuery search) async {
    query = (
      search.folder,
      search.name.pattern,
      search.text.pattern,
      search.hidden,
    );
    return results.stream;
  }

  @override
  Future<Uint8List> read(Location file, {int start = 0, int? end}) async =>
      Uint8List.fromList('hello'.codeUnits);

  @override
  Future<List<Trashed>> trash([String fs = local]) async => [
    for (final name in ['a', 'b'])
      Trashed.fromJson({
        'id': 'id-$name',
        'name': name,
        'path': '/old/$name',
        'deleted': 1700000000000000000,
        'size': 42,
        'kind': 'file',
      }),
  ];

  @override
  Future<void> restore(String fs, List<String> ids) async =>
      targets.add(('restore', fs, ids));

  @override
  Future<void> deleteTrashed(String fs, List<String> ids) async =>
      targets.add(('delete', fs, ids));

  @override
  Future<void> emptyTrash(String fs) async => targets.add(('empty', fs, []));
}

class _Host extends FakeHost {
  (String, Program)? preferred;
  @override
  Future<void> setDefaultProgram(String mime, Program program) async =>
      preferred = (mime, program);
}

void main() {
  const parent = Location('/parent', fs: 'nas');
  late _Client client;
  late _Host host;
  late Live backend;
  setUp(() {
    client = _Client();
    backend = Live(client);
    host = _Host();
  });

  testWidgets(
    'a failed creation keeps the input, success returns the new location and edits text',
    (tester) async {
      final context = await mount(
        tester,
        backend,
        host: host,
        settings: Settings()..editor = (id: 'abc', name: 'ABC'),
      );
      final folder = createFolder(context, parent);
      await tester.pumpAndSettle();
      for (final name in ['../out', 'used', 'new']) {
        await tester.enterText(find.byType(TextField), name);
        await tester.testTextInput.receiveAction(TextInputAction.done);
        await tester.pumpAndSettle();
        if (name == 'used') {
          expect(find.textContaining('already exists'), findsOneWidget);
        }
      }
      expect(await folder, parent.child('new'));
      final text = createTextFile(context, parent);
      await tester.pumpAndSettle();
      await tester.enterText(find.byType(TextField), 'readme.txt');
      await tester.testTextInput.receiveAction(TextInputAction.done);
      await tester.pumpAndSettle();
      expect(await text, parent.child('readme.txt'));
      expect(client.created, [parent.child('new'), parent.child('readme.txt')]);
      expect(host.opened, [parent.child('readme.txt')]);
    },
  );

  testWidgets(
    'archives have a full destination and unpack one job per archive',
    (tester) async {
      final context = await mount(tester, backend);
      packFiles(context, [ref('/a'), ref('/b')], parent);
      await tester.pumpAndSettle();
      await tester.tap(find.text('.tar.zst'));
      await tester.pump();
      await tester.tap(find.text('Pack').last);
      await tester.pumpAndSettle();
      expect(client.jobs.single.dest, parent.child('a.tar.zst'));
      expect(client.jobs.single.name, isNull);
      unpackFiles(context, [ref('/x.zip'), ref('/y.tar.gz')], parent);
      await tester.pumpAndSettle();
      await tester.testTextInput.receiveAction(TextInputAction.done);
      await tester.pumpAndSettle();
      expect(client.jobs.skip(1).map((job) => job.sources.single.name), [
        'x.zip',
        'y.tar.gz',
      ]);
    },
  );

  testWidgets('permissions save only the changed bit', (tester) async {
    final context = await mount(tester, backend);
    showProperties(context, [ref('/test')]);
    await tester.pumpAndSettle();
    expect(find.textContaining('644'), findsOneWidget);
    await tester.tap(find.byTooltip('Owner · Execute'));
    await tester.pumpAndSettle();
    expect(find.textContaining('744'), findsOneWidget);
    await tester.tap(find.text('Save'));
    await tester.pumpAndSettle();
    expect(client.saved, (const Location('/test'), 484));
  });

  testWidgets('leaving properties interrupts folder counting', (tester) async {
    final context = await mount(tester, backend);
    showProperties(context, [ref('/folder', kind: EntryKind.dir)]);
    await tester.pumpAndSettle();
    expect(find.text('Counting…'), findsOneWidget);
    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await tester.pumpAndSettle();
    expect(client.aborted, isTrue);
    client.count.complete(
      TreeSize.fromJson({'files': 2, 'dirs': 1, 'bytes': 100}),
    );
    await tester.pumpAndSettle();
  });

  testWidgets(
    'recommended programs come first, filter and persistence share one choice',
    (tester) async {
      final context = await mount(tester, backend, host: host);
      openWith(context, [ref('/a'), ref('/b')]);
      await tester.pumpAndSettle();
      expect(
        tester.getTopLeft(find.text('Editor · Default')).dy,
        lessThan(tester.getTopLeft(find.text('ABC')).dy),
      );
      await tester.tap(find.textContaining('Always open'));
      await tester.enterText(find.byType(TextField), 'ab');
      await tester.testTextInput.receiveAction(TextInputAction.done);
      await tester.pumpAndSettle();
      expect(host.preferred, ('text/plain', (id: 'abc', name: 'ABC')));
      expect(host.opened, [const Location('/a'), const Location('/b')]);
      expect(host.program?.id, 'abc');
    },
  );

  testWidgets(
    'search streams results, views with F3, returns remote path and cancels',
    (tester) async {
      final context = await mount(tester, backend);
      final selected = searchFiles(context, parent);
      await tester.pumpAndSettle();
      await tester.tap(find.text('Hidden files'));
      await tester.enterText(find.byType(TextField).first, '*.txt');
      await tester.enterText(find.byType(TextField).last, 'hello');
      await tester.testTextInput.receiveAction(TextInputAction.done);
      await tester.pumpAndSettle();
      expect(client.query, (parent, '*.txt', 'hello', true));
      for (final name in ['one.txt', 'two.txt']) {
        client.results.add((
          path: '/parent/$name',
          line: 1,
          offset: 0,
          text: 'hello',
          entry: Entry(name: name, kind: EntryKind.file, size: 5),
        ));
        await tester.pumpAndSettle();
        expect(find.text(name), findsOneWidget);
      }
      await tester.sendKeyEvent(LogicalKeyboardKey.arrowDown);
      await tester.sendKeyEvent(LogicalKeyboardKey.f3);
      await tester.pumpAndSettle();
      expect(find.text('hello'), findsWidgets);
      await tester.sendKeyEvent(LogicalKeyboardKey.escape);
      await tester.pumpAndSettle();
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pumpAndSettle();
      expect(client.results.hasListener, isFalse);
      expect(await selected, parent.child('two.txt'));
    },
  );

  testWidgets(
    'trash actions are scoped to selected IDs and emptying needs confirmation',
    (tester) async {
      final context = await mount(tester, backend);
      showTrash(context, 'nas');
      await tester.pumpAndSettle();
      await tester.tap(find.text('b'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Restore'));
      await tester.pumpAndSettle();
      expect(client.targets.single.$3, ['id-b']);
      await tester.tap(find.text('a'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Delete permanently'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Delete permanently').last);
      await tester.pumpAndSettle();
      expect(client.targets.last.$3, ['id-a']);
      await tester.tap(find.text('Empty trash'));
      await tester.pumpAndSettle();
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pumpAndSettle();
      expect(client.targets.map((a) => a.$1), ['restore', 'delete']);
      await tester.tap(find.text('Empty trash'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Delete permanently').last);
      await tester.pumpAndSettle();
      expect(client.targets.last.$1, 'empty');
      expect(client.targets.every((a) => a.$2 == 'nas'), isTrue);
    },
  );
}
