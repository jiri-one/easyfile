import 'dart:io';

import 'package:easyfile/backend/client.dart';
import 'package:easyfile/backend/models.dart';
import 'package:easyfile/platform/host.dart';
import 'package:easyfile/platform/native_host.dart' show NativeHost;
import 'package:easyfile/platform/terminal.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';

class _Client extends BackendClient {
  _Client() : super('unused');

  @override
  Future<String> localPath(Location file) async =>
      '/mount/${file.fs}${file.path}';
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  const channel = MethodChannel('easyfile/host');
  final messenger =
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
  const remote = Location('/path/one.txt', fs: 'nas');
  const localFile = Location('/two.txt');

  test(
    'GIO recognises folders, text and compound file extensions by name',
    () async {
      final host = await createHost();
      expect(
        host.typeOf(const Entry(name: 'dir.txt', kind: EntryKind.dir)).mime,
        'inode/directory',
      );
      expect(
        host.typeOf(const Entry(name: 'one.txt', kind: EntryKind.file)).mime,
        'text/plain',
      );
      final archive = host.typeOf(
        const Entry(name: 'one.tar.gz', kind: EntryKind.file),
      );
      expect(archive.mime, contains('tar'));
      expect(archive.description, isNotEmpty);
    },
    skip: !Platform.isLinux,
  );

  test('other programs get local paths and internal paste keeps locations until ownership changes', () async {
    final client = _Client();
    addTearDown(client.close);
    var owned = true;
    final calls = <MethodCall>[];
    messenger.setMockMethodCallHandler(channel, (call) async {
      calls.add(call);
      if (call.method != 'paste') return null;
      return owned
          ? {'owned': true}
          : {
              'paths': ['/other'],
              'cut': false,
            };
    });
    addTearDown(() => messenger.setMockMethodCallHandler(channel, null));
    final host = await createHost();
    const files = [remote, localFile];
    await host.open(client, files, (id: 'edit.desktop', name: 'Edit'));
    await host.copyFiles(client, (files: files, cut: true));
    expect(calls.map((call) => call.method), ['open', 'copy']);
    for (final call in calls) {
      expect(call.arguments['paths'], ['/mount/nas/path/one.txt', '/two.txt']);
    }
    expect(calls.first.arguments['id'], 'edit.desktop');
    final paste = await host.pasteFiles();
    expect(paste!.cut, isTrue);
    expect(paste.files, files);
    owned = false;
    final next = await host.pasteFiles();
    expect(next!.cut, isFalse);
    expect(next.files, [const Location('/other')]);
  });

  test('Android gives the provider the original location and checks storage access', () async {
    final client = _Client();
    addTearDown(client.close);
    var permission = false;
    final calls = <MethodCall>[];
    messenger.setMockMethodCallHandler(channel, (call) async {
      calls.add(call);
      switch (call.method) {
        case 'requestStorageAccess':
          permission = true;
        case 'hasStorageAccess':
          return permission;
        case 'startBackend':
          return '/private/backend.sock';
      }
      return null;
    });
    addTearDown(() => messenger.setMockMethodCallHandler(channel, null));
    final host = NativeHost(
      '/private/config',
      androidTypes: {'txt': 'text/plain'},
    );
    expect(await host.hasStorageAccess(), isFalse);
    await host.requestStorageAccess();
    expect(await host.hasStorageAccess(), isTrue);
    expect(await host.startBackend(), '/private/backend.sock');
    expect(
      host.typeOf(const Entry(name: 'note.TXT', kind: EntryKind.file)).mime,
      'text/plain',
    );
    await host.open(client, [remote, localFile]);
    final args = calls.last.arguments as Map;
    expect(args['files'], [remote.toJson(), localFile.toJson()]);
    expect(args.containsKey('paths'), isFalse);
    expect(await host.requestedFolders.isEmpty, isTrue);
  });

  test('the local command is one shell argument', () {
    const command = "printf '%s' 'a b'\nexit 11";
    expect(shellCommand(localFile.parent, null, command).last, command);
    expect(shellCommand(localFile.parent, null, null), isEmpty);
  });

  test(
    'SSH keeps the port, identity, quoted path and a command that exits',
    () async {
      const ssh = Connection(
        name: 'nas',
        kind: ConnectionKind.sftp,
        address: '[::1]:2222',
        user: 'user',
        keyFile: 'key name',
      );
      final root = await Directory.systemTemp.createTemp('easyfile-terminal-');
      addTearDown(() => root.delete(recursive: true));
      final folder = await Directory(
        "${root.path}/x' ; echo wrong; #\n${r'$(false)'}",
      ).create();
      const command = r'''printf '%s%s\n' "it's here" "$PWD"; exit 5''';
      final args = shellCommand(Location(folder.path, fs: 'nas'), ssh, command);
      expect(args.take(args.length - 1), [
        'ssh',
        '-t',
        '-p',
        '2222',
        '-l',
        'user',
        '-i',
        'key name',
        '--',
        '::1',
      ]);
      final result = await Process.run(
        'sh',
        ['-c', args.last],
        environment: {'SHELL': '/bin/true'},
      );
      expect(
        result.stdout,
        "it's here${await folder.resolveSymbolicLinks()}\n",
      );
      expect(() => shellCommand(remote, null, command), throwsUnsupportedError);
    },
  );
}
