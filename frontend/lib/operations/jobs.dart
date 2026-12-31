import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../backend/address.dart';
import '../backend/models.dart';
import '../commands/command.dart';
import '../l10n/app_localizations.dart';
import '../services.dart';
import '../ui/ui.dart';
import 'common.dart';
import 'conflicts.dart';
import 'transfer.dart';

Future<void> showJobs(BuildContext context) =>
    showSheet<void>(context, (_) => const _JobList());

Future<void> _act(BuildContext context, Future<void> Function() action) async {
  try {
    await action();
  } catch (error) {
    if (context.mounted) await showProblem(context, error);
  }
}

bool _unavailable(Job job) =>
    job.kind == JobKind.trash &&
    job.base == null &&
    (job.state == JobState.done || job.state == JobState.failed) &&
    job.errors.isNotEmpty &&
    job.errorCount == job.errors.length &&
    job.errors.every((e) => e.code == ErrorCode.noTrash) &&
    job.files.done == 0;

String _title(AppLocalizations t, Job job) => switch (job.undo) {
  null => operation(t, job.kind),
  'mkdir' => t.jobUndo(t.cmdMkdir),
  'rename' => t.jobUndo(t.cmdRename),
  final kind => t.jobUndo(operation(t, JobKind.values.byName(kind))),
};

bool _needsAttention(Job job) =>
    job.state == JobState.failed || job.errorCount > 0;

// A stopped deletion could take files that were added since it was confirmed.
bool _canGoOn(Job job) =>
    job.undo == null &&
    (job.state == JobState.done
        ? job.errorCount > 0
        : job.kind != JobKind.delete ||
              job.state == JobState.failed &&
                  job.errors.firstOrNull?.code == ErrorCode.unfinished);

mixin _LiveJobs<T extends StatefulWidget> on State<T> {
  late final backend = Services.of(context).backend;
  Timer? _timer;
  late List<Job> jobs;

  @override
  void initState() {
    super.initState();
    backend.addListener(_changed);
    _read();
  }

  void _read() => jobs = backend.jobs;

  void _changed() {
    _timer ??= Timer(const Duration(seconds: 1), () {
      _timer = null;
      setState(_read);
    });
  }

  @override
  void dispose() {
    backend.removeListener(_changed);
    _timer?.cancel();
    super.dispose();
  }
}

class JobsIndicator extends StatefulWidget {
  const JobsIndicator({super.key});
  @override
  State<JobsIndicator> createState() => _JobsIndicatorState();
}

class _JobsIndicatorState extends State<JobsIndicator> with _LiveJobs {
  final _opened = DateTime.now().microsecondsSinceEpoch * 1000;
  final _shown = <(String, int)>{};
  bool _prompting = false;

  @override
  void initState() {
    super.initState();
    backend.addListener(_prompt);
    _prompt();
  }

  @override
  void dispose() {
    backend.removeListener(_prompt);
    super.dispose();
  }

  void _prompt() {
    if (_prompting) return;
    final next = backend.jobs
        .where(
          (j) =>
              !_shown.contains((j.id, j.started)) &&
              (j.state == JobState.asking ||
                  j.finished >= _opened && _unavailable(j)),
        )
        .firstOrNull;
    if (next == null) return;
    _prompting = true;
    scheduleMicrotask(() async {
      if (!mounted) return;
      if (backend.jobs.contains(next)) {
        _shown.add((next.id, next.started));
        if (next.state == JobState.asking) {
          await resolveConflicts(context, next);
        } else {
          await offerPermanent(context, next.sources);
        }
      }
      _prompting = false;
      if (mounted) _prompt();
    });
  }

  @override
  Widget build(BuildContext context) {
    final active = jobs.where((j) => !j.state.isFinished).toList();
    final problems = jobs.where(_needsAttention).length;
    if (active.isEmpty && problems == 0) return const SizedBox.shrink();
    final t = AppLocalizations.of(context);
    final total = active.fold(0, (n, j) => n + j.bytes.total);
    final done = active.fold(0, (n, j) => n + j.bytes.done);
    final single = active.where((j) => !j.waitingForTurn).singleOrNull;
    final paused = single?.state == JobState.paused;
    final needsHelp =
        problems > 0 ||
        active.any(
          (j) =>
              j.state == JobState.asking ||
              j.state == JobState.waiting && j.errors.isNotEmpty,
        );
    final tooltip = Command.jobs.tooltip(
      context,
      Services.of(context).settings,
    );
    return Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        Tooltip(
          message: tooltip,
          child: TextButton(
            onPressed: () => showJobs(context),
            child: Text(
              '${needsHelp ? '! ' : ''}${total > 0 ? '${done * 100 ~/ total}%' : active.length + problems}',
            ),
          ),
        ),
        if (single != null && (paused || single.state == JobState.running))
          ToolButton(
            paused ? Icons.play_arrow_outlined : Icons.pause,
            paused ? t.jobResume : t.jobPause,
            () => _act(
              context,
              () => paused
                  ? backend.client.resume(single.id)
                  : backend.client.pause(single.id),
            ),
          ),
      ],
    );
  }
}

class _JobList extends StatefulWidget {
  const _JobList();
  @override
  State<_JobList> createState() => _JobListState();
}

class _JobListState extends State<_JobList> with _LiveJobs {
  @override
  Widget build(BuildContext context) {
    final t = AppLocalizations.of(context);
    final finished = jobs.where((j) => j.state.isFinished).toList();
    final shown = [
      ...jobs.where((j) => !j.state.isFinished),
      ...finished.reversed,
    ];
    return FileDialog(
      title: t.cmdJobs,
      width: 900,
      scrollable: false,
      actions: [
        if (finished.length > 1)
          FileButton(
            t.jobForgetAll,
            () => _act(context, () async {
              for (final job in finished) {
                await backend.client.forget(job.id);
              }
            }),
          ),
      ],
      child: jobs.isEmpty
          ? Text(t.jobEmpty)
          : ListView.separated(
              primary: true,
              shrinkWrap: !isPhone(context),
              itemCount: shown.length,
              separatorBuilder: (_, _) => const Divider(height: 24),
              itemBuilder: (_, i) => _JobView(shown[i]),
            ),
    );
  }
}

String _time(int seconds) {
  String two(int value) => value.toString().padLeft(2, '0');
  return '${seconds ~/ 3600}:${two(seconds ~/ 60 % 60)}:${two(seconds % 60)}';
}

String _machine(BuildContext context, String fs) => switch (fs) {
  local => AppLocalizations.of(context).opLocal,
  peer => AppLocalizations.of(context).jobPeer,
  _ => Services.of(context).backend.machine(fs),
};

String jobStatus(BuildContext context, Job job) {
  final t = AppLocalizations.of(context);
  late final other = [?job.dest, ?job.base]
      .followedBy(job.sources)
      .map((f) => f.fs)
      .where((fs) => fs != job.machine && fs != local)
      .firstOrNull;
  return switch (job.state) {
    JobState.scanning => t.jobScanning,
    JobState.running when job.flushing => t.jobFlushing,
    JobState.running => t.jobRunning,
    JobState.asking => t.jobAsking,
    JobState.paused => t.jobPaused,
    JobState.waiting when job.errors.isEmpty => t.jobWaitingTurn,
    JobState.waiting when other == null && job.machine == local =>
      t.jobWaitingDisk,
    JobState.waiting => t.jobWaiting(_machine(context, other ?? job.machine)),
    JobState.done => t.jobDone,
    JobState.failed => t.jobFailed,
    JobState.cancelled => t.jobCancelled,
  };
}

class _JobView extends StatelessWidget {
  const _JobView(this.job);
  final Job job;

  @override
  Widget build(BuildContext context) {
    final backend = Services.of(context).backend;
    final client = backend.client;
    final t = AppLocalizations.of(context);
    final fmt = Formats.of(context);
    final id = job.id;
    final state = job.state;
    String address(Location place) => place.fs == peer
        ? '${_machine(context, peer)}:${displayName(place.path)}'
        : backend.address(place);
    final status = jobStatus(context, job);
    final bytes = job.bytes;
    final rate = job.speed;
    final files = job.files;
    final base = job.kind == JobKind.sync ? job.base : null;
    final first = base ?? job.sources.firstOrNull;
    final finished = state.isFinished
        ? fmt.date(DateTime.fromMicrosecondsSinceEpoch(job.finished ~/ 1000))
        : '';
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      spacing: 5,
      children: [
        Text(
          '${_title(t, job)} · $status $finished',
          style: const TextStyle(fontWeight: FontWeight.bold),
        ),
        if (first != null)
          Text(
            '${t.jobFrom}  ${address(first)}${base == null && job.sources.length > 1 ? ' (+${fmt.number(job.sources.length - 1)})' : ''}',
          ),
        if (job.dest case final dest?) Text('${t.jobTo}  ${address(dest)}'),
        if (!state.isFinished || first == null)
          Text('${t.jobMachine}  ${_machine(context, job.machine)}'),
        if (!state.isFinished && bytes.total > 0)
          LinearProgressIndicator(
            value: (bytes.done / bytes.total).clamp(0, 1),
            minHeight: 6,
            color: ink,
            backgroundColor: rule,
          ),
        Wrap(
          spacing: 16,
          children: [
            Text(
              '${t.jobFiles}  ${fmt.number(files.done)} / ${fmt.number(files.total)}',
            ),
            Text('${fmt.size(bytes.done)} / ${fmt.size(bytes.total)}'),
            if (state == JobState.running && rate > 0) ...[
              Text('${fmt.size(rate)}/s'),
              if (bytes.total > bytes.done)
                Text(
                  t.jobTime(_time(((bytes.total - bytes.done) / rate).ceil())),
                ),
            ],
          ],
        ),
        if (job.current.isNotEmpty) Text(displayName(job.current)),
        if (state == JobState.waiting && job.errors.isNotEmpty)
          ErrorDetails(job.errors.last),
        Wrap(
          spacing: 8,
          runSpacing: 6,
          children: [
            if (state == JobState.asking)
              FileButton(t.jobAnswer, () => resolveConflicts(context, job)),
            if (state == JobState.paused)
              FileButton(
                t.jobResume,
                () => _act(context, () => client.resume(id)),
              ),
            if (state == JobState.running ||
                state == JobState.scanning ||
                job.waitingForTurn)
              FileButton(
                t.jobPause,
                () => _act(context, () => client.pause(id)),
              ),
            if (!state.isFinished)
              FileButton(
                t.jobStop,
                () => _act(context, () => client.cancel(id)),
              ),
            if (state.isFinished) ...[
              if (job.errors.isNotEmpty)
                FileButton(
                  '${t.jobErrors} (${fmt.number(job.errorCount)})',
                  () => showSheet<void>(
                    context,
                    (_) => FileDialog(
                      title: t.jobErrors,
                      scrollable: false,
                      child: ListView.separated(
                        primary: true,
                        itemCount: job.errors.length,
                        separatorBuilder: (_, _) => const Divider(),
                        itemBuilder: (_, i) => ErrorMessage(job.errors[i]),
                      ),
                    ),
                  ),
                ),
              if (_unavailable(job))
                FileButton(
                  t.cmdPermanent,
                  () => offerPermanent(context, job.sources),
                ),
              if (_canGoOn(job))
                FileButton(switch (job.errors.firstOrNull?.code) {
                  ErrorCode.unfinished || ErrorCode.uncertain => t.dialogRetry,
                  _ when state == JobState.done => t.dialogRetry,
                  _ => t.jobResume,
                }, () => _act(context, () => client.retry(id))),
              FileButton(
                t.jobForget,
                () => _act(context, () => client.forget(id)),
              ),
            ],
          ],
        ),
      ],
    );
  }
}
