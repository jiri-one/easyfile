import 'dart:async';
import 'dart:ui';

import 'package:easyfile/backend/models.dart';
import 'package:easyfile/operations/operations.dart';
import 'package:easyfile/platform/host.dart';
import 'package:flutter_test/flutter_test.dart';

import 'harness.dart';

class _Client extends FakeClient {
  final metadata = Completer<Details>();
  final count = Completer<TreeSize>();
  int? saved;

  @override
  Future<Details> stat(Location file) => metadata.future;

  @override
  Future<TreeSize> size(Location folder, {Future<void>? abort}) => count.future;

  @override
  Future<void> setMode(Location file, int mode) async => saved = mode;
}

class _Host extends FakeHost {
  final programs = Completer<List<Program>>();

  @override
  Future<List<Program>> programsFor(String mime) => programs.future;
}

void main() {
  testWidgets(
    'a file opens from its listing while ownership and programs load independently',
    (tester) async {
      tester.view.devicePixelRatio = 1;
      tester.view.physicalSize = const Size(1100, 825);
      addTearDown(tester.view.reset);
      final client = _Client();
      final host = _Host();
      final context = await mount(
        tester,
        Live(client),
        host: host,
        scale: 1.71,
      );
      final data = entryJson('test.txt', size: 345);
      final entry = Entry.fromJson(data);
      showProperties(context, [
        (location: const Location('/test.txt'), entry: entry),
      ]);
      await tester.pump();
      expect(find.text('Counting…'), findsNothing);
      expect(find.text('test.txt'), findsOneWidget);
      expect(find.text('/'), findsOneWidget);
      expect(find.text('Text'), findsOneWidget);
      expect(find.text('345 B'), findsOneWidget);
      expect(find.textContaining('644'), findsOneWidget);
      expect(find.text('None'), findsNothing);
      final permissions = find.byTooltip('Owner · Execute');
      final initial = tester.getCenter(permissions);
      await tester.tap(permissions);
      await tester.pump();
      expect(find.textContaining('744'), findsOneWidget);
      host.programs.complete([(id: 'edit', name: 'Editor')]);
      await tester.pumpAndSettle();
      expect(find.text('Editor'), findsOneWidget);
      expect(tester.getCenter(permissions), initial);
      client.metadata.complete(
        Details.fromJson({
          'entry': {...data, 'mode': 416},
          'owner': 'owner',
          'group': 'group',
        }),
      );
      await tester.pumpAndSettle();
      expect(find.text('owner'), findsOneWidget);
      expect(find.text('group'), findsOneWidget);
      expect(find.textContaining('740'), findsOneWidget);
      expect(tester.getCenter(permissions), initial);
      await tester.tap(find.text('Save'));
      await tester.pumpAndSettle();
      expect(client.saved, 480);
    },
  );

  testWidgets(
    'large folder counts fit the phone without horizontal scrolling',
    (tester) async {
      tester.view.devicePixelRatio = 1;
      tester.view.physicalSize = const Size(392, 785);
      addTearDown(tester.view.reset);
      final client = _Client();
      final context = await mount(
        tester,
        Live(client),
        scale: 1.8,
        language: 'cs',
      );
      showProperties(context, [ref('/folder', kind: EntryKind.dir)]);
      await tester.pumpAndSettle();
      client.count.complete(
        TreeSize.fromJson({'files': 12789, 'dirs': 483, 'bytes': 100}),
      );
      await tester.pumpAndSettle();
      for (final count in ['789', '483']) {
        expect(
          tester.getTopRight(find.textContaining(count)).dx,
          lessThanOrEqualTo(392),
        );
      }
    },
  );

  testWidgets(
    'a folder count fills reserved rows without moving the permissions grid',
    (tester) async {
      final client = _Client();
      final context = await mount(tester, Live(client));
      final data = entryJson('folder', kind: 'dir');
      showProperties(context, [
        (location: const Location('/folder'), entry: Entry.fromJson(data)),
      ]);
      await tester.pumpAndSettle();
      expect(find.text('Counting…'), findsOneWidget);
      final permissions = find.byTooltip('Owner · Execute');
      final initial = tester.getCenter(permissions);
      client.count.complete(
        TreeSize.fromJson({'files': 2, 'dirs': 1, 'bytes': 100}),
      );
      await tester.pumpAndSettle();
      expect(find.text('100 B'), findsOneWidget);
      expect(find.text('Files: 2 · Folders: 1'), findsOneWidget);
      expect(tester.getCenter(permissions), initial);
      client.metadata.complete(
        Details.fromJson({'entry': data, 'owner': 'owner', 'group': 'group'}),
      );
      await tester.pumpAndSettle();
      expect(find.text('owner'), findsOneWidget);
      expect(tester.getCenter(permissions), initial);
    },
  );
}
