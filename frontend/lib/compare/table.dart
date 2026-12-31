import 'dart:math';

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../backend/address.dart';
import '../backend/models.dart';
import '../l10n/app_localizations.dart';
import '../ui/file_types.dart';
import '../ui/ui.dart';
import 'controller.dart';
import 'path.dart';
import 'plan.dart';
import 'rows.dart';
import 'status.dart';

class CompareTable extends StatefulWidget {
  const CompareTable(
    this.controller,
    this.focus,
    this.menu,
    this.changed, {
    super.key,
  });
  final CompareController controller;
  final FocusNode focus;
  final VoidCallback menu;
  final VoidCallback changed;

  @override
  State<CompareTable> createState() => CompareTableState();
}

class CompareTableState extends State<CompareTable> {
  final _scroll = ScrollController();
  Differences get rows => widget.controller.rows;
  int? _cursor;
  double _extent = 0;
  double _viewport = 0;

  @override
  void dispose() {
    _scroll.dispose();
    super.dispose();
  }

  void reveal() {
    if (!mounted || !_scroll.hasClients) return;
    final scroll = _scroll.position;
    final top = rows.cursor * _extent;
    final end = top + _extent - scroll.viewportDimension;
    if (top < scroll.pixels || end > scroll.pixels) {
      _scroll.jumpTo(
        (top < scroll.pixels ? top : end).clamp(0, scroll.maxScrollExtent),
      );
    }
  }

  int turn(bool down) => turnPage(_scroll, _extent, rows.cursor, down);

  void _tap(
    int index,
    Difference row, {
    bool toggle = false,
    bool menu = false,
  }) {
    if (rows.items.elementAtOrNull(index) != row) return;
    widget.focus.requestFocus();
    final keys = HardwareKeyboard.instance;
    rows.move(index, range: keys.isShiftPressed);
    if (toggle ||
        keys.isControlPressed ||
        (!menu && isPhone(context) && rows.selected.isNotEmpty)) {
      rows.toggle();
    } else if (menu || isPhone(context)) {
      if (!rows.selected.contains(row)) rows.select(false);
      widget.menu();
    }
    widget.changed();
  }

  @override
  Widget build(BuildContext context) {
    final t = AppLocalizations.of(context);
    final fmt = Formats.of(context);
    final font = MediaQuery.textScalerOf(context).scale(14);
    final height = max(isPhone(context) ? 48.0 : 36.0, font * 1.3 + 6);
    return Focus(
      autofocus: true,
      focusNode: widget.focus,
      child: LayoutBuilder(
        builder: (context, box) {
          final compact = box.maxWidth < max(900, font * 37);
          final extent = compact ? max(56.0, font * 2.4 + 8) : height;
          final viewport = max(0.0, box.maxHeight - height);
          if (_cursor != rows.cursor ||
              _extent != extent ||
              _viewport != viewport) {
            _cursor = rows.cursor;
            _extent = extent;
            _viewport = viewport;
            WidgetsBinding.instance.addPostFrameCallback((_) => reveal());
          }
          final data = _Columns(box.maxWidth, compact, font, fmt);
          return Column(
            children: [
              if (box.maxHeight >= height)
                SizedBox(height: height, child: _header(data, t)),
              Expanded(
                child: FocusOutline(
                  enabled: widget.focus.hasPrimaryFocus && rows.items.isEmpty,
                  child: rows.items.isEmpty
                      ? Center(
                          child: Text(
                            widget.controller.done != null
                                ? t.compareEqual
                                : widget.controller.running
                                ? t.dialogLoading
                                : '',
                          ),
                        )
                      : ListView.builder(
                          controller: _scroll,
                          itemExtent: extent,
                          itemCount: rows.items.length,
                          scrollCacheExtent: const ScrollCacheExtent.pixels(0),
                          itemBuilder: (context, i) => _row(data, t, i),
                        ),
                ),
              ),
            ],
          );
        },
      ),
    );
  }

  Widget _header(_Columns data, AppLocalizations t) {
    final labels = [
      t.panelPath,
      t.panelSize,
      t.panelModified,
      t.compareChange,
      t.panelSize,
      t.panelModified,
    ];
    final icons = [
      Icons.folder_outlined,
      Icons.straighten,
      Icons.schedule,
      Icons.compare_arrows,
      Icons.straighten,
      Icons.schedule,
    ];
    String heading(SortBy column) => [
      if (column == SortBy.leftSize || column == SortBy.leftTime) t.panelLeft,
      if (column == SortBy.rightSize || column == SortBy.rightTime)
        t.panelRight,
      labels[column.index],
    ].join(' · ');
    return DecoratedBox(
      decoration: const BoxDecoration(
        color: wash,
        border: Border.symmetric(horizontal: BorderSide(color: secondaryInk)),
      ),
      child: Row(
        children: [
          for (final column in SortBy.values)
            SizedBox(
              width: data.headerWidth(column),
              child: Tooltip(
                message: heading(column),
                child: TextButton(
                  style: TextButton.styleFrom(
                    alignment: data.compact
                        ? null
                        : switch (column) {
                            SortBy.path => Alignment.centerLeft,
                            SortBy.change => Alignment.center,
                            _ => Alignment.centerRight,
                          },
                    shape: const RoundedRectangleBorder(),
                    padding: const EdgeInsets.symmetric(horizontal: 4),
                    minimumSize: const Size.fromHeight(double.infinity),
                  ),
                  onPressed: () {
                    setState(() => rows.order(column));
                    widget.focus.requestFocus();
                  },
                  child: FittedBox(
                    fit: BoxFit.scaleDown,
                    child: Row(
                      children: [
                        if (data.compact && column != SortBy.path ||
                            column == SortBy.change)
                          Icon(
                            icons[column.index],
                            size: 21,
                            semanticLabel: heading(column),
                          )
                        else
                          Text(
                            labels[column.index],
                            style: const TextStyle(fontWeight: FontWeight.bold),
                          ),
                        if (column == rows.sort)
                          Icon(
                            rows.descending
                                ? Icons.arrow_downward
                                : Icons.arrow_upward,
                            size: 18,
                          ),
                      ],
                    ),
                  ),
                ),
              ),
            ),
        ],
      ),
    );
  }

  Widget _row(_Columns data, AppLocalizations t, int index) {
    final row = rows.items[index];
    final selected = rows.selected.contains(row);
    final current = rows.cursor == index;
    final dark = current && widget.focus.hasPrimaryFocus;
    final color = dark ? Colors.white : ink;
    final entry = row.left ?? row.right;
    final icon = selected
        ? Icons.check
        : entry == null
        ? Icons.error_outline
        : fileIcon(entry, entry.name.split('.').last);
    final label = Row(
      children: [
        const SizedBox(width: 5),
        Icon(icon, size: data.font.clamp(18, 30), color: color),
        const SizedBox(width: 5),
        Expanded(child: ComparisonPath(displayName(row.path))),
      ],
    );
    final change = rows.choice(row);
    final permanent = widget.controller.permanent(
      row.left != null
          ? widget.controller.query.left
          : widget.controller.query.right,
    );
    final sign = switch (change) {
      Change.remove => Icon(
        permanent ? Icons.delete_forever_outlined : Icons.delete_outline,
        semanticLabel: permanent ? t.comparePermanent : t.cmdTrash,
        color: color,
      ),
      _ => Text(
        switch (change) {
          Change.left => '←',
          Change.right => '→',
          _ => '≠',
        },
        semanticsLabel: switch (change) {
          Change.left => t.compareLeft,
          Change.right => t.compareRight,
          _ => t.compareDifferent,
        },
        style: const TextStyle(
          fontWeight: FontWeight.bold,
          fontSize: 18,
          height: 1,
        ),
      ),
    };
    final details = row.error != null
        ? Row(
            children: [
              const SizedBox(width: 6),
              Expanded(
                child: Text(
                  '${row.side == Side.left ? t.panelLeft : t.panelRight} · ${compareError(context, row.error!, widget.controller)}',
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                ),
              ),
            ],
          )
        : Row(
            children: [
              ...data.side(
                t,
                row.left,
                row.right,
                row.tree,
                row.newer == Side.left,
              ),
              SizedBox(
                width: data.signWidth,
                child: Center(child: sign),
              ),
              ...data.side(
                t,
                row.right,
                row.left,
                row.tree,
                row.newer == Side.right,
              ),
            ],
          );
    return GestureDetector(
      key: ObjectKey(row),
      behavior: HitTestBehavior.opaque,
      onTap: () => _tap(index, row),
      onLongPress: () => _tap(index, row, toggle: true),
      onSecondaryTap: () => _tap(index, row, menu: true),
      child: Semantics(
        selected: selected,
        child: ColoredBox(
          color: dark
              ? ink
              : current
              ? rule
              : Colors.white,
          child: DefaultTextStyle(
            style: Theme.of(context).textTheme.bodyMedium!.copyWith(
              color: color,
              fontWeight: selected ? FontWeight.bold : FontWeight.normal,
            ),
            child: data.compact
                ? Column(
                    mainAxisAlignment: MainAxisAlignment.center,
                    children: [label, details],
                  )
                : Row(
                    children: [
                      SizedBox(width: data.pathWidth, child: label),
                      Expanded(child: details),
                    ],
                  ),
          ),
        ),
      ),
    );
  }
}

class _Columns {
  _Columns(this.width, this.compact, this.font, this.fmt);
  final double width;
  final bool compact;
  final double font;
  final Formats fmt;

  double get signWidth => compact ? 40 : max(48, font * 2.4);
  double get sideWidth =>
      compact ? (width - signWidth) / 2 : min(font * 15, width * .30);
  double get pathWidth => width - 2 * sideWidth - signWidth;
  double headerWidth(SortBy column) => compact
      ? column == SortBy.path
            ? width * .26
            : width * .148
      : switch (column) {
          SortBy.path => pathWidth,
          SortBy.leftSize || SortBy.rightSize => sideWidth * .4,
          SortBy.leftTime || SortBy.rightTime => sideWidth * .6,
          SortBy.change => signWidth,
        };

  List<Widget> side(
    AppLocalizations t,
    Entry? entry,
    Entry? other,
    TreeSize? tree,
    bool newer,
  ) {
    if (entry == null) return [SizedBox(width: sideWidth)];
    final folder = entry.kind == EntryKind.dir;
    final size = folder
        ? tree == null
              ? t.panelFolder
              : '${fmt.number(tree.files)} · ${fmt.size(tree.bytes)}'
        : fmt.size(entry.size);
    final short = sideWidth < font * 13;
    final date = short
        ? fmt.shortDate(entry.modifiedTime)
        : fmt.date(entry.modifiedTime);
    Widget cell(double fraction, String text, bool marked) => SizedBox(
      width: sideWidth * fraction,
      child: Padding(
        padding: const EdgeInsets.symmetric(horizontal: 4),
        child: Align(
          alignment: Alignment.centerRight,
          child: FittedBox(
            fit: BoxFit.scaleDown,
            child: markedValue(text, marked),
          ),
        ),
      ),
    );
    final share = short ? .48 : .4;
    return [
      cell(share, size, !folder && other != null && entry.size > other.size),
      cell(1 - share, date, newer),
    ];
  }
}
