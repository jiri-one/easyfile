import 'dart:async';

import 'package:easyfile/backend/models.dart';
import 'package:easyfile/operations/operations.dart';
import 'package:easyfile/operations/programs.dart';
import 'package:easyfile/platform/host.dart';
import 'package:easyfile/platform/native_host.dart' show NativeHost;
import 'package:easyfile/settings/settings.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'harness.dart';

class _Client extends FakeClient {
  final created = <Location>[];
  final jobs = <JobSpec>[];
  final targets = <(String, String, List<String>)>[];
  final count = Completer<TreeSize>();
  (Location, int)? saved;
  bool aborted = false;
  Completer<void>? creating;

  @override
  Future<void> createFolder(Location folder) async {
    if (folder.name == 'used') {
      throw const BackendError(ErrorCode.exists, 'collision');
    }
    await creating?.future;
    created.add(folder);
  }

  @override
  Future<void> createFile(Location file) async => created.add(file);

  @override
  Future<Job> start(JobSpec spec, {List<String> after = const []}) async {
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

  testWidgets('a slow Create finishes under a newer conflict dialog', (
    tester,
  ) async {
    client.creating = Completer<void>();
    final context = await mount(tester, backend, child: const JobsIndicator());
    final folder = createFolder(context, parent);
    await tester.pumpAndSettle();
    await tester.enterText(find.byType(TextField), 'new');
    await tester.testTextInput.receiveAction(TextInputAction.done);
    backend.jobs = [job(JobState.asking, count: 2)];
    backend.update();
    await tester.pumpAndSettle();
    expect(find.text('Apply'), findsOneWidget);
    client.creating!.complete();
    await tester.pump(const Duration(seconds: 1));
    await tester.pumpAndSettle();
    expect(find.text('Apply'), findsOneWidget);
    expect(find.text('Create'), findsNothing);
    expect(await folder, parent.child('new'));
  });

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

  testWidgets('only Edit requests Android write access for the same app', (
    tester,
  ) async {
    const channel = MethodChannel('easyfile/host');
    const program = (id: 'app/.Editor', name: 'Editor');
    final messenger = tester.binding.defaultBinaryMessenger;
    final opens = <MethodCall>[];
    messenger.setMockMethodCallHandler(channel, (call) async {
      if (call.method == 'programs') {
        return [
          {'id': program.id, 'name': program.name},
        ];
      }
      if (call.method == 'open') opens.add(call);
      return null;
    });
    addTearDown(() => messenger.setMockMethodCallHandler(channel, null));
    final context = await mount(
      tester,
      backend,
      host: NativeHost('/config', androidTypes: const {'txt': 'text/plain'}),
      settings: Settings()..editor = program,
    );
    final file = ref('/test.txt');
    openWith(context, [file]);
    await tester.pumpAndSettle();
    await tester.testTextInput.receiveAction(TextInputAction.done);
    await tester.pumpAndSettle();
    expect(opens.single.arguments['edit'], isNot(true));
    await editFile(context, file.location);
    expect(opens.map((c) => c.arguments['id']), [program.id, program.id]);
    expect(opens.last.arguments['edit'], isTrue);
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
