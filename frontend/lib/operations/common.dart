import 'package:material_ui/material_ui.dart';

import '../backend/address.dart';
import '../backend/models.dart';
import '../l10n/app_localizations.dart';
import '../ui/ui.dart';

String errorMessage(BuildContext context, Object error) {
  final t = AppLocalizations.of(context);
  if (error is! BackendError) return t.dialogError;
  return switch (error.code) {
    ErrorCode.invalid => t.dialogInvalid,
    ErrorCode.unauthorized => t.dialogUnauthorized,
    ErrorCode.denied => t.dialogDenied,
    ErrorCode.notFound => t.dialogNotFound,
    ErrorCode.exists => t.dialogExists,
    ErrorCode.changed => t.dialogChanged,
    ErrorCode.notEmpty => t.dialogNotEmpty,
    ErrorCode.mounted => t.dialogMounted,
    ErrorCode.noTrash => t.dialogNoTrash,
    ErrorCode.busy => t.dialogBusy,
    ErrorCode.unfinished => t.dialogUnfinished,
    ErrorCode.uncertain => t.dialogUncertain,
    ErrorCode.tooLarge => t.dialogTooLarge,
    ErrorCode.unsupported => t.dialogUnsupported,
    ErrorCode.noSpace => t.dialogNoSpace,
    ErrorCode.offline => t.dialogOffline,
    ErrorCode.needsCode => t.dialogNeedsCode,
    ErrorCode.wrongCode => t.dialogWrongCode,
    ErrorCode.needsPassword => t.dialogPassword,
    ErrorCode.unknownHost => t.dialogUnknownHost,
    ErrorCode.hostKeyChanged => t.dialogChangedHost,
    ErrorCode.updateNeeded => t.dialogUpdate,
    ErrorCode.internal => t.dialogError,
  };
}

class ErrorDetails extends StatelessWidget {
  const ErrorDetails(this.error, {super.key});
  final Object error;

  @override
  Widget build(BuildContext context) => Text(
    '${AppLocalizations.of(context).dialogDetails}: ${displayName(error.toString())}',
    style: const TextStyle(color: secondaryInk),
  );
}

class ErrorMessage extends StatelessWidget {
  const ErrorMessage(this.error, {super.key, this.reason});
  final Object error;
  final String? reason;

  @override
  Widget build(BuildContext context) => Column(
    crossAxisAlignment: CrossAxisAlignment.start,
    children: [
      Text(
        reason ?? errorMessage(context, error),
        style: const TextStyle(fontWeight: FontWeight.bold),
      ),
      if (error.toString().isNotEmpty) ErrorDetails(error),
    ],
  );
}

Future<void> showProblem(
  BuildContext context,
  Object error, {
  String? reason,
}) => showNotice(
  context,
  AppLocalizations.of(context).dialogError,
  ErrorMessage(error, reason: reason),
);

Future<void> showNotice(BuildContext context, String title, Widget child) =>
    showSheet<void>(
      context,
      (context) => FileDialog(
        title: title,
        actions: [
          FileButton(
            AppLocalizations.of(context).dialogClose,
            () => Navigator.pop(context),
            autofocus: true,
          ),
        ],
        child: child,
      ),
    );

Future<bool> confirmAction(
  BuildContext context,
  String title,
  String prompt,
  String action, {
  bool confirmOnEnter = false,
}) async =>
    await showSheet<bool>(
      context,
      (context) => FileDialog(
        title: title,
        actions: [
          FileButton(
            AppLocalizations.of(context).dialogCancel,
            () => Navigator.pop(context, false),
            autofocus: !confirmOnEnter,
            primary: !confirmOnEnter,
          ),
          FileButton(
            action,
            () => Navigator.pop(context, true),
            autofocus: confirmOnEnter,
            primary: confirmOnEnter,
          ),
        ],
        child: Text(prompt),
      ),
    ) ??
    false;

Future<T?> showSheet<T>(BuildContext context, WidgetBuilder builder) =>
    showFileDialog<T>(
      context,
      (context) =>
          FocusScope(autofocus: true, child: Builder(builder: builder)),
    );

void finishSheet<T>(BuildContext context, [T? result]) {
  final route = ModalRoute.of<T>(context);
  if (route != null && route.isActive) {
    Navigator.removeRoute(context, route, result);
  }
}

Icon checkIcon(bool checked) => Icon(
  checked ? Icons.check_box_outlined : Icons.check_box_outline_blank,
  size: 18,
  applyTextScaling: true,
);

class CheckRow extends StatelessWidget {
  const CheckRow(this.label, this.checked, this.toggle, {super.key});
  final String label;
  final bool checked;
  final VoidCallback toggle;

  @override
  Widget build(BuildContext context) => Semantics(
    checked: checked,
    child: FileRow(
      onPressed: toggle,
      child: Row(
        children: [
          checkIcon(checked),
          const SizedBox(width: 8),
          Expanded(child: Text(label)),
        ],
      ),
    ),
  );
}
