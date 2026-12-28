// Command devloop provides repository onboarding and issue reporting.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/UniClipboard/devloop/internal/workflow"
	"os"
	"os/exec"
	"runtime"
	"slices"
)

const overview = `Usage: devloop [--repo OWNER/NAME] COMMAND

GitHub workflow bus:
  scan      Discover actionable issues in priority order
  status    Inspect confirmed history, blockers and delivery state
  summary   Show compact handoff state
  next      List possible transitions for an enrolled issue
  reconcile Compare labels and closure without writing
  begin     Plan and claim one eligible issue in a clean checkout
  request   Submit a revision-bound App transition
  receipts  Publish gate evidence to GitHub Artifacts or an issue branch
  l1        Start or finish a small single-worker change
  recover   Request one verified automatic unblock
  enrollment   Check for confirmed App history before local withdrawal
  gate-status  Check the current candidate and worker eligibility
  gate4        Review a signed candidate or submit a human decision
  ci-status    Inspect required CI failures for signed candidates
  check-escalation  Classify changed files and detect required review
  resource  Discover, reserve and run on private execution hosts
  policy    Initialize, validate or inspect .github/devloop.yml
  action    Run a trusted workflow step
  metrics   Inspect attempts and observed usage
  budget    Check advisory usage thresholds
  issue     Prepare and submit development reports
  create    Alias for issue create
  init      Add discovery instructions to AGENTS.md in this directory
  doctor    Inspect local tools and platform

Local runtime:
  start     Run DevLoop in the foreground (dispatcher, Ctrl+C to stop)
  daemon    Manage background service (start | stop | restart | status | logs)

Run devloop COMMAND --help for the next step.
Use --fixture FILE before a read command to replay an offline issue array.`

const issueHelp = `Usage: devloop issue COMMAND

  create    Prepare, preview or submit a GitHub issue or batch

Run devloop issue create --help. Opening a report does not claim work.`

const createHelp = `Usage:
  devloop issue create --template
  devloop issue create FILE [--dispatch] --dry-run
  devloop [--repo OWNER/NAME] issue create FILE [--dispatch]

For a batch, supply {"issues":[{"key":"base","dependencies":[],"issue":{...}},
{"key":"next","parent":"group","dependencies":["base"],"issue":{...}},
{"key":"group","dependencies":[],"issue":{...}}]}. Each issue uses the single
report template. Parents depend on all children. Preview in dependency order.
Batch submission applies devloop only after all GitHub links are confirmed.

1. Save the JSON template outside the checkout. Use the reporter's language.
   Set type to bug, documentation or enhancement. Supply a single-line title
   (up to 256 characters), context, expected and a nonempty acceptance array
   of single-line checks. Bugs also require reproduction and actual.
   Use scope for exclusions. Omit private information.
2. Preview the Markdown and planned labels offline with --dry-run.
3. Check for duplicates and confirm the target and authorization before posting.
   Without --repo, gh repo view selects the repository. Submission needs gh
   access and the devloop, status:triage and type labels.
   Only the configured operator should trigger intake. The devloop label enrolls
   the issue and requests dispatch when applied by the operator (--dispatch is
   kept as a compatibility flag). It does not confirm a session start.
4. Return the confirmed URL and labels. Stop for a creation-only request.
   For missing labels, repair the existing report. For an uncertain response,
   check GitHub before retrying. Creation never confirms a lease.`

func main() {
	workflow.TakeStateKeys(len(os.Args) > 1 && os.Args[1] == "action")
	if len(os.Args) > 1 && os.Args[1] == "resource" {
		os.Exit(resourceCLI(os.Args[2:]))
	}
	result, err := run(os.Args[1:])
	if err != nil {
		json.NewEncoder(os.Stdout).Encode(map[string]string{"error": err.Error()})
		if len(os.Args) > 1 && (os.Args[1] == "check-escalation" || os.Args[1] == "check-automerge") {
			os.Exit(2)
		}
		os.Exit(1)
	}
	if help, ok := result.(string); ok {
		fmt.Println(help)
		return
	}
	if r, ok := result.(map[string]any); ok && r["escalate"] == true {
		json.NewEncoder(os.Stdout).Encode(result)
		os.Exit(3)
	}
	if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
		os.Exit(1)
	}
}

func run(args []string) (any, error) {
	repo, fixture := "", ""
	for len(args) > 0 && (args[0] == "--repo" || args[0] == "--fixture") {
		if len(args) < 3 || args[1] == "" {
			return nil, errors.New("expected option value and command")
		}
		if args[0] == "--fixture" {
			fixture = args[1]
		} else {
			if !validRepo(args[1]) {
				return nil, errors.New("invalid repository")
			}
			repo = args[1]
		}
		args = args[2:]
	}
	if len(args) == 0 || args[0] == "--help" {
		return overview, nil
	}
	cmd, args := args[0], args[1:]
	help := slices.Contains(args, "--help")
	switch cmd {
	case "gate4":
		if help || len(args) == 0 {
			return "Usage: devloop gate4 NUMBER [approve|repair HEAD TOKEN]\nA number alone reads the signed candidate. Automatic integration is handled by dispatch. For pending human review, use the displayed token and full head as a GitHub administrator. Approval may squash immediately. For external merges, inspect the observed commit and original gates.", nil
		}
		return workflow.Run(repo, fixture, cmd, args)
	case "begin":
		if help || len(args) == 0 {
			return `Usage: devloop begin NUMBER [--level MINIMUM] --plan TEXT --paths FILE...

After a revision-zero offer, start one outcome with no dependencies or release.
Use a clean checkout of the current default branch commit. Give a public-safe
plan and acceptance check in at most 500 characters. Policy sets the minimum
level from the files and any higher declared level. Only automatic CI-only
work is eligible. For other work use devloop request --help.

Wait for status confirmed with owner, generation and revision. Never repeat
a claim in an assigned worker. After interruption inspect signed history
before resuming with identical arguments. This command stops at the lease.`, nil
		}
		return workflow.Run(repo, fixture, cmd, args)
	case "l1":
		if help || len(args) == 0 {
			if len(args) > 0 && args[0] == "start" {
				return "Usage: devloop l1 start NUMBER --plan TEXT --paths FILE...\nUse a clean default-branch revision. Describe reproduction, invariant and acceptance in at most 500 characters. Reuse identical arguments after interruption. Confirm ownership before delegation.", nil
			}
			if len(args) > 0 && args[0] == "finish" {
				return "Usage: devloop l1 finish NUMBER --pr PR --test COMMAND ARG...\nUse a trusted noninteractive test and a clean checkout. Check the budget first. This publishes evidence and requests approval, which can merge automatically. Stop before this step to defer delivery.", nil
			}
			return "Usage: devloop l1 start|finish --help\nOnly for eligible single-outcome local changes. Escalate cross-module work, public contracts and independent approvals.", nil
		}
		return workflow.Run(repo, fixture, cmd, args)
	case "action", "check-escalation":
		if help {
			if cmd == "action" {
				return "Usage: devloop action transition|integrate|review|daily-alpha\nTrusted default-branch workflows only. Supply the authenticated actor, issue and request via Actions environment.", nil
			}
			return "Usage: devloop check-escalation [--policy FILE] [--base REF] [--level L0|L1|L2|L3] [--branch REF] [--files PATH...]\nExit 3 requires standard review. Check both sides of a rename.", nil
		}
		if fixture != "" || repo != "" {
			return nil, errors.New("unexpected global options")
		}
		return workflow.Run("", "", cmd, args)
	case "metrics", "budget", "request", "receipts":
		if help {
			switch cmd {
			case "request":
				return requestDetails(args)
			case "receipts":
				return "Usage: devloop receipts NUMBER [--pr PR] [--attach SLUG:TYPE:FILE]... FILE...\nPublish public-safe JSON evidence to GitHub PR/Issue Artifacts (when repository.evidence.store=artifact) or evidence/NUMBER (default branch store). Include issue, gate, head, base, result, environment, execution, harness and UTC time. Use returned observations in input order.", nil
			default:
				return "Usage: devloop " + cmd + " NUMBER [--usage-log FILE]...\nRead local usage deltas from task-specific logs or the current thread. Missing data stays null. Review scope if the advisory budget is exceeded.", nil
			}
		}
		return workflow.Run(repo, fixture, cmd, args)
	case "scan", "recover":
		if help {
			if cmd == "scan" {
				return "Usage: devloop scan [--intake NUMBER]\nRead all eligible issues in priority order. Use --intake to recheck one selected issue before opening a coordinator. Check stderr before treating [] as idle. A create offer permits intake only. Check status for enrolled work.", nil
			}
			return "Usage: devloop recover NUMBER\nRequest one revision-bound unblock for a verified dependency, capability or proof. Leave manual holds intact. Inspect pending requests before retrying.", nil
		}
		return workflow.Run(repo, fixture, cmd, args)
	case "enrollment", "ci-status", "gate-status", "status", "summary", "next", "reconcile":
		if help {
			if cmd == "status" || cmd == "next" {
				return "Usage: devloop " + cmd + " NUMBER [--paths FILE...]\nRead verified App events. Supply planned paths to check ownership placement. Without paths, only local capabilities count.", nil
			}
			return "Usage: devloop " + cmd + " NUMBER\nRead verified App events. Use summary for handoff, status for details, next for possible actions, reconcile for drift. Stop on holds or stale ownership. No writes.", nil
		}
		return workflow.Run(repo, fixture, cmd, args)
	}
	if fixture != "" {
		return nil, errors.New("offline inputs are read only")
	}
	switch cmd {
	case "start":
		if repo != "" {
			return nil, errors.New("unexpected global options")
		}
		return runStart(args)
	case "daemon":
		if repo != "" {
			return nil, errors.New("unexpected global options")
		}
		return runDaemon(args)
	case "policy":
		if repo != "" {
			return nil, errors.New("unexpected global options")
		}
		return runPolicy(args)
	case "init":
		if help {
			return "Usage: devloop init\nCreate or update only the managed block in ./AGENTS.md. Run at the project root. No remote changes. Next: devloop --help", nil
		}
		if len(args) == 0 && repo == "" {
			return initAgents()
		}
	case "doctor":
		if help {
			return "Usage: devloop doctor\nReport local tools and runtime. Tool presence does not establish authentication or device access.", nil
		}
		if len(args) == 0 && repo == "" {
			tools := map[string]bool{}
			for _, name := range []string{"gh", "git", "go", "bun"} {
				_, err := exec.LookPath(name)
				tools[name] = err == nil
			}
			platform := runtime.GOOS
			if platform == "windows" {
				platform = "win32"
			}
			return map[string]any{"platform": platform, "go": runtime.Version(), "tools": tools}, nil
		}
	case "issue":
		if len(args) == 0 || args[0] == "--help" {
			return issueHelp, nil
		}
		if args[0] != "create" {
			return nil, errors.New("unknown issue command, see devloop issue --help")
		}
		args = args[1:]
		fallthrough
	case "create":
		if help {
			return createHelp, nil
		}
		return create(repo, args)
	}
	return nil, errors.New("unsupported command or arguments, see devloop --help")
}
