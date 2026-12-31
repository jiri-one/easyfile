import 'package:flutter/gestures.dart' show PointerScrollEvent;
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import '../panels/fakes.dart';
import 'screen.dart';

void main() {
  final names = [
    for (var i = 10; i < 90; i++) '$i ${'very long name ' * 8}end.mkv',
  ];
  Finder row(String name) =>
      find.text(name.substring(0, name.lastIndexOf('.'))).first;
  Finder whole(List<String> names) => find.byWidgetPredicate(
    (widget) => widget is Text && names.contains(widget.data),
  );

  testWidgets('a mouse that rests on a cut name shows all of it', (
    tester,
  ) async {
    final extension = '2.${'extension' * 4}';
    final files = ['1.txt', extension, ...names];
    final s = Screen();
    s.client.entries = [for (final name in files) file(name)];
    await s.show(tester);
    final mouse = await addMouse(tester);
    final shown = whole(files);
    for (final (name, count) in [('1.txt', 0), (extension, 1), (names[2], 1)]) {
      await mouse.moveTo(tester.getCenter(row(name)));
      await rest(tester);
      expect(shown, findsNWidgets(count));
      expect(find.text(name), findsNWidgets(count));
    }
    expect(find.bySemanticsLabel(names[2]), findsNothing);
    await press(tester, LogicalKeyboardKey.arrowDown);
    expect(shown, findsNothing);
    await mouse.moveBy(const Offset(9, 0));
    await rest(tester);
    expect(find.text(names[2]), findsOneWidget);
  });

  testWidgets('a whole name waits for the mouse and never for a fade', (
    tester,
  ) async {
    const name = 'a rather long name.txt';
    final shown = find.text(name);
    final s = Screen();
    s.client.entries = [file(name)];
    await s.show(tester);
    await press(tester, LogicalKeyboardKey.keyR, character: 'r');
    final mouse = await addMouse(tester);
    await mouse.moveTo(tester.getCenter(find.byIcon(Icons.menu)));
    await tester.pumpAndSettle();
    expect(find.textContaining('Main menu'), findsOneWidget);
    final place = tester.getTopLeft(row(name));
    Future<void> show() async {
      for (var x = 9.0; x < 99; x += 9) {
        await mouse.moveTo(place + Offset(x, 9));
        await tester.pump(const Duration(milliseconds: 499));
        expect(shown, findsNothing);
      }
      await tester.pump(const Duration(milliseconds: 1));
      await tester.pump();
      expect(shown, findsOneWidget);
      expect(tester.binding.hasScheduledFrame, isFalse);
    }

    await show();
    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await tester.pump();
    expect(shown, findsNothing);
    expect(find.text('r'), findsNothing);

    await show();
    tester.view.physicalSize = const Size(1600, 825);
    await tester.pumpAndSettle();
    expect(row(name), findsOneWidget);
    expect(shown, findsNothing);
    await mouse.moveTo(Offset.zero);
    await tester.pump();
    await mouse.moveTo(place);
    await tester.pump(const Duration(milliseconds: 500));
    expect(tester.binding.hasScheduledFrame, isFalse);

    tester.view.physicalSize = const Size(1100, 825);
    await mouse.moveTo(Offset.zero);
    await tester.pumpAndSettle();
    await mouse.moveTo(place);
    await mouse.down(place);
    await mouse.up();
    await rest(tester);
    expect(shown, findsNothing);
  }, semanticsEnabled: false);

  testWidgets('names that scroll under a resting mouse stay cut', (
    tester,
  ) async {
    final s = Screen();
    s.client.entries = [for (final name in names) file(name)];
    await s.show(tester);
    final mouse = await addMouse(tester);
    final shown = whole(names);
    var place = tester.getCenter(row(names[5]));
    for (final scroll in <Future<void> Function()>[
      () => tester.sendKeyEvent(LogicalKeyboardKey.pageDown),
      () => tester.sendEventToBinding(
        PointerScrollEvent(position: place, scrollDelta: const Offset(0, 72)),
      ),
    ]) {
      place += const Offset(9, 0);
      await mouse.moveTo(place);
      await rest(tester);
      expect(shown, findsOneWidget);
      await scroll();
      await tester.pump();
      expect(shown, findsNothing);
      await rest(tester);
      expect(shown, findsNothing);
    }
  });

  testWidgets('a low row shows its whole name only on the name', (
    tester,
  ) async {
    final s = Screen();
    s.client.entries = [file(names.first)];
    await s.show(tester, size: const Size(384, 832));
    final mouse = await addMouse(tester);
    for (final (part, count) in [('10 B', 1), (names.first, 2)]) {
      await mouse.moveTo(tester.getCenter(find.text(part)));
      await rest(tester);
      expect(find.text(names.first), findsNWidgets(count));
    }
  });
}
