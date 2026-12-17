"""Exercise isolated relays and a real offline CLI scanner with two daemons."""

import http.server
import json
import os
from pathlib import Path
import secrets
import subprocess
import tempfile
import threading


class Relay(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def reply(self, value=None):
        self.send_response(200 if value is not None else 204)
        self.end_headers()
        if value is not None:
            self.wfile.write(json.dumps(value).encode())

    def do_POST(self):
        server = self.server
        assert self.headers["Authorization"] == "Bearer " + server.token
        if self.path == "/v1/leases":
            if server.queue:
                return self.reply(
                    dict(
                        ID="lease",
                        Event=dict(
                            server.scope,
                            Issue=42,
                            Version=1,
                            Received=1,
                            Delivery="duplicate",
                        ),
                    )
                )
        elif self.path == "/v1/leases/lease/ack":
            server.queue -= 1
        else:
            return self.send_error(404)
        self.reply()

    def do_GET(self):
        scope = self.server.scope
        url = "/repos/" + scope["Name"]
        if self.path == url:
            return self.reply(dict(id=scope["Repository"], full_name=scope["Name"]))
        issue = dict(
            number=42,
            title="Export [CSV] $HOME",
            state="open",
            labels=[dict(name="devloop")],
            history=[],
            prs=[],
            created_at="2026-12-16T00:00:00Z",
            repository_url=self.server.endpoint + url,
        )
        if self.path.startswith(url + "/issues/42/events?"):
            return self.reply(
                [
                    dict(
                        id=1,
                        event="labeled",
                        created_at="2026-12-16T08:00:00Z",
                        label=dict(name="devloop"),
                        actor=dict(id=101, type="User"),
                    )
                ]
            )
        if self.path == url + "/issues/42":
            return self.reply(issue)
        if self.path == "/scan":
            return self.reply(
                [issue, dict(issue, number=43, created_at=None)]
                if self.server.partial
                else [issue]
            )
        self.send_error(404)


def exercise(binary, fake):
    servers = []
    with tempfile.TemporaryDirectory() as folder:
        try:
            for index in range(2):
                server = http.server.HTTPServer(("127.0.0.1", 0), Relay)
                servers.append(server)
                server.endpoint = "http://127.0.0.1:" + str(server.server_port)
                server.scope = dict(
                    Name="example/project" + str(index),
                    Repository=600 + index,
                    HookID=700 + index,
                    Operator=101,
                    Label="devloop",
                )
                server.token = secrets.token_hex(24)
                server.queue = 2
                server.partial = index == 1
                server.work = Path(folder) / str(index)
                server.work.mkdir()
                (server.work / "case").write_text("dispatch")
                (server.work / "expected").write_text(server.scope["Name"])
                profile = dict(
                    server.scope,
                    FixtureAPI=server.endpoint,
                    Relay=server.endpoint,
                    Workspace="workspace",
                    Machine="machine",
                    Agent="agent",
                    CLI=[str(fake)],
                )
                (server.work / "worker.json").write_text(json.dumps(profile))
                threading.Thread(target=server.serve_forever, daemon=True).start()

            def launch(s, db="worker.db"):
                return subprocess.Popen(
                    [
                        binary,
                        "-config",
                        "worker.json",
                        "-state",
                        db,
                        "-report",
                        "status.json",
                        "-budget",
                        "1500ms",
                        "-poll",
                        "120ms",
                        "dispatch-fixture",
                    ],
                    cwd=s.work,
                    env=dict(PATH=os.environ["PATH"], DEVLOOP_CONSUMER=s.token),
                    stderr=subprocess.PIPE,
                    text=True,
                )

            def both():
                workers = [launch(s) for s in servers]
                for p in workers:
                    _, err = p.communicate(timeout=10)
                    assert p.returncode == 4, err
                assert all(s.queue == 0 for s in servers)

            both()
            assert not (servers[1].work / "starts").exists()
            assert (servers[0].work / "starts").exists()
            servers[1].partial = False
            both()
            for s in servers:
                s.queue = 1
            both()
            collision = launch(servers[1], str(servers[0].work / "worker.db"))
            assert collision.wait(timeout=5) == 2
            keys = []
            for s in servers:
                record = json.loads((s.work / "status-42.json").read_text())
                key = str(s.scope["Repository"]) + ":42:intake"
                assert record["Key"] == key and record["Phase"] == "bound"
                assert (s.work / "starts").read_text().splitlines() == [
                    "#42 [Export [CSV] $HOME]"
                ]
                keys.append(key)
            return dict(
                keys=keys,
                starts=2,
                restarts=2,
                partial_blocked=True,
                shared_state_rejected=True,
            )
        finally:
            for s in servers:
                s.shutdown()
                s.server_close()
