import 'package:easyfile/backend/models.dart';
import 'package:easyfile/compare/page.dart';
import 'package:easyfile/compare/table.dart';
import 'package:easyfile/settings/settings.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import '../operations/harness.dart';
import '../panels/fakes.dart';
import '../window/screen.dart';
import 'fake.dart';

const large = Size(1600, 900);
const small = Size(1100, 825);
const phone = Size(392, 785);

void main() {
  late CompareClient client;
  late Live backend;
  late Settings settings;
  final a = Difference(
    'first.txt',
    left: file('first.txt'),
    right: file('first.txt', size: 15),
  );
  final b = Difference('second.txt', left: file('second.txt'));
  final c = Difference('third.txt', right: file('third.txt'));
  setUp(() {
    client = CompareClient();
    backend = Live(client);
    settings = Settings();
    addTearDown(backend.dispose);
    addTearDown(settings.dispose);
  });

  Future<void> open(
    WidgetTester tester, {
    Size size = small,
    String language = 'en',
  }) async {
    tester.view.physicalSize = size;
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final context = await mount(
      tester,
      backend,
      settings: settings,
      language: language,
      scale: size == phone ? 1.8 : 1.71,
    );
    compareFolders(context, left, right);
    await tester.pumpAndSettle();
  }

  for (final language in ['en', 'cs']) {
    final en = language == 'en';
    testWidgets('comparison errors explain how to proceed ($language)', (
      tester,
    ) async {
      backend.connections = [
        const Connection(
          id: 'nas',
          name: 'Server',
          kind: ConnectionKind.ftp,
          address: 'server',
        ),
      ];
      client.failure = const BackendError(ErrorCode.unsupported, '');
      await open(tester, language: language);
      expect(
        find.textContaining(en ? 'exact times' : 'přesné časy'),
        findsOneWidget,
      );
      client.failure = const BackendError(
        ErrorCode.invalid,
        'overlap: linked folders',
      );
      await press(tester, LogicalKeyboardKey.keyR, ctrl: true);
      expect(
        find.textContaining(en ? 'inside the other' : 'uvnitř druhé'),
        findsOneWidget,
      );
      client.failure = null;
      await press(tester, LogicalKeyboardKey.keyR, ctrl: true);
      client.send([b, done]);
      await tester.pumpAndSettle();
      client.startError = BackendError.fromJson({
        'code': 'too_large',
        'message': '',
      });
      await press(tester, LogicalKeyboardKey.f5);
      await press(tester, LogicalKeyboardKey.enter);
      expect(
        find.textContaining(en ? 'smaller folders' : 'menší složky'),
        findsOneWidget,
      );
      client.startError = null;
      await press(tester, LogicalKeyboardKey.f5);
      await press(tester, LogicalKeyboardKey.enter);
      backend.jobs = [job(JobState.done, id: '2', error: 'changed')];
      backend.update();
      await tester.pumpAndSettle();
      expect(client.comparisons, hasLength(4));
      expect(find.textContaining(en ? 'changed' : 'změn'), findsOneWidget);
      expect(find.textContaining('/source/test.txt'), findsOneWidget);
    });

    testWidgets(
      'an unreadable child protects its folder from removal ($language)',
      (tester) async {
        await open(tester, language: language);
        client.send([
          Difference(
            'part',
            right: dir('part'),
            tree: TreeSize.fromJson({'files': 3, 'dirs': 1, 'bytes': 10}),
            leftOut: true,
          ),
          const Difference(
            'part/private',
            side: Side.right,
            error: BackendError(ErrorCode.denied, ''),
          ),
          done,
        ]);
        await tester.pumpAndSettle();
        await press(tester, LogicalKeyboardKey.digit2, alt: true);
        await press(tester, LogicalKeyboardKey.keyT, alt: true);
        await press(tester, LogicalKeyboardKey.delete);
        await press(tester, LogicalKeyboardKey.f5);
        expect(find.text(en ? 'Start' : 'Spustit'), findsNothing);
        await press(tester, LogicalKeyboardKey.contextMenu);
        expect(
          find.textContaining(en ? 'could not be read' : 'nelze přečíst'),
          findsOneWidget,
        );
        expect(find.byIcon(Icons.delete_outline), findsNothing);
      },
    );

    for (final size in [small, large]) {
      testWidgets('keyboard decisions and approval at $size ($language)', (
        tester,
      ) async {
        await open(tester, size: size, language: language);
        client.send([c, a, b, done]);
        await tester.pumpAndSettle();
        expect(find.text('≠'), findsOneWidget);
        await press(tester, LogicalKeyboardKey.insert);
        await press(tester, LogicalKeyboardKey.space);
        await press(tester, LogicalKeyboardKey.arrowRight);
        expect(find.text('≠'), findsNothing);
        await press(tester, LogicalKeyboardKey.arrowRight);
        expect(find.text('≠'), findsNWidgets(2));
        await press(tester, LogicalKeyboardKey.arrowRight);
        await press(tester, LogicalKeyboardKey.keyA, ctrl: true, shift: true);
        await press(tester, LogicalKeyboardKey.end);
        await press(tester, LogicalKeyboardKey.delete);
        await press(tester, LogicalKeyboardKey.f5);
        expect(
          find.text(
            language == 'en' ? 'Files to replace: 1' : 'Souborů k nahrazení: 1',
          ),
          findsOneWidget,
        );
        expect(client.starts, isEmpty);
        await press(tester, LogicalKeyboardKey.enter);
        expect(client.starts.map((s) => s.kind), [JobKind.sync, JobKind.trash]);
        expect(client.starts.first.sources, [
          left.child(a.path),
          left.child(b.path),
        ]);
        expect(client.starts.first.seen[a.path]!.source, same(a.left));
        expect(client.starts.first.seen[a.path]!.dest, same(a.right));
        expect(client.starts.last.sources, [right.child(c.path)]);
        expect(find.textContaining('50%'), findsNWidgets(2));
        await press(tester, LogicalKeyboardKey.keyJ, ctrl: true);
        backend.jobs = [job(JobState.done), job(JobState.done, id: '2')];
        backend.update();
        await tester.pumpAndSettle();
        expect(client.comparisons, hasLength(1));
        await press(tester, LogicalKeyboardKey.escape);
        expect(client.comparisons, hasLength(2));
        client.send([done]);
        await tester.pumpAndSettle();
        expect(
          find.text(
            language == 'en'
                ? 'The folders are the same.'
                : 'Složky jsou stejné.',
          ),
          findsOneWidget,
        );
      });
    }
    testWidgets(
      'touch choices, comparison options and a safe default on an empty source ($language)',
      (tester) async {
        await open(tester, size: phone, language: language);
        client.send([a, b, c, done]);
        await tester.pumpAndSettle();
        await tester.tap(find.text(a.path));
        await tester.pumpAndSettle();
        await tester.tap(
          find.text(language == 'en' ? 'To the left' : 'Doleva').last,
        );
        await tester.pumpAndSettle();
        expect(find.text('←'), findsNWidgets(2));
        await tester.tap(
          find.text(language == 'en' ? 'Compare contents' : 'Porovnat obsah'),
        );
        await tester.pumpAndSettle();
        expect(client.comparisons.last.content, isTrue);
        await tester.enterText(find.byType(TextField), '.git *.tmp');
        await tester.pump(const Duration(milliseconds: 510));
        expect(settings.leaveOut, '.git *.tmp');
        expect(client.comparisons.last.leaveOut, '.git *.tmp');
        client.send([c, const CompareDone(same: 0, left: 0, right: 1)]);
        await tester.pumpAndSettle();
        await tester.tap(
          find.byTooltip(
            language == 'en' ? 'To the right (Alt+2)' : 'Doprava (Alt+2)',
          ),
        );
        await tester.pumpAndSettle();
        await tester.tap(
          find.text(
            language == 'en'
                ? 'Extra files to the trash'
                : 'Přebývající do koše',
          ),
        );
        await tester.pumpAndSettle();
        await tester.tap(
          find.text(language == 'en' ? 'Synchronize' : 'Synchronizovat'),
        );
        await tester.pumpAndSettle();
        expect(
          find.textContaining(language == 'en' ? 'disconnected' : 'připojený'),
          findsOneWidget,
        );
        await press(tester, LogicalKeyboardKey.enter);
        expect(client.starts, isEmpty);
        expect(find.byType(CompareTable), findsOneWidget);
      },
    );
  }

  Future<void> hold(WidgetTester tester, LogicalKeyboardKey key) async {
    await tester.sendKeyDownEvent(key);
    await tester.pumpAndSettle();
    await tester.sendKeyRepeatEvent(key);
    await tester.pumpAndSettle();
    await tester.sendKeyUpEvent(key);
  }

  testWidgets('a held Enter opens the summary without approving it', (
    tester,
  ) async {
    await open(tester);
    client.send([a, done]);
    await tester.pumpAndSettle();
    await press(tester, LogicalKeyboardKey.arrowRight);
    await hold(tester, LogicalKeyboardKey.enter);
    expect(client.starts, isEmpty);
    expect(find.text('Files to replace: 1'), findsOneWidget);
    await press(tester, LogicalKeyboardKey.enter);
    expect(client.starts, hasLength(1));
  });

  testWidgets('a held Escape stops once and leaves the partial result', (
    tester,
  ) async {
    await open(tester);
    client.streams.single.add(b);
    await tester.pump(const Duration(milliseconds: 250));
    await hold(tester, LogicalKeyboardKey.escape);
    expect(find.textContaining('Comparison stopped'), findsOneWidget);
    expect(find.text(b.path), findsOneWidget);
    await press(tester, LogicalKeyboardKey.escape);
    expect(find.byType(CompareTable), findsNothing);
  });

  testWidgets('Space marks rows repeatedly but activates a button only once', (
    tester,
  ) async {
    await open(tester);
    client.send([a, b, c, done]);
    await tester.pumpAndSettle();
    await hold(tester, LogicalKeyboardKey.space);
    expect(find.textContaining('Selected:'), findsNothing);
    await hold(tester, LogicalKeyboardKey.insert);
    expect(find.text('Selected: 2'), findsOneWidget);
    Focus.of(tester.element(find.text('Synchronize'))).requestFocus();
    await tester.pumpAndSettle();
    await hold(tester, LogicalKeyboardKey.space);
    expect(client.starts, isEmpty);
    expect(find.text('Start'), findsOneWidget);
    await press(tester, LogicalKeyboardKey.space);
    expect(client.starts, hasLength(2));
  });

  testWidgets('Android lists stop at the edge without a stretch or glow', (
    tester,
  ) async {
    debugDefaultTargetPlatformOverride = TargetPlatform.android;
    try {
      await open(tester, size: phone);
      client.send([
        for (var i = 0; i < 40; i++)
          Difference('file-$i', left: file('file-$i')),
        done,
      ]);
      await tester.pumpAndSettle();
      await tester.drag(find.byType(ListView), const Offset(0, 170));
      await tester.pump(const Duration(milliseconds: 20));
      expect(find.byType(StretchingOverscrollIndicator), findsNothing);
      expect(find.byType(GlowingOverscrollIndicator), findsNothing);
      await tester.pumpAndSettle();
    } finally {
      debugDefaultTargetPlatformOverride = null;
    }
  });

  testWidgets(
    'Shift extends and shrinks the range, Ctrl+A selects every difference',
    (tester) async {
      await open(tester);
      client.send([c, b, a, done]);
      await tester.pumpAndSettle();
      await press(tester, LogicalKeyboardKey.end, shift: true);
      expect(find.text('Selected: 3'), findsOneWidget);
      await press(tester, LogicalKeyboardKey.arrowUp, shift: true);
      expect(find.text('Selected: 2'), findsOneWidget);
      await press(tester, LogicalKeyboardKey.delete);
      expect(find.byIcon(Icons.delete_outline), findsOneWidget);
      await press(tester, LogicalKeyboardKey.keyA, ctrl: true);
      await press(tester, LogicalKeyboardKey.delete);
      expect(find.byIcon(Icons.delete_outline), findsNWidgets(2));
      await press(tester, LogicalKeyboardKey.delete);
      expect(find.text('≠'), findsNWidgets(3));
      await press(tester, LogicalKeyboardKey.enter);
      expect(find.text('Start'), findsNothing);
      expect(client.starts, isEmpty);
    },
  );

  testWidgets('touch selection applies a single choice to every selected row', (
    tester,
  ) async {
    await open(tester, size: phone);
    client.send([a, b, c, done]);
    await tester.pumpAndSettle();
    await tester.longPress(find.text(a.path));
    await tester.pumpAndSettle();
    await tester.tap(find.text(b.path));
    await tester.pumpAndSettle();
    await tester.tap(find.byTooltip('Choose action (Shift+F10, Menu)'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('To the right').last);
    await tester.pumpAndSettle();
    expect(find.text('→'), findsNWidgets(2));
    expect(find.text('≠'), findsNothing);
  });

  testWidgets('Delete reveals and marks the off-screen row in one step', (
    tester,
  ) async {
    await open(tester, size: large);
    client.send([
      for (var i = 0; i < 80; i++)
        Difference('file-$i.txt', right: file('file-$i.txt')),
      done,
    ]);
    await tester.pumpAndSettle();
    final list = find.byType(ListView);
    Future<void> scrollAway() async {
      await tester.drag(list, const Offset(0, -1800));
      await tester.pumpAndSettle();
      expect(find.text('file-0.txt'), findsNothing);
    }

    await scrollAway();
    await press(tester, LogicalKeyboardKey.delete);
    expect(find.text('file-0.txt'), findsOneWidget);
    expect(find.byIcon(Icons.delete_outline), findsOneWidget);
    await press(tester, LogicalKeyboardKey.delete);
    expect(find.byIcon(Icons.delete_outline), findsNothing);
    await scrollAway();
    await press(tester, LogicalKeyboardKey.arrowLeft);
    expect(find.text('file-0.txt'), findsOneWidget);
    await scrollAway();
    await press(tester, LogicalKeyboardKey.space);
    expect(find.text('file-0.txt'), findsOneWidget);
    expect(find.text('Selected: 1'), findsOneWidget);
  });

  testWidgets('page keys walk through the differences', (tester) async {
    await open(tester);
    client.send([
      for (var i = 0; i < 80; i++) Difference('$i', left: file('$i')),
      done,
    ]);
    await tester.pumpAndSettle();
    final rows = tester
        .widget<CompareTable>(find.byType(CompareTable))
        .controller
        .rows;
    await press(tester, LogicalKeyboardKey.pageDown);
    final page = rows.cursor;
    expect(page, greaterThan(1));
    expect(find.text('${page - 1}'), findsNothing);
    expect(find.text('$page'), findsOneWidget);
    await press(tester, LogicalKeyboardKey.pageDown);
    expect(rows.cursor, 2 * page);
    await press(tester, LogicalKeyboardKey.pageUp);
    await press(tester, LogicalKeyboardKey.pageUp);
    expect(rows.cursor, 0);
  });

  testWidgets('the removal key takes priority over the extras switch', (
    tester,
  ) async {
    settings.keyBindings['trash'] = ['Alt+T'];
    await open(tester);
    client.send([c, Difference('other', right: file('other')), done]);
    await tester.pumpAndSettle();
    await press(tester, LogicalKeyboardKey.digit2, alt: true);
    expect(find.byTooltip('Extra files to the trash (Alt+T)'), findsNothing);
    expect(find.textContaining('Alt+T to remove'), findsOneWidget);
    await press(tester, LogicalKeyboardKey.keyT, alt: true);
    await press(tester, LogicalKeyboardKey.f5);
    await press(tester, LogicalKeyboardKey.enter);
    expect(client.starts.single.sources, [right.child('other')]);
  });

  testWidgets('reassigned commands hide conflicting page shortcuts', (
    tester,
  ) async {
    settings.keyBindings.addAll({
      'view': ['Alt+C'],
      'select': ['Alt+L'],
      'down': ['Alt+2'],
      'pin2': [],
      'trash': ['Left'],
    });
    await open(tester);
    client.send([b, c, done]);
    await tester.pumpAndSettle();
    expect(find.byTooltip('Compare contents (Alt+C)'), findsNothing);
    expect(find.byTooltip('To the right (Alt+2)'), findsNothing);
    expect(find.byTooltip('Leave out · .git *.tmp (Alt+L)'), findsNothing);
    expect(find.textContaining('← or →'), findsNothing);
    await press(tester, LogicalKeyboardKey.digit2, alt: true);
    await press(tester, LogicalKeyboardKey.keyC, alt: true);
    expect(client.viewed.single, right.child(c.path));
    await press(tester, LogicalKeyboardKey.escape);
    await press(tester, LogicalKeyboardKey.keyL, alt: true);
    expect(find.text('Selected: 1'), findsOneWidget);
    await press(tester, LogicalKeyboardKey.arrowLeft);
    expect(find.byIcon(Icons.delete_outline), findsOneWidget);
  });

  testWidgets('Enter and Esc work even after panel open and cancel change', (
    tester,
  ) async {
    settings.keyBindings.addAll({
      'open': ['F12'],
      'cancel': ['F11'],
    });
    await open(tester);
    await press(tester, LogicalKeyboardKey.escape);
    expect(find.textContaining('Comparison stopped'), findsOneWidget);
    await press(tester, LogicalKeyboardKey.keyR, ctrl: true);
    client.send([b, done]);
    await tester.pumpAndSettle();
    await press(tester, LogicalKeyboardKey.f12);
    expect(find.text('Start'), findsOneWidget);
    await press(tester, LogicalKeyboardKey.escape);
    await press(tester, LogicalKeyboardKey.enter);
    expect(find.text('Start'), findsOneWidget);
    await press(tester, LogicalKeyboardKey.enter);
    expect(client.starts.single.sources, [left.child(b.path)]);
  });

  testWidgets('a screen reader knows both switches and selected differences', (
    tester,
  ) async {
    await open(tester, size: phone);
    void checked(String name, bool value) {
      expect(
        tester.getSemantics(find.text(name)),
        isSemantics(hasCheckedState: true, isChecked: value),
      );
    }

    checked('Compare contents', false);
    await tester.tap(find.text('Compare contents'));
    await tester.pumpAndSettle();
    checked('Compare contents', true);
    client.send([b, c, done]);
    await tester.pumpAndSettle();
    await press(tester, LogicalKeyboardKey.digit2, alt: true);
    checked('Extra files to the trash', false);
    await tester.tap(find.text('Extra files to the trash'));
    await tester.pumpAndSettle();
    checked('Extra files to the trash', true);
    await tester.longPress(find.text(b.path));
    await tester.pumpAndSettle();
    expect(
      tester.getSemantics(find.text(b.path)),
      isSemantics(isSelected: true),
    );
    expect(
      tester.getSemantics(find.text(c.path)),
      isSemantics(hasSelectedState: true, isSelected: false),
    );
  });

  testWidgets(
    'byte escapes distinguish names without changing the approved path',
    (tester) async {
      await open(tester, size: large);
      const first = 'legacy-\u{10ff80}.txt';
      const second = 'legacy-\u{10ff81}.txt';
      client.send([
        const Difference(
          first,
          right: Entry(
            name: first,
            kind: EntryKind.link,
            target: 'to-\u{10ffff}',
          ),
        ),
        Difference(second, right: file(second)),
        done,
      ]);
      await tester.pumpAndSettle();
      expect(find.text(r'legacy-\x80.txt'), findsOneWidget);
      expect(find.text(r'legacy-\x81.txt'), findsOneWidget);
      expect(
        tester.getSemantics(find.text(r'legacy-\x80.txt')).label,
        contains(r'legacy-\x80.txt'),
      );
      await press(tester, LogicalKeyboardKey.contextMenu);
      expect(find.text(r'legacy-\x80.txt'), findsNWidgets(2));
      expect(find.textContaining(r'to-\xff'), findsOneWidget);
      await press(tester, LogicalKeyboardKey.escape);
      await press(tester, LogicalKeyboardKey.delete);
      await press(tester, LogicalKeyboardKey.enter);
      await press(tester, LogicalKeyboardKey.enter);
      final removal = client.starts.singleWhere(
        (spec) => spec.kind == JobKind.trash,
      );
      expect(removal.sources, [right.child(first)]);
      expect(removal.seen.keys, [first]);
      expect(removal.seen[first]!.source.target, 'to-\u{10ffff}');
    },
  );

  testWidgets('a file against a folder says why it stays', (tester) async {
    await open(tester);
    client.send([
      Difference(
        'mixed',
        left: file('mixed'),
        right: const Entry(
          name: 'mixed',
          kind: EntryKind.dir,
          size: 0,
          modified: 0,
        ),
      ),
      b,
      done,
    ]);
    await tester.pumpAndSettle();
    const reason = 'The two items are of different types.';
    expect(find.text(reason), findsOneWidget);
    await press(tester, LogicalKeyboardKey.arrowRight);
    expect(find.text('≠'), findsOneWidget);
    await press(tester, LogicalKeyboardKey.arrowDown);
    expect(find.text(reason), findsNothing);
  });

  testWidgets('permanent removal is explicit and Enter cancels', (
    tester,
  ) async {
    backend.connections = [
      const Connection(
        id: 'nas',
        name: 'Server',
        kind: ConnectionKind.sftp,
        address: 'server',
      ),
    ];
    await open(tester);
    client.send([c, done]);
    await tester.pumpAndSettle();
    await press(tester, LogicalKeyboardKey.digit2, alt: true);
    expect(find.text('Delete extras permanently'), findsOneWidget);
    await press(tester, LogicalKeyboardKey.keyT, alt: true);
    await press(tester, LogicalKeyboardKey.enter);
    expect(find.textContaining('Delete for good'), findsWidgets);
    expect(find.textContaining('cannot be undone'), findsOneWidget);
    await press(tester, LogicalKeyboardKey.enter);
    expect(client.starts, isEmpty);
    await press(tester, LogicalKeyboardKey.f5);
    await tester.tap(find.text('Start'));
    await tester.pumpAndSettle();
    expect(client.starts.single.kind, JobKind.delete);
    await press(tester, LogicalKeyboardKey.escape);
    backend.jobs = [job(JobState.done)];
    backend.update();
    await tester.pumpAndSettle();
    expect(client.comparisons, hasLength(1));
  });

  testWidgets(
    'F3 opens left, Tab switches versions, Escape returns to the table',
    (tester) async {
      await open(tester);
      client.send([a, done]);
      await tester.pumpAndSettle();
      await press(tester, LogicalKeyboardKey.f3);
      expect(client.viewed.first, left.child(a.path));
      await press(tester, LogicalKeyboardKey.tab);
      expect(client.viewed.last, right.child(a.path));
      await press(tester, LogicalKeyboardKey.tab);
      expect(client.viewed.last, left.child(a.path));
      await press(tester, LogicalKeyboardKey.escape);
      await press(tester, LogicalKeyboardKey.arrowLeft);
      await press(tester, LogicalKeyboardKey.enter);
      await press(tester, LogicalKeyboardKey.enter);
      expect(client.starts.single.seen[a.path]!.source, same(a.right));
      expect(client.starts.single.seen[a.path]!.dest, same(a.left));
    },
  );

  testWidgets(
    'an interrupted stream cannot start jobs and Esc stops before closing',
    (tester) async {
      await open(tester);
      client.streams.last.add(b);
      await tester.pump(const Duration(milliseconds: 250));
      await press(tester, LogicalKeyboardKey.f5);
      expect(find.text('Start'), findsNothing);
      await press(tester, LogicalKeyboardKey.escape);
      expect(find.textContaining('Comparison stopped'), findsOneWidget);
      await press(tester, LogicalKeyboardKey.keyR, ctrl: true);
      client.send([b]);
      await tester.pumpAndSettle();
      expect(find.textContaining('Check the connection'), findsOneWidget);
      await press(tester, LogicalKeyboardKey.enter);
      expect(find.text('Start'), findsNothing);
      client.failure = const BackendError(ErrorCode.updateNeeded, '');
      await press(tester, LogicalKeyboardKey.keyR, ctrl: true);
      expect(find.textContaining('Update EasyFile'), findsOneWidget);
      await press(tester, LogicalKeyboardKey.escape);
      expect(find.byType(CompareTable), findsNothing);
      expect(client.starts, isEmpty);
    },
  );
}
