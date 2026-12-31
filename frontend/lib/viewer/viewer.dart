import 'dart:math';

import 'package:flutter/gestures.dart';
import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../backend/address.dart';
import '../backend/models.dart';
import '../commands/bindings.dart';
import '../commands/command.dart';
import '../l10n/app_localizations.dart';
import '../operations/common.dart';
import '../operations/programs.dart';
import '../services.dart';
import '../ui/ui.dart';
import 'picture.dart';
import 'reader.dart';

Future<void> viewFile(
  BuildContext context,
  List<FileRef> files,
  int index, {
  int? offset,
  bool versions = false,
}) => showSheet<void>(context, (_) => _Viewer(files, index, offset, versions));

class _Viewer extends StatefulWidget {
  const _Viewer(this.files, this.index, this.offset, this.versions);
  final bool versions;
  final int? offset;
  final List<FileRef> files;
  final int index;

  @override
  State<_Viewer> createState() => _ViewerState();
}

class _ViewerState extends State<_Viewer> {
  late int _index;
  late FileReader _reader;
  ViewMode? _mode;
  Object? _error;
  bool _wrap = true;
  bool _actual = false;
  late final _settings = Services.of(context).settings;
  late final _bindings = shortcuts(_settings);
  final _query = TextEditingController();
  final _searchFocus = FocusNode();
  final _viewerFocus = FocusNode();
  final _horizontal = ScrollController();
  bool _search = false;
  bool _searching = false;
  bool _missing = false;
  int? _match;
  int _request = 0;
  int _width = 0;
  int _rows = 0;
  List<Line> _lines = const [];
  double _drag = 0;

  int get _offset => _lines.firstOrNull?.offset ?? 0;
  int get _end => _lines.lastOrNull?.end ?? 0;
  bool get _image => _mode == ViewMode.image;

  @override
  void initState() {
    super.initState();
    _open(widget.index);
  }

  @override
  void dispose() {
    _request++;
    _query.dispose();
    _searchFocus.dispose();
    _viewerFocus.dispose();
    _horizontal.dispose();
    super.dispose();
  }

  Future<void> _open(int index) async {
    if (index < 0 || index >= widget.files.length) return;
    final request = ++_request;
    setState(() {
      _index = index;
      _reader = FileReader(
        Services.of(context).backend.client,
        widget.files[index],
      );
      _mode = null;
      _error = null;
      _lines = const [];
      _match = index == widget.index && _reader.size > 0
          ? widget.offset?.clamp(0, _reader.size - 1)
          : null;
      _width = 0;
      _search = _searching = _missing = _actual = false;
    });
    try {
      final mode = await _reader.detect();
      if (mounted && request == _request) setState(() => _mode = mode);
    } catch (error) {
      if (mounted && request == _request) setState(() => _error = error);
    }
  }

  Future<void> _page(
    int position, {
    bool before = false,
    bool refresh = false,
    bool up = false,
  }) async {
    if (_image || _mode == null || _width == 0) return;
    final request = ++_request;
    _searching = false;
    try {
      if (refresh) {
        await _reader.refresh();
        if (request != _request) return;
        position = _reader.size;
      }
      if (_lines.isEmpty && _match != null && !refresh) {
        position = _match!;
        if (_mode != ViewMode.hex) {
          final start = await _reader.lineStart(position);
          if (request != _request) return;
          position = max(start, position - _width + 1);
        }
      }
      if (_mode == ViewMode.hex && !refresh) position -= position % _width;
      var lines = await _reader.page(
        position,
        _mode!,
        _width,
        up ? 1 : _rows,
        before: before || up,
      );
      if (request != _request) return;
      if (up && lines.isNotEmpty) {
        lines = [lines.first, ..._lines.take(_rows - 1)];
      }
      setState(() {
        _lines = lines;
        _error = null;
      });
    } catch (error) {
      if (mounted && request == _request) setState(() => _error = error);
    }
  }

  void _move(bool down, {bool line = false}) {
    if (_lines.isEmpty) return;
    if (down && _end < _reader.size) {
      _page(line ? _lines.first.end : _end);
    } else if (!down && _offset > 0) {
      _page(_offset, before: true, up: line);
    }
  }

  void _showSearch(bool show) {
    if (_image) return;
    setState(() {
      _search = show;
      _match = null;
      if (_searching) _request++;
      _searching = _missing = false;
    });
    (show ? _searchFocus : _viewerFocus).requestFocus();
  }

  Future<void> _find() async {
    if (_query.text.isEmpty || _mode == null) return;
    _viewerFocus.requestFocus();
    final request = ++_request;
    setState(() {
      _searching = true;
      _missing = false;
    });
    try {
      final start = _match == null ? _offset : _match! + 1;
      final match = await _reader.find(
        _query.text,
        start,
        _mode!,
        () => _request != request,
      );
      if (request != _request) return;
      setState(() {
        _searching = false;
        _missing = match == null;
        _match = match;
      });
      if (match != null) await _page(match);
    } catch (error) {
      if (mounted && request == _request) {
        setState(() {
          _searching = false;
          _error = error;
        });
      }
    }
  }

  void _scroll(double delta) {
    if (!_horizontal.hasClients) return;
    final scroll = _horizontal.position;
    _horizontal.jumpTo(
      (scroll.pixels + delta).clamp(0, scroll.maxScrollExtent),
    );
  }

  void _edit() => editFile(context, _reader.file);

  @override
  Widget build(BuildContext context) {
    final t = AppLocalizations.of(context);
    return CallbackShortcuts(
      bindings: {
        if (widget.versions && !_search)
          const SingleActivator(LogicalKeyboardKey.tab): () =>
              _open(1 - _index),
        if (_search)
          const SingleActivator(LogicalKeyboardKey.escape): () =>
              _showSearch(false),
        if (_image) ...{
          const SingleActivator(LogicalKeyboardKey.arrowLeft): () =>
              _open(_index - 1),
          const SingleActivator(LogicalKeyboardKey.arrowRight): () =>
              _open(_index + 1),
          const SingleActivator(LogicalKeyboardKey.pageUp): () =>
              _open(_index - 1),
          const SingleActivator(LogicalKeyboardKey.pageDown): () =>
              _open(_index + 1),
        } else ...{
          const SingleActivator(LogicalKeyboardKey.pageUp): () => _move(false),
          const SingleActivator(LogicalKeyboardKey.pageDown): () => _move(true),
          if (!_searchFocus.hasFocus) ...{
            const SingleActivator(LogicalKeyboardKey.arrowDown): () =>
                _move(true, line: true),
            const SingleActivator(LogicalKeyboardKey.arrowUp): () =>
                _move(false, line: true),
            const SingleActivator(LogicalKeyboardKey.arrowLeft): () =>
                _scroll(-100),
            const SingleActivator(LogicalKeyboardKey.arrowRight): () =>
                _scroll(100),
            const SingleActivator(LogicalKeyboardKey.home): () => _page(0),
            const SingleActivator(LogicalKeyboardKey.end): () =>
                _page(0, before: true, refresh: true),
          },
        },
      },
      child: Focus(
        focusNode: _viewerFocus,
        onKeyEvent: (node, event) {
          if (event is! KeyDownEvent) return KeyEventResult.ignored;
          final key = shortcut(event);
          if (key == null) return KeyEventResult.ignored;
          if (!node.hasPrimaryFocus &&
              (key == 'Enter' || key == 'Space' || int.tryParse(key) != null)) {
            return KeyEventResult.ignored;
          }
          if (_image && key == 'Enter') {
            setState(() => _actual = !_actual);
            return KeyEventResult.handled;
          }
          if (!_image && key == 'Space') {
            _move(true);
            return KeyEventResult.handled;
          }
          switch (_bindings[key]) {
            case Command.edit:
              _edit();
            case Command.view:
              if (_search) {
                _find();
              } else {
                Navigator.pop(context);
              }
            case Command.search:
              _showSearch(true);
            default:
              return KeyEventResult.ignored;
          }
          return KeyEventResult.handled;
        },
        autofocus: true,
        child: FilePage(
          title: widget.versions
              ? '${_index == 0 ? t.panelLeft : t.panelRight} · ${displayName(_reader.file.name)}'
              : displayName(_reader.file.name),
          actions: [
            if (widget.versions)
              ToolButton(
                Icons.swap_horiz,
                withKeys(t.compareSwitch, 'Tab'),
                () => _open(1 - _index),
              ),
            if (!_image)
              ToolButton(
                Icons.search,
                withKeys(
                  t.viewerFind,
                  Command.search.bindings(_settings).join(', '),
                ),
                () => _showSearch(!_search),
              ),
            ToolButton(
              Icons.edit_outlined,
              Command.edit.tooltip(context, _settings),
              _edit,
            ),
          ],
          child: Column(
            children: [
              if (_search) _findBar(t),
              Expanded(child: _content(t)),
              if (_mode != null) _toolbar(t),
            ],
          ),
        ),
      ),
    );
  }

  Widget _findBar(AppLocalizations t) => Padding(
    padding: const EdgeInsets.all(6),
    child: Column(
      children: [
        Row(
          children: [
            Expanded(
              child: FileField(
                t.viewerFind,
                controller: _query,
                focusNode: _searchFocus,
                onChanged: (_) => setState(() {
                  _match = null;
                  _missing = false;
                  if (_searching) _request++;
                  _searching = false;
                }),
                onSubmitted: (_) => _find(),
              ),
            ),
            ToolButton(
              Icons.arrow_downward,
              withKeys(
                t.viewerNextMatch,
                Command.view.bindings(_settings).join(', '),
              ),
              _find,
            ),
            ToolButton(
              Icons.close,
              withKeys(t.dialogClose, 'Esc'),
              () => _showSearch(false),
            ),
          ],
        ),
        if (_missing || _searching)
          Text(_missing ? t.viewerNotFound : t.viewerSearching),
      ],
    ),
  );

  Widget _toolbar(AppLocalizations t) {
    final percent = _reader.size == 0 ? 100 : _end * 100 ~/ _reader.size;
    return ColoredBox(
      color: wash,
      child: SizedBox(
        width: double.infinity,
        child: Wrap(
          alignment: WrapAlignment.spaceEvenly,
          crossAxisAlignment: WrapCrossAlignment.center,
          children: _image
              ? [
                  ToolButton(
                    Icons.arrow_back,
                    withKeys(t.viewerPrevious, '←'),
                    _index > 0 ? () => _open(_index - 1) : null,
                  ),
                  Tooltip(
                    message: withKeys(
                      _actual ? t.viewerFit : t.viewerActual,
                      'Enter',
                    ),
                    child: FileButton(
                      _actual ? t.viewerFit : '1:1',
                      () => setState(() => _actual = !_actual),
                    ),
                  ),
                  ToolButton(
                    Icons.arrow_forward,
                    withKeys(t.viewerNext, '→'),
                    _index + 1 < widget.files.length
                        ? () => _open(_index + 1)
                        : null,
                  ),
                ]
              : [
                  ToolButton(
                    Icons.keyboard_arrow_up,
                    withKeys(t.viewerPageUp, 'PgUp'),
                    _offset == 0 ? null : () => _move(false),
                  ),
                  Text('$percent%'),
                  ToolButton(
                    Icons.keyboard_arrow_down,
                    withKeys(t.viewerPageDown, 'PgDn'),
                    _end >= _reader.size ? null : () => _move(true),
                  ),
                  if (_mode != ViewMode.hex)
                    ToolButton(
                      _wrap ? Icons.wrap_text : Icons.arrow_right_alt,
                      t.viewerWrap,
                      () => setState(() => _wrap = !_wrap),
                    ),
                  Tooltip(
                    message: t.viewerMode,
                    child: FileButton(
                      switch (_mode) {
                        ViewMode.utf8 => 'UTF-8',
                        ViewMode.windows1250 => 'Windows-1250',
                        _ => t.viewerHex,
                      },
                      () => setState(() {
                        _mode = ViewMode.values[(_mode!.index + 1) % 3];
                        _width = 0;
                      }),
                    ),
                  ),
                ],
        ),
      ),
    );
  }

  Widget _content(AppLocalizations t) {
    if (_error != null) {
      return Center(
        child: SingleChildScrollView(
          child: Column(
            children: [
              ErrorMessage(_error!),
              FileButton(t.dialogRetry, () => _open(_index)),
            ],
          ),
        ),
      );
    }
    if (_mode == null) return Center(child: Text(t.dialogLoading));
    if (_image) {
      return PictureView(_reader, key: ObjectKey(_reader), actual: _actual);
    }

    const style = TextStyle(
      fontFamily: 'monospace',
      fontSize: 14,
      height: 1.25,
      letterSpacing: 0,
    );
    return Padding(
      padding: const EdgeInsets.all(6),
      child: LayoutBuilder(
        builder: (context, constraints) {
          final painter = TextPainter(
            text: const TextSpan(text: 'M', style: style),
            textScaler: MediaQuery.textScalerOf(context),
            textDirection: TextDirection.ltr,
          )..layout();
          final columns = max(
            1,
            (constraints.maxWidth / painter.width).floor(),
          );
          final height = painter.height;
          painter.dispose();
          final rows = max(1, (constraints.maxHeight / height).floor());
          final width = _mode == ViewMode.hex
              ? ((columns - 12) ~/ 4).clamp(1, 16)
              : _wrap
              ? columns
              : 4096;
          if (rows != _rows || width != _width) {
            _rows = rows;
            _width = width;
            WidgetsBinding.instance.addPostFrameCallback((_) {
              if (mounted && !_searching) _page(_offset);
            });
          }
          if (_reader.size == 0) return Center(child: Text(t.viewerEmpty));
          return Listener(
            onPointerSignal: (event) {
              if (event is PointerScrollEvent) {
                _move(event.scrollDelta.dy > 0, line: true);
              }
            },
            child: GestureDetector(
              behavior: HitTestBehavior.opaque,
              onVerticalDragStart: (_) => _drag = 0,
              onVerticalDragUpdate: (event) {
                _drag += event.delta.dy;
                if (_drag.abs() >= height) {
                  _move(_drag < 0, line: true);
                  _drag = 0;
                }
              },
              child: Align(
                alignment: Alignment.topLeft,
                child: SingleChildScrollView(
                  controller: _horizontal,
                  scrollDirection: Axis.horizontal,
                  child: Text.rich(
                    TextSpan(
                      children: [
                        for (final (i, line) in _lines.indexed)
                          TextSpan(
                            text: '${i == 0 ? '' : '\n'}${line.text}',
                            style:
                                _match != null &&
                                    line.offset <= _match! &&
                                    line.end > _match!
                                ? const TextStyle(
                                    backgroundColor: ink,
                                    color: Colors.white,
                                  )
                                : null,
                          ),
                      ],
                    ),
                    style: style,
                    softWrap: false,
                  ),
                ),
              ),
            ),
          );
        },
      ),
    );
  }
}
