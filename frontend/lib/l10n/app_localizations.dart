import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter/widgets.dart';
import 'package:material_ui/material_ui.dart' show GlobalMaterialLocalizations;
import 'package:intl/intl.dart' as intl;

import 'app_localizations_cs.dart';
import 'app_localizations_en.dart';

// ignore_for_file: type=lint

/// Callers can lookup localized strings with an instance of AppLocalizations
/// returned by `AppLocalizations.of(context)`.
///
/// Applications need to include `AppLocalizations.delegate()` in their app's
/// `localizationDelegates` list, and the locales they support in the app's
/// `supportedLocales` list. For example:
///
/// ```dart
/// import 'l10n/app_localizations.dart';
///
/// return MaterialApp(
///   localizationsDelegates: AppLocalizations.localizationsDelegates,
///   supportedLocales: AppLocalizations.supportedLocales,
///   home: MyApplicationHome(),
/// );
/// ```
///
/// ## Update pubspec.yaml
///
/// Please make sure to update your pubspec.yaml to include the following
/// packages:
///
/// ```yaml
/// dependencies:
///   # Internationalization support.
///   flutter_localizations:
///     sdk: flutter
///   intl: any # Use the pinned version from flutter_localizations
///
///   # Rest of dependencies
/// ```
///
/// ## iOS Applications
///
/// iOS applications define key application metadata, including supported
/// locales, in an Info.plist file that is built into the application bundle.
/// To configure the locales supported by your app, you’ll need to edit this
/// file.
///
/// First, open your project’s ios/Runner.xcworkspace Xcode workspace file.
/// Then, in the Project Navigator, open the Info.plist file under the Runner
/// project’s Runner folder.
///
/// Next, select the Information Property List item, select Add Item from the
/// Editor menu, then select Localizations from the pop-up menu.
///
/// Select and expand the newly-created Localizations item then, for each
/// locale your application supports, add a new item and select the locale
/// you wish to add from the pop-up menu in the Value field. This list should
/// be consistent with the languages listed in the AppLocalizations.supportedLocales
/// property.
abstract class AppLocalizations {
  AppLocalizations(String locale)
    : localeName = intl.Intl.canonicalizedLocale(locale.toString());

  final String localeName;

  static AppLocalizations of(BuildContext context) {
    return Localizations.of<AppLocalizations>(context, AppLocalizations)!;
  }

  static const LocalizationsDelegate<AppLocalizations> delegate =
      _AppLocalizationsDelegate();

  /// A list of this localizations delegate along with the default localizations
  /// delegates.
  ///
  /// Returns a list of localizations delegates containing this delegate along with
  /// GlobalMaterialLocalizations.delegates.
  ///
  /// Additional delegates can be added by appending to this list in
  /// MaterialApp. This list does not have to be used at all if a custom list
  /// of delegates is preferred or required.
  static const List<LocalizationsDelegate<dynamic>> localizationsDelegates =
      <LocalizationsDelegate<dynamic>>[
        delegate,
        ...GlobalMaterialLocalizations.delegates,
      ];

  /// A list of this localizations delegate's supported locales.
  static const List<Locale> supportedLocales = <Locale>[
    Locale('cs'),
    Locale('en'),
  ];

  /// No description provided for @appTitle.
  ///
  /// In en, this message translates to:
  /// **'EasyFile'**
  String get appTitle;

  /// No description provided for @dialogCancel.
  ///
  /// In en, this message translates to:
  /// **'Cancel'**
  String get dialogCancel;

  /// No description provided for @dialogChangedHost.
  ///
  /// In en, this message translates to:
  /// **'The server key has changed. The connection was stopped. Check the key with the server administrator.'**
  String get dialogChangedHost;

  /// No description provided for @dialogClose.
  ///
  /// In en, this message translates to:
  /// **'Close'**
  String get dialogClose;

  /// No description provided for @dialogDenied.
  ///
  /// In en, this message translates to:
  /// **'You don’t have permission to do this.'**
  String get dialogDenied;

  /// No description provided for @dialogDetails.
  ///
  /// In en, this message translates to:
  /// **'Details'**
  String get dialogDetails;

  /// No description provided for @dialogError.
  ///
  /// In en, this message translates to:
  /// **'Could not finish the operation'**
  String get dialogError;

  /// No description provided for @dialogExists.
  ///
  /// In en, this message translates to:
  /// **'An item with that name already exists.'**
  String get dialogExists;

  /// No description provided for @dialogInvalid.
  ///
  /// In en, this message translates to:
  /// **'Check the name and path.'**
  String get dialogInvalid;

  /// No description provided for @dialogLoading.
  ///
  /// In en, this message translates to:
  /// **'Loading…'**
  String get dialogLoading;

  /// No description provided for @dialogNeedsCode.
  ///
  /// In en, this message translates to:
  /// **'Enter the pairing code.'**
  String get dialogNeedsCode;

  /// No description provided for @dialogNoSpace.
  ///
  /// In en, this message translates to:
  /// **'There is not enough free space.'**
  String get dialogNoSpace;

  /// No description provided for @dialogNoTrash.
  ///
  /// In en, this message translates to:
  /// **'There is no trash here.'**
  String get dialogNoTrash;

  /// No description provided for @dialogNotEmpty.
  ///
  /// In en, this message translates to:
  /// **'The folder is not empty.'**
  String get dialogNotEmpty;

  /// No description provided for @dialogNotFound.
  ///
  /// In en, this message translates to:
  /// **'The item is no longer available.'**
  String get dialogNotFound;

  /// No description provided for @dialogOK.
  ///
  /// In en, this message translates to:
  /// **'OK'**
  String get dialogOK;

  /// No description provided for @dialogOffline.
  ///
  /// In en, this message translates to:
  /// **'The other machine is offline.'**
  String get dialogOffline;

  /// No description provided for @dialogPassword.
  ///
  /// In en, this message translates to:
  /// **'Enter the password.'**
  String get dialogPassword;

  /// No description provided for @dialogRetry.
  ///
  /// In en, this message translates to:
  /// **'Try again'**
  String get dialogRetry;

  /// No description provided for @dialogUnauthorized.
  ///
  /// In en, this message translates to:
  /// **'Pair this machine before connecting.'**
  String get dialogUnauthorized;

  /// No description provided for @dialogUnknownHost.
  ///
  /// In en, this message translates to:
  /// **'Check the server fingerprint before connecting.'**
  String get dialogUnknownHost;

  /// No description provided for @dialogUnsupported.
  ///
  /// In en, this message translates to:
  /// **'This operation is unavailable here.'**
  String get dialogUnsupported;

  /// No description provided for @dialogUpdate.
  ///
  /// In en, this message translates to:
  /// **'The machines need compatible versions of EasyFile.'**
  String get dialogUpdate;

  /// No description provided for @dialogWrongCode.
  ///
  /// In en, this message translates to:
  /// **'The code is incorrect or has expired.'**
  String get dialogWrongCode;

  /// No description provided for @programEditor.
  ///
  /// In en, this message translates to:
  /// **'Choose a text editor'**
  String get programEditor;

  /// No description provided for @programFilter.
  ///
  /// In en, this message translates to:
  /// **'Filter programs'**
  String get programFilter;

  /// No description provided for @programNone.
  ///
  /// In en, this message translates to:
  /// **'No programs found'**
  String get programNone;

  /// No description provided for @viewerActual.
  ///
  /// In en, this message translates to:
  /// **'Actual size'**
  String get viewerActual;

  /// No description provided for @viewerEdit.
  ///
  /// In en, this message translates to:
  /// **'Edit'**
  String get viewerEdit;

  /// No description provided for @viewerEmpty.
  ///
  /// In en, this message translates to:
  /// **'Empty file'**
  String get viewerEmpty;

  /// No description provided for @viewerFind.
  ///
  /// In en, this message translates to:
  /// **'Find'**
  String get viewerFind;

  /// No description provided for @viewerFit.
  ///
  /// In en, this message translates to:
  /// **'Fit to window'**
  String get viewerFit;

  /// No description provided for @viewerHex.
  ///
  /// In en, this message translates to:
  /// **'Hexadecimal'**
  String get viewerHex;

  /// No description provided for @viewerImageLarge.
  ///
  /// In en, this message translates to:
  /// **'This image is too large to display safely.'**
  String get viewerImageLarge;

  /// No description provided for @viewerNext.
  ///
  /// In en, this message translates to:
  /// **'Next file'**
  String get viewerNext;

  /// No description provided for @viewerNextMatch.
  ///
  /// In en, this message translates to:
  /// **'Find next'**
  String get viewerNextMatch;

  /// No description provided for @viewerNotFound.
  ///
  /// In en, this message translates to:
  /// **'No more matches'**
  String get viewerNotFound;

  /// No description provided for @viewerPageDown.
  ///
  /// In en, this message translates to:
  /// **'Next page'**
  String get viewerPageDown;

  /// No description provided for @viewerPageUp.
  ///
  /// In en, this message translates to:
  /// **'Previous page'**
  String get viewerPageUp;

  /// No description provided for @viewerPrevious.
  ///
  /// In en, this message translates to:
  /// **'Previous file'**
  String get viewerPrevious;

  /// No description provided for @viewerSearching.
  ///
  /// In en, this message translates to:
  /// **'Searching…'**
  String get viewerSearching;

  /// No description provided for @viewerWrap.
  ///
  /// In en, this message translates to:
  /// **'Wrap lines'**
  String get viewerWrap;
}

class _AppLocalizationsDelegate
    extends LocalizationsDelegate<AppLocalizations> {
  const _AppLocalizationsDelegate();

  @override
  Future<AppLocalizations> load(Locale locale) {
    return SynchronousFuture<AppLocalizations>(lookupAppLocalizations(locale));
  }

  @override
  bool isSupported(Locale locale) =>
      <String>['cs', 'en'].contains(locale.languageCode);

  @override
  bool shouldReload(_AppLocalizationsDelegate old) => false;
}

AppLocalizations lookupAppLocalizations(Locale locale) {
  // Lookup logic when only language code is specified.
  switch (locale.languageCode) {
    case 'cs':
      return AppLocalizationsCs();
    case 'en':
      return AppLocalizationsEn();
  }

  throw FlutterError(
    'AppLocalizations.delegate failed to load unsupported locale "$locale". This is likely '
    'an issue with the localizations generation tool. Please file an issue '
    'on GitHub with a reproducible sample app and the gen-l10n configuration '
    'that was used.',
  );
}
