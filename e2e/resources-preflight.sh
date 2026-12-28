#!/bin/sh
# Expand commands on the fixture worker.
# shellcheck disable=SC2016
set -eu
cd "$(dirname "$0")/.."
mkdir -p artifacts/e2e
evidence=$(mktemp -d "$PWD/artifacts/e2e/resource-XXXXXX")
echo "Evidence: $evidence"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
go build -o "$work/bin/devloop" ./cmd/devloop
export DEVLOOP_HOME="$work/state" HOME="$work/home" PATH="$work/bin:$PATH"
mkdir "$HOME" "$work/remote" "$work/src"
cd "$work/src"
git init -q -b main
git remote add origin https://example.invalid/example/project.git
cat > ../bin/gh <<'SH'
#!/bin/sh
set -e
case "$*" in
    repo\ *) echo example/project ;;
    "api -X POST repos/example/project/actions/workflows/devloop.yml/dispatches --input -")
        python3 -c 'import json, sys
body = json.load(sys.stdin)
assert body["return_run_details"] is True and body["ref"] == "main"
assert body["inputs"]["issue"] == "42"
assert json.loads(body["inputs"]["request"]) == json.load(open("../claim"))'
        echo sent >> ../dispatches ;;
    api\ *) echo '{"default_branch":"main"}' ;;
    *) exit 1 ;;
esac
SH
chmod +x ../bin/gh
echo synthetic > input
git add input
config=$(devloop resource init)
cat > "$config" <<'TOML'
[nodes.local]
transport = "local"
[nodes.lab]
transport = "ssh"
host = "fixture"
computer_use = true
max_load = 9999
TOML
cat > ../bin/ssh <<'SH'
#!/bin/sh
set -eu
while [ "${1#-}" != "$1" ]; do shift; done
test "$1" = fixture || exit 255
touch "$HOME/probed"
if test -f "$HOME/revoke"; then
    rm "$HOME/revoke"
    cp "$HOME/../template" "$DEVLOOP_HOME/resources.toml"
fi
export HOME="$HOME/../remote"
exec sh -c "$2"
SH
chmod +x ../bin/ssh
devloop resource list --json | python3 -c 'import json,sys; n=json.load(sys.stdin)["lab"]; print(n["state"], n["computer_use_authorized"]); assert n["state"]=="ready" and n["computer_use_authorized"]'
code=0
devloop resource run --node lab -- cat input 2>../error || code=$?
cat ../error
echo "exit=$code"
grep -q unauthorized ../error
test "$code" = 75
mkdir .github
devloop policy init
cat >>.github/devloop.yml <<'YAML'
verification:
  profiles:
    - id: build
      applies_to: [gate2]
      match_paths: [input]
      requires: [go]
    - id: review
      applies_to: [gate3]
      match_paths: [input]
      requires: [go]
    - id: build-only
      applies_to: [gate2]
      match_paths: [build-only]
      requires: [win32]
    - id: review-only
      applies_to: [gate3]
      match_paths: [review-only]
      requires: [win32]
    - id: missing
      match_paths: [other]
      requires: [win32]
YAML
git add .
git -c user.name=fixture -c user.email=fixture@example.org commit -qm base
base=$(git rev-parse HEAD)
git worktree add -q --detach ../linked
common=$(git rev-parse --path-format=absolute --git-common-dir)
tail -n +3 "$config" >../template
cp ../template "$config"
rm -f "$HOME/probed"
python3 - "$base" "$evidence" <<'PY'
import json, pathlib, subprocess, sys
base, evidence = sys.argv[1:]
events = pathlib.Path(evidence) / "selection.jsonl"
def observe(*args):
    cmd = ["devloop", "resource", *args]
    result = subprocess.run(cmd, capture_output=True, text=True)
    with events.open("a") as log:
        print(json.dumps(dict(command=cmd, exit=result.returncode, stdout=result.stdout,
                              stderr=result.stderr)), file=log)
    return result

generic = ["docs/contract.md", "src/main.go"]
for mode in ("verify", "run"):
    result = observe("preflight", "--base", base, "--mode", mode, "--", *generic)
    assert result.returncode == 0 and not result.stderr, result
    assert json.loads(result.stdout) == dict(status="not_applicable", mode=mode, profiles=[])
for args in ([], ["--", ""], ["--", "../escape"], ["--", "*.go"],
             ["--", "input", "/absolute"], ["--mode", "bad", "--", *generic]):
    result = observe("preflight", "--base", base, *args)
    assert result.returncode and not result.stdout, result
result = observe("preflight", "--base", "0"*40, "--", *generic)
assert result.returncode and not result.stdout, result
result = observe("verify", "--base", base, "--head", base, "--commands", "../commands", "--out", "../result")
assert result.returncode and "no matching verification profiles" in result.stderr, result
PY
test ! -e "$HOME/probed"
check_plan() {
    code=0
    devloop resource preflight --base "$base" --node lab --mode "$1" -- "${3:-input}" > ../plan || code=$?
    python3 - "$2" "$code" <<'PY'
import json,sys
plan=json.load(open("../plan"))
reason=sys.argv[1]
assert int(sys.argv[2]) == (0 if reason=="ready" else 75), plan
assert {g for p in plan["profiles"] for g in p["gates"]}=={"gate2","gate3"}
assert all(p["nodes"]["lab"]["reason"]==reason for p in plan["profiles"]),plan
print(plan["mode"],reason)
with open("../observations","a") as log:
    print(json.dumps(plan),file=log)
PY
}
grant() {
    cp ../template "$config"
    printf 'repositories = [{path="%s", host="fixture", mode="%s", expires=%s}]\n' "$common" "$1" "$2" >>"$config"
}
echo '{"v":1,"action":"claim","id":"synthetic","revision":2,"data":{"paths":["input"],"capabilities":[]}}' > ../claim
check_plan verify unauthorized
if devloop request 42 ../claim 2>../denied; then exit 1; fi
grep -q unauthorized ../denied
test ! -e ../dispatches
grant verify 2000-01-01T00:00:00Z
check_plan verify expired
grant verify 2099-01-01T00:00:00Z
python3 - "$base" "$evidence" <<'PY'
import json, pathlib, subprocess, sys
for gate, path in (("gate2", "build-only"), ("gate3", "review-only")):
    paths = ["src/main.go", path]
    cmd = ["devloop", "resource", "preflight", "--base", sys.argv[1], "--", *paths]
    result = subprocess.run(cmd, capture_output=True, text=True)
    with (pathlib.Path(sys.argv[2]) / "selection.jsonl").open("a") as log:
        print(json.dumps(dict(command=cmd, exit=result.returncode, stdout=result.stdout,
                              stderr=result.stderr)), file=log)
    assert result.returncode == 75, result
    profile, = json.loads(result.stdout)["profiles"]
    assert profile["gates"] == [gate] and profile["nodes"]["lab"]["reason"] == "capability_missing"
    claim = json.loads(pathlib.Path("../claim").read_text())
    claim["data"]["paths"] = paths
    pathlib.Path("../blocked").write_text(json.dumps(claim))
    assert subprocess.run(["devloop", "request", "42", "../blocked"]).returncode
    assert not pathlib.Path("../dispatches").exists()
PY
check_plan verify ready
devloop request 42 ../claim
test "$(cat ../dispatches)" = sent
python3 - <<'LOCK'
import fcntl,subprocess,json
with open("../remote/.unic-pool/host.lock","a") as lock:
    fcntl.flock(lock,fcntl.LOCK_EX)
    base=subprocess.check_output(["git","rev-parse","HEAD"],text=True).strip()
    p=subprocess.run(["devloop","resource","preflight","--base",base,"--","input"],capture_output=True,text=True)
    assert p.returncode==75 and json.loads(p.stdout)["profiles"][0]["nodes"]["lab"]["reason"]=="busy",p
    with open("../observations","a") as log:
        log.write(p.stdout)
LOCK
check_plan run scope_mismatch
check_plan verify capability_missing other
(cd ../linked && check_plan verify ready)
git init -q ../other
(cd ../other && ! devloop resource run --node lab -- true)
echo changed > input
git -c user.name=fixture -c user.email=fixture@example.org commit -qam candidate
echo dirty > input
echo untracked > extra
echo '{"review":["sh","-ec","test $(cat input) = changed && test ! -e extra && test ! -e .git && test -f .github/devloop.yml"]}' > ../commands
devloop resource verify --base "$base" --head "$(git rev-parse HEAD)" --commands ../commands --out ../result
grant run 2099-01-01T00:00:00Z
check_plan run ready
devloop resource run --node lab -- sh -ec 'test "$(cat input)" = dirty && test ! -e extra && test ! -e .git && test -f .github/devloop.yml'
if devloop resource run --node lab --include extra -- true; then exit 1; fi
touch "$HOME/revoke"
if devloop resource run --node lab -- touch "$work/unexpected" 2> ../race; then exit 1; fi
grep -q 'inventory changed' ../race
test ! -e "$work/unexpected"
check_plan run unauthorized
if devloop resource run --node lab -- true; then exit 1; fi
python3 - "$evidence" <<'PYTHON'
import hashlib,json,pathlib,sys
items=[json.loads(line) for line in open("../observations")]
assert len(items)==9, len(items)
def scope(i):
    return items[i]["profiles"][0]["nodes"]["lab"]["scope_id"]
assert scope(2)==scope(6) and scope(2)!=scope(7)
receipt=dict(binary_sha256=hashlib.sha256(pathlib.Path("../bin/devloop").read_bytes()).hexdigest(),
             observations=items,claim_dispatches=1,verification=json.load(open("../result/receipt.json")),result="passed")
(pathlib.Path(sys.argv[1])/"receipt.json").write_text(json.dumps(receipt,indent=2)+"\n")
PYTHON
