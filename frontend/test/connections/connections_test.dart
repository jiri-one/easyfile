import 'package:easyfile/backend/models.dart';
import 'package:easyfile/connections/connections.dart';
import 'package:easyfile/connections/editor.dart';
import 'package:easyfile/connections/places.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart' hide ConnectionState;

import '../operations/harness.dart';
import '../window/screen.dart' show press;

const nas = Connection(
  id: 'nas',
  name: 'Storage',
  kind: ConnectionKind.easyfile,
  address: 'nas',
  path: '/data',
);

Device device(String id) => Device.fromJson({
  'id': id,
  'name': 'Device $id',
  'paired': 1700000000000000000,
  'seen': 0,
});

class _Client extends FakeClient {
  final replies = <BackendError>[];
  final attempts =
      <({String? code, String? password, bool save, String? hostKey})>[];
  Connection? stored;
  Object? refusal;
  String? removed;
  String? disconnected;
  String? revoked;
  int stopped = 0;
  void Function(Connection)? saved;
  BackendSettings current = const BackendSettings(name: 'PC', listen: false);

  @override
  Future<Connection> connect(
    String id, {
    String? code,
    String? password,
    bool save = false,
    String? hostKey,
  }) async {
    attempts.add((
      code: code,
      password: password,
      save: save,
      hostKey: hostKey,
    ));
    if (replies.isNotEmpty) throw replies.removeAt(0);
    return nas;
  }

  @override
  Future<Connection> addConnection(Connection connection) async {
    if (refusal case final error?) throw error;
    stored = connection;
    return nas;
  }

  @override
  Future<Connection> saveConnection(Connection connection) async {
    saved?.call(connection);
    return addConnection(connection);
  }

  @override
  Future<List<Place>> places([String fs = local]) async => [];

  @override
  Future<void> disconnect(String id) async => disconnected = id;

  @override
  Future<void> removeConnection(String id) async {
    if (refusal case final error?) throw error;
    removed = id;
  }

  @override
  Future<List<SshHost>> sshHosts() async => [
    (alias: 'office', address: 'nas:2222', user: 'test', keyFile: '/keys/test'),
  ];

  @override
  Future<BackendSettings> settings() async => current;

  @override
  Future<BackendSettings> saveSettings(BackendSettings settings) async =>
      current = settings;

  @override
  Future<List<Device>> devices() async => [device('old')];

  @override
  Future<Pairing> startPairing() async => Pairing.fromJson({
    'code': 'KD7F-M2QX-9RTA-5HJK',
    'addresses': ['nas:13279'],
    'expires':
        DateTime.now().add(const Duration(minutes: 10)).microsecondsSinceEpoch *
        1000,
  });

  @override
  Future<void> stopPairing() async => stopped++;

  @override
  Future<void> removeDevice(String id) async => revoked = id;

  @override
  Future<void> removeDevices() async => revoked = 'all';
}

void main() {
  late _Client client;
  late Live backend;
  setUp(() {
    client = _Client();
    backend = Live(client);
  });

  testWidgets(
    'a pasted code accepts spacing and dashes and opens the saved location',
    (tester) async {
      final context = await mount(tester, backend);
      final location = showConnections(context);
      await tester.pumpAndSettle();
      await tester.tap(find.text('Add connection'));
      await tester.pumpAndSettle();
      await tester.enterText(find.byType(TextField).first, 'nas');
      await tester.enterText(
        find.byType(TextField).at(1),
        ' kd7f m2qx-9rtA5hjk ',
      );
      await tester.testTextInput.receiveAction(TextInputAction.done);
      await tester.pumpAndSettle();
      expect(client.stored!.address, 'nas');
      expect(client.stored!.kind, ConnectionKind.easyfile);
      expect(client.attempts.single.code, 'KD7FM2QX9RTA5HJK');
      expect(await location, const Location('/data', fs: 'nas'));
    },
  );

  testWidgets('a refused form shows why above the keyboard', (tester) async {
    tester.view.physicalSize = const Size(384, 420);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    client.refusal = const BackendError(ErrorCode.invalid, 'address');
    final context = await mount(tester, backend);
    showConnections(context);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Add connection'));
    await tester.pumpAndSettle();
    final connect = find.text('Connect');
    await tester.tap(connect);
    await tester.pumpAndSettle();
    final hint = find.textContaining('Enter an address').hitTestable();
    expect(hint, findsOneWidget);
    await tester.enterText(find.byType(TextField).first, 'nas:x');
    await tester.tap(connect);
    await tester.pumpAndSettle();
    expect(hint, findsOneWidget);
    client.refusal = const BackendError(ErrorCode.internal, 'disk');
    await tester.tap(connect);
    await tester.pumpAndSettle();
    expect(find.textContaining('disk').hitTestable(), findsOneWidget);
  });

  testWidgets(
    'invalid codes stay local and wrong codes explain machine mismatch',
    (tester) async {
      client.replies.addAll([
        const BackendError(ErrorCode.needsCode, ''),
        const BackendError(ErrorCode.wrongCode, ''),
      ]);
      final context = await mount(tester, backend);
      final success = connectTo(context, nas);
      await tester.pumpAndSettle();
      expect(
        tester.widget<TextField>(find.byType(TextField)).obscureText,
        isFalse,
      );
      expect(find.byIcon(Icons.visibility_outlined), findsNothing);
      await tester.enterText(find.byType(TextField), 'IO01-M2QX-9RTA-5HJK');
      await tester.testTextInput.receiveAction(TextInputAction.done);
      await tester.pumpAndSettle();
      expect(client.attempts, hasLength(1));
      expect(find.textContaining('without I'), findsOneWidget);
      await tester.enterText(find.byType(TextField), 'KD7F-M2QX-9RTA-5HJK');
      await tester.testTextInput.receiveAction(TextInputAction.done);
      await tester.pumpAndSettle();
      expect(find.textContaining('different machine'), findsOneWidget);
      await tester.sendKeyEvent(LogicalKeyboardKey.escape);
      await tester.pumpAndSettle();
      expect(await success, isFalse);
    },
  );

  testWidgets(
    'unknown host requires consent before the password can be saved',
    (tester) async {
      client.replies.addAll([
        const BackendError(ErrorCode.unknownHost, 'SHA256:example'),
        const BackendError(ErrorCode.needsPassword, ''),
      ]);
      final context = await mount(tester, backend);
      final success = connectTo(context, nas);
      await tester.pumpAndSettle();
      expect(find.textContaining('SHA256:example'), findsOneWidget);
      expect(client.attempts.single.save, isFalse);
      await tester.tap(find.text('Trust this key'));
      await tester.pumpAndSettle();
      expect(client.attempts.last.hostKey, 'SHA256:example');
      final field = find.byType(TextField);
      TextField password() => tester.widget<TextField>(field);
      expect(password().obscureText, isTrue);
      await tester.tap(find.text('Save password'));
      await tester.enterText(field, 'test-only');
      const caret = TextSelection.collapsed(offset: 4);
      password().controller!.selection = caret;
      await tester.pumpAndSettle();
      final size = tester.getSize(field);
      await tester.tap(find.byTooltip('Show password'));
      await tester.pumpAndSettle();
      expect(password().obscureText, isFalse);
      expect(password().controller!.text, 'test-only');
      expect(password().controller!.selection, caret);
      expect(password().focusNode!.hasPrimaryFocus, isTrue);
      expect(tester.testTextInput.isVisible, isTrue);
      expect(tester.getSize(field), size);
      await tester.tap(find.byTooltip('Hide password'));
      await tester.pumpAndSettle();
      expect(password().obscureText, isTrue);
      await press(tester, LogicalKeyboardKey.tab);
      await press(tester, LogicalKeyboardKey.enter);
      expect(password().obscureText, isFalse);
      await press(tester, LogicalKeyboardKey.space);
      expect(password().obscureText, isTrue);
      expect(client.attempts, hasLength(2));
      await tester.showKeyboard(field);
      await tester.testTextInput.receiveAction(TextInputAction.done);
      await tester.pumpAndSettle();
      expect(await success, isTrue);
      expect(client.attempts.last.save, isTrue);
      expect(client.attempts.last.password, 'test-only');
    },
  );

  testWidgets('a machine with a new key needs a new code', (tester) async {
    client.replies.add(const BackendError(ErrorCode.hostKeyChanged, ''));
    final context = await mount(tester, backend);
    final success = connectTo(context, nas);
    await tester.pumpAndSettle();
    expect(find.textContaining('has a new key'), findsOneWidget);
    await tester.enterText(find.byType(TextField), 'KD7F-M2QX-9RTA-5HJK');
    await tester.tap(find.text('Connect'));
    await tester.pumpAndSettle();
    expect(client.attempts.last.code, 'KD7FM2QX9RTA5HJK');
    expect(await success, isTrue);
  });

  testWidgets('a changed host key blocks continuing', (tester) async {
    client.replies.add(const BackendError(ErrorCode.hostKeyChanged, ''));
    final context = await mount(tester, backend);
    final success = connectTo(
      context,
      const Connection(
        id: 'office',
        name: 'Office',
        kind: ConnectionKind.sftp,
        address: 'office',
      ),
    );
    await tester.pumpAndSettle();
    expect(find.textContaining('has changed'), findsOneWidget);
    expect(find.text('Trust this key'), findsNothing);
    expect(find.text('Connect'), findsNothing);
    await tester.tap(find.text('Close'));
    await tester.pumpAndSettle();
    expect(await success, isFalse);
  });

  testWidgets(
    'uses SSH host details and preserves explicit TLS when editing FTP',
    (tester) async {
      final context = await mount(tester, backend);
      showConnections(context);
      await tester.pumpAndSettle();
      await tester.tap(find.text('Add connection'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('SSH / SFTP'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('SSH hosts'));
      await tester.pumpAndSettle();
      await tester.tap(find.textContaining('office ·'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Connect'));
      await tester.pumpAndSettle();
      expect(client.stored!.keyFile, '/keys/test');
      expect(client.stored!.address, 'nas:2222');
      expect(client.stored!.user, 'test');
      backend.connections = [
        const Connection(
          id: 'ftp',
          name: 'FTP',
          kind: ConnectionKind.ftp,
          address: 'ftps://nas',
        ),
      ];
      showConnections(context);
      await tester.pumpAndSettle();
      await tester.tap(find.byTooltip('Edit connection'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Save'));
      await tester.pumpAndSettle();
      expect(client.stored!.address, 'ftps://nas');
      expect(client.stored!.id, 'ftp');
      expect(client.stored!.keyFile, isEmpty);
    },
  );

  testWidgets(
    'a place edited from the list of places leads to its new folder',
    (tester) async {
      Connection archive(String address, String path) => Connection(
        id: 'archive',
        name: 'Archive',
        kind: ConnectionKind.ftp,
        address: address,
        path: path,
        state: ConnectionState.online,
      );
      backend.connections = [archive('old.invalid', '/old')];
      client.saved = (_) =>
          backend.connections = [archive('new.invalid', '/new')];
      final context = await mount(tester, backend);
      final chosen = chooseStart(context);
      await tester.pumpAndSettle();
      await tester.tap(find.text('Connections'));
      await tester.pumpAndSettle();
      await tester.tap(find.byTooltip('Edit connection'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Save'));
      await tester.pumpAndSettle();
      await tester.sendKeyEvent(LogicalKeyboardKey.escape);
      await tester.pumpAndSettle();
      expect(find.text('old.invalid'), findsNothing);

      // Another client can edit it even while the list is open.
      backend.connections = [archive('third.invalid', '/third')];
      await tester.tap(find.text('new.invalid'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('third.invalid'));
      expect(await chosen, const Location('/third', fs: 'archive'));
    },
  );

  testWidgets('every failed attempt scrolls to what is wrong', (tester) async {
    tester.view.physicalSize = const Size(360, 420);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final context = await mount(tester, backend);
    editConnection(context, nas);
    await tester.pumpAndSettle();
    final fields = find.byType(TextField);
    await tester.ensureVisible(fields.last);
    await tester.enterText(fields.last, 'relative');
    final wrong = find.text('Begin with a slash, for example /srv.');
    for (var attempt = 0; attempt < 2; attempt++) {
      await tester.ensureVisible(fields.first);
      await tester.pumpAndSettle();
      await tester.tap(find.text('Save'));
      await tester.pumpAndSettle();
      expect(wrong.hitTestable(), findsOneWidget);
    }
  });

  testWidgets('disconnect and confirmed removal use connection IDs', (
    tester,
  ) async {
    backend.connections = [
      const Connection(
        id: 'ftp',
        name: 'FTP',
        kind: ConnectionKind.ftp,
        address: 'nas',
        state: ConnectionState.online,
      ),
    ];
    final context = await mount(tester, backend);
    showConnections(context);
    await tester.pumpAndSettle();
    final disconnect = tester.getCenter(find.byTooltip('Disconnect'));
    expect(
      disconnect.dy,
      lessThan(tester.getBottomLeft(find.textContaining('nas · Connected')).dy),
    );
    expect(disconnect.dx, greaterThan(tester.getTopRight(find.text('FTP')).dx));
    await tester.tap(find.byTooltip('Disconnect'));
    await tester.pumpAndSettle();
    expect(client.disconnected, 'ftp');
    Future<void> remove() async {
      await tester.tap(find.byTooltip('Remove'));
      await tester.pumpAndSettle();
      expect(client.removed, isNull);
      await tester.tap(find.text('Remove').last);
      await tester.pumpAndSettle();
    }

    client.refusal = const BackendError(ErrorCode.invalid, '');
    await remove();
    expect(find.textContaining('A job is using this'), findsOneWidget);
    await tester.tap(find.text('Close'));
    await tester.pumpAndSettle();
    client.refusal = null;
    await remove();
    expect(client.removed, 'ftp');
  });

  testWidgets('remote access rechecks background restrictions on return', (
    tester,
  ) async {
    final host = FakeHost()..restricted = true;
    final context = await mount(tester, backend, host: host);
    showAccess(context);
    await tester.pumpAndSettle();
    expect(find.textContaining('Access ends shortly'), findsOneWidget);
    await tester.tap(find.text('App settings'));
    await tester.pumpAndSettle();
    expect(host.settingsOpened, isTrue);
    tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.inactive);
    host.restricted = false;
    tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.resumed);
    await tester.pumpAndSettle();
    expect(find.text('App settings'), findsNothing);
    expect(find.textContaining('Access ends shortly'), findsNothing);
  });

  testWidgets(
    'access displays and copies one grouped code, handles pairing and revokes by ID',
    (tester) async {
      final host = FakeHost();
      final context = await mount(tester, backend, host: host);
      showAccess(context);
      await tester.pumpAndSettle();
      expect(find.text('Show pairing code'), findsNothing);
      await tester.tap(find.textContaining('Allow paired'));
      await tester.pumpAndSettle();
      expect(client.current.listen, isTrue);
      await tester.tap(find.text('Show pairing code'));
      await tester.pumpAndSettle();
      expect(find.text('KD7F'), findsOneWidget);
      expect(find.text('5HJK'), findsOneWidget);
      await tester.tap(find.text('Copy code'));
      await tester.pumpAndSettle();
      expect(host.copied, 'KD7F-M2QX-9RTA-5HJK');
      backend.paired.add(device('new'));
      await tester.pumpAndSettle();
      expect(find.text('Device new'), findsOneWidget);
      expect(find.text('KD7F'), findsNothing);
      await tester.tap(find.byTooltip('Revoke access').first);
      await tester.pumpAndSettle();
      await tester.tap(find.text('Revoke access').last);
      await tester.pumpAndSettle();
      expect(client.revoked, 'old');
      await tester.tap(find.text('Show pairing code'));
      await tester.pumpAndSettle();
      await tester.ensureVisible(find.text('Revoke all and change the key'));
      await tester.tap(find.text('Revoke all and change the key'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Revoke all and change the key').last);
      await tester.pumpAndSettle();
      expect(client.revoked, 'all');
      expect(find.text('No machines paired'), findsOneWidget);
      expect(find.text('KD7F'), findsNothing);
      await tester.tap(find.text('Show pairing code'));
      await tester.pumpAndSettle();
      await tester.pump(const Duration(minutes: 11));
      expect(find.text('KD7F'), findsNothing);
      await tester.tap(find.text('Show pairing code'));
      await tester.pumpAndSettle();
      await tester.sendKeyEvent(LogicalKeyboardKey.escape);
      await tester.pumpAndSettle();
      expect(client.stopped, 1);
    },
  );
}
