import 'package:easyfile/commands/bindings.dart';
import 'package:easyfile/commands/command.dart';
import 'package:easyfile/settings/settings.dart';
import 'package:easyfile/ui/ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import '../window/screen.dart';

void main() {
  test('every default shortcut has exactly one owner', () {
    final all = Command.values.expand((c) => c.defaults);
    expect(shortcuts(Settings()).length, all.length);
  });
  testWidgets(
    'the Czech layout uses the printed question mark, digits and plus',
    (tester) async {
      final screen = Screen();
      await screen.show(tester);
      await press(
        tester,
        LogicalKeyboardKey.equal,
        ctrl: true,
        shift: true,
        character: '+',
      );
      expect(screen.settings.zoom, 1.1);
      await press(tester, LogicalKeyboardKey.keyZ, ctrl: true, character: '0');
      expect(screen.settings.zoom, 1);
      await press(
        tester,
        LogicalKeyboardKey.slash,
        ctrl: true,
        shift: true,
        character: '?',
      );
      expect(find.text('Filter commands or keys'), findsOneWidget);
      await press(tester, LogicalKeyboardKey.escape);
      expect(find.text('Filter commands or keys'), findsNothing);
    },
  );
  testWidgets(
    'reassigning a key shows the previous command and stores only differences',
    (tester) async {
      final screen = Screen();
      await screen.show(tester);
      await press(tester, LogicalKeyboardKey.slash, ctrl: true, character: '?');
      await tester.enterText(find.byType(TextField).last, 'Reload');
      await tester.pumpAndSettle();
      await tester.testTextInput.receiveAction(TextInputAction.done);
      await tester.pumpAndSettle();
      Future<void> add() async {
        await tester.tap(find.text('Add shortcut'));
        await tester.pumpAndSettle();
        await press(tester, LogicalKeyboardKey.f5);
      }

      await add();
      expect(find.textContaining('assigned to “Copy”'), findsOneWidget);
      await tester.tap(find.text('Cancel'));
      await tester.pumpAndSettle();
      expect(screen.settings.keyBindings, isEmpty);
      await add();
      await tester.tap(find.text('Reassign'));
      await tester.pumpAndSettle();
      expect(screen.settings.keyBindings, {
        'reload': ['Ctrl+R', 'F5'],
        'copy': <String>[],
      });
      await tester.tap(find.text('Restore defaults'));
      await tester.pumpAndSettle();
      expect(screen.settings.keyBindings, {'copy': <String>[]});
      await press(tester, LogicalKeyboardKey.escape);
      await press(tester, LogicalKeyboardKey.escape);
      final old = screen.client.requests.length;
      await press(tester, LogicalKeyboardKey.keyR, ctrl: true);
      expect(screen.client.requests.length, old + 1);
    },
  );
  testWidgets('zoom follows Ctrl with equals and the numeric keypad', (
    tester,
  ) async {
    final screen = Screen();
    await screen.show(tester);
    await press(tester, LogicalKeyboardKey.equal, ctrl: true);
    expect(screen.settings.zoom, closeTo(1.1, .001));
    await press(tester, LogicalKeyboardKey.numpadAdd, ctrl: true);
    expect(screen.settings.zoom, closeTo(1.2, .001));
    await press(tester, LogicalKeyboardKey.numpadSubtract, ctrl: true);
    expect(screen.settings.zoom, closeTo(1.1, .001));
  });

  testWidgets('desktop commands and keys share a line at the large text size', (
    tester,
  ) async {
    final screen = Screen();
    await screen.show(tester, scale: 1.71);
    await press(tester, LogicalKeyboardKey.slash, ctrl: true, character: '?');
    final label = tester.getCenter(find.text('Move down'));
    final key = tester.getCenter(find.text('Down'));
    expect(key.dy, closeTo(label.dy, 1));
    expect(key.dx, greaterThan(label.dx));
    await press(tester, LogicalKeyboardKey.arrowDown);
    await tester.testTextInput.receiveAction(TextInputAction.done);
    await tester.pumpAndSettle();
    expect(find.byTooltip('Remove Down'), findsOneWidget);
  });

  testWidgets('page keys walk through the commands', (tester) async {
    await Screen().show(tester);
    await press(tester, LogicalKeyboardKey.slash, ctrl: true, character: '?');
    final current = find.byWidgetPredicate((w) => w is FileRow && w.current);
    final first = tester.getTopLeft(current);
    await press(tester, LogicalKeyboardKey.pageDown);
    expect(find.text('Move up'), findsNothing);
    expect(tester.getTopLeft(current), first);
    await press(tester, LogicalKeyboardKey.pageUp);
    expect(
      find.descendant(of: current, matching: find.text('Move up')),
      findsOneWidget,
    );
    await press(tester, LogicalKeyboardKey.tab);
    expect(Focus.of(tester.element(current)).hasFocus, isFalse);
  });
}
