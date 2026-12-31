import 'dart:async';

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../backend/models.dart';
import '../commands/bindings.dart';
import '../commands/command.dart';
import '../l10n/app_localizations.dart';
import '../operations/common.dart';
import '../operations/jobs.dart';
import '../services.dart';
import '../ui/ui.dart';
import '../viewer/viewer.dart';
import 'controller.dart';
import 'dialogs.dart';
import 'keys.dart';
import 'options.dart';
import 'plan.dart';
import 'rows.dart';
import 'status.dart';
import 'table.dart';

Future<void> compareFolders(
  BuildContext context,
  Location left,
  Location right,
) => showSheet<void>(context, (_) => _ComparePage(left, right));

class _ComparePage extends StatefulWidget {
  const _ComparePage(this.left, this.right);
  final Location left;
  final Location right;
  @override
  State<_ComparePage> createState() => _ComparePageState();
}

class _ComparePageState extends State<_ComparePage> {
  late final _services = Services.of(context);
  late final _settings = _services.settings;
  late final _keys = CompareKeys(_settings);
  late final _controller = CompareController(
    _services.backend,
    CompareQuery(widget.left, widget.right, leaveOut: _settings.leaveOut),
  );
  late final _field = TextEditingController(text: _settings.leaveOut);
  final _table = FocusNode();
  final _list = GlobalKey<CompareTableState>();
  final _editing = FocusNode();
  Timer? _typing;
  Differences get rows => _controller.rows;

  @override
  void initState() {
    super.initState();
    _controller.compare();
    _controller.addListener(_changed);
    _table.addListener(_changed);
  }

  @override
  void dispose() {
    _typing?.cancel();
    _controller.dispose();
    _field.dispose();
    _editing.dispose();
    _table.dispose();
    super.dispose();
  }

  void _changed() => setState(() {});

  void _compare({bool? content}) {
    if (_controller.busy) return;
    _typing?.cancel();
    if (_settings.leaveOut != _field.text) {
      _settings.leaveOut = _field.text;
      _settings.save().catchError((Object error) {
        if (mounted) showProblem(context, error);
      });
    }
    _controller.jobError = null;
    _controller.compare(content: content, leaveOut: _field.text);
  }

  void _type(String text) {
    _typing?.cancel();
    if (_controller.running) _controller.stop();
    if (_controller.done == null || _controller.query.leaveOut != text) {
      _typing = Timer(const Duration(milliseconds: 500), _compare);
    }
    _changed();
  }

  void _change(void Function(Differences) update) {
    _controller.change(update);
    _table.requestFocus();
  }

  void _direction(Direction value) => _change((r) => r.reset(value));
  void _extras() => _change((r) => r.toggleExtras());
  void _content() {
    _compare(content: !_controller.query.content);
    _table.requestFocus();
  }

  VoidCallback? get _view {
    final row = rows.current;
    if (row == null || row.error != null) return null;
    final files = [
      for (final (folder, entry) in [
        (widget.left, row.left),
        (widget.right, row.right),
      ])
        if (entry != null && !entry.isFolder)
          (location: folder.child(row.path), entry: entry),
    ];
    return files.isEmpty
        ? null
        : () => viewFile(context, files, 0, versions: files.length == 2);
  }

  void _menu() {
    if (!_controller.busy) chooseChange(context, _controller, _view, _keys);
  }

  Plan? get _ready {
    final plan = _controller.plan;
    return plan != null &&
            plan.query.leaveOut == _field.text &&
            plan.jobs.isNotEmpty
        ? plan
        : null;
  }

  Future<void> _review() async {
    final plan = _ready;
    if (plan == null) return;
    if (await reviewChanges(context, plan) && mounted) {
      _table.requestFocus();
      await _controller.start(plan);
    }
  }

  KeyEventResult _key(FocusNode node, KeyEvent event) {
    final key = shortcut(event);
    if (key == null) return KeyEventResult.ignored;
    final command = _keys[key];
    final local = _keys.local(key);
    if (command == Command.cancel && _controller.running) {
      _controller.stop();
    } else if (command == Command.jobs) {
      showJobs(context);
    } else if (local == 'Alt+L' && !_controller.busy) {
      _editing.requestFocus();
    } else if (command == Command.reload) {
      _compare();
      _table.requestFocus();
    } else if (local == 'Alt+C') {
      _content();
    } else if (local == 'Alt+T') {
      _extras();
    } else if (local == 'Alt+1') {
      _direction(Direction.both);
    } else if (local == 'Alt+2') {
      _direction(Direction.right);
    } else if (local == 'Alt+3') {
      _direction(Direction.left);
    } else if (_editing.hasFocus) {
      return KeyEventResult.ignored;
    } else if (command == Command.view) {
      _list.currentState?.reveal();
      _view?.call();
    } else if (command == Command.copy ||
        command == Command.open && _table.hasPrimaryFocus) {
      if (event is KeyDownEvent) _review();
    } else if (!_table.hasPrimaryFocus) {
      return KeyEventResult.ignored;
    } else if (local == 'Right' ||
        local == 'Left' ||
        command == Command.trash) {
      final action = local == 'Right'
          ? Change.right
          : local == 'Left'
          ? Change.left
          : Change.remove;
      if (event is KeyDownEvent) {
        _change((r) => r.set(action, toggle: true));
        if (rows.selected.isEmpty || rows.selected.contains(rows.current)) {
          _list.currentState?.reveal();
        }
      }
    } else if (command == Command.fileMenu) {
      _list.currentState?.reveal();
      _menu();
    } else if (command == Command.select || command == Command.insert) {
      _list.currentState?.reveal();
      rows.toggle(advance: command == Command.insert);
    } else if (command == Command.all || command == Command.none) {
      rows.select(command == Command.all);
    } else if (command?.movement case final move?) {
      rows.move(
        move.targetRow(
          rows.cursor,
          rows.items.length,
          _list.currentState?.turn,
        ),
        range: move != command,
      );
      _list.currentState?.reveal();
    } else {
      return KeyEventResult.ignored;
    }
    _changed();
    return KeyEventResult.handled;
  }

  @override
  Widget build(BuildContext context) {
    final t = AppLocalizations.of(context);
    final current = ModalRoute.isCurrentOf(context) == true;
    if (_controller.finished && current) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted && ModalRoute.isCurrentOf(context) == true) {
          _controller.refresh();
        }
      });
    }
    final running = _controller.running;
    final busy = _controller.busy;
    final field = Tooltip(
      message: withKeys(
        '${t.compareIgnore} · .git *.tmp',
        _keys.local('Alt+L'),
      ),
      child: FileField(
        t.compareIgnore,
        controller: _field,
        focusNode: _editing,
        onChanged: _type,
        onSubmitted: (_) {
          _compare();
          _table.requestFocus();
        },
      ),
    );
    final submit = Tooltip(
      message: withKeys(
        t.compareSummary,
        [
          ..._keys.forCommand(Command.open),
          ..._keys.forCommand(Command.copy),
        ].join(', '),
      ),
      child: FileButton(
        t.jobSync,
        _ready == null ? null : _review,
        primary: true,
      ),
    );
    final status = CompareStatus(_controller);
    return PopScope(
      canPop: !running,
      onPopInvokedWithResult: (popped, _) {
        if (!popped && _controller.running) _controller.stop();
      },
      child: Focus(
        canRequestFocus: false,
        onKeyEvent: _key,
        child: FilePage(
          title: t.cmdCompare,
          actions: [
            if (rows.selected.isNotEmpty)
              ToolButton(
                Icons.more_vert,
                _keys.label(t.compareChoose, Command.fileMenu),
                busy ? null : _menu,
              ),
            if (!isPhone(context))
              ToolButton(
                Icons.visibility_outlined,
                _keys.label(t.cmdView, Command.view),
                _view,
              ),
            ToolButton(
              Icons.pending_actions,
              _keys.label(t.cmdJobs, Command.jobs),
              () => showJobs(context),
            ),
            if (running)
              ToolButton(
                Icons.stop_outlined,
                _keys.label(t.opStop, Command.cancel),
                _controller.stop,
              )
            else
              ToolButton(
                Icons.refresh,
                _keys.label(t.cmdReload, Command.reload),
                busy ? null : _compare,
              ),
          ],
          child: LayoutBuilder(
            builder: (context, box) => Column(
              children: [
                ConstrainedBox(
                  constraints: BoxConstraints(maxHeight: box.maxHeight * .55),
                  child: SingleChildScrollView(
                    primary: false,
                    child: ExcludeFocus(
                      excluding: busy,
                      child: IgnorePointer(
                        ignoring: busy,
                        child: CompareOptions(
                          _controller,
                          keys: _keys,
                          direction: _direction,
                          extras: _extras,
                          content: _content,
                          field: field,
                        ),
                      ),
                    ),
                  ),
                ),
                Expanded(
                  child: CompareTable(
                    _controller,
                    _table,
                    _menu,
                    _changed,
                    key: _list,
                  ),
                ),
                ColoredBox(
                  color: wash,
                  child: ConstrainedBox(
                    constraints: BoxConstraints(maxHeight: box.maxHeight * .32),
                    child: SingleChildScrollView(
                      primary: false,
                      padding: const EdgeInsets.symmetric(
                        horizontal: 10,
                        vertical: 5,
                      ),
                      child: isPhone(context)
                          ? Column(
                              crossAxisAlignment: CrossAxisAlignment.stretch,
                              spacing: 6,
                              children: [status, submit],
                            )
                          : Row(
                              spacing: 12,
                              children: [
                                Expanded(child: status),
                                submit,
                              ],
                            ),
                    ),
                  ),
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}
