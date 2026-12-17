package workflow

import (
	"encoding/json"
	"slices"
	"strings"
)

// BatchPrefix marks staged reports even before GitHub has any relationship data.
const BatchPrefix = "<!-- devloop-dependencies: "

func batchReport(i object) bool {
	return strings.HasPrefix(str(i["body"]), BatchPrefix)
}

// A declaration can restrict intake. Only authenticated App history can
// satisfy a prerequisite. Preserve declared edges if a GitHub link disappears.
func (c *client) intakeDependencies(i object) []int {
	deps := []int{}
	if batchReport(i) {
		line, _, _ := strings.Cut(str(i["body"]), "\n")
		raw, ok := strings.CutSuffix(strings.TrimSuffix(line, "\r"), " -->")
		require(ok && json.Unmarshal([]byte(strings.TrimPrefix(raw, BatchPrefix)), &deps) == nil && deps != nil, "invalid batch declaration")
		for j, n := range deps {
			require(n > 0 && n != num(i["number"]) && !slices.Contains(deps[:j], n), "invalid batch dependency")
		}
	}
	summary := obj(i["issue_dependencies_summary"])
	total := num(summary["total_blocked_by"])
	if total > 0 || num(summary["blocked_by"]) > 0 {
		var links []object
		if c.offline {
			links = rows(i["blocked_by"])
		} else {
			links = pages(c.path(num(i["number"])) + "/dependencies/blocked_by?per_page=100")
		}
		require(len(links) == total, "incomplete GitHub dependencies")
		for _, link := range links {
			n := num(link["number"])
			require(n > 0 && text(i["repository_url"]) && link["repository_url"] == i["repository_url"] && link["pull_request"] == nil, "expected same-repository issue dependency")
			if !slices.Contains(deps, n) {
				deps = append(deps, n)
			}
		}
	}
	return deps
}

func (c *client) intakeReady(i object, deps []int) bool {
	for _, n := range deps {
		// Unenrolled siblings are normal during intake, not scan errors.
		dep := c.read(n)
		if dep["state"] != "closed" || len(c.events(dep)) == 0 {
			return false
		}
	}
	return len(c.pending(num(i["number"]), deps)) == 0
}
