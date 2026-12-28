#!/usr/bin/env bash
set -euo pipefail
exec 3>&1 >&2

if [[ $# -lt 5 ]]; then
    printf 'Run this builder via make handoff-runtime-bundle.\n' >&2
    exit 2
fi
output=$(cd -- "$1" && pwd -P)
markdownlint=$2
proxy_toolchain=$3
proxy=$4
shift 4

if [[ $(uname -sm) != 'Linux x86_64' ]]; then
    printf 'This builder requires Linux x86_64.\n' >&2
    exit 2
fi

work=$(mktemp -d "$output/beadle-handoff.XXXXXX")
trap 'chmod -R u+w "$work"; rm -rf -- "$work"' EXIT
runtime=$work/runtime
mkdir -p "$runtime"/{bin,cache,go,go-tools,node/bin,node/lib/node_modules}
cat > "$runtime/inputs"
[[ -s "$runtime/inputs" ]]

go_root=$(go env GOROOT)
cp -R -L "$go_root/." "$runtime/go"
(
    export GOTOOLCHAIN=local GOPATH=$work/gopath GOMODCACHE=$work/mod GOCACHE=$work/go-build GOBIN=$work/tools
    "$runtime/go/bin/go" mod download
    for tool in "$@"; do
        "$runtime/go/bin/go" install -trimpath "$tool"
        versioned=${tool##*/}
        mv "$GOBIN/${versioned%@*}" "$runtime/go-tools/$versioned"
    done
    # Ship the source and license notices for the Go tools and their dependencies.
    mv "$GOMODCACHE/cache/download" "$runtime/cache/go-download"
    # mcp-proxy needs a newer Go. Its own module cache keeps that toolchain
    # out of the archive.
    GOTOOLCHAIN=$proxy_toolchain GOMODCACHE=$work/proxy-mod \
        "$runtime/go/bin/go" install -trimpath "$proxy"
    mv "$GOBIN/mcp-proxy" "$runtime/go-tools/${proxy##*/}"
    tar -C "$work/proxy-mod/cache/download" --exclude=./golang.org/toolchain -cf - . \
        | tar -C "$runtime/cache/go-download" -xf -
    mkdir -p "$work/offline-mod/cache"
    cp -R "$runtime/cache/go-download" "$work/offline-mod/cache/download"
    GOPROXY=off GOMODCACHE="$work/offline-mod" "$runtime/go/bin/go" list -deps -test ./... > /dev/null
)

node=$(node -p 'process.execPath')
node_root=$(dirname -- "$(dirname -- "$node")")
install -m 0755 "$node" "$runtime/node/bin/node"
install -m 0644 "$node_root/LICENSE" "$runtime/node/LICENSE"
cp -R -L "$node_root/lib/node_modules/npm" "$runtime/node/lib/node_modules"
cat > "$runtime/bin/npx" <<'EOF'
#!/bin/sh
runtime=$(CDPATH='' cd -- "${0%/*}/.." && pwd -P) || exit
exec "$runtime/node/bin/node" "$runtime/node/lib/node_modules/npm/bin/npx-cli.js" "$@"
EOF
chmod +x "$runtime/bin/npx"
(
    cd "$work"
    export PATH="$runtime/bin:$runtime/node/bin:$PATH"
    export npm_config_cache=$runtime/cache/npm npm_config_ignore_scripts=true
    printf '# Runtime smoke test\n' > smoke.md
    npx --yes "markdownlint-cli2@$markdownlint" smoke.md
    npm_config_offline=true npx --yes "markdownlint-cli2@$markdownlint" smoke.md
)
rm -rf -- "$runtime/cache/npm/_logs"
rm -f -- "$runtime/cache/npm/_update-notifier-last-checked"

LC_ALL=C tar --sort=name --format=gnu --mtime=@0 --numeric-owner \
    --owner=0 --group=0 --hard-dereference -C "$runtime" -cf - bin cache go go-tools inputs node \
    | gzip -n > "$work/archive.tar.gz"
read -r digest _ < <(sha256sum "$work/archive.tar.gz")
archive=$output/$digest.tar.gz
mv -- "$work/archive.tar.gz" "$archive"
printf '%s\n' "$archive" >&3
