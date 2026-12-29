import 'dart:async';
import 'dart:convert';
import 'dart:io' show WebSocket;

import 'package:easyfile/backend/backend.dart';
import 'package:easyfile/backend/models.dart';
import 'package:easyfile/panels/tabs.dart';
import 'package:flutter_test/flutter_test.dart';

import '../panels/fakes.dart';

class _Events extends Fake implements WebSocket {
  final messages = StreamController<String>();

  void announce(ConnectionState state) => messages.add(
    jsonEncode({
      'type': 'connection',
      'connection': {
        ...const Connection(
          id: 'nas',
          name: 'NAS',
          kind: ConnectionKind.easyfile,
          address: 'nas.invalid',
        ).toJson(),
        'state': state.name,
      },
    }),
  );

  @override
  StreamSubscription<dynamic> listen(
    void Function(dynamic)? onData, {
    Function? onError,
    void Function()? onDone,
    bool? cancelOnError,
  }) => messages.stream.listen(
    onData,
    onError: onError,
    onDone: onDone,
    cancelOnError: cancelOnError,
  );

  @override
  Future<void> close([int? code, String? reason]) => messages.close();

  @override
  void add(dynamic data) {}
}

class _Client extends TestClient {
  late _Events socket;

  @override
  Future<WebSocket> events() async => socket = _Events();
}

void main() {
  testWidgets('a restarted backend connects only places nobody closed', (
    tester,
  ) async {
    final client = _Client();
    final backend = Backend(client);
    final tabs = PanelTabs(
      backend,
      const Location('/share', fs: 'nas'),
      hidden: false,
    );
    addTearDown(() {
      tabs.dispose();
      backend.dispose();
    });
    Future<void> announce(ConnectionState state) {
      client.socket.announce(state);
      return tester.pump();
    }

    Future<void> restart() async {
      unawaited(client.socket.close());
      await tester.pump();
      await tester.pump(const Duration(seconds: 1));
      await announce(ConnectionState.offline);
    }

    unawaited(backend.start());
    await tester.pump();
    await announce(ConnectionState.online);
    await restart();
    expect(client.connected, ['nas']);

    await announce(ConnectionState.online);
    await announce(ConnectionState.offline);
    await restart();
    expect(client.connected, ['nas']);
  });
}
