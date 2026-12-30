import 'dart:io';

import 'package:material_ui/material_ui.dart';

import '../backend/address.dart';
import '../backend/models.dart';
import '../l10n/app_localizations.dart';
import '../operations/common.dart';
import '../operations/jobs.dart';
import '../operations/transfer.dart';
import '../ui/ui.dart';
import 'controller.dart';
import 'plan.dart';

String amount(Formats fmt, Batch batch) =>
    '${fmt.number(batch.files)} · ${fmt.size(batch.bytes)}';

String compareError(
  BuildContext context,
  Object problem,
  CompareController controller,
) {
  final t = AppLocalizations.of(context);
  return switch (problem) {
    IOException() => t.compareStartInterrupted,
    BackendError(code: ErrorCode.offline) => t.compareOffline,
    BackendError(code: ErrorCode.updateNeeded) => t.compareUpdate,
    BackendError(code: ErrorCode.tooLarge) => t.compareTooLarge,
    BackendError(code: ErrorCode.unsupported)
        when [controller.query.left, controller.query.right].any(
          (folder) =>
              controller.backend.connection(folder.fs)?.kind ==
              ConnectionKind.ftp,
        ) =>
      t.compareFtp,
    BackendError(code: ErrorCode.invalid, :final message)
        when message.startsWith('overlap: ') =>
      t.compareOverlap,
    BackendError(code: ErrorCode.invalid, :final message)
        when message.startsWith('leaveOut: ') =>
      t.comparePattern,
    _ => errorMessage(context, problem),
  };
}

class CompareStatus extends StatelessWidget {
  const CompareStatus(this.controller, {super.key});
  final CompareController controller;

  @override
  Widget build(BuildContext context) {
    final t = AppLocalizations.of(context);
    final fmt = Formats.of(context);
    final plan = controller.plan;
    final selected = controller.rows.selected;
    final progress = controller.progress;
    final problem = controller.error ?? controller.jobError;
    String status(Job job) => [
      operation(t, job.kind),
      jobStatus(context, job),
      if (job.bytes.total > 0)
        '${job.bytes.done * 100 ~/ job.bytes.total}%'
      else
        '${fmt.number(job.files.done)} / ${fmt.number(job.files.total)}',
    ].join(' · ');
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      mainAxisSize: MainAxisSize.min,
      children: [
        if (problem != null)
          Text(
            compareError(context, problem, controller),
            style: const TextStyle(fontWeight: FontWeight.bold),
          ),
        if (problem case BackendError(
          code: ErrorCode.changed,
          path: final path?,
        ))
          Text(displayName(path)),
        if (controller.busy)
          for (final job in controller.jobs) Text(status(job))
        else if (controller.running)
          Text(
            [
              t.compareProgress(fmt.number(progress?.files ?? 0)),
              if (progress != null && controller.query.content)
                fmt.size(progress.bytes),
            ].join(' · '),
          )
        else if (plan != null)
          Wrap(
            spacing: 16,
            runSpacing: 3,
            children: [
              Text(t.compareSame(fmt.number(controller.done!.same))),
              for (final (sign, batch) in [('→', plan.right), ('←', plan.left)])
                Text('$sign  ${amount(fmt, batch)}'),
              for (final batch in plan.removals)
                Text(
                  '${batch.kind == JobKind.delete ? t.comparePermanent : t.cmdBin}  ${amount(fmt, batch)}',
                ),
              Text('≠  ${fmt.number(plan.skipped)}'),
              if (selected.isNotEmpty)
                Text(
                  t.compareSelected(fmt.number(selected.length)),
                  style: const TextStyle(fontWeight: FontWeight.bold),
                ),
            ],
          )
        else if (problem == null)
          Text(t.compareStopped),
      ],
    );
  }
}
