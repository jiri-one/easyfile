import 'dart:io';

import 'package:easyfile/app.dart';
import 'package:easyfile/platform/host.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:integration_test/integration_test.dart';
import 'package:material_ui/material_ui.dart';

import 'driver.dart';

const root = '/storage/emulated/0/EasyFileTest/e2e';

Future<void> tap(String label, {bool icon = false, bool hold = false}) async {
  final target =
      (icon
              ? find.byTooltip(RegExp('^${RegExp.escape(label)}'))
              : find.text(label))
          .hitTestable();
  await until('tap $label', () => target.evaluate().isNotEmpty);
  if (hold) {
    await screen.longPress(target.last);
  } else {
    await screen.tap(target.last);
  }
  await screen.pump();
}

Future<void> menu(String action) async {
  await tap('Main menu', icon: true);
  await tap(action);
}

Future<void> copy(String name) async {
  await tap(name, hold: true);
  await see('1 out of');
  await tap('Copy', icon: true);
  await tap('Copy');
}

Future<void> localFiles() async {
  await see('left');
  await tap('Right', icon: true);
  await tap('right');
  await see('0 out of 0');
  await tap('Left', icon: true);
  await tap('left');
  await see('memo.txt');
  await tap('New folder', icon: true);
  await type('box');
  await tap('Create');
  await until('box created', Directory('$root/left/box').existsSync);
  await see('0 out of 2');
  File('$root/left/box/message.txt').writeAsStringSync('phone');
  await copy('memo.txt');
  await contents(File('$root/right/memo.txt'), 'first');
  File('$root/left/memo.txt').writeAsStringSync('second copy');
  await see('0 out of 2');
  await copy('memo.txt');
  await tap('2 Keep both');
  await tap('Apply');
  await contents(File('$root/right/memo (2).txt'), 'second copy');
  await contents(File('$root/right/memo.txt'), 'first');
  await tap('Right', icon: true);
  await see('memo (2).txt');
  await tap('memo.txt', hold: true);
  await see('1 out of 2');
  await tap('Rename', icon: true);
  await type('renamed.txt');
  await keyboard.receiveAction(TextInputAction.done);
  final renamed = File('$root/right/renamed.txt');
  await contents(renamed, 'first');
  await see('0 out of 2');
  await tap('renamed.txt', hold: true);
  await see('1 out of 2');
  await tap('Delete', icon: true);
  await tap('Move to trash');
  await until(
    'file in trash',
    () => !renamed.existsSync() && find.text('renamed.txt').evaluate().isEmpty,
  );
  final trashed = File('$root/.Trash-easyfile/files/renamed.txt');
  await contents(trashed, 'first');
  await menu('Undo');
  await contents(renamed, 'first');
  await see('renamed.txt');
  check(!trashed.existsSync(), 'empty trash after undo');
}

Future<void> computer(List<String> link) async {
  await menu('Connections');
  await tap('Add connection');
  await type(link.first);
  await screen.tap(
    find.byWidgetPredicate(
      (w) => w is TextField && w.decoration?.labelText == 'Pairing code',
    ),
  );
  await screen.pump();
  await type(link.last);
  await tap('Connect');
  await copy('desktop');
  await contents(File('$root/left/desktop/note.txt'), 'computer');
  await tap('Left', icon: true);
  await see('desktop');
  await copy('box');
  await tap('Right', icon: true);
  await see('box');
  await menu(access);
  await see(showCode);
  await tap(allow);
  await until('access disabled', () => find.text(showCode).evaluate().isEmpty);
  await tap(allow);
  await tap(showCode);
  final code = await pairingCode();
  final address = screen
      .widget<Text>(find.textContaining(RegExp(r'^127\.0\.0\.1:')))
      .data!;
  File('$root/.code').writeAsStringSync('$address\n$code');
  debugPrint('Copy to EasyFile by API');
  await contents(File('$root/left/sent.txt'), 'from API');
  await see(showCode);
  await tap(allow);
  await until('access disabled', () => find.text(showCode).evaluate().isEmpty);
  await tap('Close');
  await tap('Left', icon: true);
  await see('memo.txt');
  await see('sent.txt');
}

void main() {
  IntegrationTestWidgetsFlutterBinding.ensureInitialized();
  testWidgets('phone and computer', (tester) async {
    tester.platformDispatcher.localesTestValue = [const Locale('en')];
    screen = tester;
    keyboard.register();
    final host = await createHost();
    check(host.configFolder.contains('one.jiri.easyfile.e2e/'), 'test APK');
    debugPrint('Grant EasyFile test access');
    await until('file permission', host.hasStorageAccess);
    final link = File('$root/.link').readAsLinesSync();
    for (final dir in ['left', 'right']) {
      Directory('$root/$dir').createSync();
    }
    File('$root/left/memo.txt').writeAsStringSync('first');
    try {
      await tester.pumpWidget(EasyFile(host));
      await localFiles();
      await computer(link);
    } catch (_) {
      await screenshot('$root/failure.png');
      rethrow;
    }
  });
}
