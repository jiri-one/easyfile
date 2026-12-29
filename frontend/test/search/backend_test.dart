import 'dart:io';

import 'package:easyfile/backend/client.dart';
import 'package:easyfile/backend/models.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  final binary = Platform.environment['EASYFILE_TEST_BACKEND'];
  test(
    'the Go backend accepts the dialog query and reports the original offset',
    () async {
      final parent = await Directory(
        '${Directory.current.parent.path}/.ai/search',
      ).create(recursive: true);
      final dir = await parent.createTemp('live-');
      addTearDown(() => dir.delete(recursive: true));
      final root = dir.path;
      final socket = '$root/sock';
      final server = await Process.start(
        binary!,
        [
          'serve',
          '--socket',
          socket,
          '--state',
          '$root/state',
          '--config',
          '$root/config',
        ],
        environment: {
          'HOME': root,
          'XDG_RUNTIME_DIR': root,
          'XDG_DATA_HOME': root,
        },
        includeParentEnvironment: false,
      );
      addTearDown(() async {
        server.kill();
        await server.exitCode;
      });
      for (var i = 0; i < 200; i++) {
        if (await FileSystemEntity.type(socket) !=
            FileSystemEntityType.notFound) {
          break;
        }
        await Future<void>.delayed(const Duration(milliseconds: 20));
      }
      final client = BackendClient(socket);
      addTearDown(client.close);
      final folder = Location('$root/data');
      final file = folder.child('nested').child('Přehled.txt');
      await File(file.path).create(recursive: true);
      await File(file.path).writeAsString('čtení\nfirst ŘEKA here\n');
      final results = await client.search(
        SearchQuery(
          folder,
          name: const TextMatch('prehled'),
          text: const TextMatch(r'ř.k[a-z]', regexp: true, words: true),
          extensions: const ['TXT'],
          size: (min: 1, max: 1024),
        ),
      );
      final hit = await results.single;
      expect(hit.path, file.path);
      expect(hit.entry.name, file.name);
      expect(hit.text, 'first ŘEKA here');
      expect(hit.line, 2);
      expect(hit.offset, 14);
      await expectLater(
        client.search(
          SearchQuery(folder, name: const TextMatch('(', regexp: true)),
        ),
        throwsA(
          isA<BackendError>().having(
            (e) => e.message,
            'field',
            startsWith('name: '),
          ),
        ),
      );
    },
    skip: binary == null
        ? 'Set EASYFILE_TEST_BACKEND to a local test binary.'
        : false,
  );
}
