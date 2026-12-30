import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../backend/address.dart';
import '../backend/models.dart' hide ConnectionState;
import '../commands/command.dart';
import '../l10n/app_localizations.dart';
import '../operations/choose.dart';
import '../services.dart';
import '../ui/ui.dart';

class CommandText extends TextEditingController {
  String _command = '';
  String get command => _command;

  void show(String command, {int? cursor}) {
    _command = command;
    final visible = displayName(command);
    super.value = TextEditingValue(
      text: visible,
      selection: TextSelection.collapsed(offset: cursor ?? visible.length),
    );
  }

  @override
  set value(TextEditingValue next) {
    if (text != next.text) _command = editedCommand(_command, next.text);
    super.value = next;
  }
}

class CommandLine extends StatefulWidget {
  const CommandLine({
    super.key,
    required this.controller,
    required this.focus,
    required this.folder,
    required this.run,
    required this.dismiss,
    required this.enabled,
  });
  final CommandText controller;
  final FocusNode focus;
  final Location folder;
  final ValueChanged<String> run;
  final VoidCallback dismiss;
  final bool enabled;
  @override
  State<CommandLine> createState() => _CommandLineState();
}

class _CommandLineState extends State<CommandLine> {
  int _position = -1;

  @override
  Widget build(BuildContext context) {
    final settings = Services.of(context).settings;
    final history = settings.commandHistory;
    final t = AppLocalizations.of(context);
    void step(int direction) {
      _position = (_position + direction).clamp(-1, history.length - 1);
      widget.controller.show(_position == -1 ? '' : history[_position]);
    }

    return ColoredBox(
      color: wash,
      child: Row(
        children: [
          ConstrainedBox(
            constraints: BoxConstraints(
              maxWidth: MediaQuery.sizeOf(context).width * .45,
            ),
            // Shows the end of a long path.
            child: SingleChildScrollView(
              reverse: true,
              scrollDirection: Axis.horizontal,
              padding: const EdgeInsets.symmetric(horizontal: 6),
              child: Text(
                '${Services.of(context).backend.address(widget.folder)}>',
              ),
            ),
          ),
          Expanded(
            child: CallbackShortcuts(
              bindings: {
                const SingleActivator(LogicalKeyboardKey.escape):
                    widget.dismiss,
                const SingleActivator(LogicalKeyboardKey.arrowUp): () =>
                    step(1),
                const SingleActivator(LogicalKeyboardKey.arrowDown): () =>
                    step(-1),
              },
              child: TextField(
                controller: widget.controller,
                focusNode: widget.focus,
                enabled: widget.enabled,
                autocorrect: false,
                enableSuggestions: false,
                style: Theme.of(context).textTheme.bodyMedium,
                decoration: const InputDecoration(
                  isDense: true,
                  border: InputBorder.none,
                  contentPadding: EdgeInsets.symmetric(
                    vertical: 5,
                    horizontal: 4,
                  ),
                ),
                onChanged: (_) => _position = -1,
                onSubmitted: (_) {
                  _position = -1;
                  widget.run(widget.controller.command);
                },
              ),
            ),
          ),
          ToolButton(
            Icons.expand_more,
            t.panelHistory,
            history.isEmpty || !widget.enabled
                ? null
                : () async {
                    final value = await choose(
                      context,
                      t.panelHistory,
                      history,
                      displayName,
                    );
                    if (mounted && value != null) {
                      _position = history.indexOf(value);
                      widget.controller.show(value);
                      widget.focus.requestFocus();
                    }
                  },
          ),
          ToolButton(
            Icons.terminal,
            Command.commandLine.tooltip(context, settings),
            widget.enabled ? () => widget.run(widget.controller.command) : null,
          ),
        ],
      ),
    );
  }
}
