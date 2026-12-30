import 'package:easyfile/backend/address.dart';
import 'package:easyfile/backend/models.dart';
import 'package:easyfile/l10n/app_localizations_en.dart';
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
    expect(backend.title(AppLocalizationsEn(), there), 'NAS: films');
  });

  test('byte escapes preserve literal private characters and typed paths', () {
    expect(displayName('část/\u{10ff80}\u{10ffff}'), r'část/\x80\xff');
    expect(displayName('\u{10ff00}\u{10ff80}'), '\u{10ff80}');
    expect(displayName('\u{10ff00}\u{10ff00}'), '\u{10ff00}');
    const folder = Location('/\u{10ff80}/old', fs: 'c1');
    expect(backend.address(folder), r'NAS:/\x80/old');
    expect(backend.locate(backend.address(folder), folder), folder);
    expect(
      backend.locate(r'NAS:/\x80/new', folder),
      folder.parent.child('new'),
    );
    expect(
      backend.locate(r'NAS:/\x80', here),
      const Location(r'/\x80', fs: 'c1'),
    );
  });

  test('edits keep whole command escapes on either side of the change', () {
    const raw = 'cat \u{10ff80} and \u{10ff81}';
    expect(
      editedCommand(raw, r'cat \x80 or \x81'),
      'cat \u{10ff80} or \u{10ff81}',
    );
    expect(
      editedCommand(raw, r'cat \x88 and \x81'),
      'cat \\x88 and \u{10ff81}',
    );
    expect(
      editedCommand(raw, r'echo \x80 and \x81'),
      'echo \u{10ff80} and \u{10ff81}',
    );
  });

  test('a storage of Android is the top of its tree', () {
    const phone = Location('/storage/emulated/0', fs: 'c1');
    const card = Location('/storage/12AB-34CD');
    final t = AppLocalizationsEn();
    expect(phone.isRoot && card.isRoot, isTrue);
    expect(phone.child('Books').path, '/storage/emulated/0/Books');
    expect(phone.child('Books').child('a').root, phone);
    expect(card.child('Books').parent, card);
    expect(backend.title(t, phone), 'NAS: Storage');
    expect(backend.title(t, card), '12AB-34CD');
    for (final path in ['/storage', '/storage/emulated/0x', '/storage/x']) {
      expect(Location(path).root, const Location('/'));
    }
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
