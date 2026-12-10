#!/bin/sh
set -eu

ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$ROOT"

if [ "${SKIP_WEB_BUILD:-0}" != 1 ]; then
    sh scripts/build-web.sh
fi
[ -s internal/webui/dist/index.html ] || {
    printf '%s\n' 'Frontend build is missing; run scripts/build-web.sh first.' >&2
    exit 1
}

VERSION=$(tr -d '\r\n' < VERSION)
printf '%s\n' "$VERSION" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$' || {
    printf '%s\n' 'VERSION must be a version such as v0.1.0-alpha.1.' >&2
    exit 1
}
if [ -z "${COMMIT:-}" ]; then
    COMMIT=$(git rev-parse --verify HEAD 2>/dev/null || printf unknown)
    if [ "$COMMIT" != unknown ] && [ -n "$(git status --porcelain)" ]; then
        COMMIT="$COMMIT-dirty"
    fi
fi
BUILD_DATE=${BUILD_DATE:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}
GOOS=${GOOS:-linux}
GOARCH=${GOARCH:-amd64}
OUTPUT=${OUTPUT:-dist/ztnet-go}
mkdir -p "$(dirname -- "$OUTPUT")"

CGO_ENABLED=0 GOOS="$GOOS" GOARCH="$GOARCH" \
    go build -trimpath \
    -ldflags "-s -w -X main.version=$VERSION -X main.commit=$COMMIT -X main.buildDate=$BUILD_DATE" \
    -o "$OUTPUT" ./cmd/ztnet
printf 'Built %s (%s/%s, %s)\n' "$OUTPUT" "$GOOS" "$GOARCH" "$VERSION"
