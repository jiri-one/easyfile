import 'package:easyfile/backend/models.dart';
import 'package:easyfile/panels/panel.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';

import '../window/screen.dart';

void main() {
  testWidgets(
    'compare explains why matching folders and search results cannot be used',
    (tester) async {
      final screen = Screen();
      await screen.show(tester);
      await press(tester, LogicalKeyboardKey.keyY, ctrl: true);
      expect(
        find.textContaining('Both panels show the same folder'),
        findsOneWidget,
      );
      await press(tester, LogicalKeyboardKey.escape);
      final first = tester.widget<PanelView>(find.byType(PanelView).first);
      first.tabs.addResults(
        const SearchQuery(Location('/home')),
        const Stream.empty(),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.byTooltip('Compare folders (Ctrl+Y)'));
      await tester.pumpAndSettle();
      expect(
        find.textContaining('Search results cannot be compared'),
        findsOneWidget,
      );
      await press(tester, LogicalKeyboardKey.escape);
      await press(tester, LogicalKeyboardKey.keyW, ctrl: true);
      await press(tester, LogicalKeyboardKey.keyM, alt: true);
      expect(find.text('Compare folders'), findsOneWidget);
      await press(tester, LogicalKeyboardKey.escape);
    },
  );
}
