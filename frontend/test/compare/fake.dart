import 'dart:async';
import 'dart:typed_data';

import 'package:easyfile/backend/models.dart';

import '../operations/harness.dart';
import '../panels/fakes.dart';

const left = Location('/left');
const right = Location('/right', fs: 'nas');
const done = CompareDone(same: 4, left: 6, right: 6);

class CompareClient extends TestClient {
  final comparisons = <CompareQuery>[];
  final streams = <StreamController<CompareEvent>>[];
  final starts = <JobSpec>[];
  final waits = <List<String>>[];
  final viewed = <Location>[];
  Object? failure;
  Object? startError;

  @override
  Future<Stream<CompareEvent>> compare(
    CompareQuery query, {
    Future<void>? abort,
  }) async {
    comparisons.add(query);
    if (failure case final error?) throw error;
    final events = StreamController<CompareEvent>();
    streams.add(events);
    return events.stream;
  }

  void send(List<CompareEvent> events) {
    events.forEach(streams.last.add);
    streams.last.close();
  }

  @override
  Future<Job> start(JobSpec spec, {List<String> after = const []}) async {
    starts.add(spec);
    waits.add([...after]);
    if (startError case final error?) throw error;
    await slowStart?.future;
    return job(JobState.running, id: starts.length.toString(), kind: spec.kind);
  }

  @override
  Future<Uint8List> read(Location file, {int start = 0, int? end}) {
    viewed.add(file);
    return super.read(file, start: start, end: end);
  }
}
