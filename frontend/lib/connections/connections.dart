import 'package:flutter/widgets.dart';

import '../backend/models.dart';

/// Lists the connections, where they can be added, changed and removed.
/// Returns the place that the user wants to open.
Future<Location?> showConnections(BuildContext context) =>
    throw UnimplementedError();

/// Connects and asks for what the other side needs: a code, a password or the
/// consent to its key. Returns false when the user gave up.
Future<bool> connectTo(BuildContext context, Connection connection) =>
    throw UnimplementedError();

/// Access of other machines to this one: on or off, a pairing code, the paired
/// machines.
Future<void> showAccess(BuildContext context) => throw UnimplementedError();
