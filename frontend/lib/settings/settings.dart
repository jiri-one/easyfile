import 'dart:convert';
import 'dart:io';

import 'package:flutter/foundation.dart';

import '../backend/models.dart';
import '../platform/host.dart';

class Settings extends ChangeNotifier {
  Settings();

  File? _file;
  Future<void> _writing = Future.value();

  bool confirmTrash = true;
  bool deletePermanently = false;
  bool queue = false;
  bool showHidden = false;
  String leaveOut = '';
  bool showTabs = true;
  bool showCommandLine = true;
  bool showFunctionKeys = true;
  bool showStatus = true;
  double zoom = 1;
  double split = .5;
  Program? editor;
  String? terminal;
  final pinned = <Location>[];
  final bookmarks = <Location>[];
  final commandHistory = <String>[];
  final keyBindings = <String, List<String>>{};
  List<Json> panels = [];

  static Future<Settings> load(String configFolder) async {
    final file = File('$configFolder/app.json');
    final settings = Settings().._file = file;
    if (!await file.exists()) return settings;
    try {
      settings._read(jsonDecode(await file.readAsString()) as Json);
      return settings;
    } on FormatException {
      return settings;
    } on TypeError {
      return Settings().._file = file;
    }
  }

  void _read(Json json) {
    confirmTrash = json['confirmTrash'] != false;
    deletePermanently = json['deletePermanently'] == true;
    queue = json['queue'] == true;
    showHidden = json['showHidden'] == true;
    leaveOut = json['leaveOut'] as String? ?? '';
    showTabs = json['showTabs'] != false;
    showCommandLine = json['showCommandLine'] != false;
    showFunctionKeys = json['showFunctionKeys'] != false;
    showStatus = json['showStatus'] != false;
    if (json['zoom'] case final num value) {
      zoom = value.toDouble().clamp(.65, 2);
    }
    if (json['split'] case final num value) {
      split = value.toDouble().clamp(.15, .85);
    }
    if (json['editor'] case {
      'id': final String id,
      'name': final String name,
    }) {
      editor = (id: id, name: name);
    }
    terminal = json['terminal'] as String?;
    for (final (key, list) in [('pinned', pinned), ('bookmarks', bookmarks)]) {
      for (final item in json[key] as List? ?? const []) {
        list.add(Location.fromJson(item as Json));
      }
    }
    commandHistory.addAll(
      (json['commandHistory'] as List? ?? const []).whereType<String>(),
    );
    for (final item in (json['keys'] as Json? ?? {}).entries) {
      keyBindings[item.key] = List<String>.from(item.value);
    }
    panels = List<Json>.from(json['panels'] ?? const []);
  }

  Future<void> save() {
    notifyListeners();
    final file = _file;
    if (file == null) return Future.value();
    final contents = jsonEncode({
      'confirmTrash': confirmTrash,
      'deletePermanently': deletePermanently,
      'queue': queue,
      'showHidden': showHidden,
      'leaveOut': leaveOut,
      'showTabs': showTabs,
      'showCommandLine': showCommandLine,
      'showFunctionKeys': showFunctionKeys,
      'showStatus': showStatus,
      'zoom': zoom,
      'split': split,
      if (editor case final program?)
        'editor': {'id': program.id, 'name': program.name},
      'terminal': ?terminal,
      'pinned': pinned,
      'bookmarks': bookmarks,
      'commandHistory': commandHistory,
      'keys': keyBindings,
      'panels': panels,
    });
    final write = _writing.then((_) async {
      await file.parent.create(recursive: true);
      final temporary = await File('${file.path}.new')
          .writeAsString(contents, flush: true);
      await temporary.rename(file.path);
    });
    _writing = write.catchError((Object _) {});
    return write;
  }
}
