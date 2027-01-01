#!/usr/bin/env bash
# Build & optionally publish LanShare.exe (Windows) + signed LanShare.apk (Android) + latest.json
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
DIST_DIR="$ROOT_DIR/dist"
SECRETS_ENV="${LANSHARE_KEYSTORE_ENV:-/home/antigravity/.lanshare-secrets/keystore.env}"

PUBLISH=false
if [[ "${1:-}" == "--publish" ]]; then
  PUBLISH=true
fi

VERSION=$(jq -r '.version' "$ROOT_DIR/version.json")
ANDROID_VER_CODE=$(jq -r '.android_version_code' "$ROOT_DIR/version.json")
GITHUB_REPO=$(jq -r '.github_repo' "$ROOT_DIR/version.json")
CHANGELOG=$(jq -r '.changelog' "$ROOT_DIR/version.json")
TAG="v${VERSION}"

echo "=== Building LanShare ${TAG} (Android versionCode=${ANDROID_VER_CODE}) ==="
mkdir -p "$DIST_DIR"

# 1. Run Go tests & JS syntax check
echo "[1/5] Running tests & syntax checks..."
node --check "$ROOT_DIR/pc/static/app.js"
node --check "$ROOT_DIR/pc/static/sw.js"
(cd "$ROOT_DIR/pc" && go test -v ./...)

# 2. Embed Windows icon + manifest + version info via go-winres, then cross-compile LanShare.exe
echo "[2/5] Building standalone Windows LanShare.exe..."
WINRES_FILE="$ROOT_DIR/pc/winres/winres.json"
python3 - "$WINRES_FILE" "$VERSION" <<'PY'
import json, sys
p, ver = sys.argv[1], sys.argv[2]
d = json.loads(open(p, encoding="utf-8").read())
v4 = ver + ".0" if ver.count(".") == 2 else ver
d["RT_MANIFEST"]["#1"]["0409"]["identity"]["version"] = v4
d["RT_VERSION"]["#1"]["0000"]["fixed"]["file_version"] = v4
d["RT_VERSION"]["#1"]["0000"]["fixed"]["product_version"] = v4
d["RT_VERSION"]["#1"]["0000"]["info"]["0409"]["FileVersion"] = ver
d["RT_VERSION"]["#1"]["0000"]["info"]["0409"]["ProductVersion"] = ver
open(p, "w", encoding="utf-8").write(json.dumps(d, ensure_ascii=False, indent=2) + "\n")
PY

(
  cd "$ROOT_DIR/pc"
  rm -f rsrc_windows_*.syso
  go-winres make --in winres/winres.json --arch amd64
  GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build \
    -trimpath \
    -ldflags="-s -w -H=windowsgui -X main.AppVersion=${VERSION} -X main.GitHubRepo=${GITHUB_REPO}" \
    -o "$DIST_DIR/LanShare.exe" .
  rm -f rsrc_windows_*.syso
)

# 3. Build signed Android release APK
echo "[3/5] Building signed Android LanShare.apk..."
if [[ -f "$SECRETS_ENV" ]]; then
  set -a
  # shellcheck disable=SC1090
  source "$SECRETS_ENV"
  set +a
else
  echo "ERROR: Missing Android signing keystore config at $SECRETS_ENV" >&2
  exit 1
fi

export ANDROID_HOME="${ANDROID_HOME:-/opt/android-sdk}"
export JAVA_HOME="${JAVA_HOME:-/usr/lib/jvm/java-21-openjdk-amd64}"
bash "$ROOT_DIR/android/build_apk.sh" "$DIST_DIR/LanShare.apk"

# Verify APK signature using apksigner
APKSIGNER="$ANDROID_HOME/build-tools/35.0.0/apksigner"
if [[ -x "$APKSIGNER" ]]; then
  "$APKSIGNER" verify --print-certs "$DIST_DIR/LanShare.apk" | head -n 6
fi

# 4. Compute SHA-256 & write latest.json manifest for 1-click PC + Android Auto-Update
echo "[4/5] Generating latest.json release manifest..."
PC_SHA=$(sha256sum "$DIST_DIR/LanShare.exe" | awk '{print $1}')
PC_SIZE=$(stat -c%s "$DIST_DIR/LanShare.exe")
APK_SHA=$(sha256sum "$DIST_DIR/LanShare.apk" | awk '{print $1}')
APK_SIZE=$(stat -c%s "$DIST_DIR/LanShare.apk")
PUBLISHED_AT=$(date -u +"%Y-%m-%dT%H:%M:%SZ")
BASE_DL="https://raw.githubusercontent.com/${GITHUB_REPO}/releases"

jq -n \
  --arg version "$VERSION" \
  --argjson android_version_code "$ANDROID_VER_CODE" \
  --arg published_at "$PUBLISHED_AT" \
  --arg changelog "$CHANGELOG" \
  --arg pc_url "${BASE_DL}/LanShare.exe" \
  --arg pc_sha256 "$PC_SHA" \
  --argjson pc_size "$PC_SIZE" \
  --arg android_url "${BASE_DL}/LanShare.apk" \
  --arg android_sha256 "$APK_SHA" \
  --argjson android_size "$APK_SIZE" \
  '{
    version: $version,
    android_version_code: $android_version_code,
    published_at: $published_at,
    changelog: $changelog,
    pc_url: $pc_url,
    pc_sha256: $pc_sha256,
    pc_size: $pc_size,
    android_url: $android_url,
    android_sha256: $android_sha256,
    android_size: $android_size
  }' > "$DIST_DIR/latest.json"

ls -lh "$DIST_DIR/LanShare.exe" "$DIST_DIR/LanShare.apk" "$DIST_DIR/latest.json"

# 5. Optional publish via single-commit orphan `releases` branch + GitHub Release notes
if [[ "$PUBLISH" == "true" ]]; then
  echo "[5/5] Publishing ${TAG} to branch 'releases' & GitHub Releases (${GITHUB_REPO})..."
  TMP_REL=$(mktemp -d)
  cp "$DIST_DIR/LanShare.exe" "$DIST_DIR/LanShare.apk" "$DIST_DIR/latest.json" "$TMP_REL/"
  (
    cd "$TMP_REL"
    git init -q -b releases
    git config user.name "LanShare Builder"
    git config user.email "paven1910-cloud@users.noreply.github.com"
    git add LanShare.exe LanShare.apk latest.json
    git commit -q -m "Release ${TAG}"
    git remote add origin "https://github.com/${GITHUB_REPO}.git"
    git push --force origin releases
  )
  rm -rf "$TMP_REL"

  RELEASE_NOTES=$(cat <<EOF
${CHANGELOG}

### Tải xuống trực tiếp (cài lần đầu — từ lần sau chỉ cần bấm nút **Cập nhật** ngay trong app):
- **Windows PC (ThinkPad):** [LanShare.exe](${BASE_DL}/LanShare.exe) (SHA-256: \`${PC_SHA}\`)
- **Android (Samsung S25):** [LanShare.apk](${BASE_DL}/LanShare.apk) (SHA-256: \`${APK_SHA}\`)
EOF
)
  if gh release view "$TAG" --repo "$GITHUB_REPO" >/dev/null 2>&1; then
    gh release edit "$TAG" --repo "$GITHUB_REPO" --title "LanShare ${TAG}" --notes "$RELEASE_NOTES"
  else
    gh release create "$TAG" --repo "$GITHUB_REPO" --title "LanShare ${TAG}" --notes "$RELEASE_NOTES"
  fi
  echo "Published: https://github.com/${GITHUB_REPO}/releases/tag/${TAG}"
else
  echo "[5/5] Build complete (dry run). Pass --publish to upload to GitHub."
fi
