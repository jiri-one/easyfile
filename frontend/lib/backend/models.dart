import 'package:flutter/foundation.dart';

typedef Json = Map<String, dynamic>;

List<T> _list<T>(Object? values, T Function(Json) read) => [
  for (final value in values as List? ?? const []) read(value as Json),
];

const local = 'local';
const peer = 'peer';

@immutable
class Location {
  const Location(this.path, {this.fs = local});

  Location.fromJson(Json json)
    : path = json['path'] as String,
      fs = json['fs'] as String? ?? local;

  final String fs;
  final String path;

  /// Android lets nobody look above a storage.
  static final _storage = RegExp(
    r'^/storage/(emulated/\d+|[0-9A-Fa-f-]{9,})(?=/|$)',
  );

  bool get isLocal => fs == local;
  Location get root => Location(_storage.stringMatch(path) ?? '/', fs: fs);
  bool get isRoot => this == root;
  String get name =>
      path == '/' ? path : path.substring(path.lastIndexOf('/') + 1);

  Location get parent {
    final slash = path.lastIndexOf('/');
    return Location(slash <= 0 ? '/' : path.substring(0, slash), fs: fs);
  }

  Location child(String name) =>
      Location(path == '/' ? '/$name' : '$path/$name', fs: fs);

  Json toJson() => {'fs': fs, 'path': path};

  @override
  bool operator ==(Object other) =>
      other is Location && other.fs == fs && other.path == path;

  @override
  int get hashCode => Object.hash(fs, path);

  @override
  String toString() => '$fs:$path';
}

/// A file as a panel shows it.
typedef FileRef = ({Location location, Entry entry});

enum EntryKind { file, dir, link, other }

@immutable
class Entry {
  const Entry({
    required this.name,
    required this.kind,
    this.size = 0,
    this.modified = 0,
    this.mode = 0,
    this.target,
    this.targetKind,
  });

  Entry.fromJson(Json json)
    : name = json['name'] as String,
      kind = EntryKind.values.byName(json['kind'] as String),
      size = json['size'] as int,
      modified = json['modified'] as int,
      mode = json['mode'] as int,
      target = json['target'] as String?,
      targetKind = switch (json['targetKind']) {
        final String kind => EntryKind.values.byName(kind),
        _ => null,
      };

  final String name;
  final EntryKind kind;
  final int size;
  final int modified;
  final int mode;
  final String? target;

  /// What a link points at, null when it is broken.
  final EntryKind? targetKind;

  Object get _fields => (name, kind, size, modified, mode, target, targetKind);
  @override
  bool operator ==(Object other) => other is Entry && other._fields == _fields;
  @override
  int get hashCode => _fields.hashCode;

  bool get isFolder => (targetKind ?? kind) == EntryKind.dir;
  bool get isHidden => name.startsWith('.');
  DateTime get modifiedTime =>
      DateTime.fromMicrosecondsSinceEpoch(modified ~/ 1000);
}

@immutable
class Space {
  const Space({
    required this.mount,
    required this.type,
    required this.free,
    required this.total,
  });

  Space.fromJson(Json json)
    : mount = json['mount'] as String,
      type = json['type'] as String,
      free = json['free'] as int,
      total = json['total'] as int;

  final String mount;
  final String type;
  final int free;
  final int total;

  Object get _fields => (mount, type, free, total);
  @override
  bool operator ==(Object other) => other is Space && other._fields == _fields;
  @override
  int get hashCode => _fields.hashCode;
}

class Listing {
  const Listing({required this.path, required this.entries, this.space});

  Listing.fromJson(Json json)
    : path = json['path'] as String,
      entries = _list(json['entries'], Entry.fromJson),
      space = switch (json['space']) {
        final Json space => Space.fromJson(space),
        _ => null,
      };

  final String path;
  final List<Entry> entries;
  final Space? space;
}

class Details {
  Details.fromJson(Json json)
    : entry = Entry.fromJson(json['entry'] as Json),
      owner = json['owner'] as String,
      group = json['group'] as String;

  final Entry entry;
  final String owner;
  final String group;
}

class TreeSize {
  TreeSize.fromJson(Json json)
    : files = json['files'] as int,
      dirs = json['dirs'] as int,
      bytes = json['bytes'] as int,
      modified = json['modified'] as int?;

  final int files;
  final int dirs;
  final int bytes;
  final int? modified;

  Json toJson() => {
    'files': files,
    'dirs': dirs,
    'bytes': bytes,
    'modified': ?modified,
  };
}

enum PlaceKind { home, root, disk, removable, network, storage }

class Place {
  Place.fromJson(Json json)
    : path = json['path'] as String,
      kind = PlaceKind.values.byName(json['kind'] as String);

  final String path;
  final PlaceKind kind;
}

class Info {
  Info.fromJson(Json json)
    : name = json['name'] as String,
      version = json['version'] as String,
      api = json['api'] as int,
      os = json['os'] as String,
      home = json['home'] as String,
      listening = json['listening'] as bool;

  final String name;
  final String version;
  final int api;
  final String os;
  final String home;
  final bool listening;
}

class BackendSettings {
  const BackendSettings({required this.name, required this.listen});

  BackendSettings.fromJson(Json json)
    : name = json['name'] as String,
      listen = json['listen'] as bool;

  final String name;
  final bool listen;

  Json toJson() => {'name': name, 'listen': listen};
}

enum ErrorCode {
  invalid,
  unauthorized,
  denied,
  notFound('not_found'),
  exists,
  changed,
  notEmpty('not_empty'),
  mounted,
  noTrash('no_trash'),
  busy,
  unfinished,
  tooLarge('too_large'),
  unsupported,
  noSpace('no_space'),
  offline,
  needsCode('needs_code'),
  wrongCode('wrong_code'),
  needsPassword('needs_password'),
  unknownHost('unknown_host'),
  hostKeyChanged('host_key_changed'),
  updateNeeded('update_needed'),
  internal;

  const ErrorCode([this._wire]);

  factory ErrorCode.parse(String wire) => values.firstWhere(
    (code) => (code._wire ?? code.name) == wire,
    orElse: () => internal,
  );

  final String? _wire;
}

class BackendError implements Exception {
  const BackendError(this.code, this.message, [this.path]);

  BackendError.fromJson(Json json)
    : code = ErrorCode.parse(json['code'] as String),
      message = json['message'] as String,
      path = json['path'] as String?;

  final ErrorCode code;
  final String message;
  final String? path;

  @override
  String toString() => path == null ? message : '$path: $message';
}

enum JobKind { copy, move, trash, delete, pack, unpack, sync }

enum JobState {
  scanning,
  asking,
  running,
  waiting,
  paused,
  done,
  failed,
  cancelled;

  bool get isFinished => index >= done.index;
}

enum Resolution { ask, overwrite, newer, skip, rename }

class Seen {
  const Seen(this.source, {this.dest, this.tree});

  final Entry source;
  final Entry? dest;
  final TreeSize? tree;

  static Json _version(Entry entry) => {
    'kind': entry.kind.name,
    'size': entry.size,
    'modified': entry.modified,
    'target': ?entry.target,
  };

  Json toJson() => {
    'source': _version(source),
    if (dest case final entry?) 'dest': _version(entry),
    'tree': ?tree?.toJson(),
  };
}

class JobSpec {
  const JobSpec({
    required this.kind,
    required this.sources,
    this.dest,
    this.name,
    this.conflicts = Resolution.ask,
    this.base,
    this.leaveOut = '',
    this.seen = const {},
  });

  final JobKind kind;
  final List<Location> sources;
  final Location? dest;
  final String? name;
  final Resolution conflicts;
  final Location? base;
  final String leaveOut;
  final Map<String, Seen> seen;

  Json toJson() => {
    'kind': kind.name,
    'sources': [for (final source in sources) source.toJson()],
    'dest': ?dest?.toJson(),
    if (base != null) ...{
      'base': base!.toJson(),
      if (kind == JobKind.sync) 'leaveOut': leaveOut,
      'seen': seen.map((path, item) => MapEntry(path, item.toJson())),
    } else if (dest != null) ...{
      'name': ?name,
      'conflicts': conflicts.name,
    },
  };
}

class Conflict {
  Conflict.fromJson(Json json)
    : path = json['path'] as String,
      source = Entry.fromJson(json['source'] as Json),
      dest = Entry.fromJson(json['dest'] as Json);

  final String path;
  final Entry source;
  final Entry dest;
}

typedef Progress = ({int done, int total});

Progress _progress(Object? json) => switch (json) {
  {'done': final int done, 'total': final int total} => (
    done: done,
    total: total,
  ),
  _ => (done: 0, total: 0),
};

class Job {
  Job.fromJson(Json json, {Job? previous})
    : id = json['id'] as String,
      kind = JobKind.values.byName(json['kind'] as String),
      undo = json['undo'] as String?,
      state = JobState.values.byName(json['state'] as String),
      machine = json['machine'] as String,
      base = json['base'] == null
          ? null
          : Location.fromJson(json['base'] as Json),
      sources = json['sources'] == null
          ? previous?.sources ?? const []
          : _list(json['sources'], Location.fromJson),
      dest = switch (json['dest']) {
        final Json dest => Location.fromJson(dest),
        _ => null,
      },
      files = _progress(json['files']),
      bytes = _progress(json['bytes']),
      speed = json['speed'] as int,
      flushing = json['flushing'] as bool? ?? false,
      skipped = json['skipped'] == true,
      current = json['current'] as String,
      started = json['started'] as int,
      finished = json['finished'] as int,
      conflicts = _list(json['conflicts'], Conflict.fromJson),
      _conflictCount = json['conflictCount'] as int? ?? 0,
      errors = _list(json['errors'], BackendError.fromJson),
      errorCount = json['errorCount'] as int;

  final String id;
  final JobKind kind;
  final String? undo;
  final JobState state;
  final String machine;
  final Location? base;
  final List<Location> sources;
  final Location? dest;
  final Progress files;
  final Progress bytes;
  final int speed;
  final bool flushing;
  final bool skipped;
  bool get waitingForTurn => state == JobState.waiting && errors.isEmpty;
  final String current;
  final int started;
  final int finished;
  final List<Conflict> conflicts;
  final int _conflictCount;
  int get conflictCount =>
      _conflictCount > 0 ? _conflictCount : conflicts.length;
  final List<BackendError> errors;
  final int errorCount;
}

enum ConnectionKind { easyfile, sftp, ftp }

enum ConnectionState { offline, connecting, online }

class Connection {
  const Connection({
    this.id = '',
    required this.name,
    required this.kind,
    required this.address,
    this.user = '',
    this.path = '',
    this.keyFile = '',
    this.state = ConnectionState.offline,
    this.error,
  });

  Connection.fromJson(Json json)
    : id = json['id'] as String,
      name = json['name'] as String,
      kind = ConnectionKind.values.byName(json['kind'] as String),
      address = json['address'] as String,
      user = json['user'] as String,
      path = json['path'] as String,
      keyFile = json['keyFile'] as String,
      state = ConnectionState.values.byName(json['state'] as String),
      error = switch (json['error']) {
        final Json error => BackendError.fromJson(error),
        _ => null,
      };

  final String id;
  final String name;
  final ConnectionKind kind;
  final String address;
  final String user;
  final String path;
  final String keyFile;
  final ConnectionState state;
  final BackendError? error;

  Json toJson() => {
    'id': id,
    'name': name,
    'kind': kind.name,
    'address': address,
    'user': user,
    'path': path,
    'keyFile': keyFile,
  };
}

typedef SshHost = ({String alias, String address, String user, String keyFile});

class Pairing {
  Pairing.fromJson(Json json)
    : code = json['code'] as String,
      expires = json['expires'] as int,
      addresses = (json['addresses'] as List).cast<String>();

  final String code;
  final int expires;
  final List<String> addresses;
}

class Device {
  Device.fromJson(Json json)
    : id = json['id'] as String,
      name = json['name'] as String,
      paired = json['paired'] as int,
      seen = json['seen'] as int;

  final String id;
  final String name;
  final int paired;
  final int seen;
}

class Trashed {
  Trashed.fromJson(Json json)
    : id = json['id'] as String,
      name = json['name'] as String,
      path = json['path'] as String,
      deleted = json['deleted'] as int,
      size = json['size'] as int,
      kind = EntryKind.values.byName(json['kind'] as String);

  final String id;
  final String name;
  final String path;
  final int deleted;
  final int size;
  final EntryKind kind;
}

typedef Undo = ({String kind, int count});

typedef Found = ({
  String path,
  Entry entry,
  int? line,
  int? offset,
  String? text,
});

/// What a name or a line of text must match, see docs/api.md.
@immutable
class TextMatch {
  const TextMatch(
    this.pattern, {
    this.regexp = false,
    this.matchCase = false,
    this.words = false,
  });

  final String pattern;
  final bool regexp;
  final bool matchCase;
  final bool words;

  Json toJson() => {
    'pattern': pattern,
    'regexp': regexp,
    'matchCase': matchCase,
    'words': words,
  };
}

/// Limits of a size in bytes or a time in nanoseconds, 0 when there is none.
typedef Limits = ({int min, int max});

@immutable
class SearchQuery {
  const SearchQuery(
    this.folder, {
    this.name = const TextMatch(''),
    this.text = const TextMatch(''),
    this.kind,
    this.extensions = const [],
    this.size = (min: 0, max: 0),
    this.modified = (min: 0, max: 0),
    this.hidden = false,
    this.subfolders = true,
  });

  final Location folder;
  final TextMatch name;
  final TextMatch text;
  final EntryKind? kind;
  final List<String> extensions;
  final Limits size;
  final Limits modified;
  final bool hidden;
  final bool subfolders;

  Json toJson() => {
    ...folder.toJson(),
    'name': name.toJson(),
    'text': text.toJson(),
    if (kind case final kind?) 'kind': kind.name,
    if (extensions.isNotEmpty) 'extensions': extensions,
    'size': {'min': size.min, 'max': size.max},
    'modified': {'min': modified.min, 'max': modified.max},
    'hidden': hidden,
    'subfolders': subfolders,
  };
}

class CompareQuery {
  const CompareQuery(
    this.left,
    this.right, {
    this.content = false,
    this.leaveOut = '',
  });

  final Location left;
  final Location right;
  final bool content;
  final String leaveOut;

  Json toJson() => {
    'left': left.toJson(),
    'right': right.toJson(),
    'content': content,
    'leaveOut': leaveOut,
  };
}

enum Side { left, right }

sealed class CompareEvent {
  const CompareEvent();

  factory CompareEvent.fromJson(Json json) => switch (json) {
    {
      'done': {
        'same': final int same,
        'left': final int left,
        'right': final int right,
      },
    } =>
      CompareDone(same: same, left: left, right: right),
    {'progress': {'files': final int files, 'bytes': final int bytes}} =>
      CompareProgress(files, bytes),
    {'path': final String path} => Difference(
      path,
      left: json['left'] == null ? null : Entry.fromJson(json['left'] as Json),
      right: json['right'] == null
          ? null
          : Entry.fromJson(json['right'] as Json),
      tree: json['tree'] == null
          ? null
          : TreeSize.fromJson(json['tree'] as Json),
      newer: json['newer'] == null
          ? null
          : Side.values.byName(json['newer'] as String),
      leftOut: json['leftOut'] == true,
      side: json['side'] == null
          ? null
          : Side.values.byName(json['side'] as String),
      error: json['error'] == null
          ? null
          : BackendError.fromJson(json['error'] as Json),
    ),
    _ => throw const FormatException('Invalid comparison'),
  };
}

class Difference extends CompareEvent {
  const Difference(
    this.path, {
    this.left,
    this.right,
    this.tree,
    this.newer,
    this.leftOut = false,
    this.side,
    this.error,
  });
  final String path;
  final Entry? left;
  final Entry? right;
  final TreeSize? tree;
  final Side? newer;
  final bool leftOut;
  final Side? side;
  final BackendError? error;

  bool get mismatched =>
      left != null && right != null && left!.kind != right!.kind;
}

class CompareProgress extends CompareEvent {
  const CompareProgress(this.files, this.bytes);
  final int files;
  final int bytes;
}

class CompareDone extends CompareEvent {
  const CompareDone({
    required this.same,
    required this.left,
    required this.right,
  });
  final int same;
  final int left;
  final int right;
}

sealed class BackendEvent {
  static BackendEvent? fromJson(
    Json json, {
    Map<String, Job> jobs = const {},
  }) => switch (json) {
    {'type': 'job', 'job': final Json job} => JobEvent(
      Job.fromJson(job, previous: jobs[job['id']]),
    ),
    {'type': 'job_removed', 'id': final String id} => JobRemoved(id),
    {'type': 'connection', 'connection': final Json connection} =>
      ConnectionEvent(Connection.fromJson(connection)),
    {'type': 'connection_removed', 'id': final String id} => ConnectionRemoved(
      id,
    ),
    {'type': 'changed', 'location': final Json location} => FolderChanged(
      Location.fromJson(location),
    ),
    {'type': 'paired', 'device': final Json device} => DevicePaired(
      Device.fromJson(device),
    ),
    _ => null,
  };
}

class JobEvent extends BackendEvent {
  JobEvent(this.job);
  final Job job;
}

class JobRemoved extends BackendEvent {
  JobRemoved(this.id);
  final String id;
}

class ConnectionEvent extends BackendEvent {
  ConnectionEvent(this.connection);
  final Connection connection;
}

class ConnectionRemoved extends BackendEvent {
  ConnectionRemoved(this.id);
  final String id;
}

class FolderChanged extends BackendEvent {
  FolderChanged(this.location);
  final Location location;
}

class DevicePaired extends BackendEvent {
  DevicePaired(this.device);
  final Device device;
}
