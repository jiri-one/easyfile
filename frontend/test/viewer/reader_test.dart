import 'dart:convert';
import 'dart:typed_data';

import 'package:easyfile/backend/client.dart';
import 'package:easyfile/backend/models.dart';
import 'package:easyfile/viewer/reader.dart';
import 'package:flutter_test/flutter_test.dart';

class _Data implements BackendClient {
  _Data(this.bytes);
  final Uint8List bytes;
  int transferred = 0;

  FileReader open([int? size]) => FileReader(this, (
    location: const Location('/test', fs: 'nas'),
    entry: Entry(
      name: 'test',
      kind: EntryKind.file,
      size: size ?? bytes.length,
    ),
  ));

  @override
  Future<Uint8List> read(Location file, {int start = 0, int? end}) async {
    expect(file.fs, 'nas');
    transferred += end! - start;
    return start >= bytes.length
        ? (Uint8List(end - start)..fillRange(0, end - start, 97))
        : Uint8List.sublistView(bytes, start, end.clamp(start, bytes.length));
  }

  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

void main() {
  test(
    'reads both ends of a 5 GiB single line without traversing it',
    () async {
      final data = _Data(Uint8List(0));
      final reader = data.open(5 << 30);
      expect(await reader.detect(), ViewMode.utf8);
      final first = await reader.page(0, ViewMode.utf8, 80, 20);
      expect(first.first.text, 'a' * 80);
      expect(first.last.end, 1600);
      final last = await reader.page(
        reader.size,
        ViewMode.utf8,
        80,
        20,
        before: true,
      );
      expect(last.last.end, 5 << 30);
      expect(data.transferred, 2 * 65536);
    },
  );

  test('decodes Windows-1250 and matches accented words', () async {
    final reader = _Data(
      Uint8List.fromList([0x50, 0xf8, 0xed, 0x6c, 0x69, 0x9a, 13, 10, 10]),
    ).open();
    final mode = await reader.detect();
    expect(mode, ViewMode.windows1250);
    expect((await reader.page(0, mode, 6, 8)).map((l) => l.text), [
      'Příliš',
      '',
    ]);
    expect(await reader.find('říliš', 0, mode, () => false), 1);
    expect(await reader.find('猫', 0, mode, () => false), isNull);
  });

  test(
    'detects UTF-8 and searches across a split character in a long line',
    () async {
      final data = _Data(
        utf8.encode('${'x' * 65535}žluťoučký 🐈${'a' * 1048576}'),
      );
      final reader = data.open();
      final mode = await reader.detect();
      expect(mode, ViewMode.utf8);
      expect(await reader.find('žluťoučký', 0, mode, () => false), 65535);
      final page = await reader.page(65535, mode, 10, 2);
      expect(page.first.text, 'žluťoučký ');
      expect(page.last.text, '🐈aaaaaaaaa');
      expect(await reader.find('missing', 0, mode, () => true), isNull);
      expect(data.transferred, 131072);
    },
  );

  test('handles empty, shortened, binary and image content', () async {
    final empty = _Data(Uint8List(0)).open();
    expect(await empty.page(0, ViewMode.utf8, 80, 20), isEmpty);
    final reader = _Data(Uint8List.fromList([0, 0x20, 0x41, 0xff])).open(1024);
    expect(await reader.detect(), ViewMode.hex);
    expect(reader.size, 4);
    expect(
      (await reader.page(0, ViewMode.hex, 4, 1)).single.text,
      '00000000  00 20 41 ff  . A.',
    );
    expect(await _Data(utf8.encode('GIF89a')).open().detect(), ViewMode.image);
  });

  test('pages backwards by logical lines and strips CRLF', () async {
    final reader = _Data(utf8.encode('one\r\ntwo\nthree\nfour\n')).open();
    final last = await reader.page(
      reader.size,
      ViewMode.utf8,
      6,
      2,
      before: true,
    );
    expect(last.map((l) => l.text), ['three', 'four']);
    final previous = await reader.page(
      last.first.offset,
      ViewMode.utf8,
      6,
      2,
      before: true,
    );
    expect(previous.map((l) => l.text), ['one', 'two']);
  });
}
