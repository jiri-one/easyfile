import 'dart:convert';
import 'dart:ui' as ui;

import 'package:easyfile/backend/models.dart';
import 'package:easyfile/viewer/viewer.dart';
import 'package:easyfile/settings/settings.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import '../operations/harness.dart';

class _Client extends FakeClient {
  Uint8List data = utf8.encode(
    'header\n${'line\n' * 100}two matches and two more\nend',
  );
  bool missing = false;

  @override
  Future<Uint8List> read(Location file, {int start = 0, int? end}) async =>
      Uint8List.sublistView(data, start, end);

  @override
  Future<Details> stat(Location file) async {
    if (missing) throw const BackendError(ErrorCode.notFound, 'gone');
    return Details.fromJson({
      'entry': entryJson(file.name, size: data.length),
      'owner': '',
      'group': '',
    });
  }
}

void main() {
  testWidgets(
    'End notices an empty file growing and the configured view key closes it',
    (tester) async {
      final client = _Client()..data = Uint8List(0);
      final settings = Settings()..keyBindings['view'] = ['F11'];
      final context = await mount(tester, Live(client), settings: settings);
      viewFile(context, [ref('/test', size: 0)], 0);
      await tester.pumpAndSettle();
      expect(find.text('Empty file'), findsOneWidget);
      client.data = utf8.encode('new data');
      await tester.sendKeyEvent(LogicalKeyboardKey.end);
      await tester.pumpAndSettle();
      expect(find.text('new data'), findsOneWidget);
      await tester.sendKeyEvent(LogicalKeyboardKey.f11);
      await tester.pumpAndSettle();
      expect(find.text('test'), findsNothing);
    },
  );
  testWidgets('opens and marks the matching line at a byte offset', (
    tester,
  ) async {
    final client = _Client();
    final context = await mount(tester, Live(client));
    viewFile(
      context,
      [ref('/test', size: client.data.length)],
      0,
      offset: client.data.length - 10,
    );
    await tester.pumpAndSettle();
    final text = tester.widget<Text>(find.textContaining('two matches'));
    final span = text.textSpan! as TextSpan;
    expect(span.children!.first.style!.backgroundColor, Colors.black);
    expect(find.textContaining('header'), findsNothing);
  });
  testWidgets('pages, refreshes the end and survives removal', (tester) async {
    final client = _Client();
    final context = await mount(tester, Live(client));
    viewFile(context, [ref('/test', size: client.data.length)], 0);
    await tester.pumpAndSettle();
    expect(find.textContaining('header'), findsOneWidget);
    await tester.sendKeyEvent(LogicalKeyboardKey.pageDown);
    await tester.pumpAndSettle();
    expect(find.textContaining('header'), findsNothing);
    client.data = utf8.encode('${utf8.decode(client.data)}\nappended');
    await tester.sendKeyEvent(LogicalKeyboardKey.end);
    await tester.pumpAndSettle();
    expect(find.textContaining('appended'), findsOneWidget);
    expect(find.text('100%'), findsOneWidget);
    await tester.sendKeyEvent(LogicalKeyboardKey.home);
    await tester.pumpAndSettle();
    expect(find.textContaining('header'), findsOneWidget);
    client.missing = true;
    await tester.sendKeyEvent(LogicalKeyboardKey.end);
    await tester.pumpAndSettle();
    expect(find.textContaining('no longer available'), findsOneWidget);
    await tester.sendKeyEvent(LogicalKeyboardKey.f3);
    await tester.pumpAndSettle();
    expect(find.text('test'), findsNothing);
  });

  testWidgets(
    'searches with Ctrl+F and F3 then picks an editor for a remote file',
    (tester) async {
      final client = _Client();
      final host = FakeHost();
      final context = await mount(tester, Live(client), host: host);
      final file = ref('/test', size: client.data.length, fs: 'nas');
      viewFile(context, [file], 0);
      await tester.pumpAndSettle();
      await tester.sendKeyDownEvent(LogicalKeyboardKey.controlLeft);
      await tester.sendKeyEvent(LogicalKeyboardKey.keyF);
      await tester.sendKeyUpEvent(LogicalKeyboardKey.controlLeft);
      await tester.pumpAndSettle();
      await tester.enterText(find.byType(TextField), 'two');
      await tester.testTextInput.receiveAction(TextInputAction.done);
      await tester.pumpAndSettle();
      expect(find.textContaining('two matches'), findsOneWidget);
      await tester.sendKeyEvent(LogicalKeyboardKey.f3);
      await tester.pumpAndSettle();
      expect(find.textContaining('two matches'), findsNothing);
      expect(find.textContaining('two more'), findsOneWidget);
      await tester.sendKeyEvent(LogicalKeyboardKey.escape);
      await tester.pumpAndSettle();
      expect(find.byType(TextField), findsNothing);
      await tester.sendKeyEvent(LogicalKeyboardKey.f4);
      await tester.pumpAndSettle();
      await tester.tap(find.text('Editor · Default'));
      await tester.pumpAndSettle();
      expect(host.opened, [file.location]);
      expect(host.program?.id, 'edit');
    },
  );

  testWidgets('switches binary view and encoding', (tester) async {
    final client = _Client()..data = Uint8List.fromList([0, 0x41, 0x42, 0x43]);
    final context = await mount(tester, Live(client));
    viewFile(context, [ref('/data', size: 4)], 0);
    await tester.pumpAndSettle();
    expect(find.textContaining('00 41 42 43'), findsOneWidget);
    await tester.tap(find.text('Hexadecimal'));
    await tester.pumpAndSettle();
    expect(find.text('UTF-8'), findsOneWidget);
    await tester.tap(find.text('UTF-8'));
    await tester.pumpAndSettle();
    expect(find.text('Windows-1250'), findsOneWidget);
    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await tester.pumpAndSettle();
    expect(find.text('data'), findsNothing);
  });

  testWidgets('decodes an image, zooms and navigates to its neighbour', (
    tester,
  ) async {
    final data = await tester.runAsync(() async {
      final recorder = ui.PictureRecorder();
      ui.Canvas(recorder).drawColor(Colors.black, BlendMode.src);
      final picture = recorder.endRecording();
      final image = await picture.toImage(1600, 1200);
      final bytes = await image.toByteData(format: ui.ImageByteFormat.png);
      image.dispose();
      picture.dispose();
      return bytes!.buffer.asUint8List();
    });
    final client = _Client()..data = data!;
    final context = await mount(tester, Live(client));
    viewFile(context, [
      for (final name in ['a.png', 'b.png'])
        ref('/$name', size: client.data.length),
    ], 0);
    await tester.pumpAndSettle();
    for (var i = 0; i < 50 && find.byType(RawImage).evaluate().isEmpty; i++) {
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 10)),
      );
      await tester.pump();
    }
    expect(find.byType(RawImage), findsOneWidget);
    // DarkLook sets this, so that the picture and its page undo the inversion.
    addTearDown(tester.platformDispatcher.clearAccessibilityFeaturesTestValue);
    tester.platformDispatcher.accessibilityFeaturesTestValue =
        const FakeAccessibilityFeatures(invertColors: true);
    await tester.pumpAndSettle();
    expect(tester.widget<RawImage>(find.byType(RawImage)).invertColors, isTrue);
    expect(
      tester
          .widget<ColoredBox>(
            find
                .ancestor(
                  of: find.byType(RawImage),
                  matching: find.byType(ColoredBox),
                )
                .first,
          )
          .color,
      Colors.black,
    );
    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await tester.pumpAndSettle();
    expect(find.text('Fit to window'), findsOneWidget);
    for (final (key, name) in [
      (LogicalKeyboardKey.arrowRight, 'b.png'),
      (LogicalKeyboardKey.pageUp, 'a.png'),
      (LogicalKeyboardKey.pageDown, 'b.png'),
    ]) {
      await tester.sendKeyEvent(key);
      await tester.pumpAndSettle();
      expect(find.text(name), findsOneWidget);
    }
    Focus.of(tester.element(find.byIcon(Icons.close))).requestFocus();
    await tester.pumpAndSettle();
    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await tester.pumpAndSettle();
    expect(find.text('b.png'), findsNothing);
  });
}
