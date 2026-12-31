import 'dart:math' as math;

import 'package:flutter/gestures.dart';
import 'package:material_ui/material_ui.dart' hide ConnectionState;

import '../backend/address.dart';
import '../backend/models.dart';
import '../commands/command.dart';
import '../connections/connections.dart';
import '../l10n/app_localizations.dart';
import '../operations/common.dart';
import '../services.dart';
import '../ui/ui.dart';
import 'controller.dart';
import 'edit.dart';
import 'table.dart';
import 'tabs.dart';

String panelTitle(BuildContext context, PanelController panel) {
  final t = AppLocalizations.of(context);
  return panel.results ? t.panelResults : panel.backend.title(t, panel.folder);
}

class PanelView extends StatelessWidget {
  const PanelView({
    super.key,
    required this.tabs,
    required this.active,
    required this.activate,
    required this.places,
    required this.run,
    required this.save,
  });
  final PanelTabs tabs;
  final bool active;
  final VoidCallback activate;
  final Command places;
  final ValueChanged<Command> run;
  final VoidCallback save;

  PanelController get panel => tabs.panel;

  @override
  Widget build(BuildContext context) {
    final t = AppLocalizations.of(context);
    final settings = Services.of(context).settings;
    final formats = Formats.of(context);
    final phone = isPhone(context);
    final font = MediaQuery.textScalerOf(context).scale(14);
    final line = math.max(phone ? 48.0 : 36.0, font * 1.2 + 6);
    final folder = panel.folder;
    final machine = panel.results || folder.isLocal
        ? null
        : panel.backend.machine(folder.fs);
    final selection = panel.ready
        ? t.panelSelected(
            formats.number(panel.items.length),
            formats.number(panel.selected.length),
            formats.size(panel.selectedBytes),
            formats.size(panel.totalBytes),
          )
        : '';
    final space = panel.ready ? panel.space : null;
    final percent = space == null || space.total == 0
        ? 0
        : (space.free * 100 / space.total).round();
    final bg = active ? const Color(0xffdedede) : Colors.white;
    return Listener(
      behavior: HitTestBehavior.opaque,
      onPointerDown: (event) {
        activate();
        if (event.buttons == kBackMouseButton) run(Command.back);
        if (event.buttons == kForwardMouseButton) run(Command.forward);
      },
      child: LayoutBuilder(
        builder: (context, constraints) {
          final short = constraints.maxHeight < line * 6;
          return Column(
            children: [
              if (settings.showTabs && !phone && !short)
                SizedBox(height: line, child: _TabBar(tabs, run)),
              if (!phone && !short)
                Tooltip(
                  message: places.tooltip(context, settings),
                  child: MouseRegion(
                    cursor: SystemMouseCursors.click,
                    child: GestureDetector(
                      onTap: () => run(places),
                      child: _line(
                        bg,
                        font,
                        Row(
                          children: [
                            Icon(
                              panel.results
                                  ? Icons.folder_open_outlined
                                  : folder.isLocal
                                  ? Icons.storage_outlined
                                  : Icons.computer_outlined,
                              size: 19,
                            ),
                            const SizedBox(width: 6),
                            if (machine != null) ...[
                              ConstrainedBox(
                                constraints: BoxConstraints(
                                  maxWidth: constraints.maxWidth / 3,
                                ),
                                child: Tooltip(
                                  message: machine,
                                  child: Text(
                                    machine,
                                    maxLines: 1,
                                    overflow: TextOverflow.ellipsis,
                                    style: const TextStyle(
                                      fontWeight: FontWeight.bold,
                                    ),
                                  ),
                                ),
                              ),
                              const SizedBox(width: 12),
                            ],
                            Expanded(
                              child: panel.results
                                  ? ValueListenableBuilder<int>(
                                      valueListenable: panel.position,
                                      builder: (context, _, _) {
                                        final row = panel.current;
                                        return _fit(
                                          panel.backend.address(
                                            row == null
                                                ? folder
                                                : panel.file(row).location,
                                          ),
                                        );
                                      },
                                    )
                                  : _fit(
                                      space == null
                                          ? displayName(folder.path)
                                          : t.panelSpace(
                                              formats.size(space.free),
                                              space.type.isEmpty
                                                  ? displayName(space.mount)
                                                  : '${displayName(space.mount)} [${space.type}]',
                                              percent,
                                              formats.size(space.total),
                                            ),
                                    ),
                            ),
                          ],
                        ),
                      ),
                    ),
                  ),
                ),
              if (constraints.maxHeight >= line)
                SizedBox(
                  height: line,
                  child: panel.editingPath
                      ? InlineEdit(panel)
                      : GestureDetector(
                          onSecondaryTap: () => run(Command.copyLocation),
                          onLongPress: () => run(Command.copyLocation),
                          child: _path(context, line),
                        ),
                ),
              if (panel.searchError case final error?)
                Text(
                  errorMessage(context, error),
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                ),
              Expanded(child: _body(context, t)),
              if (panel.message case final message? when panel.search.isEmpty)
                _line(
                  ink,
                  font,
                  DefaultTextStyle.merge(
                    style: const TextStyle(color: Colors.white),
                    child: Semantics(liveRegion: true, child: _fit(message)),
                  ),
                )
              else if (!short)
                _line(
                  bg,
                  font,
                  Row(
                    children: [
                      if (panel.search.isNotEmpty) ...[
                        const Icon(Icons.search, size: 20),
                        const SizedBox(width: 4),
                        Expanded(
                          child: Text(
                            panel.search,
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                          ),
                        ),
                        if (panel.noMatch)
                          Flexible(child: _fit(t.panelNoMatch)),
                      ] else ...[
                        Expanded(
                          child: _fit(
                            [
                              selection,
                              if (phone &&
                                  space != null &&
                                  panel.selected.isEmpty)
                                t.panelShortSpace(
                                  formats.size(space.free),
                                  percent,
                                ),
                            ].join(' · '),
                          ),
                        ),
                      ],
                    ],
                  ),
                ),
            ],
          );
        },
      ),
    );
  }

  Widget _line(Color color, double font, Widget content) => Container(
    color: color,
    height: math.max(26, font * 1.2 + 5),
    padding: const EdgeInsets.symmetric(horizontal: 6),
    child: content,
  );

  Widget _fit(String text) => Align(
    alignment: Alignment.centerLeft,
    child: FittedBox(fit: BoxFit.scaleDown, child: Text(text, maxLines: 1)),
  );

  Widget _path(BuildContext context, double extent) {
    final t = AppLocalizations.of(context);
    final settings = Services.of(context).settings;
    final folder = panel.folder;
    Widget step(Command command) => SizedBox.square(
      dimension: extent,
      child: Tooltip(
        message: command.tooltip(context, settings),
        child: TextButton(
          onPressed: folder.isRoot && !panel.results
              ? null
              : () => run(command),
          style: TextButton.styleFrom(padding: EdgeInsets.zero),
          child: Text(
            command == Command.parent ? '..' : '/',
            semanticsLabel: command.label(t),
            style: const TextStyle(fontWeight: FontWeight.bold),
          ),
        ),
      ),
    );

    if (panel.results) {
      final query = panel.query!;
      return ColoredBox(
        color: wash,
        child: Row(
          children: [
            ToolButton(
              Icons.search,
              Command.search.tooltip(context, settings),
              () => run(Command.search),
            ),
            Expanded(
              child: Text(
                [
                  if (panel.searching) t.panelRunning,
                  query.name.pattern,
                  query.text.pattern,
                  panel.backend.address(folder),
                ].where((s) => s.isNotEmpty).join('  '),
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
              ),
            ),
            if (panel.searching)
              ToolButton(
                Icons.stop_outlined,
                Command.cancel.tooltip(context, settings),
                panel.cancel,
              ),
            step(Command.parent),
          ],
        ),
      );
    }
    final crumbs = <Location>[folder];
    while (!crumbs.last.isRoot) {
      crumbs.add(crumbs.last.parent);
    }
    return LayoutBuilder(
      builder: (context, box) {
        final phone = isPhone(context);
        final compact = box.maxWidth < extent * 7 || phone;
        return Row(
          children: [
            Expanded(
              child: ColoredBox(
                color: wash,
                child: Align(
                  alignment: Alignment.centerLeft,
                  child: SingleChildScrollView(
                    reverse: true,
                    scrollDirection: Axis.horizontal,
                    child: Row(
                      children: [
                        for (final item in crumbs.reversed) ...[
                          if (!item.isRoot)
                            const Icon(
                              Icons.chevron_right,
                              size: 18,
                              color: secondaryInk,
                            ),
                          GestureDetector(
                            behavior: HitTestBehavior.opaque,
                            onTap: () => item == folder
                                ? run(Command.editPath)
                                : panel.go(item),
                            child: Container(
                              alignment: Alignment.center,
                              padding: const EdgeInsets.symmetric(
                                horizontal: 7,
                              ),
                              constraints: BoxConstraints(minWidth: extent),
                              child: Text(
                                item.path == '/'
                                    ? panel.backend.address(item)
                                    : item.isRoot
                                    ? panel.backend.title(t, item)
                                    : displayName(item.name),
                                style: TextStyle(
                                  color: active ? ink : secondaryInk,
                                  fontWeight: item == folder
                                      ? FontWeight.bold
                                      : FontWeight.normal,
                                ),
                              ),
                            ),
                          ),
                        ],
                      ],
                    ),
                  ),
                ),
              ),
            ),
            if (box.maxWidth > extent * 2) ...[
              step(Command.parent),
              if (!compact) step(Command.root),
              for (final cmd in [
                if (!compact) Command.history,
                phone ? places : Command.bookmarks,
              ])
                SizedBox.square(
                  dimension: extent,
                  child: ToolButton(
                    cmd.icon!,
                    cmd.tooltip(context, settings),
                    () => run(cmd),
                  ),
                ),
            ],
          ],
        );
      },
    );
  }

  Widget _body(BuildContext context, AppLocalizations t) {
    final connection = panel.backend.connection(panel.folder.fs);
    if (panel.ready) {
      return FileTable(
        key: ObjectKey(panel),
        tabs: tabs,
        active: active,
        run: run,
        save: save,
      );
    }
    return Center(
      child: SingleChildScrollView(
        padding: const EdgeInsets.all(14),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            if (connection?.state == ConnectionState.connecting)
              Text(t.connConnecting)
            else if (panel.offline) ...[
              Text(t.panelOffline(connection?.name ?? panel.folder.fs)),
              if (connection?.error case final error?
                  when error.code != ErrorCode.offline)
                Text(errorMessage(context, error), textAlign: TextAlign.center),
              const SizedBox(height: 8),
              FileButton(
                t.panelConnect,
                () => connection == null
                    ? run(Command.connections)
                    : connectTo(context, connection),
              ),
            ] else if (panel.error case final error?) ...[
              ErrorMessage(error),
              const SizedBox(height: 8),
              FileButton(t.dialogRetry, panel.reload),
            ] else if (panel.loading) ...[
              Text(t.dialogLoading),
              const SizedBox(height: 8),
              FileButton(t.dialogCancel, panel.cancel),
            ] else
              FileButton(t.dialogRetry, panel.reload),
          ],
        ),
      ),
    );
  }
}

class _TabBar extends StatefulWidget {
  const _TabBar(this.tabs, this.run);
  final PanelTabs tabs;
  final ValueChanged<Command> run;
  @override
  State<_TabBar> createState() => _TabBarState();
}

class _TabBarState extends State<_TabBar> {
  final _scroll = ScrollController();
  (int, double)? _shown;
  @override
  void dispose() {
    _scroll.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final settings = Services.of(context).settings;
    final tabs = widget.tabs;
    return Row(
      children: [
        Expanded(
          child: LayoutBuilder(
            builder: (context, constraints) {
              final visible = (constraints.maxWidth / 180).floor().clamp(
                1,
                tabs.count,
              );
              final width = constraints.maxWidth / visible;
              if (_shown != (tabs.active, width)) {
                _shown = (tabs.active, width);
                WidgetsBinding.instance.addPostFrameCallback((_) {
                  if (!mounted || !_scroll.hasClients) return;
                  final left = width * tabs.active;
                  final right = left + width - constraints.maxWidth;
                  if (left < _scroll.offset || right > _scroll.offset) {
                    _scroll.jumpTo(left < _scroll.offset ? left : right);
                  }
                });
              }
              return ListView.builder(
                controller: _scroll,
                scrollDirection: Axis.horizontal,
                itemCount: tabs.count,
                itemExtent: width,
                itemBuilder: (context, index) {
                  final tab = tabs[index];
                  final selected = index == tabs.active;
                  return GestureDetector(
                    onTap: () => tabs.show(index),
                    onTertiaryTapUp: (_) => tabs.close(index),
                    child: Container(
                      padding: const EdgeInsets.only(left: 6),
                      decoration: BoxDecoration(
                        border: Border.all(
                          color: selected ? secondaryInk : rule,
                        ),
                        borderRadius: BorderRadius.circular(4),
                        color: selected ? wash : Colors.white,
                      ),
                      child: Row(
                        children: [
                          if (tab.offline)
                            const Icon(Icons.cloud_off_outlined, size: 18),
                          Expanded(
                            child: Text(
                              panelTitle(context, tab),
                              textAlign: TextAlign.center,
                              maxLines: 1,
                              overflow: TextOverflow.ellipsis,
                              style: TextStyle(
                                fontWeight: selected
                                    ? FontWeight.bold
                                    : FontWeight.normal,
                              ),
                            ),
                          ),
                          if (tabs.count > 1 && width >= 96)
                            ToolButton(
                              Icons.close,
                              Command.closeTab.tooltip(context, settings),
                              () => tabs.close(index),
                            ),
                        ],
                      ),
                    ),
                  );
                },
              );
            },
          ),
        ),
        ToolButton(
          Icons.add,
          Command.newTab.tooltip(context, settings),
          () => widget.run(Command.newTab),
        ),
      ],
    );
  }
}
