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

  /// No description provided for @cmdAccess.
  ///
  /// In en, this message translates to:
  /// **'Access from other machines'**
  String get cmdAccess;

  /// No description provided for @cmdAddPattern.
  ///
  /// In en, this message translates to:
  /// **'Select by pattern'**
  String get cmdAddPattern;

  /// No description provided for @cmdAll.
  ///
  /// In en, this message translates to:
  /// **'Select all'**
  String get cmdAll;

  /// No description provided for @cmdBack.
  ///
  /// In en, this message translates to:
  /// **'Back'**
  String get cmdBack;

  /// No description provided for @cmdBin.
  ///
  /// In en, this message translates to:
  /// **'Trash'**
  String get cmdBin;

  /// No description provided for @cmdBookmark.
  ///
  /// In en, this message translates to:
  /// **'Toggle bookmark'**
  String get cmdBookmark;

  /// No description provided for @cmdBookmarks.
  ///
  /// In en, this message translates to:
  /// **'Bookmarks'**
  String get cmdBookmarks;

  /// No description provided for @cmdCancel.
  ///
  /// In en, this message translates to:
  /// **'Cancel'**
  String get cmdCancel;

  /// No description provided for @cmdClipboard.
  ///
  /// In en, this message translates to:
  /// **'Copy to clipboard'**
  String get cmdClipboard;

  /// No description provided for @cmdCloseTab.
  ///
  /// In en, this message translates to:
  /// **'Close tab'**
  String get cmdCloseTab;

  /// No description provided for @cmdCommandLine.
  ///
  /// In en, this message translates to:
  /// **'Command line'**
  String get cmdCommandLine;

  /// No description provided for @cmdCompare.
  ///
  /// In en, this message translates to:
  /// **'Compare folders'**
  String get cmdCompare;

  /// No description provided for @cmdConnections.
  ///
  /// In en, this message translates to:
  /// **'Connections'**
  String get cmdConnections;

  /// No description provided for @cmdCopy.
  ///
  /// In en, this message translates to:
  /// **'Copy'**
  String get cmdCopy;

  /// No description provided for @cmdCopyLocation.
  ///
  /// In en, this message translates to:
  /// **'Copy location'**
  String get cmdCopyLocation;

  /// No description provided for @cmdCut.
  ///
  /// In en, this message translates to:
  /// **'Cut'**
  String get cmdCut;

  /// No description provided for @cmdDelete.
  ///
  /// In en, this message translates to:
  /// **'Delete'**
  String get cmdDelete;

  /// No description provided for @cmdDown.
  ///
  /// In en, this message translates to:
  /// **'Move down'**
  String get cmdDown;

  /// No description provided for @cmdEdit.
  ///
  /// In en, this message translates to:
  /// **'Edit'**
  String get cmdEdit;

  /// No description provided for @cmdEditPath.
  ///
  /// In en, this message translates to:
  /// **'Edit path'**
  String get cmdEditPath;

  /// No description provided for @cmdFileMenu.
  ///
  /// In en, this message translates to:
  /// **'File menu'**
  String get cmdFileMenu;

  /// No description provided for @cmdFirst.
  ///
  /// In en, this message translates to:
  /// **'First entry'**
  String get cmdFirst;

  /// No description provided for @cmdForward.
  ///
  /// In en, this message translates to:
  /// **'Forward'**
  String get cmdForward;

  /// No description provided for @cmdFunctions.
  ///
  /// In en, this message translates to:
  /// **'Show function keys'**
  String get cmdFunctions;

  /// No description provided for @cmdHidden.
  ///
  /// In en, this message translates to:
  /// **'Hidden files'**
  String get cmdHidden;

  /// No description provided for @cmdHistory.
  ///
  /// In en, this message translates to:
  /// **'History'**
  String get cmdHistory;

  /// No description provided for @cmdHome.
  ///
  /// In en, this message translates to:
  /// **'Home folder'**
  String get cmdHome;

  /// No description provided for @cmdInsert.
  ///
  /// In en, this message translates to:
  /// **'Select and move down'**
  String get cmdInsert;

  /// No description provided for @cmdInsertName.
  ///
  /// In en, this message translates to:
  /// **'Insert file name'**
  String get cmdInsertName;

  /// No description provided for @cmdInvert.
  ///
  /// In en, this message translates to:
  /// **'Invert selection'**
  String get cmdInvert;

  /// No description provided for @cmdJobs.
  ///
  /// In en, this message translates to:
  /// **'Jobs'**
  String get cmdJobs;

  /// No description provided for @cmdKeys.
  ///
  /// In en, this message translates to:
  /// **'Keyboard shortcuts'**
  String get cmdKeys;

  /// No description provided for @cmdLast.
  ///
  /// In en, this message translates to:
  /// **'Last entry'**
  String get cmdLast;

  /// No description provided for @cmdLine.
  ///
  /// In en, this message translates to:
  /// **'Show command line'**
  String get cmdLine;

  /// No description provided for @cmdMenu.
  ///
  /// In en, this message translates to:
  /// **'Main menu'**
  String get cmdMenu;

  /// No description provided for @cmdMkdir.
  ///
  /// In en, this message translates to:
  /// **'New folder'**
  String get cmdMkdir;

  /// No description provided for @cmdMove.
  ///
  /// In en, this message translates to:
  /// **'Move'**
  String get cmdMove;

  /// No description provided for @cmdNewTab.
  ///
  /// In en, this message translates to:
  /// **'New tab'**
  String get cmdNewTab;

  /// No description provided for @cmdNewText.
  ///
  /// In en, this message translates to:
  /// **'New text file'**
  String get cmdNewText;

  /// No description provided for @cmdNextTab.
  ///
  /// In en, this message translates to:
  /// **'Next tab'**
  String get cmdNextTab;

  /// No description provided for @cmdNone.
  ///
  /// In en, this message translates to:
  /// **'Deselect all'**
  String get cmdNone;

  /// No description provided for @cmdOpen.
  ///
  /// In en, this message translates to:
  /// **'Open'**
  String get cmdOpen;

  /// No description provided for @cmdOpenLeft.
  ///
  /// In en, this message translates to:
  /// **'Open in left panel'**
  String get cmdOpenLeft;

  /// No description provided for @cmdOpenRight.
  ///
  /// In en, this message translates to:
  /// **'Open in right panel'**
  String get cmdOpenRight;

  /// No description provided for @cmdOpenWith.
  ///
  /// In en, this message translates to:
  /// **'Open with…'**
  String get cmdOpenWith;

  /// No description provided for @cmdOther.
  ///
  /// In en, this message translates to:
  /// **'Switch panels'**
  String get cmdOther;

  /// No description provided for @cmdPack.
  ///
  /// In en, this message translates to:
  /// **'Pack'**
  String get cmdPack;

  /// No description provided for @cmdPageDown.
  ///
  /// In en, this message translates to:
  /// **'Page down'**
  String get cmdPageDown;

  /// No description provided for @cmdPageUp.
  ///
  /// In en, this message translates to:
  /// **'Page up'**
  String get cmdPageUp;

  /// No description provided for @cmdParent.
  ///
  /// In en, this message translates to:
  /// **'Parent folder'**
  String get cmdParent;

  /// No description provided for @cmdPaste.
  ///
  /// In en, this message translates to:
  /// **'Paste'**
  String get cmdPaste;

  /// No description provided for @cmdPermanent.
  ///
  /// In en, this message translates to:
  /// **'Delete permanently'**
  String get cmdPermanent;

  /// No description provided for @cmdPin.
  ///
  /// In en, this message translates to:
  /// **'Pin or unpin folder'**
  String get cmdPin;

  /// No description provided for @cmdPin1.
  ///
  /// In en, this message translates to:
  /// **'Pinned place 1'**
  String get cmdPin1;

  /// No description provided for @cmdPin2.
  ///
  /// In en, this message translates to:
  /// **'Pinned place 2'**
  String get cmdPin2;

  /// No description provided for @cmdPin3.
  ///
  /// In en, this message translates to:
  /// **'Pinned place 3'**
  String get cmdPin3;

  /// No description provided for @cmdPin4.
  ///
  /// In en, this message translates to:
  /// **'Pinned place 4'**
  String get cmdPin4;

  /// No description provided for @cmdPin5.
  ///
  /// In en, this message translates to:
  /// **'Pinned place 5'**
  String get cmdPin5;

  /// No description provided for @cmdPin6.
  ///
  /// In en, this message translates to:
  /// **'Pinned place 6'**
  String get cmdPin6;

  /// No description provided for @cmdPin7.
  ///
  /// In en, this message translates to:
  /// **'Pinned place 7'**
  String get cmdPin7;

  /// No description provided for @cmdPin8.
  ///
  /// In en, this message translates to:
  /// **'Pinned place 8'**
  String get cmdPin8;

  /// No description provided for @cmdPin9.
  ///
  /// In en, this message translates to:
  /// **'Pinned place 9'**
  String get cmdPin9;

  /// No description provided for @cmdPlacesLeft.
  ///
  /// In en, this message translates to:
  /// **'Places on the left'**
  String get cmdPlacesLeft;

  /// No description provided for @cmdPlacesRight.
  ///
  /// In en, this message translates to:
  /// **'Places on the right'**
  String get cmdPlacesRight;

  /// No description provided for @cmdPreviousTab.
  ///
  /// In en, this message translates to:
  /// **'Previous tab'**
  String get cmdPreviousTab;

  /// No description provided for @cmdProperties.
  ///
  /// In en, this message translates to:
  /// **'Properties'**
  String get cmdProperties;

  /// No description provided for @cmdQuit.
  ///
  /// In en, this message translates to:
  /// **'Quit'**
  String get cmdQuit;

  /// No description provided for @cmdRangeDown.
  ///
  /// In en, this message translates to:
  /// **'Select down'**
  String get cmdRangeDown;

  /// No description provided for @cmdRangeFirst.
  ///
  /// In en, this message translates to:
  /// **'Select to start'**
  String get cmdRangeFirst;

  /// No description provided for @cmdRangeLast.
  ///
  /// In en, this message translates to:
  /// **'Select to end'**
  String get cmdRangeLast;

  /// No description provided for @cmdRangePageDown.
  ///
  /// In en, this message translates to:
  /// **'Select a page down'**
  String get cmdRangePageDown;

  /// No description provided for @cmdRangePageUp.
  ///
  /// In en, this message translates to:
  /// **'Select a page up'**
  String get cmdRangePageUp;

  /// No description provided for @cmdRangeUp.
  ///
  /// In en, this message translates to:
  /// **'Select up'**
  String get cmdRangeUp;

  /// No description provided for @cmdReload.
  ///
  /// In en, this message translates to:
  /// **'Reload'**
  String get cmdReload;

  /// No description provided for @cmdRemovePattern.
  ///
  /// In en, this message translates to:
  /// **'Deselect by pattern'**
  String get cmdRemovePattern;

  /// No description provided for @cmdRename.
  ///
  /// In en, this message translates to:
  /// **'Rename'**
  String get cmdRename;

  /// No description provided for @cmdReveal.
  ///
  /// In en, this message translates to:
  /// **'Show in folder'**
  String get cmdReveal;

  /// No description provided for @cmdRoot.
  ///
  /// In en, this message translates to:
  /// **'Root folder'**
  String get cmdRoot;

  /// No description provided for @cmdSearch.
  ///
  /// In en, this message translates to:
  /// **'Search'**
  String get cmdSearch;

  /// No description provided for @cmdSelect.
  ///
  /// In en, this message translates to:
  /// **'Select and count folder size'**
  String get cmdSelect;

  /// No description provided for @cmdSettings.
  ///
  /// In en, this message translates to:
  /// **'Settings'**
  String get cmdSettings;

  /// No description provided for @cmdStatus.
  ///
  /// In en, this message translates to:
  /// **'Show status line'**
  String get cmdStatus;

  /// No description provided for @cmdSwap.
  ///
  /// In en, this message translates to:
  /// **'Swap panels'**
  String get cmdSwap;

  /// No description provided for @cmdTabs.
  ///
  /// In en, this message translates to:
  /// **'Show tabs'**
  String get cmdTabs;

  /// No description provided for @cmdTerminal.
  ///
  /// In en, this message translates to:
  /// **'Terminal'**
  String get cmdTerminal;

  /// No description provided for @cmdTrash.
  ///
  /// In en, this message translates to:
  /// **'Move to trash'**
  String get cmdTrash;

  /// No description provided for @cmdUndo.
  ///
  /// In en, this message translates to:
  /// **'Undo'**
  String get cmdUndo;

  /// No description provided for @cmdUnpack.
  ///
  /// In en, this message translates to:
  /// **'Unpack'**
  String get cmdUnpack;

  /// No description provided for @cmdUp.
  ///
  /// In en, this message translates to:
  /// **'Move up'**
  String get cmdUp;

  /// No description provided for @cmdView.
  ///
  /// In en, this message translates to:
  /// **'View'**
  String get cmdView;

  /// No description provided for @cmdZoomIn.
  ///
  /// In en, this message translates to:
  /// **'Larger text'**
  String get cmdZoomIn;

  /// No description provided for @cmdZoomOut.
  ///
  /// In en, this message translates to:
  /// **'Smaller text'**
  String get cmdZoomOut;

  /// No description provided for @cmdZoomReset.
  ///
  /// In en, this message translates to:
  /// **'Default text size'**
  String get cmdZoomReset;

  /// No description provided for @compareBoth.
  ///
  /// In en, this message translates to:
  /// **'Both ways'**
  String get compareBoth;

  /// No description provided for @compareChange.
  ///
  /// In en, this message translates to:
  /// **'Action'**
  String get compareChange;

  /// No description provided for @compareChoose.
  ///
  /// In en, this message translates to:
  /// **'Choose action'**
  String get compareChoose;

  /// No description provided for @compareContent.
  ///
  /// In en, this message translates to:
  /// **'Compare contents'**
  String get compareContent;

  /// No description provided for @compareDelete.
  ///
  /// In en, this message translates to:
  /// **'Delete extras permanently'**
  String get compareDelete;

  /// No description provided for @compareDifferent.
  ///
  /// In en, this message translates to:
  /// **'Keep both unchanged'**
  String get compareDifferent;

  /// No description provided for @compareEmpty.
  ///
  /// In en, this message translates to:
  /// **'{folder} is empty. Its disk may be disconnected.'**
  String compareEmpty(Object folder);

  /// No description provided for @compareEqual.
  ///
  /// In en, this message translates to:
  /// **'The folders are the same.'**
  String get compareEqual;

  /// No description provided for @compareExtras.
  ///
  /// In en, this message translates to:
  /// **'Extra files to the trash'**
  String get compareExtras;

  /// No description provided for @compareFtp.
  ///
  /// In en, this message translates to:
  /// **'This FTP server does not give exact times. Choose another connection.'**
  String get compareFtp;

  /// No description provided for @compareHint.
  ///
  /// In en, this message translates to:
  /// **'← or → to copy, {remove} to remove, {view} to view'**
  String compareHint(Object remove, Object view);

  /// No description provided for @compareIgnore.
  ///
  /// In en, this message translates to:
  /// **'Leave out'**
  String get compareIgnore;

  /// No description provided for @compareIgnored.
  ///
  /// In en, this message translates to:
  /// **'Some items were left out or could not be read. This folder will stay.'**
  String get compareIgnored;

  /// No description provided for @compareLeft.
  ///
  /// In en, this message translates to:
  /// **'To the left'**
  String get compareLeft;

  /// No description provided for @compareMismatch.
  ///
  /// In en, this message translates to:
  /// **'The two items are of different types.'**
  String get compareMismatch;

  /// No description provided for @compareOffline.
  ///
  /// In en, this message translates to:
  /// **'Comparison interrupted. Check the connection and try again.'**
  String get compareOffline;

  /// No description provided for @compareOverlap.
  ///
  /// In en, this message translates to:
  /// **'Choose two different folders. Neither can be inside the other.'**
  String get compareOverlap;

  /// No description provided for @comparePattern.
  ///
  /// In en, this message translates to:
  /// **'Check the names to leave out.'**
  String get comparePattern;

  /// No description provided for @comparePermanent.
  ///
  /// In en, this message translates to:
  /// **'Delete for good'**
  String get comparePermanent;

  /// No description provided for @compareProgress.
  ///
  /// In en, this message translates to:
  /// **'Files checked: {count}'**
  String compareProgress(Object count);

  /// No description provided for @compareReplace.
  ///
  /// In en, this message translates to:
  /// **'Files to replace: {count}'**
  String compareReplace(Object count);

  /// No description provided for @compareResults.
  ///
  /// In en, this message translates to:
  /// **'Open a folder in each panel. Search results cannot be compared.'**
  String get compareResults;

  /// No description provided for @compareRight.
  ///
  /// In en, this message translates to:
  /// **'To the right'**
  String get compareRight;

  /// No description provided for @compareSame.
  ///
  /// In en, this message translates to:
  /// **'Same: {count}'**
  String compareSame(Object count);

  /// No description provided for @compareSameFolder.
  ///
  /// In en, this message translates to:
  /// **'Both panels show the same folder. Open a different folder in one panel.'**
  String get compareSameFolder;

  /// No description provided for @compareSelected.
  ///
  /// In en, this message translates to:
  /// **'Selected: {count}'**
  String compareSelected(Object count);

  /// No description provided for @compareStart.
  ///
  /// In en, this message translates to:
  /// **'Start'**
  String get compareStart;

  /// No description provided for @compareStopped.
  ///
  /// In en, this message translates to:
  /// **'Comparison stopped. Compare again to continue.'**
  String get compareStopped;

  /// No description provided for @compareSummary.
  ///
  /// In en, this message translates to:
  /// **'Review changes'**
  String get compareSummary;

  /// No description provided for @compareSwitch.
  ///
  /// In en, this message translates to:
  /// **'Switch versions'**
  String get compareSwitch;

  /// No description provided for @compareTooLarge.
  ///
  /// In en, this message translates to:
  /// **'Too many files. Compare smaller folders or leave out more names.'**
  String get compareTooLarge;

  /// No description provided for @compareUpdate.
  ///
  /// In en, this message translates to:
  /// **'Update EasyFile on both machines and compare again.'**
  String get compareUpdate;

  /// No description provided for @connAccess.
  ///
  /// In en, this message translates to:
  /// **'Allow paired machines to access files'**
  String get connAccess;

  /// No description provided for @connAccessShort.
  ///
  /// In en, this message translates to:
  /// **'Remote access'**
  String get connAccessShort;

  /// No description provided for @connAdd.
  ///
  /// In en, this message translates to:
  /// **'Add connection'**
  String get connAdd;

  /// No description provided for @connAddress.
  ///
  /// In en, this message translates to:
  /// **'Address'**
  String get connAddress;

  /// No description provided for @connAppSettings.
  ///
  /// In en, this message translates to:
  /// **'App settings'**
  String get connAppSettings;

  /// No description provided for @connBackground.
  ///
  /// In en, this message translates to:
  /// **'Android restricts EasyFile in the background. Access ends shortly after you leave the app. Allow background activity in the app settings.'**
  String get connBackground;

  /// No description provided for @connBusy.
  ///
  /// In en, this message translates to:
  /// **'A job is using this connection. Cancel the job first.'**
  String get connBusy;

  /// No description provided for @connCode.
  ///
  /// In en, this message translates to:
  /// **'Pairing code'**
  String get connCode;

  /// No description provided for @connCodeHint.
  ///
  /// In en, this message translates to:
  /// **'Keep this window open and enter the code on the other machine.'**
  String get connCodeHint;

  /// No description provided for @connConnecting.
  ///
  /// In en, this message translates to:
  /// **'Connecting…'**
  String get connConnecting;

  /// No description provided for @connCopied.
  ///
  /// In en, this message translates to:
  /// **'Code copied'**
  String get connCopied;

  /// No description provided for @connCopy.
  ///
  /// In en, this message translates to:
  /// **'Copy code'**
  String get connCopy;

  /// No description provided for @connDevices.
  ///
  /// In en, this message translates to:
  /// **'Paired machines'**
  String get connDevices;

  /// No description provided for @connDisconnect.
  ///
  /// In en, this message translates to:
  /// **'Disconnect'**
  String get connDisconnect;

  /// No description provided for @connEdit.
  ///
  /// In en, this message translates to:
  /// **'Edit connection'**
  String get connEdit;

  /// No description provided for @connEmpty.
  ///
  /// In en, this message translates to:
  /// **'No connections yet'**
  String get connEmpty;

  /// No description provided for @connExpires.
  ///
  /// In en, this message translates to:
  /// **'Valid until {time}'**
  String connExpires(Object time);

  /// No description provided for @connFingerprint.
  ///
  /// In en, this message translates to:
  /// **'Fingerprint'**
  String get connFingerprint;

  /// No description provided for @connFullPath.
  ///
  /// In en, this message translates to:
  /// **'Begin with a slash, for example /srv.'**
  String get connFullPath;

  /// No description provided for @connHidePassword.
  ///
  /// In en, this message translates to:
  /// **'Hide password'**
  String get connHidePassword;

  /// No description provided for @connHome.
  ///
  /// In en, this message translates to:
  /// **'Starting folder'**
  String get connHome;

  /// No description provided for @connHosts.
  ///
  /// In en, this message translates to:
  /// **'SSH hosts'**
  String get connHosts;

  /// No description provided for @connKey.
  ///
  /// In en, this message translates to:
  /// **'Private key file'**
  String get connKey;

  /// No description provided for @connLastSeen.
  ///
  /// In en, this message translates to:
  /// **'Last connected'**
  String get connLastSeen;

  /// No description provided for @connName.
  ///
  /// In en, this message translates to:
  /// **'Machine name'**
  String get connName;

  /// No description provided for @connNewCode.
  ///
  /// In en, this message translates to:
  /// **'Show pairing code'**
  String get connNewCode;

  /// No description provided for @connNewKey.
  ///
  /// In en, this message translates to:
  /// **'The machine has a new key. If you changed it there, enter a new pairing code. Otherwise it may be a different machine.'**
  String get connNewKey;

  /// No description provided for @connNoAddress.
  ///
  /// In en, this message translates to:
  /// **'Enter an address such as nas.local or 192.168.1.20.'**
  String get connNoAddress;

  /// No description provided for @connNoDevices.
  ///
  /// In en, this message translates to:
  /// **'No machines paired'**
  String get connNoDevices;

  /// No description provided for @connNoHosts.
  ///
  /// In en, this message translates to:
  /// **'No SSH hosts found'**
  String get connNoHosts;

  /// No description provided for @connOffline.
  ///
  /// In en, this message translates to:
  /// **'Offline'**
  String get connOffline;

  /// No description provided for @connOnline.
  ///
  /// In en, this message translates to:
  /// **'Connected'**
  String get connOnline;

  /// No description provided for @connPairHint.
  ///
  /// In en, this message translates to:
  /// **'On the other machine run easyfile-backend pair, or open EasyFile → Access from other machines.'**
  String get connPairHint;

  /// No description provided for @connPaired.
  ///
  /// In en, this message translates to:
  /// **'Paired'**
  String get connPaired;

  /// No description provided for @connPassword.
  ///
  /// In en, this message translates to:
  /// **'Password'**
  String get connPassword;

  /// No description provided for @connRemove.
  ///
  /// In en, this message translates to:
  /// **'Remove'**
  String get connRemove;

  /// No description provided for @connRemoveQuestion.
  ///
  /// In en, this message translates to:
  /// **'Remove the connection “{name}”?'**
  String connRemoveQuestion(Object name);

  /// No description provided for @connRevoke.
  ///
  /// In en, this message translates to:
  /// **'Revoke access'**
  String get connRevoke;

  /// No description provided for @connRevokeAll.
  ///
  /// In en, this message translates to:
  /// **'Revoke all and change the key'**
  String get connRevokeAll;

  /// No description provided for @connRevokeAllQuestion.
  ///
  /// In en, this message translates to:
  /// **'All machines lose access and this one gets a new key. Use it when one of them was lost or stolen. Then pair the others again.'**
  String get connRevokeAllQuestion;

  /// No description provided for @connRevokeQuestion.
  ///
  /// In en, this message translates to:
  /// **'Revoke access for “{name}”?'**
  String connRevokeQuestion(Object name);

  /// No description provided for @connSavePassword.
  ///
  /// In en, this message translates to:
  /// **'Save password'**
  String get connSavePassword;

  /// No description provided for @connShowPassword.
  ///
  /// In en, this message translates to:
  /// **'Show password'**
  String get connShowPassword;

  /// No description provided for @connStopCode.
  ///
  /// In en, this message translates to:
  /// **'Cancel code'**
  String get connStopCode;

  /// No description provided for @connTrust.
  ///
  /// In en, this message translates to:
  /// **'Trust this key'**
  String get connTrust;

  /// No description provided for @connUseTls.
  ///
  /// In en, this message translates to:
  /// **'Only with encryption (TLS)'**
  String get connUseTls;

  /// No description provided for @connUser.
  ///
  /// In en, this message translates to:
  /// **'User'**
  String get connUser;

  /// No description provided for @connValidCode.
  ///
  /// In en, this message translates to:
  /// **'Enter 16 letters or digits without I, O, 0 or 1.'**
  String get connValidCode;

  /// No description provided for @dialogBusy.
  ///
  /// In en, this message translates to:
  /// **'The last operation has not finished yet.'**
  String get dialogBusy;

  /// No description provided for @dialogCancel.
  ///
  /// In en, this message translates to:
  /// **'Cancel'**
  String get dialogCancel;

  /// No description provided for @dialogChanged.
  ///
  /// In en, this message translates to:
  /// **'The file or folder changed. Check it before trying again.'**
  String get dialogChanged;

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
  /// **'Operation failed'**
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

  /// No description provided for @dialogMounted.
  ///
  /// In en, this message translates to:
  /// **'A disk is mounted here. Unmount it first.'**
  String get dialogMounted;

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

  /// No description provided for @dialogTooLarge.
  ///
  /// In en, this message translates to:
  /// **'Too many files. Select fewer and try again.'**
  String get dialogTooLarge;

  /// No description provided for @dialogUnauthorized.
  ///
  /// In en, this message translates to:
  /// **'Pair this machine before connecting.'**
  String get dialogUnauthorized;

  /// No description provided for @dialogUncertain.
  ///
  /// In en, this message translates to:
  /// **'EasyFile could not find out whether the other machine did this job. Check the files before you start it again.'**
  String get dialogUncertain;

  /// No description provided for @dialogUnfinished.
  ///
  /// In en, this message translates to:
  /// **'Not deleted. An earlier job did not finish everything with these files.'**
  String get dialogUnfinished;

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
  /// **'Update EasyFile and try again.'**
  String get dialogUpdate;

  /// No description provided for @dialogWrongCode.
  ///
  /// In en, this message translates to:
  /// **'The code is incorrect, has expired or belongs to a different machine. Check the address and code.'**
  String get dialogWrongCode;

  /// No description provided for @jobAll.
  ///
  /// In en, this message translates to:
  /// **'For all'**
  String get jobAll;

  /// No description provided for @jobAnswer.
  ///
  /// In en, this message translates to:
  /// **'Resolve conflicts'**
  String get jobAnswer;

  /// No description provided for @jobApply.
  ///
  /// In en, this message translates to:
  /// **'Apply'**
  String get jobApply;

  /// No description provided for @jobAsking.
  ///
  /// In en, this message translates to:
  /// **'Waiting for your decision'**
  String get jobAsking;

  /// No description provided for @jobCancelled.
  ///
  /// In en, this message translates to:
  /// **'Cancelled'**
  String get jobCancelled;

  /// No description provided for @jobConflictLimit.
  ///
  /// In en, this message translates to:
  /// **'Showing {shown} of {total}. “For all” also applies to unlisted files.'**
  String jobConflictLimit(Object shown, Object total);

  /// No description provided for @jobConflicts.
  ///
  /// In en, this message translates to:
  /// **'Conflicts'**
  String get jobConflicts;

  /// No description provided for @jobDest.
  ///
  /// In en, this message translates to:
  /// **'Destination'**
  String get jobDest;

  /// No description provided for @jobDone.
  ///
  /// In en, this message translates to:
  /// **'Finished'**
  String get jobDone;

  /// No description provided for @jobEmpty.
  ///
  /// In en, this message translates to:
  /// **'No jobs'**
  String get jobEmpty;

  /// No description provided for @jobErrors.
  ///
  /// In en, this message translates to:
  /// **'Errors'**
  String get jobErrors;

  /// No description provided for @jobException.
  ///
  /// In en, this message translates to:
  /// **'Individual choices: {count}'**
  String jobException(Object count);

  /// No description provided for @jobFailed.
  ///
  /// In en, this message translates to:
  /// **'Failed'**
  String get jobFailed;

  /// No description provided for @jobFiles.
  ///
  /// In en, this message translates to:
  /// **'Files'**
  String get jobFiles;

  /// No description provided for @jobFlushing.
  ///
  /// In en, this message translates to:
  /// **'Writing to the disk'**
  String get jobFlushing;

  /// No description provided for @jobForget.
  ///
  /// In en, this message translates to:
  /// **'Dismiss'**
  String get jobForget;

  /// No description provided for @jobForgetAll.
  ///
  /// In en, this message translates to:
  /// **'Dismiss finished'**
  String get jobForgetAll;

  /// No description provided for @jobFrom.
  ///
  /// In en, this message translates to:
  /// **'From'**
  String get jobFrom;

  /// No description provided for @jobInstructions.
  ///
  /// In en, this message translates to:
  /// **'1–4 for this file, Shift+1–4 for all'**
  String get jobInstructions;

  /// No description provided for @jobKeep.
  ///
  /// In en, this message translates to:
  /// **'Keep both'**
  String get jobKeep;

  /// No description provided for @jobMachine.
  ///
  /// In en, this message translates to:
  /// **'Running on'**
  String get jobMachine;

  /// No description provided for @jobNewer.
  ///
  /// In en, this message translates to:
  /// **'If newer'**
  String get jobNewer;

  /// No description provided for @jobOverwrite.
  ///
  /// In en, this message translates to:
  /// **'Replace'**
  String get jobOverwrite;

  /// No description provided for @jobPause.
  ///
  /// In en, this message translates to:
  /// **'Pause'**
  String get jobPause;

  /// No description provided for @jobPaused.
  ///
  /// In en, this message translates to:
  /// **'Paused'**
  String get jobPaused;

  /// No description provided for @jobPeer.
  ///
  /// In en, this message translates to:
  /// **'the other machine'**
  String get jobPeer;

  /// No description provided for @jobReset.
  ///
  /// In en, this message translates to:
  /// **'Reset choices'**
  String get jobReset;

  /// No description provided for @jobResume.
  ///
  /// In en, this message translates to:
  /// **'Resume'**
  String get jobResume;

  /// No description provided for @jobRunning.
  ///
  /// In en, this message translates to:
  /// **'Running'**
  String get jobRunning;

  /// No description provided for @jobScanning.
  ///
  /// In en, this message translates to:
  /// **'Scanning'**
  String get jobScanning;

  /// No description provided for @jobSkip.
  ///
  /// In en, this message translates to:
  /// **'Skip'**
  String get jobSkip;

  /// No description provided for @jobSource.
  ///
  /// In en, this message translates to:
  /// **'Source'**
  String get jobSource;

  /// No description provided for @jobStop.
  ///
  /// In en, this message translates to:
  /// **'Cancel job'**
  String get jobStop;

  /// No description provided for @jobSummary.
  ///
  /// In en, this message translates to:
  /// **'Items: {count}'**
  String jobSummary(Object count);

  /// No description provided for @jobSync.
  ///
  /// In en, this message translates to:
  /// **'Synchronize'**
  String get jobSync;

  /// No description provided for @jobTime.
  ///
  /// In en, this message translates to:
  /// **'{time} left'**
  String jobTime(Object time);

  /// No description provided for @jobTo.
  ///
  /// In en, this message translates to:
  /// **'To'**
  String get jobTo;

  /// No description provided for @jobUndo.
  ///
  /// In en, this message translates to:
  /// **'Undo: {operation}'**
  String jobUndo(Object operation);

  /// No description provided for @jobWaiting.
  ///
  /// In en, this message translates to:
  /// **'Waiting for {machine}'**
  String jobWaiting(Object machine);

  /// No description provided for @jobWaitingDisk.
  ///
  /// In en, this message translates to:
  /// **'Waiting for the disk or folder'**
  String get jobWaitingDisk;

  /// No description provided for @jobWaitingTurn.
  ///
  /// In en, this message translates to:
  /// **'Waiting for an earlier job'**
  String get jobWaitingTurn;

  /// No description provided for @opAlways.
  ///
  /// In en, this message translates to:
  /// **'Always open {type} with this program'**
  String opAlways(Object type);

  /// No description provided for @opArchive.
  ///
  /// In en, this message translates to:
  /// **'Archive name'**
  String get opArchive;

  /// No description provided for @opArchiveFormat.
  ///
  /// In en, this message translates to:
  /// **'Choose .zip, .tar.gz or .tar.zst.'**
  String get opArchiveFormat;

  /// No description provided for @opBinEmpty.
  ///
  /// In en, this message translates to:
  /// **'The trash is empty.'**
  String get opBinEmpty;

  /// No description provided for @opChange.
  ///
  /// In en, this message translates to:
  /// **'Change'**
  String get opChange;

  /// No description provided for @opContents.
  ///
  /// In en, this message translates to:
  /// **'Contents'**
  String get opContents;

  /// No description provided for @opCount.
  ///
  /// In en, this message translates to:
  /// **'Counting…'**
  String get opCount;

  /// No description provided for @opCreate.
  ///
  /// In en, this message translates to:
  /// **'Create'**
  String get opCreate;

  /// No description provided for @opDefault.
  ///
  /// In en, this message translates to:
  /// **'Default program'**
  String get opDefault;

  /// No description provided for @opDefaultMark.
  ///
  /// In en, this message translates to:
  /// **'Default'**
  String get opDefaultMark;

  /// No description provided for @opDeletePrompt.
  ///
  /// In en, this message translates to:
  /// **'Delete permanently? This cannot be undone.'**
  String get opDeletePrompt;

  /// No description provided for @opDeleted.
  ///
  /// In en, this message translates to:
  /// **'Deleted'**
  String get opDeleted;

  /// No description provided for @opEmptyBin.
  ///
  /// In en, this message translates to:
  /// **'Empty trash'**
  String get opEmptyBin;

  /// No description provided for @opEmptyPrompt.
  ///
  /// In en, this message translates to:
  /// **'Delete everything in the trash permanently?'**
  String get opEmptyPrompt;

  /// No description provided for @opExecute.
  ///
  /// In en, this message translates to:
  /// **'Execute'**
  String get opExecute;

  /// No description provided for @opGroup.
  ///
  /// In en, this message translates to:
  /// **'Group'**
  String get opGroup;

  /// No description provided for @opInvalidName.
  ///
  /// In en, this message translates to:
  /// **'Enter a name without a slash.'**
  String get opInvalidName;

  /// No description provided for @opInvalidTarget.
  ///
  /// In en, this message translates to:
  /// **'Enter /path or connection:/path.'**
  String get opInvalidTarget;

  /// No description provided for @opLink.
  ///
  /// In en, this message translates to:
  /// **'Link target'**
  String get opLink;

  /// No description provided for @opLocal.
  ///
  /// In en, this message translates to:
  /// **'This machine'**
  String get opLocal;

  /// No description provided for @opName.
  ///
  /// In en, this message translates to:
  /// **'Name'**
  String get opName;

  /// No description provided for @opNone.
  ///
  /// In en, this message translates to:
  /// **'None'**
  String get opNone;

  /// No description provided for @opOthers.
  ///
  /// In en, this message translates to:
  /// **'Others'**
  String get opOthers;

  /// No description provided for @opOwner.
  ///
  /// In en, this message translates to:
  /// **'Owner'**
  String get opOwner;

  /// No description provided for @opPermissions.
  ///
  /// In en, this message translates to:
  /// **'Permissions'**
  String get opPermissions;

  /// No description provided for @opPlace.
  ///
  /// In en, this message translates to:
  /// **'Location'**
  String get opPlace;

  /// No description provided for @opRead.
  ///
  /// In en, this message translates to:
  /// **'Read'**
  String get opRead;

  /// No description provided for @opRestore.
  ///
  /// In en, this message translates to:
  /// **'Restore'**
  String get opRestore;

  /// No description provided for @opSave.
  ///
  /// In en, this message translates to:
  /// **'Save'**
  String get opSave;

  /// No description provided for @opSelection.
  ///
  /// In en, this message translates to:
  /// **'Files: {files} · Folders: {dirs}'**
  String opSelection(Object dirs, Object files);

  /// No description provided for @opStop.
  ///
  /// In en, this message translates to:
  /// **'Stop'**
  String get opStop;

  /// No description provided for @opTarget.
  ///
  /// In en, this message translates to:
  /// **'Destination folder'**
  String get opTarget;

  /// No description provided for @opText.
  ///
  /// In en, this message translates to:
  /// **'Containing text'**
  String get opText;

  /// No description provided for @opTrashPrompt.
  ///
  /// In en, this message translates to:
  /// **'Move to trash?'**
  String get opTrashPrompt;

  /// No description provided for @opType.
  ///
  /// In en, this message translates to:
  /// **'Type'**
  String get opType;

  /// No description provided for @opUndoEmpty.
  ///
  /// In en, this message translates to:
  /// **'There is nothing to undo.'**
  String get opUndoEmpty;

  /// No description provided for @opWrite.
  ///
  /// In en, this message translates to:
  /// **'Write'**
  String get opWrite;

  /// No description provided for @panelAccess.
  ///
  /// In en, this message translates to:
  /// **'Allow access to files'**
  String get panelAccess;

  /// No description provided for @panelBadPath.
  ///
  /// In en, this message translates to:
  /// **'Enter an absolute path or a connection and path.'**
  String get panelBadPath;

  /// No description provided for @panelChoose.
  ///
  /// In en, this message translates to:
  /// **'Choose a place'**
  String get panelChoose;

  /// No description provided for @panelConnect.
  ///
  /// In en, this message translates to:
  /// **'Connect'**
  String get panelConnect;

  /// No description provided for @panelEmpty.
  ///
  /// In en, this message translates to:
  /// **'Empty folder'**
  String get panelEmpty;

  /// No description provided for @panelExt.
  ///
  /// In en, this message translates to:
  /// **'Ext'**
  String get panelExt;

  /// No description provided for @panelFileSystem.
  ///
  /// In en, this message translates to:
  /// **'File system'**
  String get panelFileSystem;

  /// No description provided for @panelFolder.
  ///
  /// In en, this message translates to:
  /// **'<DIR>'**
  String get panelFolder;

  /// No description provided for @panelHistory.
  ///
  /// In en, this message translates to:
  /// **'Command history'**
  String get panelHistory;

  /// No description provided for @panelHome.
  ///
  /// In en, this message translates to:
  /// **'Home'**
  String get panelHome;

  /// No description provided for @panelKeyAdd.
  ///
  /// In en, this message translates to:
  /// **'Add shortcut'**
  String get panelKeyAdd;

  /// No description provided for @panelKeyAssign.
  ///
  /// In en, this message translates to:
  /// **'Press the new shortcut'**
  String get panelKeyAssign;

  /// No description provided for @panelKeyFilter.
  ///
  /// In en, this message translates to:
  /// **'Filter commands or keys'**
  String get panelKeyFilter;

  /// No description provided for @panelKeyRemove.
  ///
  /// In en, this message translates to:
  /// **'Remove {key}'**
  String panelKeyRemove(Object key);

  /// No description provided for @panelKeyReplace.
  ///
  /// In en, this message translates to:
  /// **'Reassign'**
  String get panelKeyReplace;

  /// No description provided for @panelKeyReset.
  ///
  /// In en, this message translates to:
  /// **'Restore defaults'**
  String get panelKeyReset;

  /// No description provided for @panelKeyUse.
  ///
  /// In en, this message translates to:
  /// **'{keys} is assigned to “{name}”. Reassign it?'**
  String panelKeyUse(Object keys, Object name);

  /// No description provided for @panelLeft.
  ///
  /// In en, this message translates to:
  /// **'Left'**
  String get panelLeft;

  /// No description provided for @panelLine.
  ///
  /// In en, this message translates to:
  /// **'Line {line}'**
  String panelLine(Object line);

  /// No description provided for @panelLocationCopied.
  ///
  /// In en, this message translates to:
  /// **'Location copied to clipboard'**
  String get panelLocationCopied;

  /// No description provided for @panelMaximize.
  ///
  /// In en, this message translates to:
  /// **'Maximize'**
  String get panelMaximize;

  /// No description provided for @panelMinimize.
  ///
  /// In en, this message translates to:
  /// **'Minimize'**
  String get panelMinimize;

  /// No description provided for @panelModified.
  ///
  /// In en, this message translates to:
  /// **'Modified'**
  String get panelModified;

  /// No description provided for @panelMore.
  ///
  /// In en, this message translates to:
  /// **'More places'**
  String get panelMore;

  /// No description provided for @panelName.
  ///
  /// In en, this message translates to:
  /// **'Name'**
  String get panelName;

  /// No description provided for @panelNoMatch.
  ///
  /// In en, this message translates to:
  /// **'No match'**
  String get panelNoMatch;

  /// No description provided for @panelNoPlaces.
  ///
  /// In en, this message translates to:
  /// **'No places yet'**
  String get panelNoPlaces;

  /// No description provided for @panelOffline.
  ///
  /// In en, this message translates to:
  /// **'{name} is offline'**
  String panelOffline(Object name);

  /// No description provided for @panelPath.
  ///
  /// In en, this message translates to:
  /// **'Path'**
  String get panelPath;

  /// No description provided for @panelPattern.
  ///
  /// In en, this message translates to:
  /// **'File name pattern'**
  String get panelPattern;

  /// No description provided for @panelPermission.
  ///
  /// In en, this message translates to:
  /// **'EasyFile needs access to all files to browse folders and copy, move or delete files you choose.'**
  String get panelPermission;

  /// No description provided for @panelResize.
  ///
  /// In en, this message translates to:
  /// **'Resize column'**
  String get panelResize;

  /// No description provided for @panelRestore.
  ///
  /// In en, this message translates to:
  /// **'Restore'**
  String get panelRestore;

  /// No description provided for @panelResults.
  ///
  /// In en, this message translates to:
  /// **'Search results'**
  String get panelResults;

  /// No description provided for @panelRight.
  ///
  /// In en, this message translates to:
  /// **'Right'**
  String get panelRight;

  /// No description provided for @panelRunning.
  ///
  /// In en, this message translates to:
  /// **'Searching…'**
  String get panelRunning;

  /// No description provided for @panelSelected.
  ///
  /// In en, this message translates to:
  /// **'{selected} out of {count}, {size} out of {total}'**
  String panelSelected(
    Object count,
    Object selected,
    Object size,
    Object total,
  );

  /// No description provided for @panelShortSpace.
  ///
  /// In en, this message translates to:
  /// **'{free} free ({percent}%)'**
  String panelShortSpace(Object free, Object percent);

  /// No description provided for @panelSize.
  ///
  /// In en, this message translates to:
  /// **'Size'**
  String get panelSize;

  /// No description provided for @panelSpace.
  ///
  /// In en, this message translates to:
  /// **'{free} free out of {total} ({percent}%) on {mount}'**
  String panelSpace(Object free, Object mount, Object percent, Object total);

  /// No description provided for @panelStart.
  ///
  /// In en, this message translates to:
  /// **'Start backend'**
  String get panelStart;

  /// No description provided for @panelStorage.
  ///
  /// In en, this message translates to:
  /// **'Storage'**
  String get panelStorage;

  /// No description provided for @prefChooseEditor.
  ///
  /// In en, this message translates to:
  /// **'Ask the first time'**
  String get prefChooseEditor;

  /// No description provided for @prefConfirmTrash.
  ///
  /// In en, this message translates to:
  /// **'Ask before moving files to the trash'**
  String get prefConfirmTrash;

  /// No description provided for @prefDisplay.
  ///
  /// In en, this message translates to:
  /// **'Display'**
  String get prefDisplay;

  /// No description provided for @prefEditor.
  ///
  /// In en, this message translates to:
  /// **'Text editor'**
  String get prefEditor;

  /// No description provided for @prefPermanent.
  ///
  /// In en, this message translates to:
  /// **'Delete permanently instead of moving to trash'**
  String get prefPermanent;

  /// No description provided for @prefQueue.
  ///
  /// In en, this message translates to:
  /// **'Run jobs one after another (otherwise at the same time)'**
  String get prefQueue;

  /// No description provided for @prefRemoveEditor.
  ///
  /// In en, this message translates to:
  /// **'Clear editor choice'**
  String get prefRemoveEditor;

  /// No description provided for @prefTerminal.
  ///
  /// In en, this message translates to:
  /// **'Terminal program'**
  String get prefTerminal;

  /// No description provided for @prefZoom.
  ///
  /// In en, this message translates to:
  /// **'Text size'**
  String get prefZoom;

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

  /// No description provided for @searchAll.
  ///
  /// In en, this message translates to:
  /// **'All files and folders'**
  String get searchAll;

  /// No description provided for @searchAnyTime.
  ///
  /// In en, this message translates to:
  /// **'Any time'**
  String get searchAnyTime;

  /// No description provided for @searchArchives.
  ///
  /// In en, this message translates to:
  /// **'Archives'**
  String get searchArchives;

  /// No description provided for @searchBetween.
  ///
  /// In en, this message translates to:
  /// **'Between dates'**
  String get searchBetween;

  /// No description provided for @searchCase.
  ///
  /// In en, this message translates to:
  /// **'Match case'**
  String get searchCase;

  /// No description provided for @searchDateError.
  ///
  /// In en, this message translates to:
  /// **'Enter a date such as 2026-12-29.'**
  String get searchDateError;

  /// No description provided for @searchDocuments.
  ///
  /// In en, this message translates to:
  /// **'Documents'**
  String get searchDocuments;

  /// No description provided for @searchFolders.
  ///
  /// In en, this message translates to:
  /// **'Folders'**
  String get searchFolders;

  /// No description provided for @searchFrom.
  ///
  /// In en, this message translates to:
  /// **'From'**
  String get searchFrom;

  /// No description provided for @searchImages.
  ///
  /// In en, this message translates to:
  /// **'Images'**
  String get searchImages;

  /// No description provided for @searchKind.
  ///
  /// In en, this message translates to:
  /// **'Kind'**
  String get searchKind;

  /// No description provided for @searchMonth.
  ///
  /// In en, this message translates to:
  /// **'Last 30 days'**
  String get searchMonth;

  /// No description provided for @searchPatternHint.
  ///
  /// In en, this message translates to:
  /// **'*.txt \"my notes*\" | draft*'**
  String get searchPatternHint;

  /// No description provided for @searchRangeError.
  ///
  /// In en, this message translates to:
  /// **'The end must be at least the start.'**
  String get searchRangeError;

  /// No description provided for @searchRegexp.
  ///
  /// In en, this message translates to:
  /// **'Regular expression'**
  String get searchRegexp;

  /// No description provided for @searchSizeError.
  ///
  /// In en, this message translates to:
  /// **'Enter a size such as 500 k, 1.5 GB or 2 GiB.'**
  String get searchSizeError;

  /// No description provided for @searchSizeFrom.
  ///
  /// In en, this message translates to:
  /// **'Minimum size'**
  String get searchSizeFrom;

  /// No description provided for @searchSizeTo.
  ///
  /// In en, this message translates to:
  /// **'Maximum size'**
  String get searchSizeTo;

  /// No description provided for @searchSound.
  ///
  /// In en, this message translates to:
  /// **'Sound'**
  String get searchSound;

  /// No description provided for @searchSubfolders.
  ///
  /// In en, this message translates to:
  /// **'Include subfolders'**
  String get searchSubfolders;

  /// No description provided for @searchText.
  ///
  /// In en, this message translates to:
  /// **'Text files'**
  String get searchText;

  /// No description provided for @searchTo.
  ///
  /// In en, this message translates to:
  /// **'To'**
  String get searchTo;

  /// No description provided for @searchToday.
  ///
  /// In en, this message translates to:
  /// **'Today'**
  String get searchToday;

  /// No description provided for @searchVideo.
  ///
  /// In en, this message translates to:
  /// **'Video'**
  String get searchVideo;

  /// No description provided for @searchWeek.
  ///
  /// In en, this message translates to:
  /// **'Last 7 days'**
  String get searchWeek;

  /// No description provided for @searchWhere.
  ///
  /// In en, this message translates to:
  /// **'Search in'**
  String get searchWhere;

  /// No description provided for @searchWords.
  ///
  /// In en, this message translates to:
  /// **'Whole words'**
  String get searchWords;

  /// No description provided for @searchYear.
  ///
  /// In en, this message translates to:
  /// **'This year'**
  String get searchYear;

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

  /// No description provided for @viewerMode.
  ///
  /// In en, this message translates to:
  /// **'Encoding and hexadecimal view'**
  String get viewerMode;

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
