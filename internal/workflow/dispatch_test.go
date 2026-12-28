package workflow

import "testing"

func TestDispatchRunID(t *testing.T) {
	const repo = "example/project"
	if got := runID(repo, `{"workflow_run_id":123,"html_url":"https://github.com/Example/project/actions/runs/123"}`); got != "123" {
		t.Fatalf("run ID = %q", got)
	}
	for _, response := range []string{
		"", "success", "{}", `{"workflow_run_id":123}`,
		`{"workflow_run_id":123,"html_url":"https://github.com/example/other/actions/runs/123"}`,
		`{"workflow_run_id":123,"html_url":"https://github.com/example/project/actions/runs/456"}`,
		`{"workflow_run_id":0,"html_url":"https://github.com/example/project/actions/runs/0"}`,
	} {
		if got := runID(repo, response); got != "" {
			t.Errorf("unexpected run %q for %q", got, response)
		}
	}
}
