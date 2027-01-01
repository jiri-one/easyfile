import 'dart:async';
import 'dart:io';
import 'dart:math' as math;

import 'package:flutter/rendering.dart';
import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import 'dark_look.dart';
import 'theme.dart';

export 'formats.dart';
export 'theme.dart';

bool isPhone(BuildContext context) => MediaQuery.sizeOf(context).width < 600;

/// A focused field would cover half of the screen with a keyboard.
bool usesTouch(BuildContext context) => Platform.isAndroid || isPhone(context);

class FileInput extends StatefulWidget {
  const FileInput({super.key, required this.child});
  final Widget child;

  @override
  State<FileInput> createState() => _FileInputState();
}

class _FileInputState extends State<FileInput> {
  @override
  void initState() {
    super.initState();
    FocusManager.instance.addEarlyKeyEventHandler(_key);
  }

  @override
  void dispose() {
    FocusManager.instance.removeEarlyKeyEventHandler(_key);
    super.dispose();
  }

  KeyEventResult _key(KeyEvent event) {
    if (event is! KeyRepeatEvent) return KeyEventResult.ignored;
    final key = event.logicalKey;
    if (key == LogicalKeyboardKey.enter ||
        key == LogicalKeyboardKey.numpadEnter ||
        key == LogicalKeyboardKey.escape) {
      return KeyEventResult.handled;
    }
    if (key == LogicalKeyboardKey.space) {
      final focus = FocusManager.instance.primaryFocus?.context;
      if (focus != null && Actions.maybeFind<ActivateIntent>(focus) != null) {
        return KeyEventResult.handled;
      }
    }
    return KeyEventResult.ignored;
  }

  @override
  Widget build(BuildContext context) => ScrollConfiguration(
    behavior: ScrollConfiguration.of(context).copyWith(overscroll: false),
    child: widget.child,
  );
}

/// Scrolls to an error in a long form. The form keeps this widget until the
/// next attempt, whose new one scrolls again even when it says the same.
class Revealed extends StatefulWidget {
  // Two attempts must not share one constant.
  // ignore: prefer_const_constructors_in_immutables
  Revealed(this.child, {super.key});
  final Widget child;
  @override
  State<Revealed> createState() => _RevealedState();
}

class _RevealedState extends State<Revealed> {
  @override
  void initState() {
    super.initState();
    _scroll();
  }

  @override
  void didUpdateWidget(Revealed oldWidget) {
    super.didUpdateWidget(oldWidget);
    _scroll();
  }

  void _scroll() => WidgetsBinding.instance.addPostFrameCallback((_) {
    if (mounted) Scrollable.ensureVisible(context);
  });

  @override
  Widget build(BuildContext context) => widget.child;
}

/// Scrolls just enough to see the row. One taller than the list shows its top.
void showRow(ScrollController scroll, double extent, int row) {
  if (!scroll.hasClients) return;
  final view = scroll.position;
  final top = row * extent;
  final bottom = math.min(top, top + extent - view.viewportDimension);
  final offset = view.pixels
      .clamp(bottom, top)
      .clamp(0.0, view.maxScrollExtent);
  if (offset != view.pixels) scroll.jumpTo(offset);
}

/// Turns a page from the rows in full view, because a scroll may have left the cursor behind, and
/// returns the new row of the cursor.
int turnPage(ScrollController scroll, double extent, int cursor, bool down) {
  if (!scroll.hasClients) return cursor;
  final view = scroll.position;
  const rounding = 0.001;
  final start = view.pixels / extent;
  final page = math.max(1.0, view.viewportDimension / extent) + rounding;
  final first = (start - rounding).ceil();
  final next = (start + page).floor();
  final top = down ? next : first - page.floor();
  scroll.jumpTo((top * extent).clamp(0, view.maxScrollExtent));
  return cursor >= first && cursor < next ? cursor + top - first : top;
}

/// What is wrong with a field, for the `error` of its decoration.
Widget fieldError(BuildContext context, String message) =>
    Revealed(Text(message, style: Theme.of(context).textTheme.bodySmall));

String withKeys(String label, String keys) =>
    keys.isEmpty ? label : '$label ($keys)';

double boldWidth(BuildContext context, String text) => TextPainter.computeWidth(
  text: TextSpan(
    text: text,
    style: Theme.of(context).textTheme.bodyMedium!
        .copyWith(fontWeight: FontWeight.bold),
  ),
  textScaler: MediaQuery.textScalerOf(context),
  textDirection: Directionality.of(context),
).ceilToDouble();

Widget markedValue(String value, bool larger) => Text(
  larger ? '▲ $value' : value,
  style: larger ? const TextStyle(fontWeight: FontWeight.bold) : null,
);

class WholeText extends StatefulWidget {
  const WholeText(this.text, {super.key, required this.child});
  final String text;
  final Widget child;

  @override
  State<WholeText> createState() => _WholeTextState();
}

class _WholeTextState extends State<WholeText> {
  Timer? _rest;
  bool _shown = false;

  bool _cut() {
    var cut = false;
    void visit(RenderObject child) {
      cut = cut || child is RenderParagraph && child.didExceedMaxLines;
      if (!cut) child.visitChildren(visit);
    }

    visit(context.findRenderObject()!);
    return cut;
  }

  void _wait(PointerHoverEvent _) {
    if (_shown) return;
    _hide();
    HardwareKeyboard.instance.addHandler(_key);
    _rest = Timer(const Duration(milliseconds: 500), () {
      if (_cut()) setState(() => _shown = true);
    });
  }

  void _hide([PointerEvent? _]) {
    _rest?.cancel();
    HardwareKeyboard.instance.removeHandler(_key);
    if (_shown) setState(() => _shown = false);
  }

  bool _key(KeyEvent event) {
    // An open tooltip would keep Escape for itself.
    RawTooltip.dismissAllToolTips();
    _hide();
    return false;
  }

  @override
  void dispose() {
    _rest?.cancel();
    HardwareKeyboard.instance.removeHandler(_key);
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => Listener(
    onPointerDown: _hide,
    onPointerSignal: _hide,
    child: MouseRegion(
      // Rows that move under a resting mouse cause onEnter, but not onHover.
      onHover: _wait,
      onExit: _hide,
      child: _shown
          ? RawTooltip(
              semanticsTooltip: null,
              triggerMode: TooltipTriggerMode.manual,
              animationStyle: AnimationStyle.noAnimation,
              ignorePointer: true,
              positionDelegate: (place) => positionDependentBox(
                size: place.overlaySize,
                childSize: place.tooltipSize,
                target: place.target,
                verticalOffset: place.targetSize.height / 2,
                preferBelow: true,
              ),
              // A wider column may show the whole name by now.
              tooltipBuilder: (_, _) => _cut()
                  ? ExcludeSemantics(
                      child: Container(
                        padding: const EdgeInsets.symmetric(
                          horizontal: 8,
                          vertical: 5,
                        ),
                        decoration: BoxDecoration(
                          color: ink,
                          border: Border.all(color: Colors.white),
                        ),
                        child: Text(
                          widget.text,
                          style: const TextStyle(color: Colors.white),
                        ),
                      ),
                    )
                  : const SizedBox.shrink(),
              child: widget.child,
            )
          : widget.child,
    ),
  );
}

class ToolButton extends StatelessWidget {
  const ToolButton(this.icon, this.tooltip, this.onPressed, {super.key});
  final IconData icon;
  final String tooltip;
  final VoidCallback? onPressed;

  @override
  Widget build(BuildContext context) =>
      IconButton(icon: Icon(icon), tooltip: tooltip, onPressed: onPressed);
}

class FileButton extends StatelessWidget {
  const FileButton(
    this.label,
    this.onPressed, {
    super.key,
    this.autofocus = false,
    this.primary = false,
    this.focusNode,
  });
  final String label;
  final VoidCallback? onPressed;
  final bool autofocus;
  final bool primary;
  final FocusNode? focusNode;

  @override
  Widget build(BuildContext context) => primary
      ? FilledButton(
          onPressed: onPressed,
          autofocus: autofocus,
          focusNode: focusNode,
          child: Text(label),
        )
      : OutlinedButton(
          onPressed: onPressed,
          autofocus: autofocus,
          focusNode: focusNode,
          child: Text(label),
        );
}

class FileField extends StatelessWidget {
  const FileField(
    this.label, {
    super.key,
    required this.controller,
    this.focusNode,
    this.autofocus = false,
    this.obscureText = false,
    this.suffixIcon,
    this.onChanged,
    this.onSubmitted,
    this.error,
  });
  final String label;
  final TextEditingController controller;
  final FocusNode? focusNode;
  final bool autofocus;
  final bool obscureText;
  final Widget? suffixIcon;
  final ValueChanged<String>? onChanged;
  final ValueChanged<String>? onSubmitted;
  final Widget? error;

  @override
  Widget build(BuildContext context) => TextField(
    controller: controller,
    focusNode: focusNode,
    autofocus: autofocus,
    obscureText: obscureText,
    onChanged: onChanged,
    onSubmitted: onSubmitted,
    // By default the field would lose the focus, and the keyboard its use.
    onEditingComplete: () {},
    autocorrect: false,
    enableSuggestions: false,
    decoration: InputDecoration(
      labelText: label,
      error: error,
      suffixIcon: suffixIcon,
    ),
  );
}

class FileRow extends StatelessWidget {
  const FileRow({
    super.key,
    required this.child,
    required this.onPressed,
    this.selected = false,
    this.current = false,
    this.autofocus = false,
    this.focusNode,
  });
  final Widget child;
  final VoidCallback? onPressed;
  final bool selected;

  /// The row that the keyboard acts on while the focus stays elsewhere.
  final bool current;
  final bool autofocus;
  final FocusNode? focusNode;

  @override
  Widget build(BuildContext context) => Semantics(
    selected: selected || current,
    child: TextButton(
      onPressed: onPressed,
      autofocus: autofocus,
      focusNode: focusNode,
      style: TextButton.styleFrom(
        alignment: AlignmentDirectional.centerStart,
        minimumSize: Size(double.infinity, isPhone(context) ? 48 : 36),
        shape: const RoundedRectangleBorder(),
        backgroundColor: selected || current ? wash : Colors.white,
        backgroundBuilder: current
            ? (_, _, child) => FocusOutline(child: child!)
            : null,
        padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 6),
      ),
      child: child,
    ),
  );
}

class FileHeader extends StatelessWidget {
  const FileHeader(this.title, {super.key, this.actions = const []});
  final String title;
  final List<Widget> actions;

  @override
  Widget build(BuildContext context) => ColoredBox(
    color: wash,
    child: Padding(
      padding: const EdgeInsets.only(left: 12),
      child: Row(
        children: [
          Expanded(
            child: Text(
              title,
              style: Theme.of(context).textTheme.titleLarge,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
            ),
          ),
          ...actions,
          ToolButton(
            Icons.close,
            withKeys(
              MaterialLocalizations.of(context).closeButtonTooltip,
              'Esc',
            ),
            () => Navigator.maybePop(context),
          ),
        ],
      ),
    ),
  );
}

class FilePage extends StatelessWidget {
  const FilePage({
    super.key,
    required this.title,
    required this.child,
    this.actions = const [],
  });
  final String title;
  final Widget child;
  final List<Widget> actions;

  @override
  Widget build(BuildContext context) => Scaffold(
    body: SafeArea(
      child: Column(
        children: [
          FileHeader(title, actions: actions),
          Expanded(child: child),
        ],
      ),
    ),
  );
}

Future<T?> showFileDialog<T>(BuildContext context, WidgetBuilder builder) =>
    showGeneralDialog<T>(
      context: context,
      barrierDismissible: true,
      barrierLabel: MaterialLocalizations.of(context).modalBarrierDismissLabel,
      barrierColor: keepColor(context, scrim),
      transitionDuration: Duration.zero,
      pageBuilder: (context, _, _) => CallbackShortcuts(
        bindings: {
          const SingleActivator(LogicalKeyboardKey.escape): () =>
              Navigator.maybePop(context),
        },
        child: Focus(autofocus: true, child: Builder(builder: builder)),
      ),
    );

class FileDialog extends StatelessWidget {
  const FileDialog({
    super.key,
    required this.title,
    required this.child,
    this.actions = const [],
    this.width = 620,
    this.scrollable = true,
  });
  final String title;
  final Widget child;
  final List<Widget> actions;
  final double width;
  final bool scrollable;

  @override
  Widget build(BuildContext context) {
    final phone = isPhone(context);
    return SafeArea(
      child: Padding(
        padding:
            MediaQuery.viewInsetsOf(context) + EdgeInsets.all(phone ? 0 : 16),
        child: Center(
          child: ConstrainedBox(
            constraints: BoxConstraints(
              maxWidth: phone ? double.infinity : width,
            ),
            child: Material(
              color: Colors.white,
              shape: const RoundedRectangleBorder(side: BorderSide(width: 1.5)),
              child: Column(
                mainAxisSize: phone ? MainAxisSize.max : MainAxisSize.min,
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  FileHeader(title),
                  Flexible(
                    fit: phone ? FlexFit.tight : FlexFit.loose,
                    child: Padding(
                      padding: const EdgeInsets.all(12),
                      child: scrollable
                          ? SingleChildScrollView(primary: true, child: child)
                          : child,
                    ),
                  ),
                  if (actions.isNotEmpty)
                    Padding(
                      padding: const EdgeInsets.fromLTRB(12, 0, 12, 12),
                      child: Wrap(
                        alignment: WrapAlignment.end,
                        spacing: 8,
                        runSpacing: 8,
                        children: actions,
                      ),
                    ),
                ],
              ),
            ),
          ),
        ),
      ),
    );
  }
}
