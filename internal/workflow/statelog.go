package workflow

import (
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/UniClipboard/devloop/internal/attestation"
	"github.com/UniClipboard/devloop/internal/devhome"
	"github.com/UniClipboard/devloop/internal/policy"
	"github.com/pelletier/go-toml/v2"
)

const (
	stateLogMarker        = "<!-- unic-devloop-log-v1: "
	stateArtifactName     = "devloop-state"
	maxSingleCommentBytes = 64000
	maxDisplayedHistory   = 25
)

var statePublicKey, statePrivateKey string

// TakeStateKeys runs once at process startup, before any child can inherit keys.
// Keep file paths unresolved so the reader can reread a mounted public key.
func TakeStateKeys(writer bool) {
	statePublicKey = os.Getenv("DEVLOOP_STATE_PUBLIC_KEY")
	statePrivateKey = ""
	if writer {
		statePrivateKey = os.Getenv("DEVLOOP_STATE_PRIVATE_KEY")
	}
	os.Unsetenv("DEVLOOP_STATE_PUBLIC_KEY")
	os.Unsetenv("DEVLOOP_STATE_PRIVATE_KEY")
}

func StatePublicKey() string {
	if statePublicKey != "" {
		return statePublicKey
	}
	return os.Getenv("DEVLOOP_STATE_PUBLIC_KEY")
}

func loadPEM(value string) string {
	val := strings.TrimSpace(value)
	if val == "" {
		return ""
	}
	if strings.Contains(val, "-----BEGIN") {
		return val
	}
	if raw, err := os.ReadFile(val); err == nil {
		return strings.TrimSpace(string(raw))
	}
	return val
}

func stateSigningKey() []byte {
	pem := loadPEM(statePrivateKey)
	require(pem != "", "missing DEVLOOP_STATE_PRIVATE_KEY")
	return []byte(pem)
}

func configuredStateKey(repo string) string {
	home := must(devhome.Resolve(""))
	path := filepath.Join(home, "config.toml")
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return ""
	}
	require(err == nil, "cannot read "+path)
	var cfg struct {
		Repositories map[string]struct {
			StatePublicKey string `toml:"state_public_key"`
		} `toml:"repositories"`
	}
	require(toml.Unmarshal(data, &cfg) == nil, "invalid "+path)
	var key string
	for name, entry := range cfg.Repositories {
		if strings.EqualFold(name, repo) {
			require(key == "", "duplicate repository in "+path)
			key = entry.StatePublicKey
			require(filepath.IsLocal(key), "expected relative state_public_key in "+path)
		}
	}
	if key == "" {
		return ""
	}
	pem := strings.TrimSpace(string(must(os.ReadFile(filepath.Join(home, key)))))
	require(pem != "", "empty state_public_key in "+path)
	return pem
}

func stateVerifyPublicKey(repo string) string {
	if pub := loadPEM(StatePublicKey()); pub != "" {
		return pub
	}
	if pub := configuredStateKey(repo); pub != "" {
		return pub
	}
	if priv := loadPEM(statePrivateKey); priv != "" {
		pub, err := attestation.DerivePublicPEM([]byte(priv))
		require(err == nil && pub != "", "invalid DEVLOOP_STATE_PRIVATE_KEY")
		return pub
	}
	require(false, "missing DEVLOOP_STATE_PUBLIC_KEY or repository state_public_key in config.toml")
	return ""
}

func extractStateLog(body string) object {
	require(strings.Count(body, stateLogMarker) == 1 && strings.HasSuffix(body, " -->"), "ambiguous state log")
	_, raw, _ := strings.Cut(body, stateLogMarker)
	doc := obj(decode([]byte(strings.TrimSuffix(raw, " -->"))))
	require(doc != nil, "invalid state log")
	return doc
}

func (c *client) verifyStateLog(n int, doc object, expectedFirstPrev string) ([]object, []object) {
	require(num(doc["v"]) == 1 && str(doc["repo"]) == c.repo && num(doc["issue"]) == n, "state log scope mismatch")
	entries := rows(doc["entries"])
	require(len(entries) > 0, "empty state log")
	pub := stateVerifyPublicKey(c.repo)
	events := make([]object, 0, len(entries))
	for idx, entry := range entries {
		ev := obj(entry["event"])
		require(ev != nil && num(ev["issue"]) == n, "wrong issue")
		prev := str(entry["prev"])
		if idx == 0 {
			require(prev == expectedFirstPrev, "broken state log chain")
		} else {
			require(prev == str(entries[idx-1]["sha256"]), "broken state log chain")
		}
		msg := attestation.StateEntryMessage(c.repo, n, prev, encode(ev))
		require(sha256Hex(msg) == str(entry["sha256"]), "corrupted state log entry")
		sig, err := hex.DecodeString(str(entry["sig"]))
		require(err == nil && attestation.VerifyState(pub, msg, sig), "invalid state log signature")
		events = append(events, ev)
	}
	return events, entries
}

func (c *client) loadStateArtifact(i object) {
	n := num(i["number"])
	listPath := fmt.Sprintf("repos/%s/issues/%d/artifacts", c.repo, n)
	var matchNum int
	for _, entry := range c.listArtifacts(listPath) {
		if str(entry["name"]) == stateArtifactName {
			require(matchNum == 0, "ambiguous state log")
			matchNum = num(entry["number"])
			require(matchNum > 0, "invalid GitHub response")
		}
	}
	if matchNum > 0 {
		art, _ := c.getArtifact("issue", n, 0, matchNum)
		require(art != nil, "missing state artifact")
		i["state_artifact"] = art
	}
}

func (c *client) createIssueArtifact(n int, name, artType, body string) object {
	endpoint := fmt.Sprintf("repos/%s/issues/%d/artifacts", c.repo, n)
	payload := object{"name": name, "type": artType, "body": body}
	raw := gh(payload, "api", "-X", "POST", endpoint, "--input", "-")
	art, _ := unwrapArtifact(obj(decode([]byte(raw))))
	require(art != nil && num(art["number"]) > 0, "invalid GitHub response")
	if str(art["body"]) == "" {
		art, _ = c.getArtifact("issue", n, 0, num(art["number"]))
		require(art != nil, "invalid GitHub response")
	}
	return art
}

func (c *client) patchIssueArtifact(n, artNum int, name, body string) object {
	endpoint := fmt.Sprintf("repos/%s/issues/%d/artifacts/%d", c.repo, n, artNum)
	payload := object{"name": name, "body": body}
	raw := gh(payload, "api", "-X", "PATCH", endpoint, "--input", "-")
	art, _ := unwrapArtifact(obj(decode([]byte(raw))))
	require(art != nil && num(art["number"]) == artNum, "invalid GitHub response")
	if str(art["body"]) == "" {
		art, _ = c.getArtifact("issue", n, 0, artNum)
		require(art != nil, "invalid GitHub response")
	}
	return art
}

func (c *client) patchComment(commentID int, body string) object {
	endpoint := fmt.Sprintf("repos/%s/issues/comments/%d", c.repo, commentID)
	raw := gh(object{"body": body}, "api", "-X", "PATCH", endpoint, "--input", "-")
	comment := obj(decode([]byte(raw)))
	require(comment != nil && num(comment["id"]) == commentID, "invalid GitHub response")
	return comment
}

func compactEventSummary(e object) string {
	a, d := str(e["action"]), obj(e["data"])
	switch a {
	case "create":
		lvl := str(d["level"])
		if lvl == "" {
			lvl = "L0"
		}
		return fmt.Sprintf("level `%s`, required `%s`", lvl, strings.Join(list(d["required"]), ", "))
	case "check":
		return fmt.Sprintf("PR #%d (`%s`)", num(d["pr"]), shortSHA(str(d["head"])))
	case "block", "unblock":
		return fmt.Sprintf("reason `%s`", sanitizeSummaryText(str(d["reason"])))
	case "repair":
		return sanitizeSummaryText(str(d["problem"]))
	case "merge":
		return fmt.Sprintf("commit `%s`", shortSHA(str(d["commit"])))
	case "publish":
		return fmt.Sprintf("%s `%s`", sanitizeSummaryText(str(d["channel"])), sanitizeSummaryText(str(d["version"])))
	case "evidence":
		return fmt.Sprintf("gate %d `%s`", num(d["gate"]), sanitizeSummaryText(str(obj(d["evidence"])["result"])))
	default:
		if ev := obj(d["evidence"]); ev != nil && text(ev["result"]) {
			return fmt.Sprintf("`%s`", sanitizeSummaryText(str(ev["result"])))
		}
		return "—"
	}
}

func shortSHA(s string) string {
	if len(s) > 7 {
		return s[:7]
	}
	return s
}

func renderStateLogMarkdown(s object, allEvents []object, doc object) string {
	var b strings.Builder
	phase := sanitizeSummaryText(str(s["phase"]))
	rev := num(s["revision"])
	fmt.Fprintf(&b, "### DevLoop Status — `%s` (revision %d)\n\n", phase, rev)
	b.WriteString("| Field | Value |\n|---|---|\n")
	fmt.Fprintf(&b, "| **Phase** | `%s` |\n", phase)
	if lvl := str(s["level"]); lvl != "" {
		fmt.Fprintf(&b, "| **Level** | `%s` |\n", sanitizeSummaryText(lvl))
	}
	if owner := str(s["owner"]); owner != "" {
		fmt.Fprintf(&b, "| **Owner** | `@%s` (gen %d, lease until `%s`) |\n", sanitizeSummaryText(owner), num(s["generation"]), sanitizeSummaryText(str(s["until"])))
	} else {
		b.WriteString("| **Owner** | unassigned |\n")
	}
	if cand := obj(s["candidate"]); cand != nil && num(cand["pr"]) > 0 {
		fmt.Fprintf(&b, "| **Candidate** | PR #%d (`%s` on `%s`) |\n", num(cand["pr"]), shortSHA(str(cand["head"])), shortSHA(str(cand["base"])))
	}
	blockers := list(s["blockers"])
	if len(blockers) > 0 {
		fmt.Fprintf(&b, "| **Blockers** | `%s` |\n", sanitizeSummaryText(strings.Join(blockers, "`, `")))
	} else {
		b.WriteString("| **Blockers** | none |\n")
	}

	total := len(allEvents)
	start := 0
	if total > maxDisplayedHistory {
		start = total - maxDisplayedHistory
	}
	if start == 0 {
		fmt.Fprintf(&b, "\n<details>\n<summary>Revision history (%d transitions)</summary>\n\n", total)
	} else {
		fmt.Fprintf(&b, "\n<details>\n<summary>Revision history (showing latest %d of %d transitions)</summary>\n\n", total-start, total)
	}
	b.WriteString("| Rev | Action | Actor | Time (UTC) | Summary |\n|---|---|---|---|---|\n")
	for _, ev := range allEvents[start:] {
		fmt.Fprintf(&b, "| %d | `%s` | `@%s` | `%s` | %s |\n",
			num(ev["revision"])+1,
			sanitizeSummaryText(str(ev["action"])),
			sanitizeSummaryText(str(ev["actor"])),
			sanitizeSummaryText(str(ev["at"])),
			compactEventSummary(ev))
	}
	b.WriteString("\n</details>\n\n")
	raw := strings.ReplaceAll(string(encode(doc)), "-", `\u002d`)
	b.WriteString(stateLogMarker)
	b.WriteString(raw)
	b.WriteString(" -->")
	return b.String()
}

func humanNotification(pol *policy.Config, a string, d, prior, s object) string {
	if pol.Repository.StateLog.Notifications != "human_only" {
		return ""
	}
	lvl := str(s["level"])
	if lvl == "" {
		lvl = "L0"
	}
	spec := pol.LevelSpecFor(lvl)
	if a == "block" && one(str(d["reason"]), "decision", "visual") {
		return fmt.Sprintf("**Action required:** Issue is blocked on `blocked:%s` (revision %d) and awaits human input.", str(d["reason"]), num(s["revision"]))
	}
	if str(prior["phase"]) != "planning" && s["phase"] == "planning" && spec.Policy.Gates.Gate1 == "required_human" {
		return fmt.Sprintf("**Action required (Gate 1):** `%s` task entered `planning` (revision %d) and requires human plan approval.", lvl, num(s["revision"]))
	}
	if a == "verify" && s["phase"] == "in-review" && spec.Policy.Gates.Gate4.Merge == "manual" {
		cand := obj(s["candidate"])
		return fmt.Sprintf("**Action required (Gate 4):** `%s` PR #%d (`%s`) passed verification and awaits human approval and manual merge.", lvl, num(cand["pr"]), shortSHA(str(cand["head"])))
	}
	return ""
}

func (c *client) findCompactStateLog(i object) (source string, commentIdx int, commentID int, artNum int, entries []object) {
	if i["branch_log"] != nil {
		for _, e := range c.events(i) {
			entries = append(entries, object{"event": e})
		}
		return "protected_branch", -1, 0, 0, entries
	}
	id := c.identity()
	n := num(i["number"])
	commentIdx = -1
	legacyCount := 0
	var lastLegacy object
	var logDoc object

	for idx, comment := range rows(i["history"]) {
		user := obj(comment["user"])
		body := str(comment["body"])
		if user["login"] != id.login {
			continue
		}
		if strings.Contains(body, marker) {
			require(user["type"] == "Bot" && num(user["id"]) == id.bot && num(obj(comment["performed_via_github_app"])["id"]) == id.app &&
				strings.Count(body, marker) == 1 && strings.HasSuffix(body, " -->") && text(comment["created_at"]) && str(comment["created_at"]) == str(comment["updated_at"]), "ambiguous control comment")
			_, raw, _ := strings.Cut(body, marker)
			lastLegacy = obj(decode([]byte(strings.TrimSuffix(raw, " -->"))))
			legacyCount++
		}
		if strings.Contains(body, stateLogMarker) {
			require(logDoc == nil, "ambiguous state log")
			require(user["type"] == "Bot" && num(user["id"]) == id.bot && num(obj(comment["performed_via_github_app"])["id"]) == id.app, "ambiguous state log")
			logDoc = extractStateLog(body)
			source = "single_comment"
			commentIdx = idx
			commentID = num(comment["id"])
		}
	}
	if art := obj(i["state_artifact"]); art != nil {
		require(logDoc == nil, "ambiguous state log")
		require(str(art["name"]) == stateArtifactName && str(art["type"]) == "generic", "ambiguous state log")
		logDoc = extractStateLog(str(art["body"]))
		source = "issue_artifact"
		artNum = num(art["number"])
	}
	if logDoc != nil {
		firstPrev := ""
		if legacyCount > 0 {
			firstPrev = sha256Hex(encode(lastLegacy))
		}
		_, entries = c.verifyStateLog(n, logDoc, firstPrev)
	}
	return source, commentIdx, commentID, artNum, entries
}
