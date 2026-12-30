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
  late final _keys = shortcuts(_settings);
  late final _controller = CompareController(
    _services.backend,
    CompareQuery(widget.left, widget.right, leaveOut: _settings.leaveOut),
  );
  late final _field = TextEditingController(text: _settings.leaveOut);
  final _table = FocusNode();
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
    if (!_controller.busy) chooseChange(context, _controller, _view);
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
    if (command == Command.cancel && _controller.running) {
      _controller.stop();
    } else if (command == Command.jobs) {
      showJobs(context);
    } else if (key == 'Alt+L' && !_controller.busy) {
      _editing.requestFocus();
    } else if (command == Command.reload) {
      _compare();
      _table.requestFocus();
    } else if (key == 'Alt+C') {
      _content();
    } else if (key == 'Alt+T') {
      _extras();
    } else if (const ['Alt+1', 'Alt+2', 'Alt+3'].contains(key)) {
      _direction(Direction.values[int.parse(key.substring(4)) - 1]);
    } else if (_editing.hasFocus) {
      return KeyEventResult.ignored;
    } else if (command == Command.view) {
      _view?.call();
    } else if (command == Command.copy ||
        command == Command.open && _table.hasPrimaryFocus) {
      if (event is KeyDownEvent) _review();
    } else if (!_table.hasPrimaryFocus) {
      return KeyEventResult.ignored;
    } else if (key == 'Right' || key == 'Left' || command == Command.trash) {
      final action = key == 'Right'
          ? Change.right
          : key == 'Left'
          ? Change.left
          : Change.remove;
      if (event is KeyDownEvent) _change((r) => r.set(action, toggle: true));
    } else if (command == Command.fileMenu) {
      _menu();
    } else if (command == Command.select || command == Command.insert) {
      rows.toggle(advance: command == Command.insert);
    } else if (command == Command.all || command == Command.none) {
      rows.select(command == Command.all);
    } else if (command != null && command.index <= Command.rangeLast.index) {
      final move = Command.values[command.index % Command.rangeUp.index];
      rows.move(switch (move) {
        Command.up => rows.cursor - 1,
        Command.down => rows.cursor + 1,
        Command.pageUp => rows.cursor - rows.page,
        Command.pageDown => rows.cursor + rows.page,
        Command.first => 0,
        _ => rows.items.length - 1,
      }, range: command.index >= Command.rangeUp.index);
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
      message: withKeys('${t.compareIgnore} · .git *.tmp', 'Alt+L'),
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
          ...Command.open.bindings(_settings),
          ...Command.copy.bindings(_settings),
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
                withKeys(
                  t.compareChoose,
                  Command.fileMenu.bindings(_settings).join(', '),
                ),
                busy ? null : _menu,
              ),
            if (!isPhone(context))
              ToolButton(
                Icons.visibility_outlined,
                Command.view.tooltip(context, _settings),
                _view,
              ),
            ToolButton(
              Icons.pending_actions,
              Command.jobs.tooltip(context, _settings),
              () => showJobs(context),
            ),
            if (running)
              ToolButton(
                Icons.stop_outlined,
                withKeys(t.opStop, 'Esc'),
                _controller.stop,
              )
            else
              ToolButton(
                Icons.refresh,
                Command.reload.tooltip(context, _settings),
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
                  child: CompareTable(_controller, _table, _menu, _changed),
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
