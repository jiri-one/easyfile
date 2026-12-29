import 'package:easyfile/backend/models.dart';
import 'package:easyfile/commands/command.dart';
import 'package:easyfile/l10n/app_localizations.dart';
import 'package:easyfile/panels/panel.dart';
import 'package:easyfile/panels/tabs.dart';
import 'package:easyfile/services.dart';
import 'package:easyfile/settings/settings.dart';
import 'package:easyfile/ui/ui.dart';
import 'package:flutter/gestures.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'fakes.dart';

void main() {
  testWidgets('pointer gestures, tabs, path edit and inline rename', (
    tester,
  ) async {
    final client = TestClient();
    final backend = TestBackend(client);
    final tabs = PanelTabs(backend, const Location('/home'), hidden: false);
    addTearDown(backend.dispose);
    addTearDown(tabs.dispose);
    final commands = <Command>[];
    await tester.pumpWidget(
      Services(
        backend: backend,
        host: TestHost(),
        settings: Settings(),
        child: MaterialApp(
          theme: fileTheme(),
          localizationsDelegates: AppLocalizations.localizationsDelegates,
          home: Scaffold(
            body: ListenableBuilder(
              listenable: tabs,
              builder: (context, _) => PanelView(
                tabs: tabs,
                active: true,
                activate: () {},
                places: Command.placesLeft,
                run: commands.add,
                save: () {},
              ),
            ),
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('notes'), findsOneWidget);
    expect(find.text('txt'), findsOneWidget);
    await tester.tap(find.text('notes'));
    expect(tabs.panel.cursor, 3);
    await tester.tap(find.text('notes'));
    expect(commands.last, Command.open);
    await tester.sendKeyDownEvent(LogicalKeyboardKey.controlLeft);
    await tester.tap(find.text('data'));
    await tester.sendKeyUpEvent(LogicalKeyboardKey.controlLeft);
    expect(tabs.panel.selected, {'data.csv'});
    await tester.tap(find.text('notes'), buttons: kSecondaryMouseButton);
    expect(commands.last, Command.fileMenu);
    await tester.tap(find.text('Projects'), buttons: kMiddleMouseButton);
    await tester.pumpAndSettle();
    expect(tabs.count, 2);
    expect(tabs.panel.folder.path, '/home/Projects');
    tabs.panel.edit(path: true);
    await tester.pumpAndSettle();
    await tester.enterText(find.byType(TextField), '/work');
    await tester.testTextInput.receiveAction(TextInputAction.done);
    await tester.pumpAndSettle();
    expect(tabs.panel.folder.path, '/work');
    tabs.panel.move(3);
    tabs.panel.edit();
    await tester.pumpAndSettle();
    await tester.enterText(find.byType(TextField), 'report.txt');
    await tester.testTextInput.receiveAction(TextInputAction.done);
    await tester.pumpAndSettle();
    expect(client.newPath, '/work/report.txt');
    expect(tabs.panel.current!.entry.name, 'report.txt');
    await tester.pumpWidget(const SizedBox());
  });
}
