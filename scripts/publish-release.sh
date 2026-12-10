#!/bin/sh
set -eu

ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$ROOT"
: "${GITHUB_REPOSITORY:?GITHUB_REPOSITORY is required}"
: "${GITHUB_SHA:?GITHUB_SHA is required}"
: "${GH_TOKEN:?GH_TOKEN is required}"
VERSION=$(tr -d '\r\n' < VERSION)
printf '%s\n' "$VERSION" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$' || exit 1

if gh release view "$VERSION" --repo "$GITHUB_REPOSITORY" >/dev/null 2>&1; then
    printf 'Release %s already exists; leaving its tag and assets unchanged.\n' "$VERSION"
    exit 0
fi
if git show-ref --verify --quiet "refs/tags/$VERSION"; then
    TAG_COMMIT=$(git rev-list -n 1 "$VERSION")
    [ "$TAG_COMMIT" = "$GITHUB_SHA" ] || {
        printf '%s\n' 'Existing tag points to a different commit; refusing to publish.' >&2
        exit 1
    }
fi

cd dist/release
sha256sum -c checksums.txt
cd "$ROOT"
NOTES=$(mktemp)
trap 'rm -f "$NOTES"' EXIT HUP INT TERM
cat > "$NOTES" <<EOF
## $VERSION

Native ZeroTier management UI with a Go backend, SQLite and an embedded React frontend.

- Linux amd64: cross-built with CGO disabled and exercised on Alpine 3.24 in CI (CLI, HTTP, administrator login and SQLite).
- Linux arm64: cross-built with CGO disabled; this workflow does not perform an arm64 runtime test.
- Existing ZeroTier controller and Planet are reused; the ZeroTier executable is not bundled.
- Each package includes configuration, OpenRC service and deployment instructions. No default administrator password is provided.

Verify downloads with \`checksums.txt\`. See the packaged CHANGELOG.md for the version scope and docs/deployment.md for installation.

Source commit: $GITHUB_SHA
EOF

set -- gh release create "$VERSION" --repo "$GITHUB_REPOSITORY" \
    --target "$GITHUB_SHA" --title "$VERSION" --notes-file "$NOTES"
case "$VERSION" in *-*) set -- "$@" --prerelease ;; esac
"$@" \
    "dist/release/ztnet-go_${VERSION#v}_linux_amd64.tar.gz" \
    "dist/release/ztnet-go_${VERSION#v}_linux_arm64.tar.gz" \
    dist/release/checksums.txt
