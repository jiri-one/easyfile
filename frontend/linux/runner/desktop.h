#pragma once

#include <flutter_linux/flutter_linux.h>
#include <gtk/gtk.h>

FlValue* file_path(const char* bytes);
char* file_bytes(FlValue* path);
char* file_uri(FlValue* path);
void programs(FlMethodCall* call);
void copy_files(GtkWindow* window, FlMethodCall* call);
void paste_files(GtkWindow* window, FlMethodCall* call);
