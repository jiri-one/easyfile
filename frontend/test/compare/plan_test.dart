import 'package:easyfile/backend/models.dart';
import 'package:easyfile/compare/plan.dart';
import 'package:flutter_test/flutter_test.dart';

import '../panels/fakes.dart';
import 'fake.dart';

void main() {
  final a = file('x');
  final b = file('x', size: 15);
  final folder = dir('dir');
  final tree = TreeSize.fromJson({
    'files': 14,
    'dirs': 3,
    'bytes': 510,
    'modified': 9,
  });
  final onlyLeft = Difference('x', left: a);
  final onlyRight = Difference('y', right: b);
  final newerLeft = Difference('sub/x', left: a, right: b, newer: Side.left);
  final newerRight = Difference('x', left: a, right: b, newer: Side.right);
  final equalTime = Difference('x', left: a, right: b);
  final content = Difference('x', left: a, right: a);
  final mismatch = Difference('x', left: folder, right: b);
  final excluded = Difference('dir', left: folder, tree: tree, leftOut: true);
  final missingDir = Difference('dir', right: folder, tree: tree);
  const unreadable = Difference('x', error: BackendError(ErrorCode.denied, ''));
  const r = Change.right, l = Change.left, s = Change.skip, d = Change.remove;
  for (final (name, row, expected) in [
    ('new on left', onlyLeft, [r, r, r, s, d]),
    ('new on right', onlyRight, [l, s, d, l, l]),
    ('newer left', newerLeft, [r, r, r, s, s]),
    ('newer right', newerRight, [l, s, s, l, l]),
    ('different sizes', equalTime, [s, s, s, s, s]),
    ('different contents', content, [s, s, s, s, s]),
    ('different kinds', mismatch, [s, s, s, s, s]),
    ('unreadable', unreadable, [s, s, s, s, s]),
    ('excluded descendants', excluded, [r, r, r, s, s]),
    ('whole folder', missingDir, [l, s, d, l, l]),
  ]) {
    test(name, () {
      expect([
        proposal(row, Direction.both, false),
        for (final direction in [Direction.right, Direction.left])
          for (final extras in [false, true]) proposal(row, direction, extras),
      ], expected);
    });
  }

  test('manual decisions cannot override safety conditions', () {
    for (final row in [mismatch, unreadable]) {
      expect(Change.values.where((c) => allows(row, c)), [s]);
    }
    for (final row in [newerLeft, newerRight, equalTime, content]) {
      expect(Change.values.where((c) => allows(row, c)), [s, r, l]);
    }
    expect(Change.values.where((c) => allows(excluded, c)), [s, r]);
    expect(allows(Difference('dir', right: folder), d), isFalse);
    expect(Change.values.where((c) => allows(onlyRight, c)), [s, l, d]);
  });

  test('sync approves both versions of each replacement and no additions', () {
    const link = Entry(
      name: 'link',
      kind: EntryKind.link,
      target: 'old',
      modified: 15,
      size: 3,
    );
    const changed = Difference(
      'link',
      left: Entry(
        name: 'link',
        kind: EntryKind.link,
        target: 'new',
        modified: 18,
        size: 3,
      ),
      right: link,
    );
    final plan = Plan(
      const CompareQuery(left, right, leaveOut: '*.tmp'),
      done,
      [newerLeft, excluded, onlyRight, changed, unreadable],
      (row) => row == changed ? r : proposal(row, Direction.both, false),
      (_) => false,
    );
    expect(plan.skipped, 1);
    expect(plan.right.files, 16);
    expect(plan.right.bytes, 523);
    expect(plan.left.files, 1);
    expect(plan.jobs.first.toJson(), {
      'kind': 'sync',
      'base': left.toJson(),
      'dest': right.toJson(),
      'leaveOut': '*.tmp',
      'sources': [
        for (final path in ['sub/x', 'dir', 'link']) left.child(path).toJson(),
      ],
      'seen': {
        'sub/x': {
          'source': {'kind': 'file', 'size': 10, 'modified': 0},
          'dest': {'kind': 'file', 'size': 15, 'modified': 0},
        },
        'link': {
          'source': {
            'kind': 'link',
            'size': 3,
            'modified': 18,
            'target': 'new',
          },
          'dest': {'kind': 'link', 'size': 3, 'modified': 15, 'target': 'old'},
        },
      },
    });
    expect(plan.jobs.last.dest, left);
    expect(plan.jobs.last.sources, [right.child('y')]);
    expect(plan.jobs.last.toJson()['seen'], isEmpty);
  });

  test('each side removes only its reviewed files and folder counts', () {
    Plan remove(bool permanent) => Plan(
      const CompareQuery(left, right),
      done,
      [onlyLeft, onlyRight, missingDir],
      (_) => d,
      (folder) => folder == right && permanent,
    );
    final both = remove(false).jobs;
    expect(both.map((job) => job.kind), [JobKind.trash, JobKind.trash]);
    expect(both.first.toJson(), {
      'kind': 'trash',
      'base': left.toJson(),
      'sources': [left.child('x').toJson()],
      'seen': {
        'x': {
          'source': {'kind': 'file', 'size': 10, 'modified': 0},
        },
      },
    });
    final mixed = remove(true);
    expect(mixed.dangerous, isTrue);
    expect(mixed.jobs.map((spec) => spec.kind), [
      JobKind.trash,
      JobKind.delete,
    ]);
    expect(mixed.jobs.first.sources, [left.child('x')]);
    expect(mixed.jobs.last.toJson(), {
      'kind': 'delete',
      'base': right.toJson(),
      'sources': [right.child('y').toJson(), right.child('dir').toJson()],
      'seen': {
        'y': {
          'source': {'kind': 'file', 'size': 15, 'modified': 0},
        },
        'dir': {
          'source': {'kind': 'dir', 'size': 0, 'modified': 0},
          'tree': {'files': 14, 'dirs': 3, 'bytes': 510, 'modified': 9},
        },
      },
    });
  });

  test(
    'an empty opposite side or permanent removal requires a deliberate start',
    () {
      Plan removal(CompareDone counts, bool permanent) => Plan(
        const CompareQuery(left, right),
        counts,
        [missingDir],
        (_) => d,
        (folder) => folder == right && permanent,
      );
      final empty = removal(
        const CompareDone(same: 0, left: 0, right: 14),
        false,
      );
      expect(empty.empty, [left]);
      expect(empty.dangerous, isTrue);
      expect(empty.jobs.single.kind, JobKind.trash);
      expect(empty.jobs.single.sources, [right.child('dir')]);
      expect(removal(done, false).dangerous, isFalse);
      expect(removal(done, true).dangerous, isTrue);
      expect(removal(done, true).jobs.single.kind, JobKind.delete);
    },
  );
}
