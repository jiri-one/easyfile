import 'dart:async';
import 'dart:io';

import 'package:flutter/services.dart';

import '../backend/client.dart';
import '../backend/models.dart';
import 'host.dart';
import 'linux_backend.dart';
import 'linux_types.dart';
import 'terminal.dart';

const _channel = MethodChannel('easyfile/host');

Future<Host> createHost() async {
  final env = Platform.environment;
  final config = env['XDG_CONFIG_HOME'];
  final folder = config != null && config.startsWith('/')
      ? config
      : '${env['HOME']}/.config';
  return NativeHost('$folder/easyfile');
}

class NativeHost implements Host {
  NativeHost(this.configFolder) {
    _channel.setMethodCallHandler((call) async {
      switch (call.method) {
        case 'openFolder':
          _folders.add(call.arguments as String);
        case 'windowState':
          _state.add(_windowState(call.arguments as Map));
      }
    });
  }

  @override
  final String configFolder;

  final _backend = LinuxBackend();
  final _types = LinuxTypes();
  final _folders = StreamController<String>();
  final _state = StreamController<WindowState>.broadcast();

  @override
  Future<String> startBackend() => _backend.start();

  @override
  late final Stream<String> requestedFolders = _startFolders();

  Stream<String> _startFolders() async* {
    yield* Stream.fromIterable(
      (await _channel.invokeListMethod<String>('folders'))!,
    );
    yield* _folders.stream;
  }

  @override
  FileType typeOf(Entry entry) => _types.of(entry);

  Future<List<Program>> _programs([String? mime]) async => [
    for (final item in (await _channel.invokeListMethod<Map>(
      'programs',
      mime,
    ))!)
      (id: item['id'] as String, name: item['name'] as String),
  ];

  @override
  Future<List<Program>> programsFor(String mime) => _programs(mime);

  @override
  Future<List<Program>> allPrograms() => _programs();

  @override
  Future<void> setDefaultProgram(String mime, Program program) =>
      _channel.invokeMethod('setDefault', {'mime': mime, 'id': program.id});

  Future<List<String>> _paths(BackendClient client, List<Location> files) =>
      Future.wait(
        files.map(
          (file) async =>
              file.isLocal ? file.path : await client.localPath(file),
        ),
      );

  @override
  Future<void> open(
    BackendClient client,
    List<Location> files, [
    Program? program,
  ]) async {
    if (files.isEmpty) return;
    await _channel.invokeMethod('open', {
      'id': ?program?.id,
      'paths': await _paths(client, files),
    });
  }

  @override
  Future<void> openTerminal(
    Location folder, {
    Connection? connection,
    String? command,
    String? terminal,
  }) => launchTerminal(folder, connection, command, terminal);

  ClipboardFiles? _copied;

  @override
  Future<void> copyFiles(BackendClient client, ClipboardFiles files) async {
    final copy = (
      files: List<Location>.unmodifiable(files.files),
      cut: files.cut,
    );
    await _channel.invokeMethod('copy', {
      'paths': await _paths(client, copy.files),
      'cut': copy.cut,
    });
    _copied = copy;
  }

  @override
  Future<ClipboardFiles?> pasteFiles() async {
    final data = await _channel.invokeMapMethod<String, dynamic>('paste');
    if (data == null) return null;
    if (data['owned'] == true) return _copied;
    final paths = (data['paths'] as List).cast<String>();
    return (files: paths.map(Location.new).toList(), cut: data['cut'] as bool);
  }

  WindowState _windowState(Map value) => (
    maximized: value['maximized'] as bool,
    fullScreen: value['fullScreen'] as bool,
  );

  @override
  Stream<WindowState> get windowState => _state.stream;

  @override
  Future<void> minimizeWindow() => _channel.invokeMethod('minimizeWindow');
  @override
  Future<void> toggleMaximized() => _channel.invokeMethod('toggleMaximized');
  @override
  Future<void> toggleFullScreen() => _channel.invokeMethod('toggleFullScreen');
  @override
  Future<void> dragWindow() => _channel.invokeMethod('dragWindow');
  @override
  Future<void> closeWindow() => _channel.invokeMethod('closeWindow');

  @override
  Future<bool> hasStorageAccess() async => true;

  @override
  Future<void> requestStorageAccess() async {}
}
