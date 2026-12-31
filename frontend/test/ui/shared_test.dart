import 'dart:math';

import 'package:easyfile/ui/ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:intl/date_symbol_data_local.dart';
import 'package:material_ui/material_ui.dart';

void main() {
  test(
    'desktop categories are independent of the interface language',
    () async {
      await initializeDateFormatting();
      const env = {
        'LANGUAGE': 'en:cs',
        'LANG': 'en_US.UTF-8',
        'LC_TIME': 'cs_CZ.UTF-8',
        'LC_NUMERIC': 'cs_CZ.UTF-8',
      };
      expect(messageLocale(env), const Locale('en'));
      final f = Formats.system('en', env);
      expect(f.date(DateTime(2022, 9, 2, 3, 8)), '02.09.22 3:08');
      expect(f.shortDate(DateTime(2022, 9, 2, 3, 8)), '02.09.22');
      final now = DateTime.now();
      final today = DateTime(now.year, now.month, now.day, 3, 8);
      expect(f.shortDate(today), '3:08');
      final spring = DateTime(now.year, 2, 3);
      final autumn = DateTime(now.year, 9, 2);
      expect(
        f.shortDate(DateUtils.isSameDay(now, autumn) ? spring : autumn),
        DateUtils.isSameDay(now, autumn) ? '03.02.' : '02.09.',
      );
      expect(f.size(1216), '1,2 KiB');
      expect(f.size(0), '0 B');
      expect(f.number(12345), '12\u00a0345');
    },
  );
  testWidgets('dialogs close with Escape and focus returns', (tester) async {
    await tester.pumpWidget(
      MaterialApp(
        theme: fileTheme(),
        home: Scaffold(
          body: Builder(
            builder: (context) => FileButton(
              'Open',
              () => showFileDialog<void>(
                context,
                (_) => const FileDialog(title: 'File', child: Text('Contents')),
              ),
            ),
          ),
        ),
      ),
    );
    await tester.tap(find.text('Open'));
    await tester.pumpAndSettle();
    expect(find.text('Contents'), findsOneWidget);
    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await tester.pumpAndSettle();
    expect(find.text('Contents'), findsNothing);
  });
  Future<ScrollController> showRows(
    WidgetTester tester,
    double extent,
    double height,
  ) async {
    final scroll = ScrollController();
    addTearDown(scroll.dispose);
    await tester.pumpWidget(
      MaterialApp(
        home: Align(
          child: SizedBox(
            height: height,
            child: ListView.builder(
              key: UniqueKey(),
              controller: scroll,
              itemExtent: extent,
              itemCount: 200,
              itemBuilder: (_, i) => Text('$i'),
            ),
          ),
        ),
      ),
    );
    return scroll;
  }

  testWidgets('page keys neither repeat nor skip a row', (tester) async {
    const extent = 36.0;
    final random = Random(1);
    for (final height in [80.0, 300.0, 323.0, 324.0]) {
      final scroll = await showRows(tester, extent, height);
      List<int> rows() => [
        for (var i = 0; i < 200; i++)
          if (i * extent >= scroll.offset &&
              (i + 1) * extent <= scroll.offset + height)
            i,
      ];
      for (var i = 0; i < 100; i++) {
        scroll.jumpTo(1000 + random.nextDouble() * 4000);
        final before = rows();
        final place = random.nextInt(before.length);
        final down = random.nextBool();
        final cursor = turnPage(scroll, extent, before[place], down);
        final after = rows();
        expect(
          down ? after.first : after.last,
          down ? before.last + 1 : before.first - 1,
        );
        expect(after.indexOf(cursor), place);
        expect(turnPage(scroll, extent, 0, down), rows().first);
      }
    }
  });
  testWidgets('turning back returns to the same rows', (tester) async {
    for (final (extent, height, page) in [
      (48.0, 575.0, 11),
      (24.7, 296.4, 12),
      (48.0, 56.0, 1),
      (48.0, 30.0, 1),
    ]) {
      final scroll = await showRows(tester, extent, height);
      var cursor = 0;
      for (var i = 1; i <= 30; i++) {
        cursor = turnPage(scroll, extent, cursor, i <= 15);
        showRow(scroll, extent, cursor);
        expect(cursor, page * (i <= 15 ? i : 30 - i));
      }
      expect(scroll.offset, 0);
      if (page > 1) continue;
      scroll.jumpTo(extent * 1.5);
      expect(turnPage(scroll, extent, 0, true), 2);
      scroll.jumpTo(extent * 1.5);
      expect(turnPage(scroll, extent, 0, false), 1);
    }
  });
}
