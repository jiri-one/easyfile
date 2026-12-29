import 'package:material_ui/material_ui.dart' hide ConnectionState;

import '../backend/models.dart';
import '../l10n/app_localizations.dart';
import '../operations/common.dart';
import '../services.dart';
import '../ui/ui.dart';
import 'connect.dart';
import 'editor.dart';

export 'access.dart' show showAccess;
export 'connect.dart' show connectTo;

Future<Location?> showConnections(BuildContext context) =>
    showSheet<Location>(context, (_) => const _Connections());

/// Connects when needed and finds the folder where the connection opens.
Future<Location?> openConnection(
  BuildContext context,
  Connection connection, {
  String? code,
}) async {
  final client = Services.of(context).backend.client;
  if (connection.state != ConnectionState.online &&
      !await connectMachine(context, connection, code: code)) {
    return null;
  }
  var path = connection.path;
  try {
    if (path.isEmpty) {
      final places = await client.places(connection.id);
      path = places.firstOrNull?.path ?? '/';
    }
    return Location(path, fs: connection.id);
  } catch (error) {
    if (context.mounted) await showProblem(context, error);
    return null;
  }
}

class _Connections extends StatelessWidget {
  const _Connections();

  Future<void> _open(
    BuildContext context,
    Connection connection, {
    String? code,
  }) async {
    final folder = await openConnection(context, connection, code: code);
    if (folder != null && context.mounted) finishSheet(context, folder);
  }

  Future<void> _remove(BuildContext context, Connection c) async {
    final t = AppLocalizations.of(context);
    final client = Services.of(context).backend.client;
    if (await confirmAction(
      context,
      t.connRemove,
      t.connRemoveQuestion(c.name),
      t.connRemove,
    )) {
      try {
        await client.removeConnection(c.id);
      } catch (error) {
        if (!context.mounted) return;
        final busy = error is BackendError && error.code == ErrorCode.invalid;
        await showProblem(context, error, reason: busy ? t.connBusy : null);
      }
    }
  }

  Future<void> _disconnect(BuildContext context, Connection c) async {
    try {
      await Services.of(context).backend.client.disconnect(c.id);
    } catch (error) {
      if (context.mounted) await showProblem(context, error);
    }
  }

  @override
  Widget build(BuildContext context) {
    final backend = Services.of(context).backend;
    final t = AppLocalizations.of(context);
    return ListenableBuilder(
      listenable: backend,
      builder: (context, _) {
        final items = backend.connections;
        return FileDialog(
          title: t.cmdConnections,
          width: 800,
          scrollable: false,
          actions: [
            FileButton(
              t.connAdd,
              () async {
                final saved = await editConnection(context);
                if (saved != null && context.mounted) {
                  await _open(context, saved.connection, code: saved.code);
                }
              },
              primary: true,
              autofocus: items.isEmpty,
            ),
          ],
          child: items.isEmpty
              ? Text(t.connEmpty)
              : ListView.separated(
                  shrinkWrap: !isPhone(context),
                  itemCount: items.length,
                  separatorBuilder: (_, _) => const Divider(),
                  itemBuilder: (_, i) {
                    final c = items[i];
                    final state = switch (c.state) {
                      ConnectionState.online => t.connOnline,
                      ConnectionState.offline => t.connOffline,
                      ConnectionState.connecting => t.connConnecting,
                    };
                    final row = FileRow(
                      autofocus: i == 0,
                      onPressed: () => _open(context, c),
                      child: Padding(
                        padding: const EdgeInsets.all(4),
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            Text(
                              c.name,
                              style: const TextStyle(
                                fontWeight: FontWeight.bold,
                              ),
                            ),
                            Text('${protocol(c.kind)} · ${c.address} · $state'),
                            if (c.error case final error?)
                              Text(errorMessage(context, error)),
                          ],
                        ),
                      ),
                    );
                    final actions = Wrap(
                      alignment: WrapAlignment.end,
                      spacing: 4,
                      children: [
                        if (c.state == ConnectionState.online)
                          ToolButton(
                            Icons.link_off,
                            t.connDisconnect,
                            () => _disconnect(context, c),
                          ),
                        ToolButton(
                          Icons.edit_outlined,
                          t.connEdit,
                          () => editConnection(context, c),
                        ),
                        ToolButton(
                          Icons.delete_outline,
                          t.connRemove,
                          () => _remove(context, c),
                        ),
                      ],
                    );
                    if (isPhone(context)) {
                      return Column(
                        crossAxisAlignment: CrossAxisAlignment.stretch,
                        children: [row, actions],
                      );
                    }
                    return Row(
                      spacing: 8,
                      children: [
                        Expanded(child: row),
                        actions,
                      ],
                    );
                  },
                ),
        );
      },
    );
  }
}
