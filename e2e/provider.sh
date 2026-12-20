#!/bin/sh
# Disposable container only. Run with no network and two read-only inputs.
set -eu
test -f /.dockerenv
test "$(id -u)" = 0
base=/Library/DevLoopProviders
mkdir -p "$base/bin" "$base/providers"
for name in devloopimpl devloopreview devloopsigner devloopcode devloopcheck; do
  useradd -m -U -d "/Users/$name" "$name"
  chmod 700 "/Users/$name"
  touch "/Users/$name/state"
  chown "$name" "/Users/$name/state"
  chmod 600 "/Users/$name/state"
done
install -m 440 /input/policy /etc/sudoers.d/devloop-providers
visudo -c
for file in runner bin/codex bin/opencode; do install -m 755 /input/runner "$base/$file"; done
cat >"$base/providers/codex" <<'PY'
#!/usr/bin/python3
import os,sys,socket,pwd,json
from pathlib import Path
name=pwd.getpwuid(os.getuid()).pw_name
mode={'devloopcode':'app-server','devloopcheck':'acp'}[name]
assert sys.argv[1:] in [[mode],['--version']]
assert Path.cwd()==Path('/Users')/name==Path.home()
assert not {'GH_TOKEN','DEVLOOP_GATE_KEY','ORCA_PAIRING_CODE','SSH_AUTH_SOCK','ORCA_USER_DATA_PATH'}&os.environ.keys()
assert not Path('/proc/self/fd/9').exists()
for account in ['devloopimpl','devloopreview','devloopsigner']:
    for action in ['rb','ab']:
        try: open('/Users/'+account+'/state',action)
        except PermissionError: continue
        raise AssertionError(account)
for account in ['devloopimpl','devloopreview']:
    with socket.socket(socket.AF_UNIX) as s:
        try: s.connect('/Users/'+account+'/control')
        except PermissionError: continue
        raise AssertionError('control accessible')
if name=='devloopcheck':
    assert not os.access('/candidate',os.W_OK)
else:
    Path('/candidate').write_text('ok')
print(json.dumps(dict(name=name,mode=sys.argv[1],isolated=True)))
PY
chmod 755 "$base/providers/codex"
cp "$base/providers/codex" "$base/providers/opencode"
touch /candidate
chown devloopcode /candidate
chmod 644 /candidate
python3 - <<'PY'
import socket,subprocess,json
servers=[]
for name in ('devloopimpl','devloopreview'):
    s=socket.socket(socket.AF_UNIX)
    s.bind('/Users/'+name+'/control')
    s.listen()
    servers.append(s)
base='/Library/DevLoopProviders/'
def check(who,args,allow=False):
    p=subprocess.run(['runuser','-u',who,'--','sh','-c','exec 9</Users/$USER/state; export GH_TOKEN=test DEVLOOP_GATE_KEY=test ORCA_PAIRING_CODE=test SSH_AUTH_SOCK=test ORCA_USER_DATA_PATH=test; exec "$@"','probe',*args],capture_output=True,text=True,timeout=10)
    if allow:
        assert p.returncode==0,(args,p.stderr)
        assert json.loads(p.stdout)['isolated']
        print(p.stdout.strip())
    else:
        assert p.returncode!=0 and not p.stdout,(args,p.stdout)
for who,tool,mode in [('devloopimpl','codex','app-server'),('devloopreview','opencode','acp')]:
    shim=base+'bin/'+tool
    check(who,[shim,'--version'],True)
    check(who,[shim,mode],True)
    check(who,[shim,mode,'--config','/tmp/other'])
    check(who,[shim,'exec','id'])
    check('devloopsigner',[shim,mode])
    check(who,['sudo','-n','-u','devloopcode','--','/usr/bin/id'])
    check(who,['sudo','-n','-u','devloopcheck' if tool=='codex' else 'devloopcode','--',base+'runner','opencode' if tool=='codex' else 'codex','acp' if tool=='codex' else 'app-server'])
check('devloopimpl',[base+'bin/codex','-c','hooks.state={}','app-server'],True)
import os
os.chmod(base+'providers/codex',0o777)
check('devloopimpl',[base+'bin/codex','app-server'])
print(json.dumps(dict(passed=True,denied=['extra-args','command','wrong-uid','cross-role','writable-provider'],providers='fixture')))
PY
