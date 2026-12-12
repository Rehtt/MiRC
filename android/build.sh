#!/bin/sh
# Builds the relay APK with the SDK command-line tools only (no Gradle).
set -eu
cd "$(dirname "$0")"
SDK="${ANDROID_HOME:-$HOME/Library/Android/sdk}"
BT="$SDK/build-tools/35.0.0"
JAR="$SDK/platforms/android-34/android.jar"

rm -rf build && mkdir -p build/classes
"$BT/aapt2" link --manifest AndroidManifest.xml -I "$JAR" -o build/base.apk
javac -Xlint:-options -source 8 -target 8 -bootclasspath "$JAR" -d build/classes $(find src -name '*.java')
"$BT/d8" --min-api 28 --lib "$JAR" --output build $(find build/classes -name '*.class')
(cd build && zip -q base.apk classes.dex)
"$BT/zipalign" -f 4 build/base.apk build/aligned.apk
"$BT/apksigner" sign --ks "$HOME/.android/debug.keystore" --ks-pass pass:android \
    --key-pass pass:android --ks-key-alias androiddebugkey --out MiRCBridge.apk build/aligned.apk
rm -rf build MiRCBridge.apk.idsig
mkdir -p magisk/system/priv-app/MiRCBridge
cp MiRCBridge.apk magisk/system/priv-app/MiRCBridge/
echo "built $(pwd)/MiRCBridge.apk"
