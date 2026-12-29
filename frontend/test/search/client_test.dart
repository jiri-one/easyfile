import 'dart:convert';
import 'dart:io';

import 'package:easyfile/backend/client.dart';
import 'package:easyfile/backend/models.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  const query = SearchQuery(
    Location('/data', fs: 'nas'),
    text: TextMatch('řeka', words: true),
  );
  late HttpServer server;
  late BackendClient client;

  setUp(() async {
    final parent = await Directory(
      '${Directory.current.parent.path}/.ai/search',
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

  test('a rejected query fails before there is a stream', () async {
    final result = client.search(query);
    final request = await server.first;
    expect(request.method, 'POST');
    expect(request.uri.path, '/v1/search');
    expect(jsonDecode(await utf8.decoder.bind(request).join()), query.toJson());
    request.response
      ..statusCode = 400
      ..write('{"error":{"code":"invalid","message":"text: bad pattern"}}');
    await request.response.close();
    await expectLater(
      result,
      throwsA(
        isA<BackendError>().having(
          (e) => e.message,
          'message',
          'text: bad pattern',
        ),
      ),
    );
  });

  test('a match at the first byte retains its offset and the summary is skipped', () async {
    final result = client.search(query);
    final request = await server.first;
    await request.drain<void>();
    request.response.add(
      utf8.encode(
        '{"entry":{"name":"x","kind":"file","size":5,"modified":1,"mode":420},'
        '"path":"/data/x","line":1,"offset":0,"text":"řeka"}\n'
        '{"done":{"files":10,"unreadable":1}}\n',
      ),
    );
    await request.response.close();
    final found = await (await result).single;
    expect(found.path, '/data/x');
    expect(found.entry.name, 'x');
    expect(found.line, 1);
    expect(found.offset, 0);
    expect(found.text, 'řeka');
  });

  test(
    'cancelling while waiting for the first match closes the socket',
    () async {
      final result = client.search(query);
      final request = await server.first;
      await request.drain<void>();
      final socket = await request.response.detachSocket(writeHeaders: false);
      addTearDown(socket.destroy);
      socket.write('HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n');
      await socket.flush();
      final stream = await result;
      await stream.listen(null).cancel();
      await socket.drain<void>().timeout(const Duration(seconds: 2));
    },
  );
}
