import 'dart:async';
import 'dart:convert';
import 'dart:io' show WebSocket;

import 'package:easyfile/backend/backend.dart';
import 'package:easyfile/backend/models.dart';
import 'package:easyfile/compare/controller.dart';
import 'package:easyfile/panels/tabs.dart';
import 'package:flutter_test/flutter_test.dart';

import '../compare/fake.dart';
import '../panels/fakes.dart';

class _Events extends Fake implements WebSocket {
  final messages = StreamController<String>();

  void job(List<Location>? sources, {String state = 'running'}) => messages.add(
    jsonEncode({
      'type': 'job',
      'job': {
        'id': '1',
        'kind': 'sync',
        'state': state,
        'machine': local,
        'sources': sources,
        'speed': 0,
        'current': '',
        'started': 1,
        'finished': state == 'done' ? 2 : 0,
        'errorCount': 0,
      },
    }),
  );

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

class _Client extends CompareClient {
  late _Events socket;

  @override
  Future<WebSocket> events() async => socket = _Events();
}

void main() {
  testWidgets('a job can be forgotten before its start reply arrives', (
    tester,
  ) async {
    final client = _Client()..slowStart = Completer<void>();
    final backend = Backend(client);
    final controller = CompareController(
      backend,
      const CompareQuery(left, right),
    );
    addTearDown(backend.dispose);
    addTearDown(controller.dispose);
    unawaited(backend.start());
    await controller.compare();
    client.send([Difference('part', left: file('part')), done]);
    await tester.pump();
    final started = controller.start(controller.plan!);
    client.socket.messages.add(jsonEncode({'type': 'job_removed', 'id': '1'}));
    await tester.pump();
    expect(controller.finished, isFalse);
    client.slowStart!.complete();
    await started;
    expect(controller.finished, isTrue);
    controller.refresh();
    expect(client.comparisons, hasLength(2));
  });

  testWidgets('a job keeps its sources until a new list arrives', (
    tester,
  ) async {
    final client = _Client();
    final backend = Backend(client);
    addTearDown(backend.dispose);
    unawaited(backend.start());
    await tester.pump();
    final socket = client.socket;
    socket.job([const Location('/first')]);
    await tester.pump();
    final first = backend.jobs.single.sources;
    socket.job(null);
    await tester.pump();
    expect(backend.jobs.single.sources, same(first));
    socket.job([const Location('/retry')]);
    final finished = backend.finishedJobs.first;
    socket.job(null, state: 'done');
    await tester.pump();
    expect((await finished).sources, [const Location('/retry')]);
    socket.job([]);
    await tester.pump();
    expect(backend.jobs.single.sources, isEmpty);
  });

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
