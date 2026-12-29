import 'package:material_ui/material_ui.dart';

const ink = Colors.black;
const secondaryInk = Color(0xff505050);
const rule = Color(0xffc7c7c7);
const wash = Color(0xffeeeeee);
const scrim = Color(0x24000000);

class FocusOutline extends StatelessWidget {
  const FocusOutline({super.key, required this.child, this.enabled = true});
  final Widget child;
  final bool enabled;

  @override
  Widget build(BuildContext context) => DecoratedBox(
    position: DecorationPosition.foreground,
    decoration: BoxDecoration(
      border: enabled ? Border.all(color: ink, width: 2) : null,
      borderRadius: BorderRadius.circular(4),
    ),
    child: child,
  );
}

Widget _focus(BuildContext context, Set<WidgetState> states, Widget? child) =>
    FocusOutline(enabled: states.contains(WidgetState.focused), child: child!);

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
    foregroundBuilder: _focus,
  );
  final theme = ThemeData(
    fontFamily: fontFamily,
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
    filledButtonTheme: FilledButtonThemeData(style: button),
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
