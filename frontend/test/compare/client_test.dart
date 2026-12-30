import 'dart:convert';
import 'dart:io';

import 'package:easyfile/backend/client.dart';
import 'package:easyfile/backend/models.dart';
import 'package:flutter_test/flutter_test.dart';

import '../operations/harness.dart';
import 'fake.dart';

void main() {
  test(
    'compare streams differences, unreadable paths, progress and counts',
    () async {
      final parent = await Directory(
        '${Directory.current.parent.path}/.ai/compare',
      ).create(recursive: true);
      final dir = await parent.createTemp('socket-');
      addTearDown(() => dir.delete(recursive: true));
      final path = '${dir.path}/sock';
      final server = await HttpServer.bind(
        InternetAddress(path, type: InternetAddressType.unix),
        0,
      );
      addTearDown(() => server.close(force: true));
      final client = BackendClient(path);
      addTearDown(client.close);
      final stream = client.compare(
        const CompareQuery(left, right, content: true, leaveOut: '*.tmp'),
      );
      final request = await server.first;
      expect(request.method, 'POST');
      expect(request.uri.path, '/v1/compare');
      expect(jsonDecode(await utf8.decoder.bind(request).join()), {
        'left': left.toJson(),
        'right': right.toJson(),
        'content': true,
        'leaveOut': '*.tmp',
      });
      for (final event in [
        {
          'path': 'a/b',
          'left': entryJson('b'),
          'right': entryJson('b'),
          'newer': 'right',
        },
        {
          'path': 'notes',
          'left': entryJson('notes', kind: 'dir'),
          'tree': {'files': 10, 'dirs': 2, 'bytes': 15},
          'leftOut': true,
        },
        {
          'path': 'private',
          'side': 'left',
          'error': {'code': 'denied', 'message': 'oops'},
        },
        {
          'progress': {'files': 20, 'bytes': 37},
        },
        {
          'done': {'same': 8, 'left': 19, 'right': 9},
        },
      ]) {
        request.response.writeln(jsonEncode(event));
      }
      await request.response.close();
      final events = await (await stream).toList();
      expect((events[0] as Difference).newer, Side.right);
      final folder = events[1] as Difference;
      expect(folder.tree!.files, 10);
      expect(folder.leftOut, isTrue);
      expect((events[2] as Difference).error!.code, ErrorCode.denied);
      expect((events[2] as Difference).side, Side.left);
      expect((events[3] as CompareProgress).files, 20);
      expect((events[4] as CompareDone).same, 8);
    },
  );
}
