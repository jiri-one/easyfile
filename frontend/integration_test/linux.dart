import 'dart:convert';
import 'dart:io';

import 'package:easyfile/app.dart';
import 'package:easyfile/backend/client.dart';
import 'package:easyfile/backend/models.dart';
import 'package:easyfile/main.dart';
import 'package:easyfile/panels/panel.dart';
import 'package:easyfile/panels/table.dart';
import 'package:easyfile/platform/host.dart';
import 'package:easyfile/ui/ui.dart';
import 'package:flutter/scheduler.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'driver.dart';

class _Binding extends StillBinding with TestDefaultBinaryMessengerBinding {}

final env = Platform.environment;
final root = env['EASYFILE_TEST_ROOT'] ?? '';
final pc = Machine('pc'), nas = Machine('nas'), phone = Machine('phone');

class Machine {
  Machine(this.name);
  final String name;
  String get home => '$root/$name';
  String get socket => '$home/.run/easyfile/backend.sock';
  late final api = BackendClient(socket);
  File file(String path) => File('$home/$path');
  bool folderExists(String path) => Directory('$home/$path').existsSync();
  Directory folder(String path) =>
      Directory('$home/$path')..createSync(recursive: true);
  String get address => file('.address').existsSync()
      ? file('.address').readAsStringSync()
      : '127.0.0.1:0';

  Future<void> start() async {
    folder('.run');
    await Process.start(
      env['EASYFILE_BACKEND']!,
      ['serve', '--listen', address],
      mode: ProcessStartMode.detached,
      environment: {
        'HOME': home,
        'XDG_RUNTIME_DIR': '$home/.run',
        'XDG_CONFIG_HOME': '$home/.config',
        'XDG_STATE_HOME': '$home/.state',
        'XDG_DATA_HOME': '$home/.data',
        'XDG_CACHE_HOME': '$home/.cache',
      },
    );
    await until('$name listening', () async {
      try {
        return (await api.info()).listening;
      } on SocketException {
        return false;
      }
    });
  }

  void signal(ProcessSignal signal) {
    final pid = int.parse(file('.pid').readAsStringSync());
    check(
      Link('/proc/$pid/exe').targetSync() == '$root/backend' &&
          Process.killPid(pid, signal),
      '$signal to the test $name',
    );
  }

  Future<Job> latest() async {
    final res = await Process.run('curl', [
      '-q',
      '-fsS',
      '--max-time',
      '5',
      '--unix-socket',
      socket,
      'http://localhost/v1/jobs',
    ]);
    check(res.exitCode == 0, 'jobs on $name');
    return Job.fromJson(jsonDecode(res.stdout).first);
  }

  Future<void> connect() async {
    await start();
    final pair = await Process.run('$root/backend', [
      'pair',
      '--socket',
      socket,
    ]);
    check(pair.exitCode == 0, 'pairing code from $name: ${pair.stderr}');
    file('.address')
        .writeAsStringSync((pair.stdout as String).trim().split(' ').last);
    await press('Ctrl+K');
    await see('Add connection');
    await choose('Add connection');
    await type(address);
    await press('Tab');
    await type((pair.stdout as String).split(' ')[1]);
    await press('Tab');
    await type(name);
    await press('Enter');
    await ready('$name: $name');
  }
}

Future<void> press(String keys) async {
  for (final combo in keys.split(' ')) {
    if (combo == 'Enter' && keyboard.hasAnyClients) {
      await keyboard.receiveAction(TextInputAction.done);
    } else {
      final modifiers = [
        if (combo.contains('Ctrl+')) LogicalKeyboardKey.controlLeft,
        if (combo.contains('Shift+')) LogicalKeyboardKey.shiftLeft,
        if (combo.contains('Alt+')) LogicalKeyboardKey.altLeft,
      ];
      final label = combo.split('+').last;
      final key = label == 'PageUp'
          ? LogicalKeyboardKey.pageUp
          : label.isEmpty
          ? LogicalKeyboardKey.numpadAdd
          : LogicalKeyboardKey.knownLogicalKeys.firstWhere(
              (k) => k.keyLabel == label,
            );
      for (final mod in modifiers) {
        await screen.sendKeyDownEvent(mod);
      }
      await screen.sendKeyEvent(key);
      for (final mod in modifiers.reversed) {
        await screen.sendKeyUpEvent(mod);
      }
    }
    await screen.pump();
  }
}

Future<void> choose(String label, {Finder? target}) async {
  final control = target ?? find.text(label);
  for (var i = 0; i < 32; i++) {
    if (control.evaluate().any(
      (e) => Focus.maybeOf(e)?.hasPrimaryFocus == true,
    )) {
      return press('Enter');
    }
    await press('Tab');
  }
  throw StateError('Could not reach $label by Tab');
}

Future<void> still() async {
  await Future<void>.delayed(const Duration(milliseconds: 100));
  final last = SchedulerBinding.instance.currentSystemFrameTimeStamp;
  await Future<void>.delayed(const Duration(milliseconds: 600));
  check(
    SchedulerBinding.instance.currentSystemFrameTimeStamp == last,
    'a screen that draws only when something happens',
  );
}

Future<void> panels() async {
  await until(
    'back to panels',
    () => find.byType(FileDialog).evaluate().isEmpty,
  );
  await screen.pump();
}

Finder get active => find.byWidgetPredicate((w) => w is PanelView && w.active);
Future<void> ready(String title) => until(
  'open panel $title',
  () =>
      find
          .descendant(of: active, matching: find.text(title))
          .evaluate()
          .isNotEmpty &&
      find
          .descendant(of: active, matching: find.byType(FileTable))
          .evaluate()
          .isNotEmpty,
);

Future<void> undoTrash() async {
  await until('trash can be undone', () async {
    try {
      return (await pc.api.undoable())?.kind == 'trash';
    } on BackendError {
      return false;
    }
  });
  await press('Ctrl+Z');
}

Future<void> enter(String text) async {
  await type(text);
  await press('Enter');
}

Future<void> go(Directory dir, [String machine = 'local']) async {
  await press('Ctrl+L');
  await enter('$machine:${dir.path}');
  await ready(
    '${machine == 'local' ? '' : '$machine: '}${dir.path.split('/').last}',
  );
}

Future<void> row(String name) async {
  final letters = name.replaceFirst(RegExp(r'\.[^.]+$'), '');
  await panels();
  await until(
    'row $name',
    () => find
        .descendant(of: active, matching: find.text(letters))
        .evaluate()
        .isNotEmpty,
  );
  await press(letters.substring(0, 2).toUpperCase().split('').join(' '));
  await see('$name  ');
  await press('Escape');
}

Future<void> transfer([String key = 'F5']) async {
  await press(key);
  await see('Destination folder');
  await press('Enter');
}

Future<void> everyday() async {
  stdout.writeln('Everyday work');
  final work = pc.folder('work'), out = pc.folder('out');
  final source = pc.file('work/alpha.txt')..writeAsStringSync('hello');
  source.setLastModifiedSync(DateTime.utc(2020, 1, 1));
  Process.runSync('chmod', ['640', source.path]);
  pc.file('work/beta.csv').writeAsStringSync('1,2');
  await go(work);
  await press('Tab');
  await go(out);
  await press('Tab F7');
  await still();
  await enter('notes');
  await see('notes  ');
  await press('Enter');
  await ready('notes');
  await press('Shift+F4');
  await enter('draft.txt');
  await see('Record');
  await enter('Record');
  await contents(pc.file('work/notes/draft.txt'), 'edited');
  await row('draft.txt');
  await press('F2');
  await enter('report.txt');
  await contents(pc.file('work/notes/report.txt'), 'edited');
  await see('report.txt  ');
  await press('Backspace');
  await ready('work');
  await row('alpha.txt');
  await press('Insert +');
  await enter('*.csv');
  await see('2 out of 3');
  await transfer();
  final copy = pc.file('out/alpha.txt');
  await contents(copy, 'hello');
  await contents(pc.file('out/beta.csv'), '1,2');
  check(
    copy.lastModifiedSync() == source.lastModifiedSync() &&
        copy.statSync().modeString() == 'rw-r-----',
    'mtime and mode 0640',
  );
  source.writeAsStringSync('changed');
  await row('alpha.txt');
  await transfer();
  await see('2 Keep both');
  await press('2 Enter');
  await panels();
  await contents(pc.file('out/alpha (2).txt'), 'changed');
  check(copy.readAsStringSync() == 'hello', 'unchanged original');
  await transfer();
  await see('4 Replace');
  await press('4 Enter Enter');
  await panels();
  await contents(copy, 'changed');
  await row('notes');
  await transfer('F6');
  final report = pc.file('out/notes/report.txt');
  await contents(report, 'edited');
  check(!pc.folderExists('work/notes'), 'move removed source');
  await press('Tab');
  await row('notes');
  await press('Delete Enter');
  await contents(pc.file('.data/Trash/files/notes/report.txt'), 'edited');
  await undoTrash();
  await contents(report, 'edited');
  await row('notes');
  await transfer('Alt+C');
  await until('ZIP archive', pc.file('work/notes.zip').existsSync);
  await press('Shift+Delete');
  await choose('Delete permanently');
  await until('permanent removal', () => !report.existsSync());
  check(!pc.folderExists('.data/Trash/files/notes'), 'empty trash');
  await press('Tab');
  await row('notes.zip');
  await transfer('Alt+U');
  await contents(report, 'edited');
}

Future<void> compareFolders() async {
  stdout.writeln('Compare folders, synchronize and check changes at start');
  final left = pc.folder('original'), right = pc.folder('mirror');
  pc.folder('original/sub');
  pc.folder('mirror/sub');
  final a = pc.file('original/sub/a.txt')..writeAsStringSync('from left');
  final b = pc.file('mirror/sub/b.txt')..writeAsStringSync('from right');
  await go(left);
  await press('Tab');
  await go(right);
  await press('Ctrl+Y');
  await see('sub/a.txt');
  await see('sub/b.txt');
  await press('F5');
  await see('Review changes');
  await press('Enter');
  final target = pc.file('mirror/sub/a.txt');
  await contents(target, 'from left');
  await contents(pc.file('original/sub/b.txt'), 'from right');
  await see('The folders are the same.');
  final extra = pc.file('mirror/extra.txt')..writeAsStringSync('old');
  a.writeAsStringSync('newer left');
  a.setLastModifiedSync(DateTime.utc(2030));
  await press('Ctrl+R');
  await see('extra.txt');
  await press('Alt+2 Alt+T Enter');
  await see('Files to replace: 1');
  await see('Move to trash');
  await press('Enter');
  await contents(target, 'newer left');
  await contents(pc.file('.data/Trash/files/extra.txt'), 'old');
  check(!extra.existsSync(), 'extra moved to trash');
  await see('The folders are the same.');
  final extraFolder = pc.folder('mirror/extra');
  final listed = pc.file('mirror/extra/listed.txt')
    ..writeAsStringSync('listed');
  final unchanged = pc.file('mirror/unchanged.txt')
    ..writeAsStringSync('unchanged');
  a.writeAsStringSync('latest');
  a.setLastModifiedSync(DateTime.utc(2032));
  await press('Ctrl+R');
  await see('extra');
  await press('Alt+2 Alt+T Enter');
  await see('Files to replace: 1');
  await see('Move to trash');
  final added = pc.file('mirror/extra/added.txt')..writeAsStringSync('added');
  a.writeAsStringSync('older');
  a.setLastModifiedSync(DateTime.utc(2020));
  await press('Enter');
  await see('The file or folder changed.');
  await see('Same: 1');
  await contents(target, 'newer left');
  await contents(listed, 'listed');
  await contents(added, 'added');
  await contents(unchanged, 'unchanged');
  unchanged.deleteSync();
  extraFolder.deleteSync(recursive: true);
  a.writeAsStringSync('newer left');
  a.setLastModifiedSync(target.lastModifiedSync());
  b.writeAsStringSync('newer right');
  b.setLastModifiedSync(DateTime.utc(2031));
  await press('Ctrl+R');
  await see('sub/b.txt');
  await press('Alt+3 F5');
  await see('Files to replace: 1');
  await press('Enter');
  await contents(pc.file('original/sub/b.txt'), 'newer right');
  await see('The folders are the same.');
  target.writeAsStringSync('same size!');
  target.setLastModifiedSync(a.lastModifiedSync());
  await press('Alt+C');
  await see('sub/a.txt');
  await press('F3');
  await see('newer left');
  await press('Tab');
  await see('same size!');
  await press('Escape');
  await screen.sendKeyEvent(LogicalKeyboardKey.arrowRight);
  await screen.pump();
  await press('F5');
  await see('Files to replace: 1');
  target.writeAsStringSync('changed during review');
  await press('Enter');
  await see('The file or folder changed.');
  await contents(target, 'changed during review');
  await see('Same: 1');
  await press('Escape Tab');
  await ready('original');
}

Future<void> network() async {
  stdout.writeln('A NAS');
  await go(pc.folder('local'));
  pc.file('local/send.txt').writeAsStringSync('from pc');
  nas.folder('inbox');
  nas.folder('other');
  nas.file('inbox/return.txt').writeAsStringSync('from nas');
  await press('Tab');
  await nas.connect();
  await row('inbox');
  await press('Enter');
  await ready('nas: inbox');
  await press('Alt+M');
  await choose('Pin or unpin folder');
  await press('Tab');
  await row('send.txt');
  await transfer();
  await contents(nas.file('inbox/send.txt'), 'from pc');
  await press('Tab');
  await row('return.txt');
  await transfer();
  await contents(pc.file('local/return.txt'), 'from nas');
  await press('Tab');
  await go(nas.folder('other'), 'nas');
  await press('Tab');
  await row('send.txt');
  await transfer();
  await contents(nas.file('other/send.txt'), 'from pc');
  final job = await nas.latest();
  check(
    job.sources.single.fs == local &&
        job.dest == Location(nas.folder('other').path),
    'copy run by nas',
  );
  await press('Delete Enter');
  await contents(nas.file('.data/Trash/files/send.txt'), 'from pc');
  await undoTrash();
  await contents(nas.file('inbox/send.txt'), 'from pc');
  await contents(nas.file('other/send.txt'), 'from pc');
  await press('Backspace');
  await ready('nas: nas');
  await press('Alt+1');
  await ready('nas: inbox');
  await row('send.txt');
  nas.signal(ProcessSignal.sigstop);
  await press('Ctrl+Y');
  await see('Files checked');
  nas.signal(ProcessSignal.sigkill);
  await see('Check the connection');
  await press('F5');
  check(
    find.text('Start').evaluate().isEmpty,
    'offline comparison stays read-only',
  );
  await nas.start();
  await press('Ctrl+R');
  await see('Same: 1');
  await press('Escape');
}

Future<void> interrupt(
  Machine from,
  Directory dest,
  String name,
  ProcessSignal signal,
) async {
  await row(name);
  final partial = dest
      .watch()
      .firstWhere(
        (e) => e.path.endsWith('.part') && File(e.path).statSync().size > 0,
      )
      .then((e) {
        from.signal(signal);
        check(
          !File('${dest.path}/$name').existsSync(),
          'interrupted before completion',
        );
      });
  await transfer();
  await partial.timeout(const Duration(seconds: 10));
}

void largeFile(File file) {
  file.openSync(mode: FileMode.write)
    ..writeStringSync('beginning')
    ..setPositionSync(128 << 20)
    ..writeStringSync('middle')
    ..setPositionSync(256 << 20)
    ..writeStringSync('end')
    ..closeSync();
}

Future<void> verified(File source, File copy) async {
  await until('complete ${copy.path}', copy.existsSync);
  final result = await Process.run('cmp', [source.path, copy.path]);
  check(result.exitCode == 0, 'matching bytes in ${copy.path}');
  await until('successful job', () async {
    final job = await pc.latest();
    return job.state == JobState.done && job.errorCount == 0;
  });
}

Future<void> direct() async {
  stdout.writeln('Phone to NAS');
  final dest = nas.folder('direct');
  await go(dest, 'nas');
  await press('Tab');
  phone.folder('camera');
  largeFile(phone.file('camera/long.bin'));
  await phone.connect();
  await row('camera');
  await press('Enter');
  await ready('phone: camera');
  await interrupt(phone, dest, 'long.bin', ProcessSignal.sigstop);
  final job = await nas.latest();
  check(
    job.sources.single.fs == 'peer' && job.dest == Location(dest.path),
    'NAS pulling from phone',
  );
  pc.file('.job').writeAsStringSync((await pc.latest()).id);
}

Future<void> resume() async {
  stdout.writeln('Reopen during transfer');
  await see('F5 Copy');
  await press('Ctrl+J');
  await see('Running on  nas');
  await see('phone:${phone.home}/camera/long.bin');
  check(
    (await pc.latest()).id == pc.file('.job').readAsStringSync(),
    'same job',
  );
  phone.signal(ProcessSignal.sigcont);
  await verified(phone.file('camera/long.bin'), nas.file('direct/long.bin'));
  await press('Escape');
  await ready('phone: camera');
}

Future<void> failures() async {
  stdout.writeln('Interrupted, cancelled and unreadable files');
  final dest = pc.folder('recovery');
  await go(dest);
  await press('Tab');
  await go(nas.folder('trouble'), 'nas');
  final source = nas.file('trouble/payload.bin');
  largeFile(source);
  await interrupt(nas, dest, 'payload.bin', ProcessSignal.sigkill);
  await press('Ctrl+J');
  await see('Waiting for nas');
  await nas.start();
  await verified(source, pc.file('recovery/payload.bin'));
  await press('Escape');
  await ready('nas: trouble');
  await press('Tab');
  final cancelled = pc.folder('cancelled');
  await go(cancelled);
  await press('Tab');
  await interrupt(nas, cancelled, 'payload.bin', ProcessSignal.sigstop);
  await press('Ctrl+J');
  await see('Cancel job');
  await choose('Cancel job');
  await see('Copy · Cancelled');
  nas.signal(ProcessSignal.sigcont);
  await until(
    'no unfinished file after cancelling',
    () => cancelled.listSync().isEmpty,
  );
  await press('Escape Tab');
  final dir = pc.folder('protected');
  final locked = pc.file('protected/locked.txt')..writeAsStringSync('read me');
  Process.runSync('chmod', ['000', locked.path]);
  await go(dir);
  await press('Tab');
  await go(pc.folder('retry'));
  await press('Tab');
  await row('locked.txt');
  await transfer();
  await press('Ctrl+J');
  await see('Errors (1)');
  await choose('Errors (1)');
  await see('Details: ${locked.path}:');
  Process.runSync('chmod', ['600', locked.path]);
  await press('Escape');
  await choose('Try again');
  await contents(pc.file('retry/locked.txt'), 'read me');
  await press('Escape');
}

Future<void> searchAndOpen() async {
  stdout.writeln('Search, view and open');
  final docs = pc.folder('docs');
  pc.folder('docs/sub');
  const body = 'chapter\nitem 42\nclosing line';
  pc.file('docs/sub/note7.txt').writeAsStringSync(body);
  pc.file('docs/sub/note8.txt').writeAsStringSync('item no');
  pc.file('docs/sub/other.txt').writeAsStringSync(body);
  pc
      .file('docs/pixel.png')
      .writeAsBytesSync(
        base64Decode(
          'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=',
        ),
      );
  await go(docs);
  await press('Tab');
  await go(pc.folder('results'));
  await press('Tab Ctrl+F Alt+R');
  await type(r'^note[0-9]\.txt$');
  await press('Tab Tab Tab Alt+R');
  await enter(r'item [0-9]+');
  await see('Line 2  item 42');
  await see('note7  sub');
  await see('0 out of 1');
  await press('F3');
  await see('closing line');
  await press('Escape');
  await transfer();
  await contents(pc.file('results/note7.txt'), body);
  await press('Ctrl+W');
  await row('pixel.png');
  await press('F3');
  await until(
    'decoded PNG',
    () => screen
        .widgetList<RawImage>(find.byType(RawImage))
        .any((i) => i.image?.width == 1),
  );
  await press('Escape');
  final editor = nas.folder('edit');
  nas.file('edit/remote.txt').writeAsStringSync('original');
  await go(editor, 'nas');
  await row('remote.txt');
  await press('Enter');
  await contents(pc.file('.opened'), 'original');
  await contents(nas.file('edit/remote.txt'), 'edited');
}

Future<void> settings() async {
  stdout.writeln('Shortcuts, text size, tabs and bookmarks');
  final dir = pc.folder('saved');
  pc.file('saved/custom.txt').writeAsStringSync('shortcut');
  await go(dir);
  await press('Ctrl+D Ctrl+T');
  await go(pc.folder('second'));
  await press('Ctrl+,');
  await choose(
    'permanent F8',
    target: find.textContaining('Delete permanently instead'),
  );
  await choose('Save');
  await panels();
  await press('Ctrl+= Alt+M');
  await choose('Keyboard shortcuts');
  await enter('F5');
  await choose('Add shortcut');
  await press('F12');
  await see('F12');
  await press('Escape Escape');
  await panels();
}

Future<void> preferences() async {
  await ready('second');
  await press('Ctrl+,');
  await see('110%');
  await press('Escape Ctrl+PageUp');
  await ready('saved');
  await press('Ctrl+L');
  await enter(pc.home);
  await ready('pc');
  await press('Ctrl+B');
  await choose('${pc.home}/saved');
  await ready('saved');
  await row('custom.txt');
  await transfer('F12');
  await contents(pc.file('results/custom.txt'), 'shortcut');
  await press('F8');
  await see('Delete permanently?');
  await choose('Delete permanently');
  await until(
    'F8 removed the file',
    () => !pc.file('saved/custom.txt').existsSync(),
  );
}

Future<void> allowAccess() async {
  stdout.writeln('Pair and revoke access');
  await pc.api.saveSettings(const BackendSettings(name: 'pc', listen: false));
  await nas.api.saveSettings(
    const BackendSettings(name: 'visitor', listen: true),
  );
  await press('Alt+M');
  await choose(access);
  await see(allow);
  await choose(allow);
  await see(showCode);
  await choose(showCode);
  final code = await pairingCode();
  final address = screen
      .widget<Text>(find.textContaining(RegExp(r'^127\.0\.0\.1:')))
      .data!;
  final peer = await nas.api.addConnection(
    Connection(name: 'pc', kind: ConnectionKind.easyfile, address: address),
  );
  await nas.api.connect(peer.id, code: code);
  final sample = Location(pc.file('results/custom.txt').path, fs: peer.id);
  check(
    utf8.decode(await nas.api.read(sample)) == 'shortcut',
    'visitor can read',
  );
  await see('visitor');
  await choose('revoke visitor', target: find.byIcon(Icons.link_off));
  await choose('Revoke access');
  await see('No machines paired');
  try {
    await nas.api.read(sample);
    throw StateError('Revoked visitor still has access');
  } on BackendError catch (e) {
    check(
      e.code == ErrorCode.unauthorized || e.code == ErrorCode.needsCode,
      'revoked access, got $e',
    );
  }
  await choose(allow);
  await until('access disabled', () async => !(await pc.api.info()).listening);
  await press('Escape');
}

Future<void> main() async {
  final phase = env['EASYFILE_PHASE'];
  if (root.isEmpty ||
      !const {'start', 'resume', 'reopen'}.contains(phase) ||
      env['HOME'] != pc.home ||
      env['XDG_RUNTIME_DIR'] != '${pc.home}/.run' ||
      env['XDG_CONFIG_HOME'] != '${pc.home}/.config' ||
      env['EASYFILE_BACKEND'] != '$root/launch' ||
      env['DBUS_SESSION_BUS_ADDRESS'] == null ||
      env['DISPLAY'] == null ||
      env['DISPLAY'] != env['EASYFILE_DISPLAY']) {
    stderr.writeln(
      'Run integration_test/run.sh to create a private Xvfb session.',
    );
    exit(1);
  }
  _Binding();
  screen = LiveWidgetController(WidgetsBinding.instance);
  keyboard.register();
  try {
    FlutterErrorDetails? failure;
    FlutterError.onError = (details) {
      failure ??= details;
      FlutterError.presentError(details);
    };
    runApp(EasyFile(await createHost()));
    await screen.pump();
    if (phase != 'resume') {
      await until(
        'both panels',
        () => find.byType(FileTable).evaluate().length == 2,
      );
    }
    switch (phase) {
      case 'start':
        await everyday();
        await compareFolders();
        await network();
        await direct();
      case 'resume':
        await resume();
        await failures();
        await searchAndOpen();
        await settings();
      case 'reopen':
        await preferences();
        await allowAccess();
    }
    await screenshot('$root/log/$phase.png');
    if (failure != null) throw failure!.exception;
    pc.file('.$phase').createSync();
    await screen.sendKeyEvent(LogicalKeyboardKey.f10);
  } catch (error, stack) {
    stderr.writeln('$error\n$stack');
    try {
      if (WidgetsBinding.instance.rootElement != null) {
        await screenshot('$root/log/$phase.png');
      }
    } finally {
      exit(1);
    }
  }
}
