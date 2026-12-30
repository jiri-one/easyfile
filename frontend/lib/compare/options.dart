import 'package:material_ui/material_ui.dart';

import '../backend/address.dart';
import '../commands/command.dart';
import '../l10n/app_localizations.dart';
import '../operations/common.dart';
import '../ui/ui.dart';
import 'controller.dart';
import 'keys.dart';
import 'path.dart';
import 'plan.dart';

class CompareOptions extends StatelessWidget {
  const CompareOptions(
    this.controller, {
    super.key,
    required this.keys,
    required this.direction,
    required this.extras,
    required this.content,
    required this.field,
  });
  final CompareController controller;
  final CompareKeys keys;
  final ValueChanged<Direction> direction;
  final VoidCallback extras;
  final VoidCallback content;
  final Widget field;

  @override
  Widget build(BuildContext context) {
    final rows = controller.rows;
    final t = AppLocalizations.of(context);
    final query = controller.query;
    final remove = keys.forCommand(Command.trash).firstOrNull;
    final view = keys.forCommand(Command.view).firstOrNull;
    final compact = MediaQuery.sizeOf(context).width < 900;
    final permanent = controller.permanent(
      rows.direction == Direction.right ? query.right : query.left,
    );

    Widget folder(String name, String address) => Row(
      children: [
        Text('$name  ', style: const TextStyle(fontWeight: FontWeight.bold)),
        Expanded(child: ComparisonPath(address)),
      ],
    );

    final folders = [
      folder(t.panelLeft, controller.backend.address(query.left)),
      folder(t.panelRight, controller.backend.address(query.right)),
    ];

    Widget choice(Direction value, String label, IconData icon, String key) {
      final current = rows.direction == value;
      return Semantics(
        selected: current,
        child: Tooltip(
          message: withKeys(label, keys.local(key)),
          child: OutlinedButton(
            style: OutlinedButton.styleFrom(
              foregroundColor: current ? Colors.white : ink,
              backgroundColor: current ? ink : Colors.white,
              padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 4),
              backgroundBuilder: current
                  ? (_, states, child) => FocusOutline(
                      enabled: states.contains(WidgetState.focused),
                      color: Colors.white,
                      child: child!,
                    )
                  : null,
            ),
            onPressed: () => direction(value),
            child: FittedBox(
              fit: BoxFit.scaleDown,
              child: Row(
                mainAxisSize: MainAxisSize.min,
                spacing: 5,
                children: [
                  Icon(
                    current ? Icons.check : icon,
                    size: 20,
                    color: current ? Colors.white : ink,
                  ),
                  Text(
                    label,
                    style: TextStyle(
                      fontWeight: current ? FontWeight.bold : FontWeight.normal,
                    ),
                  ),
                ],
              ),
            ),
          ),
        ),
      );
    }

    final directions = [
      choice(Direction.both, t.compareBoth, Icons.swap_horiz, 'Alt+1'),
      choice(Direction.right, t.compareRight, Icons.arrow_forward, 'Alt+2'),
      choice(Direction.left, t.compareLeft, Icons.arrow_back, 'Alt+3'),
    ];
    Widget check(
      String label,
      bool value,
      String key,
      VoidCallback onPressed,
    ) => Tooltip(
      message: withKeys(label, keys.local(key)),
      child: TextButton.icon(
        style: TextButton.styleFrom(
          padding: const EdgeInsets.symmetric(horizontal: 6),
        ),
        onPressed: onPressed,
        icon: checkIcon(value),
        label: Semantics(checked: value, child: Text(label)),
      ),
    );
    final checks = [
      check(t.compareContent, query.content, 'Alt+C', content),
      if (rows.direction != Direction.both)
        check(
          permanent ? t.compareDelete : t.compareExtras,
          rows.extras,
          'Alt+T',
          extras,
        ),
    ];
    return Padding(
      padding: const EdgeInsets.fromLTRB(8, 5, 8, 7),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        spacing: 6,
        children: [
          if (compact)
            ...folders
          else
            Row(
              spacing: 16,
              children: [for (final item in folders) Expanded(child: item)],
            ),
          if (compact) ...[
            Row(
              spacing: 4,
              children: [
                for (final button in directions) Expanded(child: button),
              ],
            ),
            Wrap(spacing: 8, children: checks),
            field,
          ] else ...[
            Row(
              spacing: 8,
              children: [
                ...directions,
                const SizedBox(width: 8),
                Expanded(child: field),
              ],
            ),
            Wrap(
              spacing: 12,
              alignment: WrapAlignment.spaceBetween,
              crossAxisAlignment: WrapCrossAlignment.center,
              children: [
                Wrap(spacing: 8, children: checks),
                if (rows.current?.mismatched ?? false)
                  Text(
                    t.compareMismatch,
                    style: const TextStyle(color: secondaryInk, fontSize: 12),
                  )
                else if (remove != null &&
                    view != null &&
                    keys['Left'] == null &&
                    keys['Right'] == null)
                  Text(
                    t.compareHint(remove, view),
                    style: const TextStyle(color: secondaryInk, fontSize: 12),
                  ),
              ],
            ),
          ],
        ],
      ),
    );
  }
}
