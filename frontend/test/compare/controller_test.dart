import 'dart:async';

import 'package:easyfile/backend/models.dart';
import 'package:easyfile/compare/controller.dart';
import 'package:easyfile/compare/plan.dart';
import 'package:easyfile/compare/rows.dart';
import 'package:flutter_test/flutter_test.dart';

import '../operations/harness.dart';
import '../panels/fakes.dart';
import 'fake.dart';

void main() {
  late CompareClient client;
  late Live backend;
  late CompareController controller;
  Difference item(String path, {int size = 10}) =>
      Difference(path, left: file(path, size: size));
  setUp(() {
    client = CompareClient();
    backend = Live(client);
    controller = CompareController(backend, const CompareQuery(left, right));
    addTearDown(backend.dispose);
    addTearDown(controller.dispose);
  });

  testWidgets(
    'insertions are batched and keep the cursor, overrides and selection on their files',
    (tester) async {
      await controller.compare();
      final rows = controller.rows;
      final events = client.streams.single;
      final keep = item('test10', size: 1);
      var redraws = 0;
      controller.addListener(() => redraws++);
      events.add(keep);
      await tester.pump(const Duration(milliseconds: 249));
      expect(rows.items, isEmpty);
      await tester.pump(const Duration(milliseconds: 1));
      expect(rows.current, keep);
      rows.toggle();
      controller.change((r) => r.set(Change.remove));
      for (final name in ['test2', 'test/file', 'test/other', 'last']) {
        events.add(item(name));
        await tester.pump(const Duration(milliseconds: 50));
      }
      events.add(const CompareProgress(20, 33));
      await tester.pump(const Duration(milliseconds: 50));
      expect(redraws, 3);
      expect(controller.progress!.files, 20);
      expect(rows.items.map((row) => row.path), [
        'test/file',
        'test/other',
        'last',
        'test2',
        'test10',
      ]);
      expect(rows.current, keep);
      expect(rows.selected, {keep});
      rows.order(SortBy.leftSize);
      expect(rows.cursor, 0);
      expect(rows.current, keep);
      expect(rows.choice(keep), Change.remove);
      expect(controller.plan, isNull);
      client.send([done]);
      await tester.pump(const Duration(milliseconds: 250));
      expect(controller.plan!.removals.single.sources, [left.child('test10')]);
      controller.change((r) => r.reset(Direction.both));
      expect(controller.plan!.removals, isEmpty);
      expect(rows.choice(keep), Change.right);
    },
  );

  testWidgets(
    'only a clean comparison can start, and a new one cancels the last one',
    (tester) async {
      await controller.compare();
      client.send([item('x'), done]);
      await tester.pump();
      final first = controller.plan!;
      await controller.compare();
      expect(controller.plan, isNull);
      final slow = client.streams.last;
      await controller.compare();
      expect(slow.hasListener, isFalse);
      client.send([item('x')]);
      await tester.pump();
      expect(controller.error, isA<BackendError>());
      await controller.start(first);
      expect(client.starts, isEmpty);
      expect(controller.plan, isNull);
      await controller.compare();
      client.send([item('../other'), done]);
      await tester.pump();
      expect(controller.plan, isNull);
      await controller.compare();
      client.send([item('x'), done, item('y')]);
      await tester.pump();
      expect(controller.plan, isNull);
      await controller.compare();
      client.streams.last.add(item('x'));
      await tester.pump();
      controller.stop();
      expect(controller.rows.current!.path, 'x');
      expect(controller.running, isFalse);
      expect(controller.plan, isNull);
    },
  );

  testWidgets('a dismissed job keeps its error even before the first reply', (
    tester,
  ) async {
    await controller.compare();
    client.send([item('x'), done]);
    await tester.pump();
    client.slowStart = Completer<void>();
    final started = controller.start(controller.plan!);
    backend.jobs = [job(JobState.done, error: 'changed')];
    backend.update();
    backend.jobs = [];
    backend.update();
    client.slowStart!.complete();
    await started;
    expect(controller.finished, isTrue);
    controller.refresh();
    expect((controller.jobError as BackendError).code, ErrorCode.changed);
  });

  testWidgets(
    'a finished job dismissed during the next request stays finished',
    (tester) async {
      await controller.compare();
      client.send([item('x'), Difference('y', right: file('y')), done]);
      await tester.pump();
      client.slowStart = Completer<void>();
      final started = controller.start(controller.plan!);
      client.slowStart!.complete();
      client.slowStart = Completer<void>();
      await tester.pump();
      expect(client.starts, hasLength(2));
      backend.jobs = [job(JobState.done, error: 'denied')];
      backend.update();
      backend.jobs = [];
      backend.update();
      expect(controller.finished, isFalse);
      client.slowStart!.complete();
      await started;
      backend.jobs = [job(JobState.done, id: '2')];
      backend.update();
      expect(controller.finished, isTrue);
      controller.refresh();
      expect(client.comparisons, hasLength(2));
      expect((controller.jobError as BackendError).code, ErrorCode.denied);
    },
  );

  testWidgets('only changes to the current jobs redraw progress in batches', (
    tester,
  ) async {
    await controller.compare();
    client.send([item('x'), done]);
    await tester.pump();
    await controller.start(controller.plan!);
    var updates = 0;
    controller.addListener(() => updates++);
    for (var i = 0; i < 5; i++) {
      backend.jobs = [job(JobState.running)];
      backend.update();
      await tester.pump(const Duration(milliseconds: 50));
    }
    expect(updates, 1);
    backend.update();
    await tester.pump(const Duration(milliseconds: 250));
    expect(updates, 1);
  });

  testWidgets(
    'wait for every job, including one that finished before its POST returned',
    (tester) async {
      await controller.compare();
      client.send([item('x'), Difference('y', right: file('y')), done]);
      await tester.pump();
      final approved = controller.plan!;
      backend.jobs = [job(JobState.done)];
      await controller.start(approved);
      await controller.start(approved);
      expect(client.starts, hasLength(2));
      expect(controller.finished, isFalse);
      controller.refresh();
      expect(client.streams, hasLength(1));
      backend.jobs = [job(JobState.done, id: '2', error: 'exists')];
      backend.update();
      expect(controller.finished, isTrue);
      controller.refresh();
      await tester.pump();
      expect(client.streams, hasLength(2));
      expect(controller.jobError, isA<BackendError>());
      expect(controller.plan, isNull);
    },
  );
}
