import 'dart:async';
import 'dart:convert';
import 'dart:io';
import 'dart:isolate';
import 'dart:typed_data';

import 'models.dart';

/// Talks to the backend of this machine over its Unix socket, see docs/api.md.
class BackendClient {
  BackendClient(String socket)
    : _http = HttpClient()
        ..connectionFactory = ((_, _, _) => Socket.startConnect(
          InternetAddress(socket, type: InternetAddressType.unix),
          0,
        ));

  final HttpClient _http;

  void close() => _http.close(force: true);

  Future<Info> info() async => Info.fromJson(await _get('info'));

  Future<BackendSettings> settings() async =>
      BackendSettings.fromJson(await _get('settings'));

  Future<BackendSettings> saveSettings(BackendSettings settings) async =>
      BackendSettings.fromJson(
        await _send('PUT', 'settings', settings.toJson()),
      );

  Future<List<Place>> places([String fs = local]) =>
      _getList('places', Place.fromJson, {'fs': fs});

  Future<Listing> list(Location folder, {Future<void>? abort}) async {
    final request = await _open('GET', 'list', folder.toQuery());
    final response = await _close(request, abort);
    return _listing(await _bytes(response, abort));
  }

  static Future<Listing> _listing(Uint8List bytes) async {
    Listing decode() => Listing.fromJson(_decoder.convert(bytes) as Json);
    if (bytes.length < 256 * 1024) return decode();
    return Isolate.run(decode);
  }

  Future<Details> stat(Location file) async =>
      Details.fromJson(await _get('stat', file.toQuery()));

  /// The errors of those of up to 1,024 [paths] that cannot be read.
  Future<Map<String, BackendError>> check(String fs, List<String> paths) async {
    final results = await _post('stats', {'fs': fs, 'paths': paths}) as List;
    return {
      for (final (i, path) in paths.indexed)
        if ((results[i] as Json)['error'] case final Json error)
          path: BackendError.fromJson(error),
    };
  }

  Future<TreeSize> size(Location folder, {Future<void>? abort}) async =>
      TreeSize.fromJson(await _get('size', folder.toQuery(), abort));

  /// The bytes from [start] up to [end], which is not included.
  Future<Uint8List> read(Location file, {int start = 0, int? end}) async {
    final request = await _open('GET', 'content', file.toQuery());
    if (start > 0 || end != null) {
      final last = end == null ? '' : '${end - 1}';
      request.headers.set(HttpHeaders.rangeHeader, 'bytes=$start-$last');
    }
    return _bytes(await _close(request));
  }

  Future<void> createFolder(Location folder) => _post('mkdir', folder.toJson());

  Future<void> createFile(Location file) => _post('create', file.toJson());

  Future<void> rename(Location from, String to, {bool replace = false}) =>
      _post('rename', {
        'fs': from.fs,
        'from': from.path,
        'to': to,
        'replace': replace,
      });

  Future<void> setMode(Location file, int mode) =>
      _post('attributes', {...file.toJson(), 'mode': mode});

  /// A path that programs on this machine can open.
  Future<String> localPath(Location file) async =>
      (await _post('localpath', file.toJson()) as Json)['path'] as String;

  Future<Job> start(JobSpec spec) async =>
      Job.fromJson(await _post('jobs', spec.toJson()) as Json);

  Future<void> pause(String job) => _post('jobs/$job/pause');
  Future<void> resume(String job) => _post('jobs/$job/resume');
  Future<void> cancel(String job) => _post('jobs/$job/cancel');
  Future<void> retry(String job) => _post('jobs/$job/retry');
  Future<void> forget(String job) => _send('DELETE', 'jobs/$job');

  Future<void> answer(
    String job,
    Resolution conflicts, [
    Map<String, Resolution> files = const {},
  ]) => _post('jobs/$job/answer', {
    'conflicts': conflicts.name,
    'files': {
      for (final MapEntry(:key, :value) in files.entries) key: value.name,
    },
  });

  Future<Undo?> undoable() async => switch (await _get('undo')) {
    {'kind': final String kind, 'count': final int count} => (
      kind: kind,
      count: count,
    ),
    _ => null,
  };

  Future<Job> undo() async => Job.fromJson(await _post('undo') as Json);

  Future<Connection> addConnection(Connection connection) async =>
      Connection.fromJson(
        await _post('connections', connection.toJson()) as Json,
      );

  Future<Connection> saveConnection(Connection connection) async =>
      Connection.fromJson(
        await _send('PUT', 'connections/${connection.id}', connection.toJson())
            as Json,
      );

  Future<void> removeConnection(String id) =>
      _send('DELETE', 'connections/$id');

  Future<Connection> connect(
    String id, {
    String? code,
    String? password,
    bool save = false,
    String? hostKey,
  }) async => Connection.fromJson(
    await _post('connections/$id/connect', {
      'code': ?code,
      'password': ?password,
      'save': save,
      'hostKey': ?hostKey,
    }) as Json,
  );

  Future<void> disconnect(String id) => _post('connections/$id/disconnect');

  Future<List<SshHost>> sshHosts() => _getList(
    'ssh-hosts',
    (json) => (
      alias: json['alias'] as String,
      address: json['address'] as String,
      user: json['user'] as String,
      keyFile: json['keyFile'] as String,
    ),
  );

  Future<Pairing> startPairing() async =>
      Pairing.fromJson(await _post('pairing') as Json);

  Future<void> stopPairing() => _send('DELETE', 'pairing');

  Future<List<Device>> devices() => _getList('devices', Device.fromJson);

  Future<void> removeDevice(String id) => _send('DELETE', 'devices/$id');

  Future<void> removeDevices() => _send('DELETE', 'devices');

  Future<List<Trashed>> trash([String fs = local]) =>
      _getList('trash', Trashed.fromJson, {'fs': fs});

  Future<void> restore(String fs, List<String> ids) =>
      _post('trash/restore', {'fs': fs, 'ids': ids});

  Future<void> deleteTrashed(String fs, List<String> ids) =>
      _post('trash/delete', {'fs': fs, 'ids': ids});

  Future<void> emptyTrash(String fs) => _post('trash/delete', {'fs': fs});

  Future<Stream<Json>> _lines(
    String path,
    Json query,
    Future<void>? abort,
  ) async {
    final request = await _open('POST', path);
    _write(request, _encoder.convert(query));
    final response = await _close(request, abort);
    return response
        .transform(utf8.decoder)
        .transform(const LineSplitter())
        .map((line) => jsonDecode(line) as Json);
  }

  Future<Stream<CompareEvent>> compare(
    CompareQuery query, {
    Future<void>? abort,
  }) async => (await _lines(
    'compare',
    query.toJson(),
    abort,
  )).map(CompareEvent.fromJson);

  Future<Stream<Found>> search(SearchQuery query, {Future<void>? abort}) async {
    return (await _lines('search', query.toJson(), abort))
        .where((json) => !json.containsKey('done'))
        .map(
          (json) => (
            path: json['path'] as String,
            entry: Entry.fromJson(json['entry'] as Json),
            line: json['line'] as int?,
            offset: json['offset'] as int?,
            text: json['text'] as String?,
          ),
        );
  }

  Future<WebSocket> events() async {
    try {
      return await WebSocket.connect(
        'ws://backend/v1/events',
        customClient: _http,
      );
    } on WebSocketException catch (error) {
      if (error.httpStatusCode != HttpStatus.notFound) rethrow;
      throw const BackendError(ErrorCode.updateNeeded, '');
    }
  }

  Future<dynamic> _get(
    String path, [
    Map<String, String>? query,
    Future<void>? abort,
  ]) async {
    final request = await _open('GET', path, query);
    return _read(await _close(request, abort), abort);
  }

  Future<List<T>> _getList<T>(
    String path,
    T Function(Json) read, [
    Map<String, String>? query,
  ]) async => [
    for (final json in await _get(path, query) as List) read(json as Json),
  ];

  Future<dynamic> _post(String path, [Object? body]) =>
      _send('POST', path, body);

  Future<dynamic> _send(String method, String path, [Object? body]) async {
    final bytes = body == null ? null : _encoder.convert(body);
    // The socket can close before the client sees the rejection.
    if (path == 'jobs' && bytes != null && bytes.length > 64 * 1024 * 1024) {
      throw const BackendError(ErrorCode.tooLarge, '');
    }
    final request = await _open(method, path);
    if (bytes != null) _write(request, bytes);
    return _read(await _close(request));
  }

  Future<HttpClientRequest> _open(
    String method,
    String path, [
    Map<String, String>? query,
  ]) => _http.openUrl(
    method,
    Uri(
      scheme: 'http',
      host: 'backend',
      path: '/v1/$path',
      queryParameters: query,
    ),
  );

  static final _encoder = JsonUtf8Encoder();

  void _write(HttpClientRequest request, List<int> bytes) => request
    ..headers.contentType = ContentType.json
    ..contentLength = bytes.length
    ..add(bytes);

  Future<HttpClientResponse> _close(
    HttpClientRequest request, [
    Future<void>? abort,
  ]) async {
    unawaited(abort?.then((_) => request.abort()));
    final response = await request.close();
    if (response.statusCode < 400) return response;
    Object? body;
    try {
      body = await _read(response, abort);
    } on FormatException {
      if (response.statusCode != HttpStatus.notFound) rethrow;
    }
    throw switch (body) {
      {'error': final Json error} => BackendError.fromJson(error),
      _ when response.statusCode == HttpStatus.notFound => const BackendError(
        ErrorCode.updateNeeded,
        '',
      ),
      _ => BackendError(ErrorCode.internal, 'HTTP ${response.statusCode}'),
    };
  }

  static final _decoder = const Utf8Decoder().fuse(const JsonDecoder());

  Future<Uint8List> _bytes(
    HttpClientResponse response, [
    Future<void>? abort,
  ]) async {
    final bytes = BytesBuilder(copy: false);
    final subscription = response.listen(bytes.add);
    final done = subscription.asFuture<void>();
    if (abort == null) {
      await done;
    } else {
      final cancelled = await Future.any([
        done.then((_) => false),
        abort.then((_) => true),
      ]);
      if (cancelled) {
        await subscription.cancel();
        throw const HttpException('Request cancelled');
      }
    }
    return bytes.takeBytes();
  }

  Future<dynamic> _read(
    HttpClientResponse response, [
    Future<void>? abort,
  ]) async {
    final bytes = await _bytes(response, abort);
    return bytes.isEmpty ? null : _decoder.convert(bytes);
  }
}

extension on Location {
  Map<String, String> toQuery() => {'fs': fs, 'path': path};
}
