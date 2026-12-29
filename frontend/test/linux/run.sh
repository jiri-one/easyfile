#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/../../.."
mkdir -p .ai/hosts
dir=$(mktemp -d "$PWD/.ai/hosts/linux-XXXXXX")
cleanup() {
  if [[ -s $dir/pid ]]; then kill "$(cat "$dir/pid")" 2>/dev/null || true; fi
  rm -rf -- "$dir"
}
trap cleanup EXIT
(cd backend && go build -o "$dir/backend" ./cmd/easyfile-backend)
(cd frontend && flutter build linux --debug -t test/linux/host_app.dart)
app=(frontend/build/linux/*/debug/bundle/easyfile)
mkdir -p "$dir"/{first,second,third,data/applications,config/easyfile,config/gtk-3.0,run}
printf '[Settings]\ngtk-font-name=Liberation Sans 18\n' > "$dir/config/gtk-3.0/settings.ini"
chmod 700 "$dir/run"
printf '850 620' > "$dir/config/easyfile/window"
cat >"$dir/launcher" <<'SH'
#!/bin/sh
if [ "$1" = serve ]; then echo $$ > "$HOME/pid"; fi
if [ "$1" = version ] && [ -f "$HOME/upgrade" ]; then echo new; exit; fi
exec "$HOME/backend" "$@"
SH
cat >"$dir/record" <<'SH'
#!/bin/sh
printf '%s\n' "$@" > "$HOME/opened"
SH
mkdir "$dir"/$'legacy-\xff'
cat >"$dir/terminal" <<'SH'
#!/bin/sh
test "$PWD" -ef "$HOME"/legacy-* || exit 1
if [ "$#" = 0 ]; then
  touch "$HOME/f9"
else
  printf '%s\n' "$@" > "$HOME/command"
fi
SH
cat >"$dir/systemctl" <<'SH'
#!/bin/sh
test -f "$HOME/installed" || exit 1
case "$2" in
  show) printf 'LoadState=loaded\nTransient=no\n' ;;
  start)
    touch "$HOME/started"
    "$HOME/launcher" serve --idle-exit >/dev/null 2>&1 &
    ;;
  *) exit 2 ;;
esac
SH
chmod +x "$dir/terminal" "$dir/launcher" "$dir/record" "$dir/systemctl"
export PATH="$dir:$PATH"
cat >"$dir/data/applications/record.desktop" <<EOF
[Desktop Entry]
Type=Application
Name=Record
Exec="$dir/record" %F
MimeType=text/plain;
EOF
cc frontend/test/linux/clipboard.c -o "$dir/clipboard" $(pkg-config --cflags --libs gtk+-3.0)
export EASYFILE_TEST_ROOT="$dir" EASYFILE_BACKEND="$dir/launcher" HOME="$dir"
export XDG_CONFIG_HOME="$dir/config" XDG_STATE_HOME="$dir/state" XDG_RUNTIME_DIR="$dir/run"
export XDG_DATA_HOME="$dir/data" XDG_CACHE_HOME="$dir/cache" GDK_BACKEND=x11 NO_AT_BRIDGE=1
timeout 35s xvfb-run -a dbus-run-session -- "${app[0]}" "$dir/first" "$dir/second"
test "$(cat "$dir/config/easyfile/window")" = '850 620'
test -f "$dir/f9"
grep -Fxq 'echo "a b"' "$dir/command"
