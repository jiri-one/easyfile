import 'dart:io';

import 'package:easyfile/backend/client.dart';
import 'package:easyfile/backend/models.dart';
import 'package:flutter_test/flutter_test.dart';

import '../backend/service.dart';

void main() {
  test(
    'the Go backend accepts the dialog query and reports the original offset',
    () async {
      final service = Service();
      addTearDown(service.dispose);
      await service.start();
      final client = BackendClient(service.socket);
      addTearDown(client.close);
      final folder = Location('${service.home.path}/data');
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
    skip: Service.skip,
  );
}
