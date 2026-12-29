import 'package:flutter/widgets.dart';

import '../backend/models.dart';

/// Asks for the target folder and starts the job. A single file or folder can
/// get a new name.
Future<void> transferFiles(
  BuildContext context,
  List<FileRef> files,
  Location target, {
  required bool move,
}) => throw UnimplementedError();

Future<void> deleteFiles(
  BuildContext context,
  List<FileRef> files, {
  required bool permanently,
}) => throw UnimplementedError();

/// Returns the new folder, so that the cursor can go to it.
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

Future<void> showJobs(BuildContext context) => throw UnimplementedError();

/// Progress of the running jobs for the header, nothing when there are none.
class JobsIndicator extends StatelessWidget {
  const JobsIndicator({super.key});

  @override
  Widget build(BuildContext context) => const SizedBox.shrink();
}
