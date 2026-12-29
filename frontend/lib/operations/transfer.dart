import 'package:material_ui/material_ui.dart';

import '../backend/address.dart';
import '../backend/models.dart';
import '../l10n/app_localizations.dart';
import '../services.dart';
import '../ui/ui.dart';
import 'common.dart';

String operation(AppLocalizations t, JobKind kind) => switch (kind) {
  JobKind.copy => t.cmdCopy,
  JobKind.move => t.cmdMove,
  JobKind.trash => t.cmdTrash,
  JobKind.delete => t.cmdPermanent,
  JobKind.pack => t.cmdPack,
  JobKind.unpack => t.cmdUnpack,
};

String selection(BuildContext context, List<FileRef> files) {
  if (files.length == 1) return files.first.location.name;
  final folders = files.where((f) => f.entry.kind == EntryKind.dir).length;
  final fmt = Formats.of(context);
  return AppLocalizations.of(context)
      .opSelection(fmt.number(folders), fmt.number(files.length - folders));
}

Future<bool> transferFiles(
  BuildContext context,
  List<FileRef> files,
  Location target, {
  required bool move,
}) => chooseTarget(context, files, target, move ? JobKind.move : JobKind.copy);

Future<bool> packFiles(
  BuildContext context,
  List<FileRef> files,
  Location target,
) => chooseTarget(context, files, target, JobKind.pack);

Future<bool> unpackFiles(
  BuildContext context,
  List<FileRef> archives,
  Location target,
) => chooseTarget(context, archives, target, JobKind.unpack);

/// Whether the user started the job.
Future<bool> chooseTarget(
  BuildContext context,
  List<FileRef> files,
  Location target,
  JobKind kind,
) async {
  if (files.isEmpty) return false;
  final spec = await showSheet<JobSpec>(
    context,
    (_) => _Target(files, target, kind),
  );
  if (spec == null || !context.mounted) return false;
  if (kind != JobKind.unpack) return startJob(context, spec);
  var started = true;
  for (final source in spec.sources) {
    if (!context.mounted) return false;
    final job = JobSpec(kind: kind, sources: [source], dest: spec.dest);
    started = await startJob(context, job) && started;
  }
  return started;
}

Future<bool> startJob(BuildContext context, JobSpec spec) async {
  try {
    await Services.of(context).backend.client.start(spec);
    return true;
  } catch (error) {
    if (!context.mounted) return false;
    if (spec.kind == JobKind.trash &&
        error is BackendError &&
        error.code == ErrorCode.noTrash) {
      await offerPermanent(context, spec.sources);
    } else {
      await showProblem(context, error);
    }
    return false;
  }
}

Future<void> offerPermanent(
  BuildContext context,
  List<Location> sources,
) async {
  if (sources.isEmpty) return;
  final t = AppLocalizations.of(context);
  final backend = Services.of(context).backend;
  final parent = sources.first.parent;
  final label = sources.length == 1
      ? backend.address(sources.first)
      : [
          t.jobSummary(Formats.of(context).number(sources.length)),
          if (sources.every((s) => s.parent == parent)) backend.address(parent),
        ].join('\n');
  if (await confirmAction(
        context,
        t.cmdPermanent,
        '${t.dialogNoTrash}\n\n$label\n${t.opDeletePrompt}',
        t.cmdPermanent,
      ) &&
      context.mounted) {
    await startJob(context, JobSpec(kind: JobKind.delete, sources: sources));
  }
}

Future<void> deleteFiles(
  BuildContext context,
  List<FileRef> files, {
  required bool permanently,
}) async {
  if (files.isEmpty) return;
  final t = AppLocalizations.of(context);
  final kind = permanently ? JobKind.delete : JobKind.trash;
  if (permanently || Services.of(context).settings.confirmTrash) {
    final label = operation(t, kind);
    final prompt = permanently ? t.opDeletePrompt : t.opTrashPrompt;
    if (!await confirmAction(
      context,
      label,
      '${selection(context, files)}\n\n$prompt',
      label,
      confirmOnEnter: !permanently,
    )) {
      return;
    }
  }
  if (context.mounted) {
    await startJob(
      context,
      JobSpec(kind: kind, sources: [for (final f in files) f.location]),
    );
  }
}

class _Target extends StatefulWidget {
  const _Target(this.files, this.target, this.kind);
  final List<FileRef> files;
  final Location target;
  final JobKind kind;

  @override
  State<_Target> createState() => _TargetState();
}

class _TargetState extends State<_Target> {
  static const _formats = ['.zip', '.tar.gz', '.tar.zst'];
  late final _backend = Services.of(context).backend;
  late Location _base = widget.target;
  late String _baseAddress = _backend.address(_base);
  late Location? _destination = _base;
  late final _path = TextEditingController(text: _baseAddress);
  late final _name = TextEditingController(
    text: widget.files.first.location.name + (_pack ? '.zip' : ''),
  );
  String? _error;

  bool get _pack => widget.kind == JobKind.pack;
  String? get _format => _formats.where(_name.text.endsWith).firstOrNull;
  bool get _rename =>
      _pack || widget.files.length == 1 && widget.kind != JobKind.unpack;

  @override
  void dispose() {
    _name.dispose();
    _path.dispose();
    super.dispose();
  }

  void _start() {
    final t = AppLocalizations.of(context);
    final dest = _destination;
    if (dest == null || (_rename && !validName(_name.text))) {
      setState(
        () => _error = dest == null ? t.opInvalidTarget : t.opInvalidName,
      );
      return;
    }
    if (_pack && _format == null) {
      setState(() => _error = t.opArchiveFormat);
      return;
    }
    Navigator.pop(
      context,
      JobSpec(
        kind: widget.kind,
        sources: [for (final f in widget.files) f.location],
        dest: _pack ? dest.child(_name.text) : dest,
        name:
            !_pack && _rename && _name.text != widget.files.first.location.name
            ? _name.text
            : null,
      ),
    );
  }

  void _selectFormat(String extension) {
    final end = _name.text.length - (_format?.length ?? 0);
    _name.text = _name.text.substring(0, end) + extension;
    setState(() => _error = null);
  }

  Future<void> _choose() async {
    final t = AppLocalizations.of(context);
    final places = [
      (name: t.opLocal, folder: const Location('/')),
      for (final c in _backend.connections)
        (
          name: c.name,
          folder: Location(c.path.isEmpty ? '/' : c.path, fs: c.id),
        ),
    ];
    final folder = await showSheet<Location>(
      context,
      (context) => FileDialog(
        title: t.opChoose,
        child: Column(
          children: [
            for (final p in places)
              FileRow(
                autofocus: p.folder.fs == _base.fs,
                child: Text(p.name),
                onPressed: () => Navigator.pop(context, p.folder),
              ),
          ],
        ),
      ),
    );
    if (folder != null && mounted) {
      setState(() {
        _base = folder;
        _destination = folder;
        _baseAddress = _backend.address(folder);
        _path.text = _baseAddress;
        _error = null;
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final t = AppLocalizations.of(context);
    final title = operation(t, widget.kind);
    final dest = _destination;
    final machine = dest == null
        ? null
        : dest.isLocal
        ? t.opLocal
        : _backend.machine(dest.fs);
    return FileDialog(
      title: title,
      width: 760,
      actions: [
        FileButton(t.dialogCancel, () => Navigator.pop(context)),
        FileButton(title, _start, primary: true),
      ],
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        spacing: 14,
        children: [
          Text(
            selection(context, widget.files),
            style: const TextStyle(fontWeight: FontWeight.bold),
          ),
          Text('${t.jobTo}  ${machine ?? '—'}'),
          Row(
            children: [
              Expanded(
                child: FileField(
                  t.opTarget,
                  controller: _path,
                  onChanged: (text) => setState(() {
                    _destination = text == _baseAddress
                        ? _base
                        : _backend.locate(text, _base);
                    _error = null;
                  }),
                  autofocus: true,
                  onSubmitted: (_) => _start(),
                ),
              ),
              ToolButton(Icons.storage_outlined, t.opChoose, _choose),
            ],
          ),
          if (_rename)
            FileField(
              _pack ? t.opArchive : t.opName,
              controller: _name,
              onChanged: (_) => setState(() => _error = null),
              onSubmitted: (_) => _start(),
            ),
          if (_pack)
            Wrap(
              spacing: 6,
              runSpacing: 6,
              children: [
                for (final ext in _formats)
                  FileButton(
                    ext,
                    () => _selectFormat(ext),
                    primary: _format == ext,
                  ),
              ],
            ),
          if (_error != null) Text(_error!),
        ],
      ),
    );
  }
}
