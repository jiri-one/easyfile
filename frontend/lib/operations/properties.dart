import 'dart:async';

import 'package:material_ui/material_ui.dart';

import '../backend/address.dart';
import '../backend/models.dart';
import '../l10n/app_localizations.dart';
import '../platform/host.dart';
import '../services.dart';
import '../ui/ui.dart';
import 'common.dart';
import 'programs.dart';
import 'transfer.dart';

Future<void> showProperties(BuildContext context, List<FileRef> files) async {
  if (files.isEmpty) return;
  await showSheet<void>(context, (_) => _Properties(files));
}

class _Properties extends StatefulWidget {
  const _Properties(this.files);
  final List<FileRef> files;
  @override
  State<_Properties> createState() => _PropertiesState();
}

class _PropertiesState extends State<_Properties> {
  final _abort = Completer<void>();
  late final _services = Services.of(context);
  late final _single = widget.files.singleOrNull;
  Details? _details;
  int _mode = 0;
  bool _saving = false;
  Widget? _error;
  ({int files, int dirs, int bytes})? _size;
  String? _program;
  FileType? _type;

  @override
  void initState() {
    super.initState();
    final file = _single;
    if (file != null) {
      _mode = file.entry.mode;
      _type = _services.host.typeOf(file.entry);
      _loadDetails(file);
      if (!file.entry.isFolder) _loadProgram();
    }
    if (file == null || file.entry.kind == EntryKind.dir) _count();
  }

  @override
  void dispose() {
    _abort.complete();
    super.dispose();
  }

  Future<void> _loadDetails(FileRef file) async {
    try {
      final details = await _services.backend.client.stat(file.location);
      if (!mounted) return;
      final edited = _mode ^ file.entry.mode;
      setState(() {
        _details = details;
        _mode = (_mode & edited) | (details.entry.mode & ~edited);
      });
    } catch (error) {
      if (mounted) setState(() => _error = Revealed(ErrorMessage(error)));
    }
  }

  Future<void> _loadProgram() async {
    await WidgetsBinding.instance.endOfFrame;
    if (!mounted) return;
    try {
      final programs = await _services.host.programsFor(_type!.mime);
      if (!mounted) return;
      setState(() {
        _program ??=
            programs.firstOrNull?.name ?? AppLocalizations.of(context).opNone;
      });
    } catch (error) {
      if (mounted) setState(() => _error = Revealed(ErrorMessage(error)));
    }
  }

  Future<void> _count() async {
    final client = _services.backend.client;
    try {
      var files = 0, dirs = 0, bytes = 0;
      for (final ref in widget.files) {
        final entry = ref.entry;
        if (entry.kind == EntryKind.dir) {
          final size = await client.size(ref.location, abort: _abort.future);
          if (!mounted) return;
          files += size.files;
          dirs += size.dirs;
          bytes += size.bytes;
        } else {
          bytes += entry.size;
          files++;
        }
      }
      setState(() => _size = (files: files, dirs: dirs, bytes: bytes));
    } catch (error) {
      if (mounted) setState(() => _error = Revealed(ErrorMessage(error)));
    }
  }

  Future<void> _save() async {
    if (_saving) return;
    if (_changed) {
      setState(() => _saving = true);
      try {
        await _services.backend.client.setMode(
          widget.files.single.location,
          _mode,
        );
      } catch (error) {
        if (mounted) {
          setState(() {
            _error = Revealed(ErrorMessage(error));
            _saving = false;
          });
        }
        return;
      }
    }
    if (mounted) finishSheet<void>(context);
  }

  Future<void> _change() async {
    final program = await changeDefault(context, _type!);
    if (program != null && mounted) setState(() => _program = program.name);
  }

  Entry? get _entry => _details?.entry ?? _single?.entry;
  bool get _changed =>
      _entry != null && _entry!.kind != EntryKind.link && _mode != _entry!.mode;

  @override
  Widget build(BuildContext context) {
    final t = AppLocalizations.of(context);
    final fmt = Formats.of(context);
    final details = _details;
    final entry = _entry;
    final size = _size;
    final changed = _changed;
    final pending = _error == null ? '…' : '—';
    final location = widget.files.first.location;
    final parent = location.parent;
    return FileDialog(
      title: t.cmdProperties,
      width: 720,
      actions: [
        if (changed) FileButton(t.dialogCancel, () => Navigator.pop(context)),
        FileButton(
          changed ? t.opSave : t.dialogClose,
          _saving || (changed && details == null) ? null : _save,
          autofocus: true,
          primary: true,
        ),
      ],
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        spacing: 6,
        children: [
          Text(
            selection(context, widget.files),
            style: const TextStyle(fontWeight: FontWeight.bold),
          ),
          if (widget.files.every((f) => f.location.parent == parent))
            _field(t.opPlace, _services.backend.address(parent)),
          if (_type != null) _field(t.opType, _type!.description),
          if (entry?.target case final target?)
            _field(t.opLink, displayName(target)),
          if (entry != null && entry.kind != EntryKind.dir)
            _field(t.panelSize, fmt.size(entry.size))
          else ...[
            _field(
              t.panelSize,
              size != null
                  ? fmt.size(size.bytes)
                  : _error == null
                  ? t.opCount
                  : pending,
            ),
            if (isPhone(context)) ...[
              _field(
                t.jobFiles,
                size == null ? pending : fmt.number(size.files),
              ),
              _field(
                t.searchFolders,
                size == null ? pending : fmt.number(size.dirs),
              ),
            ] else
              _field(
                t.opContents,
                size == null
                    ? pending
                    : t.opSelection(
                        fmt.number(size.dirs),
                        fmt.number(size.files),
                      ),
                fixed: true,
              ),
          ],
          if (entry != null) ...[
            _field(t.panelModified, fmt.date(entry.modifiedTime)),
            _field(t.opOwner, details?.owner ?? pending, fixed: true),
            _field(t.opGroup, details?.group ?? pending, fixed: true),
            if (entry.kind != EntryKind.link) ...[
              const Divider(),
              Text(
                '${t.opPermissions} · ${_mode.toRadixString(8).padLeft(3, '0')}',
                style: const TextStyle(fontWeight: FontWeight.bold),
              ),
              _permissions(t),
            ],
            if (!entry.isFolder) ...[
              const Divider(),
              _field(t.opDefault, _program ?? pending, fixed: true),
              Align(
                alignment: Alignment.centerLeft,
                child: FileButton(t.opChange, _change),
              ),
            ],
          ],
          ?_error,
        ],
      ),
    );
  }

  Widget _field(String label, String value, {bool fixed = false}) {
    Widget content(Widget text) => fixed
        ? SingleChildScrollView(scrollDirection: Axis.horizontal, child: text)
        : text;
    if (!isPhone(context)) {
      return Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Expanded(
            flex: 3,
            child: Text(label, style: const TextStyle(color: secondaryInk)),
          ),
          Expanded(flex: 7, child: content(Text(value))),
        ],
      );
    }
    return content(
      Text.rich(
        TextSpan(
          children: [
            TextSpan(
              text: '$label  ',
              style: const TextStyle(color: secondaryInk),
            ),
            TextSpan(text: value),
          ],
        ),
      ),
    );
  }

  Widget _permissions(AppLocalizations t) {
    final roles = [t.opOwner, t.opGroup, t.opOthers];
    final permissions = [t.opRead, t.opWrite, t.opExecute];
    final compact = isPhone(context);
    final headings = compact ? ['r', 'w', 'x'] : permissions;
    return Table(
      columnWidths: {0: FractionColumnWidth(compact ? .44 : .30)},
      defaultVerticalAlignment: TableCellVerticalAlignment.middle,
      children: [
        TableRow(
          children: [
            const SizedBox.shrink(),
            for (final (i, letter) in headings.indexed)
              Tooltip(
                message: permissions[i],
                child: Text(letter, textAlign: TextAlign.center),
              ),
          ],
        ),
        for (final (row, role) in roles.indexed)
          TableRow(
            children: [
              Text(role),
              for (final (col, permission) in permissions.indexed)
                _bit(1 << (8 - row * 3 - col), '$role · $permission'),
            ],
          ),
      ],
    );
  }

  Widget _bit(int bit, String label) {
    final checked = _mode & bit != 0;
    return Semantics(
      checked: checked,
      child: IconButton(
        icon: checkIcon(checked),
        tooltip: label,
        onPressed: _saving ? null : () => setState(() => _mode ^= bit),
      ),
    );
  }
}
