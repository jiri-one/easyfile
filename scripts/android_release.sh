#!/bin/sh
set -eu
cd "$(dirname "$0")/../frontend"
if [ ! -f android/key.properties ]; then
    echo 'Missing release signing properties' >&2
    exit 1
fi
flutter build apk --release --split-per-abi --target-platform android-arm64,android-x64 "$@"
