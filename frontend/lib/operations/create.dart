import 'package:material_ui/material_ui.dart';

import '../backend/address.dart';
import '../backend/models.dart';
import '../l10n/app_localizations.dart';
import '../services.dart';
import '../ui/ui.dart';
import 'common.dart';
import 'programs.dart';

Future<Location?> createFolder(BuildContext context, Location parent) =>
    showSheet<Location>(context, (_) => _Create(parent, folder: true));

Future<Location?> createTextFile(BuildContext context, Location parent) async {
  final location = await showSheet<Location>(
    context,
    (_) => _Create(parent, folder: false),
  );
  if (location != null && context.mounted) await editFile(context, location);
  return location;
}

class _Create extends StatefulWidget {
  const _Create(this.parent, {required this.folder});
  final Location parent;
  final bool folder;
  @override
  State<_Create> createState() => _CreateState();
}

class _CreateState extends State<_Create> {
  final _name = TextEditingController();
  final _focus = FocusNode();
  Widget? _error;
  bool _busy = false;

  @override
  void dispose() {
    _name.dispose();
    _focus.dispose();
    super.dispose();
  }

  Future<void> _create() async {
    if (_busy) return;
    if (!validName(_name.text)) {
      setState(() {
        _error = Revealed(
          const ErrorMessage(BackendError(ErrorCode.invalid, '')),
        );
      });
      _focus.requestFocus();
      return;
    }
    final client = Services.of(context).backend.client;
    final location = widget.parent.child(_name.text);
    setState(() => _busy = true);
    try {
      if (widget.folder) {
        await client.createFolder(location);
      } else {
        await client.createFile(location);
      }
      if (mounted) finishSheet(context, location);
    } catch (error) {
      if (!mounted) return;
      setState(() {
        _error = Revealed(ErrorMessage(error));
        _busy = false;
      });
      _focus.requestFocus();
    }
  }

  @override
  Widget build(BuildContext context) {
    final t = AppLocalizations.of(context);
    return FileDialog(
      title: widget.folder ? t.cmdMkdir : t.cmdNewText,
      actions: [
        FileButton(t.dialogCancel, () => Navigator.pop(context)),
        FileButton(t.opCreate, _busy ? null : _create, primary: true),
      ],
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        spacing: 12,
        children: [
          Text(Services.of(context).backend.address(widget.parent)),
          FileField(
            t.opName,
            controller: _name,
            focusNode: _focus,
            autofocus: true,
            onSubmitted: (_) => _create(),
          ),
          ?_error,
        ],
      ),
    );
  }
}
