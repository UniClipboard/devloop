"""Exercise authority_e2e.main over real CLI processes and a durable gh fixture."""

from concurrent.futures import ThreadPoolExecutor
from copy import deepcopy
from datetime import datetime, timezone, timedelta
import json
from threading import Lock

from issue_service import MARKER, APP, REPO, run, comment

INTERRUPTED = "GitHub request failed"


def fresh():
    return dict(
        issue=dict(
            number=1,
            created_at="2026-12-16T01:00:00Z",
            state="open",
            labels=[dict(name="bug")],
            history=[],
        ),
        events=[],
    )


def exercise(binary):
    state = fresh()
    checks = []

    def status():
        return run(binary, state, "--repo", REPO, "status", "1")

    def send(actor, action, revision, error=None, **data):
        # Match the workflow concurrency group, including the read before each write.
        req = dict(
            v=1, id=actor + str(revision), action=action, revision=revision, data=data
        )
        before = deepcopy(state["issue"])
        run(
            binary, state, "action", "transition", actor=actor, request=req, error=error
        )
        if (
            error
            and error != INTERRUPTED
            and not state.get("during_delete")
            and not state.get("human")
        ):
            assert before == state["issue"], (action, error)

    def labels():
        return {v["name"] for v in state["issue"]["labels"]}

    def history():
        return state["issue"]["history"]

    def age(minutes):
        # Shift confirmed timestamps together, without a test clock in the binary.
        for index, row in enumerate(history()):
            e = json.loads(row["body"].split(MARKER)[1][:-4])
            e["at"] = (
                datetime.fromisoformat(e["at"].replace("Z", "+00:00"))
                - timedelta(minutes=minutes)
            ).isoformat()
            history()[index] = comment(MARKER + json.dumps(e) + " -->")

    create = dict(required=["app"], channels=[])
    legacy = dict(
        user=dict(login="worker"),
        body='<!-- unic-bus: {"state":"claimed","owner":"worker"} -->',
    )
    for field, item, reason in [
        ("history", legacy, "legacy ownership"),
        (
            "labels",
            dict(name="status:in-progress"),
            "legacy status or ineligible issue",
        ),
    ]:
        state["issue"][field].append(item)
        send("lead", "create", 0, reason, **create)
        state["issue"][field].pop()
    state["pulls"] = [dict(number=9, body="Refs #1")]
    send("lead", "create", 0, "linked PR", **create)
    state["pulls"] = []
    history().append(dict(legacy, user=dict(login="reader")))
    send("lead", "create", 0, **create)
    send("lead", "ready", 1)
    history().append(legacy)
    send("new", "claim", 2, "legacy ownership")
    history().pop()
    send("new", "claim", 2)
    assert status()["state"]["owner"] == "new"
    checks.extend(
        ["legacy-marker", "legacy-status", "linked-pr", "reader", "legacy-claim"]
    )
    state = fresh()
    send("lead", "create", 0, capabilities=["go"], **create)
    send("lead", "ready", 1)
    state["issue"]["labels"].append(dict(name="blocked:decision"))
    report = status()
    assert not report["actions"] and not report["drift"]["remove"]
    send("early", "claim", 2, "hold")
    state["issue"]["labels"].pop()
    send("missing", "claim", 2, "capability")
    state["fail_add"] = True

    def claim(actor):
        with serial:
            first = len(history()) == 2
            send(
                actor,
                "claim",
                2,
                INTERRUPTED if first else "stale",
                capabilities=["go"],
            )
            return actor if first else None

    serial = Lock()
    with ThreadPoolExecutor(2) as pool:
        (winner,) = [a for a in pool.map(claim, ["one", "two"]) if a]
    assert status()["drift"]["add"] == ["status:in-progress"]
    state["fail_add"] = False
    for _ in range(2):
        send(winner, "claim", 2, capabilities=["go"])
    assert len(history()) == 3 and status()["state"]["owner"] == winner
    assert labels() == {"bug", "devloop", "status:in-progress"}
    send(winner, "renew", 3, generation=1)
    age(31)
    pr = dict(
        number=2, body="Refs #1", updated_at=datetime.now(timezone.utc).isoformat()
    )
    state["pulls"] = [pr]
    send("lead", "warn", 4, "active PR", generation=1)
    state["pulls"] = [
        dict(
            pr,
            updated_at=(datetime.now(timezone.utc) - timedelta(minutes=32)).isoformat(),
        )
    ]
    send("lead", "warn", 4, generation=1)
    send("new", "takeover", 5, "grace active", generation=1, capabilities=["go"])
    age(16)
    send("new", "takeover", 5, generation=1, capabilities=["go"])
    send(winner, "renew", 6, "stale generation", generation=1)
    assert status()["state"]["generation"] == 2
    checks.extend(
        [
            "hold",
            "capability",
            "serialized-claim",
            "retry",
            "renew",
            "active-pr",
            "warn",
            "grace",
            "takeover",
            "stale-owner",
        ]
    )
    send("lead", "block", 6, reason="decision")
    assert state["reads"] == 0
    blocked = deepcopy(state)
    for action in ("unblock", "cancel"):
        state = deepcopy(blocked)
        state["events"] = state["events"][-1:]
        revision = 7
        data = dict(reason="decision") if action == "unblock" else {}
        if action == "cancel":
            send("lead", "block", 7, reason="device")
            state["events"][-1]["performed_via_github_app"] = dict(id=APP)
            revision += 1
        name = "blocked:device" if action == "cancel" else "blocked:decision"
        state["interrupt"] = name
        send("lead", action, revision, INTERRUPTED, **data)
        assert len(history()) == revision + 1 and name in labels()
        if action == "cancel":
            assert "blocked:decision" not in labels()
        del state["interrupt"]
        stale = deepcopy(state)
        for retry in (True, False):
            state = deepcopy(stale)
            if retry:
                send("lead", action, revision, **data)
            else:
                send("lead", "reconcile", revision + 1)
            assert (
                state["reads"] == 3
                and name not in labels()
                and len(history()) == revision + 1
            )
            assert state["issue"]["state"] == (
                "closed" if action == "cancel" else "open"
            )
            checks.append(action + ("-retry" if retry else "-reconcile"))
        latest = next(
            e for e in reversed(stale["events"]) if e["label"]["name"] == name
        )
        human = dict(latest, id=100, actor=dict(id=42))
        for fail in (False, True):
            state = deepcopy(stale)
            state.update(during_delete=name, fail_add=fail, human=human, latest=latest)
            send("lead", "reconcile", revision + 1, INTERRUPTED if fail else "hold")
            state.update(during_delete=None, fail_add=False)
            assert name in status()["holds"]
            send("lead", "reconcile", revision + 1, "hold")
            assert (
                name in labels()
                and state["issue"]["state"] == "open"
                and name in status()["holds"]
            )
            state["events"].append(dict(human, event="unlabeled", id=102))
            state["issue"]["labels"].remove(dict(name=name))
            assert not status()["holds"]
            checks.append(action + ("-restore-retry" if fail else "-restore"))
        for case, change in [
            ("human", human),
            ("unknown-actor", dict(latest, actor=None)),
            ("missing-id", dict(latest, id=None)),
            ("removed", dict(latest, event="unlabeled")),
            ("other-app", dict(latest, performed_via_github_app=dict(id=42))),
            ("race-human", human),
            ("race-app", dict(latest, id=101)),
        ]:
            state = deepcopy(stale)
            if case.startswith("race-"):
                state["replacement"] = change
            else:
                state["events"].append(change)
            send("lead", "reconcile", revision + 1, "hold")
            assert name in labels() and state["issue"]["state"] == "open"
            checks.append(action + "-" + case)
    return checks
