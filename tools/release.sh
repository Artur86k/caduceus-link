#!/bin/bash
# Builds everything a release hands out, into dist/VERSION.
#
#   bash tools/release.sh            all of it
#   bash tools/release.sh --no-app   without the Android app (no Android SDK needed)
#
# Run it from a Unix-style shell (on Windows: Git Bash). It needs Go, Python 3 for packing the zip,
# and for the app the JDK, the Android SDK and the NDK (see README, "Build").
set -e
cd "$(dirname "$0")/.."
[ -f env.sh ] && . ./env.sh

V=$(sed -n 's/^\tversion = "\(.*\)"$/\1/p' cmd/caduceus-desktop/main.go)
[ -n "$V" ] || { echo "no version found in cmd/caduceus-desktop/main.go"; exit 1; }
# The version is written in six places. They have to agree.
for f in cmd/caduceus/main.go internal/bridge/bridge.go android/app/src/main/java/app/caduceus/OtherScreens.kt android/app/build.gradle.kts cmd/caduceus-desktop/caduceus.rc; do
  grep -q "\"$V\"" "$f" || { echo "version $V is not what $f says"; exit 1; }
done
# The Windows program file carries its name and version in rsrc_windows_amd64.syso, made from caduceus.rc.
syso_says_version() {
  python -I -c "import sys; sys.exit(0 if sys.argv[1].encode('utf-16-le') in open('cmd/caduceus-desktop/rsrc_windows_amd64.syso','rb').read() else 1)" "$V"
}
syso_says_version || bash tools/mkres.sh
syso_says_version || { echo "cmd/caduceus-desktop/rsrc_windows_amd64.syso does not say version $V: run tools/mkres.sh"; exit 1; }
echo "== Caduceus Link $V"

OUT="dist/$V"
rm -rf "$OUT"
mkdir -p "$OUT/desktop/relay"

echo "== checks"
go vet ./...
go test ./...

echo "== relay for Linux servers"
for arch in amd64 arm64; do
  GOOS=linux GOARCH=$arch CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o "$OUT/desktop/relay/caduceus-linux-$arch" ./cmd/caduceus
  cp "$OUT/desktop/relay/caduceus-linux-$arch" "$OUT/caduceus-link-relay-$V-linux-$arch"
done
cp deploy/caduceus-relay.service "$OUT/desktop/relay/"

echo "== programs for Windows"
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w -H=windowsgui" -o "$OUT/desktop/caduceus-desktop.exe" ./cmd/caduceus-desktop
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$OUT/caduceus-link-cli-$V-windows-x64.exe" ./cmd/caduceus
cp LICENSE NOTICE tools/omni_cuda.py tools/Setup-Voice-Recognition.bat tools/voice_setup.py "$OUT/desktop/"
cat > "$OUT/desktop/README.txt" <<EOF
Caduceus Link Desktop $V

The PC side of Caduceus Link: it lets your paired phones reach Hermes Agent on this PC.

1. Keep this folder in a place that stays, with the folder "relay" next to caduceus-desktop.exe.
2. Start caduceus-desktop.exe. Choose an existing relay, set up a Linux server, or run the relay on this PC.
3. Use Phones to pair the Android app.

Optional local speech recognition on Windows

1. Set up OmniVoice first. The ZIP includes the omni_cuda.py loader.
   https://github.com/Artur86k/caduceus-link/blob/v$V/docs/DESKTOP.md#omnivoice-on-windows
2. Quit Desktop from the tray. Double-click Setup-Voice-Recognition.bat.
   Choose your OmniVoice folder. Allow installation of faster-whisper and
   multilingual Whisper Base if missing. The first download needs internet.
3. After the offline recognition test, start Desktop from the batch file.
   Enable Make the voice on this PC in Preferences and wait for it to load.
4. Open Settings > Voice on Android. Use PC voices and enable Fast local
   recognition or Real-time conversation. Start a hands-free conversation.

Run Setup-Voice-Recognition.bat --check for an offline check only.
Use Setup-Voice-Recognition.bat --start for later launches with OmniVoice.
Keep voice_setup.py next to the batch file and the Desktop program.

relay\\    the relay for Linux servers (x86-64 and ARM64) and its service file.
          Caduceus Link Desktop installs it on your server for you, or you copy it by hand.

Settings, this PC's key and the paired phones are kept in %AppData%\\caduceus.
Full instructions, the source and the licence: https://github.com/Artur86k/caduceus-link
EOF
( cd "$OUT/desktop" && python -I -m zipfile -c "../caduceus-link-desktop-$V-windows-x64.zip" caduceus-desktop.exe relay omni_cuda.py Setup-Voice-Recognition.bat voice_setup.py README.txt LICENSE NOTICE )

echo "== Caduceus Link Desktop for Linux"
for arch in amd64 arm64; do
  GOOS=linux GOARCH=$arch CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o "$OUT/linux-$arch/caduceus-desktop" ./cmd/caduceus-desktop
  python -I tools/mkdeb.py "$V" $arch "$OUT/linux-$arch/caduceus-desktop" "$OUT/desktop/relay/caduceus-linux-$arch" "$OUT/desktop/relay" "$OUT"
  rm -rf "$OUT/linux-$arch"
done

if [ "$1" != "--no-app" ]; then
  echo "== app for Android"
  bash android/build-native.sh arm64-v8a
  # A package updated in place keeps the room of the files it replaced: start from nothing.
  rm -rf android/app/build/outputs/apk/slim android/app/build/intermediates/apk/slim android/app/build/intermediates/incremental/packageSlim
  rm -rf android/app/build/outputs/apk/release android/app/build/intermediates/apk/release android/app/build/intermediates/incremental/packageRelease
  GW=./gradlew; case "$(uname -s)" in MINGW*|MSYS*) GW=./gradlew.bat ;; esac
  # GRADLE_FLAGS=--offline builds from the local Gradle cache alone.
  # The app to hand out is signed with the release key that android/local.properties names
  # (see README, "Build"). Without a key the small build with the debug key is made instead,
  # which is fine for your own phones and wrong for a release.
  if grep -q '^signing.properties=' android/local.properties 2>/dev/null; then
    ( cd android && $GW $GRADLE_FLAGS -q :app:assembleRelease -Pslim=arm64-v8a )
    [ -f android/app/build/outputs/apk/release/app-release.apk ] || { echo "the release build of the app is not signed: check the file that signing.properties names"; exit 1; }
    cp android/app/build/outputs/apk/release/app-release.apk "$OUT/caduceus-link-$V-android-arm64.apk"
    echo "the app is signed with the release key"
  else
    ( cd android && $GW $GRADLE_FLAGS -q :app:assembleSlim -Pslim=arm64-v8a )
    cp android/app/build/outputs/apk/slim/app-slim.apk "$OUT/caduceus-link-$V-android-arm64.apk"
    echo "NOTE: no release key is set, so the app is signed with the debug key"
  fi
fi

rm -rf "$OUT/desktop"
{
  if [ -f "docs/releases/$V.md" ]; then cat "docs/releases/$V.md"; fi
  sed "s/VERSION/$V/g" tools/release-files.md
} > "$OUT/RELEASE-NOTES.md"
( cd "$OUT" && sha256sum * > SHA256SUMS.txt )
echo "== done"
ls -l "$OUT"
