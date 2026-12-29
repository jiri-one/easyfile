import 'package:flutter/foundation.dart' show listEquals;
import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../backend/models.dart';
import '../l10n/app_localizations.dart';
import '../operations/common.dart';
import '../panels/edit.dart' show displayPath, resolvePath;
import '../services.dart';
import '../ui/file_types.dart';
import '../ui/ui.dart';
import 'limits.dart';
import 'pattern.dart';

typedef SearchRun = ({SearchQuery query, Stream<Found> results});

Future<SearchRun?> askSearch(BuildContext context, SearchQuery last) =>
    showSheet<SearchRun>(context, (_) => _Search(last));

enum _Kind {
  all,
  files,
  folders,
  text(FileGroup.text),
  documents(FileGroup.documents),
  images(FileGroup.images),
  video(FileGroup.video),
  sound(FileGroup.sound),
  archives(FileGroup.archives);

  const _Kind([this.group]);
  final FileGroup? group;

  static _Kind from(SearchQuery query) {
    for (final kind in values) {
      if (listEquals(kind.group?.extensions, query.extensions)) return kind;
    }
    return switch (query.kind) {
      EntryKind.file => files,
      EntryKind.dir => folders,
      _ => all,
    };
  }
}

class _Search extends StatefulWidget {
  const _Search(this.last);

  final SearchQuery last;

  @override
  State<_Search> createState() => _SearchState();
}

String _size(int value) => value == 0 ? '' : '$value';

class _SearchState extends State<_Search> {
  SearchQuery get _last => widget.last;

  late final _folder = TextEditingController(text: displayPath(_last.folder));
  late final _name = PatternController(_last.name)
    ..selection = TextSelection(
      baseOffset: 0,
      extentOffset: _last.name.pattern.length,
    );
  late final _text = PatternController(_last.text);
  late final _min = TextEditingController(text: _size(_last.size.min));
  late final _max = TextEditingController(text: _size(_last.size.max));
  late final _from = TextEditingController(text: formatDay(_last.modified.min));
  late final _to = TextEditingController(text: formatDay(_last.modified.max));
  late bool _hidden = _last.hidden;
  late bool _subfolders = _last.subfolders;
  late _Kind _kind = _Kind.from(_last);
  late Period _period = Period.values.firstWhere(
    (p) => p.limits(DateTime.now()) == _last.modified,
    orElse: () => Period.between,
  );
  final _errors = <TextEditingController, String>{};
  bool _busy = false;
  Object? _error;

  @override
  void dispose() {
    for (final field in [_folder, _name, _text, _min, _max, _from, _to]) {
      field.dispose();
    }
    super.dispose();
  }

  Limits _range(
    TextEditingController low,
    TextEditingController high,
    int? min,
    int? max,
    String invalid,
  ) {
    if (min == null) _errors[low] = invalid;
    if (max == null) _errors[high] = invalid;
    if (min != null && max != null && max != 0 && min != 0 && max < min) {
      _errors[high] = AppLocalizations.of(context).searchRangeError;
    }
    return (min: min ?? 0, max: max ?? 0);
  }

  SearchQuery? _query() {
    final t = AppLocalizations.of(context);
    final locale = Localizations.localeOf(context).toString();
    final base = _last.folder;
    final folder = resolvePath(
      _folder.text.startsWith('${base.fs}:/')
          ? _folder.text.substring(base.fs.length + 1)
          : _folder.text,
      base,
      Services.of(context).backend.connections,
    );
    if (folder == null || folder.path.contains('\x00')) {
      _errors[_folder] = t.panelBadPath;
    }
    final size = _range(
      _min,
      _max,
      parseSize(_min.text),
      parseSize(_max.text),
      t.searchSizeError,
    );
    final modified =
        _period.limits(DateTime.now()) ??
        _range(
          _from,
          _to,
          parseDay(_from.text, locale),
          parseDay(_to.text, locale, end: true),
          t.searchDateError,
        );
    if (_errors.isNotEmpty || folder == null) return null;
    return SearchQuery(
      folder,
      name: _name.match,
      text: _text.match,
      kind: switch (_kind) {
        _Kind.all => null,
        _Kind.folders => EntryKind.dir,
        _ => EntryKind.file,
      },
      extensions: _kind.group?.extensions ?? const [],
      size: size,
      modified: modified,
      hidden: _hidden,
      subfolders: _subfolders,
    );
  }

  Future<void> _submit() async {
    if (_busy) return;
    _errors.clear();
    _error = null;
    final query = _query();
    setState(() => _busy = query != null);
    if (query == null) return;
    try {
      final results = await Services.of(context).backend.client.search(query);
      if (!mounted || ModalRoute.of(context)?.isCurrent != true) {
        await results.listen(null).cancel();
        return;
      }
      Navigator.pop<SearchRun>(context, (query: query, results: results));
    } catch (error) {
      if (!mounted) return;
      setState(() {
        _busy = false;
        if (error is BackendError &&
            error.code == ErrorCode.invalid &&
            (error.message.startsWith('text: ') ||
                error.message.startsWith('name: '))) {
          final field = error.message.startsWith('text: ') ? _text : _name;
          _errors[field] = error.message.substring(6);
          field.focus.requestFocus();
        } else {
          _error = error;
        }
      });
    }
  }

  Widget _field(String label, TextEditingController field, {String? hint}) =>
      TextField(
        controller: field,
        autocorrect: false,
        enableSuggestions: false,
        onSubmitted: (_) => _submit(),
        decoration: InputDecoration(
          labelText: label,
          hintText: hint,
          errorText: _errors[field],
          errorMaxLines: 3,
        ),
      );

  @override
  Widget build(BuildContext context) {
    final t = AppLocalizations.of(context);
    final phone = isPhone(context);
    Widget pair(Widget left, Widget right) => phone
        ? Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            spacing: 10,
            children: [left, right],
          )
        : Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            spacing: 12,
            children: [
              Expanded(child: left),
              Expanded(child: right),
            ],
          );
    final dialog = FileDialog(
      title: t.cmdSearch,
      width: 1000,
      actions: [
        FileButton(t.dialogCancel, () => Navigator.pop(context)),
        FileButton(t.cmdSearch, _busy ? null : _submit, primary: true),
      ],
      child: CallbackShortcuts(
        bindings: {
          const SingleActivator(LogicalKeyboardKey.enter): _submit,
          const SingleActivator(LogicalKeyboardKey.numpadEnter): _submit,
        },
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          spacing: 12,
          children: [
            _field(t.searchWhere, _folder),
            pair(
              CheckRow(
                t.searchSubfolders,
                _subfolders,
                () => setState(() => _subfolders = !_subfolders),
              ),
              CheckRow(
                t.cmdHidden,
                _hidden,
                () => setState(() => _hidden = !_hidden),
              ),
            ),
            PatternField(_name, submit: _submit, error: _errors[_name]),
            PatternField(
              _text,
              submit: _submit,
              contents: true,
              error: _errors[_text],
            ),
            pair(
              _choice(t.searchKind, _kind, {
                _Kind.all: t.searchAll,
                _Kind.files: t.jobFiles,
                _Kind.folders: t.searchFolders,
                _Kind.text: t.searchText,
                _Kind.documents: t.searchDocuments,
                _Kind.images: t.searchImages,
                _Kind.video: t.searchVideo,
                _Kind.sound: t.searchSound,
                _Kind.archives: t.searchArchives,
              }, (kind) => setState(() => _kind = kind)),
              _choice(t.panelModified, _period, {
                Period.any: t.searchAnyTime,
                Period.today: t.searchToday,
                Period.week: t.searchWeek,
                Period.month: t.searchMonth,
                Period.year: t.searchYear,
                Period.between: t.searchBetween,
              }, (period) => setState(() => _period = period)),
            ),
            if (_period == Period.between)
              pair(
                _field(t.searchFrom, _from, hint: '2026-12-29'),
                _field(t.searchTo, _to, hint: '2026-12-31'),
              ),
            pair(
              _field(t.searchSizeFrom, _min, hint: '500 k'),
              _field(t.searchSizeTo, _max, hint: '2 GiB'),
            ),
            if (_error != null) ErrorMessage(_error!),
          ],
        ),
      ),
    );
    return InputDecorationTheme(
      data: InputDecorationTheme.of(context)
          .copyWith(constraints: BoxConstraints(minHeight: phone ? 48 : 44)),
      child: dialog,
    );
  }

  Widget _choice<T>(
    String label,
    T value,
    Map<T, String> items,
    ValueChanged<T> change,
  ) => DropdownButtonFormField<T>(
    initialValue: value,
    style: Theme.of(context).textTheme.bodyLarge,
    isExpanded: true,
    decoration: InputDecoration(labelText: label),
    items: [
      for (final MapEntry(:key, :value) in items.entries)
        DropdownMenuItem(
          value: key,
          child: Text(value, overflow: TextOverflow.ellipsis),
        ),
    ],
    onChanged: (v) {
      if (v != null) change(v);
    },
  );
}
