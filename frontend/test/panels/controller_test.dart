import 'dart:async';

import 'package:easyfile/backend/models.dart';
import 'package:easyfile/panels/controller.dart';
import 'package:easyfile/panels/order.dart';
import 'package:easyfile/panels/tabs.dart';
import 'package:flutter_test/flutter_test.dart';

import 'fakes.dart';

void main() {
  late TestClient client;
  late TestBackend backend;
  late PanelController panel;
  const home = Location('/home');
  setUp(() {
    client = TestClient();
    backend = TestBackend(client);
    panel = PanelController(backend, home);
  });
  tearDown(() {
    panel.dispose();
    backend.dispose();
  });

  test('folders first, Czech order, natural numbers and exact ties', () async {
    client.entries = [
      for (final s in [
        'ch',
        'ča',
        'H',
        'cZ',
        'hZ',
        'a010',
        'a2',
        'A2',
        'i',
        'Á',
        'a',
      ])
        file(s),
      dir('z.x'),
      file('.hidden'),
    ];
    await panel.reload();
    expect(panel.items.map((row) => row.entry.name), [
      'z.x',
      'a',
      'Á',
      'A2',
      'a2',
      'a010',
      'cZ',
      'ča',
      'H',
      'hZ',
      'ch',
      'i',
    ]);
    expect(panel.items.first.extension, '');
    await panel.order(ColumnId.name);
    expect(panel.items.first.entry.isFolder, isTrue);
    expect(panel.items[1].entry.name, 'i');
    expect(FileItem(file('.hidden')).extension, '');
    expect(FileItem(file('.hidden.txt')).extension, 'txt');
    expect(FileItem(file('a.tar.gz')).stem, 'a.tar');
  });

  test(
    'quick search prefers prefixes, then substrings and cycles matches',
    () async {
      client.entries = [file('a-řád'), file('Řádný'), file('výřad')];
      await panel.reload();
      panel.find('rad');
      expect(panel.current!.entry.name, 'Řádný');
      panel.find('rad', step: 1);
      expect(panel.current!.entry.name, 'výřad');
      panel.find('rad', step: -1);
      expect(panel.current!.entry.name, 'Řádný');
      panel.find('adn');
      expect(panel.current!.entry.name, 'Řádný');
      panel.cancel();
      expect(panel.search, isEmpty);
    },
  );

  test(
    'selection tracks names on refresh and cursor stays after delete',
    () async {
      await panel.reload();
      panel.move(2);
      panel.toggle();
      client.entries = [...client.entries, file('a')];
      await panel.reload();
      expect(panel.cursor, 3);
      expect(panel.files.single.location, home.child('data.csv'));
      client.entries.removeWhere((e) => e.name == 'data.csv');
      await panel.reload();
      expect(panel.cursor, 3);
      expect(panel.current!.entry.name, 'notes.txt');
      expect(panel.selected, isEmpty);
      await panel.go(home.child('Projects'));
      await panel.up();
      expect(panel.current!.entry.name, 'Projects');
      await panel.travel(-1);
      expect(panel.canForward, isTrue);
      await panel.go(home.child('Projects').child('a').child('b'));
      await panel.go(home);
      expect(panel.current!.entry.name, 'Projects');
      await panel.go(const Location('/elsewhere'));
      expect(panel.canForward, isFalse);
    },
  );

  test(
    'range shrinks, patterns and inversion skip parent, Space counts folders',
    () async {
      await panel.reload();
      panel.move(1);
      panel.toggle(count: true);
      await Future<void>.delayed(Duration.zero);
      expect(panel.selectedBytes, 123);
      panel.move(3, range: true);
      expect(panel.selectedBytes, 143);
      panel.move(2, range: true);
      expect(panel.selectedBytes, 133);
      panel.select(null);
      expect(panel.selected, {'notes.txt'});
      panel.select(true, pattern: '?ata.C*');
      expect(panel.selectedBytes, 20);
      panel.select(false);
      expect(panel.selectedBytes, 0);
      panel.move(0);
      panel.toggle(advance: true);
      expect(panel.cursor, 1);
      expect(panel.selected, isEmpty);
    },
  );

  test('sorting visible files also sorts a pending refresh', () async {
    client.entries = [file('a', size: 2), file('b', size: 1)];
    await panel.reload();
    final pending = client.delayed[home] = Completer<Listing>();
    final refresh = panel.reload();
    await panel.order(ColumnId.size);
    expect(panel.items.map((row) => row.id), ['b', 'a']);
    expect(panel.loading, isTrue);
    expect(client.aborted, isEmpty);
    pending.complete(
      Listing(
        path: home.path,
        entries: [...client.entries, file('c', size: 0)],
      ),
    );
    await refresh;
    expect(panel.items.map((row) => row.id), ['c', 'b', 'a']);
  });

  test(
    'late reply cannot replace a new folder, Escape aborts a slow request',
    () async {
      const slow = Location('/slow');
      client.delayed[slow] = Completer<Listing>();
      final loading = panel.go(slow);
      expect(panel.loading, isTrue);
      await panel.go(home);
      client.delayed[slow]!.complete(const Listing(path: '/slow', entries: []));
      await loading;
      expect(panel.folder, home);
      expect(panel.items, isNotEmpty);
      expect(client.aborted, [slow]);
      client.delayed[slow] = Completer<Listing>();
      unawaited(panel.go(slow));
      panel.cancel();
      await Future<void>.delayed(Duration.zero);
      expect(client.aborted, [slow, slow]);
      expect(panel.folder, home);
      expect(panel.ready, isTrue);
    },
  );

  test('only visible folders load and connect their place once', () async {
    Connection nas(ConnectionState state) => Connection(
      id: 'nas',
      name: 'NAS',
      kind: ConnectionKind.easyfile,
      address: 'nas',
      state: state,
    );
    const remote = Location('/share', fs: 'nas');
    final tabs = PanelTabs(backend, home, hidden: false);
    addTearDown(tabs.dispose);
    tabs.add(remote);
    expect(tabs.panel.offline, isTrue);
    expect(client.requests, [home]);
    tabs.show(0);
    final hidden = tabs.toJson();
    tabs.show(1);
    final shown = tabs.toJson();

    backend.peers['nas'] = nas(ConnectionState.offline);
    final other = PanelTabs(backend, home, hidden: false, saved: hidden);
    addTearDown(other.dispose);
    expect(client.connected, isEmpty);
    final restored = PanelTabs(backend, home, hidden: false, saved: shown);
    addTearDown(restored.dispose);
    expect(restored.panel.folder, remote);
    expect(client.connected, ['nas']);
    expect(client.requests, isNot(contains(remote)));

    backend.peers['nas'] = nas(ConnectionState.online);
    backend.notifyListeners();
    expect(client.requests.where((folder) => folder == remote), hasLength(2));
    backend.peers['nas'] = nas(ConnectionState.offline);
    backend.notifyListeners();
    expect(restored.panel.offline, isTrue);
    expect(client.connected, ['nas']);
    restored.panel.go(remote);
    expect(client.connected, ['nas', 'nas']);
  });

  test('a place announced after the start connects too', () async {
    final tabs = PanelTabs(
      backend,
      const Location('/share', fs: 'nas'),
      hidden: false,
    );
    addTearDown(tabs.dispose);
    expect(client.connected, isEmpty);
    backend.peers['nas'] = const Connection(
      id: 'nas',
      name: 'NAS',
      kind: ConnectionKind.easyfile,
      address: 'nas',
    );
    backend.notifyListeners();
    expect(client.connected, ['nas']);
  });
}
