import 'package:flutter/widgets.dart';

import '../backend/models.dart';

export 'transfer.dart' show deleteFiles, transferFiles;
export 'jobs.dart' show JobsIndicator, showJobs;

Future<Location?> createFolder(BuildContext context, Location parent) =>
    throw UnimplementedError();

Future<Location?> createTextFile(BuildContext context, Location parent) =>
    throw UnimplementedError();

Future<void> packFiles(
  BuildContext context,
  List<FileRef> files,
  Location target,
) => throw UnimplementedError();

Future<void> unpackFiles(
  BuildContext context,
  List<FileRef> archives,
  Location target,
) => throw UnimplementedError();

Future<void> showProperties(BuildContext context, List<FileRef> files) =>
    throw UnimplementedError();

Future<void> openWith(BuildContext context, List<FileRef> files) =>
    throw UnimplementedError();

/// Returns the found file that the user wants to go to.
Future<Location?> searchFiles(BuildContext context, Location folder) =>
    throw UnimplementedError();

Future<void> showTrash(BuildContext context, String fs) =>
    throw UnimplementedError();
