import 'dart:async';
import 'dart:io';
import 'dart:math' as math;

import 'package:flutter/foundation.dart' show mapEquals, setEquals;
import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart' hide ConnectionState;

import '../backend/address.dart';
import '../backend/models.dart';
import '../commands/bindings.dart';
import '../commands/command.dart';
import '../commands/keys.dart';
import '../compare/page.dart';
import '../connections/connections.dart';
import '../connections/places.dart';
import '../l10n/app_localizations.dart';
import '../operations/common.dart';
import '../operations/operations.dart';
import '../operations/programs.dart';
import '../panels/controller.dart';
import '../panels/panel.dart';
import '../panels/tabs.dart';
import '../platform/host.dart';
import '../services.dart';
import '../search/search.dart';
import '../settings/settings_page.dart';
import '../ui/ui.dart';
import '../viewer/viewer.dart';
import 'choices.dart';
import 'chrome.dart';
import 'line.dart';

part 'actions.dart';

class FileWindow extends StatefulWidget {
  const FileWindow({super.key, required this.home});
  final Location home;
  @override
  State<FileWindow> createState() => _FileWindowState();
}

class _FileWindowState extends State<FileWindow> {
  late final _services = Services.of(context);
  late final settings = _services.settings;
  late final backend = _services.backend;
  late final host = _services.host;
  late final List<PanelTabs> sides;
  late final StreamSubscription<String> _folders;
  late final StreamSubscription<WindowState> _window;
  late Map<String, Command> _bindings;
  final _focus = FocusNode();
  final _lineFocus = FocusNode();
  final _text = TextEditingController();
  WindowState _state = (maximized: false, fullScreen: false);
  int side = 0;
  bool _temporaryLine = false;
  bool _editing = false;
  SearchQuery? lastQuery;
  Object? _layout;
  double _drag = 0;
  PanelTabs get tabs => sides[side];
  PanelController get panel => tabs.panel;
  PanelController get other => sides[1 - side].panel;
  bool get shell =>
      !panel.results &&
      !Platform.isAndroid &&
      (panel.folder.isLocal ||
          backend.connection(panel.folder.fs)?.kind == ConnectionKind.sftp);
  bool get _back =>
      panel.editing != null ||
      panel.editingPath ||
      panel.search.isNotEmpty ||
      panel.selected.isNotEmpty ||
      panel.loading ||
      panel.results ||
      !panel.folder.isRoot;

  @override
  void initState() {
    super.initState();
    _bindings = shortcuts(settings);
    sides = [
      for (var i = 0; i < 2; i++)
        PanelTabs(
          backend,
          widget.home,
          hidden: settings.showHidden,
          saved: settings.panels.elementAtOrNull(i),
        ),
    ];
    for (final side in sides) {
      side.addListener(_changed);
    }
    _watch();
    _folders = host.requestedFolders.listen((path) => panel.go(Location(path)));
    _window = host.windowState.listen(
      (value) => setState(() => _state = value),
    );
    settings.addListener(_settingsChanged);
  }

  @override
  void dispose() {
    settings.removeListener(_settingsChanged);
    _folders.cancel();
    _window.cancel();
    for (final side in sides) {
      side.dispose();
    }
    _focus.dispose();
    _lineFocus.dispose();
    _text.dispose();
    super.dispose();
  }

  void _watch() {
    backend.watched = {
      for (final tab in sides)
        if (!tab.panel.offline && !tab.panel.results) tab.panel.folder,
    };
  }

  Object forSide(PanelTabs tabs) =>
      (tabs.active, tabs.count, tabs.panel.folder, tabs.panel.results);

  void _changed() {
    final editing = panel.editing != null || panel.editingPath;
    if (_editing && !editing && !_lineFocus.hasFocus) _focus.requestFocus();
    _editing = editing;
    _watch();
    final layout = (forSide(sides[0]), forSide(sides[1]));
    if (_layout != layout) {
      _layout = layout;
      _save();
    }
    setState(() {});
  }

  void _settingsChanged() {
    _bindings = shortcuts(settings);
    for (final side in sides) {
      side.showHidden(settings.showHidden);
    }
    setState(() {});
  }

  Future<void> _save() async {
    settings.panels = [for (final side in sides) side.toJson()];
    try {
      await settings.save();
    } catch (e) {
      if (mounted) await showProblem(context, e);
    }
  }

  void activatePanel(int index) {
    if (side != index) {
      if (panel.search.isNotEmpty) panel.find('');
      if (panel.editing != null || panel.editingPath) panel.endEdit();
      setState(() => side = index);
    }
    if (!panel.editingPath && panel.editing == null) _focus.requestFocus();
  }

  void _dismissLine() {
    _focus.requestFocus();
    setState(() => _temporaryLine = false);
  }

  void focusLine({String? name}) {
    if (name != null) {
      final quoted = "'${name.replaceAll("'", "'\\''")}'";
      final selection = _text.selection;
      final from = selection.isValid ? selection.start : _text.text.length;
      final to = selection.isValid ? selection.end : from;
      _text.value = TextEditingValue(
        text: _text.text.replaceRange(from, to, quoted),
        selection: TextSelection.collapsed(offset: from + quoted.length),
      );
    }
    if (!settings.showCommandLine) setState(() => _temporaryLine = true);
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) _lineFocus.requestFocus();
    });
    _lineFocus.requestFocus();
  }

  Future<void> _submit(String command) async {
    _dismissLine();
    if (command.trim().isEmpty) return;
    _text.clear();
    final history = settings.commandHistory;
    history.remove(command);
    history.insert(0, command);
    if (history.length > 100) history.removeLast();
    _save();
    final cd = RegExp(r'^cd(?:\s+(.*))?$').firstMatch(command.trim());
    if (cd != null) {
      var path = cd[1] ?? '~';
      if (path.startsWith("'") && path.endsWith("'") && path.length > 1) {
        path = path.substring(1, path.length - 1).replaceAll("'\\''", "'");
      }
      final folder = path == '~'
          ? widget.home
          : backend.locate(path, panel.folder);
      if (folder != null) {
        panel.go(folder);
      } else {
        await showProblem(context, BackendError(ErrorCode.invalid, path));
      }
    } else {
      try {
        await terminal(command);
      } catch (e) {
        if (mounted) await showProblem(context, e);
      }
    }
  }

  KeyEventResult _key(FocusNode node, KeyEvent event) {
    if (event is KeyUpEvent) return KeyEventResult.ignored;
    final command = matchCommand(event, _bindings);
    if ((panel.editingPath || panel.editing != null) &&
        event.logicalKey == LogicalKeyboardKey.escape) {
      panel.endEdit();
      _focus.requestFocus();
      return KeyEventResult.handled;
    }
    if (_lineFocus.hasFocus || panel.editingPath || panel.editing != null) {
      if (_lineFocus.hasFocus && command == Command.insertName) {
        run(command!);
        return KeyEventResult.handled;
      }
      return KeyEventResult.ignored;
    }
    final key = event.logicalKey;
    if (panel.search.isNotEmpty &&
        command == Command.parent &&
        key == LogicalKeyboardKey.backspace) {
      panel.find(panel.search.characters.skipLast(1).toString());
      return KeyEventResult.handled;
    }
    if (command != null) {
      if (event is! KeyRepeatEvent ||
          command.movement != null ||
          command == Command.insert) {
        run(command);
      }
      return KeyEventResult.handled;
    }
    final keyboard = HardwareKeyboard.instance;
    final c = event.character;
    if (c != null &&
        (!keyboard.isControlPressed && !keyboard.isAltPressed ||
            keyboard.logicalKeysPressed.contains(
              LogicalKeyboardKey.altRight,
            )) &&
        !keyboard.isMetaPressed &&
        RegExp(r'^[\p{L}\p{N}]$', unicode: true).hasMatch(c)) {
      panel.find(panel.search + c);
      return KeyEventResult.handled;
    }
    return KeyEventResult.ignored;
  }

  VoidCallback? action(Command command) =>
      enabled(command) ? () => run(command) : null;

  Future<void> run(Command command) async {
    if (!enabled(command)) return;
    try {
      await execute(command);
    } catch (e) {
      if (mounted) await showProblem(context, e);
    }
  }

  void swap() {
    final first = sides.first;
    sides[0] = sides[1];
    sides[1] = first;
    activatePanel(1 - side);
    _save();
  }

  Widget _panel(int i) => PanelView(
    key: ObjectKey(sides[i]),
    tabs: sides[i],
    active: side == i,
    activate: () => activatePanel(i),
    places: i == 0 ? Command.placesLeft : Command.placesRight,
    run: (command) {
      activatePanel(i);
      run(command);
    },
    save: _save,
  );

  Widget _panels(bool phone) {
    if (phone) {
      return GestureDetector(
        onHorizontalDragStart: (_) => _drag = 0,
        onHorizontalDragUpdate: (event) => _drag += event.delta.dx,
        onHorizontalDragEnd: (event) {
          if (_drag.abs() > 48 || (event.primaryVelocity ?? 0).abs() > 400) {
            activatePanel(1 - side);
          }
        },
        child: _panel(side),
      );
    }
    return LayoutBuilder(
      builder: (context, constraints) {
        final width = constraints.maxWidth - 8;
        final min = math.min(.45, 240 / width);
        final left = width * settings.split.clamp(min, 1 - min);
        return Row(
          children: [
            SizedBox(width: left, child: _panel(0)),
            MouseRegion(
              cursor: SystemMouseCursors.resizeColumn,
              child: GestureDetector(
                behavior: HitTestBehavior.opaque,
                onHorizontalDragUpdate: (event) => setState(
                  () => settings.split = ((left + event.delta.dx) / width)
                      .clamp(min, 1 - min),
                ),
                onHorizontalDragEnd: (_) => _save(),
                child: const SizedBox(
                  width: 8,
                  child: VerticalDivider(width: 8, thickness: 2),
                ),
              ),
            ),
            Expanded(child: _panel(1)),
          ],
        );
      },
    );
  }

  Widget _status() {
    final current = panel.current;
    String label = '';
    if (current?.match case (
      line: final line?,
      text: final text?,
      path: _,
      entry: _,
      offset: _,
    )) {
      label =
          '${AppLocalizations.of(context).panelLine(Formats.of(context).number(line))}  $text';
    } else if (current != null) {
      final entry = current.entry;
      final formats = Formats.of(context);
      label = [
        displayName(entry.name),
        if (entry.target case final target?) '→ ${displayName(target)}',
        if (!entry.isFolder) '(${formats.size(entry.size)})',
        formats.date(entry.modifiedTime),
        host.typeOf(entry).description,
      ].join('  ');
    } else if (panel.length > 0) {
      final up = panel.results ? panel.folder : panel.folder.parent;
      label = '..  → ${backend.address(up)}';
    }
    return Align(
      alignment: Alignment.centerLeft,
      child: Padding(
        padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 3),
        child: Text(label, maxLines: 1, overflow: TextOverflow.ellipsis),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final phone = isPhone(context);
    return PopScope(
      canPop: !_back,
      onPopInvokedWithResult: (didPop, _) {
        if (didPop) return;
        if (panel.editing != null ||
            panel.editingPath ||
            panel.search.isNotEmpty ||
            panel.loading ||
            panel.searching) {
          panel.cancel();
        } else if (panel.selected.isNotEmpty) {
          panel.select(false);
        } else if (panel.results || !panel.folder.isRoot) {
          panel.up();
        }
      },
      child: Scaffold(
        body: SafeArea(
          child: Focus(
            autofocus: true,
            focusNode: _focus,
            onKeyEvent: _key,
            child: LayoutBuilder(
              builder: (context, constraints) {
                final compact = constraints.maxHeight < 420;
                return Column(
                  children: [
                    WindowHeader(
                      action: action,
                      panels: [for (final side in sides) side.panel],
                      right: side == 1,
                      go: (location) => panel.go(location),
                      state: _state,
                      mobile: Platform.isAndroid,
                    ),
                    Expanded(child: _panels(phone)),
                    if ((!phone &&
                            (settings.showCommandLine || _temporaryLine)) ||
                        _lineFocus.hasFocus)
                      CommandLine(
                        controller: _text,
                        focus: _lineFocus,
                        folder: panel.folder,
                        copyLocation: () => run(Command.copyLocation),
                        run: _submit,
                        dismiss: _dismissLine,
                        enabled: shell,
                      ),
                    if (!compact && (phone || settings.showFunctionKeys))
                      FunctionBar(action),
                    if (!phone && !compact && settings.showStatus)
                      ValueListenableBuilder<int>(
                        valueListenable: panel.position,
                        builder: (_, _, _) => _status(),
                      ),
                  ],
                );
              },
            ),
          ),
        ),
      ),
    );
  }
}
