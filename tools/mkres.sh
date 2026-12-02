#!/bin/bash
# Makes cmd/caduceus-desktop/rsrc_windows_amd64.syso from caduceus.rc: the icon of the Windows
# program file and the name and version it shows. Run it after the version in caduceus.rc changed.
#
#   bash tools/mkres.sh
#
# It needs llvm-windres. The Android NDK has one; so do LLVM and MSYS2. Set WINDRES to name another.
set -e
cd "$(dirname "$0")/../cmd/caduceus-desktop"

find_windres() {
  [ -n "$WINDRES" ] && { echo "$WINDRES"; return; }
  command -v llvm-windres 2>/dev/null && return
  local sdk
  for sdk in "$ANDROID_HOME" "$ANDROID_SDK_ROOT" "$LOCALAPPDATA/Android/Sdk" "$HOME/Android/Sdk" "$HOME/Library/Android/sdk"; do
    [ -n "$sdk" ] || continue
    ls "$sdk"/ndk/*/toolchains/llvm/prebuilt/*/bin/llvm-windres* 2>/dev/null | tail -1 | grep . && return
  done
  return 1
}

WR=$(find_windres) || { echo "llvm-windres was not found. Install LLVM or the Android NDK, or set WINDRES."; exit 1; }
"$WR" --target=pe-x86-64 -O coff -i caduceus.rc -o rsrc_windows_amd64.syso
echo "rsrc_windows_amd64.syso made with $(basename "$WR")"
