import 'dart:async';

import 'package:easyfile/backend/models.dart';
import 'package:easyfile/operations/common.dart';
import 'package:easyfile/panels/panel.dart';
import 'package:easyfile/panels/tabs.dart';
import 'package:easyfile/ui/ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart' hide ConnectionState;

import '../panels/fakes.dart';
import 'screen.dart';

Found found(String path, {int size = 10, int? offset}) => (
  entry: file(Location(path).name, size: size),
  path: path,
  text: offset == null ? null : 'Needle here',
  line: offset == null ? null : 12,
  offset: offset,
);

PanelTabs left(WidgetTester tester) =>
    tester.widget<PanelView>(find.byType(PanelView).first).tabs;

void main() {
  testWidgets('closing results while a copy starts leaves no error', (
    tester,
  ) async {
    final s = Screen();
    final pending = s.client.slowStart = Completer<void>();
    await s.show(tester);
    left(tester).addResults(
      const SearchQuery(Location('/home')),
      Stream.value(found('/home/sub/notes.txt')),
    );
    await tester.pumpAndSettle();
    await press(tester, LogicalKeyboardKey.space);
    await press(tester, LogicalKeyboardKey.f5);
    await tester.testTextInput.receiveAction(TextInputAction.done);
    await tester.pumpAndSettle();
    expect(s.client.lastJob!.sources, [const Location('/home/sub/notes.txt')]);
    await press(tester, LogicalKeyboardKey.keyW, ctrl: true);
    pending.complete();
    await tester.pumpAndSettle();
    expect(left(tester).count, 1);
    expect(find.text('Operation failed'), findsNothing);
  });

  testWidgets('deleting a found file shows where it is', (tester) async {
    final s = Screen();
    await s.show(tester);
    left(tester).addResults(
      const SearchQuery(Location('/home')),
      Stream.fromIterable([
        for (final folder in ['a', 'b']) found('/home/$folder/notes.txt'),
      ]),
    );
    await tester.pumpAndSettle();
    await press(tester, LogicalKeyboardKey.end);
    await press(tester, LogicalKeyboardKey.delete, shift: true);
    expect(
      find.descendant(
        of: find.byType(FileDialog),
        matching: find.textContaining('/home/b/notes.txt'),
      ),
      findsOneWidget,
    );
  });

  testWidgets('a mouse that rests on a cut result shows its folder too', (
    tester,
  ) async {
    final folder = List.filled(12, 'long folder').join('/');
    final s = Screen();
    await s.show(tester);
    left(tester).addResults(
      const SearchQuery(Location('/home')),
      Stream.value(found('/home/$folder/notes.txt')),
    );
    await tester.pumpAndSettle();
    final mouse = await addMouse(tester);
    await mouse.moveTo(tester.getCenter(find.textContaining('notes  long')));
    await rest(tester);
    expect(find.text('notes.txt\n$folder'), findsOneWidget);
  });

  testWidgets('typed letters never cover the only file of a low panel', (
    tester,
  ) async {
    await Screen().show(tester, size: const Size(590, 288), scale: 1.71);
    left(tester).addResults(const SearchQuery(Location('/home')), () async* {
      yield found('/home/notes.txt');
      throw const BackendError(ErrorCode.denied, '');
    }());
    await tester.pumpAndSettle();
    for (final (height, letters) in [
      (288.0, findsOneWidget),
      (240.0, findsNothing),
      (192.0, findsNothing),
    ]) {
      tester.view.physicalSize = Size(590, height);
      await press(tester, LogicalKeyboardKey.keyN, character: 'n');
      expect(find.text('n'), letters);
      expect(tester.getSize(find.byType(ListView)).height, greaterThan(0));
      await press(tester, LogicalKeyboardKey.escape);
    }
  });

  testWidgets(
    'results stream into a new tab, stay sorted and keep duplicate names separate',
    (tester) async {
      final s = Screen();
      final stream = StreamController<Found>();
      addTearDown(stream.close);
      s.client.results = stream.stream;
      await s.show(tester);
      await press(tester, LogicalKeyboardKey.keyS, ctrl: true);
      expect(tester.testTextInput.isVisible, isTrue);
      tester.testTextInput.enterText('*.txt');
      await tester.pump();
      await tester.testTextInput.receiveAction(TextInputAction.done);
      await tester.pumpAndSettle();
      final tabs = left(tester);
      expect(tabs.count, 2);
      final panel = tabs.panel;
      expect(panel.searching, isTrue);
      expect(s.client.queries.single.name.pattern, '*.txt');
      stream.add(found('/home/z/notes.txt', offset: 131072, size: 200000));
      await tester.pumpAndSettle();
      expect(find.textContaining('Needle here'), findsOneWidget);
      await press(tester, LogicalKeyboardKey.space);
      expect(panel.selected, {'/home/z/notes.txt'});
      stream.add(found('/home/a/notes.txt'));
      stream.add(found('/home/a/abc.txt'));
      await tester.pumpAndSettle();
      expect(panel.current!.id, '/home/z/notes.txt');
      expect(panel.cursor, 3);
      expect(find.text('/home/z/notes.txt'), findsOneWidget);
      expect(panel.files.single.location.path, '/home/z/notes.txt');
      await press(tester, LogicalKeyboardKey.escape);
      expect(stream.hasListener, isFalse);
      expect(panel.items.length, 3);
      expect(panel.selected, {'/home/z/notes.txt'});
      await press(tester, LogicalKeyboardKey.f3);
      expect(s.client.reads, contains(131072));
      await press(tester, LogicalKeyboardKey.escape);
      await press(tester, LogicalKeyboardKey.arrowUp);
      await press(tester, LogicalKeyboardKey.space);
      await press(tester, LogicalKeyboardKey.keyC, ctrl: true);
      expect(s.host.clipboard!.files.map((f) => f.path), [
        '/home/a/notes.txt',
        '/home/z/notes.txt',
      ]);
      expect((s.settings.panels.first['tabs'] as List), hasLength(1));
      expect(s.settings.panels.first['index'], 0);
      await press(tester, LogicalKeyboardKey.keyS, ctrl: true);
      expect(tester.testTextInput.editingState?['text'], '*.txt');
      expect(tester.testTextInput.editingState?['selectionExtent'], 5);
      await press(tester, LogicalKeyboardKey.escape);
      expect(s.backend.folders, {const Location('/home')});
    },
  );

  testWidgets(
    'reveal, back and retry use the intended folder and preserve the matches',
    (tester) async {
      final s = Screen();
      await s.show(tester);
      final tabs = left(tester);
      tabs.addResults(
        const SearchQuery(Location('/home')),
        Stream.value(found('/home/sub/notes.txt')),
      );
      await tester.pumpAndSettle();
      await press(tester, LogicalKeyboardKey.arrowRight, ctrl: true);
      expect(s.backend.folders, {const Location('/home/sub')});
      expect(tabs.panel.results, isTrue);
      await press(tester, LogicalKeyboardKey.enter);
      expect(s.host.opened!.single.path, '/home/sub/notes.txt');
      await press(tester, LogicalKeyboardKey.enter, shift: true);
      expect(tabs.panel.folder.path, '/home/sub');
      expect((s.settings.panels.first['tabs'] as List), hasLength(1));
      expect(tabs.panel.current!.entry.name, 'notes.txt');
      await press(tester, LogicalKeyboardKey.arrowLeft, alt: true);
      expect(tabs.panel.results, isTrue);
      expect(tabs.panel.current!.id, '/home/sub/notes.txt');
      expect(s.client.queries, isEmpty);
      await press(tester, LogicalKeyboardKey.backspace);
      expect(tabs.panel.folder.path, '/home');
      expect(tabs.panel.results, isFalse);
      await press(tester, LogicalKeyboardKey.arrowLeft, alt: true);
      s.client.results = Stream.value(found('/home/another.txt'));
      await press(tester, LogicalKeyboardKey.keyR, ctrl: true);
      expect(s.client.queries, hasLength(1));
      expect(tabs.panel.current!.id, '/home/another.txt');
      expect(find.text('another'), findsOneWidget);
    },
  );

  testWidgets('only the latest repeated search replaces the results', (
    tester,
  ) async {
    final s = Screen();
    await s.show(tester);
    final tabs = left(tester);
    tabs.addResults(
      const SearchQuery(Location('/home')),
      Stream.value(found('/home/first.txt')),
    );
    await tester.pumpAndSettle();
    Future<Completer<Stream<Found>>> repeat() async {
      final reply = s.client.slowSearch = Completer();
      await press(tester, LogicalKeyboardKey.keyR, ctrl: true);
      return reply;
    }

    final stopped = await repeat();
    expect(tabs.panel.searching, isTrue);
    await press(tester, LogicalKeyboardKey.escape);
    expect(tabs.panel.searching, isFalse);
    final older = await repeat();
    final latest = await repeat();
    latest.complete(Stream.value(found('/home/new.txt')));
    await tester.pumpAndSettle();
    for (final reply in [stopped, older]) {
      final late = StreamController<Found>()..add(found('/home/old.txt'));
      addTearDown(late.close);
      reply.complete(late.stream);
      await tester.pumpAndSettle();
      expect(late.hasListener, isFalse);
      expect(tabs.panel.items.single.id, '/home/new.txt');
    }

    final failed = await repeat();
    failed.completeError(const BackendError(ErrorCode.notFound, '/home'));
    await tester.pumpAndSettle();
    expect(find.text('Operation failed'), findsOneWidget);
    expect(tabs.panel.searching, isFalse);
    expect(tabs.panel.items.single.id, '/home/new.txt');
  });

  testWidgets('results arrive although another dialog covers the form', (
    tester,
  ) async {
    final s = Screen();
    final reply = s.client.slowSearch = Completer();
    await s.show(tester);
    await press(tester, LogicalKeyboardKey.keyS, ctrl: true);
    await tester.testTextInput.receiveAction(TextInputAction.done);
    final context = tester.element(find.text('Search in'));
    unawaited(showProblem(context, const BackendError(ErrorCode.denied, '')));
    await tester.pumpAndSettle();
    reply.complete(Stream.value(found('/home/new.txt')));
    await tester.pumpAndSettle();
    expect(find.text('Operation failed'), findsOneWidget);
    await press(tester, LogicalKeyboardKey.escape);
    expect(find.text('Search in'), findsNothing);
    expect(left(tester).panel.items.single.id, '/home/new.txt');
  });

  testWidgets('moved files leave long results in batches', (tester) async {
    final s = Screen();
    const merged = Location('/home/merged');
    s.client.existing.addAll([merged, merged.child('299')]);
    await s.show(tester);
    left(tester).addResults(
      const SearchQuery(Location('/home')),
      Stream.fromIterable([
        for (var i = 0; i < 300; i++) found('/home/merged/$i'),
      ]),
    );
    await tester.pumpAndSettle();
    final last = s.client.slowChecks[3] = Completer<void>();
    s.backend.completed.add(
      Job.fromJson({
        'id': 'move',
        'kind': 'move',
        'state': 'done',
        'machine': 'local',
        'sources': [merged.toJson()],
        'speed': 0,
        'current': '',
        'started': 0,
        'finished': 1,
        'errorCount': 0,
      }),
    );
    await tester.pumpAndSettle();
    final panel = left(tester).panel;
    expect(s.client.checks, [1, 256, 44]);
    expect(panel.items, hasLength(44));
    last.complete();
    await tester.pumpAndSettle();
    expect(panel.items.single.id, '/home/merged/299');
  });

  testWidgets('a move keeps skipped and unreachable search results', (
    tester,
  ) async {
    final s = Screen();
    const skipped = Location('/home/skipped');
    const merged = Location('/home/merged');
    final sources = [skipped, merged, const Location('/home/moved')];
    final unknown = merged.child('unknown');
    s.client.existing.addAll([skipped, merged]);
    s.client.errors[unknown] = const BackendError(ErrorCode.denied, 'denied');
    await s.show(tester);
    left(tester).addResults(
      const SearchQuery(Location('/home')),
      Stream.fromIterable([
        found(skipped.path),
        found(unknown.path),
        found('/home/merged/moved'),
        found('/home/moved'),
      ]),
    );
    await tester.pumpAndSettle();
    s.backend.completed.add(
      Job.fromJson({
        'id': 'move',
        'kind': 'move',
        'state': 'done',
        'machine': 'local',
        'sources': [for (final source in sources) source.toJson()],
        'speed': 0,
        'current': '',
        'started': 0,
        'finished': 1,
        'errorCount': 0,
      }),
    );
    await tester.pumpAndSettle();
    final panel = left(tester).panel;
    expect(panel.items.map((row) => row.id), [skipped.path, unknown.path]);
    expect(panel.totalBytes, 20);
  });

  testWidgets(
    'completed operations prune exact sources in results, even in a background tab',
    (tester) async {
      final s = Screen();
      await s.show(tester);
      final tabs = left(tester);
      tabs.addResults(
        const SearchQuery(Location('/home')),
        Stream.fromIterable([
          found('/home/a/notes.txt'),
          found('/home/b/notes.txt'),
          found('/home/aa/notes.txt'),
        ]),
      );
      await tester.pumpAndSettle();
      tabs.show(0);
      for (final kind in ['move', 'trash', 'delete']) {
        s.backend.completed.add(
          Job.fromJson({
            'id': kind,
            'kind': kind,
            'state': 'done',
            'machine': 'local',
            'sources': [
              Location(switch (kind) {
                'move' => '/home/a',
                'trash' => '/home/b/notes.txt',
                _ => '/home/aa/notes.txt',
              }, fs: kind == 'delete' ? 'nas' : 'local').toJson(),
            ],
            'speed': 0,
            'current': '',
            'started': 0,
            'finished': 1,
            'errorCount': 0,
          }),
        );
      }
      await tester.pumpAndSettle();
      tabs.show(1);
      await tester.pumpAndSettle();
      expect(tabs.panel.items.single.id, '/home/aa/notes.txt');
      await press(tester, LogicalKeyboardKey.f7);
      expect(find.text('New folder'), findsNothing);
      await press(tester, LogicalKeyboardKey.f2);
      await tester.enterText(find.byType(TextField).first, 'updated.txt');
      await tester.testTextInput.receiveAction(TextInputAction.done);
      await tester.pumpAndSettle();
      expect(s.client.renamed!.path, '/home/aa/notes.txt');
      expect(tabs.panel.current!.id, '/home/aa/updated.txt');
    },
  );
}
