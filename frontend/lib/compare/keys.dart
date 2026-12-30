import '../commands/command.dart';
import '../settings/settings.dart';
import '../ui/ui.dart';

class CompareKeys {
  CompareKeys(Settings settings)
    : _commands = {
        for (final command in Command.values)
          if (command.movement != null || _handled.contains(command))
            for (final key in command.bindings(settings)) key: command,
        'Enter': Command.open,
        'Esc': Command.cancel,
      };

  static const _handled = {
    Command.cancel,
    Command.jobs,
    Command.reload,
    Command.open,
    Command.copy,
    Command.view,
    Command.trash,
    Command.fileMenu,
    Command.select,
    Command.insert,
    Command.all,
    Command.none,
  };

  final Map<String, Command> _commands;

  Command? operator [](String key) => _commands[key];
  String local(String key) => _commands.containsKey(key) ? '' : key;
  Iterable<String> forCommand(Command command) =>
      _commands.keys.where((key) => _commands[key] == command);
  String label(String text, Command command) =>
      withKeys(text, forCommand(command).join(', '));
}
