import 'dart:async';

import 'package:flutter/foundation.dart';

import '../backend/backend.dart';
import '../backend/models.dart';
import 'controller.dart';
import 'order.dart';

class PanelTabs extends ChangeNotifier {
  PanelTabs(this.backend, Location home, {required this.hidden, Json? saved}) {
    if (saved?['tabs'] case final List tabs) {
      for (final data in tabs) {
        if (data case {'fs': final String fs, 'path': final String path}
            when path.startsWith('/')) {
          _tabs.add(
            PanelController(
              backend,
              Location(path, fs: fs),
              hidden: hidden,
              sort:
                  ColumnId.values
                      .where((v) => v.name == data['sort'])
                      .firstOrNull ??
                  ColumnId.name,
              descending: data['descending'] == true,
            ),
          );
        }
      }
    }
    if (_tabs.isEmpty) {
      _tabs.add(PanelController(backend, home, hidden: hidden));
    }
    if (saved?['index'] case final int index) {
      active = index.clamp(0, _tabs.length - 1);
    }
    if (saved?['widths'] case final List widths
        when widths.length == 3 && widths.every((n) => n is num && n > 0)) {
      this.widths = widths.cast<num>().map((n) => n.toDouble()).toList();
    }
    _changes = backend.changes.listen((location) {
      if (location == panel.folder) panel.changed(quiet: true);
    });
    _jobs = backend.finishedJobs.listen(_completed);
    _connections = backend.connections;
    backend.addListener(_connectionChanged);
    _activate();
  }

  final Backend backend;
  final _tabs = <PanelController>[];
  late final StreamSubscription<Location> _changes;
  late final StreamSubscription<Job> _jobs;
  bool hidden;
  int active = 0;
  List<double>? widths;
  bool _offline = false;
  late List<Connection> _connections;
  int get count => _tabs.length;
  PanelController get panel => _tabs[active];
  PanelController operator [](int index) => _tabs[index];

  Json toJson() {
    final saved = <Json>[];
    var index = 0;
    for (final (i, tab) in _tabs.indexed) {
      if (tab.temporary) continue;
      if (i <= active) index = saved.length;
      saved.add({
        ...tab.folder.toJson(),
        'sort': tab.sort.name,
        'descending': tab.descending,
      });
    }
    return {'index': index, 'tabs': saved, 'widths': ?widths};
  }

  void _completed(Job job) {
    if (panel.offline || panel.results) return;
    final mount = panel.space?.mount;
    final nfs = panel.space?.type.startsWith('nfs') ?? false;
    bool affected(Location folder) =>
        folder == panel.folder ||
        folder.fs == panel.folder.fs &&
            mount != null &&
            (mount == '/' ||
                folder.path == mount ||
                folder.path.startsWith('$mount/')) ||
        // The NFS server copies between its own folders, which have other paths.
        nfs && panel.folder.isLocal && !folder.isLocal;

    final dest = job.dest;
    if (dest != null &&
            affected(job.kind == JobKind.pack ? dest.parent : dest) ||
        job.sources.any((source) => affected(source.parent))) {
      panel.changed();
    }
  }

  void _connectionChanged() {
    final current = backend.connections;
    if (listEquals(_connections, current)) return;
    _connections = current;
    if (_offline != panel.offline) {
      panel.reload(connectAgain: false);
    } else {
      backend.connect(panel.folder.fs, again: false);
    }
    notifyListeners();
  }

  void _activate() {
    _offline = panel.offline;
    panel.hidden = hidden;
    panel.addListener(_panelChanged);
    panel.reload(connectAgain: false);
  }

  void _panelChanged() {
    _offline = panel.offline;
    notifyListeners();
  }

  void show(int index) {
    panel.removeListener(_panelChanged);
    active = index % count;
    _activate();
  }

  void add([Location? folder]) {
    _tabs.add(
      PanelController(
        backend,
        folder ?? panel.folder,
        hidden: hidden,
        sort: panel.sort,
        descending: panel.descending,
      ),
    );
    show(count - 1);
  }

  void addResults(SearchQuery query, Stream<Found> results) {
    final tab = PanelController(
      backend,
      query.folder,
      sort: panel.sort,
      descending: panel.descending,
    );
    tab.showResults(query, results);
    _tabs.add(tab);
    show(count - 1);
  }

  void close([int? index]) {
    if (count == 1) return;
    final i = index ?? active;
    final wasActive = i == active;
    _tabs.removeAt(i).dispose();
    if (i < active || active == count) active--;
    if (wasActive) {
      _activate();
    } else {
      notifyListeners();
    }
  }

  void showHidden(bool value) {
    if (hidden == value) return;
    hidden = panel.hidden = value;
    if (!panel.results) panel.rearrange();
  }

  @override
  void dispose() {
    _changes.cancel();
    _jobs.cancel();
    backend.removeListener(_connectionChanged);
    for (final tab in _tabs) {
      tab.dispose();
    }
    super.dispose();
  }
}
