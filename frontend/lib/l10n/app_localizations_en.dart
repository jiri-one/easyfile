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
  String get cmdAccess => 'Access from other machines';

  @override
  String get cmdAddPattern => 'Select by pattern';

  @override
  String get cmdAll => 'Select all';

  @override
  String get cmdBack => 'Back';

  @override
  String get cmdBin => 'Trash';

  @override
  String get cmdBookmark => 'Toggle bookmark';

  @override
  String get cmdBookmarks => 'Bookmarks';

  @override
  String get cmdCancel => 'Cancel';

  @override
  String get cmdClipboard => 'Copy to clipboard';

  @override
  String get cmdCloseTab => 'Close tab';

  @override
  String get cmdCommandLine => 'Command line';

  @override
  String get cmdCompare => 'Compare folders';

  @override
  String get cmdConnections => 'Connections';

  @override
  String get cmdCopy => 'Copy';

  @override
  String get cmdCopyLocation => 'Copy location';

  @override
  String get cmdCut => 'Cut';

  @override
  String get cmdDelete => 'Delete';

  @override
  String get cmdDown => 'Move down';

  @override
  String get cmdEdit => 'Edit';

  @override
  String get cmdEditPath => 'Edit path';

  @override
  String get cmdFileMenu => 'File menu';

  @override
  String get cmdFirst => 'First entry';

  @override
  String get cmdForward => 'Forward';

  @override
  String get cmdFunctions => 'Show function keys';

  @override
  String get cmdHidden => 'Hidden files';

  @override
  String get cmdHistory => 'History';

  @override
  String get cmdHome => 'Home folder';

  @override
  String get cmdInsert => 'Select and move down';

  @override
  String get cmdInsertName => 'Insert file name';

  @override
  String get cmdInvert => 'Invert selection';

  @override
  String get cmdJobs => 'Jobs';

  @override
  String get cmdKeys => 'Keyboard shortcuts';

  @override
  String get cmdLast => 'Last entry';

  @override
  String get cmdLine => 'Show command line';

  @override
  String get cmdMenu => 'Main menu';

  @override
  String get cmdMkdir => 'New folder';

  @override
  String get cmdMove => 'Move';

  @override
  String get cmdNewTab => 'New tab';

  @override
  String get cmdNewText => 'New text file';

  @override
  String get cmdNextTab => 'Next tab';

  @override
  String get cmdNone => 'Deselect all';

  @override
  String get cmdOpen => 'Open';

  @override
  String get cmdOpenLeft => 'Open in left panel';

  @override
  String get cmdOpenRight => 'Open in right panel';

  @override
  String get cmdOpenWith => 'Open with…';

  @override
  String get cmdOther => 'Switch panels';

  @override
  String get cmdPack => 'Pack';

  @override
  String get cmdPageDown => 'Page down';

  @override
  String get cmdPageUp => 'Page up';

  @override
  String get cmdParent => 'Parent folder';

  @override
  String get cmdPaste => 'Paste';

  @override
  String get cmdPermanent => 'Delete permanently';

  @override
  String get cmdPin => 'Pin or unpin folder';

  @override
  String get cmdPin1 => 'Pinned place 1';

  @override
  String get cmdPin2 => 'Pinned place 2';

  @override
  String get cmdPin3 => 'Pinned place 3';

  @override
  String get cmdPin4 => 'Pinned place 4';

  @override
  String get cmdPin5 => 'Pinned place 5';

  @override
  String get cmdPin6 => 'Pinned place 6';

  @override
  String get cmdPin7 => 'Pinned place 7';

  @override
  String get cmdPin8 => 'Pinned place 8';

  @override
  String get cmdPin9 => 'Pinned place 9';

  @override
  String get cmdPlacesLeft => 'Places on the left';

  @override
  String get cmdPlacesRight => 'Places on the right';

  @override
  String get cmdPreviousTab => 'Previous tab';

  @override
  String get cmdProperties => 'Properties';

  @override
  String get cmdQuit => 'Quit';

  @override
  String get cmdRangeDown => 'Select down';

  @override
  String get cmdRangeFirst => 'Select to start';

  @override
  String get cmdRangeLast => 'Select to end';

  @override
  String get cmdRangePageDown => 'Select a page down';

  @override
  String get cmdRangePageUp => 'Select a page up';

  @override
  String get cmdRangeUp => 'Select up';

  @override
  String get cmdReload => 'Reload';

  @override
  String get cmdRemovePattern => 'Deselect by pattern';

  @override
  String get cmdRename => 'Rename';

  @override
  String get cmdReveal => 'Show in folder';

  @override
  String get cmdRoot => 'Root folder';

  @override
  String get cmdSearch => 'Search';

  @override
  String get cmdSelect => 'Select and count folder size';

  @override
  String get cmdSettings => 'Settings';

  @override
  String get cmdStatus => 'Show status line';

  @override
  String get cmdSwap => 'Swap panels';

  @override
  String get cmdTabs => 'Show tabs';

  @override
  String get cmdTerminal => 'Terminal';

  @override
  String get cmdTrash => 'Move to trash';

  @override
  String get cmdUndo => 'Undo';

  @override
  String get cmdUnpack => 'Unpack';

  @override
  String get cmdUp => 'Move up';

  @override
  String get cmdView => 'View';

  @override
  String get cmdZoomIn => 'Larger text';

  @override
  String get cmdZoomOut => 'Smaller text';

  @override
  String get cmdZoomReset => 'Default text size';

  @override
  String get compareBoth => 'Both ways';

  @override
  String get compareChange => 'Action';

  @override
  String get compareChoose => 'Choose action';

  @override
  String get compareContent => 'Compare contents';

  @override
  String get compareDelete => 'Delete extras permanently';

  @override
  String get compareDifferent => 'Keep both unchanged';

  @override
  String compareEmpty(Object folder) {
    return '$folder is empty. Its disk may be disconnected.';
  }

  @override
  String get compareEqual => 'The folders are the same.';

  @override
  String get compareExtras => 'Extra files to the trash';

  @override
  String get compareFtp =>
      'This FTP server does not give exact times. Choose another connection.';

  @override
  String compareHint(Object remove, Object view) {
    return '← or → to copy, $remove to remove, $view to view';
  }

  @override
  String get compareIgnore => 'Leave out';

  @override
  String get compareIgnored =>
      'Some items were left out or could not be read. This folder will stay.';

  @override
  String get compareLeft => 'To the left';

  @override
  String get compareMismatch => 'The two items are of different types.';

  @override
  String get compareOffline =>
      'Comparison interrupted. Check the connection and try again.';

  @override
  String get compareOverlap =>
      'Choose two different folders. Neither can be inside the other.';

  @override
  String get comparePattern => 'Check the names to leave out.';

  @override
  String get comparePermanent => 'Delete for good';

  @override
  String compareProgress(Object count) {
    return 'Files checked: $count';
  }

  @override
  String compareReplace(Object count) {
    return 'Files to replace: $count';
  }

  @override
  String get compareResults =>
      'Open a folder in each panel. Search results cannot be compared.';

  @override
  String get compareRight => 'To the right';

  @override
  String compareSame(Object count) {
    return 'Same: $count';
  }

  @override
  String get compareSameFolder =>
      'Both panels show the same folder. Open a different folder in one panel.';

  @override
  String compareSelected(Object count) {
    return 'Selected: $count';
  }

  @override
  String get compareStart => 'Start';

  @override
  String get compareStopped => 'Comparison stopped. Compare again to continue.';

  @override
  String get compareSummary => 'Review changes';

  @override
  String get compareSwitch => 'Switch versions';

  @override
  String get compareTooLarge =>
      'Too many files. Compare smaller folders or leave out more names.';

  @override
  String get compareUpdate =>
      'Update EasyFile on both machines and compare again.';

  @override
  String get connAccess => 'Allow paired machines to access files';

  @override
  String get connAccessShort => 'Remote access';

  @override
  String get connAdd => 'Add connection';

  @override
  String get connAddress => 'Address';

  @override
  String get connAppSettings => 'App settings';

  @override
  String get connBackground =>
      'Android restricts EasyFile in the background. Access ends shortly after you leave the app. Allow background activity in the app settings.';

  @override
  String get connBusy =>
      'A job is using this connection. Cancel the job first.';

  @override
  String get connCode => 'Pairing code';

  @override
  String get connCodeHint =>
      'Keep this window open and enter the code on the other machine.';

  @override
  String get connConnecting => 'Connecting…';

  @override
  String get connCopied => 'Code copied';

  @override
  String get connCopy => 'Copy code';

  @override
  String get connDevices => 'Paired machines';

  @override
  String get connDisconnect => 'Disconnect';

  @override
  String get connEdit => 'Edit connection';

  @override
  String get connEmpty => 'No connections yet';

  @override
  String connExpires(Object time) {
    return 'Valid until $time';
  }

  @override
  String get connFingerprint => 'Fingerprint';

  @override
  String get connFullPath => 'Begin with a slash, for example /srv.';

  @override
  String get connHidePassword => 'Hide password';

  @override
  String get connHome => 'Starting folder';

  @override
  String get connHosts => 'SSH hosts';

  @override
  String get connKey => 'Private key file';

  @override
  String get connLastSeen => 'Last connected';

  @override
  String get connName => 'Machine name';

  @override
  String get connNewCode => 'Show pairing code';

  @override
  String get connNewKey =>
      'The machine has a new key. If you changed it there, enter a new pairing code. Otherwise it may be a different machine.';

  @override
  String get connNoAddress =>
      'Enter an address such as nas.local or 192.168.1.20.';

  @override
  String get connNoDevices => 'No machines paired';

  @override
  String get connNoHosts => 'No SSH hosts found';

  @override
  String get connOffline => 'Offline';

  @override
  String get connOnline => 'Connected';

  @override
  String get connPairHint =>
      'On the other machine run easyfile-backend pair, or open EasyFile → Access from other machines.';

  @override
  String get connPaired => 'Paired';

  @override
  String get connPassword => 'Password';

  @override
  String get connRemove => 'Remove';

  @override
  String connRemoveQuestion(Object name) {
    return 'Remove the connection “$name”?';
  }

  @override
  String get connRevoke => 'Revoke access';

  @override
  String get connRevokeAll => 'Revoke all and change the key';

  @override
  String get connRevokeAllQuestion =>
      'All machines lose access and this one gets a new key. Use it when one of them was lost or stolen. Then pair the others again.';

  @override
  String connRevokeQuestion(Object name) {
    return 'Revoke access for “$name”?';
  }

  @override
  String get connSavePassword => 'Save password';

  @override
  String get connShowPassword => 'Show password';

  @override
  String get connStopCode => 'Cancel code';

  @override
  String get connTrust => 'Trust this key';

  @override
  String get connUseTls => 'Only with encryption (TLS)';

  @override
  String get connUser => 'User';

  @override
  String get connValidCode =>
      'Enter 16 letters or digits without I, O, 0 or 1.';

  @override
  String get dialogBusy => 'The last operation has not finished yet.';

  @override
  String get dialogCancel => 'Cancel';

  @override
  String get dialogChanged =>
      'The file or folder changed. Check it before trying again.';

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
  String get dialogError => 'Operation failed';

  @override
  String get dialogExists => 'An item with that name already exists.';

  @override
  String get dialogInvalid => 'Check the name and path.';

  @override
  String get dialogLoading => 'Loading…';

  @override
  String get dialogMounted => 'A disk is mounted here. Unmount it first.';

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
  String get dialogTooLarge => 'Too many files. Select fewer and try again.';

  @override
  String get dialogUnauthorized => 'Pair this machine before connecting.';

  @override
  String get dialogUncertain =>
      'EasyFile could not find out whether the other machine did this job. Check the files before you start it again.';

  @override
  String get dialogUnfinished =>
      'Not deleted. An earlier job did not finish everything with these files.';

  @override
  String get dialogUnknownHost =>
      'Check the server fingerprint before connecting.';

  @override
  String get dialogUnsupported => 'This operation is unavailable here.';

  @override
  String get dialogUpdate => 'Update EasyFile and try again.';

  @override
  String get dialogWrongCode =>
      'The code is incorrect, has expired or belongs to a different machine. Check the address and code.';

  @override
  String get jobAll => 'For all';

  @override
  String get jobAnswer => 'Resolve conflicts';

  @override
  String get jobApply => 'Apply';

  @override
  String get jobAsking => 'Waiting for your decision';

  @override
  String get jobCancelled => 'Cancelled';

  @override
  String jobConflictLimit(Object shown, Object total) {
    return 'Showing $shown of $total. “For all” also applies to unlisted files.';
  }

  @override
  String get jobConflicts => 'Conflicts';

  @override
  String get jobDest => 'Destination';

  @override
  String get jobDone => 'Finished';

  @override
  String get jobEmpty => 'No jobs';

  @override
  String get jobErrors => 'Errors';

  @override
  String jobException(Object count) {
    return 'Individual choices: $count';
  }

  @override
  String get jobFailed => 'Failed';

  @override
  String get jobFiles => 'Files';

  @override
  String get jobFlushing => 'Writing to the disk';

  @override
  String get jobForget => 'Dismiss';

  @override
  String get jobForgetAll => 'Dismiss finished';

  @override
  String get jobFrom => 'From';

  @override
  String get jobInstructions => '1–4 for this file, Shift+1–4 for all';

  @override
  String get jobKeep => 'Keep both';

  @override
  String get jobMachine => 'Running on';

  @override
  String get jobNewer => 'If newer';

  @override
  String get jobOverwrite => 'Replace';

  @override
  String get jobPause => 'Pause';

  @override
  String get jobPaused => 'Paused';

  @override
  String get jobPeer => 'the other machine';

  @override
  String get jobReset => 'Reset choices';

  @override
  String get jobResume => 'Resume';

  @override
  String get jobRunning => 'Running';

  @override
  String get jobScanning => 'Scanning';

  @override
  String get jobSkip => 'Skip';

  @override
  String get jobSource => 'Source';

  @override
  String get jobStop => 'Cancel job';

  @override
  String jobSummary(Object count) {
    return 'Items: $count';
  }

  @override
  String get jobSync => 'Synchronize';

  @override
  String jobTime(Object time) {
    return '$time left';
  }

  @override
  String get jobTo => 'To';

  @override
  String jobUndo(Object operation) {
    return 'Undo: $operation';
  }

  @override
  String jobWaiting(Object machine) {
    return 'Waiting for $machine';
  }

  @override
  String get jobWaitingDisk => 'Waiting for the disk or folder';

  @override
  String get jobWaitingTurn => 'Waiting for an earlier job';

  @override
  String opAlways(Object type) {
    return 'Always open $type with this program';
  }

  @override
  String get opArchive => 'Archive name';

  @override
  String get opArchiveFormat => 'Choose .zip, .tar.gz or .tar.zst.';

  @override
  String get opBinEmpty => 'The trash is empty.';

  @override
  String get opChange => 'Change';

  @override
  String get opContents => 'Contents';

  @override
  String get opCount => 'Counting…';

  @override
  String get opCreate => 'Create';

  @override
  String get opDefault => 'Default program';

  @override
  String get opDefaultMark => 'Default';

  @override
  String get opDeletePrompt => 'Delete permanently? This cannot be undone.';

  @override
  String get opDeleted => 'Deleted';

  @override
  String get opEmptyBin => 'Empty trash';

  @override
  String get opEmptyPrompt => 'Delete everything in the trash permanently?';

  @override
  String get opExecute => 'Execute';

  @override
  String get opGroup => 'Group';

  @override
  String get opInvalidName => 'Enter a name without a slash.';

  @override
  String get opInvalidTarget => 'Enter /path or connection:/path.';

  @override
  String get opLink => 'Link target';

  @override
  String get opLocal => 'This machine';

  @override
  String get opName => 'Name';

  @override
  String get opNone => 'None';

  @override
  String get opOthers => 'Others';

  @override
  String get opOwner => 'Owner';

  @override
  String get opPermissions => 'Permissions';

  @override
  String get opPlace => 'Location';

  @override
  String get opRead => 'Read';

  @override
  String get opRestore => 'Restore';

  @override
  String get opSave => 'Save';

  @override
  String opSelection(Object dirs, Object files) {
    return 'Files: $files · Folders: $dirs';
  }

  @override
  String get opStop => 'Stop';

  @override
  String get opTarget => 'Destination folder';

  @override
  String get opText => 'Containing text';

  @override
  String get opTrashPrompt => 'Move to trash?';

  @override
  String get opType => 'Type';

  @override
  String get opUndoEmpty => 'There is nothing to undo.';

  @override
  String get opWrite => 'Write';

  @override
  String get panelAccess => 'Allow access to files';

  @override
  String get panelBadPath => 'Enter an absolute path or a connection and path.';

  @override
  String get panelChoose => 'Choose a place';

  @override
  String get panelConnect => 'Connect';

  @override
  String get panelEmpty => 'Empty folder';

  @override
  String get panelExt => 'Ext';

  @override
  String get panelFileSystem => 'File system';

  @override
  String get panelFolder => '<DIR>';

  @override
  String get panelHistory => 'Command history';

  @override
  String get panelHome => 'Home';

  @override
  String get panelKeyAdd => 'Add shortcut';

  @override
  String get panelKeyAssign => 'Press the new shortcut';

  @override
  String get panelKeyFilter => 'Filter commands or keys';

  @override
  String panelKeyRemove(Object key) {
    return 'Remove $key';
  }

  @override
  String get panelKeyReplace => 'Reassign';

  @override
  String get panelKeyReset => 'Restore defaults';

  @override
  String panelKeyUse(Object keys, Object name) {
    return '$keys is assigned to “$name”. Reassign it?';
  }

  @override
  String get panelLeft => 'Left';

  @override
  String panelLine(Object line) {
    return 'Line $line';
  }

  @override
  String get panelLocationCopied => 'Location copied to clipboard';

  @override
  String get panelMaximize => 'Maximize';

  @override
  String get panelMinimize => 'Minimize';

  @override
  String get panelModified => 'Modified';

  @override
  String get panelMore => 'More places';

  @override
  String get panelName => 'Name';

  @override
  String get panelNoMatch => 'No match';

  @override
  String get panelNoPlaces => 'No places yet';

  @override
  String panelOffline(Object name) {
    return '$name is offline';
  }

  @override
  String get panelPath => 'Path';

  @override
  String get panelPattern => 'File name pattern';

  @override
  String get panelPermission =>
      'EasyFile needs access to all files to browse folders and copy, move or delete files you choose.';

  @override
  String get panelResize => 'Resize column';

  @override
  String get panelRestore => 'Restore';

  @override
  String get panelResults => 'Search results';

  @override
  String get panelRight => 'Right';

  @override
  String get panelRunning => 'Searching…';

  @override
  String panelSelected(
    Object count,
    Object selected,
    Object size,
    Object total,
  ) {
    return '$selected out of $count, $size out of $total';
  }

  @override
  String panelShortSpace(Object free, Object percent) {
    return '$free free ($percent%)';
  }

  @override
  String get panelSize => 'Size';

  @override
  String panelSpace(Object free, Object mount, Object percent, Object total) {
    return '$free free out of $total ($percent%) on $mount';
  }

  @override
  String get panelStart => 'Start backend';

  @override
  String get panelStorage => 'Storage';

  @override
  String get prefChooseEditor => 'Ask the first time';

  @override
  String get prefConfirmTrash => 'Ask before moving files to the trash';

  @override
  String get prefDisplay => 'Display';

  @override
  String get prefEditor => 'Text editor';

  @override
  String get prefPermanent => 'Delete permanently instead of moving to trash';

  @override
  String get prefQueue =>
      'Run jobs one after another (otherwise at the same time)';

  @override
  String get prefRemoveEditor => 'Clear editor choice';

  @override
  String get prefTerminal => 'Terminal program';

  @override
  String get prefZoom => 'Text size';

  @override
  String get programEditor => 'Choose a text editor';

  @override
  String get programFilter => 'Filter programs';

  @override
  String get programNone => 'No programs found';

  @override
  String get searchAll => 'All files and folders';

  @override
  String get searchAnyTime => 'Any time';

  @override
  String get searchArchives => 'Archives';

  @override
  String get searchBetween => 'Between dates';

  @override
  String get searchCase => 'Match case';

  @override
  String get searchDateError => 'Enter a date such as 2026-12-29.';

  @override
  String get searchDocuments => 'Documents';

  @override
  String get searchFolders => 'Folders';

  @override
  String get searchFrom => 'From';

  @override
  String get searchImages => 'Images';

  @override
  String get searchKind => 'Kind';

  @override
  String get searchMonth => 'Last 30 days';

  @override
  String get searchPatternHint => '*.txt \"my notes*\" | draft*';

  @override
  String get searchRangeError => 'The end must be at least the start.';

  @override
  String get searchRegexp => 'Regular expression';

  @override
  String get searchSizeError => 'Enter a size such as 500 k, 1.5 GB or 2 GiB.';

  @override
  String get searchSizeFrom => 'Minimum size';

  @override
  String get searchSizeTo => 'Maximum size';

  @override
  String get searchSound => 'Sound';

  @override
  String get searchSubfolders => 'Include subfolders';

  @override
  String get searchText => 'Text files';

  @override
  String get searchTo => 'To';

  @override
  String get searchToday => 'Today';

  @override
  String get searchVideo => 'Video';

  @override
  String get searchWeek => 'Last 7 days';

  @override
  String get searchWhere => 'Search in';

  @override
  String get searchWords => 'Whole words';

  @override
  String get searchYear => 'This year';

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
  String get viewerMode => 'Encoding and hexadecimal view';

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
