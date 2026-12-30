import 'dart:async';

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../backend/models.dart';
import '../l10n/app_localizations.dart';
import '../operations/common.dart';
import '../services.dart';
import '../ui/ui.dart';
import 'connect.dart';

Future<void> showAccess(BuildContext context) =>
    showSheet<void>(context, (_) => const _Access());

class _Access extends StatefulWidget {
  const _Access();
  @override
  State<_Access> createState() => _AccessState();
}

class _AccessState extends State<_Access> {
  late final _backend = Services.of(context).backend;
  late final _client = _backend.client;
  final _name = TextEditingController();
  late final StreamSubscription<Device> _events;
  final _devices = <String, Device>{};
  BackendSettings? _settings;
  Pairing? _pairing;
  Timer? _timer;
  Widget? _error;
  bool _busy = false;
  bool _copied = false;
  bool _restricted = false;
  late final AppLifecycleListener _lifecycle;

  Future<void> _checkBackground() async {
    final restricted = await Services.of(context).host.backgroundRestricted();
    if (mounted && restricted != _restricted) {
      setState(() => _restricted = restricted);
    }
  }

  @override
  void initState() {
    super.initState();
    _lifecycle = AppLifecycleListener(onResume: _checkBackground);
    _checkBackground();
    _events = _backend.pairedDevices.listen((device) {
      setState(() {
        _devices[device.id] = device;
        _clear();
      });
    });
    _load();
  }

  @override
  void dispose() {
    _lifecycle.dispose();
    _events.cancel();
    _timer?.cancel();
    _name.dispose();
    if (_pairing != null) _stop();
    super.dispose();
  }

  Future<void> _run(Future<void> Function() task) async {
    if (_busy) return;
    setState(() {
      _error = null;
      _busy = true;
    });
    try {
      await task();
    } catch (error) {
      _error = Revealed(ErrorMessage(error));
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _load() => _run(() async {
    final settings = await _client.settings();
    final devices = await _client.devices();
    if (!mounted) return;
    _settings = settings;
    _name.text = settings.name;
    for (final d in devices) {
      _devices.putIfAbsent(d.id, () => d);
    }
  });

  void _clear() {
    _timer?.cancel();
    _pairing = null;
    _copied = false;
  }

  Future<void> _stop() async {
    try {
      await _client.stopPairing();
      _clear();
    } catch (_) {
      if (mounted) rethrow;
    }
  }

  Future<void> _save(bool listen) => _run(() async {
    final settings = BackendSettings(name: _name.text.trim(), listen: listen);
    if (!listen && _pairing != null) await _stop();
    _settings = await _client.saveSettings(settings);
    if (mounted) _name.text = _settings!.name;
  });

  Future<void> _pair() => _run(() async {
    final pairing = await _client.startPairing();
    if (!mounted) {
      await _stop();
      return;
    }
    _pairing = pairing;
    _timer = Timer(
      _date(pairing.expires).difference(DateTime.now()),
      () => setState(_clear),
    );
  });

  DateTime _date(int time) => DateTime.fromMicrosecondsSinceEpoch(time ~/ 1000);

  Future<void> _remove(Device device) async {
    final t = AppLocalizations.of(context);
    if (await confirmAction(
          context,
          t.connRevoke,
          t.connRevokeQuestion(device.name),
          t.connRevoke,
        ) &&
        mounted) {
      await _run(() async {
        await _client.removeDevice(device.id);
        _devices.remove(device.id);
      });
    }
  }

  Future<void> _removeAll() async {
    final t = AppLocalizations.of(context);
    if (await confirmAction(
          context,
          t.connRevokeAll,
          t.connRevokeAllQuestion,
          t.connRevokeAll,
        ) &&
        mounted) {
      await _run(() async {
        await _client.removeDevices();
        _devices.clear();
        _clear();
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final t = AppLocalizations.of(context);
    final settings = _settings;
    final fmt = Formats.of(context);
    return FileDialog(
      title: isPhone(context) ? t.connAccessShort : t.cmdAccess,
      width: 760,
      actions: [
        if (settings == null && _error != null)
          FileButton(t.dialogRetry, _load),
        FileButton(
          t.dialogClose,
          () => Navigator.pop(context),
          autofocus: true,
        ),
      ],
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        spacing: 10,
        children: [
          ?_error,
          if (settings == null && _busy) Text(t.dialogLoading),
          if (settings != null) ...[
            Padding(
              padding: const EdgeInsets.only(top: 10),
              child: Row(
                children: [
                  Expanded(
                    child: FileField(
                      t.connName,
                      controller: _name,
                      onSubmitted: (_) => _save(settings.listen),
                    ),
                  ),
                  ToolButton(
                    Icons.save_outlined,
                    t.opSave,
                    _busy ? null : () => _save(settings.listen),
                  ),
                ],
              ),
            ),
            CheckRow(
              t.connAccess,
              settings.listen,
              () => _save(!settings.listen),
            ),
            if (_restricted) ...[
              Text(
                t.connBackground,
                style: const TextStyle(fontWeight: FontWeight.bold),
              ),
              Align(
                alignment: Alignment.centerLeft,
                child: FileButton(
                  t.connAppSettings,
                  () => _run(Services.of(context).host.openAppSettings),
                ),
              ),
            ],
            if (settings.listen)
              if (_pairing case final pairing?)
                _code(t, pairing, fmt)
              else
                Align(
                  alignment: Alignment.centerLeft,
                  child: FileButton(
                    t.connNewCode,
                    _busy ? null : _pair,
                    primary: true,
                  ),
                ),
            const Divider(),
            Text(
              t.connDevices,
              style: const TextStyle(fontWeight: FontWeight.bold),
            ),
            if (_devices.isEmpty) Text(t.connNoDevices),
            for (final device in _devices.values)
              Row(
                children: [
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          device.name,
                          style: const TextStyle(fontWeight: FontWeight.bold),
                        ),
                        Text(
                          '${t.connPaired} · ${fmt.date(_date(device.paired))}',
                        ),
                        if (device.seen > 0)
                          Text(
                            '${t.connLastSeen} · ${fmt.date(_date(device.seen))}',
                          ),
                      ],
                    ),
                  ),
                  ToolButton(
                    Icons.link_off,
                    t.connRevoke,
                    _busy ? null : () => _remove(device),
                  ),
                ],
              ),
            if (_devices.isNotEmpty)
              Align(
                alignment: Alignment.centerLeft,
                child: FileButton(t.connRevokeAll, _busy ? null : _removeAll),
              ),
          ],
        ],
      ),
    );
  }

  Widget _code(AppLocalizations t, Pairing pairing, Formats fmt) {
    final raw = normalizeCode(pairing.code);
    final parts = RegExp('.{1,4}').allMatches(raw).map((m) => m[0]!).toList();
    final grouped = parts.join('-');
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      spacing: 8,
      children: [
        Text(t.connCodeHint),
        for (final address in pairing.addresses) Text(address),
        ColoredBox(
          color: wash,
          child: Padding(
            padding: const EdgeInsets.all(8),
            child: Wrap(
              alignment: WrapAlignment.center,
              spacing: 16,
              runSpacing: 4,
              children: [
                for (var start = 0; start < parts.length; start += 2)
                  FittedBox(
                    fit: BoxFit.scaleDown,
                    child: Row(
                      mainAxisSize: MainAxisSize.min,
                      spacing: 16,
                      children: [
                        for (final group in parts.skip(start).take(2))
                          Text(
                            group,
                            style: const TextStyle(
                              fontSize: 26,
                              fontWeight: FontWeight.bold,
                              letterSpacing: 2,
                            ),
                          ),
                      ],
                    ),
                  ),
              ],
            ),
          ),
        ),
        Text(t.connExpires(fmt.date(_date(pairing.expires)))),
        Wrap(
          spacing: 8,
          runSpacing: 6,
          children: [
            FileButton(
              _copied ? t.connCopied : t.connCopy,
              _busy
                  ? null
                  : () => _run(() async {
                      await Clipboard.setData(ClipboardData(text: grouped));
                      if (_pairing == pairing) _copied = true;
                    }),
            ),
            FileButton(t.connStopCode, _busy ? null : () => _run(_stop)),
          ],
        ),
      ],
    );
  }
}
