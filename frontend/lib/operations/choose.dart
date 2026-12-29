import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../l10n/app_localizations.dart';
import '../ui/ui.dart';
import 'common.dart';

Future<T?> choose<T>(
  BuildContext context,
  String title,
  List<T> items,
  String Function(T) label, {
  IconData? Function(T)? icon,
  String Function(T)? detail,
  String Function(T)? trailing,
  bool Function(T)? checked,
  Widget Function(BuildContext)? action,
}) => showSheet<T>(context, (context) {
  final t = AppLocalizations.of(context);
  return FileDialog(
    title: title,
    scrollable: false,
    actions: [?action?.call(context)],
    child: items.isEmpty
        ? Text(t.panelNoPlaces)
        : CallbackShortcuts(
            bindings: {
              const SingleActivator(LogicalKeyboardKey.arrowUp): () =>
                  FocusManager.instance.primaryFocus?.previousFocus(),
              const SingleActivator(LogicalKeyboardKey.arrowDown): () =>
                  FocusManager.instance.primaryFocus?.nextFocus(),
            },
            child: ListView(
              shrinkWrap: true,
              children: [
                for (final item in items)
                  FileRow(
                    autofocus: item == items.first,
                    onPressed: () => Navigator.pop(context, item),
                    child: Row(
                      children: [
                        if (icon != null)
                          SizedBox(
                            width: 32,
                            child: icon(item) == null
                                ? null
                                : Icon(icon(item), size: 22),
                          ),
                        Expanded(
                          child: Wrap(
                            spacing: 12,
                            crossAxisAlignment: WrapCrossAlignment.center,
                            children: [
                              Text(
                                label(item),
                                maxLines: 3,
                                overflow: TextOverflow.ellipsis,
                              ),
                              if (detail != null)
                                Text(
                                  detail(item),
                                  maxLines: 2,
                                  overflow: TextOverflow.ellipsis,
                                  style: const TextStyle(
                                    color: secondaryInk,
                                    fontWeight: FontWeight.normal,
                                  ),
                                ),
                            ],
                          ),
                        ),
                        if (checked?.call(item) == true)
                          const Icon(Icons.check),
                        if (trailing != null &&
                            !isPhone(context) &&
                            trailing(item).isNotEmpty)
                          Flexible(
                            child: Align(
                              alignment: Alignment.centerRight,
                              child: Text(
                                trailing(item),
                                style: const TextStyle(color: secondaryInk),
                                textAlign: TextAlign.right,
                              ),
                            ),
                          ),
                      ],
                    ),
                  ),
              ],
            ),
          ),
  );
});
