import 'package:material_ui/material_ui.dart';

import '../backend/models.dart' hide ConnectionState;
import '../l10n/app_localizations.dart';
import '../services.dart';
import '../ui/ui.dart';
import 'common.dart';

Future<void> showTrash(BuildContext context, String fs) =>
    showSheet<void>(context, (_) => _Trash(fs));

class _Trash extends StatefulWidget {
  const _Trash(this.fs);
  final String fs;
  @override
  State<_Trash> createState() => _TrashState();
}

class _TrashState extends State<_Trash> {
  late final _client = Services.of(context).backend.client;
  late Future<List<Trashed>> _items = _client.trash(widget.fs);
  final _selected = <String>{};
  bool _busy = false;

  Future<void> _act(
    List<Trashed> items, {
    bool restore = false,
    bool empty = false,
  }) async {
    if (_busy || (!empty && _selected.isEmpty)) return;
    final ids = _selected.toList();
    final t = AppLocalizations.of(context);
    if (!restore) {
      final label = ids.length == 1
          ? items.firstWhere((e) => e.id == ids.first).name
          : t.jobSummary(Formats.of(context).number(ids.length));
      final ok = await confirmAction(
        context,
        empty ? t.opEmptyBin : t.cmdPermanent,
        empty ? t.opEmptyPrompt : '$label\n\n${t.opDeletePrompt}',
        t.cmdPermanent,
      );
      if (!mounted || !ok) return;
    }
    setState(() => _busy = true);
    try {
      if (restore) {
        await _client.restore(widget.fs, ids);
      } else if (empty) {
        await _client.emptyTrash(widget.fs);
      } else {
        await _client.deleteTrashed(widget.fs, ids);
      }
    } catch (error) {
      if (mounted) await showProblem(context, error);
    } finally {
      if (mounted) {
        setState(() {
          _selected.clear();
          _busy = false;
          _items = _client.trash(widget.fs);
        });
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final t = AppLocalizations.of(context);
    final fmt = Formats.of(context);
    return FutureBuilder(
      future: _items,
      builder: (context, snapshot) {
        final items = snapshot.data ?? const <Trashed>[];
        final enabled = !_busy && _selected.isNotEmpty;
        return FileDialog(
          title: t.cmdBin,
          width: 860,
          scrollable: false,
          actions: [
            if (snapshot.hasError)
              FileButton(
                t.dialogRetry,
                () => setState(() => _items = _client.trash(widget.fs)),
              ),
            if (items.isNotEmpty &&
                snapshot.connectionState == ConnectionState.done) ...[
              FileButton(
                t.opEmptyBin,
                _busy ? null : () => _act(items, empty: true),
              ),
              if (isPhone(context))
                ToolButton(
                  Icons.delete_forever_outlined,
                  t.cmdPermanent,
                  enabled ? () => _act(items) : null,
                )
              else
                FileButton(t.cmdPermanent, enabled ? () => _act(items) : null),
              FileButton(
                t.opRestore,
                enabled ? () => _act(items, restore: true) : null,
                primary: true,
              ),
            ],
          ],
          child: snapshot.hasError
              ? ErrorMessage(snapshot.error!)
              : snapshot.connectionState != ConnectionState.done
              ? Text(t.dialogLoading)
              : items.isEmpty
              ? Text(t.opBinEmpty)
              : ListView.separated(
                  itemCount: items.length,
                  separatorBuilder: (_, _) => const Divider(),
                  itemBuilder: (context, i) {
                    final item = items[i];
                    final selected = _selected.contains(item.id);
                    final deleted = fmt.date(
                      DateTime.fromMicrosecondsSinceEpoch(item.deleted ~/ 1000),
                    );
                    return FileRow(
                      selected: selected,
                      autofocus: i == 0,
                      onPressed: _busy
                          ? null
                          : () => setState(() {
                              if (selected) {
                                _selected.remove(item.id);
                              } else {
                                _selected.add(item.id);
                              }
                            }),
                      child: Row(
                        children: [
                          Icon(
                            selected
                                ? Icons.check_box_outlined
                                : Icons.check_box_outline_blank,
                          ),
                          const SizedBox(width: 8),
                          Expanded(
                            child: Column(
                              crossAxisAlignment: CrossAxisAlignment.stretch,
                              children: [
                                Text(
                                  item.name,
                                  style: const TextStyle(
                                    fontWeight: FontWeight.bold,
                                  ),
                                ),
                                Text(
                                  item.path.endsWith('/${item.name}')
                                      ? Location(item.path).parent.path
                                      : item.path,
                                ),
                                Text(
                                  '${t.opDeleted} $deleted · ${fmt.size(item.size)}',
                                ),
                              ],
                            ),
                          ),
                        ],
                      ),
                    );
                  },
                ),
        );
      },
    );
  }
}
