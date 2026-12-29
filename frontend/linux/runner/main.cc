#include <unistd.h>

#include "my_application.h"

int main(int argc, char** argv) {
  g_autoptr(MyApplication) app = my_application_new();
  // Flutter may still draw here and would crash in the exit handlers of Mesa.
  _exit(g_application_run(G_APPLICATION(app), argc, argv));
}
