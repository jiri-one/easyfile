import 'package:material_ui/material_ui.dart';

import '../backend/models.dart';
import '../l10n/app_localizations.dart';
import '../platform/host.dart';
import '../services.dart';
import '../ui/ui.dart';
import 'common.dart';

Future<Program?> pickEditor(BuildContext context) =>
    showSheet<Program>(context, (context) => const _Programs());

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
    await services.host.open(services.backend.client, [file], settings.editor);
  } catch (error) {
    if (context.mounted) await showProblem(context, error);
  }
}

class _Programs extends StatefulWidget {
  const _Programs();

  @override
  State<_Programs> createState() => _ProgramsState();
}

class _ProgramsState extends State<_Programs> {
  final _filter = TextEditingController();
  late final _programs = Services.of(context).host.allPrograms();

  @override
  void dispose() {
    _filter.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final t = AppLocalizations.of(context);
    return FileDialog(
      title: t.programEditor,
      scrollable: false,
      child: FutureBuilder(
        future: _programs,
        builder: (context, snapshot) {
          if (snapshot.hasError) return ErrorMessage(snapshot.error!);
          if (!snapshot.hasData) return Text(t.dialogLoading);
          final query = _filter.text.toLowerCase();
          final programs = snapshot.requireData
              .where((p) => p.name.toLowerCase().contains(query))
              .toList();
          return Column(
            children: [
              FileField(
                t.programFilter,
                controller: _filter,
                autofocus: true,
                onChanged: (_) => setState(() {}),
                onSubmitted: (_) {
                  if (programs.isNotEmpty) {
                    Navigator.pop(context, programs.first);
                  }
                },
              ),
              const SizedBox(height: 8),
              if (programs.isEmpty) Text(t.programNone),
              Expanded(
                child: ListView.builder(
                  itemCount: programs.length,
                  itemBuilder: (context, i) => FileRow(
                    onPressed: () => Navigator.pop(context, programs[i]),
                    child: Text(programs[i].name),
                  ),
                ),
              ),
            ],
          );
        },
      ),
    );
  }
}
