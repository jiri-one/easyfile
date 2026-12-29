import 'dart:async';
import 'dart:io';
import 'dart:typed_data';

import '../backend/client.dart';

class LinuxBackend {
  final _env = Platform.environment;
  late final _executable =
      _env['EASYFILE_BACKEND'] ??
      '${File(Platform.resolvedExecutable).parent.path}/lib/easyfile-backend';
  late final _socket = '${_runtime()}/easyfile/backend.sock';

  String _runtime() {
    final path = _env['XDG_RUNTIME_DIR'];
    return path != null && path.startsWith('/')
        ? path
        : '${_env['HOME']}/.cache';
  }

  Future<String>? _starting;

  Future<String> start() =>
      _starting ??= _start().whenComplete(() => _starting = null);

  Future<String?> _runningVersion() async {
    final client = BackendClient(_socket);
    try {
      return (await client.info().timeout(const Duration(seconds: 2))).version;
    } on SocketException catch (error) {
      if (error.osError?.errorCode != 2 && error.osError?.errorCode != 111) {
        rethrow;
      }
      return null;
    } finally {
      client.close();
    }
  }

  Future<String> _start() async {
    final version = await _runningVersion();
    if (version != null) {
      final result = await Process.run(_executable, [
        'version',
      ], environment: _env);
      if (result.exitCode != 0) {
        throw ProcessException(_executable, ['version'], result.stderr);
      }
      if ((result.stdout as String).trim() == version) return _socket;
    }
    if (await _installed()) {
      final args = ['--user', version == null ? 'start' : 'restart', _unit];
      final result = await Process.run('systemctl', args);
      if (result.exitCode != 0) {
        throw ProcessException('systemctl', args, result.stderr);
      }
    } else {
      if (version != null) await _stopOldBackend();
      await _launch();
    }
    final timer = Stopwatch()..start();
    while (await _runningVersion() == null) {
      if (timer.elapsed > const Duration(seconds: 8)) {
        throw TimeoutException('Backend did not start: $_executable');
      }
      await Future<void>.delayed(const Duration(milliseconds: 25));
    }
    return _socket;
  }

  static const _unit = 'easyfile-backend.service';

  Future<bool> _installed() async {
    try {
      final result = await Process.run('systemctl', [
        '--user',
        'show',
        _unit,
        '--property=LoadState,Transient',
      ]);
      final status = result.stdout as String;
      return status.contains('LoadState=loaded') &&
          status.contains('Transient=no');
    } on ProcessException {
      return false;
    }
  }

  Future<void> _launch() async {
    const serve = ['serve', '--idle-exit'];
    var started = false;
    try {
      final result = await Process.run('systemd-run', [
        '--user',
        '--unit=easyfile-backend',
        '--collect',
        for (final name in [
          'HOME',
          'XDG_CONFIG_HOME',
          'XDG_STATE_HOME',
          'XDG_RUNTIME_DIR',
          'XDG_DATA_HOME',
        ])
          if (_env.containsKey(name)) '--setenv=$name',
        '--',
        _executable,
        ...serve,
      ], environment: _env);
      started = result.exitCode == 0;
    } on ProcessException {
      // A desktop without systemd can still start a detached server.
    }
    if (!started) {
      await Process.start(
        _executable,
        serve,
        environment: _env,
        mode: ProcessStartMode.detached,
      );
    }
  }

  Future<void> _stopOldBackend() async {
    final socket = await Socket.connect(
      InternetAddress(_socket, type: InternetAddressType.unix),
      0,
    );
    try {
      // SO_PEERCRED also identifies a backend started without systemd.
      final credentials = socket.getRawOption(
        RawSocketOption(RawSocketOption.levelSocket, 17, Uint8List(12)),
      );
      final pid = ByteData.sublistView(credentials).getInt32(0, Endian.host);
      final args = (await File(
        '/proc/$pid/cmdline',
      ).readAsString()).split('\x00');
      if (pid <= 1 ||
          args.elementAtOrNull(1) != 'serve' ||
          !args.contains('--idle-exit') ||
          !Process.killPid(pid)) {
        throw StateError('Cannot restart the running backend');
      }
      await socket.drain<void>().timeout(const Duration(seconds: 10));
    } finally {
      socket.destroy();
    }
  }
}
