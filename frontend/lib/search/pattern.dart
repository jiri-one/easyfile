import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../backend/models.dart';
import '../l10n/app_localizations.dart';
import '../ui/ui.dart';

class PatternController extends TextEditingController {
  PatternController(TextMatch initial)
    : regexp = initial.regexp,
      matchCase = initial.matchCase,
      words = initial.words,
      super(text: initial.pattern);

  bool regexp;
  bool matchCase;
  bool words;
  final focus = FocusNode();

  TextMatch get match =>
      TextMatch(text, regexp: regexp, matchCase: matchCase, words: words);

  @override
  void dispose() {
    focus.dispose();
    super.dispose();
  }
}

class PatternField extends StatefulWidget {
  const PatternField(
    this.controller, {
    super.key,
    required this.submit,
    this.contents = false,
    this.error,
  });

  final PatternController controller;
  final VoidCallback submit;
  final bool contents;
  final String? error;

  @override
  State<PatternField> createState() => _PatternFieldState();
}

class _PatternFieldState extends State<PatternField> {
  @override
  Widget build(BuildContext context) {
    final t = AppLocalizations.of(context);
    final field = widget.controller;
    final contents = widget.contents;

    void toggle(VoidCallback change) {
      setState(change);
      field.focus.requestFocus();
    }

    void regexp() => toggle(() => field.regexp = !field.regexp);
    void matchCase() => toggle(() => field.matchCase = !field.matchCase);
    void words() => toggle(() => field.words = !field.words);

    final buttons = Row(
      mainAxisSize: MainAxisSize.min,
      spacing: 4,
      children: [
        _Switch('.*', withKeys(t.searchRegexp, 'Alt+R'), field.regexp, regexp),
        _Switch(
          'Aa',
          withKeys(t.searchCase, 'Alt+C'),
          field.matchCase,
          matchCase,
        ),
        if (contents)
          _Switch('W', withKeys(t.searchWords, 'Alt+W'), field.words, words),
      ],
    );
    final input = TextField(
      controller: field,
      focusNode: field.focus,
      autofocus: !contents,
      autocorrect: false,
      enableSuggestions: false,
      onSubmitted: (_) => widget.submit(),
      decoration: InputDecoration(
        labelText: contents ? t.opText : t.panelPattern,
        hintText: contents || field.regexp ? null : t.searchPatternHint,
        hintMaxLines: 1,
        errorText: widget.error,
        errorMaxLines: 3,
      ),
    );
    return CallbackShortcuts(
      bindings: {
        const SingleActivator(LogicalKeyboardKey.keyR, alt: true): regexp,
        const SingleActivator(LogicalKeyboardKey.keyC, alt: true): matchCase,
        if (contents)
          const SingleActivator(LogicalKeyboardKey.keyW, alt: true): words,
      },
      child: LayoutBuilder(
        builder: (context, size) {
          if (size.maxWidth < 440) {
            return Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              spacing: 4,
              children: [
                input,
                Align(alignment: Alignment.centerRight, child: buttons),
              ],
            );
          }
          return Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            spacing: 8,
            children: [
              Expanded(child: input),
              buttons,
            ],
          );
        },
      ),
    );
  }
}

class _Switch extends StatelessWidget {
  const _Switch(this.label, this.hint, this.selected, this.toggle);
  final String label;
  final String hint;
  final bool selected;
  final VoidCallback toggle;

  @override
  Widget build(BuildContext context) => Tooltip(
    message: hint,
    child: Semantics(
      toggled: selected,
      child: OutlinedButton(
        onPressed: toggle,
        style: OutlinedButton.styleFrom(
          minimumSize: Size.square(isPhone(context) ? 48 : 40),
          padding: const EdgeInsets.symmetric(horizontal: 8),
          foregroundColor: selected ? Colors.white : ink,
          backgroundColor: selected ? ink : Colors.white,
          side: BorderSide(
            color: selected ? ink : secondaryInk,
            width: selected ? 2 : 1,
          ),
        ),
        child: Text(label),
      ),
    ),
  );
}
