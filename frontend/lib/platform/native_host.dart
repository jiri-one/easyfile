import 'dart:async';
import 'dart:io';

import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';

import '../backend/client.dart';
import '../backend/models.dart';
import 'host.dart';
import 'linux_backend.dart';
import 'linux_types.dart';
import 'terminal.dart';

const _channel = MethodChannel('easyfile/host');

Future<Host> createHost() async {
  if (Platform.isAndroid) {
    final config = (await _channel.invokeMethod<String>('configFolder'))!;
    final types = await _channel.invokeMapMethod<String, String>('types');
    return NativeHost(config, androidTypes: types!);
  }
  final env = Platform.environment;
  final config = env['XDG_CONFIG_HOME'];
  final folder = config != null && config.startsWith('/')
      ? config
      : '${env['HOME']}/.config';
  final host = NativeHost('$folder/easyfile');
  host.font.value = _desktopFont(await _channel.invokeMapMethod('font'));
  return host;
}

DesktopFont? _desktopFont(Map? data) => data == null
    ? null
    : (
        family: (data['family'] as String).split(',').first.trim(),
        size: data['size'] as double,
      );

class NativeHost implements Host {
  NativeHost(this.configFolder, {this.androidTypes}) {
    _channel.setMethodCallHandler((call) async {
      switch (call.method) {
        case 'font':
          font.value = _desktopFont(call.arguments as Map?);
        case 'openFolder':
          _folders.add(call.arguments as String);
        case 'windowState':
          _state.add(_windowState(call.arguments as Map));
      }
    });
  }

  @override
  final String configFolder;

  @override
  final ValueNotifier<DesktopFont?> font = ValueNotifier(null);

  final Map<String, String>? androidTypes;
  bool get _android => androidTypes != null;
  late final _backend = LinuxBackend();
  final _types = LinuxTypes();
  final _folders = StreamController<String>();
  final _state = StreamController<WindowState>.broadcast();

  @override
  Future<String> startBackend() async => _android
      ? (await _channel.invokeMethod<String>('startBackend'))!
      : _backend.start();

  @override
  late final Stream<String> requestedFolders = _startFolders();

  Stream<String> _startFolders() async* {
    if (_android) return;
    yield* Stream.fromIterable(
      (await _channel.invokeListMethod<String>('folders'))!,
    );
    yield* _folders.stream;
  }

  @override
  FileType typeOf(Entry entry) {
    final types = androidTypes;
    if (types == null) return _types.of(entry);
    final dot = entry.name.lastIndexOf('.');
    final extension = dot > 0
        ? entry.name.substring(dot + 1).toLowerCase()
        : '';
    final mime = entry.isFolder
        ? 'inode/directory'
        : types[extension] ?? 'application/octet-stream';
    return (mime: mime, description: mime);
  }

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

  Future<Map<String, Object>> _files(
    BackendClient client,
    List<Location> files,
  ) async {
    if (_android) {
      return {
        'files': [for (final file in files) file.toJson()],
      };
    }
    final paths = await Future.wait(
      files.map(
        (file) async => file.isLocal ? file.path : await client.localPath(file),
      ),
    );
    return {'paths': paths};
  }

  @override
  Future<void> open(
    BackendClient client,
    List<Location> files, {
    Program? program,
    bool edit = false,
  }) async {
    if (files.isEmpty) return;
    await _channel.invokeMethod('open', {
      'id': ?program?.id,
      if (edit) 'edit': true,
      ...await _files(client, files),
    });
  }

  @override
  Future<void> openTerminal(
    Location folder, {
    Connection? connection,
    String? command,
    String? terminal,
  }) async {
    if (_android) throw UnsupportedError('Terminal unavailable on Android');
    await launchTerminal(folder, connection, command, terminal);
  }

  int _copyRequest = 0;
  Future<ClipboardFiles?> _copied = Future.value();

  @override
  Future<void> copyText(String text) {
    _copyRequest++;
    return Clipboard.setData(ClipboardData(text: text));
  }

  @override
  Future<void> copyFiles(BackendClient client, ClipboardFiles files) async {
    final request = ++_copyRequest;
    final copy = (
      files: List<Location>.unmodifiable(files.files),
      cut: files.cut,
    );
    final data = await _files(client, copy.files);
    if (request != _copyRequest) return;
    final write = _channel.invokeMethod<void>('copy', {
      ...data,
      'cut': copy.cut,
    });
    // Channel calls are ordered, but their replies may arrive out of order.
    _copied = write.then<ClipboardFiles?>(
      (_) => copy,
      onError: (Object _) => null,
    );
    await write;
  }

  @override
  Future<ClipboardFiles?> pasteFiles() async {
    final copied = _copied;
    final data = await _channel.invokeMapMethod<String, dynamic>('paste');
    if (data == null) return null;
    if (data['owned'] == true) return copied;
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
  Future<bool> backgroundRestricted() async =>
      _android &&
      await _channel.invokeMethod<bool>('backgroundRestricted') == true;

  @override
  Future<void> openAppSettings() =>
      _channel.invokeMethod<void>('openAppSettings');

  @override
  Future<bool> hasStorageAccess() async =>
      !_android ||
      await _channel.invokeMethod<bool>('hasStorageAccess') == true;

  @override
  Future<void> requestStorageAccess() async {
    if (_android) await _channel.invokeMethod<void>('requestStorageAccess');
  }
}
