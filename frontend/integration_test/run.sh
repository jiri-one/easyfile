#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/../.."
mkdir -p .ai
root=$(mktemp -d "$PWD/.ai/app-XXXXXX")
mkdir "$root/log"
cleanup() {
  local status=$? pid
  for file in "$root"/*/.pid; do
    [[ -s $file ]] || continue
    pid=$(cat "$file")
    [[ /proc/$pid/exe -ef $root/backend ]] || continue
    kill -CONT "$pid" || true
    kill "$pid" || true
    timeout 6 tail --pid="$pid" -f /dev/null -s .05 || kill -KILL "$pid" || true
  done
  for mount in "$root"/*/.run/easyfile/files; do
    if mountpoint -q "$mount"; then fusermount3 -uz "$mount"; fi
  done
  rm -rf -- "$root"/{pc,nas,phone,backend,launch,record}
  if (( status )); then echo "EasyFile failure: $root/log" >&2; else rm -rf -- "$root"; fi
}
trap cleanup EXIT
go build -C backend -o "$root/backend" ./cmd/easyfile-backend
cd frontend
if (( $# )); then
  ORG_GRADLE_PROJECT_easyfileTestApp=true flutter build apk --debug \
    -t integration_test/android_test.dart --target-platform=android-arm64,android-x64
  SECONDS=0
  python3 integration_test/phone.py "$root" "$1"
  echo "Android journey passed in ${SECONDS}s"
  exit
fi
flutter build linux --debug -t integration_test/linux.dart
SECONDS=0
app=(build/linux/*/debug/bundle/easyfile)
home=$root/pc
mkdir -p "$home"/{.data/applications,.config/easyfile,.config/gtk-3.0,.run}
chmod 700 "$home/.run"
printf '[Settings]\ngtk-font-name=Liberation Sans 18\n' >"$home/.config/gtk-3.0/settings.ini"
printf '1400 900' >"$home/.config/easyfile/window"
cat >"$root/launch" <<'SH'
#!/bin/sh
if [ "$1" = serve ]; then
  if [ "$HOME" = "$EASYFILE_TEST_ROOT/pc" ]; then set -- "$@" --listen 127.0.0.1:0; fi
  echo $$ >"$HOME/.pid"
  exec >>"$EASYFILE_TEST_ROOT/log/${HOME##*/}.log" 2>&1
fi
exec "$EASYFILE_TEST_ROOT/backend" "$@"
SH
cat >"$root/record" <<'SH'
#!/bin/sh
set -eu
cat "$1" >"$HOME/.opened"
printf 'edited' >"$1"
SH
chmod +x "$root/launch" "$root/record"
cat >"$home/.data/applications/record.desktop" <<DESKTOP
[Desktop Entry]
Type=Application
Name=Record
Exec="$root/record" %F
MimeType=text/plain;
DESKTOP
printf '[Default Applications]\ntext/plain=record.desktop;\n' >"$home/.config/mimeapps.list"
update-desktop-database "$home/.data/applications"

env -i PATH="$PATH" HOME="$home" EASYFILE_TEST_ROOT="$root" EASYFILE_BACKEND="$root/launch" \
  XDG_CONFIG_HOME="$home/.config" XDG_STATE_HOME="$home/.state" XDG_RUNTIME_DIR="$home/.run" \
  XDG_DATA_HOME="$home/.data" XDG_CACHE_HOME="$home/.cache" TMPDIR="$home/.run" \
  FLUTTER_LINUX_RENDERER=software FLUTTER_ENGINE_SWITCHES=1 FLUTTER_ENGINE_SWITCH_1=enable-impeller=false \
  LANG=C.UTF-8 GDK_BACKEND=x11 NO_AT_BRIDGE=1 GIO_USE_VFS=local GTK_USE_PORTAL=0 \
  xvfb-run -a -s '-screen 0 1600x1000x24 -nolisten tcp' dbus-run-session -- bash -ec '
    export EASYFILE_DISPLAY="$DISPLAY"
    for phase in start resume reopen; do
      EASYFILE_PHASE=$phase timeout 90s "$1"
      test -f "$HOME/.$phase"
    done
  ' bash "${app[0]}" 2>&1 | tee "$root/log/app.log"
echo "Linux journeys passed in ${SECONDS}s"
