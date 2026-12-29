#include <gtk/gtk.h>

#define GNOME "x-special/gnome-copied-files"

static void provide(GtkClipboard* clipboard, GtkSelectionData* data, guint type,
                    gpointer uri) {
  g_autofree char* text =
      g_strdup_printf(type ? "cut\n%s" : "%s\r\n", (char*)uri);
  gtk_selection_data_set(data, gtk_selection_data_get_target(data), 8,
                         (guchar*)text, strlen(text));
}

int main(int argc, char** argv) {
  gtk_init(&argc, &argv);
  GtkClipboard* clipboard = gtk_clipboard_get(GDK_SELECTION_CLIPBOARD);
  g_autofree char* uri = g_filename_to_uri(argv[1], NULL, NULL);
  GtkTargetEntry target = {"text/uri-list", 0, 0};
  if (argc == 2) {
    g_autofree char* text = gtk_clipboard_wait_for_text(clipboard);
    g_assert_cmpstr(text, ==, argv[1]);
    g_auto(GStrv) uris = gtk_clipboard_wait_for_uris(clipboard);
    g_assert_cmpstr(uris[0], ==, uri);
    g_autoptr(GtkSelectionData) files = gtk_clipboard_wait_for_contents(
        clipboard, gdk_atom_intern_static_string(GNOME));
    g_autofree char* expected = g_strconcat("cut\n", uri, NULL);
    g_assert_cmpstr((char*)gtk_selection_data_get_data(files), ==, expected);
    target = (GtkTargetEntry){GNOME, 0, 1};
  }
  g_assert(
      gtk_clipboard_set_with_data(clipboard, &target, 1, provide, NULL, uri));
  puts("ready");
  fflush(stdout);
  gtk_main();
}
