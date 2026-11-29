#!/bin/bash
# Builds the app's native library, libcaduceus.so, from the Go code in this repository.
# Needs Go and the Android NDK. No other tool and no download is involved.
#
#   bash android/build-native.sh                 all phone and emulator processor types
#   bash android/build-native.sh arm64-v8a       one type only
set -e
cd "$(dirname "$0")/.."
[ -f ./env.sh ] && . ./env.sh

SDK="${ANDROID_HOME:-${ANDROID_SDK_ROOT:-$HOME/AppData/Local/Android/Sdk}}"
NDK="${ANDROID_NDK_HOME:-$(ls -d "$SDK"/ndk/* 2>/dev/null | sort -V | tail -1)}"
[ -d "$NDK" ] || { echo "Android NDK not found. Set ANDROID_NDK_HOME."; exit 1; }
case "$(uname -s)" in
  MINGW*|MSYS*|CYGWIN*) HOST=windows-x86_64; EXE=.exe ;;
  Darwin) HOST=darwin-x86_64; EXE= ;;
  *) HOST=linux-x86_64; EXE= ;;
esac
CLANG="$NDK/toolchains/llvm/prebuilt/$HOST/bin/clang$EXE"
command -v cygpath >/dev/null && CLANG="$(cygpath -m "$CLANG")"
[ -f "$CLANG" ] || { echo "clang not found at $CLANG"; exit 1; }

API=26   # same as minSdk in app/build.gradle.kts
ABIS="${*:-arm64-v8a x86_64}"
OUT=android/app/src/main/jniLibs

for abi in $ABIS; do
  case "$abi" in
    arm64-v8a)   arch=arm64; target=aarch64-linux-android$API ;;
    x86_64)      arch=amd64; target=x86_64-linux-android$API ;;
    armeabi-v7a) arch=arm;   target=armv7a-linux-androideabi$API; export GOARM=7 ;;
    *) echo "unknown processor type: $abi"; exit 1 ;;
  esac
  mkdir -p "$OUT/$abi"
  echo "building $abi"
  CGO_ENABLED=1 GOOS=android GOARCH=$arch CC="$CLANG --target=$target" \
    go build -trimpath -buildmode=c-shared -ldflags="-s -w" -o "$OUT/$abi/libcaduceus.so" ./cmd/libcaduceus
  rm -f "$OUT/$abi/libcaduceus.h"
  ls -l "$OUT/$abi/libcaduceus.so" | awk '{print "  " $5 " bytes"}'
done
