import 'dart:async';

import 'package:easyfile/backend/models.dart';
import 'package:easyfile/panels/panel.dart';
import 'package:easyfile/ui/ui.dart';
import 'package:flutter/gestures.dart' show PointerDeviceKind;
import 'package:flutter/services.dart';
import 'package:flutter/widgets.dart' show Scrollable;
import 'package:flutter_test/flutter_test.dart';

import '../panels/fakes.dart';
import 'results_test.dart' show left;
import 'screen.dart';

void main() {
  const home = Location('/home');

  testWidgets('a long connection name leaves room for free space', (
    tester,
  ) async {
    final s = Screen();
    final name = 'Archiv oddělení a dlouhodobé archivní kopie ' * 3;
    s.backend.peers['backup'] = Connection(
      id: 'backup',
      name: name,
      kind: ConnectionKind.easyfile,
      address: 'backup',
      state: ConnectionState.online,
    );
    s.settings.panels = [
      {
        'tabs': [const Location('/home', fs: 'backup').toJson()],
      },
    ];
    await s.show(tester, scale: 18 / 14);
    expect(tester.takeException(), isNull);
    s.client.space = const Space(
      mount: '/home',
      type: 'ext4',
      free: 75,
      total: 100,
    );
    s.backend.refresh(const Location('/home', fs: 'backup'));
    await tester.pumpAndSettle();
    final disk = tester.getRect(find.textContaining('75 B free'));
    expect(disk.left, greaterThan(tester.getRect(find.text(name)).right));
    expect(disk.width, greaterThan(0));
  });

  testWidgets('a tap cannot finish on a replacement row', (tester) async {
    final s = Screen();
    s.client.entries = [file('alpha.txt'), file('bravo.txt')];
    await s.show(tester, size: const Size(360, 800));
    final point = tester.getCenter(find.text('alpha.txt'));
    final touch = await tester.startGesture(
      point,
      kind: PointerDeviceKind.touch,
    );
    await tester.pump();
    s.client.entries = [file('bravo.txt')];
    s.backend.refresh(home);
    await tester.pumpAndSettle();
    await touch.up();
    await tester.pumpAndSettle();
    expect(s.host.opened, isNull);
    await tester.tap(find.text('bravo.txt'));
    await tester.pumpAndSettle();
    expect(s.host.opened, [home.child('bravo.txt')]);
  });

  testWidgets('two clicks on different files cannot form a double click', (
    tester,
  ) async {
    final s = Screen();
    s.client.entries = [file('alpha.txt'), file('bravo.txt')];
    await s.show(tester);
    await tester.tap(find.text('alpha').first);
    s.client.entries = [file('bravo.txt')];
    s.backend.refresh(home);
    await tester.pumpAndSettle();
    await tester.tap(find.text('bravo').first);
    await tester.pumpAndSettle();
    expect(s.host.opened, isNull);
  });

  testWidgets('a file menu cannot trash the next file after a refresh', (
    tester,
  ) async {
    final s = Screen();
    s.settings.confirmTrash = false;
    s.client.entries = [file('alpha.txt'), file('bravo.txt')];
    await s.show(tester);
    await press(tester, LogicalKeyboardKey.arrowDown);
    await press(tester, LogicalKeyboardKey.f10, shift: true);
    final trash = find.descendant(
      of: find.byType(FileDialog),
      matching: find.text('Move to trash'),
    );
    await tester.ensureVisible(trash);
    s.client.entries = [file('bravo.txt')];
    s.backend.refresh(home);
    await tester.pumpAndSettle();
    await tester.tap(trash);
    await tester.pumpAndSettle();
    expect(s.client.lastJob, isNull);
  });

  testWidgets('a file menu cannot trash a folder that replaced a file', (
    tester,
  ) async {
    final s = Screen();
    s.settings.confirmTrash = false;
    s.client.entries = [file('alpha.txt'), file('bravo.txt')];
    await s.show(tester);
    await press(tester, LogicalKeyboardKey.keyA, ctrl: true);
    await press(tester, LogicalKeyboardKey.end);
    await press(tester, LogicalKeyboardKey.f10, shift: true);
    final trash = find.descendant(
      of: find.byType(FileDialog),
      matching: find.text('Move to trash'),
    );
    await tester.ensureVisible(trash);
    s.client.entries = [dir('alpha.txt'), file('bravo.txt')];
    s.backend.refresh(home);
    await tester.pumpAndSettle();
    await tester.tap(trash);
    await tester.pumpAndSettle();
    expect(s.client.lastJob, isNull);
  });

  testWidgets('Open with stays available when focus moves to a folder', (
    tester,
  ) async {
    final s = Screen();
    s.client.entries = [dir('folder'), file('alpha.txt')];
    await s.show(tester);
    await press(tester, LogicalKeyboardKey.end);
    await press(tester, LogicalKeyboardKey.f10, shift: true);
    final panel = tester.widget<PanelView>(find.byType(PanelView).first).panel;
    await panel.reload(focus: 'folder');
    await tester.pumpAndSettle();
    await tester.tap(find.text('Open with…'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Viewer'));
    await tester.pumpAndSettle();
    expect(s.host.opened, [home.child('alpha.txt')]);
  });

  testWidgets('the main menu and rename keep the original file', (
    tester,
  ) async {
    final s = Screen();
    s.client.entries = [file('alpha.txt'), file('bravo.txt')];
    await s.show(tester);
    final panel = tester.widget<PanelView>(find.byType(PanelView).first).panel;
    await press(tester, LogicalKeyboardKey.arrowDown);
    await press(tester, LogicalKeyboardKey.keyM, alt: true);
    await panel.reload(focus: 'bravo.txt');
    await tester.pumpAndSettle();
    await tester.scrollUntilVisible(
      find.text('File menu'),
      300,
      scrollable: find.descendant(
        of: find.byType(FileDialog),
        matching: find.byType(Scrollable),
      ),
    );
    await tester.tap(find.text('File menu'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Rename'));
    await tester.pumpAndSettle();
    expect(tester.testTextInput.editingState?['text'], 'alpha.txt');
    tester.testTextInput.enterText('new.txt');
    await tester.testTextInput.receiveAction(TextInputAction.done);
    await tester.pumpAndSettle();
    expect(s.client.renamed, home.child('alpha.txt'));
  });

  testWidgets('a name that is being typed survives a slow refresh', (
    tester,
  ) async {
    final s = Screen();
    s.client.entries = [file('bravo.txt')];
    await s.show(tester);
    await press(tester, LogicalKeyboardKey.arrowDown);
    final slow = s.client.delayed[home] = Completer<Listing>();
    s.backend.refresh(home);
    await tester.pump();
    await press(tester, LogicalKeyboardKey.f2);
    tester.testTextInput.enterText('draft.txt');
    await tester.pump();
    s.client.entries = [file('alpha.txt'), file('bravo.txt')];
    slow.complete(Listing(path: home.path, entries: s.client.entries));
    await tester.pumpAndSettle();
    expect(find.text('draft.txt'), findsOneWidget);
    await press(tester, LogicalKeyboardKey.escape);
    expect(find.text('alpha'), findsWidgets);
  });

  testWidgets('a shortcut confirms the files shown in its dialog', (
    tester,
  ) async {
    final s = Screen();
    s.settings.confirmTrash = true;
    s.client.entries = [file('alpha.txt'), file('bravo.txt')];
    await s.show(tester);
    await press(tester, LogicalKeyboardKey.arrowDown);
    await press(tester, LogicalKeyboardKey.delete);
    final panel = tester.widget<PanelView>(find.byType(PanelView).first).panel;
    await panel.reload(focus: 'bravo.txt');
    await press(tester, LogicalKeyboardKey.enter);
    expect(s.client.lastJob?.sources, [home.child('alpha.txt')]);
  });

  testWidgets('a late start of a job leaves the next selection alone', (
    tester,
  ) async {
    final s = Screen();
    s.client.entries = [file('alpha.txt'), file('bravo.txt')];
    await s.show(tester);
    final panel = left(tester).panel;
    Future<Completer<void>> copy() async {
      final start = s.client.slowStart = Completer();
      await press(tester, LogicalKeyboardKey.f5);
      await tester.testTextInput.receiveAction(TextInputAction.done);
      await tester.pumpAndSettle();
      return start;
    }

    await press(tester, LogicalKeyboardKey.arrowDown);
    await press(tester, LogicalKeyboardKey.space);
    final first = await copy();
    await press(tester, LogicalKeyboardKey.space);
    await press(tester, LogicalKeyboardKey.arrowDown);
    await press(tester, LogicalKeyboardKey.space);
    first.complete();
    await tester.pumpAndSettle();
    expect(panel.selected, {'bravo.txt'});
    (await copy()).complete();
    await tester.pumpAndSettle();
    expect(s.client.lastJob!.sources, [home.child('bravo.txt')]);
    expect(panel.selected, isEmpty);
  });

  testWidgets('rename updates both panels when the server cannot watch', (
    tester,
  ) async {
    final s = Screen();
    const folder = Location('/shared', fs: 'storage');
    s.backend.peers[folder.fs] = const Connection(
      id: 'storage',
      name: 'Storage',
      kind: ConnectionKind.ftp,
      address: 'storage',
      state: ConnectionState.online,
    );
    s.settings.panels = [
      for (var i = 0; i < 2; i++)
        {
          'tabs': [folder.toJson()],
        },
    ];
    await s.show(tester);
    await press(tester, LogicalKeyboardKey.end);
    await press(tester, LogicalKeyboardKey.f2);
    tester.testTextInput.enterText('budget.txt');
    await tester.testTextInput.receiveAction(TextInputAction.done);
    await tester.pumpAndSettle();
    expect(s.client.renamed, folder.child('notes.txt'));
    expect(find.text('budget'), findsNWidgets(2));
    expect(find.textContaining('budget.txt'), findsOneWidget);
    expect(s.client.requests, List.filled(4, folder));
  });

  for (final (type, source) in [
    ('ext4', const Location('/home/a/budget.txt')),
    ('nfs4', const Location('/srv/a/budget.txt', fs: 'nas')),
  ]) {
    testWidgets('a job updates both folders on the same $type mount', (
      tester,
    ) async {
      final s = Screen();
      const folders = [Location('/home/a'), Location('/home/b')];
      s.settings.panels = [
        for (final folder in folders)
          {
            'tabs': [folder.toJson()],
          },
      ];
      Space space(int free) =>
          Space(mount: '/home', type: type, free: free, total: 100);
      s.client.space = space(75);
      await s.show(tester);
      expect(find.textContaining('75 B free'), findsNWidgets(2));
      s.client.space = space(50);
      s.backend.completed.add(
        Job.fromJson({
          'id': 'trash',
          'kind': 'trash',
          'state': 'done',
          'machine': source.fs,
          'sources': [source.toJson()],
          'speed': 0,
          'current': '',
          'started': 0,
          'finished': 1,
          'errorCount': 0,
        }),
      );
      await tester.pumpAndSettle();
      expect(find.textContaining('50 B free'), findsNWidgets(2));
      expect(s.client.requests, [...folders, ...folders]);
    });
  }
}
