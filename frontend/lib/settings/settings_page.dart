import 'dart:io';

import 'package:material_ui/material_ui.dart';

import '../commands/command.dart';
import '../commands/keys.dart';
import '../l10n/app_localizations.dart';
import '../operations/common.dart';
import '../operations/programs.dart';
import '../platform/host.dart';
import '../services.dart';
import '../ui/ui.dart';

Future<void> showSettings(BuildContext context) =>
    showSheet<void>(context, (_) => const _SettingsPage());

class _SettingsPage extends StatefulWidget {
  const _SettingsPage();

  @override
  State<_SettingsPage> createState() => _SettingsPageState();
}

class _SettingsPageState extends State<_SettingsPage> {
  late final _settings = Services.of(context).settings;
  late final _terminal = TextEditingController(text: _settings.terminal);
  late Program? _editor = _settings.editor;
  late bool _confirm = _settings.confirmTrash;
  late bool _permanent = _settings.deletePermanently;
  late bool _queue = _settings.queue;
  late bool _hidden = _settings.showHidden;
  late bool _tabs = _settings.showTabs;
  late bool _line = _settings.showCommandLine;
  late bool _functions = _settings.showFunctionKeys;
  late bool _status = _settings.showStatus;
  late double _zoom = _settings.zoom;
  bool _saving = false;

  @override
  void dispose() {
    _terminal.dispose();
    super.dispose();
  }

  Future<void> _save() async {
    if (_saving) return;
    setState(() => _saving = true);
    final terminal = _terminal.text.trim();
    _settings
      ..confirmTrash = _confirm
      ..deletePermanently = _permanent
      ..queue = _queue
      ..showHidden = _hidden
      ..showTabs = _tabs
      ..showCommandLine = _line
      ..showFunctionKeys = _functions
      ..showStatus = _status
      ..zoom = _zoom
      ..editor = _editor
      ..terminal = terminal.isEmpty ? null : terminal;
    try {
      await _settings.save();
      if (mounted) finishSheet<void>(context);
    } catch (error) {
      if (!mounted) return;
      setState(() => _saving = false);
      await showProblem(context, error);
    }
  }

  Future<void> _chooseEditor() async {
    final choice = await pickEditor(context);
    if (choice != null && mounted) setState(() => _editor = choice);
  }

  void _resize(double value) => setState(() => _zoom = value.clamp(.65, 2));

  @override
  Widget build(BuildContext context) {
    final t = AppLocalizations.of(context);
    String keys(Command cmd) => cmd.bindings(_settings).join(', ');
    const bold = TextStyle(fontWeight: FontWeight.bold);
    return FileDialog(
      title: t.cmdSettings,
      width: 760,
      actions: [
        FileButton(t.dialogCancel, () => Navigator.pop(context)),
        FileButton(
          t.opSave,
          _saving ? null : _save,
          autofocus: true,
          primary: true,
        ),
      ],
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        spacing: 4,
        children: [
          FileRow(
            onPressed: () async {
              await showKeys(context);
              if (mounted) setState(() {});
            },
            child: Row(
              children: [
                Expanded(
                  child: Text(
                    Command.keys.tooltip(context, _settings),
                    style: bold,
                  ),
                ),
                const Icon(Icons.chevron_right),
              ],
            ),
          ),
          const Divider(),
          CheckRow(
            t.prefConfirmTrash,
            _confirm,
            () => setState(() => _confirm = !_confirm),
          ),
          CheckRow(
            withKeys(t.prefPermanent, keys(Command.delete)),
            _permanent,
            () => setState(() => _permanent = !_permanent),
          ),
          CheckRow(t.prefQueue, _queue, () => setState(() => _queue = !_queue)),
          const Divider(),
          Text(withKeys(t.prefEditor, keys(Command.edit)), style: bold),
          Row(
            children: [
              Expanded(
                child: FileRow(
                  onPressed: _chooseEditor,
                  child: Text(_editor?.name ?? t.prefChooseEditor),
                ),
              ),
              ToolButton(Icons.edit_outlined, t.opChange, _chooseEditor),
              if (_editor != null)
                ToolButton(
                  Icons.clear,
                  t.prefRemoveEditor,
                  () => setState(() => _editor = null),
                ),
            ],
          ),
          if (!Platform.isAndroid)
            Padding(
              padding: const EdgeInsets.only(top: 10),
              child: FileField(
                withKeys(t.prefTerminal, keys(Command.terminal)),
                controller: _terminal,
                onSubmitted: (_) => _save(),
              ),
            ),
          const Divider(),
          Text(t.prefDisplay, style: bold),
          Wrap(
            crossAxisAlignment: WrapCrossAlignment.center,
            spacing: 8,
            children: [
              Text(t.prefZoom),
              Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  ToolButton(
                    Icons.remove,
                    Command.zoomOut.tooltip(context, _settings),
                    _zoom > .65 ? () => _resize(_zoom - .1) : null,
                  ),
                  Tooltip(
                    message: Command.zoomReset.tooltip(context, _settings),
                    child: FileButton(
                      '${(_zoom * 100).round()}%',
                      () => _resize(1),
                    ),
                  ),
                  ToolButton(
                    Icons.add,
                    Command.zoomIn.tooltip(context, _settings),
                    _zoom < 2 ? () => _resize(_zoom + .1) : null,
                  ),
                ],
              ),
            ],
          ),
          CheckRow(
            t.cmdHidden,
            _hidden,
            () => setState(() => _hidden = !_hidden),
          ),
          CheckRow(t.cmdTabs, _tabs, () => setState(() => _tabs = !_tabs)),
          if (!Platform.isAndroid)
            CheckRow(t.cmdLine, _line, () => setState(() => _line = !_line)),
          CheckRow(
            t.cmdFunctions,
            _functions,
            () => setState(() => _functions = !_functions),
          ),
          CheckRow(
            t.cmdStatus,
            _status,
            () => setState(() => _status = !_status),
          ),
        ],
      ),
    );
  }
}
