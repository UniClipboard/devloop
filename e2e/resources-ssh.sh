#!/bin/sh
# Explicit opt-in. Supply two idle SSH nodes with Go installed.
set -eu
mac=${1:?macOS node}
win=${2:-}
root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"
work=$(mktemp -d)
echo "Evidence: $work"
go build -o "$work/bin/devloop" ./cmd/devloop
export PATH="$work/bin:$PATH"
config=$(devloop resource init)
mkdir -p "$work/src"
cd "$work/src"
git init -q
export DEVLOOP_HOME="$work/state"
mkdir -m 700 "$DEVLOOP_HOME"
python3 - "$config" "$mac" "$win" <<'PYTHON'
import json, os, pathlib, sys, tomllib
nodes = tomllib.loads(pathlib.Path(sys.argv[1]).read_text())["nodes"]
with (pathlib.Path(os.environ["DEVLOOP_HOME"]) / "resources.toml").open("x") as out:
    for name in sys.argv[2:]:
        if not name: continue
        node = nodes[name]
        assert node["transport"] == "ssh"
        print("[nodes." + json.dumps(name) + "]", file=out)
        print('transport = "ssh"', file=out)
        print("host =", json.dumps(node["host"]), file=out)
        print("repositories =", json.dumps([str(pathlib.Path(".git").resolve())]), file=out)
        if "max_load" in node:
            print("max_load =", node["max_load"], file=out)
PYTHON
cat > main.go <<'GO'
package main

import (
    "crypto/sha256"
    "fmt"
    "os"
    "path/filepath"
    "runtime"
    "time"
)

func main() {
    input, err := os.ReadFile("main.go")
    if err != nil { panic(err) }
    receipt := fmt.Sprintf("%s %s %s %x\n", os.Getenv("DEVLOOP_RESOURCE_NODE"), runtime.GOOS, runtime.GOARCH, sha256.Sum256(input))
    err = os.WriteFile(filepath.Join(os.Getenv("DEVLOOP_RESOURCE_OUT"), "receipt"), []byte(receipt), 0600)
    if err != nil { panic(err) }
    fmt.Fprintln(os.Stderr, "running")
    time.Sleep(8*time.Second)
}
GO
git add main.go
devloop resource list --json > ../before.json
check_node() {
    node=$1
    platform=$2
    devloop resource run --node "$node" --os "$platform" --tag go --out "../$platform" -- go run main.go >"../$platform.log" 2>&1 &
    owner=$!
    for _ in $(seq 1 600); do
        if grep -q '^running' "../$platform.log"; then break; fi
        kill -0 "$owner" 2>/dev/null || break
        sleep 0.2
    done
    grep -q '^running' "../$platform.log" || { wait "$owner"; return 1; }
    code=0
    devloop resource run --node "$node" -- go version >"../$platform-busy.log" 2>&1 || code=$?
    wait "$owner"
    test "$code" = 75
    grep -q 'No matching idle host' "../$platform-busy.log"
    devloop resource run --node "$node" -- go version > "../$platform-version"
    read -r actual target arch hash < "../$platform/receipt"
    test "$actual" = "$node"
    test "$target" = "$platform"
    test "$hash" = "$(shasum -a 256 main.go | cut -d' ' -f1)"
    grep -q "$platform/$arch" "../$platform-version"
    cat "../$platform/receipt"
}
check_node "$mac" darwin &
a=$!
if test -n "$win"; then
    check_node "$win" windows &
    b=$!
fi
failed=0
wait "$a" || failed=1
if test -n "$win"; then wait "$b" || failed=1; fi
test "$failed" = 0
cd "$work"
shasum -a 256 src/main.go bin/devloop before.json ./*/receipt ./*-busy.log ./*-version > SHA256SUMS
shasum -a 256 -c SHA256SUMS
