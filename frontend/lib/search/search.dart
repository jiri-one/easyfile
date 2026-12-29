import 'package:material_ui/material_ui.dart';

import '../backend/models.dart';
import '../l10n/app_localizations.dart';
import '../operations/common.dart';
import '../services.dart';
import '../ui/ui.dart';

typedef SearchRun = ({SearchQuery query, Stream<Found> results});

Future<SearchRun?> askSearch(BuildContext context, SearchQuery last) =>
    showSheet<SearchRun>(context, (_) => _Search(last));

class _Search extends StatefulWidget {
  const _Search(this.last);

  final SearchQuery last;

  @override
  State<_Search> createState() => _SearchState();
}

class _SearchState extends State<_Search> {
  late final _name = TextEditingController(text: widget.last.name.pattern)
    ..selection = TextSelection(
      baseOffset: 0,
      extentOffset: widget.last.name.pattern.length,
    );
  late final _text = TextEditingController(text: widget.last.text.pattern);
  bool _busy = false;
  Object? _error;

  @override
  void dispose() {
    _name.dispose();
    _text.dispose();
    super.dispose();
  }

  Future<void> _submit() async {
    if (_busy) return;
    final last = widget.last;
    final query = SearchQuery(
      last.folder,
      name: TextMatch(
        _name.text,
        regexp: last.name.regexp,
        matchCase: last.name.matchCase,
      ),
      text: TextMatch(
        _text.text,
        regexp: last.text.regexp,
        matchCase: last.text.matchCase,
        words: last.text.words,
      ),
      kind: last.kind,
      extensions: last.extensions,
      size: last.size,
      modified: last.modified,
      hidden: last.hidden,
      subfolders: last.subfolders,
    );
    setState(() => _busy = true);
    try {
      final results = await Services.of(context).backend.client.search(query);
      if (!mounted || ModalRoute.of(context)?.isCurrent != true) {
        await results.listen(null).cancel();
        return;
      }
      Navigator.pop<SearchRun>(context, (query: query, results: results));
    } catch (error) {
      if (mounted) {
        setState(() {
          _error = error;
          _busy = false;
        });
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final t = AppLocalizations.of(context);
    return FileDialog(
      title: t.cmdSearch,
      width: 900,
      actions: [FileButton(t.cmdSearch, _busy ? null : _submit, primary: true)],
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        spacing: 10,
        children: [
          FileField(
            t.panelPattern,
            controller: _name,
            autofocus: true,
            onSubmitted: (_) => _submit(),
          ),
          FileField(t.opText, controller: _text, onSubmitted: (_) => _submit()),
          if (_error != null) ErrorMessage(_error!),
        ],
      ),
    );
  }
}
