#!/bin/sh
# Run in a disposable Linux container only. No host credentials or network.
set -eu
test -f /.dockerenv
test "$(id -u)" = 0
mkdir /roles /channel
chown 1201:1200 /channel
chmod 2750 /channel
cd /roles
install -m 755 /input/devloopd .
export PATH="/roles:/usr/bin:/bin"
cat >gh <<'GH'
#!/bin/sh
echo checked >>/channel/access
echo '{"id":9,"full_name":"example/project"}'
GH
cat >devloop <<'CLI'
#!/bin/sh
echo inspected >>/channel/access
exit 1
CLI
chmod 755 gh devloop
cat >grant <<'JSON'
{"Backend":"orca","Workspace":"a","Agent":"codex","CLI":["/usr/bin/false"],"Verifier":"reviewer","OrcaVerifier":{"CLI":"/usr/bin/false","Workspace":"b"},"Repository":9,"Name":"example/project","Issue":1,"Role":"implement","SignerUID":1200,"Roles":{"Owner":"worker","Generation":1,"Attempt":4,"Implementation":{"UID":1201,"Socket":"/channel/impl"},"Review":{"UID":1202,"Socket":"/channel/review"}}}
JSON
serve() {
 setpriv --reuid=1201 --regid=1200 --clear-groups ./devloopd -config /roles/grant -state /channel/db orca-role
}
chmod 666 grant
if serve; then exit 1; fi
chmod 644 grant
sed -i 's/"SignerUID":1200/"SignerUID":1201/' grant
if serve; then exit 1; fi
sed -i 's/"SignerUID":1201/"SignerUID":1200/' grant
serve &
python3 - <<'PY'
import os,socket,time,json
from pathlib import Path
sock=Path('/channel/impl')
for _ in range(100):
    if sock.exists(): break
    time.sleep(.02)
assert sock.exists()
def request(uid,packet):
    child=os.fork()
    if child==0:
        os.setgroups([])
        os.setgid(1200)
        os.setuid(uid)
        with socket.socket(socket.AF_UNIX) as s:
            s.settimeout(5)
            s.connect(str(sock))
            try:
                s.sendall(packet)
                s.shutdown(socket.SHUT_WR)
                assert not s.recv(1)
            except (BrokenPipeError,ConnectionResetError):
                pass
        os._exit(0)
    assert os.waitpid(child,0)[1]==0
packet=b'open '+b'0'*64+b'\n'
access=Path('/channel/access')
request(1202,packet)
request(1200,b'terminal /bin/sh')
request(1200,packet+packet)
assert not access.exists()
request(1200,packet)
assert access.read_text()=='checked\ninspected\n'
print(json.dumps(dict(denied=['writable-policy','shared-uid','wrong-uid','terminal','oversize'],authorized_uid=1200,role_uid=1201,app='stub-failed-closed')))
PY
