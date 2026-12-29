#include <gio/gdesktopappinfo.h>

#include <vector>

#include "desktop.h"

static void append_program(FlValue* list, GAppInfo* app) {
  const char* id = g_app_info_get_id(app);
  if (!id || g_str_equal(id, APPLICATION_ID ".desktop")) return;
  auto* item = fl_value_new_map();
  fl_value_set_string_take(item, "id", fl_value_new_string(id));
  fl_value_set_string_take(
      item, "name", fl_value_new_string(g_app_info_get_display_name(app)));
  fl_value_append_take(list, item);
}

static FlValue* list_programs(FlValue* args) {
  const char* mime = fl_value_get_type(args) == FL_VALUE_TYPE_STRING
                         ? fl_value_get_string(args)
                         : nullptr;
  g_autoptr(GAppInfo) preferred =
      mime ? g_app_info_get_default_for_type(mime, FALSE) : nullptr;
  g_autolist(GAppInfo) apps =
      mime ? g_app_info_get_all_for_type(mime) : g_app_info_get_all();
  auto* list = fl_value_new_list();
  if (preferred) append_program(list, preferred);
  for (GList* p = apps; p; p = p->next) {
    auto* app = G_APP_INFO(p->data);
    if (preferred && g_app_info_equal(app, preferred)) continue;
    if (mime || g_app_info_should_show(app)) append_program(list, app);
  }
  return list;
}

static void launch(GAppInfo* app, FlValue* paths, GError** error) {
  g_autoptr(GList) uris = nullptr;
  for (size_t i = 0; i < fl_value_get_length(paths); ++i) {
    g_autofree char* uri = file_uri(fl_value_get_list_value(paths, i));
    if (!uri) {
      g_set_error_literal(error, G_IO_ERROR, G_IO_ERROR_INVALID_ARGUMENT,
                          "Invalid file path");
      break;
    }
    if (app) {
      uris = g_list_prepend(uris, g_steal_pointer(&uri));
    } else if (!g_app_info_launch_default_for_uri(uri, nullptr, error)) {
      break;
    }
  }
  if (uris) {
    uris = g_list_reverse(uris);
    if (!*error) g_app_info_launch_uris(app, uris, nullptr, error);
    g_list_free_full(g_steal_pointer(&uris), g_free);
  }
}

static void terminal(FlValue* args, GError** error) {
  g_autoptr(GSubprocessLauncher) launcher =
      g_subprocess_launcher_new(G_SUBPROCESS_FLAGS_NONE);
  if (auto* folder = fl_value_lookup_string(args, "folder")) {
    g_autofree char* cwd = file_bytes(folder);
    g_subprocess_launcher_set_cwd(launcher, cwd);
  }
  auto* list = fl_value_lookup_string(args, "argv");
  std::vector<const char*> argv;
  for (size_t i = 0; i < fl_value_get_length(list); ++i) {
    argv.push_back(fl_value_get_string(fl_value_get_list_value(list, i)));
  }
  argv.push_back(nullptr);
  if (auto* child = g_subprocess_launcher_spawnv(launcher, argv.data(), error))
    g_object_unref(child);
}

static void run(GTask* task, gpointer source, gpointer, GCancellable*) {
  auto* call = FL_METHOD_CALL(source);
  auto* args = fl_method_call_get_args(call);
  const char* name = fl_method_call_get_name(call);
  if (g_str_equal(name, "programs")) {
    g_task_return_pointer(task, list_programs(args), nullptr);
    return;
  }
  g_autoptr(GError) error = nullptr;
  auto* id = fl_value_lookup_string(args, "id");
  g_autoptr(GDesktopAppInfo) app =
      id ? g_desktop_app_info_new(fl_value_get_string(id)) : nullptr;
  if (id && !app) {
    g_task_return_new_error(task, G_IO_ERROR, G_IO_ERROR_NOT_FOUND,
                            "Application not found");
    return;
  }
  if (g_str_equal(name, "terminal")) {
    terminal(args, &error);
  } else if (g_str_equal(name, "setDefault")) {
    auto* mime = fl_value_lookup_string(args, "mime");
    g_app_info_set_as_default_for_type(G_APP_INFO(app),
                                       fl_value_get_string(mime), &error);
  } else {
    launch(G_APP_INFO(app), fl_value_lookup_string(args, "paths"), &error);
  }
  if (error) {
    g_task_return_error(task, g_steal_pointer(&error));
  } else {
    g_task_return_pointer(task, nullptr, nullptr);
  }
}

static void finish(GObject* source, GAsyncResult* result, gpointer) {
  auto* call = FL_METHOD_CALL(source);
  g_autoptr(GError) error = nullptr;
  g_autoptr(FlValue) value =
      static_cast<FlValue*>(g_task_propagate_pointer(G_TASK(result), &error));
  if (error) {
    const char* code = g_error_matches(error, G_SPAWN_ERROR, G_SPAWN_ERROR_NOENT)
                           ? "not_found"
                           : "program";
    fl_method_call_respond_error(call, code, error->message, nullptr, nullptr);
  } else {
    fl_method_call_respond_success(call, value, nullptr);
  }
}

void programs(FlMethodCall* call) {
  g_autoptr(GTask) task = g_task_new(call, nullptr, finish, nullptr);
  g_task_run_in_thread(task, run);
}
