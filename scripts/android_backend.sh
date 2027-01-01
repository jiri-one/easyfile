#!/bin/sh
# android_backend.sh ABI LIBRARY [LDFLAGS]: builds the backend for an Android app. $NDK is the folder of the NDK.
set -eu
case $1 in
    arm64-v8a) arch=arm64 compiler=aarch64-linux-android30-clang ;;
    armeabi-v7a) arch=arm compiler=armv7a-linux-androideabi30-clang ;;
    x86_64) arch=amd64 compiler=x86_64-linux-android30-clang ;;
    *) echo "Unknown ABI: $1" >&2; exit 1 ;;
esac
cd "$(dirname "$0")/../backend"
CGO_ENABLED=1 GOOS=android GOARCH=$arch CC=$NDK/toolchains/llvm/prebuilt/linux-x86_64/bin/$compiler \
    go build -buildmode=c-shared -mod=readonly -trimpath -buildvcs=false \
    -ldflags="-s -w -extldflags=-Wl,-z,max-page-size=16384 ${3-}" -o "$2" ./mobile
