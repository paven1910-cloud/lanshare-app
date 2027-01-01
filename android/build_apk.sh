#!/usr/bin/env bash
# Zero-network, 3-second pure Android SDK 35 APK compiler & signer (aapt2 + javac + d8 + zipalign + apksigner)
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
OUT_APK="${1:-$ROOT_DIR/dist/LanShare.apk}"

ANDROID_HOME="${ANDROID_HOME:-/opt/android-sdk}"
BUILD_TOOLS="$ANDROID_HOME/build-tools/35.0.0"
PLATFORM_JAR="$ANDROID_HOME/platforms/android-35/android.jar"

VERSION=$(jq -r '.version' "$ROOT_DIR/version.json")
VER_CODE=$(jq -r '.android_version_code' "$ROOT_DIR/version.json")
GITHUB_REPO=$(jq -r '.github_repo' "$ROOT_DIR/version.json")

WORK="$SCRIPT_DIR/build_tmp"
rm -rf "$WORK"
mkdir -p "$WORK/res_compiled" "$WORK/gen/com/lanshare/app" "$WORK/classes" "$WORK/dex" "$(dirname "$OUT_APK")"

# 1. Generate BuildConfig.java from version.json
cat > "$WORK/gen/com/lanshare/app/BuildConfig.java" <<EOF
package com.lanshare.app;

public final class BuildConfig {
    public static final String APPLICATION_ID = "com.lanshare.app";
    public static final String VERSION_NAME = "${VERSION}";
    public static final int VERSION_CODE = ${VER_CODE};
    public static final String GITHUB_REPO = "${GITHUB_REPO}";
}
EOF

# 2. Compile Android resources with aapt2
"$BUILD_TOOLS/aapt2" compile \
  --dir "$SCRIPT_DIR/app/src/main/res" \
  -o "$WORK/res_compiled/resources.zip"

# 3. Link resources & manifest -> base APK + R.java
"$BUILD_TOOLS/aapt2" link \
  -I "$PLATFORM_JAR" \
  --manifest "$SCRIPT_DIR/app/src/main/AndroidManifest.xml" \
  --java "$WORK/gen" \
  --min-sdk-version 26 \
  --target-sdk-version 35 \
  --version-code "$VER_CODE" \
  --version-name "$VERSION" \
  --auto-add-overlay \
  -o "$WORK/unaligned.apk" \
  "$WORK/res_compiled/resources.zip"

# 4. Compile Java sources -> JVM bytecode (Java 17)
mapfile -t JAVA_FILES < <(find "$SCRIPT_DIR/app/src/main/java" "$WORK/gen" -name "*.java")
javac \
  --release 17 \
  -encoding UTF-8 \
  -classpath "$PLATFORM_JAR" \
  -d "$WORK/classes" \
  "${JAVA_FILES[@]}"

# 5. Convert bytecode -> Android DEX with d8
mapfile -t CLASS_FILES < <(find "$WORK/classes" -name "*.class")
"$BUILD_TOOLS/d8" \
  --release \
  --min-api 26 \
  --lib "$PLATFORM_JAR" \
  --output "$WORK/dex" \
  "${CLASS_FILES[@]}"

# 6. Inject classes.dex into APK
(cd "$WORK/dex" && zip -q -u "$WORK/unaligned.apk" classes.dex)

# 7. Align APK (4-byte zipalign)
"$BUILD_TOOLS/zipalign" -p -f 4 "$WORK/unaligned.apk" "$WORK/aligned.apk"

# 8. Sign with persistent release keystore (V1 + V2 + V3 schemes for Android 8-16)
: "${KEYSTORE_PATH:?KEYSTORE_PATH is required}"
: "${KEYSTORE_PASS:?KEYSTORE_PASS is required}"
KEY_ALIAS="${KEY_ALIAS:-lanshare}"
KEY_PASS="${KEY_PASS:-$KEYSTORE_PASS}"

"$BUILD_TOOLS/apksigner" sign \
  --ks "$KEYSTORE_PATH" \
  --ks-pass "pass:${KEYSTORE_PASS}" \
  --ks-key-alias "$KEY_ALIAS" \
  --key-pass "pass:${KEY_PASS}" \
  --out "$OUT_APK" \
  "$WORK/aligned.apk"

rm -rf "$WORK"
echo "Built signed APK: $OUT_APK"
