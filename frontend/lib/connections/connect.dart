import 'package:material_ui/material_ui.dart';

import '../backend/models.dart';
import '../l10n/app_localizations.dart';
import '../operations/common.dart';
import '../services.dart';
import '../ui/ui.dart';

String normalizeCode(String input) =>
    input.replaceAll(RegExp(r'[\s-]'), '').toUpperCase();
bool validCode(String code) => RegExp(r'^[A-HJ-NP-Z2-9]{16}$').hasMatch(code);

Future<bool> connectTo(BuildContext context, Connection connection) =>
    connectMachine(context, connection);

Future<bool> connectMachine(
  BuildContext context,
  Connection connection, {
  String? code,
}) async =>
    await showSheet<bool>(context, (_) => _Connect(connection, code)) ?? false;

class _Connect extends StatefulWidget {
  const _Connect(this.connection, this.code);
  final Connection connection;
  final String? code;
  @override
  State<_Connect> createState() => _ConnectState();
}

class _ConnectState extends State<_Connect> {
  final _input = TextEditingController();
  final _focus = FocusNode();
  bool _save = false;
  bool _showPassword = false;
  bool _invalid = false;
  bool _busy = false;
  Object? _error;

  ErrorCode? get _reason =>
      _error is BackendError ? (_error as BackendError).code : null;
  bool get _newKey =>
      _reason == ErrorCode.hostKeyChanged &&
      widget.connection.kind == ConnectionKind.easyfile;
  bool get _code =>
      _reason == ErrorCode.needsCode ||
      _reason == ErrorCode.wrongCode ||
      _newKey;
  bool get _password => _reason == ErrorCode.needsPassword;
  bool get _unknown => _reason == ErrorCode.unknownHost;

  @override
  void initState() {
    super.initState();
    _tryConnect(initialCode: widget.code);
  }

  @override
  void dispose() {
    _input.dispose();
    _focus.dispose();
    super.dispose();
  }

  Future<void> _tryConnect({String? initialCode}) async {
    if (_busy) return;
    final code = _code ? normalizeCode(_input.text) : initialCode;
    if (code != null && !validCode(code)) {
      setState(() => _invalid = true);
      _focus.requestFocus();
      return;
    }
    final client = Services.of(context).backend.client;
    setState(() {
      _invalid = false;
      _busy = true;
    });
    try {
      final result = await client.connect(
        widget.connection.id,
        code: code,
        password: _password ? _input.text : null,
        save: _password && _save,
        hostKey: _unknown ? (_error as BackendError).message : null,
      );
      if (result.error case final error?) throw error;
      if (mounted) finishSheet(context, true);
    } catch (error) {
      if (!mounted) return;
      setState(() {
        _busy = false;
        _error = error;
        _input.clear();
      });
      if (_code || _password) _focus.requestFocus();
    }
  }

  @override
  Widget build(BuildContext context) {
    final t = AppLocalizations.of(context);
    final prompt = _code || _password;
    final terminal = !prompt && !_unknown && !_busy;
    return FileDialog(
      title: widget.connection.name,
      actions: [
        FileButton(
          terminal ? t.dialogClose : t.dialogCancel,
          () => Navigator.pop(context, false),
          autofocus: _unknown || terminal,
          primary: _unknown,
        ),
        if (!_busy && !terminal)
          FileButton(
            _unknown ? t.connTrust : t.panelConnect,
            _tryConnect,
            primary: !_unknown,
          ),
      ],
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        spacing: 12,
        children: [
          Text(widget.connection.address),
          if (_busy)
            Text(t.connConnecting)
          else if (terminal)
            ErrorMessage(_error!)
          else if (_unknown) ...[
            Text(t.dialogUnknownHost),
            Text(
              '${t.connFingerprint}\n${(_error as BackendError).message}',
              style: const TextStyle(fontWeight: FontWeight.bold),
            ),
          ] else ...[
            if (_newKey) Text(t.connNewKey),
            if (_code) Text(t.connPairHint),
            if (_reason == ErrorCode.wrongCode) Text(t.dialogWrongCode),
            FileField(
              _password ? t.connPassword : t.connCode,
              controller: _input,
              focusNode: _focus,
              obscureText: _password && !_showPassword,
              suffixIcon: _password
                  ? ToolButton(
                      _showPassword
                          ? Icons.visibility_off_outlined
                          : Icons.visibility_outlined,
                      _showPassword ? t.connHidePassword : t.connShowPassword,
                      () => setState(() => _showPassword = !_showPassword),
                    )
                  : null,
              onSubmitted: (_) => _tryConnect(),
            ),
            if (_invalid) Text(t.connValidCode),
            if (_password)
              CheckRow(
                t.connSavePassword,
                _save,
                () => setState(() => _save = !_save),
              ),
          ],
        ],
      ),
    );
  }
}
