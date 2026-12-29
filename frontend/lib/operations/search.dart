import 'dart:async';
import 'dart:math';

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../backend/models.dart';
import '../commands/command.dart';
import '../l10n/app_localizations.dart';
import '../services.dart';
import '../ui/ui.dart';
import '../viewer/viewer.dart';
import 'common.dart';
import 'transfer.dart';

Future<Location?> searchFiles(BuildContext context, Location folder) =>
    showSheet<Location>(context, (_) => _Search(folder));

class _Search extends StatefulWidget {
  const _Search(this.folder);
  final Location folder;
  @override
  State<_Search> createState() => _SearchState();
}

class _SearchState extends State<_Search> {
  final _name = TextEditingController();
  final _text = TextEditingController();
  final _results = FocusNode();
  final _scroll = ScrollController();
  final _form = GlobalKey();
  final _files = <FileRef>[];
  late bool _hidden = Services.of(context).settings.showHidden;
  StreamSubscription<Found>? _subscription;
  int _current = 0;
  Object? _error;
  bool _started = false;
  double _height = 0;

  @override
  void dispose() {
    _subscription?.cancel();
    _name.dispose();
    _text.dispose();
    _results.dispose();
    _scroll.dispose();
    super.dispose();
  }

  void _start() {
    _subscription?.cancel();
    _results.requestFocus();
    _scroll.jumpTo(0);
    setState(() {
      _started = true;
      _error = null;
      _current = 0;
      _files.clear();
    });
    final client = Services.of(context).backend.client;
    _subscription = client
        .search(
          SearchQuery(
            widget.folder,
            name: TextMatch(_name.text),
            text: TextMatch(_text.text),
            hidden: _hidden,
          ),
        )
        .asStream()
        .asyncExpand((results) => results)
        .listen(
          (found) => setState(
            () => _files.add((
              location: Location(found.path, fs: widget.folder.fs),
              entry: found.entry,
            )),
          ),
          onError: (Object error) => setState(() {
            _error = error;
            _subscription = null;
          }),
          onDone: () => setState(() => _subscription = null),
          cancelOnError: true,
        );
  }

  void _move(int index) {
    if (_files.isEmpty) return;
    setState(() => _current = index.clamp(0, _files.length - 1));
    final position = _scroll.position;
    final top = (_form.currentContext?.size?.height ?? 0) + _current * _height;
    final target = top < position.pixels
        ? top
        : max(position.pixels, top + _height - position.viewportDimension);
    _scroll.jumpTo(target.clamp(0, position.maxScrollExtent));
  }

  void _view() {
    if (_files.isEmpty || _files[_current].entry.isFolder) return;
    final files = _files.where((f) => !f.entry.isFolder).toList();
    viewFile(context, files, files.indexOf(_files[_current]));
  }

  void _go() {
    if (_files.isNotEmpty) Navigator.pop(context, _files[_current].location);
  }

  @override
  Widget build(BuildContext context) {
    final t = AppLocalizations.of(context);
    final services = Services.of(context);
    final running = _subscription != null;
    _height = max(48, MediaQuery.textScalerOf(context).scale(14) * 2.5 + 16);
    return FileDialog(
      title: t.cmdSearch,
      width: 900,
      scrollable: false,
      actions: [
        if (_files.isNotEmpty)
          ToolButton(
            Icons.visibility_outlined,
            Command.view.tooltip(context, services.settings),
            _view,
          ),
        FileButton(
          running ? t.opStop : t.cmdSearch,
          running
              ? () {
                  _subscription?.cancel();
                  setState(() => _subscription = null);
                }
              : _start,
          primary: !running,
        ),
        if (_files.isNotEmpty) FileButton(t.cmdOpen, _go),
      ],
      child: CallbackShortcuts(
        bindings: {const SingleActivator(LogicalKeyboardKey.f3): _view},
        child: Focus(
          focusNode: _results,
          onKeyEvent: (node, event) {
            if (!node.hasPrimaryFocus || event is KeyUpEvent) {
              return KeyEventResult.ignored;
            }
            switch (event.logicalKey) {
              case LogicalKeyboardKey.arrowDown:
                _move(_current + 1);
              case LogicalKeyboardKey.arrowUp:
                _move(_current - 1);
              case LogicalKeyboardKey.home:
                _move(0);
              case LogicalKeyboardKey.end:
                _move(_files.length - 1);
              case LogicalKeyboardKey.enter:
                _go();
              default:
                return KeyEventResult.ignored;
            }
            return KeyEventResult.handled;
          },
          child: CustomScrollView(
            controller: _scroll,
            slivers: [
              SliverToBoxAdapter(
                child: Column(
                  key: _form,
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  spacing: 10,
                  children: [
                    Text(
                      displayPath(services.backend, widget.folder),
                      maxLines: 2,
                      overflow: TextOverflow.ellipsis,
                    ),
                    FileField(
                      t.panelPattern,
                      controller: _name,
                      autofocus: true,
                      onSubmitted: (_) => _start(),
                    ),
                    FileField(
                      t.opText,
                      controller: _text,
                      onSubmitted: (_) => _start(),
                    ),
                    CheckRow(
                      t.cmdHidden,
                      _hidden,
                      () => setState(() => _hidden = !_hidden),
                    ),
                    if (_error != null)
                      ErrorMessage(_error!)
                    else if (_started)
                      Text(
                        '${running ? t.viewerSearching : t.jobFiles}  ${Formats.of(context).number(_files.length)}',
                      ),
                  ],
                ),
              ),
              SliverFixedExtentList.builder(
                itemExtent: _height,
                itemCount: _files.length,
                itemBuilder: (context, i) {
                  final location = _files[i].location;
                  return FileRow(
                    selected: i == _current,
                    onPressed: () => Navigator.pop(context, location),
                    child: Row(
                      children: [
                        Expanded(
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.stretch,
                            mainAxisAlignment: MainAxisAlignment.center,
                            children: [
                              Text(
                                location.name,
                                style: const TextStyle(
                                  fontWeight: FontWeight.bold,
                                ),
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                              ),
                              Text(
                                location.parent.path,
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                              ),
                            ],
                          ),
                        ),
                        if (!_files[i].entry.isFolder)
                          ToolButton(
                            Icons.visibility_outlined,
                            Command.view.tooltip(context, services.settings),
                            () {
                              _move(i);
                              _view();
                            },
                          ),
                      ],
                    ),
                  );
                },
              ),
            ],
          ),
        ),
      ),
    );
  }
}
