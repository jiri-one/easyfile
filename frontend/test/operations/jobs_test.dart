import 'package:easyfile/backend/models.dart';
import 'package:easyfile/operations/operations.dart';
import 'package:easyfile/settings/settings.dart';
import 'package:easyfile/ui/ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'harness.dart';

class _Client extends FakeClient {
  final specs = <JobSpec>[];
  final actions = <String>[];
  Resolution? all;
  Map<String, Resolution>? exceptions;
  bool noTrash = false;

  @override
  Future<Job> start(JobSpec spec, {List<String> after = const []}) async {
    specs.add(spec);
    if (noTrash && spec.kind == JobKind.trash) {
      throw const BackendError(ErrorCode.noTrash, '');
    }
    return job(JobState.scanning);
  }

  @override
  Future<void> answer(
    String job,
    Resolution conflicts, [
    Map<String, Resolution> files = const {},
  ]) async {
    all = conflicts;
    exceptions = {...files};
  }

  @override
  Future<void> pause(String job) async => actions.add('pause $job');
  @override
  Future<void> resume(String job) async => actions.add('resume $job');
  @override
  Future<void> cancel(String job) async => actions.add('cancel $job');
  @override
  Future<void> retry(String job) async => actions.add('retry $job');
  @override
  Future<void> forget(String job) async => actions.add('forget $job');
}

void main() {
  late _Client client;
  late Live backend;
  setUp(() {
    client = _Client();
    backend = Live(client)
      ..connections = [
        const Connection(
          id: 'nas',
          name: 'Storage',
          kind: ConnectionKind.easyfile,
          address: 'nas',
        ),
      ];
  });

  testWidgets(
    'transfer displays the folder bytes and sends the original paths',
    (tester) async {
      final context = await mount(tester, backend);
      const target = Location('/folder\u{10fffe}', fs: 'nas');
      final item = ref('/item\u{10ff80}');
      transferFiles(context, [item], target, move: false);
      await tester.pumpAndSettle();
      expect(find.text(r'Storage:/folder\xfe'), findsOneWidget);
      expect(find.text(r'item\x80'), findsOneWidget);
      expect(
        tester.widget<TextField>(find.byType(TextField).last).controller!.text,
        item.entry.name,
      );
      await tester.testTextInput.receiveAction(TextInputAction.done);
      await tester.pumpAndSettle();
      expect(client.specs.single.sources, [item.location]);
      expect(client.specs.single.name, isNull);
      expect(client.specs.single.dest, target);
    },
  );

  testWidgets('copies remotely by name and allows renaming a single source', (
    tester,
  ) async {
    final context = await mount(tester, backend);
    transferFiles(
      context,
      [ref('/a.txt', fs: 'phone')],
      const Location('/folder', fs: 'nas'),
      move: false,
    );
    await tester.pumpAndSettle();
    expect(find.text('Storage:/folder'), findsOneWidget);
    expect(tester.testTextInput.isVisible, isTrue);
    await tester.enterText(find.byType(TextField).first, 'NoSuch:/folder');
    await tester.testTextInput.receiveAction(TextInputAction.done);
    await tester.pumpAndSettle();
    expect(client.specs, isEmpty);
    await tester.enterText(find.byType(TextField).first, 'Storage:/other');
    await tester.enterText(find.byType(TextField).last, 'renamed.txt');
    await tester.testTextInput.receiveAction(TextInputAction.done);
    await tester.pumpAndSettle();
    expect(find.byType(TextField), findsNothing);
    final spec = client.specs.single;
    expect(spec.sources, [const Location('/a.txt', fs: 'phone')]);
    expect(spec.kind, JobKind.copy);
    expect(spec.name, 'renamed.txt');
    expect(spec.dest, const Location('/other', fs: 'nas'));
  });

  for (final edited in [false, true]) {
    testWidgets(
      'Move keeps the ${edited ? 'edited' : 'initial'} destination when its name is reused',
      (tester) async {
        final context = await mount(tester, backend);
        const target = Location('/incoming', fs: 'nas');
        transferFiles(
          context,
          [ref('/a')],
          edited ? const Location('/') : target,
          move: true,
        );
        await tester.pumpAndSettle();
        if (edited) {
          await tester.enterText(
            find.byType(TextField).first,
            'Storage:/incoming',
          );
          await tester.pumpAndSettle();
        }
        expect(find.text('Storage:/incoming'), findsOneWidget);
        backend.connections = [
          const Connection(
            id: 'nas',
            name: 'Old disk',
            kind: ConnectionKind.easyfile,
            address: 'nas',
          ),
          const Connection(
            id: 'other',
            name: 'Storage',
            kind: ConnectionKind.easyfile,
            address: 'other',
          ),
        ];
        backend.update();
        await tester.pumpAndSettle();
        await tester.testTextInput.receiveAction(TextInputAction.done);
        await tester.pumpAndSettle();
        expect(client.specs.single.dest, target);
      },
    );
  }

  testWidgets('moves a selection with no rename field', (tester) async {
    final context = await mount(tester, backend);
    transferFiles(
      context,
      [ref('/a'), ref('/b', kind: EntryKind.dir)],
      const Location('/target'),
      move: true,
    );
    await tester.pumpAndSettle();
    expect(find.byType(TextField), findsOneWidget);
    await tester.testTextInput.receiveAction(TextInputAction.done);
    await tester.pumpAndSettle();
    expect(client.specs.single.kind, JobKind.move);
    expect(client.specs.single.name, isNull);
    expect(client.specs.single.sources, hasLength(2));
  });

  testWidgets('Enter confirms a deletion', (tester) async {
    final context = await mount(tester, backend);
    for (final kind in [JobKind.trash, JobKind.delete]) {
      client.specs.clear();
      deleteFiles(context, [
        ref('/test.txt'),
      ], permanently: kind == JobKind.delete);
      await tester.pumpAndSettle();
      // Still held from the menu that opened the question.
      await tester.sendKeyRepeatEvent(LogicalKeyboardKey.enter);
      await tester.pumpAndSettle();
      expect(client.specs, isEmpty);
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pumpAndSettle();
      expect(client.specs.single.kind, kind);
    }
  });

  testWidgets('pack selection follows the typed extension and button choices', (
    tester,
  ) async {
    final context = await mount(tester, backend);
    packFiles(context, [ref('/test')], const Location('/target'));
    await tester.pumpAndSettle();
    Finder selected(String extension) => find.ancestor(
      of: find.text(extension),
      matching: find.byType(FilledButton),
    );
    expect(selected('.zip'), findsOneWidget);
    final field = find.byType(TextField).last;
    await tester.enterText(field, 'custom.tar.gz');
    await tester.pumpAndSettle();
    expect(selected('.zip'), findsNothing);
    expect(selected('.tar.gz'), findsOneWidget);
    await tester.tap(find.text('.tar.zst'));
    await tester.pumpAndSettle();
    expect(selected('.tar.zst'), findsOneWidget);
    expect(find.text('custom.tar.zst'), findsOneWidget);
    await tester.enterText(field, 'custom.unknown');
    await tester.pumpAndSettle();
    expect(selected('.tar.zst'), findsNothing);
  });

  testWidgets(
    'permanent deletion always asks, and Enter refuses it where only the trash was meant',
    (tester) async {
      final context = await mount(
        tester,
        backend,
        settings: Settings()..confirmTrash = false,
      );
      final selection = [ref('/a'), ref('/b', kind: EntryKind.dir)];
      deleteFiles(context, selection, permanently: true);
      await tester.pumpAndSettle();
      expect(find.textContaining('Files: 1 · Folders: 1'), findsOneWidget);
      await tester.sendKeyEvent(LogicalKeyboardKey.escape);
      await tester.pumpAndSettle();
      expect(client.specs, isEmpty);
      client.noTrash = true;
      for (final confirm in [false, true]) {
        client.specs.clear();
        deleteFiles(context, selection, permanently: false);
        await tester.pumpAndSettle();
        expect(find.textContaining('no trash'), findsOneWidget);
        confirm
            ? await tester.tap(find.text('Delete permanently').last)
            : await tester.sendKeyEvent(LogicalKeyboardKey.enter);
        await tester.pumpAndSettle();
        expect(client.specs.map((s) => s.kind), [
          JobKind.trash,
          if (confirm) JobKind.delete,
        ]);
      }
    },
  );

  testWidgets(
    'an asking job from another client opens a lazy conflict list with keyboard choices',
    (tester) async {
      await mount(tester, backend, child: const JobsIndicator());
      backend.jobs = [job(JobState.asking, count: 10000)];
      backend.update();
      await tester.pumpAndSettle();
      expect(find.text('0/test.txt'), findsOneWidget);
      expect(find.text('9999/test.txt'), findsNothing);
      await tester.sendKeyEvent(LogicalKeyboardKey.digit2);
      await tester.sendKeyEvent(LogicalKeyboardKey.end);
      await tester.pumpAndSettle();
      expect(find.text('9999/test.txt'), findsOneWidget);
      await tester.sendKeyEvent(LogicalKeyboardKey.digit4);
      await tester.sendKeyDownEvent(LogicalKeyboardKey.shiftLeft);
      await tester.sendKeyEvent(LogicalKeyboardKey.digit3);
      await tester.sendKeyUpEvent(LogicalKeyboardKey.shiftLeft);
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pumpAndSettle();
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pumpAndSettle();
      expect(client.all, Resolution.newer);
      expect(client.exceptions, {
        '0/test.txt': Resolution.rename,
        '9999/test.txt': Resolution.overwrite,
      });
      await tester.pump(const Duration(seconds: 1));
      expect(find.text('Apply'), findsNothing);
    },
  );

  test(
    'legacy jobs use the listed conflicts when the total is absent or zero',
    () {
      for (final total in [null, 0]) {
        expect(
          job(JobState.asking, count: 2, conflictCount: total).conflictCount,
          2,
        );
      }
    },
  );

  testWidgets(
    'a partial conflict list names the total and applies the default to the rest',
    (tester) async {
      backend.jobs = [job(JobState.asking, count: 2, conflictCount: 175)];
      await mount(tester, backend, child: const JobsIndicator());
      expect(find.textContaining('2 of 175'), findsOneWidget);
      expect(find.textContaining('unlisted files'), findsOneWidget);
      await tester.sendKeyEvent(LogicalKeyboardKey.digit2);
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pumpAndSettle();
      expect(client.all, Resolution.skip);
      expect(client.exceptions, {'0/test.txt': Resolution.rename});
    },
  );

  testWidgets('page keys walk through the conflicts', (tester) async {
    backend.jobs = [job(JobState.asking, count: 50)];
    await mount(tester, backend, child: const JobsIndicator());
    for (final key in [
      LogicalKeyboardKey.pageDown,
      LogicalKeyboardKey.pageDown,
      LogicalKeyboardKey.pageUp,
      LogicalKeyboardKey.digit2,
      LogicalKeyboardKey.pageUp,
      LogicalKeyboardKey.digit2,
      LogicalKeyboardKey.enter,
    ]) {
      await tester.sendKeyEvent(key);
      await tester.pumpAndSettle();
    }
    final [page, next] = client.exceptions!.keys.toList();
    expect(int.parse(page.split('/').first), greaterThan(1));
    expect(next, '1/test.txt');
  });

  testWidgets('a resized window keeps the current conflict in sight', (
    tester,
  ) async {
    addTearDown(tester.view.reset);
    tester.view.devicePixelRatio = 1;
    tester.view.physicalSize = const Size(1100, 825);
    backend.jobs = [job(JobState.asking, count: 50)];
    await mount(tester, backend, child: const JobsIndicator());
    for (var i = 0; i < 3; i++) {
      await tester.sendKeyEvent(LogicalKeyboardKey.pageDown);
    }
    tester.view.physicalSize = const Size(392, 785);
    await tester.pumpAndSettle();
    final current = find.byWidgetPredicate((w) => w is FileRow && w.current);
    expect(current.hitTestable(), findsOneWidget);
  });

  testWidgets('Escape leaves the conflicts for later', (tester) async {
    backend.jobs = [job(JobState.asking, count: 2)];
    await mount(tester, backend, child: const JobsIndicator());
    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await tester.pumpAndSettle();
    expect(find.text('Apply'), findsNothing);
    expect(client.all, isNull);
    expect(client.actions, isEmpty);
  });

  testWidgets('a new question after Retry opens by itself', (tester) async {
    backend.jobs = [job(JobState.asking, count: 2)];
    await mount(tester, backend, child: const JobsIndicator());
    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await tester.pumpAndSettle();
    backend.update();
    await tester.pumpAndSettle();
    expect(find.text('Apply'), findsNothing);
    backend.jobs = [job(JobState.asking, count: 1, started: 2)];
    backend.update();
    await tester.pumpAndSettle();
    expect(find.text('Apply'), findsOneWidget);
  });

  testWidgets('replacing files takes Enter on the button itself', (
    tester,
  ) async {
    backend.jobs = [job(JobState.asking, count: 2)];
    await mount(tester, backend, child: const JobsIndicator());
    // Still held from the dialog that started the job.
    await tester.sendKeyRepeatEvent(LogicalKeyboardKey.enter);
    await tester.pumpAndSettle();
    expect(client.all, isNull);
    await tester.sendKeyEvent(LogicalKeyboardKey.digit4);
    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await tester.pumpAndSettle();
    expect(client.all, isNull);
    final apply = Focus.of(tester.element(find.text('Apply')));
    expect(apply.hasPrimaryFocus, isTrue);
    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await tester.pumpAndSettle();
    expect(client.all, Resolution.skip);
    expect(client.exceptions, {'0/test.txt': Resolution.overwrite});
  });

  testWidgets('Enter on Cancel job never confirms Replace for all', (
    tester,
  ) async {
    backend.jobs = [job(JobState.asking, count: 2)];
    await mount(tester, backend, child: const JobsIndicator());
    await tester.sendKeyDownEvent(LogicalKeyboardKey.shiftLeft);
    await tester.sendKeyEvent(LogicalKeyboardKey.digit4);
    await tester.sendKeyUpEvent(LogicalKeyboardKey.shiftLeft);
    await tester.pumpAndSettle();
    expect(find.text('Replace'), findsNWidgets(2));
    final cancel = Focus.of(tester.element(find.text('Cancel job')));
    for (var i = 0; i < 12 && !cancel.hasPrimaryFocus; i++) {
      await tester.sendKeyEvent(LogicalKeyboardKey.tab);
      await tester.pumpAndSettle();
    }
    expect(cancel.hasPrimaryFocus, isTrue);
    await tester.sendKeyEvent(LogicalKeyboardKey.digit2, character: '2');
    await tester.pumpAndSettle();
    expect(cancel.hasPrimaryFocus, isTrue);
    expect(find.text('Replace'), findsNWidgets(2));
    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await tester.pumpAndSettle();
    expect(client.actions, ['cancel 1']);
    expect(client.all, isNull);
    expect(find.text('Apply'), findsNothing);
  });

  testWidgets(
    'a mounted disk explains a refused trash job without offering deletion',
    (tester) async {
      final context = await mount(
        tester,
        backend,
        child: const JobsIndicator(),
      );
      backend.jobs = [
        job(
          JobState.done,
          kind: JobKind.trash,
          error: 'mounted',
          finished: DateTime.now().microsecondsSinceEpoch * 1000,
        ),
      ];
      backend.update();
      await tester.pump(const Duration(seconds: 1));
      expect(find.text('Delete permanently'), findsNothing);
      showJobs(context);
      await tester.pumpAndSettle();
      expect(find.text('Delete permanently'), findsNothing);
      await tester.tap(find.text('Errors (1)'));
      await tester.pumpAndSettle();
      expect(find.textContaining('A disk is mounted'), findsOneWidget);
      expect(find.textContaining('/source/test.txt:'), findsOneWidget);
      expect(client.specs, isEmpty);
    },
  );

  testWidgets('a comparison cannot fall back to an unchecked delete', (
    tester,
  ) async {
    final context = await mount(tester, backend, child: const JobsIndicator());
    backend.jobs = [
      job(
        JobState.done,
        kind: JobKind.trash,
        error: 'no_trash',
        base: const Location('/source', fs: 'nas'),
        finished: DateTime.now().microsecondsSinceEpoch * 1000,
      ),
    ];
    backend.update();
    await tester.pump(const Duration(seconds: 1));
    expect(find.text('Delete permanently'), findsNothing);
    showJobs(context);
    await tester.pumpAndSettle();
    expect(find.text('Delete permanently'), findsNothing);
  });

  testWidgets('only a new trash failure offers permanent deletion once', (
    tester,
  ) async {
    final old = job(
      JobState.done,
      kind: JobKind.trash,
      error: 'no_trash',
      finished: 1,
    );
    backend.jobs = [old];
    await mount(tester, backend, child: const JobsIndicator());
    expect(find.textContaining('no trash'), findsNothing);
    final recent = job(
      JobState.done,
      id: '2',
      kind: JobKind.trash,
      error: 'no_trash',
      finished: DateTime.now().microsecondsSinceEpoch * 1000,
    );
    backend.jobs = [old, recent];
    backend.update();
    await tester.pumpAndSettle();
    expect(find.textContaining('Storage:/source/test.txt'), findsOneWidget);
    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await tester.pumpAndSettle();
    expect(client.specs, isEmpty);
    backend.jobs = [];
    backend.update();
    backend.jobs = [old, recent];
    backend.update();
    await tester.pump(const Duration(seconds: 1));
    expect(find.textContaining('no trash'), findsNothing);
  });

  testWidgets('another client answering closes the conflict sheet', (
    tester,
  ) async {
    backend.jobs = [job(JobState.asking, count: 1)];
    await mount(tester, backend, child: const JobsIndicator());
    expect(find.text('Apply'), findsOneWidget);
    await tester.tap(find.text('0/test.txt'));
    await tester.pumpAndSettle();
    expect(find.text('Resolve conflicts'), findsOneWidget);
    backend.jobs = [job(JobState.running)];
    backend.update();
    await tester.pump(const Duration(seconds: 1));
    await tester.pumpAndSettle();
    expect(find.text('Apply'), findsNothing);
    expect(find.text('Resolve conflicts'), findsNothing);
    expect(client.all, isNull);
  });

  testWidgets('progress is throttled and a successful job leaves the header', (
    tester,
  ) async {
    backend.jobs = [job(JobState.running)];
    final context = await mount(tester, backend, child: const JobsIndicator());
    expect(find.text('50%'), findsOneWidget);
    await tester.tap(find.byIcon(Icons.pause));
    await tester.pump();
    expect(client.actions, ['pause 1']);
    showJobs(context);
    await tester.pumpAndSettle();
    expect(find.text('0:00:05 left'), findsOneWidget);
    backend.jobs = [job(JobState.running, done: 90)];
    backend.update();
    await tester.pump(const Duration(milliseconds: 900));
    expect(find.text('50%'), findsOneWidget);
    await tester.pump(const Duration(milliseconds: 100));
    expect(find.text('90%'), findsOneWidget);
    backend.jobs = [job(JobState.paused)];
    backend.update();
    await tester.pump(const Duration(seconds: 1));
    await tester.tap(find.text('Resume'));
    await tester.tap(find.text('Cancel job'));
    await tester.pump();
    expect(client.actions, ['pause 1', 'resume 1', 'cancel 1']);
    backend.jobs = [job(JobState.done)];
    backend.update();
    await tester.pump(const Duration(seconds: 1));
    expect(find.textContaining('Finished'), findsOneWidget);
    expect(find.textContaining('%'), findsNothing);
  });

  testWidgets('sync shows the two folders even for a nested source', (
    tester,
  ) async {
    backend.jobs = [
      job(
        JobState.running,
        kind: JobKind.sync,
        base: const Location('/source', fs: 'nas'),
      ),
    ];
    final context = await mount(tester, backend);
    showJobs(context);
    await tester.pumpAndSettle();
    expect(find.text('From  Storage:/source'), findsOneWidget);
    expect(find.text('To  /target'), findsOneWidget);
    expect(find.textContaining('Storage:/source/test.txt'), findsNothing);
  });

  testWidgets('job and conflict labels show bytes, an answer keeps the path', (
    tester,
  ) async {
    const name = 'item\u{10ff80}';
    backend.jobs = [job(JobState.asking, name: name, count: 1)];
    final context = await mount(tester, backend);
    showJobs(context);
    await tester.pumpAndSettle();
    expect(find.text(r'From  Storage:/source/item\x80'), findsOneWidget);
    expect(find.text(r'item\x80'), findsOneWidget);
    await tester.tap(find.text('Resolve conflicts'));
    await tester.pumpAndSettle();
    expect(find.byTooltip(r'0/item\x80'), findsOneWidget);
    expect(find.text(r'0/item\x80'), findsOneWidget);
    await tester.sendKeyEvent(LogicalKeyboardKey.digit2);
    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await tester.pumpAndSettle();
    expect(client.exceptions, {'0/$name': Resolution.rename});
  });

  testWidgets('a job says when only the disk is still busy', (tester) async {
    backend.jobs = [job(JobState.running, done: 100, flushing: true)];
    final context = await mount(tester, backend);
    showJobs(context);
    await tester.pumpAndSettle();
    expect(find.textContaining('· Writing to the disk'), findsOneWidget);
    expect(find.textContaining('· Running'), findsNothing);
  });

  testWidgets('the only active transfer can be paused beside waiting jobs', (
    tester,
  ) async {
    backend.jobs = [
      job(JobState.waiting, id: 'later', kind: JobKind.delete),
      job(JobState.running),
    ];
    await mount(tester, backend, child: const JobsIndicator());
    await tester.tap(find.byIcon(Icons.pause));
    await tester.pump();
    expect(client.actions, ['pause 1']);
  });

  testWidgets(
    'an unfinished deletion explains what happened and allows retry',
    (tester) async {
      backend.jobs = [
        job(JobState.failed, kind: JobKind.delete, error: 'unfinished'),
      ];
      final context = await mount(tester, backend);
      showJobs(context);
      await tester.pumpAndSettle();
      await tester.tap(find.text('Errors (1)'));
      await tester.pumpAndSettle();
      expect(
        find.textContaining('Not deleted. An earlier job'),
        findsOneWidget,
      );
      await tester.sendKeyEvent(LogicalKeyboardKey.escape);
      await tester.pumpAndSettle();
      await tester.tap(find.text('Try again'));
      await tester.pump();
      expect(client.actions, ['retry 1']);
    },
  );

  testWidgets('a job that may have run says so and can start again', (
    tester,
  ) async {
    backend.jobs = [
      job(JobState.failed, error: 'uncertain')
        ..errors.insert(0, const BackendError(ErrorCode.notFound, 'detail')),
      job(JobState.failed, id: '2', kind: JobKind.delete, error: 'uncertain'),
      job(JobState.failed, id: '3', undo: 'move', error: 'uncertain'),
    ];
    final context = await mount(tester, backend);
    showJobs(context);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Errors (1)').first);
    await tester.pumpAndSettle();
    expect(find.textContaining('Check the files before'), findsOneWidget);
    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await tester.pumpAndSettle();
    expect(find.text('Resume'), findsNothing);
    await tester.tap(find.text('Try again'));
    await tester.pump();
    expect(client.actions, ['retry 1']);
  });

  testWidgets('a stopped deletion does not go on', (tester) async {
    backend.jobs = [
      for (final (i, state) in [
        JobState.cancelled,
        JobState.failed,
        JobState.done,
      ].indexed)
        job(state, id: '$i', kind: JobKind.delete, error: 'denied'),
    ];
    final context = await mount(tester, backend);
    showJobs(context);
    await tester.pumpAndSettle();
    expect(find.text('Resume'), findsNothing);
    expect(find.text('Try again'), findsOneWidget);
  });

  testWidgets('a job that reverses another one names it', (tester) async {
    backend.jobs = [
      job(JobState.done, kind: JobKind.trash, undo: 'copy'),
      job(JobState.done, id: '2', kind: JobKind.move, undo: 'rename'),
    ];
    final context = await mount(tester, backend);
    showJobs(context);
    await tester.pumpAndSettle();
    expect(find.textContaining('Undo: Copy'), findsOneWidget);
    expect(find.textContaining('Undo: Rename'), findsOneWidget);
  });

  testWidgets(
    'waiting names its peer and errors remain for details, retry and dismissal',
    (tester) async {
      backend.jobs = [job(JobState.waiting, error: 'offline')];
      final context = await mount(
        tester,
        backend,
        child: const JobsIndicator(),
      );
      showJobs(context);
      await tester.pumpAndSettle();
      expect(find.textContaining('Waiting for Storage'), findsOneWidget);
      expect(find.text('! 50%'), findsOneWidget);
      backend.jobs = [
        job(JobState.waiting, kind: JobKind.trash),
        job(JobState.running, id: '2', kind: JobKind.sync),
      ];
      backend.update();
      await tester.pump(const Duration(seconds: 1));
      expect(find.textContaining('Waiting for an earlier job'), findsOneWidget);
      expect(find.text('50%'), findsOneWidget);
      backend.jobs = [job(JobState.waiting, error: 'offline', from: local)];
      backend.update();
      await tester.pump(const Duration(seconds: 1));
      expect(
        find.textContaining('Waiting for the disk or folder'),
        findsOneWidget,
      );
      expect(find.textContaining('other machine'), findsNothing);
      backend.jobs = [job(JobState.waiting, error: 'offline', from: peer)];
      backend.update();
      await tester.pump(const Duration(seconds: 1));
      expect(
        find.textContaining('Waiting for the other machine'),
        findsOneWidget,
      );
      expect(
        find.text('From  the other machine:/source/test.txt'),
        findsOneWidget,
      );
      backend.jobs = [job(JobState.failed, error: 'denied')];
      backend.update();
      await tester.pump(const Duration(seconds: 1));
      await tester.tap(find.text('Errors (1)'));
      await tester.pumpAndSettle();
      expect(find.textContaining('permission'), findsOneWidget);
      await tester.sendKeyEvent(LogicalKeyboardKey.escape);
      await tester.pumpAndSettle();
      await tester.tap(find.text('Resume'));
      backend.jobs = [job(JobState.done, error: 'denied')];
      backend.update();
      await tester.pump(const Duration(seconds: 1));
      await tester.tap(find.text('Try again'));
      await tester.tap(find.text('Dismiss'));
      await tester.pump();
      expect(client.actions, ['retry 1', 'retry 1', 'forget 1']);
    },
  );
}
