import 'dart:async';

import 'package:easyfile/backend/models.dart';
import 'package:easyfile/panels/panel.dart';
import 'package:flutter/gestures.dart'
    show PointerDeviceKind, kSecondaryMouseButton;
import 'package:flutter/rendering.dart' show RenderParagraph;
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart' hide ConnectionState;

import '../panels/fakes.dart';
import 'screen.dart';

void main() {
  testWidgets(
    'navigate panels and tabs, restore history and show hidden entries',
    (tester) async {
      final s = Screen();
      s.client.entries.add(file('.private'));
      await s.show(tester);
      expect(find.byType(PanelView), findsNWidgets(2));
      await press(tester, LogicalKeyboardKey.arrowDown);
      await press(tester, LogicalKeyboardKey.enter);
      expect(s.backend.folders, {
        const Location('/home/Projects'),
        const Location('/home'),
      });
      await press(tester, LogicalKeyboardKey.tab);
      await press(tester, LogicalKeyboardKey.keyT, ctrl: true);
      expect(s.settings.panels[1]['index'], 1);
      await press(tester, LogicalKeyboardKey.keyW, ctrl: true);
      expect(s.settings.panels[1]['index'], 0);
      await press(tester, LogicalKeyboardKey.tab);
      await press(tester, LogicalKeyboardKey.arrowLeft, alt: true);
      expect(s.backend.folders, {const Location('/home')});
      await press(tester, LogicalKeyboardKey.keyH, ctrl: true);
      expect(find.text('.private'), findsNWidgets(2));
      await press(tester, LogicalKeyboardKey.keyN, character: 'n');
      await press(tester, LogicalKeyboardKey.enter);
      expect(s.host.opened, [const Location('/home/notes.txt')]);
    },
  );

  testWidgets(
    'selection, pattern and clipboard keep the original remote locations',
    (tester) async {
      final s = Screen();
      s.backend.peers['nas'] = const Connection(
        id: 'nas',
        kind: ConnectionKind.easyfile,
        name: 'Storage',
        address: 'nas',
        state: ConnectionState.online,
      );
      s.settings.panels = [
        {
          'tabs': [const Location('/data', fs: 'nas').toJson()],
        },
      ];
      await s.show(tester);
      await press(tester, LogicalKeyboardKey.end);
      await press(tester, LogicalKeyboardKey.arrowUp, shift: true);
      await press(tester, LogicalKeyboardKey.keyC, ctrl: true);
      expect(s.host.clipboard!.files, [
        const Location('/data/data.csv', fs: 'nas'),
        const Location('/data/notes.txt', fs: 'nas'),
      ]);
      await press(tester, LogicalKeyboardKey.tab);
      await press(tester, LogicalKeyboardKey.keyV, ctrl: true);
      expect(s.client.lastJob!.dest, const Location('/home'));
      expect(s.client.lastJob!.sources, s.host.clipboard!.files);
      await press(
        tester,
        LogicalKeyboardKey.equal,
        shift: true,
        character: '+',
      );
      expect(find.text('File name pattern'), findsOneWidget);
      await tester.enterText(find.byType(TextField).last, '*.txt');
      await tester.testTextInput.receiveAction(TextInputAction.done);
      await tester.pumpAndSettle();
      await press(tester, LogicalKeyboardKey.keyX, ctrl: true);
      expect(s.host.clipboard!.cut, isTrue);
      expect(s.host.clipboard!.files.single, const Location('/home/notes.txt'));
    },
  );

  testWidgets('command line runs shell commands and cd changes its panel', (
    tester,
  ) async {
    final s = Screen();
    await s.show(tester);
    for (final cmd in ['pwd', 'cd /srv/data']) {
      await press(tester, LogicalKeyboardKey.keyE, ctrl: true);
      await tester.enterText(find.byType(TextField), cmd);
      await tester.testTextInput.receiveAction(TextInputAction.done);
      await tester.pumpAndSettle();
    }
    expect(s.host.command, 'pwd');
    expect(s.settings.commandHistory, ['cd /srv/data', 'pwd']);
    expect(s.backend.folders, contains(const Location('/srv/data')));
  });

  testWidgets('a tab is on the screen before its folder is read again', (
    tester,
  ) async {
    const first = Location('/first'), second = Location('/second');
    final s = Screen();
    s.settings.panels = [
      {
        'tabs': [first.toJson(), second.toJson()],
      },
    ];
    await s.show(tester);
    await press(tester, LogicalKeyboardKey.pageDown, ctrl: true);
    expect(find.text('/second>'), findsOneWidget);
    s.client.delayed[first] = Completer<Listing>();
    await press(tester, LogicalKeyboardKey.pageUp, ctrl: true);
    expect(find.text('/first>'), findsOneWidget);
  });

  testWidgets('slow disk can be cancelled while the other panel works', (
    tester,
  ) async {
    final s = Screen();
    s.client.delayed[const Location('/home/Projects')] = Completer<Listing>();
    await s.show(tester);
    await press(tester, LogicalKeyboardKey.arrowDown);
    await press(tester, LogicalKeyboardKey.enter);
    expect(find.text('Loading…'), findsOneWidget);
    await press(tester, LogicalKeyboardKey.tab);
    await press(tester, LogicalKeyboardKey.end);
    await press(tester, LogicalKeyboardKey.enter);
    expect(s.host.opened!.single.name, 'notes.txt');
    await press(tester, LogicalKeyboardKey.tab);
    await press(tester, LogicalKeyboardKey.escape);
    expect(s.client.aborted, contains(const Location('/home/Projects')));
    expect(find.text('Loading…'), findsNothing);
  });

  testWidgets(
    'phone tap opens, hold selects, swipe keeps the other panel as target',
    (tester) async {
      final s = Screen();
      await s.show(tester, size: const Size(392, 785), scale: 1.8);
      expect(find.byType(PanelView), findsOneWidget);
      await tester.tap(find.text('Projects'));
      await tester.pumpAndSettle();
      expect(s.backend.folders, contains(const Location('/home/Projects')));
      await tester.longPress(find.text('notes.txt'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('data.csv'));
      await tester.pumpAndSettle();
      expect(s.host.opened, isNull);
      expect(find.byIcon(Icons.check), findsNWidgets(2));
      await tester.drag(find.text('data.csv'), const Offset(-220, 0));
      await tester.pumpAndSettle();
      expect(find.byIcon(Icons.check), findsNothing);
      await tester.tap(find.byTooltip('Left'));
      await tester.pumpAndSettle();
      expect(find.byIcon(Icons.check), findsNWidgets(2));
    },
  );

  testWidgets(
    'cursor and status reach the last file in one frame without building every row',
    (tester) async {
      final s = Screen();
      s.client.entries = [
        for (var i = 1; i <= 1800; i++) file('report-$i.txt'),
      ];
      await s.show(tester);
      expect(find.textContaining('report-').evaluate().length, lessThan(50));
      await tester.sendKeyEvent(LogicalKeyboardKey.end);
      await tester.pump();
      expect(find.text('report-1800'), findsOneWidget);
      expect(find.textContaining('report-1800.txt'), findsOneWidget);
      await tester.sendKeyEvent(LogicalKeyboardKey.arrowUp);
      await tester.pump();
      expect(find.textContaining('report-1799.txt'), findsOneWidget);
      await tester.pumpAndSettle();
      expect(tester.binding.hasScheduledFrame, isFalse);
    },
  );

  testWidgets('page keys go on from the rows left by a scroll', (tester) async {
    final s = Screen();
    s.client.entries = [for (var i = 100; i < 300; i++) file('$i')];
    await s.show(tester, size: const Size(392, 785));
    List<int> rows() => [
      for (var i = 100; i < 300; i++)
        if (find.text('$i').evaluate().isNotEmpty) i,
    ];
    await tester.drag(find.text('110'), const Offset(0, -2000));
    await tester.pumpAndSettle();
    final scrolled = rows();
    await press(tester, LogicalKeyboardKey.pageDown);
    expect(rows().first, closeTo(scrolled.last, 1));
    await press(tester, LogicalKeyboardKey.arrowDown);
    await press(tester, LogicalKeyboardKey.pageUp);
    expect(rows().last, closeTo(scrolled.last, 1));
  });

  testWidgets('keys leave the files behind an error alone', (tester) async {
    final s = Screen();
    await s.show(tester);
    final panel = tester.widget<PanelView>(find.byType(PanelView).first).panel;
    s.client.errors[panel.folder] = const BackendError(
      ErrorCode.offline,
      'test',
    );
    await press(tester, LogicalKeyboardKey.keyR, ctrl: true);
    await press(tester, LogicalKeyboardKey.pageDown, shift: true);
    await press(tester, LogicalKeyboardKey.insert);
    await press(tester, LogicalKeyboardKey.keyA, ctrl: true);
    expect(panel.length, greaterThan(1));
    expect(panel.selected, isEmpty);
    expect(panel.cursor, 0);
  });

  testWidgets('a page key moves a panel not drawn yet', (tester) async {
    final s = Screen();
    s.client.entries = [for (var i = 0; i < 50; i++) file('$i')];
    await s.show(tester, size: const Size(392, 785));
    await tester.sendKeyEvent(LogicalKeyboardKey.tab);
    await press(tester, LogicalKeyboardKey.pageDown);
    expect(tester.widget<PanelView>(find.byType(PanelView)).panel.cursor, 10);
  });

  testWidgets(
    'F2 and Ctrl+L accept typing immediately, Escape returns keys to the panel',
    (tester) async {
      final s = Screen();
      await s.show(tester);
      await press(tester, LogicalKeyboardKey.end);
      await press(tester, LogicalKeyboardKey.f2);
      expect(tester.testTextInput.isVisible, isTrue);
      expect(tester.testTextInput.editingState?['selectionExtent'], 5);
      await press(tester, LogicalKeyboardKey.escape);
      expect(find.byType(TextField), findsOneWidget);
      await press(tester, LogicalKeyboardKey.keyL, ctrl: true);
      expect(tester.testTextInput.isVisible, isTrue);
      expect(tester.testTextInput.editingState?['text'], '/home');
      await press(tester, LogicalKeyboardKey.escape);
      await press(tester, LogicalKeyboardKey.keyD, character: 'd');
      expect(find.text('d'), findsOneWidget);
    },
  );

  testWidgets('a started copy drops the selection, a cancelled one keeps it', (
    tester,
  ) async {
    final s = Screen();
    await s.show(tester);
    final panel = tester.widget<PanelView>(find.byType(PanelView).first).panel;
    await press(tester, LogicalKeyboardKey.keyA, ctrl: true);
    await press(tester, LogicalKeyboardKey.f5);
    await press(tester, LogicalKeyboardKey.escape);
    expect(panel.selected, hasLength(3));
    await press(tester, LogicalKeyboardKey.f5);
    await tester.testTextInput.receiveAction(TextInputAction.done);
    await tester.pumpAndSettle();
    expect(s.client.lastJob?.sources, hasLength(3));
    expect(panel.selected, isEmpty);
  });

  testWidgets('undo reverses the last operation or says why it cannot', (
    tester,
  ) async {
    const nothing = 'There is nothing to undo.';
    const busy = 'The last operation has not finished yet.';
    final s = Screen();
    await s.show(tester);
    s.client.last = (kind: 'copy', count: 1);
    s.client.busy = true;
    await press(tester, LogicalKeyboardKey.keyZ, ctrl: true);
    expect(find.text(busy), findsOneWidget);
    expect(s.client.last, isNotNull);
    await press(tester, LogicalKeyboardKey.enter);
    expect(find.text(busy), findsNothing);
    s.client.busy = false;
    await press(tester, LogicalKeyboardKey.keyZ, ctrl: true);
    expect(s.client.last, isNull);
    expect(find.text(nothing), findsNothing);
    await press(tester, LogicalKeyboardKey.keyZ, ctrl: true);
    expect(find.text(nothing), findsOneWidget);
    await press(tester, LogicalKeyboardKey.enter);
    expect(find.text(nothing), findsNothing);
  });

  testWidgets('a phone names its storage and copies without a keyboard', (
    tester,
  ) async {
    const storage = Location('/storage/emulated/0');
    const card = Location('/storage/12AB-34CD');
    final s = Screen();
    s.client.placeList = [
      for (final place in [storage, card])
        Place.fromJson({'kind': 'storage', 'path': place.path}),
    ];
    s.settings.panels = [
      {
        'tabs': [storage.child('Trip').toJson()],
      },
      {
        'tabs': [storage.toJson()],
      },
    ];
    await s.show(tester, size: const Size(384, 832), scale: 1.2);
    expect(find.text('Trip'), findsNWidgets(2));
    expect(find.text('Storage'), findsNWidgets(2));
    expect(find.text('emulated'), findsNothing);
    await tester.longPress(find.text('notes.txt'));
    await tester.pumpAndSettle();
    await tester.tap(find.bySemanticsLabel('Copy'));
    await tester.pumpAndSettle();
    expect(find.text('To  This machine: Storage'), findsOneWidget);
    expect(tester.testTextInput.isVisible, isFalse);
    await press(tester, LogicalKeyboardKey.enter);
    expect(s.client.lastJob?.dest, storage);
    await tester.tap(find.byIcon(Icons.storage_outlined));
    await tester.pumpAndSettle();
    expect(find.text('Storage').hitTestable(), findsOneWidget);
    await tester.tap(find.text(card.name));
    await tester.pumpAndSettle();
    expect(s.backend.folders, contains(card));
    expect(find.text('..'), findsOneWidget);
  });

  testWidgets('unpacking is offered only for archives', (tester) async {
    final s = Screen();
    s.client.entries = [file('a.TAR.GZ'), file('b.tar.xz'), file('c.txt')];
    await s.show(tester);
    for (final (key, found) in [
      (LogicalKeyboardKey.arrowDown, findsOneWidget),
      (LogicalKeyboardKey.arrowDown, findsOneWidget),
      (LogicalKeyboardKey.end, findsNothing),
    ]) {
      await press(tester, key);
      await press(tester, LogicalKeyboardKey.f10, shift: true);
      expect(find.text('Pack'), findsOneWidget);
      expect(find.text('Unpack'), found);
      await press(tester, LogicalKeyboardKey.escape);
    }
  });

  testWidgets('the command line shows the end of a long path', (tester) async {
    final s = Screen();
    s.settings.panels = [
      {
        'tabs': [Location('/home/${'long name/' * 12}last').toJson()],
      },
    ];
    await s.show(tester);
    final path = find.textContaining('last>');
    final field = tester.getTopLeft(find.byType(TextField));
    expect(tester.getTopRight(path).dx, closeTo(field.dx, 8));
  });

  testWidgets('the location of a folder is copied the way it can be typed', (
    tester,
  ) async {
    const message = 'Location copied to clipboard';
    final s = Screen();
    final copied = s.host.texts;
    s.backend.peers['c1'] = const Connection(
      id: 'c1',
      kind: ConnectionKind.easyfile,
      name: 'nas',
      address: 'nas',
      state: ConnectionState.online,
    );
    s.settings.panels = [
      {},
      {
        'tabs': [const Location('/srv/films', fs: 'c1').toJson()],
      },
    ];
    await s.show(tester);
    await tester.tap(find.text('/home>'), buttons: kSecondaryMouseButton);
    await tester.pumpAndSettle();
    expect(copied, ['/home']);
    expect(find.text(message), findsOneWidget);
    await tester.pump(const Duration(seconds: 3));
    expect(find.text(message), findsNothing);
    expect(find.textContaining('0 out of 3'), findsNWidgets(2));

    await tester.tap(find.text('films').last, buttons: kSecondaryMouseButton);
    await tester.pumpAndSettle();
    expect(copied.last, 'nas:/srv/films');
    expect(find.text('nas:/srv/films>'), findsOneWidget);
    await press(tester, LogicalKeyboardKey.keyC, ctrl: true, shift: true);
    expect(copied, hasLength(3));
    expect(find.text(message), findsOneWidget);
    expect(s.host.clipboard, isNull);
    await press(tester, LogicalKeyboardKey.keyM, alt: true);
    await tester.ensureVisible(find.text('Copy location'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Copy location'));
    await tester.pumpAndSettle();
    expect(copied, hasLength(4));
  });

  testWidgets('a path copies itself, its buttons and the other panel do not', (
    tester,
  ) async {
    final s = Screen();
    s.settings.panels = [
      {},
      {
        'tabs': [const Location('/other/place').toJson()],
      },
    ];
    await s.show(tester);
    for (final button in ['..', '/']) {
      final finder = find.widgetWithText(TextButton, button).first;
      await tester.tap(finder, buttons: kSecondaryMouseButton);
      await tester.longPress(finder);
      await tester.pumpAndSettle();
    }
    expect(s.host.texts, isEmpty);
    final path = find.descendant(
      of: find.byType(PanelView).first,
      matching: find.text('home'),
    );
    Future<void> hold(Finder place, LogicalKeyboardKey key) async {
      final finger = await tester.startGesture(tester.getCenter(place));
      await press(tester, key);
      await tester.pump(const Duration(milliseconds: 500));
      await finger.up();
      await tester.pumpAndSettle();
    }

    await hold(path.last, LogicalKeyboardKey.tab);
    expect(s.host.texts, ['/home']);
    await hold(find.text('/home>'), LogicalKeyboardKey.tab);
    await press(tester, LogicalKeyboardKey.tab);
    await hold(path.last, LogicalKeyboardKey.backspace);
    expect(s.host.texts, ['/home']);
  });

  testWidgets('the right button copies when it goes down', (tester) async {
    final s = Screen();
    await s.show(tester);
    for (final place in [find.text('/home>'), find.text('home').last]) {
      final button = await tester.startGesture(
        tester.getCenter(place),
        buttons: kSecondaryMouseButton,
        kind: PointerDeviceKind.mouse,
      );
      await press(tester, LogicalKeyboardKey.keyE, ctrl: true);
      expect(s.host.texts.removeLast(), '/home');
      await button.up();
      await tester.pumpAndSettle();
      expect(s.host.texts, isEmpty);
      expect(tester.testTextInput.isVisible, isTrue);
    }
  });

  testWidgets('another folder does not say that its location was copied', (
    tester,
  ) async {
    final s = Screen();
    await s.show(tester);
    final message = find.text('Location copied to clipboard');
    Future<void> copy() =>
        press(tester, LogicalKeyboardKey.keyC, ctrl: true, shift: true);
    await copy();
    expect(message, findsOneWidget);
    await press(tester, LogicalKeyboardKey.arrowDown);
    await press(tester, LogicalKeyboardKey.enter);
    expect(message, findsNothing);
    final slow = s.host.slowText = Completer<void>();
    await copy();
    await press(tester, LogicalKeyboardKey.backspace);
    slow.complete();
    await tester.pumpAndSettle();
    expect(s.host.texts, ['/home', '/home/Projects']);
    expect(message, findsNothing);
  });

  testWidgets('a copied location leaves the keys in the command line', (
    tester,
  ) async {
    final s = Screen();
    await s.show(tester);
    await press(tester, LogicalKeyboardKey.keyE, ctrl: true);
    await tester.enterText(find.byType(TextField), 'du -sh ');
    await tester.tap(
      find.text('/home>'),
      buttons: kSecondaryMouseButton,
      kind: PointerDeviceKind.mouse,
    );
    await tester.pumpAndSettle();
    expect(s.host.texts, ['/home']);
    expect(tester.testTextInput.isVisible, isTrue);
    expect(find.text('du -sh '), findsOneWidget);
  });

  testWidgets('a phone copies the location when the path is held', (
    tester,
  ) async {
    final s = Screen();
    s.settings.panels = [
      {
        'tabs': [const Location('/storage/emulated/0/Trip').toJson()],
      },
    ];
    await s.show(tester, size: const Size(384, 832), scale: 1.2);
    final path = find.text('Trip').last;
    for (final size in const [Size(384, 832), Size(590, 330)]) {
      tester.view.physicalSize = size;
      await tester.pumpAndSettle();
      await tester.longPress(path);
      await tester.pumpAndSettle();
      expect(s.host.texts.removeLast(), '/storage/emulated/0/Trip');
      expect(find.text('Location copied to clipboard'), findsOneWidget);
    }
    await tester.tap(path);
    await tester.pumpAndSettle();
    tester.view.viewInsets = const FakeViewPadding(bottom: 220);
    await tester.pump();
    expect(find.byType(TextField), findsOneWidget);
    expect(find.text('Location copied to clipboard'), findsNothing);
  });

  testWidgets('Enter in the path returns keys to the panel', (tester) async {
    final s = Screen();
    await s.show(tester);
    await press(tester, LogicalKeyboardKey.keyL, ctrl: true);
    await tester.enterText(find.byType(TextField).first, '/home/Projects');
    await tester.testTextInput.receiveAction(TextInputAction.done);
    await tester.pumpAndSettle();
    await press(tester, LogicalKeyboardKey.keyM, alt: true);
    expect(find.text('Main menu'), findsOneWidget);
  });

  testWidgets('adding a tab after hidden tabs reveals the selected tab', (
    tester,
  ) async {
    final s = Screen();
    s.settings.panels = [
      {
        'index': 2,
        'tabs': [for (var i = 1; i <= 6; i++) Location('/folder$i').toJson()],
      },
    ];
    await s.show(tester);
    final tabs = tester.widget<PanelView>(find.byType(PanelView).first).tabs;
    tabs.add(const Location('/visible'));
    await tester.pumpAndSettle();
    expect(find.text('visible').hitTestable(), findsNWidgets(2));
  });

  testWidgets(
    'a dismissed dialog and focus loss cannot trap the panel keyboard',
    (tester) async {
      final s = Screen();
      await s.show(tester);
      await press(tester, LogicalKeyboardKey.end);
      final panel = tester
          .widget<PanelView>(find.byType(PanelView).first)
          .panel;
      await tester.sendKeyEvent(LogicalKeyboardKey.f7);
      await tester.pump(const Duration(milliseconds: 16));
      await tester.pump(const Duration(milliseconds: 16));
      expect(find.text('New folder'), findsWidgets);
      await tester.sendKeyEvent(LogicalKeyboardKey.escape);
      await tester.pump(const Duration(milliseconds: 16));
      await tester.sendKeyEvent(LogicalKeyboardKey.f2);
      await tester.pump(const Duration(milliseconds: 16));
      await tester.pump(const Duration(milliseconds: 16));
      expect(panel.editing, 'notes.txt');
      expect(tester.testTextInput.editingState?['text'], 'notes.txt');
      FocusManager.instance.primaryFocus!.unfocus();
      await tester.pumpAndSettle();
      expect(panel.editing, isNull);
      await press(tester, LogicalKeyboardKey.keyL, ctrl: true);
      expect(panel.editingPath, isTrue);
      FocusManager.instance.primaryFocus!.unfocus();
      await tester.pumpAndSettle();
      expect(panel.editingPath, isFalse);
      await press(tester, LogicalKeyboardKey.arrowUp);
      expect(panel.current!.entry.name, 'data.csv');
      panel.edit();
      await tester.sendKeyEvent(LogicalKeyboardKey.escape);
      await tester.pumpAndSettle();
      expect(panel.editing, isNull);
    },
  );

  testWidgets('a selected document keeps its icon gap and complete extension', (
    tester,
  ) async {
    final s = Screen();
    s.client.entries = [file('budget.docx')];
    await s.show(tester);
    await press(tester, LogicalKeyboardKey.end);
    await press(tester, LogicalKeyboardKey.space);
    final check = tester.getTopRight(find.byIcon(Icons.check));
    expect(
      tester.getTopLeft(find.text('budget').first).dx - check.dx,
      closeTo(6, .1),
    );
    expect(
      tester
          .renderObject<RenderParagraph>(find.text('docx').first)
          .didExceedMaxLines,
      isFalse,
    );
  });

  testWidgets('pinned places show whole names, the rest is one click away', (
    tester,
  ) async {
    final s = Screen();
    s.settings.pinned.addAll([
      for (var i = 1; i <= 6; i++) Location('/home/Shared pictures $i'),
    ]);
    await s.show(tester);
    final first = find.text('Shared pictures 1');
    expect(
      tester.renderObject<RenderParagraph>(first).didExceedMaxLines,
      isFalse,
    );
    expect(find.text('Shared pictures 6'), findsNothing);
    await tester.tap(find.byIcon(Icons.more_horiz));
    await tester.pumpAndSettle();
    expect(find.text('/home/Shared pictures 6'), findsOneWidget);
  });

  testWidgets(
    'places start with Home, pins and connections and identify storage types',
    (tester) async {
      final s = Screen();
      s.settings.pinned.add(const Location('/home/Shared'));
      s.client.placeList.addAll([
        for (final (kind, path) in [
          ('root', '/'),
          ('disk', '/data'),
          ('network', '/media/net'),
          ('removable', '/media/Card'),
        ])
          Place.fromJson({'kind': kind, 'path': path}),
      ]);
      s.backend.peers['nas'] = const Connection(
        id: 'nas',
        name: 'My server',
        kind: ConnectionKind.easyfile,
        address: '192.0.2.5',
        path: '/data',
      );
      await s.show(tester, scale: 1.71);
      await press(tester, LogicalKeyboardKey.f2, alt: true);
      final order = [
        for (final name in ['Home', 'Shared', 'My server', 'File system'])
          tester.getCenter(find.text(name).last).dy,
      ];
      expect(order, orderedEquals([...order]..sort()));
      expect(find.text('192.0.2.5'), findsOneWidget);
      expect(find.byIcon(Icons.usb_outlined), findsOneWidget);
      expect(find.byIcon(Icons.lan_outlined).hitTestable(), findsOneWidget);
      await press(tester, LogicalKeyboardKey.arrowDown);
      await press(tester, LogicalKeyboardKey.enter);
      expect(s.backend.folders, {
        const Location('/home'),
        const Location('/home/Shared'),
      });

      s.backend.peers['nas'] = const Connection(
        id: 'nas',
        name: 'My server',
        kind: ConnectionKind.easyfile,
        address: '192.0.2.5',
        path: '/data',
        state: ConnectionState.online,
      );
      await press(tester, LogicalKeyboardKey.f2, alt: true);
      await tester.tap(find.text('Connections'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('My server').last);
      await tester.pumpAndSettle();
      expect(find.text('Connections'), findsNothing);
      expect(find.text('Choose a place'), findsNothing);
      expect(s.backend.folders, contains(const Location('/data', fs: 'nas')));
    },
  );

  testWidgets(
    'the path bar parent and root buttons keep the remote file system',
    (tester) async {
      final s = Screen();
      s.backend.peers['storage'] = const Connection(
        id: 'storage',
        name: 'Storage',
        kind: ConnectionKind.easyfile,
        address: 'storage',
        state: ConnectionState.online,
      );
      const folder = Location('/shared/files', fs: 'storage');
      s.settings.panels = [
        {},
        {
          'tabs': [folder.toJson()],
        },
      ];
      await s.show(tester);
      await tester.tap(find.widgetWithText(TextButton, '..').last);
      await tester.pumpAndSettle();
      expect(s.backend.folders, contains(folder.parent));
      await tester.tap(find.widgetWithText(TextButton, '/').last);
      await tester.pumpAndSettle();
      expect(s.backend.folders, {
        const Location('/home'),
        const Location('/', fs: 'storage'),
      });
      expect(
        tester
            .widget<TextButton>(find.widgetWithText(TextButton, '..').last)
            .onPressed,
        isNull,
      );
    },
  );
}
