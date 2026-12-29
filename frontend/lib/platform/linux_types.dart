import 'dart:convert';
import 'dart:ffi';

import '../backend/models.dart';
import 'host.dart';

typedef _String = Pointer<Uint8>;

class LinuxTypes {
  final _types = <String, FileType>{};
  final _descriptions = <String, String>{};

  // The cursor needs a synchronous answer, even on a cache miss.
  static final _gio = DynamicLibrary.open('libgio-2.0.so.0');
  static final _allocate = _gio
      .lookupFunction<_String Function(Size), _String Function(int)>(
        'g_malloc',
      );
  static final _free = _gio
      .lookupFunction<Void Function(_String), void Function(_String)>('g_free');
  static final _guess = _gio
      .lookupFunction<
        _String Function(_String, _String, Size, Pointer<Int>),
        _String Function(_String, _String, int, Pointer<Int>)
      >('g_content_type_guess');
  static final _describe = _gio
      .lookupFunction<_String Function(_String), _String Function(_String)>(
        'g_content_type_get_description',
      );

  static String _read(_String pointer) {
    var size = 0;
    while (pointer[size] != 0) {
      size++;
    }
    return utf8.decode(pointer.asTypedList(size));
  }

  FileType of(Entry entry) {
    final name = entry.isFolder ? '/' : entry.name;
    final cached = _types[name];
    if (cached != null) return cached;
    final bytes = utf8.encode(name);
    final input = _allocate(bytes.length + 1);
    try {
      input.asTypedList(bytes.length).setAll(0, bytes);
      input[bytes.length] = 0;
      final type = _guess(input, nullptr, 0, nullptr);
      final mime = _read(type);
      final description = _descriptions.putIfAbsent(mime, () {
        final text = _describe(type);
        final result = _read(text);
        _free(text);
        return result;
      });
      _free(type);
      if (_types.length >= 512) _types.remove(_types.keys.first);
      return _types[name] = (mime: mime, description: description);
    } finally {
      _free(input);
    }
  }
}
