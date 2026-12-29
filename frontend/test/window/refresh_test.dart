import 'package:easyfile/backend/models.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';

import 'screen.dart';

void main() {
  testWidgets('rename updates both panels when the server cannot watch', (
    tester,
  ) async {
    final s = Screen();
    const folder = Location('/shared', fs: 'storage');
    s.backend.peers[folder.fs] = const Connection(
      id: 'storage',
      name: 'Storage',
      kind: ConnectionKind.ftp,
      address: 'storage',
      state: ConnectionState.online,
    );
    s.settings.panels = [
      for (var i = 0; i < 2; i++)
        {
          'tabs': [folder.toJson()],
        },
    ];
    await s.show(tester);
    await press(tester, LogicalKeyboardKey.end);
    await press(tester, LogicalKeyboardKey.f2);
    tester.testTextInput.enterText('budget.txt');
    await tester.testTextInput.receiveAction(TextInputAction.done);
    await tester.pumpAndSettle();
    expect(s.client.renamed, folder.child('notes.txt'));
    expect(find.text('budget'), findsNWidgets(2));
    expect(find.textContaining('budget.txt'), findsOneWidget);
    expect(s.client.requests, List.filled(4, folder));
  });

  testWidgets('a job updates free space in both folders on the same mount', (
    tester,
  ) async {
    final s = Screen();
    const folders = [Location('/home/a'), Location('/home/b')];
    s.settings.panels = [
      for (final folder in folders)
        {
          'tabs': [folder.toJson()],
        },
    ];
    Space space(int free) =>
        Space(mount: '/home', type: 'ext4', free: free, total: 100);
    s.client.space = space(75);
    await s.show(tester);
    expect(find.textContaining('75 B free'), findsNWidgets(2));
    s.client.space = space(50);
    s.backend.completed.add(
      Job.fromJson({
        'id': 'trash',
        'kind': 'trash',
        'state': 'done',
        'machine': 'local',
        'sources': [folders.first.child('budget.txt').toJson()],
        'speed': 0,
        'current': '',
        'started': 0,
        'finished': 1,
        'errorCount': 0,
      }),
    );
    await tester.pumpAndSettle();
    expect(find.textContaining('50 B free'), findsNWidgets(2));
    expect(s.client.requests, [...folders, ...folders]);
  });
}
