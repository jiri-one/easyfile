import 'dart:io';

import 'package:easyfile/backend/client.dart';
import 'package:easyfile/backend/models.dart';
import 'package:easyfile/viewer/reader.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  const executable = String.fromEnvironment('EASYFILE_BACKEND');
  if (executable.isEmpty) return;
  late BackendClient client;
  late Directory root;

  setUp(() async {
    final parent = await Directory(
      '${Directory.current.parent.path}/.ai/dialogs',
    ).create(recursive: true);
    root = await parent.createTemp('run-');
    addTearDown(() => root.delete(recursive: true));
    final socket = '${root.path}/sock';
    final process = await Process.start(
      executable,
      [
        'serve',
        '--socket',
        socket,
        '--state',
        '${root.path}/state',
        '--config',
        '${root.path}/config',
      ],
      environment: {
        'HOME': root.path,
        'XDG_DATA_HOME': root.path,
        'XDG_RUNTIME_DIR': root.path,
      },
      includeParentEnvironment: false,
    );
    client = BackendClient(socket);
    addTearDown(() async {
      client.close();
      process.kill();
      await process.exitCode;
    });
    for (var i = 0; i < 100; i++) {
      if (await FileSystemEntity.type(socket) !=
          FileSystemEntityType.notFound) {
        return;
      }
      await Future<void>.delayed(const Duration(milliseconds: 20));
    }
    fail('Backend did not start');
  });

  test(
    'viewer reads a split character and both ends over the Unix socket',
    () async {
      final file = await File('${root.path}/test')
          .writeAsString('${'x' * 65535}žluťoučký\n${'a' * 1048576}\nkonec');
      final location = Location(file.path);
      final entry = (await client.stat(location)).entry;
      final reader = FileReader(client, (location: location, entry: entry));
      expect(await reader.detect(), ViewMode.utf8);
      expect(
        await reader.find('žluťoučký', 0, ViewMode.utf8, () => false),
        65535,
      );
      final end = await reader.page(
        entry.size,
        ViewMode.utf8,
        80,
        20,
        before: true,
      );
      expect(end.last.text, 'konec');
      await file.delete();
      await expectLater(
        reader.refresh(),
        throwsA(
          isA<BackendError>().having((e) => e.code, 'code', ErrorCode.notFound),
        ),
      );
    },
  );
}
