import 'dart:math' as math;

import 'package:flutter/gestures.dart';
import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../ui/file_types.dart';
import '../commands/command.dart';
import '../l10n/app_localizations.dart';
import '../ui/ui.dart';
import 'controller.dart';
import 'edit.dart';
import 'order.dart';
import 'tabs.dart';

class FileTable extends StatefulWidget {
  const FileTable({
    super.key,
    required this.tabs,
    required this.active,
    required this.run,
    required this.save,
  });
  final PanelTabs tabs;
  final bool active;
  final ValueChanged<Command> run;
  final VoidCallback save;
  @override
  State<FileTable> createState() => _FileTableState();
}

class _FileTableState extends State<FileTable> {
  final _scroll = ScrollController();
  late final PanelController panel = widget.tabs.panel;
  int? _cursor;
  double _height = 0;
  double _viewport = 0;
  DateTime? _lastTap;
  int? _lastIndex;
  List<double>? _widths;

  @override
  void initState() {
    super.initState();
    panel.position.addListener(_reveal);
  }

  @override
  void dispose() {
    panel.position.removeListener(_reveal);
    _scroll.dispose();
    super.dispose();
  }

  void _reveal() {
    if (!mounted || !_scroll.hasClients) return;
    final position = _scroll.position;
    final top = panel.cursor * _height;
    if (top < position.pixels || top + _height > position.pixels + _viewport) {
      _scroll.jumpTo(
        (top < position.pixels ? top : top + _height - _viewport).clamp(
          position.minScrollExtent,
          position.maxScrollExtent,
        ),
      );
    }
  }

  void _tap(int i, PointerDeviceKind? kind) {
    final keyboard = HardwareKeyboard.instance;
    final touch =
        kind == PointerDeviceKind.touch || kind == PointerDeviceKind.stylus;
    final stamp = DateTime.now();
    final doubleTap =
        i == _lastIndex &&
        _lastTap != null &&
        stamp.difference(_lastTap!) < kDoubleTapTimeout;
    final again = touch && i == panel.cursor && _lastIndex == i;
    _lastIndex = i;
    _lastTap = stamp;
    panel.move(i, range: keyboard.isShiftPressed);
    if (keyboard.isShiftPressed) return;
    if (keyboard.isControlPressed ||
        (isPhone(context) && panel.selected.isNotEmpty)) {
      panel.toggle();
      _lastTap = null;
    } else if (isPhone(context) || again || doubleTap) {
      _lastIndex = null;
      widget.run(Command.open);
    }
  }

  Widget _row(
    int i,
    double font,
    Formats formats,
    AppLocalizations t,
    List<double> widths,
  ) {
    final row = panel.item(i);
    final name = row?.entry.name ?? '..';
    final id = row?.id ?? '..';
    final selected = panel.selected.contains(id);
    final location = row == null ? null : panel.file(row).location;
    final path = row?.match == null ? null : location!.parent.path;
    final relative = path == null
        ? null
        : path == panel.folder.path
        ? '.'
        : path.substring(
            panel.folder.isRoot ? 1 : panel.folder.path.length + 1,
          );
    final cursor = panel.cursor == i;
    final dark = widget.active && cursor;
    final color = dark ? Colors.white : ink;
    final date = row == null ? '' : formats.date(row.entry.modifiedTime);
    final size = panel.counting(id)
        ? '…'
        : panel.sizes.containsKey(id)
        ? formats.size(panel.sizes[id]!)
        : row == null || row.entry.isFolder
        ? t.panelFolder
        : formats.size(row.bytes);
    final compact = widths.length == 1;
    final label = Row(
      children: [
        SizedBox(
          width: font * 1.35,
          child: Icon(
            selected
                ? Icons.check
                : row == null
                ? Icons.keyboard_arrow_up
                : fileIcon(row.entry, row.extension),
            color: color,
            size: font.clamp(18, 30),
          ),
        ),
        Expanded(
          child: Text.rich(
            TextSpan(
              children: [
                TextSpan(text: compact ? name : row?.stem ?? name),
                if (relative != null)
                  TextSpan(
                    text: '  $relative',
                    style: TextStyle(
                      color: dark ? const Color(0xffdedede) : secondaryInk,
                      fontWeight: FontWeight.normal,
                      fontSize: 12,
                    ),
                  ),
              ],
            ),
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
          ),
        ),
      ],
    );
    final data = compact
        ? Column(
            mainAxisAlignment: MainAxisAlignment.center,
            children: [
              label,
              Padding(
                padding: EdgeInsets.only(left: font * 1.35, right: 6),
                child: DefaultTextStyle.merge(
                  style: TextStyle(
                    fontSize: 12,
                    color: dark
                        ? Colors.white
                        : cursor
                        ? ink
                        : secondaryInk,
                  ),
                  child: Row(
                    children: [
                      Expanded(flex: 2, child: _fit(size)),
                      const SizedBox(width: 8),
                      Expanded(flex: 3, child: _fit(date, right: true)),
                    ],
                  ),
                ),
              ),
            ],
          )
        : Row(
            children: [
              SizedBox(width: widths[0], child: label),
              _cell(row?.extension ?? '', widths[1]),
              _cell(size, widths[2], right: true),
              _cell(date, widths[3], fit: true),
            ],
          );
    return GestureDetector(
      behavior: HitTestBehavior.opaque,
      onTapUp: (event) => _tap(i, event.kind),
      onLongPress: () {
        panel.move(i);
        panel.toggle();
      },
      onSecondaryTapUp: (_) {
        panel.move(i);
        if (!selected && panel.selected.isNotEmpty) panel.select(false);
        widget.run(Command.fileMenu);
      },
      onTertiaryTapUp: (_) {
        if (row == null || row.entry.isFolder) {
          widget.tabs.add(
            row == null
                ? (panel.results ? panel.folder : panel.folder.parent)
                : location,
          );
        }
      },
      child: ColoredBox(
        color: dark
            ? ink
            : cursor
            ? const Color(0xffbdbdbd)
            : Colors.white,
        child: panel.editing == id
            ? InlineEdit(panel, key: ValueKey(id))
            : DefaultTextStyle(
                style: Theme.of(context).textTheme.bodyMedium!.copyWith(
                  color: color,
                  fontWeight: selected ? FontWeight.bold : FontWeight.normal,
                ),
                child: data,
              ),
      ),
    );
  }

  Widget _fit(String text, {bool right = false}) => Align(
    alignment: right ? Alignment.centerRight : Alignment.centerLeft,
    child: FittedBox(fit: BoxFit.scaleDown, child: Text(text, maxLines: 1)),
  );

  Widget _cell(
    String text,
    double width, {
    bool right = false,
    bool fit = false,
  }) => SizedBox(
    width: width,
    child: Padding(
      padding: const EdgeInsets.symmetric(horizontal: 4),
      child: fit || right
          ? _fit(text, right: right)
          : Text(text, maxLines: 1, overflow: TextOverflow.ellipsis),
    ),
  );

  Widget _head(List<double> widths, AppLocalizations t, double height) {
    final labels = [t.panelName, t.panelExt, t.panelSize, t.panelModified];
    final compact = widths.length == 1;
    return Container(
      height: height,
      decoration: const BoxDecoration(
        border: Border.symmetric(horizontal: BorderSide(color: secondaryInk)),
      ),
      child: Stack(
        children: [
          Row(
            children: [
              for (final column in ColumnId.values)
                SizedBox(
                  width: compact ? widths.first / 4 : widths[column.index],
                  child: GestureDetector(
                    behavior: HitTestBehavior.opaque,
                    onTap: () {
                      panel.order(column);
                      widget.save();
                    },
                    child: Container(
                      alignment: Alignment.centerLeft,
                      padding: const EdgeInsets.symmetric(horizontal: 4),
                      decoration: column == ColumnId.name
                          ? null
                          : const BoxDecoration(
                              border: Border(left: BorderSide(color: rule)),
                            ),
                      child: Row(
                        children: [
                          Flexible(
                            child: FittedBox(
                              fit: BoxFit.scaleDown,
                              child: Text(
                                labels[column.index],
                                style: const TextStyle(
                                  fontWeight: FontWeight.bold,
                                ),
                              ),
                            ),
                          ),
                          if (column == panel.sort)
                            Icon(
                              panel.descending
                                  ? Icons.arrow_downward
                                  : Icons.arrow_upward,
                              size: 16,
                            ),
                        ],
                      ),
                    ),
                  ),
                ),
            ],
          ),
          if (!compact)
            for (var i = 1; i < 4; i++)
              Positioned(
                top: 0,
                bottom: 0,
                left: widths.take(i).reduce((a, b) => a + b) - 5,
                width: 10,
                child: MouseRegion(
                  cursor: SystemMouseCursors.resizeColumn,
                  child: GestureDetector(
                    behavior: HitTestBehavior.opaque,
                    onHorizontalDragUpdate: (event) {
                      final next = [...(_widths ?? widths)];
                      final delta = event.delta.dx.clamp(
                        (i == 1 ? 80 : 36) - next[i - 1],
                        next[i] - 36,
                      );
                      next[i - 1] += delta;
                      next[i] -= delta;
                      setState(() => _widths = next);
                    },
                    onHorizontalDragEnd: (_) {
                      if (_widths != null) {
                        widget.tabs.widths = _widths!.sublist(1);
                      }
                      _widths = null;
                      widget.save();
                    },
                  ),
                ),
              ),
        ],
      ),
    );
  }

  List<double> _layout(double width, double font) {
    if (width < math.max(380, font * 18) || isPhone(context)) return [width];
    final other = widget.tabs.widths ?? [font * 2.9, font * 5.45, font * 7.7];
    final total = other.reduce((a, b) => a + b);
    final minimum = widget.tabs.widths == null
        ? math.max(96.0, width * .27)
        : 80.0;
    final factor = math.min(1.0, (width - minimum) / total);
    return [width - total * factor, for (final w in other) w * factor];
  }

  @override
  Widget build(BuildContext context) {
    final t = AppLocalizations.of(context);
    final formats = Formats.of(context);
    final font = MediaQuery.textScalerOf(context).scale(14);
    final header = math.max(isPhone(context) ? 48.0 : 36.0, font * 1.2 + 6);
    return LayoutBuilder(
      builder: (context, constraints) {
        final widths = _widths ?? _layout(constraints.maxWidth, font);
        final height = widths.length == 1
            ? math.max(48.0, font * 2.15 + 8)
            : header;
        final viewport = math.max(0.0, constraints.maxHeight - header);
        if (_cursor != panel.cursor ||
            _viewport != viewport ||
            _height != height ||
            panel.editing != null) {
          _cursor = panel.cursor;
          _height = height;
          _viewport = viewport;
          panel.page = math.max(1, (viewport / height).floor());
          WidgetsBinding.instance.addPostFrameCallback((_) => _reveal());
        }
        return Column(
          children: [
            _head(widths, t, math.min(header, constraints.maxHeight)),
            Expanded(
              child: panel.length == 0
                  ? Center(child: Text(t.panelEmpty))
                  : ListView.builder(
                      controller: _scroll,
                      itemExtent: height,
                      itemCount: panel.length,
                      scrollCacheExtent: const ScrollCacheExtent.pixels(0),
                      itemBuilder: (context, index) {
                        // Only the two rows touched by the cursor need new text and paint.
                        bool? highlighted;
                        Widget? row;
                        return ValueListenableBuilder<int>(
                          valueListenable: panel.position,
                          builder: (context, cursor, _) {
                            if (highlighted != (index == cursor)) {
                              highlighted = index == cursor;
                              row = _row(index, font, formats, t, widths);
                            }
                            return row!;
                          },
                        );
                      },
                    ),
            ),
          ],
        );
      },
    );
  }
}
