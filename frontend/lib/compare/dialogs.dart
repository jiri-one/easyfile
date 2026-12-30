import 'package:material_ui/material_ui.dart';

import '../backend/address.dart';
import '../backend/models.dart';
import '../commands/command.dart';
import '../l10n/app_localizations.dart';
import '../operations/common.dart';
import '../services.dart';
import '../ui/ui.dart';
import 'controller.dart';
import 'keys.dart';
import 'plan.dart';
import 'status.dart';

Future<bool> reviewChanges(BuildContext context, Plan plan) async {
  final t = AppLocalizations.of(context);
  final fmt = Formats.of(context);
  final address = Services.of(context).backend.address;
  const bold = TextStyle(fontWeight: FontWeight.bold);
  Widget details(Batch batch) => Text(
    [
      t.opSelection(fmt.number(batch.folders), fmt.number(batch.files)),
      fmt.size(batch.bytes),
    ].join(' · '),
  );
  return await showSheet<bool>(
        context,
        (context) => FileDialog(
          title: t.compareSummary,
          width: 780,
          actions: [
            FileButton(
              t.dialogCancel,
              () => Navigator.pop(context, false),
              autofocus: plan.dangerous,
              primary: plan.dangerous,
            ),
            FileButton(
              t.compareStart,
              () => Navigator.pop(context, true),
              autofocus: !plan.dangerous,
              primary: !plan.dangerous,
            ),
          ],
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            spacing: 6,
            children: [
              for (final folder in plan.empty)
                Text(t.compareEmpty(address(folder)), style: bold),
              if (plan.removals.any((b) => b.kind == JobKind.delete))
                Text(t.opDeletePrompt, style: bold),
              for (final batch in [plan.right, plan.left])
                if (batch.sources.isNotEmpty) ...[
                  Text(
                    '${address(batch.folder)} → ${address(batch.destination!)}',
                    style: bold,
                  ),
                  details(batch),
                  Text(t.compareReplace(fmt.number(batch.seen.length))),
                  const Divider(height: 8),
                ],
              for (final batch in plan.removals) ...[
                Text(
                  '${batch.kind == JobKind.delete ? t.comparePermanent : t.cmdTrash} · ${address(batch.folder)}',
                  style: bold,
                ),
                details(batch),
              ],
              if (plan.skipped > 0)
                Text('≠  ${t.compareDifferent} · ${fmt.number(plan.skipped)}'),
            ],
          ),
        ),
      ) ??
      false;
}

Future<void> chooseChange(
  BuildContext context,
  CompareController controller,
  VoidCallback? view,
  CompareKeys keys,
) async {
  final rows = controller.rows;
  final row = rows.current;
  if (row == null) return;
  final t = AppLocalizations.of(context);
  final fmt = Formats.of(context);
  final targets = rows.selected.isEmpty ? [row] : rows.selected;
  final chosen = rows.selected.isEmpty ? rows.choice(row) : Change.skip;
  final deletes = targets.any(
    (item) =>
        allows(item, Change.remove) &&
        controller.permanent(
          item.left != null ? controller.query.left : controller.query.right,
        ),
  );
  final trash = targets.any(
    (item) =>
        allows(item, Change.remove) &&
        !controller.permanent(
          item.left != null ? controller.query.left : controller.query.right,
        ),
  );
  String details(Entry e) => [
    if (e.kind == EntryKind.dir) t.panelFolder else fmt.size(e.size),
    fmt.date(e.modifiedTime),
    if (e.target case final target?) '→ ${displayName(target)}',
  ].join(' · ');
  Widget option(Widget sign, String label) => Row(
    spacing: 6,
    children: [
      ExcludeSemantics(
        child: SizedBox(
          width: MediaQuery.textScalerOf(context).scale(20),
          child: Center(child: sign),
        ),
      ),
      Expanded(child: Text(label)),
    ],
  );
  final change = await showSheet<Change>(
    context,
    (context) => FileDialog(
      title: t.compareChoose,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        spacing: 5,
        children: [
          Text(
            displayName(row.path),
            style: const TextStyle(fontWeight: FontWeight.bold),
          ),
          if (rows.selected.isNotEmpty)
            Text(t.compareSelected(fmt.number(rows.selected.length))),
          if (row.left case final entry?)
            Text('${t.panelLeft} · ${details(entry)}'),
          if (row.right case final entry?)
            Text('${t.panelRight} · ${details(entry)}'),
          if (row.tree case final tree?)
            Text(
              '${t.opSelection(fmt.number(tree.dirs), fmt.number(tree.files))} · ${fmt.size(tree.bytes)}',
            ),
          if (row.leftOut) Text(t.compareIgnored),
          if (row.error case final error?)
            ErrorMessage(
              error,
              reason: compareError(context, error, controller),
            ),
          if (row.mismatched) Text(t.compareMismatch),
          const Divider(),
          for (final (action, sign, label) in [
            (Change.skip, const Text('≠'), t.compareDifferent),
            (Change.right, const Text('→'), t.compareRight),
            (Change.left, const Text('←'), t.compareLeft),
            (
              Change.remove,
              Icon(
                trash ? Icons.delete_outline : Icons.delete_forever_outlined,
              ),
              keys.label(
                [
                  if (trash) t.cmdTrash,
                  if (deletes) t.cmdPermanent,
                ].join(' / '),
                Command.trash,
              ),
            ),
          ])
            if (targets.any((item) => allows(item, action)))
              FileRow(
                selected: rows.selected.isEmpty && action == chosen,
                autofocus: action == chosen,
                onPressed: () => Navigator.pop(context, action),
                child: option(sign, label),
              ),
          if (view != null)
            FileRow(
              onPressed: () {
                Navigator.pop(context);
                view();
              },
              child: option(
                const Icon(Icons.visibility_outlined),
                keys.label(t.cmdView, Command.view),
              ),
            ),
        ],
      ),
    ),
  );
  if (change != null && context.mounted && rows.current == row) {
    controller.change((r) => r.set(change));
  }
}
