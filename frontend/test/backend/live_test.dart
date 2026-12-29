import 'dart:async';
import 'dart:io';

import 'package:easyfile/backend/backend.dart';
import 'package:easyfile/backend/client.dart';
import 'package:easyfile/backend/models.dart';
import 'package:flutter_test/flutter_test.dart';

Future<void> _until(bool Function() condition) async {
  for (var i = 0; i < 200; i++) {
    if (condition()) return;
    await Future<void>.delayed(const Duration(milliseconds: 25));
  }
  fail('Timed out waiting for the local backend');
}

void main() {
  for (final method in ['list', 'size']) {
    test('cancel $method after the response headers', () async {
      const timeout = Duration(seconds: 2);
      final temp = await Directory.systemTemp.createTemp('easyfile-');
      addTearDown(() => temp.delete(recursive: true));
      final path = '${temp.path}/s';
      final server = await HttpServer.bind(
        InternetAddress(path, type: InternetAddressType.unix),
        0,
      );
      addTearDown(() => server.close(force: true));
      final client = BackendClient(path);
      addTearDown(client.close);
      final incoming = server.first;
      final cancel = Completer<void>();
      const home = Location('/home');
      final result = method == 'list'
          ? client.list(home, abort: cancel.future)
          : client.size(home, abort: cancel.future);
      final request = await incoming.timeout(timeout);
      await request.drain<void>();
      final socket = await request.response.detachSocket(writeHeaders: false);
      addTearDown(socket.destroy);
      socket.write('HTTP/1.1 200 OK\r\nContent-Length: 100\r\n\r\n{');
      await socket.flush();
      await Future<void>.delayed(const Duration(milliseconds: 100));
      cancel.complete();
      await expectLater(result.timeout(timeout), throwsA(isA<HttpException>()));
      await socket.drain<void>().timeout(timeout);
    });
  }

  final binary = Platform.environment['EASYFILE_TEST_BACKEND'];
  test(
    'Unix socket file operations, folder watches and reconnect after restart',
    () async {
      final home = await Directory.systemTemp.createTemp('easyfile-');
      final root = home.path;
      final socket = '$root/backend.sock';
      Process? server;
      Future<void> start() async {
        server = await Process.start(
          binary!,
          [
            'serve',
            '--socket',
            socket,
            '--config',
            '$root/config',
            '--state',
            '$root/state',
          ],
          includeParentEnvironment: false,
          environment: {
            'HOME': root,
            'XDG_DATA_HOME': '$root/data',
            'XDG_RUNTIME_DIR': root,
          },
        );
        await _until(
          () =>
              FileSystemEntity.typeSync(socket) !=
              FileSystemEntityType.notFound,
        );
      }

      Future<void> stop() async {
        final process = server;
        if (process == null) return;
        process.kill();
        await process.exitCode;
        server = null;
      }

      addTearDown(() async {
        await stop();
        await home.delete(recursive: true);
      });
      await start();
      final client = BackendClient(socket);
      final backend = Backend(client);
      addTearDown(backend.dispose);
      expect((await client.info()).home, root);
      final folder = Location('$root/example');
      await client.createFolder(folder);
      final file = folder.child('příliš + #?.txt');
      await File(file.path).writeAsBytes([1, 2, 3, 4]);
      expect((await client.list(folder)).entries.single.name, file.name);
      expect((await client.stat(file)).entry.size, 4);
      expect(await client.read(file, start: 1, end: 3), [2, 3]);
      expect((await client.size(folder)).bytes, 4);
      await expectLater(
        client.createFile(file),
        throwsA(
          isA<BackendError>().having((e) => e.code, 'code', ErrorCode.exists),
        ),
      );
      backend.watched = {folder};
      unawaited(backend.start());
      await _until(() => backend.online);
      final peer = await client.addConnection(
        const Connection(
          name: 'Storage',
          kind: ConnectionKind.easyfile,
          address: 'nas',
        ),
      );
      await _until(() => backend.connection(peer.id) != null);
      final changed = backend.changes.first.timeout(const Duration(seconds: 4));
      await client.rename(file, folder.child('renamed').path);
      expect(await changed, folder);
      await stop();
      await _until(() => !backend.online);
      await start();
      await _until(() => backend.online && backend.connection(peer.id) != null);
      await client.removeConnection(peer.id);
      await _until(() => backend.connections.isEmpty);
      final after = backend.changes.first.timeout(const Duration(seconds: 4));
      await client.createFile(folder.child('next'));
      expect(await after, folder);
      final destination = Location('$root/destination');
      await client.createFolder(destination);
      final done = backend.finishedJobs.first.timeout(
        const Duration(seconds: 5),
      );
      final job = await client.start(
        JobSpec(
          kind: JobKind.copy,
          sources: [folder.child('renamed')],
          dest: destination,
        ),
      );
      final result = await done;
      expect(result.id, job.id);
      expect(result.state, JobState.done);
      expect(result.errorCount, 0);
      expect(await client.read(destination.child('renamed')), [1, 2, 3, 4]);
      final sample = destination.child('sample.txt');
      await File(sample.path).writeAsString('Alpha\nBeta');
      final found = await client.search(
        SearchQuery(
          destination,
          name: const TextMatch('*.txt'),
          text: const TextMatch('Beta'),
        ),
      );
      final match = await found.single;
      expect((match.path, match.line, match.offset), (sample.path, 2, 6));
      final replayed = <Job>[];
      final finished = backend.finishedJobs.listen(replayed.add);
      await stop();
      await _until(() => !backend.online);
      await start();
      await _until(
        () => backend.online && backend.jobs.any((value) => value.id == job.id),
      );
      await Future<void>.delayed(Duration.zero);
      await finished.cancel();
      expect(replayed, isEmpty);
      await client.forget(job.id);
      await _until(() => backend.jobs.every((value) => value.id != job.id));
    },
    skip: binary == null
        ? 'Set EASYFILE_TEST_BACKEND to a local test binary.'
        : false,
  );
}
