import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../backend/models.dart' hide ConnectionState;
import '../l10n/app_localizations.dart';
import '../operations/common.dart';
import 'controller.dart';

String displayPath(Location folder) =>
    folder.isLocal ? folder.path : folder.toString();

Location? resolvePath(
  String value,
  Location base,
  List<Connection> connections,
) {
  var fs = base.fs;
  final colon = value.indexOf(':/');
  if (colon > 0 && !value.substring(0, colon).contains('/')) {
    final name = value.substring(0, colon);
    if (name == local) {
      fs = local;
    } else {
      final match = connections
          .where((c) => c.id == name || c.name == name)
          .firstOrNull;
      if (match == null) return null;
      fs = match.id;
    }
    value = value.substring(colon + 1);
  }
  if (value.isEmpty) return null;
  var folder = value.startsWith('/') ? Location('/', fs: fs) : base;
  for (final part in value.split('/')) {
    if (part.isEmpty || part == '.') continue;
    folder = part == '..' ? folder.parent : folder.child(part);
  }
  return folder;
}

class InlineEdit extends StatefulWidget {
  const InlineEdit(this.panel, {super.key});
  final PanelController panel;
  @override
  State<InlineEdit> createState() => _InlineEditState();
}

class _InlineEditState extends State<InlineEdit> {
  late final _folder = widget.panel.folder;
  late final _row = widget.panel.editing == null ? null : widget.panel.current;
  late final _old = _row?.entry.name;
  late final _value = _old ?? displayPath(_folder);
  late final _text = TextEditingController(text: _value)
    ..selection = TextSelection(
      baseOffset: 0,
      extentOffset: _old == null
          ? _value.length
          : widget.panel.current!.stem.length,
    );
  final _focus = FocusNode();
  bool _busy = false;

  @override
  void initState() {
    super.initState();
    _focus.addListener(_focusChanged);
    _focus.requestFocus();
  }

  void _focusChanged() {
    if (!_focus.hasFocus && !_busy) widget.panel.endEdit();
  }

  @override
  void dispose() {
    _focus.removeListener(_focusChanged);
    _focus.dispose();
    _text.dispose();
    super.dispose();
  }

  Future<void> _submit(String value) async {
    if (_busy) return;
    final panel = widget.panel;
    _busy = true;
    try {
      if (_old == null) {
        final next = resolvePath(value, _folder, panel.backend.connections);
        if (next == null) {
          throw BackendError(
            ErrorCode.invalid,
            AppLocalizations.of(context).panelBadPath,
          );
        }
        panel.endEdit();
        await panel.go(next);
      } else {
        if (value == _old) {
          panel.endEdit();
          return;
        }
        if (value.isEmpty ||
            value == '.' ||
            value == '..' ||
            value.contains('/') ||
            value.contains('\x00')) {
          throw BackendError(ErrorCode.invalid, value);
        }
        final location = panel.file(_row!).location;
        await panel.backend.client.rename(
          location,
          location.parent.child(value).path,
        );
        if (mounted && panel.folder == _folder) panel.renamed(_row, value);
        panel.backend.refresh(location.parent);
      }
    } catch (e) {
      if (mounted) await showProblem(context, e);
      if (mounted) _focus.requestFocus();
    } finally {
      _busy = false;
    }
  }

  @override
  Widget build(BuildContext context) => CallbackShortcuts(
    bindings: {
      const SingleActivator(LogicalKeyboardKey.escape): widget.panel.endEdit,
    },
    child: ColoredBox(
      color: Colors.white,
      child: TextField(
        focusNode: _focus,
        controller: _text,
        selectAllOnFocus: _old == null,
        style: Theme.of(context).textTheme.bodyMedium,
        autocorrect: false,
        enableSuggestions: false,
        onTapOutside: (_) {
          if (!_busy) widget.panel.endEdit();
        },
        decoration: const InputDecoration(
          isDense: true,
          contentPadding: EdgeInsets.symmetric(horizontal: 6, vertical: 3),
        ),
        onSubmitted: _submit,
      ),
    ),
  );
}
