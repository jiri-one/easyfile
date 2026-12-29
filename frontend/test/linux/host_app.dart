import 'dart:async';
import 'dart:io';

import 'package:easyfile/backend/client.dart';
import 'package:easyfile/backend/models.dart';
import 'package:easyfile/platform/host.dart';
import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

void check(bool ok, String message) {
  if (!ok) throw StateError(message);
}

Future<void> main() async {
  WidgetsFlutterBinding.ensureInitialized();
  runApp(const SizedBox());
  try {
    await exercise().timeout(const Duration(seconds: 25));
  } catch (error, stack) {
    stderr.writeln('$error\n$stack');
    exit(1);
  }
}

Future<void> exercise() async {
  final root = Platform.environment['EASYFILE_TEST_ROOT']!;
  check(
    Platform.environment['HOME'] == root &&
        Platform.environment['XDG_CONFIG_HOME'] == '$root/config',
    'Private test session required',
  );
  final host = await createHost();
  check(
    host.font.value == (family: 'Liberation Sans', size: 24.0),
    'Wrong desktop font: ${host.font.value}',
  );
  final legacy = Location('$root/legacy-\u{10ffff}');
  try {
    await host.openTerminal(legacy, terminal: '$root/missing');
    throw StateError('Missing terminal started');
  } on PlatformException catch (error) {
    check(error.code == 'not_found', 'Terminal fallback failed');
  }
  await host.openTerminal(legacy, terminal: '$root/terminal');
  await host.openTerminal(
    legacy,
    terminal: '$root/terminal',
    command: 'echo "a b"',
  );
  final folders = host.requestedFolders.take(3).toList();
  final socket = await host.startBackend();
  final client = BackendClient(socket);
  check((await client.info()).home == root, 'Wrong backend');
  client.close();
  final pid = await File('$root/pid').readAsString();
  check(
    await host.startBackend() == socket &&
        await File('$root/pid').readAsString() == pid,
    'Backend restarted unnecessarily',
  );
  await File('$root/upgrade').create();
  await host.startBackend();
  check(
    await File('$root/pid').readAsString() != pid,
    'Stale backend still running',
  );
  await File('$root/installed').create();
  await File('$root/upgrade').delete();
  Process.killPid(int.parse((await File('$root/pid').readAsString()).trim()));
  while (await FileSystemEntity.type(socket) != FileSystemEntityType.notFound) {
    await Future<void>.delayed(const Duration(milliseconds: 10));
  }
  await host.startBackend();
  check(await File('$root/started').exists(), 'Installed unit was skipped');
  final next = await Process.run(Platform.resolvedExecutable, ['$root/third']);
  check(next.exitCode == 0, 'Secondary launch failed');
  check(
    (await folders).join('|') == '$root/first|$root/second|$root/third',
    'Folders out of order',
  );
  final program = (await host.allPrograms()).firstWhere(
    (p) => p.id == 'record.desktop',
  );
  await host.setDefaultProgram('text/plain', program);
  check(
    (await host.programsFor('text/plain')).first.id == program.id,
    'Default missing',
  );
  final path = "$root/č ' #\u{10ffb4}.txt";
  await File(path).create();
  final encoded = path.replaceAll('\u{10ffb4}', '\u{10ff00}\u{10ffb4}');
  final files = [Location(encoded)];
  await host.open(client, files, program: program);
  await host.copyFiles(client, (files: files, cut: true));
  check(
    (await host.pasteFiles())!.files.single == files.single,
    'Clipboard mismatch',
  );
  for (final cut in [true, false]) {
    final other = await Process.start('$root/clipboard', [
      path,
      if (!cut) 'uri',
    ]);
    try {
      check((await other.stdout.first).isNotEmpty, 'Clipboard owner failed');
      final pasted = await host.pasteFiles();
      check(
        pasted?.cut == cut && pasted!.files.single.path == encoded,
        'Other clipboard',
      );
    } finally {
      other.kill();
      await other.exitCode;
    }
  }
  check(
    (await File('$root/opened').readAsString()).trim() == path,
    'Wrong program argument',
  );
  await host.closeWindow();
}
