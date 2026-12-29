import 'package:easyfile/backend/models.dart';
import 'package:easyfile/panels/panel.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';

import '../panels/fakes.dart';
import 'screen.dart';

void main() {
  testWidgets(
    'typing narrows the active panel immediately and keeps failed prefixes visible',
    (tester) async {
      final s = Screen();
      s.client.entries = [
        file('aPavel'),
        file('Pavel'),
        file('Přehled'),
        file('ŘÁD'),
      ];
      await s.show(tester);
      final views = tester
          .widgetList<PanelView>(find.byType(PanelView))
          .toList();
      final left = views.first.tabs.panel;
      final right = views.last.tabs.panel;
      await press(tester, LogicalKeyboardKey.tab);
      await press(tester, LogicalKeyboardKey.keyP, character: 'p');
      expect(left.onParent, isTrue);
      expect(right.current!.entry.name, 'Pavel');
      expect(find.text('p'), findsOneWidget);
      await press(tester, LogicalKeyboardKey.keyR, character: 'R');
      expect(right.current!.entry.name, 'Přehled');
      expect(find.text('pR'), findsOneWidget);
      await press(tester, LogicalKeyboardKey.keyX, character: 'x');
      expect(right.current!.entry.name, 'Přehled');
      expect(find.text('pRx'), findsOneWidget);
      expect(find.text('No match'), findsOneWidget);
      await press(tester, LogicalKeyboardKey.backspace);
      expect(find.text('pR'), findsOneWidget);
      await press(tester, LogicalKeyboardKey.escape);
      expect(find.text('pR'), findsNothing);
      await press(tester, LogicalKeyboardKey.digit5, character: 'ř');
      expect(right.current!.entry.name, 'ŘÁD');
    },
  );
  testWidgets(
    'Czech number row and AltGr digits search instead of opening pins',
    (tester) async {
      final s = Screen();
      s.settings.pinned.add(const Location('/pin'));
      s.client.entries = [
        file('ESCRZ1.txt'),
        file('ěščřž2.txt'),
        file('ESCRZ3.txt'),
      ];
      await s.show(tester);
      const chars = 'ěščřž';
      const keys = [
        LogicalKeyboardKey.digit2,
        LogicalKeyboardKey.digit3,
        LogicalKeyboardKey.digit4,
        LogicalKeyboardKey.digit5,
        LogicalKeyboardKey.digit6,
      ];
      for (var i = 0; i < chars.length; i++) {
        await press(tester, keys[i], character: chars[i]);
        expect(find.text(chars.substring(0, i + 1)), findsOneWidget);
      }
      await tester.sendKeyDownEvent(LogicalKeyboardKey.altRight);
      await press(tester, LogicalKeyboardKey.digit1, character: '1');
      await tester.sendKeyUpEvent(LogicalKeyboardKey.altRight);
      expect(find.text('ěščřž1'), findsOneWidget);
      expect(s.backend.folders, {const Location('/home')});
      await press(tester, LogicalKeyboardKey.enter);
      expect(s.host.opened!.single.name, 'ESCRZ1.txt');
    },
  );
}
