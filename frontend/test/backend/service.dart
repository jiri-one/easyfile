import 'dart:io';

/// A real backend with its own home.
class Service {
  static final _binary = Platform.environment['EASYFILE_TEST_BACKEND'];
  static final skip = _binary == null
      ? 'Set EASYFILE_TEST_BACKEND to a backend binary.'
      : null;

  final home = Directory.systemTemp.createTempSync('easyfile-');
  Process? _process;

  String get socket => '${home.path}/sock';

  Future<void> start() async {
    _process = await Process.start(
      _binary!,
      [
        'serve',
        '--socket',
        socket,
        '--config',
        '${home.path}/config',
        '--state',
        '${home.path}/state',
      ],
      environment: {
        'HOME': home.path,
        'XDG_DATA_HOME': '${home.path}/data',
        'XDG_RUNTIME_DIR': home.path,
      },
      includeParentEnvironment: false,
    );
    for (var i = 0; i < 200; i++) {
      if (FileSystemEntity.typeSync(socket) != FileSystemEntityType.notFound) {
        return;
      }
      await Future<void>.delayed(const Duration(milliseconds: 25));
    }
    throw StateError('The backend did not start.');
  }

  Future<void> stop() async {
    _process?.kill();
    await _process?.exitCode;
  }

  Future<void> dispose() async {
    await stop();
    await home.delete(recursive: true);
  }
}
