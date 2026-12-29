import 'dart:math';

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../backend/models.dart';
import '../l10n/app_localizations.dart';
import '../services.dart';
import '../ui/ui.dart';
import 'common.dart';

Future<void> resolveConflicts(BuildContext context, Job job) =>
    showSheet<void>(context, (_) => _Conflicts(job));

const _choices = [
  Resolution.skip,
  Resolution.rename,
  Resolution.newer,
  Resolution.overwrite,
];

String _label(AppLocalizations t, Resolution resolution) =>
    switch (resolution) {
      Resolution.skip => t.jobSkip,
      Resolution.rename => t.jobKeep,
      Resolution.newer => t.jobNewer,
      Resolution.overwrite => t.jobOverwrite,
      Resolution.ask => t.jobAll,
    };

class _Conflicts extends StatefulWidget {
  const _Conflicts(this.job);
  final Job job;
  @override
  State<_Conflicts> createState() => _ConflictsState();
}

class _ConflictsState extends State<_Conflicts> {
  late final _backend = Services.of(context).backend;
  final _exceptions = <String, Resolution>{};
  final _controller = ScrollController();
  final _focus = FocusNode();
  final _apply = FocusNode();
  ModalRoute<Object?>? _chooser;
  Resolution _all = Resolution.skip;
  int _current = 0;
  bool _sending = false;
  double _extent = 0;

  List<Conflict> get _items => widget.job.conflicts;

  @override
  void initState() {
    super.initState();
    _backend.addListener(_updated);
  }

  void _updated() {
    if (_sending) return;
    final job = _backend.jobs.where((j) => j.id == widget.job.id).firstOrNull;
    if (job?.state == JobState.asking) return;
    _close();
  }

  void _close() {
    final navigator = Navigator.of(context);
    for (final route in [_chooser, ModalRoute.of(context)]) {
      if (route != null && route.isActive) navigator.removeRoute(route);
    }
  }

  @override
  void dispose() {
    _backend.removeListener(_updated);
    _controller.dispose();
    _focus.dispose();
    _apply.dispose();
    super.dispose();
  }

  Future<void> _submit() =>
      _finish(() => _backend.client.answer(widget.job.id, _all, _exceptions));

  /// Replacing files takes a second Enter, on the button.
  void _enter() {
    final replaces = [
      _all,
      ..._exceptions.values,
    ].any((r) => r == Resolution.newer || r == Resolution.overwrite);
    replaces ? _apply.requestFocus() : _submit();
  }

  Future<void> _finish(Future<void> Function() request) async {
    if (_sending) return;
    setState(() => _sending = true);
    try {
      await request();
      if (mounted) _close();
    } catch (error) {
      if (!mounted) return;
      setState(() => _sending = false);
      await showProblem(context, error);
    }
  }

  void _select(int index) {
    if (_items.isEmpty) return;
    setState(() => _current = index.clamp(0, _items.length - 1));
    if (!_controller.hasClients) return;
    final scroll = _controller.position;
    final top = _current * _extent;
    final bottom = top + _extent - scroll.viewportDimension;
    final offset = top < scroll.pixels ? top : max(scroll.pixels, bottom);
    _controller.jumpTo(offset.clamp(0, scroll.maxScrollExtent));
  }

  void _set(Resolution value, {required bool all}) {
    if (all) {
      setState(() => _all = value);
    } else if (_items.isNotEmpty) {
      _exceptions[_items[_current].path] = value;
      _select(_current + 1);
    }
    _focus.requestFocus();
  }

  Future<void> _choose(int index) async {
    _select(index);
    final path = _items[index].path;
    final t = AppLocalizations.of(context);
    final choice = await showSheet<Resolution>(context, (context) {
      _chooser = ModalRoute.of(context);
      return FileDialog(
        title: t.jobAnswer,
        child: Column(
          children: [
            Text(path),
            for (final r in [Resolution.ask, ..._choices])
              FileRow(
                autofocus: r == Resolution.ask,
                selected: (_exceptions[path] ?? Resolution.ask) == r,
                onPressed: () => Navigator.pop(context, r),
                child: Text(_label(t, r)),
              ),
          ],
        ),
      );
    });
    _chooser = null;
    if (mounted && choice != null) {
      if (choice == Resolution.ask) {
        setState(() => _exceptions.remove(path));
      } else {
        _set(choice, all: false);
      }
    }
  }

  Widget _listKeys(Widget child) {
    const keys = [
      LogicalKeyboardKey.digit1,
      LogicalKeyboardKey.digit2,
      LogicalKeyboardKey.digit3,
      LogicalKeyboardKey.digit4,
    ];
    return CallbackShortcuts(
      bindings: {
        const SingleActivator(LogicalKeyboardKey.arrowDown): () =>
            _select(_current + 1),
        const SingleActivator(LogicalKeyboardKey.arrowUp): () =>
            _select(_current - 1),
        const SingleActivator(LogicalKeyboardKey.home): () => _select(0),
        const SingleActivator(LogicalKeyboardKey.end): () =>
            _select(_items.length - 1),
        const SingleActivator(LogicalKeyboardKey.pageUp): () => _select(
          _current - max(1, _controller.position.viewportDimension ~/ _extent),
        ),
        const SingleActivator(LogicalKeyboardKey.pageDown): () => _select(
          _current + max(1, _controller.position.viewportDimension ~/ _extent),
        ),
        // The key may still be down from the dialog that started the job.
        const SingleActivator(LogicalKeyboardKey.enter, includeRepeats: false):
            _enter,
        const SingleActivator(
          LogicalKeyboardKey.numpadEnter,
          includeRepeats: false,
        ): _enter,
        for (final (i, key) in keys.indexed) ...{
          SingleActivator(key): () => _set(_choices[i], all: false),
          SingleActivator(key, shift: true): () => _set(_choices[i], all: true),
        },
      },
      child: Focus(
        autofocus: true,
        focusNode: _focus,
        descendantsAreFocusable: false,
        onKeyEvent: (_, event) {
          if (event is! KeyDownEvent) return KeyEventResult.ignored;
          final n = int.tryParse(event.character ?? '');
          if (n == null || n < 1 || n > _choices.length) {
            return KeyEventResult.ignored;
          }
          _set(_choices[n - 1], all: HardwareKeyboard.instance.isShiftPressed);
          return KeyEventResult.handled;
        },
        child: child,
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final t = AppLocalizations.of(context);
    final fmt = Formats.of(context);
    final compact = isPhone(context) || MediaQuery.sizeOf(context).width < 700;
    final title = compact ? t.jobConflicts : t.jobAnswer;
    final total = widget.job.conflictCount;
    final limited = total > _items.length;
    final height = MediaQuery.textScalerOf(context).scale(14) * 1.3;
    _extent = height * (compact ? 6 : 3) + 18;
    return FileDialog(
      title: limited ? title : '$title (${fmt.number(total)})',
      width: 940,
      scrollable: false,
      actions: [
        if (_exceptions.isNotEmpty)
          ToolButton(
            Icons.restart_alt,
            t.jobReset,
            () => setState(_exceptions.clear),
          ),
        FileButton(
          t.jobStop,
          _sending
              ? null
              : () => _finish(() => _backend.client.cancel(widget.job.id)),
        ),
        FileButton(
          t.jobApply,
          _sending ? null : _submit,
          primary: true,
          focusNode: _apply,
        ),
      ],
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        spacing: 6,
        children: [
          if (limited)
            Text(
              t.jobConflictLimit(fmt.number(_items.length), fmt.number(total)),
            ),
          if (!compact) Text(t.jobInstructions),
          Text(
            _exceptions.isEmpty
                ? t.jobAll
                : '${t.jobAll} · ${t.jobException(fmt.number(_exceptions.length))}',
          ),
          Wrap(
            spacing: 5,
            alignment: compact ? WrapAlignment.center : WrapAlignment.start,
            runSpacing: 5,
            children: [
              for (final (i, r) in _choices.indexed)
                Tooltip(
                  message:
                      '${_label(t, r)} (${i + 1}) · ${t.jobAll} (Shift+${i + 1})',
                  child: FileButton(
                    '${i + 1} ${_label(t, r)}',
                    () => _set(r, all: true),
                    primary: r == _all,
                  ),
                ),
            ],
          ),
          Expanded(
            child: _listKeys(
              ListView.builder(
                controller: _controller,
                itemExtent: _extent,
                itemCount: _items.length,
                itemBuilder: (context, index) {
                  final c = _items[index];
                  final choice = _exceptions[c.path] ?? _all;
                  final name = Tooltip(
                    message: c.path,
                    child: Text(
                      c.path,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: const TextStyle(fontWeight: FontWeight.bold),
                    ),
                  );
                  final decision = Text(
                    '${_exceptions.containsKey(c.path) ? '✓ ' : ''}${_label(t, choice)}',
                  );
                  return FileRow(
                    current: index == _current && Focus.of(context).hasFocus,
                    onPressed: () => _choose(index),
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.stretch,
                      mainAxisAlignment: MainAxisAlignment.center,
                      children: [
                        if (compact) ...[
                          name,
                          decision,
                        ] else
                          Row(
                            children: [
                              Expanded(child: name),
                              const SizedBox(width: 16),
                              decision,
                            ],
                          ),
                        _details(t.jobSource, c.source, c.dest, fmt, compact),
                        _details(t.jobDest, c.dest, c.source, fmt, compact),
                      ],
                    ),
                  );
                },
              ),
            ),
          ),
        ],
      ),
    );
  }

  Widget _details(
    String label,
    Entry file,
    Entry other,
    Formats fmt,
    bool compact,
  ) {
    Widget mark(String value, bool larger) => Text(
      larger ? '▲ $value' : value,
      style: larger ? const TextStyle(fontWeight: FontWeight.bold) : null,
    );
    final size = mark(fmt.size(file.size), file.size > other.size);
    final date = mark(
      fmt.date(file.modifiedTime),
      file.modified > other.modified,
    );
    if (compact) {
      return Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            children: [
              Expanded(child: Text(label)),
              size,
            ],
          ),
          Align(alignment: Alignment.centerRight, child: date),
        ],
      );
    }
    return Row(
      children: [
        Expanded(flex: 3, child: Text(label)),
        Expanded(flex: 4, child: size),
        Expanded(flex: 6, child: date),
      ],
    );
  }
}
