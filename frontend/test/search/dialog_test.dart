import 'dart:async';

import 'package:easyfile/backend/models.dart';
import 'package:easyfile/search/limits.dart';
import 'package:easyfile/search/search.dart';
import 'package:easyfile/ui/file_types.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import '../operations/harness.dart';

class _Client extends FakeClient {
  final queries = <SearchQuery>[];
  final results = StreamController<Found>();
  Completer<void>? wait;

  @override
  Future<Stream<Found>> search(SearchQuery query, {Future<void>? abort}) async {
    queries.add(query);
    if (wait != null) await wait!.future;
    if (query.text.pattern == '[') {
      throw const BackendError(ErrorCode.invalid, 'text: missing closing ]');
    }
    return results.stream;
  }
}

Finder field(String label) => find.byWidgetPredicate(
  (widget) => widget is TextField && widget.decoration?.labelText == label,
);

Future<void> alt(WidgetTester tester, LogicalKeyboardKey key) async {
  await tester.sendKeyDownEvent(LogicalKeyboardKey.altLeft);
  await tester.sendKeyEvent(key);
  await tester.sendKeyUpEvent(LogicalKeyboardKey.altLeft);
  await tester.pumpAndSettle();
}

void main() {
  const folder = Location('/parent', fs: 'nas');
  const query = SearchQuery(folder, name: TextMatch('*.txt'));
  late _Client client;

  setUp(() {
    client = _Client();
  });

  for (final (size, scale) in [
    (const Size(1600, 900), 1.71),
    (const Size(1100, 825), 1.71),
    (const Size(360, 640), 1.0),
  ]) {
    testWidgets('filter menus match the size fields at $size', (tester) async {
      tester.view.physicalSize = size;
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      final context = await mount(tester, Live(client), scale: scale);
      askSearch(context, query);
      await tester.pumpAndSettle();
      final input = field('Minimum size');
      final height = tester.getSize(input).height;
      if (size.width < 600) expect(height, greaterThanOrEqualTo(48));
      final editor = tester.widget<EditableText>(
        find.descendant(of: input, matching: find.byType(EditableText)),
      );
      for (final (label, value) in [
        ('Kind', 'All files and folders'),
        ('Modified', 'Any time'),
      ]) {
        final menu = find.byWidgetPredicate(
          (w) => w is InputDecorator && w.decoration.labelText == label,
        );
        final style = DefaultTextStyle.of(tester.element(find.text(value)))
            .style;
        expect(style.fontSize, editor.style.fontSize);
        expect(style.height, editor.style.height);
        expect(tester.getSize(menu).height, closeTo(height, 1));
      }
      await tester.sendKeyEvent(LogicalKeyboardKey.escape);
      await tester.pumpAndSettle();
    });
  }

  testWidgets('Enter submits from the name field with a physical keyboard', (
    tester,
  ) async {
    final context = await mount(tester, Live(client));
    final answer = askSearch(context, query);
    await tester.pumpAndSettle();
    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await tester.pumpAndSettle();
    expect(client.queries, hasLength(1));
    expect((await answer)?.query.name.pattern, '*.txt');
  });

  testWidgets('name starts selected and shortcuts change the focused field', (
    tester,
  ) async {
    final context = await mount(tester, Live(client));
    final answer = askSearch(context, query);
    await tester.pumpAndSettle();
    final name = field('File name pattern');
    final input = tester.widget<TextField>(name);
    expect(input.focusNode!.hasFocus, isTrue);
    expect(
      input.controller!.selection,
      const TextSelection(baseOffset: 0, extentOffset: 5),
    );
    expect(find.byTooltip('Regular expression (Alt+R)'), findsNWidgets(2));
    await tester.enterText(name, 'file.*');
    await alt(tester, LogicalKeyboardKey.keyR);
    await alt(tester, LogicalKeyboardKey.keyC);
    await tester.enterText(field('Containing text'), 'Needle');
    await alt(tester, LogicalKeyboardKey.keyW);
    await tester.testTextInput.receiveAction(TextInputAction.done);
    await tester.pumpAndSettle();
    expect(
      find.byType(TextField),
      findsNothing,
      reason: client.queries.map((q) => q.toJson()).toString(),
    );
    final result = (await answer)!;
    expect(result.query.folder, folder);
    expect(result.query.name.pattern, 'file.*');
    expect(result.query.name.regexp, isTrue);
    expect(result.query.name.matchCase, isTrue);
    expect(result.query.text.pattern, 'Needle');
    expect(result.query.text.regexp, isFalse);
    expect(result.query.text.matchCase, isFalse);
    expect(result.query.text.words, isTrue);
    final subscription = result.results.listen(null);
    expect(client.results.hasListener, isTrue);
    unawaited(subscription.cancel());
  });

  testWidgets(
    'a backend syntax error keeps the dialog and refocuses its field',
    (tester) async {
      final context = await mount(tester, Live(client));
      final answer = askSearch(context, query);
      await tester.pumpAndSettle();
      final text = field('Containing text');
      await tester.enterText(text, '[');
      await alt(tester, LogicalKeyboardKey.keyR);
      await tester.enterText(field('Search in'), 'nas:/work');
      await tester.testTextInput.receiveAction(TextInputAction.done);
      await tester.pumpAndSettle();
      final input = tester.widget<TextField>(text);
      expect(input.focusNode!.hasFocus, isTrue);
      expect(
        find.descendant(of: text, matching: find.text('missing closing ]')),
        findsOneWidget,
      );
      expect(input.controller!.text, '[');
      await tester.enterText(text, '[xz]');
      await tester.testTextInput.receiveAction(TextInputAction.done);
      await tester.pumpAndSettle();
      expect(
        find.byType(TextField),
        findsNothing,
        reason: client.queries.map((q) => q.toJson()).toString(),
      );
      final result = (await answer)!;
      expect(result.query.folder, const Location('/work', fs: 'nas'));
      expect(result.query.text.regexp, isTrue);
      final subscription = result.results.listen(null);
      expect(client.results.hasListener, isTrue);
      unawaited(subscription.cancel());
    },
  );

  testWidgets('a desktop at large text fits every filter without scrolling', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1100, 825);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final context = await mount(tester, Live(client), scale: 1.71);
    final answer = askSearch(context, query);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Include subfolders'));
    await tester.tap(find.text('Hidden files'));
    await tester.pumpAndSettle();
    for (final (label, item) in [
      ('All files and folders', 'Documents'),
      ('Any time', 'Between dates'),
    ]) {
      await tester.tap(find.text(label).first);
      await tester.pumpAndSettle();
      await tester.tap(find.text(item).last);
      await tester.pumpAndSettle();
    }
    for (final state in tester.stateList<ScrollableState>(
      find.byType(Scrollable),
    )) {
      if (state.position.axis == Axis.vertical) {
        expect(state.position.maxScrollExtent, 0);
      }
    }
    await tester.enterText(field('From'), '1. 12. 2026');
    await tester.enterText(field('To'), '2026-12-29');
    await tester.enterText(field('Minimum size'), '2 GiB');
    await tester.enterText(field('Maximum size'), '1,5 GB');
    await tester.testTextInput.receiveAction(TextInputAction.done);
    await tester.pumpAndSettle();
    expect(client.queries, isEmpty);
    expect(find.text('The end must be at least the start.'), findsOneWidget);
    await tester.enterText(field('Minimum size'), '500 k');
    await tester.testTextInput.receiveAction(TextInputAction.done);
    await tester.pumpAndSettle();
    expect(
      find.byType(TextField),
      findsNothing,
      reason: client.queries.map((q) => q.toJson()).toString(),
    );
    final result = (await answer)!;
    expect(result.query.hidden, isTrue);
    expect(result.query.subfolders, isFalse);
    expect(result.query.kind, EntryKind.file);
    expect(result.query.extensions, FileGroup.documents.extensions);
    expect(result.query.size, (min: 500000, max: 1500000000));
    expect(formatDay(result.query.modified.min), '2026-12-01');
    expect(formatDay(result.query.modified.max), '2026-12-29');
    final subscription = result.results.listen(null);
    expect(client.results.hasListener, isTrue);
    unawaited(subscription.cancel());
  });

  testWidgets('the phone form scrolls and Escape cancels a late stream', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(360, 640);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final context = await mount(
      tester,
      Live(client),
      language: 'cs',
      scale: 1.3,
    );
    final answer = askSearch(context, query);
    await tester.pumpAndSettle();
    await tester.ensureVisible(field('Největší velikost'));
    await tester.pumpAndSettle();
    await tester.enterText(field('Největší velikost'), '1,5 GiB');
    client.wait = Completer<void>();
    var stopped = false;
    client.results.onCancel = () => stopped = true;
    await tester.testTextInput.receiveAction(TextInputAction.done);
    await tester.pump();
    expect(client.queries.single.size.max, 1610612736);
    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await tester.pumpAndSettle();
    expect(await answer, isNull);
    client.wait!.complete();
    await tester.pumpAndSettle();
    expect(stopped, isTrue);
  });
}
