"""Exercise automatic recovery with an ambiguous dispatch response."""

import json
import os
import subprocess


def recover(binary, work):
    fake = work / "gh"
    fake.write_text("""#!/usr/bin/env python3
import sys,json
from pathlib import Path
args=sys.argv[1:]
if args[:3]==["api","-X","POST"] and args[3].endswith("/dispatches"):
    body=json.load(sys.stdin)
    assert body["ref"]=="trunk" and body["return_run_details"] is True
    with open("requests","a") as f:
        print(body["inputs"]["request"],file=f)
    sys.exit()
path=args[-1]
if path=="repos/sample/project":
    print('{"default_branch":"trunk"}')
elif path.endswith("/issues/3"):
    print(json.dumps(dict(number=3,state="open",comments=2,labels=[dict(name="devloop")])))
elif "/comments?" in path:
    history=[]
    for index,(action,data) in enumerate([("create",dict(required=["a"],channels=[],capabilities=["git"])),("block",dict(reason="environment",recovery="capabilities"))]):
        event=dict(issue=3,id=str(index),actor="sample",revision=index,v=1,action=action,data=data)
        history.append(dict(user=dict(login="sample[bot]",type="Bot",id=5),created_at="t",updated_at="t",performed_via_github_app=dict(id=6),body="<!-- unic-devloop: "+json.dumps(event)+" -->"))
    print(json.dumps([history]))
elif "/events?" in path:
    print(json.dumps([[dict(event="labeled",label=dict(name="blocked:device"),actor=dict(id=77))]] if Path("hold").exists() else [[]]))
else:
    sys.exit(1)
""")
    fake.chmod(0o700)
    env = dict(
        os.environ,
        PATH=str(work) + os.pathsep + os.environ["PATH"],
        DEVLOOP_APP_ID="6",
        DEVLOOP_BOT_ID="5",
        DEVLOOP_BOT_LOGIN="sample[bot]",
    )
    cmd = [binary, "--repo", "sample/project", "recover", "3"]
    result = json.loads(subprocess.check_output(cmd, cwd=work, env=env))
    assert result["status"] == "pending" and result["run"] is None
    (work / "hold").touch()
    assert subprocess.run(cmd, cwd=work, env=env, capture_output=True).returncode == 1
    request = json.loads((work / "requests").read_text())
    assert (
        request["action"] == "unblock"
        and request["revision"] == 2
        and request["data"]["reason"] == "environment"
    )
