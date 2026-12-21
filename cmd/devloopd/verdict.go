package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/UniClipboard/devloop/internal/attestation"
)

func stageJSON(value any) (string, error) {
	f, err := os.CreateTemp("", "devloop-gate-*.json")
	if err != nil {
		return "", err
	}
	err = json.NewEncoder(f).Encode(value)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

func submitVerdict(ctx context.Context, c Config, view snapshot, impl, v Receipt, raw string, queue *reviewQueue) (string, error) {
	s := view.State
	k := s.Candidate
	var report map[string]string
	if json.Unmarshal([]byte(raw), &report) != nil || report["head"] != k.Head || report["base"] != k.Base {
		return "", errors.New("wrong verifier scope")
	}
	receipt := map[string]any{"issue": c.Issue, "gate": 3, "pr": k.PR, "time": v.Updated}
	for _, field := range strings.Fields("head base result environment execution harness checks findings") {
		if strings.TrimSpace(report[field]) == "" {
			return "", errors.New("missing verifier field: " + field)
		}
		receipt[field] = report[field]
	}
	action, phase := "verify", "in-review"
	data := map[string]any{"generation": s.Generation}
	switch report["result"] {
	case "passed":
		if len(view.resourceIDs) > 0 {
			summary, err := view.checkResourceReceipt(report["resource_receipt"])
			if err != nil {
				return "", err
			}
			receipt["resources"] = summary
		}
	case "failed":
		action, phase = "repair", "repair"
		data["problem"] = "independent verification failed"
	case "blocked":
		action, phase = "evidence", "blocked"
		data["gate"] = 3
	default:
		return "", errors.New("invalid verifier result")
	}
	file, err := stageJSON(receipt)
	if err != nil {
		return "", err
	}
	defer os.Remove(file)
	n := strconv.Itoa(c.Issue)
	var batch []map[string]any
	if err = policy(ctx, c, &batch, "receipts", n, file); err != nil {
		return "", err
	}
	if len(batch) != 1 {
		return "", errors.New("missing published observation")
	}
	gate3Digest, _ := batch[0]["sha256"].(string)
	if gate3Digest == "" {
		return "", errors.New("missing published observation digest")
	}
	if c.OrcaVerifier != nil && !sameReview(ctx, c, view) {
		return "", errors.New("review scope changed before submission")
	}
	proof := attestation.Scope{
		Repository: c.Name, Issue: c.Issue, Revision: s.Revision, Generation: s.Generation,
		PR: k.PR, Head: k.Head, Base: k.Base, Gate2: s.Observations["2"].SHA256,
		Gate3: gate3Digest, Result: report["result"],
		Implementer: fingerprint(impl.SessionID), Verifier: fingerprint(v.SessionID), Turn: fingerprint(v.UserTurnID),
	}
	binding := map[string]any{"implementer": proof.Implementer, "verifier": proof.Verifier, "turn": proof.Turn}
	if c.checkApp != 0 {
		id, err := c.publishCheck(ctx, attestation.CheckName, k.Head, proof.Digest())
		if err != nil {
			return "", err
		}
		binding["check_run"] = id
	} else {
		binding["scope"] = proof.Digest()
	}
	data["session_proof"] = binding
	data["evidence"] = batch[0]
	req := map[string]any{"v": 1, "action": action, "revision": s.Revision, "id": "gate3-" + proof.Turn, "data": data}
	path, err := stageJSON(req)
	if err != nil {
		return "", err
	}
	defer os.Remove(path)
	var notice *reviewDelivery
	if queue != nil {
		notice, err = queue.prepare(c, view, impl, v.Key, report, gate3Digest, req)
		if err != nil {
			return "", err
		}
	}
	var confirmation struct{ Status, Phase, ID string }
	err = policy(ctx, c, &confirmation, "request", n, path, "--wait")
	if err != nil || confirmation.Status != "confirmed" || confirmation.ID != req["id"] {
		if notice == nil || !notice.recoverApp(ctx, c) {
			return "", errors.New("unconfirmed gate request")
		}
		confirmation.Phase = notice.Phase
	}
	if phase == "repair" && confirmation.Phase == "planning" {
		phase = "planning"
	} else if confirmation.Phase != map[string]string{"in-review": "in-review", "repair": "in-progress", "blocked": "verifying"}[phase] {
		return "", errors.New("unexpected confirmed phase")
	}
	if notice != nil {
		if notice.Stage == "app_pending" {
			notice.confirm(confirmation.Phase)
		}
		if err = queue.checkpoint(); err != nil {
			return "", err
		}
	}
	return phase, nil
}

// submitCIOnlyVerify advances candidates configured with gate3.mode=ci_only
// without launching an extra Verifier LLM session.
func submitCIOnlyVerify(ctx context.Context, c Config, view snapshot) (string, error) {
	s := view.State
	k := s.Candidate
	shortHead := k.Head
	if len(shortHead) > 12 {
		shortHead = shortHead[:12]
	}
	receipt := map[string]any{
		"issue":       c.Issue,
		"gate":        3,
		"pr":          k.PR,
		"head":        k.Head,
		"base":        k.Base,
		"result":      "passed",
		"environment": "GitHub",
		"execution":   fmt.Sprintf("ci-only-%s-%d", shortHead, s.Revision),
		"harness":     "ci_only",
		"time":        time.Now().UTC().Format(time.RFC3339),
	}
	file, err := stageJSON(receipt)
	if err != nil {
		return "", err
	}
	defer os.Remove(file)
	n := strconv.Itoa(c.Issue)
	var batch []map[string]any
	if err = policy(ctx, c, &batch, "receipts", n, file); err != nil {
		return "", err
	}
	if len(batch) != 1 {
		return "", errors.New("missing published observation")
	}
	req := map[string]any{
		"v":        1,
		"action":   "verify",
		"revision": s.Revision,
		"id":       fmt.Sprintf("gate3-ci-%d", s.Revision),
		"data": map[string]any{
			"generation": s.Generation,
			"evidence":   batch[0],
		},
	}
	path, err := stageJSON(req)
	if err != nil {
		return "", err
	}
	defer os.Remove(path)
	var confirmation struct{ Status, Phase string }
	if err = policy(ctx, c, &confirmation, "request", n, path, "--wait"); err != nil {
		return "", err
	}
	if confirmation.Status != "confirmed" || confirmation.Phase != "in-review" {
		return "", errors.New("unconfirmed ci-only gate 3 transition")
	}
	return "in-review", nil
}
