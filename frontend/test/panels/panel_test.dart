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

Future<void> showPanel(
  WidgetTester tester,
  PanelTabs tabs,
  ValueChanged<Command> run,
) async {
  await tester.pumpWidget(
    Services(
      backend: tabs.panel.backend,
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
              run: run,
              save: () {},
            ),
          ),
        ),
      ),
    ),
  );
  await tester.pumpAndSettle();
}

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
    await showPanel(tester, tabs, commands.add);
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

  testWidgets(
    'the next page is drawn once',
    (tester) async {
      final client = TestClient()
        ..entries = [for (var i = 0; i < 100; i++) file('$i')];
      final backend = TestBackend(client);
      final tabs = PanelTabs(backend, const Location('/home'), hidden: false);
      addTearDown(backend.dispose);
      addTearDown(tabs.dispose);
      await showPanel(tester, tabs, (_) {});
      tabs.panel.move(tabs.panel.turn!(true));
      await tester.pump();
      expect(find.text('0'), findsNothing);
      expect(tester.binding.hasScheduledFrame, false);
      await tester.pumpWidget(const SizedBox());
    },
    variant: const TargetPlatformVariant({
      TargetPlatform.android,
      TargetPlatform.linux,
    }),
    semanticsEnabled: false,
  );

  testWidgets('a screen reader distinguishes marked rows from the cursor', (
    tester,
  ) async {
    final backend = TestBackend(TestClient());
    final tabs = PanelTabs(backend, const Location('/home'), hidden: false);
    addTearDown(backend.dispose);
    addTearDown(tabs.dispose);
    await showPanel(tester, tabs, (_) {});
    await tester.longPress(find.text('notes'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('data'));
    await tester.pumpAndSettle();
    expect(
      tester.getSemantics(find.text('notes')),
      isSemantics(isSelected: true),
    );
    expect(
      tester.getSemantics(find.text('data')),
      isSemantics(hasSelectedState: true, isSelected: false),
    );
  });

  testWidgets('the panel shows escaped bytes and renames the original file', (
    tester,
  ) async {
    const name = 'item\u{10ff80}.\u{10ff81}';
    const folder = Location('/parent\u{10fffe}');
    final client = TestClient()..entries = [file(name)];
    final backend = TestBackend(client);
    final tabs = PanelTabs(backend, folder, hidden: false);
    addTearDown(backend.dispose);
    addTearDown(tabs.dispose);
    await showPanel(tester, tabs, (_) {});
    expect(find.text(r'parent\xfe'), findsWidgets);
    expect(find.text(r'item\x80'), findsOneWidget);
    expect(find.text(r'\x81'), findsOneWidget);
    await tester.tap(find.text(r'item\x80'));
    tabs.panel.edit();
    await tester.pumpAndSettle();
    expect(
      tester.widget<TextField>(find.byType(TextField)).controller!.text,
      name,
    );
    await tester.enterText(find.byType(TextField), 'new');
    await tester.testTextInput.receiveAction(TextInputAction.done);
    await tester.pumpAndSettle();
    expect(client.newPath, folder.child('new').path);
    tabs.panel.edit(path: true);
    await tester.pumpAndSettle();
    expect(find.text(r'/parent\xfe'), findsWidgets);
    await tester.testTextInput.receiveAction(TextInputAction.done);
    await tester.pumpAndSettle();
    expect(tabs.panel.folder, folder);
  });

  testWidgets('a vanished disk leaves no numbers behind', (tester) async {
    const disk = Location('/media/disk');
    final client = TestClient()
      ..space = Space(
        mount: disk.path,
        type: 'ext4',
        free: 512 << 20,
        total: 1 << 30,
      );
    final backend = TestBackend(client);
    final tabs = PanelTabs(backend, disk, hidden: false);
    addTearDown(backend.dispose);
    addTearDown(tabs.dispose);
    await showPanel(tester, tabs, (_) {});
    expect(find.textContaining('0 out of 3'), findsOneWidget);
    expect(find.textContaining('512'), findsOneWidget);

    client.errors[disk] = const BackendError(ErrorCode.notFound, '');
    tabs.panel.changed();
    await tester.pumpAndSettle();
    expect(find.text('Try again'), findsOneWidget);
    expect(find.textContaining('out of'), findsNothing);
    expect(find.textContaining('512'), findsNothing);

    client.errors.clear();
    await tester.tap(find.text('Try again'));
    await tester.pumpAndSettle();
    expect(find.textContaining('0 out of 3'), findsOneWidget);
    await tester.pumpWidget(const SizedBox());
  });

  testWidgets('free space names a file system only when it is known', (
    tester,
  ) async {
    for (final (type, text) in [
      ('ext4', 'on /media/disk [ext4]'),
      ('', 'on /media/disk'),
    ]) {
      final client = TestClient()
        ..space = Space(mount: '/media/disk', type: type, free: 1, total: 2);
      final backend = TestBackend(client);
      final tabs = PanelTabs(
        backend,
        const Location('/media/disk'),
        hidden: false,
      );
      addTearDown(backend.dispose);
      addTearDown(tabs.dispose);
      await showPanel(tester, tabs, (_) {});
      final line = tester.widget<Text>(find.textContaining('on /media/disk'));
      expect(line.data, endsWith(text));
      await tester.pumpWidget(const SizedBox());
    }
  });
}
