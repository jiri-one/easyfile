import 'package:material_ui/material_ui.dart';

class ComparisonPath extends StatelessWidget {
  const ComparisonPath(this.path, {super.key});
  final String path;

  @override
  Widget build(BuildContext context) => LayoutBuilder(
    builder: (context, constraints) {
      final painter = TextPainter(
        text: TextSpan(text: path, style: DefaultTextStyle.of(context).style),
        textScaler: MediaQuery.textScalerOf(context),
        textDirection: TextDirection.ltr,
        maxLines: 1,
      )..layout();
      final width = constraints.maxWidth;
      var label = path;
      if (painter.width > width) {
        final space = (width - painter.height).clamp(0.0, width);
        int at(double x) => painter.getPositionForOffset(Offset(x, 0)).offset;
        final first = at(space * .32);
        final last = at(painter.width - space * .68);
        label = '${path.substring(0, first)}…${path.substring(last)}';
      }
      painter.dispose();
      final text = Align(
        alignment: Alignment.centerLeft,
        child: FittedBox(
          fit: BoxFit.scaleDown,
          child: Text(label, maxLines: 1, semanticsLabel: path),
        ),
      );
      return label == path
          ? text
          : Tooltip(
              message: path,
              triggerMode: TooltipTriggerMode.manual,
              child: text,
            );
    },
  );
}
