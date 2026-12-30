import 'dart:math' as math;

import 'package:material_ui/material_ui.dart';

import '../backend/address.dart';
import '../backend/models.dart' hide ConnectionState;
import '../commands/command.dart';
import '../connections/places.dart';
import '../l10n/app_localizations.dart';
import '../operations/operations.dart';
import '../panels/controller.dart';
import '../panels/panel.dart';
import '../platform/host.dart';
import '../services.dart';
import '../ui/ui.dart';

typedef ActionFor = VoidCallback? Function(Command);

class WindowHeader extends StatelessWidget {
  const WindowHeader({
    super.key,
    required this.action,
    required this.panels,
    required this.right,
    required this.go,
    required this.state,
    required this.mobile,
  });
  final ActionFor action;
  final List<PanelController> panels;
  final bool right;
  final ValueChanged<Location> go;
  final WindowState state;
  final bool mobile;

  static const _toolbar = [
    Command.back,
    Command.forward,
    Command.parent,
    Command.home,
    Command.reload,
    Command.search,
    Command.compare,
    Command.connections,
    Command.bin,
    Command.undo,
  ];

  @override
  Widget build(BuildContext context) {
    final t = AppLocalizations.of(context);
    final settings = Services.of(context).settings;
    final host = Services.of(context).host;
    final backend = Services.of(context).backend;
    final pins = settings.pinned;
    final phone = isPhone(context);
    final height = math.max(
      mobile || phone ? 48.0 : 40.0,
      MediaQuery.textScalerOf(context).scale(14) * 1.25 + 8,
    );
    Widget button(Command command) => SizedBox.square(
      dimension: height,
      child: ToolButton(
        command.icon!,
        command.tooltip(context, settings),
        action(command),
      ),
    );
    Widget panelSwitch(bool second) => Expanded(
      child: Tooltip(
        message: second ? t.panelRight : t.panelLeft,
        child: TextButton(
          style: TextButton.styleFrom(
            backgroundColor: right == second ? ink : Colors.white,
            foregroundColor: right == second ? Colors.white : ink,
            padding: const EdgeInsets.symmetric(horizontal: 4),
          ),
          onPressed: right == second ? () {} : action(Command.other),
          child: Text(
            panelTitle(context, panels[second ? 1 : 0]),
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
          ),
        ),
      ),
    );
    Future<void> more() async {
      final result = await choosePlace(context, t.panelMore, pins);
      if (result != null && context.mounted) go(result);
    }

    return SizedBox(
      height: height,
      child: Row(
        children: [
          button(Command.menu),
          if (phone) ...[
            panelSwitch(false),
            panelSwitch(true),
          ] else
            Expanded(
              child: LayoutBuilder(
                builder: (context, constraints) {
                  final room = constraints.maxWidth;
                  final count =
                      ((room - (pins.isEmpty ? height : height * 2.5)) / height)
                          .floor()
                          .clamp(0, _toolbar.length);
                  final remaining = room - height * count;
                  final widths = [
                    for (final pin in pins)
                      math.min(
                        260.0,
                        boldWidth(context, backend.title(t, pin)) + 20,
                      ),
                  ];
                  var n = 0;
                  for (
                    var free = remaining - height * 2;
                    n < pins.length && widths[n] <= free;
                    n++
                  ) {
                    free -= widths[n];
                  }
                  return Row(
                    children: [
                      for (final cmd in _toolbar.take(count)) button(cmd),
                      for (var i = 0; i < n; i++)
                        SizedBox(
                          width: widths[i],
                          child: Tooltip(
                            message: withKeys(
                              backend.address(pins[i]),
                              i < 9
                                  ? Command.values[Command.pin1.index + i]
                                        .bindings(settings)
                                        .join(', ')
                                  : '',
                            ),
                            child: TextButton(
                              style: TextButton.styleFrom(
                                backgroundColor: wash,
                                padding: const EdgeInsets.symmetric(
                                  horizontal: 8,
                                ),
                                shape: const RoundedRectangleBorder(
                                  side: BorderSide(color: Colors.white),
                                ),
                              ),
                              onPressed: () => go(pins[i]),
                              child: Text(
                                backend.title(t, pins[i]),
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                              ),
                            ),
                          ),
                        ),
                      if (n < pins.length && remaining >= height)
                        ToolButton(Icons.more_horiz, t.panelMore, more),
                      Expanded(
                        child: GestureDetector(
                          behavior: HitTestBehavior.opaque,
                          onPanStart: (_) => host.dragWindow(),
                          onDoubleTap: host.toggleMaximized,
                          child: const SizedBox.expand(),
                        ),
                      ),
                    ],
                  );
                },
              ),
            ),
          const JobsIndicator(),
          if (!phone && !mobile) ...[
            ToolButton(Icons.remove, t.panelMinimize, host.minimizeWindow),
            ToolButton(
              state.maximized ? Icons.filter_none : Icons.crop_square,
              state.maximized ? t.panelRestore : t.panelMaximize,
              host.toggleMaximized,
            ),
            button(Command.quit),
          ],
        ],
      ),
    );
  }
}

class FunctionBar extends StatelessWidget {
  const FunctionBar(this.action, {super.key});
  final ActionFor action;
  static const _buttons = [
    Command.rename,
    Command.view,
    Command.edit,
    Command.copy,
    Command.move,
    Command.mkdir,
    Command.delete,
    Command.terminal,
    Command.quit,
  ];

  @override
  Widget build(BuildContext context) {
    final t = AppLocalizations.of(context);
    final settings = Services.of(context).settings;
    final phone = isPhone(context);
    final height = math.max(
      phone ? 48.0 : 40.0,
      MediaQuery.textScalerOf(context).scale(14) * 1.25 + 8,
    );
    final commands = phone
        ? const [
            Command.copy,
            Command.move,
            Command.delete,
            Command.rename,
            Command.mkdir,
            Command.fileMenu,
          ]
        : _buttons;
    final labels = [
      for (final cmd in commands)
        [?cmd.bindings(settings).firstOrNull, cmd.label(t)].join(' '),
    ];
    final widths = [for (final label in labels) boldWidth(context, label)];
    const padding = 12.0;
    // Widths follow the labels, so that all of them get the same size.
    final room = MediaQuery.sizeOf(context).width - padding * labels.length;
    final scale = math.min(1.0, room / widths.reduce((a, b) => a + b));
    return SizedBox(
      height: height,
      child: Row(
        children: [
          for (final (i, cmd) in commands.indexed)
            Expanded(
              flex: phone ? 1 : (widths[i] * scale + padding).round(),
              child: Tooltip(
                message: cmd.tooltip(context, settings),
                child: TextButton(
                  style: TextButton.styleFrom(
                    backgroundColor: wash,
                    minimumSize: Size(0, height),
                    padding: const EdgeInsets.symmetric(horizontal: 4),
                    shape: const RoundedRectangleBorder(
                      side: BorderSide(color: Colors.white),
                    ),
                  ),
                  onPressed: action(cmd),
                  child: phone
                      ? Icon(cmd.icon, size: 26, semanticLabel: cmd.label(t))
                      : FittedBox(
                          fit: BoxFit.scaleDown,
                          child: Text(
                            labels[i],
                            style: const TextStyle(fontWeight: FontWeight.bold),
                          ),
                        ),
                ),
              ),
            ),
        ],
      ),
    );
  }
}
