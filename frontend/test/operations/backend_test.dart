import 'dart:convert';
import 'dart:io';

import 'package:easyfile/backend/client.dart';
import 'package:easyfile/backend/models.dart';
import 'package:easyfile/viewer/reader.dart';
import 'package:flutter_test/flutter_test.dart';

import '../backend/service.dart';

void main() {
  late BackendClient client;
  late Directory root;
  late bool queue;

  setUp(() async {
    final service = Service();
    addTearDown(service.dispose);
    await service.start();
    root = service.home;
    queue = false;
    client = BackendClient(service.socket, queue: () => queue);
    addTearDown(client.close);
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
    skip: Service.skip,
  );

  test(
    'changing the queue setting affects jobs and undo on the same connection',
    () async {
      final dest = await Directory('${root.path}/out').create();
      await client.createFolder(Location('${root.path}/undo'));
      final file = await File('${root.path}/data').writeAsString('new');
      await File('${dest.path}/data').writeAsString('old');
      await client.start(
        JobSpec(
          kind: JobKind.copy,
          sources: [Location(file.path)],
          dest: Location(dest.path),
        ),
      );
      queue = true;
      final queued = await client.start(
        JobSpec(
          kind: JobKind.pack,
          sources: [Location(file.path)],
          dest: Location('${root.path}/backup.zip'),
        ),
      );
      expect(queued.state, JobState.waiting);
      expect((await client.undo()).state, JobState.waiting);
    },
    skip: Service.skip,
  );

  test(
    'copy asks before writing and applies individual conflict answers',
    () async {
      final source = await Directory('${root.path}/from').create();
      final dest = await Directory('${root.path}/to').create();
      for (final name in ['a', 'b']) {
        await File('${source.path}/$name').writeAsString('source $name');
        await File('${dest.path}/$name').writeAsString('old');
      }
      final socket = await client.events();
      addTearDown(socket.close);
      final job = await client.start(
        JobSpec(
          kind: JobKind.copy,
          sources: [
            for (final name in ['a', 'b']) Location('${source.path}/$name'),
          ],
          dest: Location(dest.path),
        ),
      );
      var asked = false, done = false;
      await for (final event in socket.timeout(const Duration(seconds: 10))) {
        final message = BackendEvent.fromJson(
          jsonDecode(event as String) as Json,
        );
        if (message is! JobEvent || message.job.id != job.id) continue;
        final update = message.job;
        if (update.state == JobState.asking && !asked) {
          expect(
            update.conflicts.map((c) => c.path),
            unorderedEquals(['a', 'b']),
          );
          expect(await File('${dest.path}/b').readAsString(), 'old');
          asked = true;
          await client.answer(job.id, Resolution.skip, {
            'b': Resolution.overwrite,
          });
        }
        if (update.state.isFinished) {
          expect(update.state, JobState.done, reason: update.errors.toString());
          expect(update.errorCount, 0);
          expect(update.skipped, isTrue);
          done = true;
          break;
        }
      }
      expect(asked, isTrue);
      expect(done, isTrue);
      expect(await File('${dest.path}/a').readAsString(), 'old');
      expect(await File('${dest.path}/b').readAsString(), 'source b');
      await client.forget(job.id);
    },
    skip: Service.skip,
  );
}
