import 'package:material_ui/material_ui.dart';

import '../backend/address.dart';
import '../backend/models.dart';
import '../l10n/app_localizations.dart';
import '../operations/common.dart';
import '../services.dart';
import '../ui/ui.dart';
import 'connect.dart';

String protocol(ConnectionKind kind) => switch (kind) {
  ConnectionKind.easyfile => 'EasyFile',
  ConnectionKind.sftp => 'SSH / SFTP',
  ConnectionKind.ftp => 'FTP',
};

typedef SavedConnection = ({Connection connection, String? code});

Future<SavedConnection?> editConnection(
  BuildContext context, [
  Connection? connection,
]) => showSheet<SavedConnection>(context, (_) => _Editor(connection));

class _Editor extends StatefulWidget {
  const _Editor(this.connection);
  final Connection? connection;
  @override
  State<_Editor> createState() => _EditorState();
}

class _EditorState extends State<_Editor> {
  late final _client = Services.of(context).backend.client;
  late final _name = TextEditingController(text: widget.connection?.name);
  late final _address = TextEditingController(
    text: widget.connection?.address.replaceFirst(RegExp(r'^ftps?://'), ''),
  );
  late final _user = TextEditingController(text: widget.connection?.user);
  late String _keyFile = widget.connection?.keyFile ?? '';
  late final _key = TextEditingController(text: displayName(_keyFile));
  late final _path = TextEditingController(
    text: displayName(widget.connection?.path ?? ''),
  );
  final _code = TextEditingController();
  late ConnectionKind _kind =
      widget.connection?.kind ?? ConnectionKind.easyfile;
  late bool _tls = widget.connection?.address.startsWith('ftps://') ?? false;
  Widget? _error;
  bool _saving = false;
  Map<TextEditingController, Widget> _wrong = {};

  @override
  void dispose() {
    for (final controller in [_name, _address, _user, _key, _path, _code]) {
      controller.dispose();
    }
    super.dispose();
  }

  Future<void> _hosts() async {
    final t = AppLocalizations.of(context);
    final hosts = _client.sshHosts();
    final selected = await showSheet<SshHost>(
      context,
      (context) => FileDialog(
        title: t.connHosts,
        scrollable: false,
        child: FutureBuilder(
          future: hosts,
          builder: (context, snapshot) {
            if (snapshot.hasError) return ErrorMessage(snapshot.error!);
            if (!snapshot.hasData) return Text(t.dialogLoading);
            final data = snapshot.requireData;
            if (data.isEmpty) return Text(t.connNoHosts);
            return ListView.builder(
              itemCount: data.length,
              itemBuilder: (context, i) {
                final host = data[i];
                return FileRow(
                  autofocus: i == 0,
                  onPressed: () => Navigator.pop(context, host),
                  child: Text('${host.alias} · ${host.address}'),
                );
              },
            );
          },
        ),
      ),
    );
    if (selected == null || !mounted) return;
    if (_name.text.isEmpty) _name.text = selected.alias;
    _address.text = selected.address;
    _user.text = selected.user;
    _keyFile = selected.keyFile;
    _key.text = displayName(_keyFile);
  }

  Future<void> _save() async {
    if (_saving) return;
    final t = AppLocalizations.of(context);
    final easy = _kind == ConnectionKind.easyfile;
    final code = easy ? normalizeCode(_code.text) : '';
    var address = _address.text.trim();
    setState(() {
      _error = null;
      _wrong = {
        if (address.isEmpty) _address: fieldError(context, t.connNoAddress),
        if (code.isNotEmpty && !validCode(code))
          _code: fieldError(context, t.connValidCode),
        if (_path.text.isNotEmpty && !_path.text.startsWith('/'))
          _path: fieldError(context, t.connFullPath),
      };
    });
    if (_wrong.isNotEmpty) return;
    final name = _name.text.trim().isEmpty ? address : _name.text.trim();
    if (_kind == ConnectionKind.ftp) {
      address = address.replaceFirst(RegExp(r'^ftps?://'), '');
      if (_tls) address = 'ftps://$address';
    }
    final connection = Connection(
      id: widget.connection?.id ?? '',
      kind: _kind,
      name: name,
      address: address,
      user: easy ? '' : _user.text.trim(),
      path: editedPath(widget.connection?.path ?? '', _path.text),
      keyFile: _kind == ConnectionKind.sftp
          ? editedPath(_keyFile, _key.text)
          : '',
    );
    setState(() => _saving = true);
    try {
      final saved = widget.connection == null
          ? await _client.addConnection(connection)
          : await _client.saveConnection(connection);
      if (mounted) {
        finishSheet<SavedConnection>(context, (
          connection: saved,
          code: code.isEmpty ? null : code,
        ));
      }
    } catch (error) {
      if (mounted) {
        setState(() {
          _saving = false;
          if (error is BackendError && error.code == ErrorCode.invalid) {
            _wrong = {_address: fieldError(context, t.connNoAddress)};
          } else {
            _error = Revealed(ErrorMessage(error));
          }
        });
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final t = AppLocalizations.of(context);
    final add = widget.connection == null;
    return FileDialog(
      title: add ? t.connAdd : t.connEdit,
      width: 720,
      actions: [
        FileButton(t.dialogCancel, () => Navigator.pop(context)),
        FileButton(
          add ? t.panelConnect : t.opSave,
          _saving ? null : _save,
          primary: true,
        ),
      ],
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        spacing: 12,
        children: [
          Wrap(
            spacing: 6,
            runSpacing: 6,
            children: [
              for (final kind in ConnectionKind.values)
                FileButton(
                  protocol(kind),
                  () => setState(() {
                    _kind = kind;
                    _wrong = {};
                    _error = null;
                  }),
                  primary: kind == _kind,
                ),
            ],
          ),
          if (_kind == ConnectionKind.easyfile && add) Text(t.connPairHint),
          if (_kind == ConnectionKind.sftp)
            Align(
              alignment: Alignment.centerLeft,
              child: FileButton(t.connHosts, _hosts),
            ),
          FileField(
            t.connAddress,
            controller: _address,
            autofocus: true,
            error: _wrong[_address],
            onSubmitted: (_) => _save(),
          ),
          if (_kind == ConnectionKind.easyfile && add)
            FileField(
              t.connCode,
              controller: _code,
              error: _wrong[_code],
              onSubmitted: (_) => _save(),
            ),
          if (_kind != ConnectionKind.easyfile)
            FileField(
              t.connUser,
              controller: _user,
              onSubmitted: (_) => _save(),
            ),
          if (_kind == ConnectionKind.sftp)
            FileField(t.connKey, controller: _key, onSubmitted: (_) => _save()),
          if (_kind == ConnectionKind.ftp)
            CheckRow(t.connUseTls, _tls, () => setState(() => _tls = !_tls)),
          FileField(t.opName, controller: _name, onSubmitted: (_) => _save()),
          FileField(
            t.connHome,
            controller: _path,
            error: _wrong[_path],
            onSubmitted: (_) => _save(),
          ),
          ?_error,
        ],
      ),
    );
  }
}
