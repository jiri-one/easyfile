#include "desktop.h"

FlValue* file_path(const char* bytes) {
  g_autoptr(GString) path = g_string_new(nullptr);
  while (*bytes) {
    gunichar c = g_utf8_get_char_validated(bytes, -1);
    if (c == (gunichar)-1 || c == (gunichar)-2) {
      c = 0x10ff00 + (guchar)*bytes++;
    } else {
      if (c >= 0x10ff00) g_string_append_unichar(path, 0x10ff00);
      bytes = g_utf8_next_char(bytes);
    }
    g_string_append_unichar(path, c);
  }
  return fl_value_new_string(path->str);
}

char* file_bytes(FlValue* path) {
  g_autoptr(GString) bytes = g_string_new(nullptr);
  bool quoted = false;
  for (auto* p = fl_value_get_string(path); *p; p = g_utf8_next_char(p)) {
    gunichar c = g_utf8_get_char(p);
    if (!quoted && c == 0x10ff00) {
      quoted = true;
      continue;
    }
    if (!quoted && c >= 0x10ff80 && c <= 0x10ffff) {
      g_string_append_c(bytes, c - 0x10ff00);
    } else {
      g_string_append_unichar(bytes, c);
    }
    quoted = false;
  }
  return g_string_free(g_steal_pointer(&bytes), FALSE);
}

char* file_uri(FlValue* path) {
  g_autofree char* bytes = file_bytes(path);
  return g_filename_to_uri(bytes, nullptr, nullptr);
}
