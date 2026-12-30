import '../backend/models.dart';

enum Direction { both, right, left }

enum Change { skip, right, left, remove }

bool allows(Difference row, Change change) {
  if (change == Change.skip) return true;
  if (row.error != null) return false;
  final a = row.left;
  final b = row.right;
  if (a == null && b == null) return false;
  if (a != null && b != null && (a.kind != b.kind || a.kind == EntryKind.dir)) {
    return false;
  }
  if ((a ?? b)!.kind == EntryKind.other) return false;
  return switch (change) {
    Change.right => a != null,
    Change.left => b != null,
    Change.remove => (a == null || b == null) && !row.leftOut,
    Change.skip => true,
  };
}

Change proposal(Difference row, Direction direction, bool removeExtras) {
  final candidate = row.left == null
      ? Change.left
      : row.right == null
      ? Change.right
      : switch (row.newer) {
          Side.left => Change.right,
          Side.right => Change.left,
          null => Change.skip,
        };
  if (!allows(row, candidate)) return Change.skip;
  if (direction == Direction.right && candidate == Change.left ||
      direction == Direction.left && candidate == Change.right) {
    return removeExtras && allows(row, Change.remove)
        ? Change.remove
        : Change.skip;
  }
  return candidate;
}

class Batch {
  Batch(this.kind, this.folder, [this.destination]);

  final JobKind kind;
  final Location folder;
  final Location? destination;
  final sources = <Location>[];
  final replace = <String, Entry>{};
  int files = 0;
  int folders = 0;
  int bytes = 0;

  void add(Difference row, Entry source, [Entry? target]) {
    sources.add(folder.child(row.path));
    if (target != null) replace[row.path] = target;
    files += row.tree?.files ?? 1;
    if (source.kind == EntryKind.dir) folders += 1 + (row.tree?.dirs ?? 0);
    bytes += row.tree?.bytes ?? source.size;
  }
}

class Plan {
  Plan(
    this.query,
    CompareDone done,
    Iterable<Difference> rows,
    Change Function(Difference) choice,
    bool Function(Location) permanent,
  ) {
    final a = query.left;
    final b = query.right;
    right = Batch(JobKind.sync, a, b);
    left = Batch(JobKind.sync, b, a);
    final fromLeft = Batch(permanent(a) ? JobKind.delete : JobKind.trash, a);
    final fromRight = Batch(permanent(b) ? JobKind.delete : JobKind.trash, b);
    for (final row in rows) {
      switch (choice(row)) {
        case Change.right:
          right.add(row, row.left!, row.right);
        case Change.left:
          left.add(row, row.right!, row.left);
        case Change.remove:
          if (row.left != null) {
            fromLeft.add(row, row.left!);
          } else {
            fromRight.add(row, row.right!);
          }
        case Change.skip:
          skipped++;
      }
    }
    removals = [
      for (final batch in [fromLeft, fromRight])
        if (batch.sources.isNotEmpty) batch,
    ];
    empty = [
      if (done.left == 0 && fromRight.sources.isNotEmpty) a,
      if (done.right == 0 && fromLeft.sources.isNotEmpty) b,
    ];
  }

  final CompareQuery query;
  late final Batch right;
  late final Batch left;
  late final List<Batch> removals;
  late final List<Location> empty;
  int skipped = 0;

  bool get dangerous =>
      empty.isNotEmpty || removals.any((b) => b.kind == JobKind.delete);
  late final jobs = <JobSpec>[
    for (final batch in [right, left])
      if (batch.sources.isNotEmpty)
        JobSpec(
          kind: JobKind.sync,
          sources: batch.sources,
          base: batch.folder,
          dest: batch.destination,
          leaveOut: query.leaveOut,
          replace: batch.replace,
        ),
    for (final kind in removals.map((batch) => batch.kind).toSet())
      JobSpec(
        kind: kind,
        sources: [
          for (final batch in removals)
            if (batch.kind == kind) ...batch.sources,
        ],
      ),
  ];
}
