import { useLayoutEffect, useState } from "react";
import { AgentTrail, type TrailStep } from "@/components/ui/agent-trail";
import { AgentMonitor, type AgentMonitorState, type AgentRunStep } from "@/components/ui/agent-monitor";
import {
  AgentActivityLog,
  type ActivityAgent,
  type ActivityEntry,
} from "@/components/ui/agent-activity-log";
import {
  AgentLoop,
  type LoopArtifact,
  type LoopBack,
  type LoopStep,
} from "@/components/ui/agent-loop";
import { ApprovalCard, type ApprovalStatus } from "@/components/ui/approval-card";
import { Button } from "@/components/ui/button";
import { SegmentedControl } from "@/components/ui/segmented-control";

const GitHubGlyph = () => (
  <svg viewBox="0 0 16 16" width="13" height="13" fill="currentColor">
    <path d="M8 0.5a7.5 7.5 0 0 0-2.37 14.62c.38.07.52-.16.52-.36v-1.3c-2.1.46-2.55-.9-2.55-.9-.35-.87-.84-1.1-.84-1.1-.69-.47.05-.46.05-.46.76.05 1.16.78 1.16.78.67 1.16 1.77.82 2.2.63.07-.49.26-.82.48-1.01-1.68-.19-3.44-.84-3.44-3.74 0-.83.3-1.5.78-2.03-.08-.19-.34-.96.07-2 0 0 .64-.2 2.08.78a7.2 7.2 0 0 1 3.78 0c1.44-.98 2.08-.78 2.08-.78.41 1.04.15 1.81.07 2 .49.53.78 1.2.78 2.03 0 2.91-1.77 3.55-3.45 3.74.27.23.51.69.51 1.4v2.07c0 .2.14.44.52.36A7.5 7.5 0 0 0 8 0.5Z" />
  </svg>
);

const SparkGlyph = ({ color }: { color: string }) => (
  <svg viewBox="0 0 16 16" width="12" height="12" fill="none">
    <path d="M8 2v12M2 8h12M3.8 3.8l8.4 8.4M12.2 3.8l-8.4 8.4" stroke={color} strokeWidth="1.5" strokeLinecap="round" />
  </svg>
);

const LOOP_STEPS: LoopStep[] = [
  {
    id: "plan",
    label: "Plan",
    status: "done",
    model: "Claude",
    logo: <SparkGlyph color="#f97316" />,
    summary: "Gate 1 plan approved (5 steps)",
    time: 42_000,
    tokens: 15_400,
    tools: [{ name: "GitHub", logo: <GitHubGlyph /> }, { name: "Policy" }],
  },
  {
    id: "build",
    label: "Build",
    status: "running",
    model: "Codex",
    logo: <SparkGlyph color="#a1a1aa" />,
    summary: "Verifying fc45 RPM build in VM…",
    time: 100_000,
    tokens: 40_600,
    progress: 0.72,
    tools: [{ name: "GitHub", logo: <GitHubGlyph /> }, { name: "Lody" }],
  },
  {
    id: "qa",
    label: "QA",
    status: "queued",
    model: "Gemini",
    logo: <SparkGlyph color="#60a5fa" />,
    tools: [{ name: "DNF" }, { name: "UTM" }],
  },
  {
    id: "review",
    label: "Review",
    status: "queued",
    model: "Verifier",
    logo: <SparkGlyph color="#f97316" />,
    tools: [{ name: "GitHub", logo: <GitHubGlyph /> }],
  },
  {
    id: "security",
    label: "Ship",
    status: "queued",
    model: "Gate 3",
    logo: <SparkGlyph color="#ec4899" />,
    tools: [{ name: "COPR" }, { name: "GitHub", logo: <GitHubGlyph /> }],
  },
];

const LOOP_BACKS: LoopBack[] = [
  {
    id: "checks-failed",
    from: "qa",
    to: "build",
    label: "checks failed",
    count: 1,
    reasons: ["Fedora 45 Stable repodata returned HTTP 404; waiting on external COPR chroot"],
  },
  {
    id: "changes-requested",
    from: "review",
    to: "build",
    label: "changes requested",
    count: 0,
  },
  {
    id: "gate3-rejected",
    from: "security",
    to: "build",
    label: "gate 3 failed",
    count: 0,
  },
];

const LOOP_ARTIFACTS: LoopArtifact[] = [
  {
    id: "art-gate1",
    kind: "log",
    step: "plan",
    title: "Gate 1 · Plan review",
    status: "pass",
    logo: <GitHubGlyph />,
    meta: "Approved by operator-a · revision 3",
    lines: [
      "$ devloop status 108",
      "gate1=passed base=0803268",
      "5-step plan confirmed",
      "✓ ready for claim",
    ],
  },
  {
    id: "art-gate2",
    kind: "log",
    step: "build",
    title: "Gate 2 · COPR probe",
    status: "fail",
    logo: <SparkGlyph color="#60a5fa" />,
    meta: "Public COPR metadata · fc44 & fc45",
    lines: [
      "GET fc45/x86_64/repomd -> 404",
      "GET fc45/aarch64/repomd -> 404",
      "alpha fc45 targets: 200 OK",
      "result=blocked (external)",
    ],
  },
  {
    id: "art-rpm",
    kind: "log",
    step: "build",
    title: "Fedora 45 rpmbuild",
    status: "pass",
    logo: <SparkGlyph color="#22c55e" />,
    meta: "aarch64 VM · RPM 6.1.0",
    lines: [
      "$ rpmbuild --rebuild pkg.src.rpm",
      "17/17 files + 2 symlinks ok",
      "sha256 manifest verified",
      "✓ built in 38s",
    ],
  },
];

const INITIAL_TRAIL_STEPS: TrailStep[] = [
  { id: "triage", title: "Triage & enroll issue #108", state: "done", duration: 12_000 },
  { id: "plan", title: "Draft L3 execution plan & Gate 1 approval", state: "done", duration: 84_000 },
  {
    id: "impl",
    title: "Verify Fedora 45 RPM build targets",
    state: "running",
    status: "Checking",
    startedAt: Date.now() - 48_000,
    substeps: [
      { id: "s1", title: "Compare desktop release feeds", detail: "stable.json vs alpha.json", state: "done" },
      { id: "s2", title: "Inspect COPR chroot targets", detail: "fc44 ok · fc45 404", state: "done" },
      { id: "s3", title: "Verify source manifest checksums", detail: "2/2 matched", state: "done" },
      { id: "s4", title: "Generate SRPM in isolated VM", detail: "rpmbuild/SRPMS/pkg.src.rpm", state: "done" },
      { id: "s5", title: "Run native aarch64 rpmbuild", detail: "src/packaging/fedora45/spec/uniclipboard.spec:142", state: "running" },
      { id: "s6", title: "Compare installed files & symlinks", detail: "17 files + 2 links", state: "pending" },
      { id: "s7", title: "Upload Gate 2 verification receipt", detail: "attestation/gate2.json", state: "pending" },
    ],
  },
  {
    id: "copr",
    title: "Enable external COPR fc45 channel targets",
    state: "waiting",
    gate: true,
    ask: "Missing external channels (copr-stable, copr-alpha). Confirm once Fedora 45 chroots are enabled to unblock #108.",
  },
  { id: "verify", title: "Independent verification & merge PR", state: "pending", gate: true },
];

const MONITOR_STEPS: AgentRunStep[] = [
  {
    id: "m1",
    label: "Scanned repository policy & active lease",
    kind: "read",
    state: "done",
    took: 2_400,
    tool: "devloop status",
    detail: "Confirmed revision 6, generation 1, owner operator-a.",
    output: "phase=in-progress blockers=[external] missing_channels=[copr-stable]",
  },
  {
    id: "m2",
    label: "Delegated local VM build check to worker",
    kind: "run",
    state: "done",
    took: 19_200,
    tool: "lody session create",
    detail: "Opened linked worker on isolated worktree branch fix/fedora45-copr.",
    output: "session=lody-worker-108 branch=fix/fedora45-copr status=settled",
  },
  {
    id: "m3",
    label: "Auditing built RPM artifacts & checksums",
    kind: "search",
    state: "running",
    since: Date.now() - 14_000,
    tool: "rpmbuild --rebuild",
  },
  {
    id: "m4",
    label: "Record Gate 2 evidence comment",
    kind: "edit",
    state: "queued",
  },
];

const LOG_AGENTS: ActivityAgent[] = [
  { id: "coord", name: "Coordinator" },
  { id: "worker", name: "Build worker", color: "#8b5cf6" },
  { id: "human", name: "Operator", person: true },
];

const INITIAL_LOG_ENTRIES: ActivityEntry[] = [
  {
    id: "e1",
    group: "Plan",
    kind: "read",
    agent: "coord",
    action: "enrolled issue",
    chip: { label: "#108" },
    at: Date.now() - 420_000,
  },
  {
    id: "e2",
    group: "Plan",
    kind: "tool",
    agent: "coord",
    action: "delegated Fedora 45 verification to",
    chip: { label: "fix/fedora45-copr" },
    at: Date.now() - 360_000,
  },
  {
    id: "e3",
    group: "Build",
    thread: "worker",
    kind: "read",
    agent: "worker",
    action: "inspected COPR metadata for",
    chip: { label: "fc45 x86_64/aarch64" },
    badge: "404 on Stable",
    at: Date.now() - 300_000,
  },
  {
    id: "e4",
    group: "Build",
    thread: "worker",
    kind: "test",
    agent: "worker",
    action: "rebuilt RPM on isolated Fedora 45 VM",
    chip: { label: "pkg-2.5.2-1.fc45.rpm" },
    after: "17/17 files ok",
    at: Date.now() - 180_000,
  },
  {
    id: "e5",
    group: "Verify",
    kind: "message",
    agent: "coord",
    action: "merged worker receipt into",
    chip: { label: "Gate 2" },
    merges: ["worker"],
    quote: "Local Fedora 45 aarch64 build passed. Repository code is clean; only external COPR Stable chroot enablement remains.",
    at: Date.now() - 90_000,
  },
  {
    id: "e6",
    group: "Verify",
    kind: "ask",
    agent: "coord",
    action: "is waiting to run",
    chip: { label: "devloop unblock 108" },
    quote: "Confirm once the Fedora 45 targets are enabled in COPR so we can run final DNF install checks.",
    at: Date.now() - 30_000,
  },
];

export function AgentBlocksShowcase() {
  const sp = new URLSearchParams(window.location.search);
  const initTheme = sp.get("theme");
  const focusLoop = sp.get("preview") === "agent-loop";
  const [dark, setDark] = useState(initTheme !== "light");
  const [trailSteps, setTrailSteps] = useState<TrailStep[]>(INITIAL_TRAIL_STEPS);
  const [monitorState, setMonitorState] = useState<AgentMonitorState>("running");
  const [logEntries, setLogEntries] = useState<ActivityEntry[]>(INITIAL_LOG_ENTRIES);
  const [approvalStatus, setApprovalStatus] = useState<ApprovalStatus>("pending");

  useLayoutEffect(() => {
    const html = document.documentElement;
    html.classList.toggle("dark", dark);
    html.setAttribute("data-theme", dark ? "dark" : "light");
  }, [dark]);

  const handleTrailDecision = (step: TrailStep, next: "done" | "declined") => {
    setTrailSteps((prev) =>
      prev.map((s) =>
        s.id === step.id ? { ...s, state: next, duration: next === "done" ? 3_000 : undefined } : s,
      ),
    );
  };

  const handleAnswer = (entry: ActivityEntry, answer: "approved" | "denied") => {
    setLogEntries((prev) => prev.map((e) => (e.id === entry.id ? { ...e, answer } : e)));
  };

  return (
    <div
      data-testid="agent-blocks-showcase"
      style={{
        minHeight: "100vh",
        padding: "28px 24px 64px",
        background: "var(--bg)",
        color: "var(--ink)",
        overflowY: "auto",
      }}
    >
      <div style={{ maxWidth: 1020, margin: "0 auto", display: "flex", flexDirection: "column", gap: 24 }}>
        <header
          style={{
            display: "flex",
            alignItems: "center",
            justifyContent: "space-between",
            gap: 12,
            flexWrap: "wrap",
          }}
        >
          <div>
            <h1 style={{ fontSize: 18, fontWeight: 650 }}>DevLoop Agent UI Blocks Showcase</h1>
            <p style={{ fontSize: 12.5, color: "var(--ink-2)", marginTop: 2 }}>
              Self-contained React 19 components: AgentLoop, AgentTrail, AgentMonitor, AgentActivityLog &amp; ApprovalCard
            </p>
          </div>
          <div style={{ display: "flex", gap: 8 }}>
            <Button variant="secondary" size="sm" onClick={() => setDark((d) => !d)}>
              {dark ? "Switch to Light" : "Switch to Dark"}
            </Button>
            <Button
              variant="ghost"
              size="sm"
              onClick={() => {
                setTrailSteps(INITIAL_TRAIL_STEPS);
                setMonitorState("running");
                setLogEntries(INITIAL_LOG_ENTRIES);
                setApprovalStatus("pending");
              }}
            >
              Reset Demo
            </Button>
          </div>
        </header>

        {focusLoop ? (
          <div style={{ display: "flex", flexDirection: "column", gap: 20 }}>
            <div style={{ display: "flex", flexDirection: "column", gap: 8 }}>
              <div style={{ fontSize: 11.5, fontWeight: 600, color: "var(--ink-3)", textTransform: "uppercase" }}>
                AgentLoop · Wide Mode (≥ 560px)
              </div>
              <AgentLoop
                title="Dev loop"
                subtitle="example-org/app · fix/fedora45-copr"
                logo={<GitHubGlyph />}
                steps={LOOP_STEPS}
                loops={LOOP_BACKS}
                artifacts={LOOP_ARTIFACTS}
              />
            </div>
            <div style={{ display: "flex", flexDirection: "column", gap: 8, maxWidth: 430 }}>
              <div style={{ fontSize: 11.5, fontWeight: 600, color: "var(--ink-3)", textTransform: "uppercase" }}>
                AgentLoop · Narrow Drawer Mode (&lt; 560px, 430px container)
              </div>
              <AgentLoop
                title="Dev loop"
                subtitle="example-org/app · fix/fedora45-copr"
                logo={<GitHubGlyph />}
                steps={LOOP_STEPS}
                loops={LOOP_BACKS}
              />
            </div>
          </div>
        ) : (
        <>
        <div style={{ display: "flex", flexDirection: "column", gap: 10 }}>
          <div style={{ fontSize: 11.5, fontWeight: 600, color: "var(--ink-3)", textTransform: "uppercase" }}>
            0. AgentLoop (Full-width horizontal pipeline with return-loop arcs &amp; Gate artifacts)
          </div>
          <AgentLoop
            title="Dev loop"
            subtitle="example-org/app · fix/fedora45-copr"
            logo={<GitHubGlyph />}
            steps={LOOP_STEPS}
            loops={LOOP_BACKS}
            artifacts={LOOP_ARTIFACTS}
          />
        </div>

        <div
          style={{
            display: "grid",
            gridTemplateColumns: "repeat(auto-fit, minmax(360px, 1fr))",
            gap: 20,
            alignItems: "start",
          }}
        >
          <div style={{ display: "flex", flexDirection: "column", gap: 16 }}>
            <div style={{ fontSize: 11.5, fontWeight: 600, color: "var(--ink-3)", textTransform: "uppercase" }}>
              1. AgentTrail (446px drawer-ready)
            </div>
            <AgentTrail
              title="Fedora 45 COPR availability (#108)"
              agent={{ name: "Coordinator · L3" }}
              steps={trailSteps}
              onApprove={(step) => handleTrailDecision(step, "done")}
              onDecline={(step) => handleTrailDecision(step, "declined")}
            />

            <div style={{ fontSize: 11.5, fontWeight: 600, color: "var(--ink-3)", textTransform: "uppercase", marginTop: 8 }}>
              2. ApprovalCard (Gate / Unblock confirmation)
            </div>
            <ApprovalCard
              label="Gate 2 · blocked:external"
              title="Unblock issue #108 and run Fedora 45 DNF checks"
              description="Stable COPR chroots enabled · Resume verification worker"
              risk="medium"
              status={approvalStatus}
              expiresIn={90}
              details={[
                { label: "Issue", value: "example-org/app #108 (L3)" },
                { label: "Missing channels", value: "copr-stable, copr-alpha" },
                { label: "Next action", value: "devloop unblock 108" },
              ]}
              onApprove={async () => {
                await new Promise((r) => setTimeout(r, 400));
                setApprovalStatus("approved");
              }}
              onDeny={() => setApprovalStatus("denied")}
            />
          </div>

          <div style={{ display: "flex", flexDirection: "column", gap: 16 }}>
            <div
              style={{
                display: "flex",
                alignItems: "center",
                justifyContent: "space-between",
                gap: 8,
                flexWrap: "wrap",
              }}
            >
              <span style={{ fontSize: 11.5, fontWeight: 600, color: "var(--ink-3)", textTransform: "uppercase" }}>
                3. AgentMonitor
              </span>
              <SegmentedControl<AgentMonitorState>
                size="sm"
                value={monitorState}
                onChange={setMonitorState}
                options={[
                  { value: "running", label: "Running" },
                  { value: "waiting", label: "Waiting" },
                  { value: "paused", label: "Paused" },
                  { value: "finished", label: "Done" },
                  { value: "failed", label: "Failed" },
                ]}
              />
            </div>

            <AgentMonitor
              state={monitorState}
              agent={{ name: "Build Worker", role: "fix/fedora45-copr · Lody" }}
              since={Date.now() - 36_000}
              cost={0.18}
              steps={MONITOR_STEPS}
              ask={{
                title: "Ready to unblock #108",
                command: "devloop --repo example-org/app unblock 108",
              }}
              outcome={{
                files: 17,
                note: "uniclipboard-2.5.2-1.fc45.aarch64.rpm verified",
              }}
              error="Stable Fedora 45 repodata returned HTTP 404."
              onPause={() => setMonitorState("paused")}
              onResume={() => setMonitorState("running")}
              onCancel={() => setMonitorState("cancelled")}
              onAllow={() => setMonitorState("running")}
              onDecline={() => setMonitorState("cancelled")}
              onRetry={() => setMonitorState("running")}
              onOpenLog={() => {}}
            />

            <div style={{ fontSize: 11.5, fontWeight: 600, color: "var(--ink-3)", textTransform: "uppercase", marginTop: 8 }}>
              4. AgentActivityLog (Sub-agent fork &amp; merge rail)
            </div>
            <AgentActivityLog
              task="Issue #108 · Fedora 45 COPR"
              agents={LOG_AGENTS}
              entries={logEntries}
              onAnswer={handleAnswer}
            />
          </div>
        </div>
        </>
        )}
      </div>
    </div>
  );
}
