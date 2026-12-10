#!/bin/sh
set -eu

ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
VERSION=$(tr -d '\r\n' < "$ROOT/VERSION")
PACKAGE="$ROOT/dist/release/ztnet-go_${VERSION#v}_linux_amd64.tar.gz"
[ -s "$PACKAGE" ] || { printf 'Missing package: %s\n' "$PACKAGE" >&2; exit 1; }

# The CI container is a musl runtime check. End-user deployment is native.
docker run --rm --platform linux/amd64 --network none \
    -v "$PACKAGE:/input/package.tar.gz:ro" \
    --tmpfs /work:rw,exec,nosuid,size=128m \
    alpine:3.24 /bin/sh -eu -c '
    cd /work
    tar -xzf /input/package.tar.gz --strip-components=1
    ./ztnet-go version
    printf "%s\n" "ci-controller-token" > token
    cat > config.json <<EOF
{"http":{"listen":"127.0.0.1:3000","secure_cookie":false},"database":{"path":"/work/test.db"},"zerotier":{"url":"http://127.0.0.1:9993","token_file":"/work/token","timeout_seconds":2}}
EOF
    printf "%s\n" "ci-smoke-password-7391" | ./ztnet-go admin create --config config.json --username ci-admin --password-stdin
    ./ztnet-go serve --config config.json > server.log 2>&1 &
    server_pid=$!
    trap '\''kill "$server_pid" 2>/dev/null || true'\'' EXIT
    ready=0
    for attempt in 1 2 3 4 5 6 7 8 9 10; do
        if wget -q -O health.json http://127.0.0.1:3000/api/health; then
            ready=1
            break
        fi
        sleep 1
    done
    if [ "$ready" != 1 ]; then cat server.log; exit 1; fi
    grep -Eq '\''"status"[[:space:]]*:[[:space:]]*"ok"'\'' health.json
    wget -q -O login.json --header="Content-Type: application/json" \
        --post-data='\''{"username":"ci-admin","password":"ci-smoke-password-7391"}'\'' \
        http://127.0.0.1:3000/api/auth/login
    grep -Eq '\''"authenticated"[[:space:]]*:[[:space:]]*true'\'' login.json
    test -s test.db
    printf "%s\n" "Alpine amd64 CLI, HTTP, authentication and SQLite smoke checks passed."
    '
