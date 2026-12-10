#!/bin/sh
set -eu

ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$ROOT"
if [ "${SKIP_WEB_BUILD:-0}" != 1 ]; then
    sh scripts/build-web.sh
fi

VERSION=$(tr -d '\r\n' < VERSION)
printf '%s\n' "$VERSION" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$' || exit 1
RELEASE_DIR="$ROOT/dist/release"
mkdir -p "$RELEASE_DIR"
STAGING=$(mktemp -d "$ROOT/dist/package.XXXXXX")
trap 'rm -rf "$STAGING"' EXIT HUP INT TERM
export BUILD_DATE=${BUILD_DATE:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}
if [ -z "${COMMIT:-}" ]; then
    COMMIT=$(git rev-parse --verify HEAD)
    if [ -n "$(git status --porcelain)" ]; then COMMIT="$COMMIT-dirty"; fi
fi
export COMMIT
python3 scripts/collect-licenses.py "$STAGING/licenses"

for ARCH in amd64 arm64; do
    NAME="ztnet-go_${VERSION#v}_linux_$ARCH"
    PACKAGE_DIR="$STAGING/$NAME"
    mkdir -p "$PACKAGE_DIR/docs"
    SKIP_WEB_BUILD=1 GOOS=linux GOARCH="$ARCH" OUTPUT="$PACKAGE_DIR/ztnet-go" \
        sh scripts/build.sh
    cp deploy/config.example.json "$PACKAGE_DIR/config.example.json"
    cp deploy/openrc/ztnet-go "$PACKAGE_DIR/ztnet-go.openrc"
    chmod 755 "$PACKAGE_DIR/ztnet-go" "$PACKAGE_DIR/ztnet-go.openrc"
    cp README.md LICENSE THIRD_PARTY_NOTICES.md CHANGELOG.md VERSION "$PACKAGE_DIR/"
    cp docs/deployment.md docs/api.md docs/architecture.md "$PACKAGE_DIR/docs/"
    cp -R "$STAGING/licenses" "$PACKAGE_DIR/licenses"
    tar -czf "$RELEASE_DIR/$NAME.tar.gz" -C "$STAGING" "$NAME"
done

cd "$RELEASE_DIR"
if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "ztnet-go_${VERSION#v}_linux_amd64.tar.gz" \
        "ztnet-go_${VERSION#v}_linux_arm64.tar.gz" > checksums.txt
else
    shasum -a 256 "ztnet-go_${VERSION#v}_linux_amd64.tar.gz" \
        "ztnet-go_${VERSION#v}_linux_arm64.tar.gz" > checksums.txt
fi
printf 'Packages: %s\n' "$RELEASE_DIR"
