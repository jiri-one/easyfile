import 'dart:async';
import 'dart:io';

import 'package:easyfile/app.dart';
import 'package:easyfile/backend/client.dart';
import 'package:easyfile/backend/models.dart';
import 'package:easyfile/platform/host.dart';
import 'package:easyfile/platform/native_host.dart' show NativeHost;
import 'package:easyfile/platform/terminal.dart';
import 'package:easyfile/ui/ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

class _Client extends BackendClient {
  _Client() : super('unused');

  Completer<String>? exporting;

  @override
  Future<String> localPath(Location file) async =>
      exporting?.future ?? '/mount/${file.fs}${file.path}';
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  const channel = MethodChannel('easyfile/host');
  final messenger =
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
  const remote = Location('/path/one.txt', fs: 'nas');
  const localFile = Location('/two.txt');

  testWidgets(
    'the first frame and later font changes include system scaling once',
    (tester) async {
      tester.platformDispatcher.textScaleFactorTestValue = 1.25;
      addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);
      messenger.setMockMethodCallHandler(channel, (call) async => false);
      addTearDown(() => messenger.setMockMethodCallHandler(channel, null));
      final host = NativeHost('/config', androidTypes: const {});
      host.font.value = (family: 'Liberation Sans', size: 24);
      await tester.pumpWidget(EasyFile(host));
      void check(String family, double size) {
        final context = tester.element(find.byType(Scaffold));
        expect(Theme.of(context).textTheme.bodyMedium!.fontFamily, family);
        expect(
          MediaQuery.textScalerOf(context).scale(14),
          closeTo(size, 0.001),
        );
      }

      check('Liberation Sans', 30);
      host.font.value = (family: 'Noto Sans', size: 16);
      await tester.pump();
      check('Noto Sans', 20);
    },
  );

  testWidgets('a dark system inverts the app but not the veil', (tester) async {
    addTearDown(tester.platformDispatcher.clearPlatformBrightnessTestValue);
    messenger.setMockMethodCallHandler(channel, (call) async => false);
    addTearDown(() => messenger.setMockMethodCallHandler(channel, null));
    Future<int> corner() async {
      await tester.pumpAndSettle();
      final pixels = await tester.runAsync(() async {
        final image = await captureImage(tester.element(find.byType(EasyFile)));
        return image.toByteData();
      });
      return pixels!.getUint32(0);
    }

    tester.platformDispatcher.platformBrightnessTestValue = Brightness.light;
    await tester.pumpWidget(
      EasyFile(NativeHost('/config', androidTypes: const {})),
    );
    expect(await corner(), 0xffffffff);
    tester.platformDispatcher.platformBrightnessTestValue = Brightness.dark;
    expect(await corner(), 0x000000ff);
    final bars = SystemChrome.latestStyle!;
    expect(bars.statusBarIconBrightness, Brightness.light);
    expect(bars.statusBarColor, Colors.black);
    showFileDialog<void>(
      tester.element(find.byType(Scaffold)),
      (_) => const FileDialog(title: 'File', child: Text('Contents')),
    );
    expect(await corner(), 0x000000ff);
  });

  testWidgets(
    'a page key moves a long page in one frame',
    (tester) async {
      messenger.setMockMethodCallHandler(channel, (call) async => false);
      addTearDown(() => messenger.setMockMethodCallHandler(channel, null));
      final host = NativeHost('/config', androidTypes: const {});
      await tester.pumpWidget(EasyFile(host));
      await tester.pumpAndSettle();
      for (final autofocus in [true, false]) {
        showFileDialog<void>(
          tester.element(find.byType(Scaffold)),
          (_) => FileDialog(
            title: 'Rows',
            child: Column(
              children: [
                for (var i = 0; i < 99; i++)
                  FileRow(
                    autofocus: autofocus && i == 0,
                    onPressed: () {},
                    child: Text('$i'),
                  ),
              ],
            ),
          ),
        );
        await tester.pumpAndSettle();
        final top = tester.getTopLeft(find.text('20'));
        await tester.sendKeyEvent(LogicalKeyboardKey.pageDown);
        await tester.pump();
        expect(tester.getTopLeft(find.text('20')).dy, lessThan(top.dy - 300));
        expect(tester.binding.hasScheduledFrame, isFalse);
        await tester.sendKeyEvent(LogicalKeyboardKey.escape);
        await tester.pumpAndSettle();
      }
    },
    variant: const TargetPlatformVariant({
      TargetPlatform.android,
      TargetPlatform.linux,
    }),
    semanticsEnabled: false,
  );

  test('the GTK font is ready at startup and updates in place', () async {
    messenger.setMockMethodCallHandler(channel, (call) async {
      expect(call.method, 'font');
      return {'family': 'Liberation Sans', 'size': 24.0};
    });
    addTearDown(() => messenger.setMockMethodCallHandler(channel, null));
    final host = await createHost();
    expect(host.font.value, (family: 'Liberation Sans', size: 24.0));
    var changed = false;
    host.font.addListener(() => changed = true);
    await messenger.handlePlatformMessage(
      channel.name,
      channel.codec.encodeMethodCall(
        const MethodCall('font', {'family': 'Noto Sans', 'size': 16.0}),
      ),
      null,
    );
    expect(changed, isTrue);
    expect(host.font.value, (family: 'Noto Sans', size: 16.0));
  }, skip: !Platform.isLinux);

  test(
    'GIO recognises folders, text and compound file extensions by name',
    () async {
      final host = NativeHost('/config');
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
    final host = NativeHost('/config');
    const files = [remote, localFile];
    await host.open(client, files, program: (id: 'edit.desktop', name: 'Edit'));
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

  test('a delayed remote Cut cannot replace a newer copy', () async {
    final client = _Client()..exporting = Completer<String>();
    addTearDown(client.close);
    final writes = <Object>[];
    messenger.setMockMethodCallHandler(channel, (call) async {
      if (call.method == 'paste') return {'owned': true};
      writes.add(call.arguments['cut'] as bool);
      return null;
    });
    messenger.setMockMethodCallHandler(SystemChannels.platform, (call) async {
      writes.add(call.arguments['text'] as String);
      return null;
    });
    addTearDown(() {
      messenger.setMockMethodCallHandler(channel, null);
      messenger.setMockMethodCallHandler(SystemChannels.platform, null);
    });
    final host = NativeHost('/config');
    final cuts = [
      host.copyFiles(client, (files: [remote], cut: true)),
    ];
    await host.copyFiles(client, (files: [localFile], cut: false));
    cuts.add(host.copyFiles(client, (files: [remote], cut: true)));
    await host.copyText('/srv');
    client.exporting!.complete('/mount/one.txt');
    await Future.wait(cuts);
    expect(writes, [false, '/srv']);
    final paste = await host.pasteFiles();
    expect(paste!.files, [localFile]);
    expect(paste.cut, isFalse);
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
    expect(args.containsKey('edit'), isFalse);
    await host.open(client, [localFile], edit: true);
    expect(calls.last.arguments['edit'], isTrue);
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
