// ignore: unused_import
import 'package:intl/intl.dart' as intl;

import 'app_localizations.dart';

// ignore_for_file: type=lint

/// The translations for English (`en`).
class AppLocalizationsEn extends AppLocalizations {
  AppLocalizationsEn([String locale = 'en']) : super(locale);

  @override
  String get appTitle => 'EasyFile';

  @override
  String get dialogCancel => 'Cancel';

  @override
  String get dialogChangedHost =>
      'The server key has changed. The connection was stopped. Check the key with the server administrator.';

  @override
  String get dialogClose => 'Close';

  @override
  String get dialogDenied => 'You don’t have permission to do this.';

  @override
  String get dialogDetails => 'Details';

  @override
  String get dialogError => 'Could not finish the operation';

  @override
  String get dialogExists => 'An item with that name already exists.';

  @override
  String get dialogInvalid => 'Check the name and path.';

  @override
  String get dialogLoading => 'Loading…';

  @override
  String get dialogNeedsCode => 'Enter the pairing code.';

  @override
  String get dialogNoSpace => 'There is not enough free space.';

  @override
  String get dialogNoTrash => 'There is no trash here.';

  @override
  String get dialogNotEmpty => 'The folder is not empty.';

  @override
  String get dialogNotFound => 'The item is no longer available.';

  @override
  String get dialogOK => 'OK';

  @override
  String get dialogOffline => 'The other machine is offline.';

  @override
  String get dialogPassword => 'Enter the password.';

  @override
  String get dialogRetry => 'Try again';

  @override
  String get dialogUnauthorized => 'Pair this machine before connecting.';

  @override
  String get dialogUnknownHost =>
      'Check the server fingerprint before connecting.';

  @override
  String get dialogUnsupported => 'This operation is unavailable here.';

  @override
  String get dialogUpdate =>
      'The machines need compatible versions of EasyFile.';

  @override
  String get dialogWrongCode => 'The code is incorrect or has expired.';

  @override
  String get programEditor => 'Choose a text editor';

  @override
  String get programFilter => 'Filter programs';

  @override
  String get programNone => 'No programs found';

  @override
  String get viewerActual => 'Actual size';

  @override
  String get viewerEdit => 'Edit';

  @override
  String get viewerEmpty => 'Empty file';

  @override
  String get viewerFind => 'Find';

  @override
  String get viewerFit => 'Fit to window';

  @override
  String get viewerHex => 'Hexadecimal';

  @override
  String get viewerImageLarge => 'This image is too large to display safely.';

  @override
  String get viewerNext => 'Next file';

  @override
  String get viewerNextMatch => 'Find next';

  @override
  String get viewerNotFound => 'No more matches';

  @override
  String get viewerPageDown => 'Next page';

  @override
  String get viewerPageUp => 'Previous page';

  @override
  String get viewerPrevious => 'Previous file';

  @override
  String get viewerSearching => 'Searching…';

  @override
  String get viewerWrap => 'Wrap lines';
}
