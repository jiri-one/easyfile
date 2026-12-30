import 'package:material_ui/material_ui.dart';

const ink = Colors.black;
const secondaryInk = Color(0xff505050);
const rule = Color(0xffc7c7c7);
const wash = Color(0xffeeeeee);
const scrim = Color(0x24000000);

class FocusOutline extends StatelessWidget {
  const FocusOutline({
    super.key,
    required this.child,
    this.enabled = true,
    this.color = ink,
  });
  final Widget child;
  final bool enabled;
  final Color color;

  @override
  Widget build(BuildContext context) => CustomPaint(
    foregroundPainter: enabled ? _Outline(color) : null,
    child: child,
  );
}

class _Outline extends CustomPainter {
  const _Outline(this.color);
  final Color color;

  @override
  void paint(Canvas canvas, Size size) => canvas.drawRRect(
    RRect.fromRectAndRadius(
      (Offset.zero & size).deflate(3),
      const Radius.circular(3),
    ),
    Paint()
      ..color = color
      ..style = PaintingStyle.stroke
      ..strokeWidth = 2,
  );

  @override
  bool shouldRepaint(_Outline old) => color != old.color;
}

ButtonLayerBuilder _focus(Color color) =>
    (context, states, child) => FocusOutline(
      enabled: states.contains(WidgetState.focused),
      color: color,
      child: child!,
    );

ThemeData fileTheme({
  bool phone = false,
  String? fontFamily = 'Liberation Sans',
}) {
  final extent = phone ? 48.0 : 36.0;
  final button = ButtonStyle(
    animationDuration: Duration.zero,
    shape: WidgetStatePropertyAll(
      RoundedRectangleBorder(borderRadius: BorderRadius.circular(4)),
    ),
    minimumSize: WidgetStatePropertyAll(Size.square(extent)),
    tapTargetSize: MaterialTapTargetSize.shrinkWrap,
    backgroundBuilder: _focus(ink),
  );
  final theme = ThemeData(
    fontFamily: fontFamily,
    visualDensity: VisualDensity.standard,
    colorScheme: const ColorScheme.light(
      primary: ink,
      onPrimary: Colors.white,
      secondary: ink,
      surface: Colors.white,
      onSurface: ink,
      onSurfaceVariant: secondaryInk,
      surfaceContainerHighest: wash,
      surfaceTint: Colors.transparent,
      outline: secondaryInk,
      outlineVariant: rule,
      error: ink,
    ),
    scaffoldBackgroundColor: Colors.white,
    splashFactory: NoSplash.splashFactory,
    highlightColor: Colors.transparent,
    hoverColor: wash,
    dividerColor: rule,
    iconTheme: const IconThemeData(color: ink),
    scrollbarTheme: const ScrollbarThemeData(
      thumbVisibility: WidgetStatePropertyAll(true),
      thumbColor: WidgetStatePropertyAll(secondaryInk),
    ),
    pageTransitionsTheme: PageTransitionsTheme(
      builders: {
        for (final platform in TargetPlatform.values)
          platform: const _Instant(),
      },
    ),
    inputDecorationTheme: const InputDecorationTheme(
      border: OutlineInputBorder(),
      isDense: true,
      contentPadding: EdgeInsets.symmetric(horizontal: 10, vertical: 10),
      focusedBorder: OutlineInputBorder(
        borderSide: BorderSide(color: ink, width: 2),
      ),
    ),
    iconButtonTheme: IconButtonThemeData(
      style: button.copyWith(
        padding: const WidgetStatePropertyAll(EdgeInsets.all(4)),
      ),
    ),
    textButtonTheme: TextButtonThemeData(style: button),
    outlinedButtonTheme: OutlinedButtonThemeData(style: button),
    filledButtonTheme: FilledButtonThemeData(
      style: button.copyWith(backgroundBuilder: _focus(Colors.white)),
    ),
    menuButtonTheme: MenuButtonThemeData(style: button),
  );
  final text = theme.textTheme;
  return theme.copyWith(
    textTheme: text.copyWith(
      bodyMedium: text.bodyMedium!.copyWith(
        fontSize: 14,
        height: 1.16,
        letterSpacing: 0,
      ),
      bodyLarge: text.bodyLarge!.copyWith(
        fontSize: 15,
        height: 1.2,
        letterSpacing: 0,
      ),
      labelLarge: text.labelLarge!.copyWith(
        fontSize: 14,
        height: 1.16,
        letterSpacing: 0,
      ),
      titleLarge: text.titleLarge!.copyWith(
        fontSize: 18,
        fontWeight: FontWeight.bold,
      ),
    ),
  );
}

class _Instant extends PageTransitionsBuilder {
  const _Instant();

  @override
  Duration get transitionDuration => Duration.zero;
  @override
  Duration get reverseTransitionDuration => Duration.zero;
  @override
  Widget buildTransitions<T>(
    PageRoute<T> route,
    BuildContext context,
    Animation<double> animation,
    Animation<double> secondaryAnimation,
    Widget child,
  ) => child;
}
