package workflow

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"
)

const receiptMarker = "<!-- devloop-receipt-v1: "

var (
	artifactNameRe   = regexp.MustCompile(`^devloop-[a-z0-9][a-z0-9-]{0,119}$`)
	attachmentSlugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,47}$`)
)

type attachmentInput struct {
	slug    string
	artType string
	file    string
}

func sha256Hex(b []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func evidenceStore(o object) string {
	if o == nil || o["store"] == nil {
		return "branch"
	}
	s, ok := o["store"].(string)
	if !ok || s == "" {
		return "invalid"
	}
	return s
}

func validArtifactRef(a object) bool {
	if a == nil || num(a["number"]) <= 0 || !artifactNameRe.MatchString(str(a["name"])) {
		return false
	}
	switch str(a["target"]) {
	case "pr":
		return len(a) == 5 && num(a["pr"]) > 0 && sha(str(a["commit_oid"]))
	case "issue":
		return len(a) == 3 && a["pr"] == nil && a["commit_oid"] == nil
	default:
		return false
	}
}

func normalizeArtifactText(b []byte) string {
	require(utf8.Valid(b), "invalid UTF-8 artifact")
	require(!bytes.ContainsRune(b, 0), "binary artifact unsupported")
	s := strings.ReplaceAll(string(b), "\r\n", "\n")
	require(!strings.ContainsRune(s, '\r'), "invalid carriage return in artifact")
	return s
}

func sanitizeSummaryText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return strings.ReplaceAll(s, "<!--", "&lt;!--")
}

func renderReceiptMarkdown(v object) string {
	var b strings.Builder
	if act := str(v["action"]); act != "" {
		fmt.Fprintf(&b, "# DevLoop %s — %s\n\n", sanitizeSummaryText(act), sanitizeSummaryText(str(v["result"])))
	} else {
		fmt.Fprintf(&b, "# DevLoop Gate %d — %s\n\n", num(v["gate"]), sanitizeSummaryText(str(v["result"])))
	}
	fmt.Fprintf(&b, "- **Issue:** #%d\n", num(v["issue"]))
	if pr := num(v["pr"]); pr > 0 {
		fmt.Fprintf(&b, "- **PR:** #%d\n", pr)
	}
	if head := str(v["head"]); head != "" {
		if base := str(v["base"]); base != "" {
			fmt.Fprintf(&b, "- **Commit:** `%s` on `%s`\n", head, base)
		} else {
			fmt.Fprintf(&b, "- **Commit:** `%s`\n", head)
		}
	}
	fmt.Fprintf(&b, "- **Result:** `%s`\n", sanitizeSummaryText(str(v["result"])))
	if execName := str(v["execution"]); execName != "" {
		fmt.Fprintf(&b, "- **Execution:** `%s` (`%s`, `%s`)\n",
			sanitizeSummaryText(execName),
			sanitizeSummaryText(str(v["environment"])),
			sanitizeSummaryText(str(v["harness"])))
	}
	if ts := str(v["time"]); ts != "" {
		fmt.Fprintf(&b, "- **Recorded (UTC):** `%s`\n", sanitizeSummaryText(ts))
	}
	if str(v["result"]) == "skipped" {
		fmt.Fprintf(&b, "- **Skip Policy:** %s — %s\n",
			sanitizeSummaryText(str(v["policy"])),
			sanitizeSummaryText(str(v["reason"])))
	}
	if checks := str(v["checks"]); strings.TrimSpace(checks) != "" {
		b.WriteString("\n## Checks\n\n")
		b.WriteString(sanitizeSummaryText(checks))
		b.WriteString("\n")
	}
	if findings := str(v["findings"]); strings.TrimSpace(findings) != "" {
		b.WriteString("\n## Findings\n\n")
		b.WriteString(sanitizeSummaryText(findings))
		b.WriteString("\n")
	}
	if v["attachments"] != nil {
		atts := rows(v["attachments"])
		if len(atts) > 0 {
			b.WriteString("\n## Attachments\n\n")
			for _, att := range atts {
				fmt.Fprintf(&b, "- `%s` (#%d, `%s`, sha256 `%s`)\n",
					sanitizeSummaryText(str(att["name"])),
					num(att["number"]),
					sanitizeSummaryText(str(att["type"])),
					sanitizeSummaryText(str(att["sha256"])))
			}
		}
	}
	raw := strings.ReplaceAll(string(encode(v)), "-", `\u002d`)
	b.WriteString("\n")
	b.WriteString(receiptMarker)
	b.WriteString(raw)
	b.WriteString(" -->")
	return b.String()
}

func extractReceiptFromMarkdown(body string) object {
	require(strings.Count(body, receiptMarker) == 1 && strings.HasSuffix(body, " -->"), "ambiguous receipt envelope")
	_, raw, _ := strings.Cut(body, receiptMarker)
	v := obj(decode([]byte(strings.TrimSuffix(raw, " -->"))))
	require(v != nil, "invalid receipt envelope")
	return v
}

func unwrapArtifact(resp object) (object, []object) {
	if resp == nil {
		return nil, nil
	}
	var vers []object
	if raw, ok := resp["versions"]; ok && raw != nil {
		vers = rows(raw)
	}
	if inner := obj(resp["artifact"]); inner != nil {
		return inner, vers
	}
	return resp, vers
}

func (c *client) listArtifacts(basePath string) []object {
	out := []object{}
	sep := "?"
	if strings.Contains(basePath, "?") {
		sep = "&"
	}
	for page := 1; ; page++ {
		raw := gh(nil, "api", fmt.Sprintf("%s%sper_page=100&page=%d", basePath, sep, page))
		v := decode([]byte(raw))
		var items []object
		if arr, ok := v.([]any); ok {
			items = rows(arr)
		} else if o := obj(v); o != nil && o["artifacts"] != nil {
			items = rows(o["artifacts"])
		} else {
			require(false, "invalid GitHub response")
		}
		out = append(out, items...)
		if len(items) < 100 {
			break
		}
	}
	return out
}

func (c *client) getArtifact(target string, n, pr, artNum int) (object, []object) {
	var path string
	switch target {
	case "pr":
		require(pr > 0 && artNum > 0, "invalid artifact reference")
		path = fmt.Sprintf("repos/%s/pulls/%d/artifacts/%d", c.repo, pr, artNum)
	case "issue":
		require(n > 0 && artNum > 0, "invalid artifact reference")
		path = fmt.Sprintf("repos/%s/issues/%d/artifacts/%d", c.repo, n, artNum)
	default:
		require(false, "invalid artifact reference")
	}
	return unwrapArtifact(api(path))
}

func artifactRef(target string, pr, artNum int, name, commitOID string) object {
	if target == "pr" {
		return object{"target": "pr", "pr": pr, "number": artNum, "name": name, "commit_oid": commitOID}
	}
	return object{"target": "issue", "number": artNum, "name": name}
}

func (c *client) publishSingleArtifact(target string, n, pr int, name, artType, commitOID, body, sum string) object {
	require(artifactNameRe.MatchString(name), "invalid artifact name")
	var listPath string
	if target == "pr" {
		require(pr > 0 && sha(commitOID), "invalid PR artifact scope")
		listPath = fmt.Sprintf("repos/%s/pulls/%d/artifacts?commit_oid=%s", c.repo, pr, url.QueryEscape(commitOID))
	} else {
		listPath = fmt.Sprintf("repos/%s/issues/%d/artifacts", c.repo, n)
	}
	for _, entry := range c.listArtifacts(listPath) {
		if str(entry["name"]) != name {
			continue
		}
		existingNum := num(entry["number"])
		require(existingNum > 0, "invalid GitHub response")
		existing, _ := c.getArtifact(target, n, pr, existingNum)
		require(existing != nil && str(existing["name"]) == name && str(existing["type"]) == artType, "receipt conflict")
		if target == "pr" {
			require(str(existing["commit_oid"]) == commitOID, "receipt conflict")
		}
		require(sha256Hex([]byte(str(existing["body"]))) == sum, "receipt conflict")
		return artifactRef(target, pr, existingNum, name, commitOID)
	}

	var raw string
	if target == "pr" {
		endpoint := fmt.Sprintf("repos/%s/pulls/%d/artifacts/%s", c.repo, pr, url.PathEscape(name))
		payload := object{"type": artType, "commit_oid": commitOID, "body": body}
		raw = gh(payload, "api", "-X", "PUT", endpoint, "--input", "-")
	} else {
		endpoint := fmt.Sprintf("repos/%s/issues/%d/artifacts", c.repo, n)
		payload := object{"name": name, "type": artType, "body": body}
		raw = gh(payload, "api", "-X", "POST", endpoint, "--input", "-")
	}
	created, _ := unwrapArtifact(obj(decode([]byte(raw))))
	artNum := num(created["number"])
	require(created != nil && artNum > 0, "invalid GitHub response")
	if str(created["body"]) == "" {
		created, _ = c.getArtifact(target, n, pr, artNum)
		require(created != nil, "invalid GitHub response")
	}
	require(str(created["name"]) == name && str(created["type"]) == artType, "changed receipt")
	if target == "pr" {
		require(str(created["commit_oid"]) == commitOID, "changed receipt")
	}
	require(sha256Hex([]byte(str(created["body"]))) == sum, "changed receipt")
	return artifactRef(target, pr, artNum, name, commitOID)
}

func parseReceiptsArgs(args []string) (int, []attachmentInput, []string) {
	pr := 0
	atts := []attachmentInput{}
	files := []string{}
	for j := 0; j < len(args); j++ {
		switch args[j] {
		case "--pr":
			require(pr == 0 && j+1 < len(args), "expected --pr PR")
			pr = number(args[j+1])
			j++
		case "--attach":
			require(j+1 < len(args), "expected --attach SLUG:TYPE:FILE")
			spec := args[j+1]
			j++
			slug, rest, ok1 := strings.Cut(spec, ":")
			artType, file, ok2 := strings.Cut(rest, ":")
			require(ok1 && ok2 && attachmentSlugRe.MatchString(slug) && one(artType, "embedded_html", "generic") && strings.TrimSpace(file) != "", "invalid --attach specification")
			atts = append(atts, attachmentInput{slug: slug, artType: artType, file: file})
		default:
			require(!strings.HasPrefix(args[j], "--"), "unknown option "+args[j])
			files = append(files, args[j])
		}
	}
	require(len(files) > 0, "missing receipt files")
	require(len(atts) == 0 || len(files) == 1, "--attach requires a single receipt file")
	return pr, atts, files
}

type parsedReceipt struct {
	file   string
	raw    []byte
	data   object
	obs    object
	action string
	gate   int
	target string
	pr     int
}

func parseReceiptInput(n int, prFlag int, file string) parsedReceipt {
	b := must(os.ReadFile(file))
	v := obj(decode(b))
	require(v != nil && num(v["issue"]) == n, "wrong receipt issue")
	if act := str(v["action"]); one(act, "publish", "release") {
		require(prFlag == 0 && num(v["pr"]) == 0, "publication receipt cannot target a PR")
		require(str(v["result"]) == "passed", "invalid receipt")
		o := object{"result": "passed"}
		for _, k := range []string{"time", "environment", "execution", "harness"} {
			if text(v[k]) {
				o[k] = v[k]
			}
		}
		if act == "publish" {
			require(sha(str(v["source"])), "invalid release source")
			for _, k := range strings.Fields("product platform channel version provider") {
				require(text(v[k]), "missing "+k)
			}
			if v["head"] == nil {
				v["head"] = v["source"]
			}
			require(v["head"] == v["source"], "publication not verified")
			o["head"] = v["head"]
		} else {
			require(obj(v["versions"]) != nil, "missing versions")
			if text(v["head"]) {
				require(sha(str(v["head"])), "invalid commit")
				o["head"] = v["head"]
			}
		}
		if text(v["time"]) {
			require(!stamp(v["time"]).IsZero(), "invalid receipt")
		}
		return parsedReceipt{file: file, raw: b, data: v, obs: o, action: act, target: "issue"}
	}

	g := num(v["gate"])
	require(g >= 1 && g <= 4, "invalid gate")
	o := object{}
	keys := []string{"head", "base", "result", "time", "environment", "execution", "harness"}
	if v["result"] == "skipped" {
		keys = append(keys, "policy", "reason")
	}
	for _, k := range keys {
		require(text(v[k]), "missing "+k)
		o[k] = v[k]
	}
	require(!stamp(o["time"]).IsZero() && sha(str(o["head"])) && sha(str(o["base"])) &&
		one(str(o["result"]), "pending", "running", "passed", "failed", "blocked", "skipped", "stale"), "invalid receipt")

	pr := num(v["pr"])
	if prFlag > 0 {
		require(pr == 0 || pr == prFlag, "conflicting PR number")
		pr = prFlag
		v["pr"] = prFlag
	}
	target := "issue"
	if pr > 0 {
		target = "pr"
	}
	return parsedReceipt{file: file, raw: b, data: v, obs: o, gate: g, target: target, pr: pr}
}

func (c *client) publishArtifacts(n int, prFlag int, attachments []attachmentInput, files []string) []object {
	pol := c.policy().Repository.Evidence
	parsed := make([]parsedReceipt, 0, len(files))
	for _, f := range files {
		parsed = append(parsed, parseReceiptInput(n, prFlag, f))
	}
	// Pre-read and validate all attachment files before making any write calls.
	attBodies := make([]string, len(attachments))
	attSums := make([]string, len(attachments))
	for i, att := range attachments {
		attBodies[i] = normalizeArtifactText(must(os.ReadFile(att.file)))
		attSums[i] = sha256Hex([]byte(attBodies[i]))
	}

	branchIndices := []int{}
	branchFiles := []string{}
	for idx, p := range parsed {
		if p.target == "issue" && pol.IssueFallback == "branch" {
			require(len(attachments) == 0, "--attach requires artifact storage")
			branchIndices = append(branchIndices, idx)
			branchFiles = append(branchFiles, p.file)
		}
	}

	out := make([]object, len(parsed))
	if len(branchFiles) > 0 {
		branchObs := c.publishBranch(n, branchFiles)
		for i, idx := range branchIndices {
			out[idx] = branchObs[i]
		}
	}

	for idx, p := range parsed {
		if out[idx] != nil {
			continue
		}
		if len(attachments) > 0 {
			uploaded := make([]object, 0, len(attachments))
			for i, att := range attachments {
				attName := fmt.Sprintf("devloop-att-%s-%s", att.slug, attSums[i][:12])
				ref := c.publishSingleArtifact(p.target, n, p.pr, attName, att.artType, str(p.obs["head"]), attBodies[i], attSums[i])
				uploaded = append(uploaded, object{
					"name":   attName,
					"number": ref["number"],
					"type":   att.artType,
					"sha256": attSums[i],
				})
			}
			p.data["attachments"] = uploaded
		}
		body := renderReceiptMarkdown(p.data)
		sum := sha256Hex([]byte(body))
		var name, artType string
		if p.action != "" {
			name = fmt.Sprintf("devloop-%s-%s", p.action, sum[:12])
			artType = "generic"
		} else {
			name = fmt.Sprintf("devloop-g%d-%s", p.gate, sum[:12])
			if p.gate == 1 && p.target == "issue" {
				artType = "plan"
			} else {
				artType = "generic"
			}
		}
		ref := c.publishSingleArtifact(p.target, n, p.pr, name, artType, str(p.obs["head"]), body, sum)
		obs := p.obs
		obs["store"] = "artifact"
		obs["artifact"] = ref
		obs["sha256"] = sum
		out[idx] = obs
	}
	return out
}

func (c *client) checkEvidenceStorePolicy(a string, d, o object) {
	pol := c.policy().Repository.Evidence
	store := evidenceStore(o)
	if pol.Store == "branch" {
		require(store == "branch", "unsupported evidence store")
		return
	}
	if store == "artifact" {
		return
	}
	// pol.Store == "artifact" and caller supplied legacy "branch":
	// allow only when issue_fallback == "branch" and action is issue-scoped.
	issueScoped := one(a, "ready", "publish", "release") || (a == "evidence" && num(d["gate"]) == 2)
	require(store == "branch" && pol.IssueFallback == "branch" && issueScoped, "unsupported evidence store")
}

func (c *client) verifyArtifactEvidence(n int, a string, d, s, o object) object {
	art := obj(o["artifact"])
	require(validArtifactRef(art), "invalid artifact reference")
	target := str(art["target"])
	artNum := num(art["number"])
	artName := str(art["name"])

	expectedPR := 0
	prRequired := false
	switch a {
	case "check":
		prRequired = true
		expectedPR = num(d["pr"])
		if expectedPR == 0 {
			expectedPR = num(obj(s["candidate"])["pr"])
		}
	case "verify", "approve":
		prRequired = true
		expectedPR = num(obj(s["candidate"])["pr"])
	case "repair":
		if d["session_proof"] != nil {
			prRequired = true
			expectedPR = num(obj(s["candidate"])["pr"])
		}
	case "evidence":
		g := num(d["gate"])
		if g >= 3 {
			prRequired = true
			expectedPR = num(obj(s["candidate"])["pr"])
		} else if target == "pr" {
			expectedPR = num(art["pr"])
			if candPR := num(obj(s["candidate"])["pr"]); candPR > 0 {
				require(expectedPR == candPR, "stale or wrong artifact scope")
			}
		}
	case "ready", "publish", "release":
		require(target == "issue", "issue artifact required")
	}

	if prRequired {
		require(target == "pr" && expectedPR > 0 && num(art["pr"]) == expectedPR, "PR artifact required")
	}
	if target == "pr" {
		require(str(art["commit_oid"]) == str(o["head"]), "stale or wrong artifact scope")
	}

	fetched, versions := c.getArtifact(target, n, num(art["pr"]), artNum)
	require(fetched != nil && num(fetched["number"]) == artNum && str(fetched["name"]) == artName, "artifact unavailable")

	expectedType := "generic"
	if a == "ready" && target == "issue" {
		expectedType = "plan"
	}
	require(str(fetched["type"]) == expectedType, "unexpected artifact type")

	if text(fetched["created_at"]) && text(fetched["updated_at"]) {
		require(str(fetched["created_at"]) == str(fetched["updated_at"]), "edited artifact")
	}
	if len(versions) > 0 {
		require(len(versions) == 1, "edited artifact")
	}
	if target == "pr" {
		require(str(fetched["commit_oid"]) == str(o["head"]), "stale or wrong artifact scope")
	}

	body := str(fetched["body"])
	require(sha256Hex([]byte(body)) == str(o["sha256"]), "receipt mismatch")
	receipt := extractReceiptFromMarkdown(body)

	if receipt["attachments"] != nil {
		for _, spec := range rows(receipt["attachments"]) {
			aNum := num(spec["number"])
			aName := str(spec["name"])
			aType := str(spec["type"])
			aSum := str(spec["sha256"])
			require(aNum > 0 && artifactNameRe.MatchString(aName) && one(aType, "embedded_html", "generic") && digest(aSum), "invalid attachment reference")
			att, attVers := c.getArtifact(target, n, num(art["pr"]), aNum)
			require(att != nil && num(att["number"]) == aNum && str(att["name"]) == aName && str(att["type"]) == aType, "attachment mismatch")
			if target == "pr" {
				require(str(att["commit_oid"]) == str(o["head"]), "attachment mismatch")
			}
			if text(att["created_at"]) && text(att["updated_at"]) {
				require(str(att["created_at"]) == str(att["updated_at"]), "edited attachment")
			}
			if len(attVers) > 0 {
				require(len(attVers) == 1, "edited attachment")
			}
			require(sha256Hex([]byte(str(att["body"]))) == aSum, "attachment mismatch")
		}
	}
	return receipt
}
