import 'package:flutter/foundation.dart';

import '../backend/client.dart';
import '../backend/models.dart';
export 'native_host.dart' show createHost;

typedef FileType = ({String mime, String description});

typedef Program = ({String id, String name});

/// Files in the clipboard of the system. [cut] means that pasting moves them.
typedef ClipboardFiles = ({List<Location> files, bool cut});

typedef WindowState = ({bool maximized, bool fullScreen});

typedef DesktopFont = ({String family, double size});

/// What only the system under the app can do.
abstract interface class Host {
  /// Starts the backend of this machine unless it runs. Returns its socket.
  Future<String> startBackend();

  String get configFolder;

  ValueListenable<DesktopFont?> get font;

  /// Folders that the app was asked to open, at the start and later.
  Stream<String> get requestedFolders;

  FileType typeOf(Entry entry);

  /// Programs that say they can open the type, the default one first.
  Future<List<Program>> programsFor(String mime);

  Future<List<Program>> allPrograms();

  Future<void> setDefaultProgram(String mime, Program program);

  Future<void> open(
    BackendClient client,
    List<Location> files, {
    Program? program,
    bool edit = false,
  });

  /// Opens a terminal in [folder] and runs [command] in it. [connection] is
  /// the SFTP connection of the folder, null for this machine.
  Future<void> openTerminal(
    Location folder, {
    Connection? connection,
    String? command,
    String? terminal,
  });

  Future<void> copyText(String text);
  Future<void> copyFiles(BackendClient client, ClipboardFiles files);
  Future<ClipboardFiles?> pasteFiles();

  Stream<WindowState> get windowState;
  Future<void> minimizeWindow();
  Future<void> toggleMaximized();
  Future<void> toggleFullScreen();
  Future<void> dragWindow();
  Future<void> closeWindow();

  /// Android asks the user for access to all files. Always true elsewhere.
  Future<bool> hasStorageAccess();
  Future<void> requestStorageAccess();
  Future<bool> backgroundRestricted();
  Future<void> openAppSettings();
}
