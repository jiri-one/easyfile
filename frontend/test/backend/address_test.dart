import 'package:easyfile/backend/address.dart';
import 'package:easyfile/backend/models.dart';
import 'package:flutter_test/flutter_test.dart';

import '../panels/fakes.dart';

void main() {
  late TestBackend backend;
  const here = Location('/home/user');
  const there = Location('/srv/films', fs: 'c1');

  setUp(() {
    backend = TestBackend(TestClient());
    for (final (id, name) in [('c1', 'NAS'), ('c2', 'Old'), ('c3', 'Old')]) {
      backend.peers[id] = Connection(
        id: id,
        name: name,
        kind: ConnectionKind.easyfile,
        address: id,
      );
    }
  });
  tearDown(() => backend.dispose());

  test('an address reads back as the same folder', () {
    for (final place in [
      here,
      there,
      const Location('/', fs: 'c1'),
      const Location('/a:/b', fs: 'c1'),
      const Location('/x', fs: 'c2'),
    ]) {
      expect(backend.locate(backend.address(place), place), place);
    }
    expect(backend.address(there), 'NAS:/srv/films');
    expect(backend.address(const Location('/x', fs: 'c3')), 'c3:/x');
    expect(backend.title(there), 'NAS: films');
  });

  test('without a machine an address stays on the one that is open', () {
    expect(backend.locate('/etc', there), const Location('/etc', fs: 'c1'));
    expect(
      backend.locate('../music/', there),
      const Location('/srv/music', fs: 'c1'),
    );
    expect(backend.locate('local:/etc', there), const Location('/etc'));
    expect(backend.locate('NAS:/etc', here), const Location('/etc', fs: 'c1'));
    expect(backend.locate('/a:/b', here), const Location('/a:/b'));
  });

  test('unknown and ambiguous machines are refused', () {
    for (final text in ['', 'Old:/x', 'nobody:/x', '/a\x00']) {
      expect(backend.locate(text, here), isNull);
    }
  });
}
