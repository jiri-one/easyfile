import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../backend/address.dart';
import '../backend/models.dart' hide ConnectionState;
import '../l10n/app_localizations.dart';
import '../operations/common.dart';
import 'controller.dart';
import 'order.dart';

class InlineEdit extends StatefulWidget {
  const InlineEdit(this.panel, {this.row, super.key});
  final PanelController panel;
  final FileItem? row;
  @override
  State<InlineEdit> createState() => _InlineEditState();
}

class _InlineEditState extends State<InlineEdit> {
  late final Location _folder;
  late final _row = widget.row;
  late final _old = _row?.entry.name;
  late final _value = _old ?? widget.panel.backend.address(_folder);
  late final _text = TextEditingController(text: _value)
    ..selection = TextSelection(
      baseOffset: 0,
      extentOffset: _row?.stem.length ?? _value.length,
    );
  final _focus = FocusNode();
  bool _busy = false;

  @override
  void initState() {
    super.initState();
    _folder = widget.panel.folder;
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
        final next = panel.backend.locate(value, _folder);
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
        if (!validName(value)) {
          throw BackendError(ErrorCode.invalid, value);
        }
        if (panel.folder != _folder || panel.editing != _row!.id) return;
        final location = panel.file(_row).location;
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
      child: Center(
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
    ),
  );
}
