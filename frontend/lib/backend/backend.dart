import 'package:flutter/foundation.dart';

import 'client.dart';
import 'models.dart';

/// The live state of the backend of this machine: its jobs and connections.
/// Follows the events and connects again when the backend restarts.
class Backend extends ChangeNotifier {
  Backend(this.client);

  final BackendClient client;

  bool get online => throw UnimplementedError();

  /// The newest last.
  List<Job> get jobs => throw UnimplementedError();

  List<Connection> get connections => throw UnimplementedError();

  Connection? connection(String id) => throw UnimplementedError();

  /// Folders that should be read again.
  Stream<Location> get changes => throw UnimplementedError();

  Stream<Device> get pairedDevices => throw UnimplementedError();

  /// The folders the panels show.
  set watched(Set<Location> folders) => throw UnimplementedError();
}
