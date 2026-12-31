import 'package:easyfile/settings/settings.dart';
import 'package:easyfile/settings/settings_page.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import '../operations/harness.dart';

void main() {
  testWidgets('check marks grow with the text', (tester) async {
    final backend = Live(FakeClient());
    Future<double> height(double scale) async {
      final context = await mount(tester, backend, scale: scale);
      showSettings(context);
      await tester.pumpAndSettle();
      final height = tester
          .getSize(find.byIcon(Icons.check_box_outlined).first)
          .height;
      await tester.sendKeyEvent(LogicalKeyboardKey.escape);
      await tester.pumpAndSettle();
      return height;
    }

    final initial = await height(1);
    expect(await height(1.8), closeTo(initial * 1.8, 1));
  });

  testWidgets(
    'Escape discards the dialog and saving commits the selected settings',
    (tester) async {
      final settings = Settings();
      final context = await mount(
        tester,
        Live(FakeClient()),
        settings: settings,
      );
      showSettings(context);
      await tester.pumpAndSettle();
      await tester.tap(find.textContaining('Ask before'));
      await tester.sendKeyEvent(LogicalKeyboardKey.escape);
      await tester.pumpAndSettle();
      expect(settings.confirmTrash, isTrue);
      showSettings(context);
      await tester.pumpAndSettle();
      await tester.tap(find.textContaining('Ask before'));
      await tester.tap(find.textContaining('Delete permanently'));
      await tester.tap(find.textContaining('Run jobs one after another'));
      await tester.tap(find.text('Ask the first time'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('ABC'));
      await tester.pumpAndSettle();
      await tester.ensureVisible(find.byIcon(Icons.add));
      await tester.tap(find.byIcon(Icons.add));
      await tester.ensureVisible(find.text('Show status line'));
      await tester.tap(find.text('Show status line'));
      await tester.enterText(find.byType(TextField), 'terminal');
      await tester.testTextInput.receiveAction(TextInputAction.done);
      await tester.pumpAndSettle();
      expect(settings.confirmTrash, isFalse);
      expect(settings.deletePermanently, isTrue);
      expect(settings.queue, isTrue);
      expect(settings.showStatus, isFalse);
      expect(settings.editor?.id, 'abc');
      expect(settings.terminal, 'terminal');
      expect(settings.zoom, 1.1);
    },
  );

  testWidgets(
    'opens the shared shortcut editor and respects remapped delete keys',
    (tester) async {
      final settings = Settings()..keyBindings['delete'] = ['Alt+F8'];
      final context = await mount(
        tester,
        Live(FakeClient()),
        settings: settings,
      );
      showSettings(context);
      await tester.pumpAndSettle();
      expect(find.textContaining('Alt+F8'), findsOneWidget);
      await tester.tap(find.textContaining('Keyboard shortcuts'));
      await tester.pumpAndSettle();
      expect(find.text('Filter commands or keys'), findsOneWidget);
    },
  );
}
