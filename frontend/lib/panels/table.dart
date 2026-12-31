import 'dart:math' as math;

import 'package:flutter/gestures.dart';
import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../backend/address.dart';
import '../ui/file_types.dart';
import '../commands/command.dart';
import '../l10n/app_localizations.dart';
import '../ui/ui.dart';
import 'controller.dart';
import 'edit.dart';
import 'order.dart';
import 'tabs.dart';

final _longDate = DateTime(2008, 12, 28, 22, 58);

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
  Key? _lastRow;
  List<double>? _widths;

  @override
  void initState() {
    super.initState();
    panel.position.addListener(_reveal);
    panel.turn = _turn;
  }

  @override
  void dispose() {
    panel.position.removeListener(_reveal);
    if (panel.turn == _turn) panel.turn = null;
    _scroll.dispose();
    super.dispose();
  }

  void _reveal() {
    // A hint of a resting mouse would hide the rows that the keys go to.
    Tooltip.dismissAllToolTips();
    showRow(_scroll, _height, panel.cursor);
  }

  int _turn(bool down) => turnPage(_scroll, _height, panel.cursor, down);

  Key _rowKey(int i) => ValueKey((panel.folder, panel.item(i)?.id));

  void _tap(int i, Key key, PointerDeviceKind? kind) {
    final keyboard = HardwareKeyboard.instance;
    final touch =
        kind == PointerDeviceKind.touch || kind == PointerDeviceKind.stylus;
    final stamp = DateTime.now();
    final doubleTap =
        key == _lastRow &&
        _lastTap != null &&
        stamp.difference(_lastTap!) < kDoubleTapTimeout;
    final again = touch && i == panel.cursor && _lastRow == key;
    _lastRow = key;
    _lastTap = stamp;
    panel.move(i, range: keyboard.isShiftPressed);
    if (keyboard.isShiftPressed) return;
    if (keyboard.isControlPressed ||
        (isPhone(context) && panel.selected.isNotEmpty)) {
      panel.toggle();
      _lastTap = null;
    } else if (isPhone(context) || again || doubleTap) {
      _lastRow = null;
      widget.run(Command.open);
    }
  }

  Widget _row(
    int i,
    double font,
    Formats formats,
    AppLocalizations t,
    List<double> widths,
    bool shortDate,
  ) {
    final row = panel.item(i);
    final name = row?.entry.name ?? '..';
    final id = row?.id ?? '..';
    final selected = panel.selected.contains(id);
    final location = row == null ? null : panel.file(row).location;
    final path = row?.match == null ? null : location!.parent.path;
    final prefix = panel.folder.child('').path;
    final relative = path == null || path == panel.folder.path
        ? null
        : path.startsWith(prefix)
        ? path.substring(prefix.length)
        : path;
    final cursor = panel.cursor == i;
    final dark = widget.active && cursor;
    final color = dark ? Colors.white : ink;
    final date = row == null
        ? ''
        : shortDate
        ? formats.shortDate(row.entry.modifiedTime)
        : formats.date(row.entry.modifiedTime);
    final size = panel.counting(id)
        ? '…'
        : panel.sizes.containsKey(id)
        ? formats.size(panel.sizes[id]!)
        : row == null || row.entry.isFolder
        ? t.panelFolder
        : formats.size(row.bytes);
    final compact = widths.length == 1;
    final whole = [name, ?relative].map(displayName).join('\n');
    final icon = font.clamp(18.0, 30.0);
    final label = Row(
      children: [
        Padding(
          padding: const EdgeInsets.only(left: 4, right: 6),
          child: Icon(
            selected
                ? Icons.check
                : row == null
                ? Icons.keyboard_arrow_up
                : fileIcon(row.entry, row.extension),
            color: color,
            size: icon,
          ),
        ),
        Expanded(
          child: Text.rich(
            TextSpan(
              children: [
                TextSpan(text: displayName(compact ? name : row?.stem ?? name)),
                if (relative != null)
                  TextSpan(
                    text: '  ${displayName(relative)}',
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
        ? WholeText(
            whole,
            child: Column(
              mainAxisAlignment: MainAxisAlignment.center,
              children: [
                label,
                Padding(
                  padding: EdgeInsets.only(left: icon + 10, right: 6),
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
            ),
          )
        : Row(
            children: [
              SizedBox(
                height: double.infinity,
                child: WholeText(
                  whole,
                  child: Row(
                    children: [
                      SizedBox(width: widths[0], child: label),
                      _cell(displayName(row?.extension ?? ''), widths[1]),
                    ],
                  ),
                ),
              ),
              _cell(size, widths[2], right: true),
              _cell(date, widths[3], fit: true),
            ],
          );
    final key = _rowKey(i);
    bool current() =>
        mounted && widget.tabs.panel == panel && key == _rowKey(i);
    return GestureDetector(
      key: key,
      behavior: HitTestBehavior.opaque,
      onTapUp: (event) {
        if (current()) _tap(i, key, event.kind);
      },
      onLongPress: () {
        if (!current()) return;
        panel.move(i);
        panel.toggle();
      },
      onSecondaryTapUp: (_) {
        if (!current()) return;
        panel.move(i);
        if (!selected && panel.selected.isNotEmpty) panel.select(false);
        widget.run(Command.fileMenu);
      },
      onTertiaryTapUp: (_) {
        if (!current()) return;
        if (row == null || row.entry.isFolder) {
          widget.tabs.add(
            row == null
                ? (panel.results ? panel.folder : panel.folder.parent)
                : location,
          );
        }
      },
      child: Semantics(
        selected: row == null ? null : selected,
        child: ColoredBox(
          color: dark
              ? ink
              : cursor
              ? const Color(0xffbdbdbd)
              : Colors.white,
          child: panel.editing == id
              ? InlineEdit(panel, row: row, key: ValueKey(location))
              : DefaultTextStyle(
                  style: Theme.of(context).textTheme.bodyMedium!.copyWith(
                    color: color,
                    fontWeight: selected ? FontWeight.bold : FontWeight.normal,
                  ),
                  child: data,
                ),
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

  double _column(String longest) => boldWidth(context, longest) + 10;

  List<double> _layout(double width, double font, double fullDate) {
    if (width < math.max(380, font * 18) || isPhone(context)) return [width];
    final t = AppLocalizations.of(context);
    final ext = math.max(_column('docx'), font * 2.9);
    final size = math.max(_column(t.panelFolder), _column('999,9 GiB'));
    final date = width - ext - size - fullDate < width * .4
        ? math.max(
            _column(Formats.of(context).shortDate(_longDate)),
            _column(t.panelModified),
          )
        : fullDate;
    final other = widget.tabs.widths ?? [ext, size, date];
    final total = other.reduce((a, b) => a + b);
    final minimum = widget.tabs.widths == null
        ? math.max(96.0, width * .27)
        : 80.0;
    final first = math.min(other.first, (width - minimum) * .4);
    final rest = total - other.first;
    final factor = math.min(1.0, (width - minimum - first) / rest);
    return [
      width - first - rest * factor,
      first,
      other[1] * factor,
      other[2] * factor,
    ];
  }

  @override
  Widget build(BuildContext context) {
    final t = AppLocalizations.of(context);
    final formats = Formats.of(context);
    final font = MediaQuery.textScalerOf(context).scale(14);
    final header = math.max(isPhone(context) ? 48.0 : 36.0, font * 1.2 + 6);
    final fullDate = _column(formats.date(_longDate));
    return LayoutBuilder(
      builder: (context, constraints) {
        final widths = _widths ?? _layout(constraints.maxWidth, font, fullDate);
        final shortDate = widths.length == 4 && widths[3] < fullDate;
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
                              row = _row(
                                index,
                                font,
                                formats,
                                t,
                                widths,
                                shortDate,
                              );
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
