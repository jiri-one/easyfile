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
}
