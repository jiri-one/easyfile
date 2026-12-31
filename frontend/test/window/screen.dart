import 'package:easyfile/backend/models.dart';
import 'package:easyfile/l10n/app_localizations.dart';
import 'package:easyfile/services.dart';
import 'package:easyfile/settings/settings.dart';
import 'package:easyfile/ui/ui.dart';
import 'package:easyfile/window/window.dart';
import 'package:flutter/gestures.dart' show PointerDeviceKind;
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import '../panels/fakes.dart';

class Screen {
  final client = TestClient();
  late final backend = TestBackend(client);
  final host = TestHost();
  final settings = Settings();
  final boundary = GlobalKey();

  Future<void> show(
    WidgetTester tester, {
    Size size = const Size(1100, 825),
    double scale = 1,
    String language = 'en',
  }) async {
    tester.view.physicalSize = size;
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    addTearDown(backend.dispose);
    addTearDown(settings.dispose);
    await tester.pumpWidget(
      Services(
        backend: backend,
        host: host,
        settings: settings,
        child: MaterialApp(
          theme: fileTheme(phone: size.width < 600),
          locale: Locale(language),
          debugShowCheckedModeBanner: false,
          localizationsDelegates: AppLocalizations.localizationsDelegates,
          supportedLocales: AppLocalizations.supportedLocales,
          builder: (context, child) => MediaQuery(
            data: MediaQuery.of(context)
                .copyWith(textScaler: TextScaler.linear(scale)),
            child: FileInput(
              child: RepaintBoundary(key: boundary, child: child),
            ),
          ),
          home: const FileWindow(home: Location('/home')),
        ),
      ),
    );
    await tester.pumpAndSettle();
  }
}

Future<TestGesture> addMouse(WidgetTester tester) async {
  final mouse = await tester.createGesture(kind: PointerDeviceKind.mouse);
  await mouse.addPointer();
  addTearDown(mouse.removePointer);
  return mouse;
}

Future<void> rest(WidgetTester tester) async {
  await tester.pump(const Duration(milliseconds: 500));
  await tester.pump();
}

Future<void> press(
  WidgetTester tester,
  LogicalKeyboardKey key, {
  bool ctrl = false,
  bool shift = false,
  bool alt = false,
  String? character,
}) async {
  if (ctrl) await tester.sendKeyDownEvent(LogicalKeyboardKey.controlLeft);
  if (alt) await tester.sendKeyDownEvent(LogicalKeyboardKey.altLeft);
  if (shift) await tester.sendKeyDownEvent(LogicalKeyboardKey.shiftLeft);
  await tester.sendKeyEvent(key, character: character);
  if (shift) await tester.sendKeyUpEvent(LogicalKeyboardKey.shiftLeft);
  if (alt) await tester.sendKeyUpEvent(LogicalKeyboardKey.altLeft);
  if (ctrl) await tester.sendKeyUpEvent(LogicalKeyboardKey.controlLeft);
  await tester.pumpAndSettle();
}
