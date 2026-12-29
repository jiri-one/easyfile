#include "my_application.h"

#include "desktop.h"
#include "flutter/generated_plugin_registrant.h"

struct _MyApplication {
  GtkApplication parent_instance;
  GtkWindow* window;
  int width;
  int height;
  char* data;
  FlValue* initial;
  bool ready;
  FlMethodChannel* host;
};

G_DEFINE_TYPE(MyApplication, my_application, GTK_TYPE_APPLICATION)

static FlValue* desktop_font(GtkSettings* settings) {
  g_autofree char* name = nullptr;
  g_object_get(settings, "gtk-font-name", &name, nullptr);
  if (!name) return fl_value_new_null();
  g_autoptr(PangoFontDescription) font =
      pango_font_description_from_string(name);
  const char* family = pango_font_description_get_family(font);
  double size = pango_font_description_get_size(font) / double(PANGO_SCALE);
  if (!family || size <= 0) return fl_value_new_null();
  if (!pango_font_description_get_size_is_absolute(font)) size *= 96.0 / 72;
  FlValue* result = fl_value_new_map();
  fl_value_set_string_take(result, "family", fl_value_new_string(family));
  fl_value_set_string_take(result, "size", fl_value_new_float(size));
  return result;
}

static void font_changed(GtkSettings* settings, GParamSpec*, gpointer channel) {
  g_autoptr(FlValue) font = desktop_font(settings);
  fl_method_channel_invoke_method(FL_METHOD_CHANNEL(channel), "font", font,
                                  nullptr, nullptr, nullptr);
}

static void handle_call(FlMethodChannel*, FlMethodCall* call,
                        gpointer user_data) {
  auto* self = MY_APPLICATION(user_data);
  const char* name = fl_method_call_get_name(call);
  GtkWindow* window = self->window;
  g_autoptr(FlValue) result = nullptr;
  if (g_str_equal(name, "font")) {
    result = desktop_font(gtk_widget_get_settings(GTK_WIDGET(window)));
  } else if (g_str_equal(name, "folders")) {
    self->ready = true;
    result = g_steal_pointer(&self->initial);
  } else if (g_str_equal(name, "programs") || g_str_equal(name, "setDefault") ||
             g_str_equal(name, "open") || g_str_equal(name, "terminal")) {
    programs(call);
    return;
  } else if (g_str_equal(name, "copy")) {
    copy_files(window, call);
    return;
  } else if (g_str_equal(name, "paste")) {
    paste_files(window, call);
    return;
  } else if (g_str_equal(name, "toggleFullScreen")) {
    auto* surface = gtk_widget_get_window(GTK_WIDGET(window));
    if (gdk_window_get_state(surface) & GDK_WINDOW_STATE_FULLSCREEN)
      gtk_window_unfullscreen(window);
    else
      gtk_window_fullscreen(window);
  } else if (g_str_equal(name, "minimizeWindow")) {
    gtk_window_iconify(window);
  } else if (g_str_equal(name, "toggleMaximized")) {
    if (gtk_window_is_maximized(window))
      gtk_window_unmaximize(window);
    else
      gtk_window_maximize(window);
  } else if (g_str_equal(name, "dragWindow")) {
    auto* seat = gdk_display_get_default_seat(
        gtk_widget_get_display(GTK_WIDGET(window)));
    int x, y;
    gdk_device_get_position(gdk_seat_get_pointer(seat), nullptr, &x, &y);
    gtk_window_begin_move_drag(window, 1, x, y, GDK_CURRENT_TIME);
  } else if (g_str_equal(name, "closeWindow")) {
    fl_method_call_respond_success(call, nullptr, nullptr);
    gtk_window_close(window);
    return;
  } else {
    fl_method_call_respond_not_implemented(call, nullptr);
    return;
  }
  fl_method_call_respond_success(call, result, nullptr);
}

static gboolean state_changed(GtkWidget*, GdkEventWindowState* event,
                              gpointer data) {
  auto* self = MY_APPLICATION(data);
  if (!(event->changed_mask &
        (GDK_WINDOW_STATE_MAXIMIZED | GDK_WINDOW_STATE_FULLSCREEN)))
    return FALSE;
  g_autoptr(FlValue) state = fl_value_new_map();
  fl_value_set_string_take(
      state, "maximized",
      fl_value_new_bool(event->new_window_state & GDK_WINDOW_STATE_MAXIMIZED));
  fl_value_set_string_take(
      state, "fullScreen",
      fl_value_new_bool(event->new_window_state & GDK_WINDOW_STATE_FULLSCREEN));
  fl_method_channel_invoke_method(self->host, "windowState", state, nullptr,
                                  nullptr, nullptr);
  return FALSE;
}

static bool normal_size(GtkWidget* widget) {
  const auto state = gdk_window_get_state(gtk_widget_get_window(widget));
  return !(state & (GDK_WINDOW_STATE_MAXIMIZED | GDK_WINDOW_STATE_FULLSCREEN));
}

static gboolean remember_size(GtkWidget* widget, GdkEventConfigure* event,
                              gpointer data) {
  auto* self = MY_APPLICATION(data);
  if (normal_size(widget)) {
    self->width = event->width;
    self->height = event->height;
  }
  return FALSE;
}

static gboolean save_size(GtkWidget* widget, GdkEvent*, gpointer data) {
  auto* self = MY_APPLICATION(data);
  if (normal_size(widget)) {
    gtk_window_get_size(GTK_WINDOW(widget), &self->width, &self->height);
  }
  g_autofree char* path = g_build_filename(self->data, "window", nullptr);
  g_autofree char* size = g_strdup_printf("%d %d", self->width, self->height);
  g_file_set_contents(path, size, -1, nullptr);
  return FALSE;
}

static int edge_zone(double position, int extent) {
  if (position < 5) return 0;
  return position >= extent - 5 ? 2 : 1;
}

static gboolean resize_edge(GtkWidget* widget, GdkEventButton* event,
                            gpointer data) {
  if (event->button != 1) return FALSE;
  const int column =
      edge_zone(event->x, gtk_widget_get_allocated_width(widget));
  const int row = edge_zone(event->y, gtk_widget_get_allocated_height(widget));
  // GdkWindowEdge follows the eight cells around the centre of a 3×3 grid.
  const int edge = row * 3 + column;
  if (edge == 4) return FALSE;
  gtk_window_begin_resize_drag(
      GTK_WINDOW(data), static_cast<GdkWindowEdge>(edge > 4 ? edge - 1 : edge),
      1, event->x_root, event->y_root, event->time);
  return TRUE;
}

static void first_frame(FlView* view, gpointer) {
  gtk_widget_show(gtk_widget_get_toplevel(GTK_WIDGET(view)));
}

static void activate(GApplication* app) {
  auto* self = MY_APPLICATION(app);
  if (self->window) {
    gtk_window_present(self->window);
    return;
  }
  auto* window = GTK_WINDOW(gtk_application_window_new(GTK_APPLICATION(app)));
  self->window = window;
  self->data = g_build_filename(g_get_user_config_dir(), "easyfile", nullptr);
  g_mkdir_with_parents(self->data, 0700);
  g_autofree char* path = g_build_filename(self->data, "window", nullptr);
  g_autofree char* size = nullptr;
  if (!g_file_get_contents(path, &size, nullptr, nullptr) ||
      sscanf(size, "%d %d", &self->width, &self->height) != 2 ||
      self->width < 360 || self->height < 360) {
    self->width = 1280;
    self->height = 800;
  }
  gtk_window_set_title(window, "EasyFile");
  gtk_window_set_icon_name(window, APPLICATION_ID);
  gtk_window_set_decorated(window, FALSE);
  gtk_widget_set_size_request(GTK_WIDGET(window), 360, 360);
  gtk_window_set_default_size(window, self->width, self->height);
  g_signal_connect(window, "configure-event", G_CALLBACK(remember_size), self);
  g_signal_connect(window, "delete-event", G_CALLBACK(save_size), self);

  g_autoptr(FlDartProject) project = fl_dart_project_new();
  auto* view = fl_view_new(project);
  GdkRGBA white = {1, 1, 1, 1};
  fl_view_set_background_color(view, &white);
  gtk_widget_show(GTK_WIDGET(view));
  gtk_container_add(GTK_CONTAINER(window), GTK_WIDGET(view));
  g_signal_connect(view, "first-frame", G_CALLBACK(first_frame), nullptr);
  g_signal_connect(view, "button-press-event", G_CALLBACK(resize_edge), window);
  gtk_widget_realize(GTK_WIDGET(view));
  g_autoptr(FlStandardMethodCodec) codec = fl_standard_method_codec_new();
  auto* messenger = fl_engine_get_binary_messenger(fl_view_get_engine(view));
  self->host =
      fl_method_channel_new(messenger, "easyfile/host", FL_METHOD_CODEC(codec));
  fl_method_channel_set_method_call_handler(self->host, handle_call, self,
                                            nullptr);
  g_signal_connect_object(gtk_widget_get_settings(GTK_WIDGET(window)),
                          "notify::gtk-font-name", G_CALLBACK(font_changed),
                          self->host, G_CONNECT_DEFAULT);
  g_signal_connect(window, "window-state-event", G_CALLBACK(state_changed),
                   self);
  fl_register_plugins(FL_PLUGIN_REGISTRY(view));
  gtk_widget_grab_focus(GTK_WIDGET(view));
}

static void open_folders(GApplication* app, GFile** files, gint count,
                         const gchar*) {
  auto* self = MY_APPLICATION(app);
  activate(app);
  for (int i = 0; i < count; ++i) {
    g_autofree char* path = g_file_get_path(files[i]);
    if (!path) continue;
    g_autoptr(FlValue) value = file_path(path);
    if (self->ready) {
      fl_method_channel_invoke_method(self->host, "openFolder", value, nullptr,
                                      nullptr, nullptr);
    } else {
      fl_value_append(self->initial, value);
    }
  }
}

static void dispose(GObject* object) {
  auto* self = MY_APPLICATION(object);
  g_clear_pointer(&self->initial, fl_value_unref);
  g_clear_pointer(&self->data, g_free);
  g_clear_object(&self->host);
  G_OBJECT_CLASS(my_application_parent_class)->dispose(object);
}

static void my_application_class_init(MyApplicationClass* klass) {
  G_APPLICATION_CLASS(klass)->activate = activate;
  G_APPLICATION_CLASS(klass)->open = open_folders;
  G_OBJECT_CLASS(klass)->dispose = dispose;
}

static void my_application_init(MyApplication* self) {
  self->initial = fl_value_new_list();
}

MyApplication* my_application_new() {
  g_set_prgname(APPLICATION_ID);
  return MY_APPLICATION(g_object_new(my_application_get_type(),
                                     "application-id", APPLICATION_ID, "flags",
                                     G_APPLICATION_HANDLES_OPEN, nullptr));
}
