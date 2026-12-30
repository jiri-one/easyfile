import 'dart:io';

import 'package:easyfile/backend/models.dart';
import 'package:easyfile/settings/settings.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  test('overlapping saves keep the latest complete settings', () async {
    final folder = await Directory.systemTemp.createTemp('easyfile-');
    addTearDown(() => folder.delete(recursive: true));
    final settings = await Settings.load(folder.path);
    expect(settings.deletePermanently, isFalse);
    settings.pinned.add(const Location('/data', fs: 'nas'));
    final first = settings.save();
    settings.showTabs = false;
    settings.leaveOut = '.git *.tmp';
    settings.editor = (id: 'text', name: 'Editor');
    settings.keyBindings['reload'] = ['Ctrl+R'];
    await Future.wait([first, settings.save()]);
    final again = await Settings.load(folder.path);
    expect(again.pinned, settings.pinned);
    expect(again.showTabs, isFalse);
    expect(again.leaveOut, '.git *.tmp');
    expect(again.editor, settings.editor);
    expect(again.keyBindings, settings.keyBindings);
  });
}
