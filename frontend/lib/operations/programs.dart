import 'package:material_ui/material_ui.dart';

import '../backend/models.dart';
import '../l10n/app_localizations.dart';
import '../platform/host.dart';
import '../services.dart';
import '../ui/ui.dart';
import 'common.dart';

Future<Program?> pickEditor(BuildContext context) =>
    showSheet<Program>(context, (_) => const _Programs());

Future<void> editFile(BuildContext context, Location file) async {
  final services = Services.of(context);
  try {
    final settings = services.settings;
    if (settings.editor == null) {
      final chosen = await pickEditor(context);
      if (chosen == null) return;
      settings.editor = chosen;
      await settings.save();
    }
    await services.host.open(
      services.backend.client,
      [file],
      program: settings.editor,
      edit: true,
    );
  } catch (error) {
    if (context.mounted) await showProblem(context, error);
  }
}

Future<void> openWith(BuildContext context, List<FileRef> files) async {
  if (files.isEmpty) return;
  final services = Services.of(context);
  final type = services.host.typeOf(files.first.entry);
  final chosen = await showSheet<Program>(
    context,
    (_) => _Programs(type: type),
  );
  if (chosen == null) return;
  try {
    await services.host.open(services.backend.client, [
      for (final f in files) f.location,
    ], program: chosen);
  } catch (error) {
    if (context.mounted) await showProblem(context, error);
  }
}

Future<Program?> changeDefault(BuildContext context, FileType type) =>
    showSheet<Program>(context, (_) => _Programs(type: type, setDefault: true));

class _Programs extends StatefulWidget {
  const _Programs({this.type, this.setDefault = false});
  final FileType? type;
  final bool setDefault;

  @override
  State<_Programs> createState() => _ProgramsState();
}

class _ProgramsState extends State<_Programs> {
  final _filter = TextEditingController();
  late final _programs = _load();
  bool _always = false;
  bool _busy = false;

  Future<({List<Program> programs, Program? first})> _load() async {
    final host = Services.of(context).host;
    final mime = widget.type?.mime ?? 'text/plain';
    final recommended = await host.programsFor(mime);
    final all = await host.allPrograms();
    final ids = <String>{};
    return (
      programs: [
        for (final p in recommended.followedBy(all))
          if (ids.add(p.id)) p,
      ],
      first: recommended.firstOrNull,
    );
  }

  Future<void> _choose(Program program) async {
    if (_busy) return;
    if (widget.setDefault || _always) {
      _busy = true;
      try {
        await Services.of(context).host
            .setDefaultProgram(widget.type!.mime, program);
      } catch (error) {
        _busy = false;
        if (mounted) await showProblem(context, error);
        return;
      }
    }
    if (mounted) Navigator.pop(context, program);
  }

  @override
  void dispose() {
    _filter.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final t = AppLocalizations.of(context);
    final type = widget.type;
    return FileDialog(
      title: type == null
          ? t.programEditor
          : widget.setDefault
          ? t.opDefault
          : t.cmdOpenWith,
      scrollable: false,
      child: FutureBuilder(
        future: _programs,
        builder: (context, snapshot) {
          if (snapshot.hasError) return ErrorMessage(snapshot.error!);
          if (!snapshot.hasData) return Text(t.dialogLoading);
          Iterable<Program> matching(String value) {
            final query = value.toLowerCase();
            return snapshot.requireData.programs.where(
              (p) => p.name.toLowerCase().contains(query),
            );
          }

          final programs = matching(_filter.text).toList();
          return Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              FileField(
                t.programFilter,
                controller: _filter,
                autofocus: true,
                onChanged: (_) => setState(() {}),
                onSubmitted: (value) {
                  final match = matching(value).firstOrNull;
                  if (match != null) _choose(match);
                },
              ),
              const SizedBox(height: 8),
              if (programs.isEmpty) Text(t.programNone),
              Flexible(
                fit: isPhone(context) ? FlexFit.tight : FlexFit.loose,
                child: ListView.builder(
                  shrinkWrap: !isPhone(context),
                  itemCount: programs.length,
                  itemBuilder: (context, i) {
                    final p = programs[i];
                    return FileRow(
                      onPressed: () => _choose(p),
                      child: Text(
                        p == snapshot.requireData.first
                            ? '${p.name} · ${t.opDefaultMark}'
                            : p.name,
                      ),
                    );
                  },
                ),
              ),
              if (type != null && !widget.setDefault)
                CheckRow(
                  t.opAlways(type.description),
                  _always,
                  () => setState(() => _always = !_always),
                ),
            ],
          );
        },
      ),
    );
  }
}
