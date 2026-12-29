import 'dart:async';
import 'dart:io';
import 'dart:ui' as ui;

import 'package:flutter/rendering.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

late WidgetController screen;
final keyboard = TestTextInput();
const allow = 'Allow paired machines to access files';
const showCode = 'Show pairing code';
const access = 'Access from other machines';

void check(bool ok, String expected) {
  if (!ok) throw StateError('Expected $expected');
}

Future<void> until(String expected, FutureOr<bool> Function() ready) async {
  final watch = Stopwatch()..start();
  while (!await ready()) {
    check(watch.elapsed.inSeconds < 15, expected);
    await screen.pump();
  }
}

Future<void> see(String text) => until(
  '“$text” on screen',
  () => find.textContaining(text).evaluate().isNotEmpty,
);

Future<void> contents(File file, String text) => until(
  '$text in ${file.path}',
  () => file.existsSync() && file.readAsStringSync() == text,
);

Future<void> type(String text) async {
  await until('a focused input', () => keyboard.hasAnyClients);
  keyboard.enterText(text);
  await screen.pump();
}

Future<String> pairingCode() async {
  await see('Copy code');
  final groups = find.textContaining(RegExp(r'^[A-Z2-9]{4}$')).evaluate();
  check(groups.length == 4, 'four groups in the pairing code');
  return groups.map((e) => (e.widget as Text).data!).join();
}

Future<void> screenshot(String path) async {
  final view = RendererBinding.instance.renderViews.single;
  final layer = view.debugLayer! as OffsetLayer;
  final image = await layer.toImage(view.paintBounds);
  final data = await image.toByteData(format: ui.ImageByteFormat.png);
  await File(path).writeAsBytes(data!.buffer.asUint8List());
  image.dispose();
}
