import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../l10n/app_localizations.dart';
import '../operations/common.dart';
import '../panels/order.dart';
import '../services.dart';
import '../settings/settings.dart';
import '../ui/ui.dart';
import 'bindings.dart';
import 'command.dart';

Future<void> showKeys(BuildContext context) =>
    showSheet<void>(context, (_) => const _Keys());

class _Keys extends StatefulWidget {
  const _Keys();
  @override
  State<_Keys> createState() => _KeysState();
}

class _KeysState extends State<_Keys> {
  final _filter = TextEditingController();
  final _scroll = ScrollController();
  final _focus = FocusNode();
  int _current = 0;

  @override
  void dispose() {
    _filter.dispose();
    _focus.dispose();
    _scroll.dispose();
    super.dispose();
  }

  Future<void> _edit(Command cmd) async {
    await showSheet<void>(context, (_) => _Edit(cmd));
    if (!mounted) return;
    _focus.requestFocus();
    setState(() {});
  }

  @override
  Widget build(BuildContext context) {
    final t = AppLocalizations.of(context);
    final settings = Services.of(context).settings;
    final query = fold(_filter.text.trim());
    final items = Command.values
        .where((cmd) => fold(cmd.tooltip(context, settings)).contains(query))
        .toList();
    final font = MediaQuery.textScalerOf(context).scale(14);
    final wide =
        !isPhone(context) && MediaQuery.sizeOf(context).width >= font * 26 + 56;
    final height = (font * (wide ? 1.25 : 2.5) + 14).clamp(
      wide ? 36.0 : 48.0,
      180.0,
    );
    if (_current >= items.length) _current = 0;
    void select(int index) {
      if (items.isEmpty) return;
      setState(() => _current = index.clamp(0, items.length - 1));
      showRow(_scroll, height, _current);
    }

    return FileDialog(
      title: t.cmdKeys,
      scrollable: false,
      width: 940,
      child: CallbackShortcuts(
        bindings: {
          const SingleActivator(LogicalKeyboardKey.arrowDown): () =>
              select(_current + 1),
          const SingleActivator(LogicalKeyboardKey.arrowUp): () =>
              select(_current - 1),
          const SingleActivator(LogicalKeyboardKey.pageDown): () =>
              select(turnPage(_scroll, height, _current, true)),
          const SingleActivator(LogicalKeyboardKey.pageUp): () =>
              select(turnPage(_scroll, height, _current, false)),
        },
        child: Column(
          children: [
            FileField(
              t.panelKeyFilter,
              controller: _filter,
              focusNode: _focus,
              autofocus: true,
              onChanged: (_) {
                if (_scroll.hasClients) _scroll.jumpTo(0);
                setState(() => _current = 0);
              },
              onSubmitted: (_) {
                if (items.isNotEmpty) _edit(items[_current]);
              },
            ),
            const SizedBox(height: 8),
            if (items.isEmpty) Text(t.panelNoMatch),
            Expanded(
              child: ExcludeFocus(
                child: ListView.builder(
                  controller: _scroll,
                  itemCount: items.length,
                  itemExtent: height,
                  itemBuilder: (context, index) {
                    final cmd = items[index];
                    final keys = cmd.bindings(settings);
                    final name = Text(
                      cmd.label(t),
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: const TextStyle(fontWeight: FontWeight.bold),
                    );
                    final shortcut = Text(
                      keys.join(', '),
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                    );
                    return FileRow(
                      current: index == _current,
                      onPressed: () => _edit(cmd),
                      child: wide
                          ? Row(
                              mainAxisAlignment: MainAxisAlignment.spaceBetween,
                              children: [
                                Flexible(flex: 2, child: name),
                                const SizedBox(width: 8),
                                Flexible(child: shortcut),
                              ],
                            )
                          : Column(
                              mainAxisAlignment: MainAxisAlignment.center,
                              crossAxisAlignment: CrossAxisAlignment.start,
                              children: [name, if (keys.isNotEmpty) shortcut],
                            ),
                    );
                  },
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class _Edit extends StatefulWidget {
  const _Edit(this.command);
  final Command command;
  @override
  State<_Edit> createState() => _EditState();
}

class _EditState extends State<_Edit> {
  late final settings = Services.of(context).settings;
  Command get cmd => widget.command;
  bool _listening = false;
  final _focus = FocusNode();

  @override
  void dispose() {
    _focus.dispose();
    super.dispose();
  }

  Future<void> _assign(List<String> keys) async {
    final t = AppLocalizations.of(context);
    final existing = shortcuts(settings);
    final conflicts = <Command, List<String>>{};
    for (final key in keys) {
      final owner = existing[key];
      if (owner != null && owner != cmd) (conflicts[owner] ??= []).add(key);
    }
    for (final MapEntry(:key, :value) in conflicts.entries) {
      final ok = await confirmAction(
        context,
        cmd.label(t),
        t.panelKeyUse(value.join(', '), key.label(t)),
        t.panelKeyReplace,
      );
      if (!ok || !mounted) return;
    }
    for (final MapEntry(:key, :value) in conflicts.entries) {
      _set(
        settings,
        key,
        key.bindings(settings).where((v) => !value.contains(v)).toList(),
      );
    }
    _set(settings, cmd, keys);
    setState(() {});
    try {
      await settings.save();
    } catch (error) {
      if (mounted) await showProblem(context, error);
    }
  }

  void _set(Settings settings, Command command, List<String> keys) {
    if (listEquals(keys, command.defaults)) {
      settings.keyBindings.remove(command.name);
    } else {
      settings.keyBindings[command.name] = keys;
    }
  }

  @override
  Widget build(BuildContext context) {
    final t = AppLocalizations.of(context);
    final keys = cmd.bindings(settings);
    return FileDialog(
      title: cmd.label(t),
      child: Focus(
        focusNode: _focus,
        onKeyEvent: (_, event) {
          if (!_listening) return KeyEventResult.ignored;
          final name = shortcut(event);
          if (name != null && event is KeyDownEvent) {
            setState(() => _listening = false);
            if (name != 'Esc' && !keys.contains(name)) _assign([...keys, name]);
          }
          return KeyEventResult.handled;
        },
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            for (final key in keys)
              Row(
                children: [
                  Expanded(child: Text(key)),
                  ToolButton(
                    Icons.remove_circle_outline,
                    t.panelKeyRemove(key),
                    () => _assign(keys.where((k) => k != key).toList()),
                  ),
                ],
              ),
            const SizedBox(height: 8),
            if (_listening)
              Text(
                t.panelKeyAssign,
                style: const TextStyle(fontWeight: FontWeight.bold),
              )
            else
              FileButton(t.panelKeyAdd, () {
                setState(() => _listening = true);
                _focus.requestFocus();
              }, autofocus: true),
            if (settings.keyBindings.containsKey(cmd.name))
              FileButton(t.panelKeyReset, () => _assign(cmd.defaults)),
          ],
        ),
      ),
    );
  }
}
