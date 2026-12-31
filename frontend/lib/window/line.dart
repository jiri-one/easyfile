import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../backend/address.dart';
import '../backend/models.dart' hide ConnectionState;
import '../commands/command.dart';
import '../l10n/app_localizations.dart';
import '../operations/choose.dart';
import '../services.dart';
import '../ui/ui.dart';

class CommandLine extends StatefulWidget {
  const CommandLine({
    super.key,
    required this.controller,
    required this.focus,
    required this.folder,
    required this.copyLocation,
    required this.run,
    required this.dismiss,
    required this.enabled,
  });
  final TextEditingController controller;
  final FocusNode focus;
  final Location folder;
  final VoidCallback copyLocation;
  final ValueChanged<String> run;
  final VoidCallback dismiss;
  final bool enabled;
  @override
  State<CommandLine> createState() => _CommandLineState();
}

class _CommandLineState extends State<CommandLine> {
  int _position = -1;
  void _replace(String value) {
    widget.controller.value = TextEditingValue(
      text: value,
      selection: TextSelection.collapsed(offset: value.length),
    );
  }

  @override
  Widget build(BuildContext context) {
    final settings = Services.of(context).settings;
    final history = settings.commandHistory;
    final t = AppLocalizations.of(context);
    void step(int direction) {
      _position = (_position + direction).clamp(-1, history.length - 1);
      _replace(_position == -1 ? '' : history[_position]);
    }

    return ColoredBox(
      color: wash,
      child: Row(
        children: [
          ConstrainedBox(
            constraints: BoxConstraints(
              maxWidth: MediaQuery.sizeOf(context).width * .45,
            ),
            child: TextFieldTapRegion(
              child: GestureDetector(
                key: ValueKey(widget.folder),
                behavior: HitTestBehavior.opaque,
                onSecondaryTapDown: (_) => widget.copyLocation(),
                onLongPress: widget.copyLocation,
                // Shows the end of a long path.
                child: SingleChildScrollView(
                  reverse: true,
                  scrollDirection: Axis.horizontal,
                  padding: const EdgeInsets.symmetric(
                    vertical: 5,
                    horizontal: 6,
                  ),
                  child: Text(
                    '${Services.of(context).backend.address(widget.folder)}>',
                  ),
                ),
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
                onSubmitted: (value) {
                  _position = -1;
                  widget.run(value);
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
                      _replace(value);
                      widget.focus.requestFocus();
                    }
                  },
          ),
          ToolButton(
            Icons.terminal,
            Command.commandLine.tooltip(context, settings),
            widget.enabled ? () => widget.run(widget.controller.text) : null,
          ),
        ],
      ),
    );
  }
}
