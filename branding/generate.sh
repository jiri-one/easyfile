#!/bin/sh
set -eu
cd "$(dirname "$0")"
res=../frontend/android/app/src/main/res

# Adaptive launchers can mask the foreground to a 66 dp circle.
foreground() {
    sed -e '/id="background"/d' \
        -e 's/id="folder"/id="folder" transform="translate(20.52 20.52) scale(0.62)"/' icon.svg
}

for density in mdpi:48 hdpi:72 xhdpi:96 xxhdpi:144 xxxhdpi:192; do
    folder="$res/mipmap-${density%%:*}"
    size=${density##*:}
    mkdir -p "$folder"
    rsvg-convert -w "$size" -o "$folder/ic_launcher.png" icon.svg
    foreground | rsvg-convert -w "$((size * 9 / 4))" -o "$folder/ic_launcher_foreground.png"
done

mkdir -p ../wear/src/main/res/mipmap-xhdpi
foreground | rsvg-convert -w 216 -o ../wear/src/main/res/mipmap-xhdpi/ic_launcher_foreground.png
