import 'package:flutter/services.dart';
import 'package:flutter/widgets.dart';

import '../settings/settings.dart';
import 'command.dart';

final _names = {
  LogicalKeyboardKey.arrowUp: 'Up',
  LogicalKeyboardKey.arrowDown: 'Down',
  LogicalKeyboardKey.arrowLeft: 'Left',
  LogicalKeyboardKey.arrowRight: 'Right',
  LogicalKeyboardKey.pageUp: 'Page Up',
  LogicalKeyboardKey.pageDown: 'Page Down',
  LogicalKeyboardKey.escape: 'Esc',
  LogicalKeyboardKey.space: 'Space',
  LogicalKeyboardKey.contextMenu: 'Menu',
  LogicalKeyboardKey.numpadEnter: 'Enter',
  LogicalKeyboardKey.numpadAdd: '+',
  LogicalKeyboardKey.numpadSubtract: '-',
  LogicalKeyboardKey.numpadMultiply: '*',
};

String? shortcut(KeyEvent event) {
  if (event is KeyUpEvent) return null;
  final keyboard = HardwareKeyboard.instance;
  final key = event.logicalKey;
  if (key.synonyms.isNotEmpty || key == LogicalKeyboardKey.altGraph) {
    return null;
  }
  final printed = event.character;
  final symbol =
      printed != null &&
      '+-*?0123456789'.contains(printed) &&
      printed.length == 1;
  final altGraph =
      keyboard.logicalKeysPressed.contains(LogicalKeyboardKey.altRight) ||
      keyboard.logicalKeysPressed.contains(LogicalKeyboardKey.altGraph);
  final question = const CharacterActivator(
    '?',
    control: true,
  ).accepts(event, keyboard);
  final fallback = _names[key] ?? key.keyLabel;
  final label = question
      ? '?'
      : symbol
      ? printed
      : fallback;
  if (label.isEmpty) return null;
  return [
    if (keyboard.isControlPressed && !altGraph) 'Ctrl',
    if (keyboard.isAltPressed && !altGraph) 'Alt',
    if (keyboard.isMetaPressed) 'Meta',
    if (keyboard.isShiftPressed && !symbol && !question) 'Shift',
    label.length == 1 ? label.toUpperCase() : label,
  ].join('+');
}

Map<String, Command> shortcuts(Settings settings) => {
  for (final cmd in Command.values)
    for (final key in cmd.bindings(settings)) key: cmd,
};

Command? matchCommand(KeyEvent event, Map<String, Command> keys) {
  final name = shortcut(event);
  if (name == null) return null;
  return keys[name];
}
