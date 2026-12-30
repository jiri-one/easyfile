import 'dart:convert';
import 'dart:io';

import 'package:easyfile/backend/client.dart';
import 'package:easyfile/backend/models.dart';
import 'package:flutter_test/flutter_test.dart';

import '../operations/harness.dart';
import 'fake.dart';

void main() {
  late HttpServer server;
  late BackendClient client;

  setUp(() async {
    final parent = await Directory(
      '${Directory.current.parent.path}/.ai/compare',
    ).create(recursive: true);
    final dir = await parent.createTemp('socket-');
    addTearDown(() => dir.delete(recursive: true));
    final path = '${dir.path}/sock';
    server = await HttpServer.bind(
      InternetAddress(path, type: InternetAddressType.unix),
      0,
    );
    addTearDown(() => server.close(force: true));
    client = BackendClient(path);
    addTearDown(client.close);
  });

  test('a job exceeding the byte limit fails before upload', () async {
    final source = left.child('ž' * 2048);
    final spec = JobSpec(
      kind: JobKind.sync,
      base: left,
      dest: right,
      sources: List.filled(16384, source),
    );
    client.close();
    await expectLater(
      client.start(spec),
      throwsA(
        isA<BackendError>().having((e) => e.code, 'code', ErrorCode.tooLarge),
      ),
    );
  });

  for (final (name, request, body, code) in [
    (
      'compare',
      () => client.compare(const CompareQuery(left, right)),
      '404 page not found\n',
      ErrorCode.updateNeeded,
    ),
    (
      'info',
      () => client.info(),
      '404 page not found\n',
      ErrorCode.updateNeeded,
    ),
    ('read', () => client.read(left), '', ErrorCode.updateNeeded),
    (
      'events',
      () => client.events(),
      '404 page not found',
      ErrorCode.updateNeeded,
    ),
    (
      'stat',
      () => client.stat(left),
      '{"error":{"code":"not_found","message":"gone"}}',
      ErrorCode.notFound,
    ),
  ]) {
    test(
      'a 404 on $name distinguishes a missing endpoint from a missing file',
      () async {
        final result = expectLater(
          request(),
          throwsA(isA<BackendError>().having((e) => e.code, 'code', code)),
        );
        final incoming = await server.first;
        await incoming.drain<void>();
        incoming.response
          ..statusCode = 404
          ..write(body);
        await incoming.response.close();
        await result;
      },
    );
  }

  test(
    'compare streams differences, unreadable paths, progress and counts',
    () async {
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
