import 'dart:convert';
import 'dart:math';
import 'dart:typed_data';

import '../backend/client.dart';
import '../backend/models.dart';

enum ViewMode { utf8, windows1250, hex, image }

const _windows1250 =
    '€�‚�„…†‡�‰Š‹ŚŤŽŹ'
    '�‘’“”•–—�™š›śťžź'
    '\u00a0ˇ˘Ł¤Ą¦§¨©Ş«¬\u00ad®Ż'
    '°±˛ł´µ¶·¸ąş»Ľ˝ľż'
    'ŔÁÂĂÄĹĆÇČÉĘËĚÍÎĎ'
    'ĐŃŇÓÔŐÖ×ŘŮÚŰÜÝŢß'
    'ŕáâăäĺćçčéęëěíîď'
    'đńňóôőö÷řůúűüýţ˙';

String _decode(Uint8List bytes, ViewMode mode) {
  if (mode == ViewMode.windows1250) {
    return String.fromCharCodes(
      bytes.map((b) => b < 128 ? b : _windows1250.codeUnitAt(b - 128)),
    );
  }
  return utf8.decode(bytes, allowMalformed: true);
}

bool _continuation(int byte) => byte & 0xc0 == 0x80;

int _boundary(Uint8List bytes, int index) {
  while (index > 0 && index < bytes.length && _continuation(bytes[index])) {
    index--;
  }
  return index;
}

ViewMode detectMode(Uint8List bytes, {required bool complete}) {
  final header = String.fromCharCodes(bytes.take(12));
  if (header.startsWith('\x89PNG\r\n\x1a\n') ||
      header.startsWith('\xff\xd8\xff') ||
      header.startsWith('GIF87a') ||
      header.startsWith('GIF89a') ||
      (header.startsWith('RIFF') && header.endsWith('WEBP')) ||
      (header.startsWith('BM') && header.contains('\x00'))) {
    return ViewMode.image;
  }
  if (bytes.any((b) => b < 8 || b == 0x0b || (b > 13 && b < 27))) {
    return ViewMode.hex;
  }
  try {
    final end = complete || bytes.isEmpty
        ? bytes.length
        : _boundary(bytes, bytes.length - 1);
    utf8.decode(Uint8List.sublistView(bytes, 0, end));
    return ViewMode.utf8;
  } on FormatException {
    return ViewMode.windows1250;
  }
}

typedef Line = ({int offset, int end, String text});

class FileReader {
  FileReader(this.client, FileRef ref)
    : file = ref.location,
      size = ref.entry.size;

  final BackendClient client;
  final Location file;
  int size;
  static const _block = 64 * 1024;
  final _cache = <int, Uint8List>{};

  Future<void> refresh() async {
    size = (await client.stat(file)).entry.size;
    _cache.clear();
  }

  Future<Uint8List> _read(int start, int end) async {
    final result = BytesBuilder(copy: false);
    while (start < min(end, size)) {
      final base = start ~/ _block * _block;
      var bytes = _cache[base];
      if (bytes == null) {
        final limit = min(base + _block, size);
        bytes = await client.read(file, start: base, end: limit);
        if (bytes.length < limit - base) size = base + bytes.length;
        if (_cache.length >= 5) _cache.remove(_cache.keys.first);
        _cache[base] = bytes;
      }
      final last = min(base + bytes.length, end);
      if (last <= start) break;
      result.add(Uint8List.sublistView(bytes, start - base, last - base));
      start = last;
    }
    return result.takeBytes();
  }

  Future<ViewMode> detect() async {
    final bytes = await _read(0, _block);
    return detectMode(bytes, complete: bytes.length == size);
  }

  Future<int> lineStart(int offset) async {
    final start = max(0, offset - 4096);
    final bytes = await _read(start, offset);
    return start + bytes.lastIndexOf(10) + 1;
  }

  Future<List<Line>> page(
    int offset,
    ViewMode mode,
    int width,
    int rows, {
    bool before = false,
  }) async {
    final hex = mode == ViewMode.hex;
    final span = hex
        ? width * rows
        : min(4 * _block, (width * 4 + 2) * (rows + 1));
    final limit = before ? min(offset, size) : min(offset + span, size);
    var start = before ? max(0, limit - span) : offset;
    if (before && hex) start = (start + width - 1) ~/ width * width;
    final bytes = await _read(start, limit);
    final lines = <Line>[];
    var i = 0;
    if (before && !hex) {
      var breaks = 0;
      for (var j = bytes.length - 2; j >= 0; j--) {
        if (bytes[j] == 10 && ++breaks == rows) {
          i = j + 1;
          break;
        }
      }
    }
    if (mode == ViewMode.utf8) {
      while (i < bytes.length && _continuation(bytes[i])) {
        i++;
      }
    }
    while (i < bytes.length && (before || lines.length < rows)) {
      final first = i;
      String text;
      if (hex) {
        i = min(first + width, bytes.length);
        text = _hexLine(
          start + first,
          Uint8List.sublistView(bytes, first, i),
          width,
        );
      } else {
        var cols = 0;
        while (i < bytes.length && cols < width && bytes[i] != 10) {
          cols += bytes[i] == 9 ? 4 : 1;
          i++;
          if (mode == ViewMode.utf8) {
            while (i < bytes.length && _continuation(bytes[i])) {
              i++;
            }
          }
        }
        final last = i > first && bytes[i - 1] == 13 ? i - 1 : i;
        text = _decode(
          Uint8List.sublistView(bytes, first, last),
          mode,
        ).replaceAll('\t', '    ');
        if (i < bytes.length && bytes[i] == 13) i++;
        if (i < bytes.length && bytes[i] == 10) i++;
      }
      lines.add((offset: start + first, end: start + i, text: text));
    }
    return lines.length > rows ? lines.sublist(lines.length - rows) : lines;
  }

  Future<int?> find(
    String query,
    int start,
    ViewMode mode,
    bool Function() cancelled,
  ) async {
    if (mode == ViewMode.windows1250 &&
        query.runes.any(
          (r) => r >= 128 && !_windows1250.contains(String.fromCharCode(r)),
        )) {
      return null;
    }
    final needle = mode == ViewMode.windows1250
        ? query.codeUnits.map(
            (c) => c < 128
                ? c
                : _windows1250.indexOf(String.fromCharCode(c)) + 128,
          )
        : utf8.encode(query);
    final pattern = String.fromCharCodes(needle);
    if (pattern.isEmpty) return null;
    while (start < size && !cancelled()) {
      final bytes = await _read(start, start + _block + pattern.length - 1);
      final match = String.fromCharCodes(bytes).indexOf(pattern);
      if (match >= 0) return start + match;
      start += _block;
    }
    return null;
  }
}

String _hexLine(int offset, Uint8List bytes, int width) {
  final address = offset.toRadixString(16).padLeft(8, '0');
  final hex = bytes.map((b) => b.toRadixString(16).padLeft(2, '0')).join(' ');
  final ascii = String.fromCharCodes(
    bytes.map((b) => b >= 32 && b <= 126 ? b : 46),
  );
  return '$address  ${hex.padRight(width * 3)} $ascii';
}
