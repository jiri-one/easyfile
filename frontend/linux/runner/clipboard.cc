#include "desktop.h"

static GdkAtom gnome() {
  return gdk_atom_intern_static_string("x-special/gnome-copied-files");
}

enum Target { FILES, URIS, TEXT };

static void provide(GtkClipboard*, GtkSelectionData* data, guint type,
                    gpointer owner) {
  auto* args =
      static_cast<FlValue*>(g_object_get_data(G_OBJECT(owner), "files"));
  auto* paths = fl_value_lookup_string(args, "paths");
  const bool cut = fl_value_get_bool(fl_value_lookup_string(args, "cut"));
  g_autoptr(GString) text = g_string_new(nullptr);
  if (type == FILES) g_string_append(text, cut ? "cut\n" : "copy\n");
  for (size_t i = 0; i < fl_value_get_length(paths); ++i) {
    auto* path = fl_value_get_list_value(paths, i);
    if (i) g_string_append(text, type == URIS ? "\r\n" : "\n");
    if (type == TEXT) {
      g_autofree char* name = file_bytes(path);
      g_autofree char* display = g_utf8_make_valid(name, -1);
      g_string_append(text, display);
    } else {
      g_autofree char* uri = file_uri(path);
      if (uri) g_string_append(text, uri);
    }
  }
  if (type == TEXT) {
    gtk_selection_data_set_text(data, text->str, text->len);
  } else {
    if (type == URIS) g_string_append(text, "\r\n");
    gtk_selection_data_set(data, gtk_selection_data_get_target(data), 8,
                           reinterpret_cast<guchar*>(text->str), text->len);
  }
}

static void clear(GtkClipboard*, gpointer owner) {
  g_object_set_data(G_OBJECT(owner), "files", nullptr);
}

void copy_files(GtkWindow* window, FlMethodCall* call) {
  auto* clipboard = gtk_clipboard_get(GDK_SELECTION_CLIPBOARD);
  g_autoptr(GtkTargetList) list = gtk_target_list_new(nullptr, 0);
  gtk_target_list_add(list, gnome(), 0, FILES);
  gtk_target_list_add_uri_targets(list, URIS);
  gtk_target_list_add_text_targets(list, TEXT);
  int count;
  auto* table = gtk_target_table_new_from_list(list, &count);
  bool ok = gtk_clipboard_set_with_owner(clipboard, table, count, provide,
                                         clear, G_OBJECT(window));
  gtk_target_table_free(table, count);
  if (!ok) {
    fl_method_call_respond_error(call, "clipboard", "Clipboard busy", nullptr,
                                 nullptr);
    return;
  }
  g_object_set_data_full(
      G_OBJECT(window), "files", fl_value_ref(fl_method_call_get_args(call)),
      [](gpointer p) { fl_value_unref(static_cast<FlValue*>(p)); });
  gtk_clipboard_set_can_store(clipboard, nullptr, 0);
  fl_method_call_respond_success(call, nullptr, nullptr);
}

static void receive(FlMethodCall* call, gchar** uris, bool cut) {
  g_autoptr(FlValue) paths = fl_value_new_list();
  for (auto** uri = uris; uri && *uri; ++uri) {
    g_autofree char* hostname = nullptr;
    g_autofree char* path = g_filename_from_uri(*uri, &hostname, nullptr);
    if (!path || (hostname && *hostname &&
                  g_ascii_strcasecmp(hostname, "localhost") != 0))
      continue;
    fl_value_append_take(paths, file_path(path));
  }
  g_autoptr(FlValue) result = nullptr;
  if (fl_value_get_length(paths)) {
    result = fl_value_new_map();
    fl_value_set_string_take(result, "cut", fl_value_new_bool(cut));
    fl_value_set_string(result, "paths", paths);
  }
  fl_method_call_respond_success(call, result, nullptr);
  g_object_unref(call);
}

static void receive_uris(GtkClipboard*, gchar** uris, gpointer data) {
  receive(FL_METHOD_CALL(data), uris, false);
}

static void receive_gnome(GtkClipboard* clipboard, GtkSelectionData* selection,
                          gpointer data) {
  gint size;
  const auto* bytes = gtk_selection_data_get_data_with_length(selection, &size);
  if (size > 0) {
    g_autofree char* text =
        g_strndup(reinterpret_cast<const char*>(bytes), size);
    auto* newline = strchr(text, '\n');
    if (newline) {
      *newline++ = 0;
      g_strchomp(text);
      if (g_str_equal(text, "cut") || g_str_equal(text, "copy")) {
        g_auto(GStrv) uris = g_uri_list_extract_uris(newline);
        receive(FL_METHOD_CALL(data), uris, g_str_equal(text, "cut"));
        return;
      }
    }
  }
  gtk_clipboard_request_uris(clipboard, receive_uris, data);
}

void paste_files(GtkWindow* window, FlMethodCall* call) {
  auto* clipboard = gtk_clipboard_get(GDK_SELECTION_CLIPBOARD);
  if (gtk_clipboard_get_owner(clipboard) == G_OBJECT(window)) {
    g_autoptr(FlValue) owned = fl_value_new_map();
    fl_value_set_string_take(owned, "owned", fl_value_new_bool(true));
    fl_method_call_respond_success(call, owned, nullptr);
  } else {
    gtk_clipboard_request_contents(clipboard, gnome(), receive_gnome,
                                   g_object_ref(call));
  }
}
