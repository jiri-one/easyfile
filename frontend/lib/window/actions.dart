part of 'window.dart';

extension _Actions on _FileWindowState {
  bool enabled(Command command) {
    final p = panel;
    final row = p.current;
    final any = p.ready && (row != null || p.selected.isNotEmpty);
    return switch (command) {
      Command.back => p.canBack,
      Command.forward => p.canForward,
      Command.parent => p.results || !p.folder.isRoot,
      Command.root => !p.folder.isRoot,
      Command.reveal => p.ready && p.results && row != null,
      Command.pin || Command.bookmark || Command.hidden => !p.results,
      Command.nextTab ||
      Command.previousTab ||
      Command.closeTab => tabs.count > 1,
      Command.open => p.ready && (row != null || p.onParent),
      Command.openLeft || Command.openRight =>
        p.ready &&
            (row?.entry.isFolder == true ||
                p.onParent ||
                p.results && row != null),
      Command.view ||
      Command.edit ||
      Command.openWith => p.ready && row != null && !row.entry.isFolder,
      Command.rename => p.ready && row != null,
      Command.terminal || Command.commandLine => shell && p.ready,
      Command.insertName => shell && p.ready && row != null,
      Command.clipboard ||
      Command.cut ||
      Command.trash ||
      Command.permanent ||
      Command.delete ||
      Command.properties => any,
      Command.pack || Command.copy || Command.move => any && !other.results,
      Command.unpack =>
        any &&
            !other.results &&
            (p.selected.isEmpty
                    ? [row!]
                    : p.items.where((item) => p.selected.contains(item.id)))
                .every((item) => isArchive(item.entry.name)),
      Command.paste ||
      Command.mkdir ||
      Command.newText => p.ready && !p.results,
      Command.search => p.ready,
      Command c when c.index >= Command.pin1.index =>
        settings.pinned.length > c.index - Command.pin1.index,
      _ => true,
    };
  }

  Future<void> terminal([String? command]) => host.openTerminal(
    panel.folder,
    connection: backend.connection(panel.folder.fs),
    command: command,
    terminal: settings.terminal,
  );

  void _toggle(List<Location> places) {
    if (!places.remove(panel.folder)) places.add(panel.folder);
    _save();
  }

  Future<void> _places(int index) async {
    activatePanel(index);
    final location = await chooseStart(context);
    if (location != null && mounted) sides[index].panel.go(location);
  }

  Future<void> execute(Command command) async {
    final p = panel;
    final client = backend.client;
    final folder = p.folder;
    final target = other.folder;
    final row = p.current;
    final t = AppLocalizations.of(context);
    if (command.index <= Command.rangeLast.index) {
      final range = command.index >= Command.rangeUp.index;
      final move = Command.values[command.index % Command.rangeUp.index];
      if (p.search.isNotEmpty && (move == Command.up || move == Command.down)) {
        p.find(p.search, step: move == Command.up ? -1 : 1);
      } else {
        p.move(switch (move) {
          Command.up => p.cursor - 1,
          Command.down => p.cursor + 1,
          Command.pageUp => p.cursor - p.page,
          Command.pageDown => p.cursor + p.page,
          Command.first => 0,
          _ => p.length - 1,
        }, range: range);
      }
      return;
    }
    if (p.search.isNotEmpty && command != Command.cancel) p.find('');
    if (command.index >= Command.pin1.index) {
      p.go(settings.pinned[command.index - Command.pin1.index]);
      return;
    }
    final onParent = p.onParent;
    List<FileRef>? menuFiles;
    if (command == Command.menu || command == Command.fileMenu) {
      final results = p.results;
      final available = Command.values.where(enabled).toSet();
      final items = p.items;
      final ids = {...p.selected, ?row?.id};
      menuFiles = p.files;
      do {
        final choice = await commandMenu(
          context,
          command,
          available.contains,
          folder,
        );
        if (!mounted ||
            choice == null ||
            panel != p ||
            p.folder != folder ||
            p.results != results ||
            (command == Command.fileMenu ? !p.ready : !enabled(choice))) {
          return;
        }
        if (command == Command.fileMenu && items != p.items && ids.isNotEmpty) {
          for (final item in p.items) {
            if (item.id == row?.id &&
                item.entry.isFolder != row?.entry.isFolder) {
              return;
            }
            ids.remove(item.id);
            if (ids.isEmpty) break;
          }
          if (ids.isNotEmpty) return;
        }
        command = choice;
      } while (command == Command.fileMenu);
    }
    late final sources = menuFiles ?? p.files;
    Future<void> start(Future<bool> job) async {
      final used = {...p.selected};
      if (await job &&
          mounted &&
          p.folder == folder &&
          setEquals(p.selected, used)) {
        p.select(false);
      }
    }

    switch (command) {
      case Command.other:
        activatePanel(1 - side);
      case Command.swap:
        swap();
      case Command.open:
        if (onParent) {
          p.up();
        } else if (row!.entry.isFolder) {
          p.go(p.file(row).location);
        } else {
          await host.open(client, [p.file(row).location]);
        }
      case Command.parent:
        p.up();
      case Command.root:
        p.go(folder.root);
      case Command.home:
        p.go(widget.home);
      case Command.back:
        p.travel(-1);
      case Command.forward:
        p.travel(1);
      case Command.reveal || Command.openLeft || Command.openRight:
        final destination = command == Command.reveal
            ? p
            : sides[command == Command.openLeft ? 0 : 1].panel;
        if (onParent) {
          destination.go(p.results ? folder : folder.parent);
        } else {
          final location = p.file(row!).location;
          if (p.results) {
            destination.go(location.parent, focus: location.name);
          } else {
            destination.go(location);
          }
        }
      case Command.editPath:
        p.edit(path: true);
      case Command.placesLeft:
        await _places(0);
      case Command.placesRight:
        await _places(1);
      case Command.history || Command.bookmarks:
        final location = await choosePlace(
          context,
          command.label(t),
          command == Command.history ? p.history : settings.bookmarks,
        );
        if (mounted && location != null) p.go(location);
      case Command.bookmark:
        _toggle(settings.bookmarks);
      case Command.pin:
        _toggle(settings.pinned);
      case Command.newTab:
        tabs.add();
      case Command.closeTab:
        tabs.close();
      case Command.previousTab:
        tabs.show(tabs.active - 1);
      case Command.nextTab:
        tabs.show(tabs.active + 1);
      case Command.insert:
        p.toggle(advance: true);
      case Command.select:
        p.toggle(count: true);
      case Command.all:
        p.select(true);
      case Command.none:
        p.select(false);
      case Command.invert:
        p.select(null);
      case Command.addPattern || Command.removePattern:
        final pattern = await askPattern(context, command);
        if (mounted && pattern != null) {
          p.select(command == Command.addPattern, pattern: pattern);
        }
      case Command.rename:
        p.edit(row: row);
      case Command.view:
        final location = p.file(row!).location;
        final files = [
          for (final item in p.items)
            if (!item.entry.isFolder) p.file(item),
        ];
        await viewFile(
          context,
          files,
          files.indexWhere((v) => v.location == location),
          offset: row.match?.offset,
        );
      case Command.edit:
        await editFile(context, p.file(row!).location);
      case Command.mkdir || Command.newText:
        final created = await (command == Command.mkdir
            ? createFolder(context, folder)
            : createTextFile(context, folder));
        if (mounted && created != null) {
          for (final side in sides) {
            if (side.panel.folder == folder) {
              side.panel.reload(focus: side.panel == p ? created.name : null);
            }
          }
        }
      case Command.copy || Command.move:
        await start(
          transferFiles(
            context,
            sources,
            target,
            move: command == Command.move,
          ),
        );
      case Command.delete || Command.trash || Command.permanent:
        await deleteFiles(
          context,
          sources,
          permanently:
              command == Command.permanent ||
              command == Command.delete && settings.deletePermanently,
        );
      case Command.terminal:
        await terminal();
      case Command.quit:
        await _save();
        await host.closeWindow();
      case Command.clipboard || Command.cut:
        await host.copyFiles(client, (
          files: [for (final f in sources) f.location],
          cut: command == Command.cut,
        ));
      case Command.paste:
        final clipboard = await host.pasteFiles();
        if (clipboard == null || clipboard.files.isEmpty || !mounted) return;
        await client.start(
          JobSpec(
            kind: clipboard.cut ? JobKind.move : JobKind.copy,
            sources: clipboard.files,
            dest: folder,
          ),
        );
      case Command.undo:
        if (await client.undoable() != null) {
          await client.undo();
        } else if (mounted) {
          await showNotice(context, t.cmdUndo, Text(t.opUndoEmpty));
        }
      case Command.reload:
        if (p.results) {
          await p.repeat();
        } else {
          p.reload();
        }
      case Command.compare:
        final left = sides.first.panel;
        final right = sides.last.panel;
        if (left.results || right.results || left.folder == right.folder) {
          await showNotice(
            context,
            t.cmdCompare,
            Text(
              left.results || right.results
                  ? t.compareResults
                  : t.compareSameFolder,
            ),
          );
        } else {
          await compareFolders(context, left.folder, right.folder);
        }
      case Command.search:
        final last = p.query ?? lastQuery;
        final query = SearchQuery(
          folder,
          name: last?.name ?? const TextMatch(''),
          text: last?.text ?? const TextMatch(''),
          kind: last?.kind,
          extensions: last?.extensions ?? const [],
          modified: last?.modified ?? (min: 0, max: 0),
          size: last?.size ?? (min: 0, max: 0),
          hidden: last?.hidden ?? settings.showHidden,
          subfolders: last?.subfolders ?? true,
        );
        final result = await askSearch(context, query);
        if (result == null) return;
        if (!mounted) {
          await result.results.listen(null).cancel();
          return;
        }
        lastQuery = result.query;
        tabs.addResults(result.query, result.results);
      case Command.properties:
        await showProperties(context, sources);
        if (mounted) p.changed();
      case Command.openWith:
        await openWith(context, sources);
      case Command.pack:
        await start(packFiles(context, sources, target));
      case Command.unpack:
        await start(unpackFiles(context, sources, target));
      case Command.jobs:
        await showJobs(context);
      case Command.connections:
        final place = await showConnections(context);
        if (mounted && place != null) p.go(place);
      case Command.access:
        await showAccess(context);
      case Command.bin:
        await showTrash(context, folder.fs);
        if (mounted) {
          for (final side in sides) {
            side.panel.changed();
          }
        }
      case Command.commandLine:
        focusLine();
      case Command.insertName:
        focusLine(name: row!.entry.name);
      case Command.settings:
        await showSettings(context);
      case Command.keys:
        await showKeys(context);
      case Command.cancel:
        if (p.search.isEmpty &&
            !p.loading &&
            !p.searching &&
            p.selected.isNotEmpty) {
          p.select(false);
        }
        p.cancel();
      case Command.hidden:
        settings.showHidden = !settings.showHidden;
      case Command.tabs:
        settings.showTabs = !settings.showTabs;
      case Command.line:
        settings.showCommandLine = !settings.showCommandLine;
      case Command.functions:
        settings.showFunctionKeys = !settings.showFunctionKeys;
      case Command.status:
        settings.showStatus = !settings.showStatus;
      case Command.zoomIn:
        settings.zoom = math.min(2, settings.zoom + .1);
      case Command.zoomOut:
        settings.zoom = math.max(.65, settings.zoom - .1);
      case Command.zoomReset:
        settings.zoom = 1;
      default:
        return;
    }
    if (const {
      Command.hidden,
      Command.tabs,
      Command.line,
      Command.functions,
      Command.status,
      Command.zoomIn,
      Command.zoomOut,
      Command.zoomReset,
    }.contains(command)) {
      await _save();
    }
  }
}
