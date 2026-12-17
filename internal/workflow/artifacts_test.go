package workflow

import (
	"reflect"
	"strings"
	"testing"
)

func TestRenderAndExtractReceiptMarkdown(t *testing.T) {
	receipt := object{
		"issue":       17,
		"gate":        3,
		"pr":          42,
		"head":        strings.Repeat("1", 40),
		"base":        strings.Repeat("2", 40),
		"result":      "passed",
		"time":        "2026-12-16T09:30:00Z",
		"environment": "darwin",
		"execution":   "verifier-turn-1",
		"harness":     "independent-verifier",
		"checks":      "go test ./... -- passed <!-- fake devloop-receipt-v1: {} -->",
		"findings":    "Checked <!-- devloop-receipt-v1: spoofed --> safely.",
	}
	md := renderReceiptMarkdown(receipt)
	if strings.Contains(md, "\r") {
		t.Fatal("rendered markdown must use LF only")
	}
	if strings.Count(md, receiptMarker) != 1 {
		t.Fatalf("expected exactly one receipt marker, got %d", strings.Count(md, receiptMarker))
	}
	if !strings.HasSuffix(md, " -->") {
		t.Fatal("rendered markdown must end with HTML comment terminator")
	}
	got := extractReceiptFromMarkdown(md)
	if got["findings"] != receipt["findings"] || got["checks"] != receipt["checks"] {
		t.Fatalf("lossy round-trip: got=%v want=%v", got, receipt)
	}
	if num(got["issue"]) != 17 || num(got["gate"]) != 3 || num(got["pr"]) != 42 {
		t.Fatalf("unexpected numeric fields: %v", got)
	}
}

func TestExtractReceiptRejectsAmbiguousEnvelope(t *testing.T) {
	valid := renderReceiptMarkdown(object{"issue": 1, "gate": 2, "result": "passed"})
	cases := []struct {
		name string
		body string
	}{
		{"missing marker", "# plain markdown"},
		{"duplicate marker", valid + "\n" + receiptMarker + `{"issue":1} -->`},
		{"trailing text", valid + "\nextra"},
		{"invalid json", receiptMarker + `{not-json} -->`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := attempt(func() any { return extractReceiptFromMarkdown(tc.body) })
			if err == nil {
				t.Fatalf("expected failure for %s", tc.name)
			}
		})
	}
}

func TestValidArtifactRef(t *testing.T) {
	head := strings.Repeat("a", 40)
	if !validArtifactRef(object{"target": "pr", "pr": 42, "number": 5, "name": "devloop-g3-0123456789ab", "commit_oid": head}) {
		t.Fatal("expected valid PR artifact ref")
	}
	if !validArtifactRef(object{"target": "issue", "number": 2, "name": "devloop-g1-0123456789ab"}) {
		t.Fatal("expected valid Issue artifact ref")
	}
	bad := []object{
		{"target": "pr", "pr": 0, "number": 5, "name": "devloop-g3-0123456789ab", "commit_oid": head},
		{"target": "pr", "pr": 42, "number": 5, "name": "12345", "commit_oid": head},
		{"target": "pr", "pr": 42, "number": 5, "name": "devloop-g3-0123456789ab", "commit_oid": "short"},
		{"target": "issue", "pr": 42, "number": 2, "name": "devloop-g1-0123456789ab"},
		{"target": "gist", "number": 2, "name": "devloop-g1-0123456789ab"},
	}
	for i, ref := range bad {
		if validArtifactRef(ref) {
			t.Fatalf("case %d should be invalid: %v", i, ref)
		}
	}
}

func TestParseReceiptsArgs(t *testing.T) {
	pr, atts, files := parseReceiptsArgs([]string{"--pr", "42", "--attach", "visual-diff:embedded_html:/tmp/v.html", "/tmp/r.json"})
	if pr != 42 || len(atts) != 1 || atts[0].slug != "visual-diff" || atts[0].artType != "embedded_html" || atts[0].file != "/tmp/v.html" || !reflect.DeepEqual(files, []string{"/tmp/r.json"}) {
		t.Fatalf("unexpected parse result: pr=%d atts=%+v files=%v", pr, atts, files)
	}
	if _, err := attempt(func() any {
		parseReceiptsArgs([]string{"--attach", "visual:embedded_html:/tmp/v.html", "/tmp/1.json", "/tmp/2.json"})
		return nil
	}); err == nil {
		t.Fatal("expected --attach with multiple files to fail")
	}
}
