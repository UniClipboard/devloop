import { Gate4Review } from "./Gate4Review";
import { useMemo, useState, type ReactNode } from "react";
import { AgentActivityLog, type ActivityAgent, type ActivityEntry } from "@/components/ui/agent-activity-log";
import { AgentLoop, type LoopArtifact, type LoopBack, type LoopStep } from "@/components/ui/agent-loop";
import { AgentMonitor, type AgentMonitorState, type AgentRunStep } from "@/components/ui/agent-monitor";
import { AgentTrail, type TrailStep } from "@/components/ui/agent-trail";
import { ApprovalCard } from "@/components/ui/approval-card";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent, CardHeader } from "@/components/ui/card";
import { ToolCallCard } from "@/components/ui/tool-call-card";
import {
  formatTokens,
  type DevLoopTask,
  type LiveSessionInfo,
  type OrgProfile,
  type ProjectItem,
  type RepoItem,
} from "@/data/tasks";

const PHASE_LABELS: Record<string, string> = {
  triage: "待分诊",
  planning: "方案规划中",
  ready: "方案已批准",
  "in-progress": "开发实施中",
  in_progress: "开发实施中",
  "in-review": "评审中",
  in_review: "评审中",
  verifying: "验证与检查中",
  verified: "校验通过",
  merged: "已合并",
  blocked: "已阻塞",
  waiting: "等待人工处理",
  bound: "已派发执行",
  starting: "启动核对中",
  closed: "已关闭",
  pending: "排队等待",
  queued: "排队等待",
};

const CHILD_COLORS = ["#8b5cf6", "#0ea5e9", "#f59e0b", "#ec4899"];

export function humanPhaseLabel(phase?: string): string {
  if (!phase) return "—";
  return PHASE_LABELS[phase.toLowerCase()] ?? phase;
}

export function lodySessionUrls(sessionId: string, workspaceId?: string, workspaceSlug?: string) {
  const valid = sessionId && /^[a-zA-Z0-9_-]+$/.test(sessionId);
  if (!valid) return { desktop: undefined, web: undefined };
  const qs = workspaceId ? `?workspace=${encodeURIComponent(workspaceId)}` : "";
  const desktop = `lody://session/${sessionId}${qs}`;
  const web =
    workspaceSlug && /^[a-z0-9]+(?:-[a-z0-9]+)*$/.test(workspaceSlug)
      ? `https://lody.ai/${workspaceSlug}/sessions/${sessionId}`
      : undefined;
  return { desktop, web };
}

function formatIsoShort(iso?: string): string {
  if (!iso) return "";
  const ts = Date.parse(iso);
  if (!Number.isFinite(ts)) return iso;
  return new Date(ts).toLocaleString("zh-CN", {
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  });
}

function leaseStatusText(leaseUntil?: string): { text: string; expired: boolean } | null {
  if (!leaseUntil) return null;
  const ts = Date.parse(leaseUntil);
  if (!Number.isFinite(ts)) return null;
  const diffMin = Math.round((ts - Date.now()) / 60_000);
  if (diffMin < 0) {
    const ago = Math.abs(diffMin);
    const label = ago >= 60 ? `${Math.floor(ago / 60)}h ${ago % 60}m` : `${ago}m`;
    return { text: `租约已过期 ${label}（${formatIsoShort(leaseUntil)}）`, expired: true };
  }
  return { text: `租约有效至 ${formatIsoShort(leaseUntil)}`, expired: false };
}

function phaseRank(phase: string): number {
  switch (phase.toLowerCase()) {
    case "triage":
    case "planning":
      return 1;
    case "ready":
    case "in-progress":
    case "in_progress":
    case "bound":
      return 2;
    case "verifying":
    case "verified":
      return 3;
    case "in-review":
    case "in_review":
      return 4;
    case "merged":
    case "closed":
      return 5;
    default:
      return 0;
  }
}

function buildLoopData(task: DevLoopTask, repo?: RepoItem): {
  steps: LoopStep[];
  loops: LoopBack[];
  artifacts: LoopArtifact[];
  subtitle: string;
} {
  const prog = task.progress;
  const rawPhase = (prog?.phase || task.phase || "").toLowerCase();
  const rank = task.group === "completed" ? 5 : phaseRank(rawPhase);
  const gates = prog?.gates ?? [];
  const gate1 = gates.find((g) => g.gate === 1);
  const gate2 = gates.find((g) => g.gate === 2);
  const gate3 = gates.find((g) => g.gate === 3);
  const blockers = prog?.blockers ?? [];
  const busyChild = prog?.childSessions?.find((c) => c.state === "busy");
  const isBusy = prog?.liveSession?.state === "busy" || Boolean(busyChild);

  const planStatus: LoopStep["status"] =
    task.gate1Approved || gate1?.result === "passed" || rank >= 2
      ? "done"
      : rawPhase === "planning" || rawPhase === "triage"
        ? "running"
        : task.group === "queued"
          ? "queued"
          : "done";

  const buildStatus: LoopStep["status"] =
    rank >= 3
      ? "done"
      : gate2?.result === "failed" || gate2?.result === "blocked" || blockers.length > 0
        ? "failed"
        : rank === 2 || isBusy
          ? "running"
          : "queued";

  const verifyStatus: LoopStep["status"] =
    gate3?.result === "passed" || rawPhase === "verified" || rank >= 4
      ? "done"
      : gate3?.result === "failed" || gate3?.result === "blocked"
        ? "failed"
        : rawPhase === "verifying"
          ? "running"
          : "queued";

  const reviewStatus: LoopStep["status"] =
    rank >= 5
      ? "done"
      : rawPhase === "in-review" || rawPhase === "in_review"
        ? "running"
        : "queued";

  const shipStatus: LoopStep["status"] = task.group === "completed" || rank >= 5 ? "done" : "queued";

  const prDisplay =
    task.pr && task.pr !== "—"
      ? task.pr.startsWith("PR ")
        ? task.pr
        : `PR ${task.pr}`
      : "PR 评审与 CI 检查";

  const steps: LoopStep[] = [
    {
      id: "plan",
      label: "Plan",
      status: planStatus,
      summary: gate1?.execution || prog?.plan || (planStatus === "done" ? "Gate 1 已通过" : "方案规划与 Gate 1 审批"),
      tools: [{ name: "GitHub" }, { name: "Gate 1" }],
    },
    {
      id: "build",
      label: "Build",
      status: buildStatus,
      summary:
        busyChild?.latestSummary ||
        (blockers.length > 0 ? `阻塞: ${blockers.join(", ")}` : undefined) ||
        gate2?.execution ||
        prog?.liveSession?.latestSummary ||
        (buildStatus === "queued" ? "等待进入实施阶段" : "开发与本地验证"),
      tokens: task.tokens ?? undefined,
      tools: [{ name: "Lody" }, { name: "Gate 2" }],
    },
    {
      id: "verify",
      label: "Verify",
      status: verifyStatus,
      summary: gate3?.execution || (verifyStatus === "done" ? "独立校验已通过" : "独立验证与检查"),
      tools: [{ name: "Gate 3" }],
    },
    {
      id: "review",
      label: "Review",
      status: reviewStatus,
      summary: prDisplay,
      tools: [{ name: "PR" }],
    },
    {
      id: "ship",
      label: "Ship",
      status: shipStatus,
      summary: shipStatus === "done" ? "已闭环关闭" : "等待合入关闭",
      tools: [{ name: "Main" }],
    },
  ];

  const loops: LoopBack[] = [];
  const repairs = prog?.repairs ?? {};
  const repairTotal = Object.values(repairs).reduce((a, b) => a + (Number(b) || 0), 0);
  if (repairTotal > 0 || gate2?.result === "failed" || gate2?.result === "blocked") {
    const reasons: string[] = [];
    if (prog?.firstFailure) reasons.push(prog.firstFailure);
    if (gate2?.result === "blocked" && gate2.execution) reasons.push(gate2.execution);
    if (prog?.missingChannels?.length) reasons.push(`缺少外部通道: ${prog.missingChannels.join(", ")}`);
    loops.push({
      id: "verify-to-build",
      from: "verify",
      to: "build",
      label: gate2?.result === "blocked" ? "blocked" : "checks / repair",
      count: Math.max(repairTotal, gate2?.result === "failed" || gate2?.result === "blocked" ? 1 : 0),
      reasons: reasons.length > 0 ? reasons : undefined,
    });
  }

  const artifacts: LoopArtifact[] = gates.map((g) => ({
    id: `gate-${g.gate}`,
    kind: "log",
    step: g.gate === 1 ? "plan" : g.gate === 2 ? "build" : "verify",
    title: `Gate ${g.gate} · ${g.result}`,
    status: g.result === "passed" ? "pass" : g.result === "failed" || g.result === "blocked" ? "fail" : undefined,
    meta: [g.harness, g.environment, formatIsoShort(g.time)].filter(Boolean).join(" · "),
    lines: [
      g.harness ? `$ ${g.harness}` : `$ gate ${g.gate}`,
      ...(g.execution ? g.execution.split(/(?<=\.)\s+/).slice(0, 3) : [`result=${g.result}`]),
    ],
  }));

  const branch = busyChild?.branch || prog?.liveSession?.branch;
  const subtitle = [repo?.fullName, branch || `#${task.id}`].filter(Boolean).join(" · ");

  return { steps, loops, artifacts, subtitle };
}

function buildMonitorData(task: DevLoopTask): {
  state: AgentMonitorState;
  agent: { name: string; role?: string };
  current?: { label: string; kind?: "read" | "search" | "edit" | "run" | "think" | "web" };
  steps: AgentRunStep[];
  ask?: { title: string; command?: string };
  outcome?: { note?: string };
} {
  const prog = task.progress;
  const live = prog?.liveSession;
  const children = prog?.childSessions ?? [];
  const busyChild = children.find((c) => c.state === "busy");
  const latestChild = children[0];
  const blockers = prog?.blockers ?? [];
  const actions = prog?.actions ?? [];

  let state: AgentMonitorState = "idle";
  if (task.group === "completed") {
    state = "finished";
  } else if (busyChild || live?.state === "busy") {
    state = "running";
  } else if (blockers.length > 0 || task.group === "attention") {
    state = "waiting";
  } else {
    state = "idle";
  }

  const focusSession = busyChild || (live?.state === "busy" ? live : latestChild || live);
  const agentName = busyChild
    ? busyChild.title || "子执行会话"
    : live
      ? "主协调会话"
      : "Lody 会话";
  const roleParts = [
    focusSession?.branch,
    live?.machineOnline === false ? "设备离线" : live?.machineOnline === true ? "在线" : undefined,
    live?.state === "idle" && !busyChild ? "会话空闲" : undefined,
  ].filter(Boolean);

  const steps: AgentRunStep[] = [];
  if (live) {
    steps.push({
      id: `sess-${live.id}`,
      label: `主会话 · ${live.branch || live.id.slice(0, 8)} (${live.state})`,
      kind: "think",
      state: live.state === "busy" ? "running" : "done",
      tool: "Coordinator",
      detail: live.latestSummary || `状态: ${live.state}`,
      output: [live.id, live.lastActivityAt ? `最后活跃: ${formatIsoShort(live.lastActivityAt)}` : ""]
        .filter(Boolean)
        .join("\n"),
    });
  }
  for (const child of children) {
    steps.push({
      id: `child-${child.id}`,
      label: `${child.title || child.branch || child.id.slice(0, 8)} (${child.state})`,
      kind: "run",
      state: child.state === "busy" ? "running" : "done",
      tool: child.branch || "Worker",
      detail: child.latestSummary || `子会话状态: ${child.state}`,
      output: [
        `session: ${child.id}`,
        child.branch ? `branch: ${child.branch}` : "",
        child.lastActivityAt ? `lastActivity: ${formatIsoShort(child.lastActivityAt)}` : "",
        child.settledAt ? `settled: ${formatIsoShort(child.settledAt)}` : "",
      ]
        .filter(Boolean)
        .join("\n"),
    });
  }
  if (steps.length === 0 && prog?.gates?.length) {
    for (const g of prog.gates) {
      steps.push({
        id: `m-gate-${g.gate}`,
        label: `Gate ${g.gate} · ${g.result}`,
        kind: "read",
        state: g.result === "passed" ? "done" : g.result === "failed" || g.result === "blocked" ? "failed" : "running",
        tool: g.harness || `Gate ${g.gate}`,
        detail: g.execution,
        output: g.environment,
      });
    }
  }

  const currentLabel =
    focusSession?.latestSummary ||
    (state === "idle" ? "主/子会话当前空闲，等待下一轮指令或事件" : task.subtitle || humanPhaseLabel(task.phase));

  const nextCmd = actions.length > 0 ? `devloop ${actions[0]} ${task.id}` : undefined;
  const ask =
    state === "waiting"
      ? {
          title:
            blockers.length > 0
              ? `阻塞: ${blockers.join(", ")}${prog?.missingChannels?.length ? ` · 缺少 ${prog.missingChannels.join(", ")}` : ""}`
              : task.subtitle || "等待人工处理",
          command: nextCmd,
        }
      : undefined;

  const outcome =
    state === "finished"
      ? {
          note: [
            task.pr && task.pr !== "—" ? (task.pr.startsWith("PR ") ? task.pr : `PR ${task.pr}`) : "",
            task.subtitle,
          ]
            .filter(Boolean)
            .join(" · "),
        }
      : undefined;

  return {
    state,
    agent: { name: agentName, role: roleParts.join(" · ") || task.session.slice(0, 12) },
    current: { label: currentLabel, kind: state === "running" ? "run" : "think" },
    steps,
    ask,
    outcome,
  };
}

function buildActivityLogData(task: DevLoopTask): {
  agents: ActivityAgent[];
  entries: ActivityEntry[];
} {
  const prog = task.progress;
  const events = prog?.events ?? [];
  const children = prog?.childSessions ?? [];
  const live = prog?.liveSession;

  const agents: ActivityAgent[] = [
    { id: "coord", name: "Coordinator" },
    { id: "operator", name: prog?.owner || "Operator", person: true },
  ];
  children.forEach((c, idx) => {
    agents.push({
      id: `child-${c.id}`,
      name: c.title || `Worker ${idx + 1}`,
      color: CHILD_COLORS[idx % CHILD_COLORS.length],
    });
  });

  const entries: ActivityEntry[] = [];
  for (const ev of events) {
    const isBlock = ev.action === "block" || ev.result === "blocked" || ev.result === "failed";
    const transition =
      ev.fromPhase && ev.toPhase && ev.fromPhase !== ev.toPhase
        ? `${ev.fromPhase} → ${ev.toPhase}`
        : ev.toPhase || "";
    const chipLabel =
      ev.gate && ev.gate > 0
        ? `Gate ${ev.gate}${ev.result ? ` · ${ev.result}` : ""}`
        : ev.reason
          ? `blocked:${ev.reason}`
          : transition || `rev ${ev.revision}`;

    entries.push({
      id: `wf-${ev.revision}-${ev.action}`,
      group: ev.action === "create" || ev.action === "plan" || ev.action === "ready" ? "Plan" : "Execution",
      kind: isBlock ? "error" : ev.action === "evidence" ? "test" : ev.action === "ready" ? "done" : "tool",
      agent: ev.action === "ready" ? "operator" : "coord",
      action: `${ev.action}`,
      chip: chipLabel ? { label: chipLabel } : undefined,
      after: `rev ${ev.revision}`,
      quote: ev.summary || undefined,
      status: isBlock ? "failed" : "done",
      badge: ev.result === "blocked" ? "blocked" : undefined,
      at: ev.at ? Date.parse(ev.at) : undefined,
    });
  }

  children.forEach((child) => {
    const threadId = `thread-${child.id}`;
    const urls = lodySessionUrls(child.id, task.lodyWorkspaceId, task.lodyWorkspaceSlug);
    entries.push({
      id: `child-entry-${child.id}`,
      group: "Sub-agent",
      thread: threadId,
      kind: child.state === "busy" ? "tool" : "test",
      agent: `child-${child.id}`,
      action: child.state === "busy" ? "is executing on" : "reported from",
      chip: { label: child.branch || child.id.slice(0, 8), href: urls.web || urls.desktop },
      quote: child.latestSummary || undefined,
      status: child.state === "busy" ? "running" : "done",
      at: child.lastActivityAt ? Date.parse(child.lastActivityAt) : undefined,
    });
    if (child.settledAt) {
      entries.push({
        id: `child-merge-${child.id}`,
        group: "Sub-agent",
        kind: "message",
        agent: "coord",
        action: "received worker receipt from",
        chip: { label: child.branch || child.id.slice(0, 8) },
        merges: [threadId],
        at: Date.parse(child.settledAt),
      });
    }
  });

  if (live?.latestSummary) {
    entries.push({
      id: `coord-live-${live.id}`,
      group: "Live",
      kind: live.state === "busy" ? "tool" : "message",
      agent: "coord",
      action: live.state === "busy" ? "is actively working" : "latest update",
      chip: live.branch ? { label: live.branch } : undefined,
      quote: live.latestSummary,
      status: live.state === "busy" ? "running" : "done",
      at: live.lastActivityAt ? Date.parse(live.lastActivityAt) : undefined,
    });
  }

  return { agents, entries };
}

function buildTrailSteps(task: DevLoopTask): TrailStep[] {
  const prog = task.progress;
  const rawPhase = (prog?.phase || task.phase || "").toLowerCase();
  const rank = task.group === "completed" ? 5 : phaseRank(rawPhase);
  const gates = prog?.gates ?? [];
  const gate1 = gates.find((g) => g.gate === 1);
  const gate2 = gates.find((g) => g.gate === 2);
  const gate3 = gates.find((g) => g.gate === 3);
  const blockers = prog?.blockers ?? [];
  const children = prog?.childSessions ?? [];
  const busyChild = children.find((c) => c.state === "busy");
  const isBusy = prog?.liveSession?.state === "busy" || Boolean(busyChild);

  const planState: TrailStep["state"] =
    task.gate1Approved || gate1?.result === "passed" || rank >= 2
      ? "done"
      : rawPhase === "planning"
        ? "waiting"
        : rawPhase === "triage"
          ? "running"
          : task.group === "queued"
            ? "pending"
            : "done";

  const buildState: TrailStep["state"] =
    rank >= 3
      ? "done"
      : blockers.length > 0 || gate2?.result === "blocked"
        ? "waiting"
        : gate2?.result === "failed"
          ? "failed"
          : rank === 2 || isBusy
            ? "running"
            : "pending";

  const verifyState: TrailStep["state"] =
    gate3?.result === "passed" || rawPhase === "verified" || rank >= 4
      ? "done"
      : gate3?.result === "failed"
        ? "failed"
        : rawPhase === "verifying"
          ? "running"
          : "pending";

  const reviewState: TrailStep["state"] =
    rank >= 5 ? "done" : rawPhase === "in-review" || rawPhase === "in_review" ? "running" : "pending";

  const shipState: TrailStep["state"] = task.group === "completed" || rank >= 5 ? "done" : "pending";

  const buildSubs: TrailStep["substeps"] = [];
  if (gate2) {
    buildSubs.push({
      id: "g2",
      title: gate2.execution || `Gate 2 · ${gate2.result}`,
      detail: `Gate 2 · ${gate2.result}`,
      state: gate2.result === "passed" ? "done" : "running",
    });
  }
  for (const child of children) {
    buildSubs.push({
      id: `sub-${child.id}`,
      title: child.latestSummary || child.title || "Linked worker session",
      detail: child.branch || child.state,
      state: child.state === "busy" ? "running" : "done",
    });
  }

  return [
    {
      id: "plan",
      title: "方案规划与 Gate 1 审批",
      state: planState,
      gate: true,
      duration: planState === "done" ? "Gate 1" : undefined,
      substeps: gate1?.execution
        ? [{ id: "g1", title: gate1.execution, detail: gate1.actor || "passed", state: "done" }]
        : undefined,
    },
    {
      id: "build",
      title:
        blockers.length > 0
          ? `开发与验证（${blockers.map((b) => `blocked:${b}`).join(", ")}）`
          : "开发实施与本地验证",
      state: buildState,
      status: buildState === "running" ? (busyChild ? "Worker 执行中" : "实施中") : undefined,
      gate: blockers.length > 0,
      substeps: buildSubs.length > 0 ? buildSubs : undefined,
    },
    {
      id: "verify",
      title: "独立验证（Gate 3）",
      state: verifyState,
      gate: true,
    },
    {
      id: "review",
      title: task.pr && task.pr !== "—" ? `PR 评审（${task.pr}）` : "PR 评审与 CI",
      state: reviewState,
    },
    {
      id: "ship",
      title: "合入主分支并关闭",
      state: shipState,
    },
  ];
}

export function TaskProgressView({
  task,
  org,
  project,
  repo,
  githubUrl,
  decisionSlot,
  onRefresh,
}: {
  task: DevLoopTask;
  org: OrgProfile;
  project?: ProjectItem;
  repo?: RepoItem;
  githubUrl?: string;
  decisionSlot?: ReactNode;
  onRefresh: () => void;
}) {
  const [copiedAction, setCopiedAction] = useState(false);

  const prog = task.progress;
  const blockers = prog?.blockers ?? [];
  const missingChannels = prog?.missingChannels ?? [];
  const missingCaps = prog?.missingCapabilities ?? [];
  const actions = prog?.actions ?? [];
  const lease = leaseStatusText(prog?.leaseUntil);

  const trailSteps = useMemo(() => buildTrailSteps(task), [task]);
  const loopData = useMemo(() => buildLoopData(task, repo), [task, repo]);
  const monitorData = useMemo(() => buildMonitorData(task), [task]);
  const logData = useMemo(() => buildActivityLogData(task), [task]);

  const hasBoundSession = Boolean(task.session && task.session !== "—" && !task.session.includes("待人工"));
  const needsApprovalCard =
    blockers.length > 0 ||
    missingChannels.length > 0 ||
    missingCaps.length > 0 ||
    (task.phase === "planning" && !task.gate1Approved);

  const nextActionCmd =
    actions.length > 0 ? `devloop --repo ${repo?.fullName ?? "owner/repo"} ${actions[0]} ${task.id}` : "";

  const copyCommand = async () => {
    if (!nextActionCmd) return;
    try {
      await navigator.clipboard.writeText(nextActionCmd);
      setCopiedAction(true);
      setTimeout(() => setCopiedAction(false), 1800);
    } catch {
      setCopiedAction(false);
    }
  };

  return (
    <div className="dl-detail-container" data-testid="task-progress-view">
      {/* Row 1: Hero Header + Compact KPI Strip */}
      <div className="dl-detail-hero">
        <div className="dl-detail-hero-left">
          <h1 style={{ fontSize: 19, fontWeight: 650, lineHeight: 1.35 }} data-testid="drawer-task-title">
            {task.title}
          </h1>
          <p style={{ fontSize: 13, color: "var(--ink-2)", lineHeight: 1.45 }} data-testid="drawer-task-subtitle">
            {task.subtitle || humanPhaseLabel(task.phase)}
          </p>
          <div style={{ display: "flex", flexWrap: "wrap", gap: 6, alignItems: "center", marginTop: 2 }}>
            {(prog?.phase || task.phase) && (
              <Badge tone={blockers.length > 0 ? "warning" : task.group === "completed" ? "success" : "info"} size="sm">
                阶段 · {humanPhaseLabel(prog?.phase || task.phase)}
              </Badge>
            )}
            {prog?.generation ? (
              <Badge tone="neutral" size="sm">
                Gen {prog.generation} · Rev {task.revisions}
              </Badge>
            ) : null}
            {lease && (
              <Badge tone={lease.expired ? "warning" : "neutral"} size="sm">
                {lease.text}
              </Badge>
            )}
            {task.pr && task.pr !== "—" && (
              <Badge tone="neutral" size="sm">
                {task.pr.startsWith("PR ") ? task.pr : `PR ${task.pr}`}
              </Badge>
            )}
            {task.progress?.requirePRMedia && (
              <Badge tone="warning" size="sm">
                需视觉附件
              </Badge>
            )}
            {task.progress?.prGuards?.map((g) => (
              <Badge key={g} tone="info" size="sm">
                guard:{g}
              </Badge>
            ))}
          </div>
        </div>

        <div className="dl-detail-kpis">
          <div className="dl-detail-kpi">
            <span className="dl-kv-label">任务评级</span>
            <span className="dl-kv-val mono" data-testid="drawer-level">
              {task.level}
            </span>
          </div>
          <div className="dl-detail-kpi">
            <span className="dl-kv-label">Revision</span>
            <span className="dl-kv-val mono" data-testid="drawer-revisions">
              {task.revisions} 轮
            </span>
          </div>
          <div className="dl-detail-kpi">
            <span className="dl-kv-label">Token 消耗</span>
            <span className="dl-kv-val mono" data-testid="drawer-tokens">
              {task.tokens === null ? "unknown" : formatTokens(task.tokens)}
            </span>
          </div>
          <div className="dl-detail-kpi">
            <span className="dl-kv-label">累计耗时</span>
            <span className="dl-kv-val mono">{task.elapsed}</span>
          </div>
        </div>
      </div>

      {/* Row 2: Action / Blocking Alert (full width when present) */}
      {task.gate4 && <Gate4Review review={task.gate4} key={task.gate4.Key + task.gate4.Token} />}
      {decisionSlot}
      {needsApprovalCard && (
        <div data-testid="task-blocker-card">
          <ApprovalCard
            actions="tray"
            allowAlways={false}
            shortcuts={false}
            label={blockers.length > 0 ? `blocked:${blockers.join(",")}` : "Gate 1 · 方案待审批"}
            title={
              blockers.includes("external")
                ? "外部依赖阻塞，等待处理后解除"
                : blockers.length > 0
                  ? `任务已阻塞（${blockers.join(", ")}）`
                  : "等待 Gate 1 方案审批"
            }
            description={prog?.firstFailure || task.subtitle}
            risk={lease?.expired || blockers.length > 0 ? "high" : "medium"}
            details={[
              ...(missingChannels.length > 0 ? [{ label: "缺失外部通道", value: missingChannels.join(", ") }] : []),
              ...(missingCaps.length > 0 ? [{ label: "缺失能力", value: missingCaps.join(", ") }] : []),
              ...(lease ? [{ label: "租约状态", value: lease.text }] : []),
              ...(nextActionCmd ? [{ label: "建议命令", value: nextActionCmd }] : []),
            ]}
            approveLabel={githubUrl ? "打开 GitHub 处理 ↗" : "刷新状态"}
            denyLabel={nextActionCmd ? (copiedAction ? "已复制命令" : "复制命令") : "刷新"}
            status="pending"
            onApprove={() => {
              if (githubUrl) window.open(githubUrl, "_blank", "noopener,noreferrer");
              else onRefresh();
            }}
            onDeny={() => {
              if (nextActionCmd) void copyCommand();
              else onRefresh();
            }}
          />
        </div>
      )}

      {/* Row 3: Full-Width Native 5-Column Horizontal AgentLoop */}
      <div data-testid="task-loop">
        <AgentLoop
          title="Dev loop"
          subtitle={loopData.subtitle}
          iteration={prog?.generation ?? 1}
          steps={loopData.steps}
          loops={loopData.loops}
          artifacts={loopData.artifacts}
        />
      </div>

      {/* Row 4: Spacious 2-Column Content Grid */}
      <div className="dl-detail-grid">
        {/* Left Column: Execution Activity Stream + Approved Plan */}
        <div className="dl-detail-col">
          {logData.entries.length > 0 ? (
            <div data-testid="task-activity-log">
              <AgentActivityLog
                title="执行轨迹与子会话"
                task={`#${task.id}`}
                agents={logData.agents}
                entries={logData.entries}
              />
            </div>
          ) : (
            <div style={{ display: "flex", flexDirection: "column", gap: 8 }}>
              <div style={{ display: "flex", justifyContent: "space-between", fontSize: 11.5, color: "var(--ink-3)" }}>
                <span>Revision 执行明细（点击展开）</span>
                <span className="mono">累计耗时 {task.elapsed}</span>
              </div>
              {task.revHistory.length > 0 ? (
                task.revHistory.map((r) => (
                  <div key={r.rev} data-testid={`revision-card-${r.rev}`}>
                    <ToolCallCard
                      name={r.name}
                      summary={r.summary}
                      status={r.status}
                      duration={r.durationMs > 0 ? r.durationMs : undefined}
                      args={r.args}
                      result={r.result}
                      error={r.error}
                    />
                  </div>
                ))
              ) : (
                <Card>
                  <CardContent>
                    <div style={{ fontSize: 12, color: "var(--ink-3)" }}>
                      该任务当前在队列中等待，尚未触发模型调用（0 tokens）。
                    </div>
                  </CardContent>
                </Card>
              )}
            </div>
          )}

          {prog?.plan && (
            <Card>
              <CardHeader title="已批准执行方案" titleAs="h4" />
              <CardContent>
                <p style={{ fontSize: 12.5, color: "var(--ink-2)", lineHeight: 1.6, whiteSpace: "pre-wrap" }}>
                  {prog.plan}
                </p>
              </CardContent>
            </Card>
          )}
        </div>

        {/* Right Column: Live Session Monitor + Step Trail + Execution Context */}
        <div className="dl-detail-col">
          {hasBoundSession && (
            <div style={{ display: "flex", flexDirection: "column", gap: 8 }} data-testid="task-live-monitor">
              <AgentMonitor
                state={monitorData.state}
                agent={monitorData.agent}
                current={monitorData.current}
                steps={monitorData.steps}
                ask={monitorData.ask}
                outcome={monitorData.outcome}
              />
              {prog?.childSessions && prog.childSessions.length > 0 && (
                <div style={{ display: "flex", flexWrap: "wrap", gap: 6 }}>
                  {prog.childSessions.map((c: LiveSessionInfo) => {
                    const urls = lodySessionUrls(c.id, task.lodyWorkspaceId, task.lodyWorkspaceSlug);
                    return (
                      <a
                        key={c.id}
                        href={urls.web || urls.desktop}
                        target="_blank"
                        rel="noopener noreferrer"
                        className="ui-button"
                        data-variant="ghost"
                        data-size="sm"
                        title={c.title || c.id}
                      >
                        子会话 · {c.branch || c.id.slice(0, 8)} ({c.state}) ↗
                      </a>
                    );
                  })}
                </div>
              )}
            </div>
          )}

          <div data-testid="task-trail">
            <AgentTrail
              title="阶段进度轨迹"
              agent={{ name: `${task.level} · Rev ${task.revisions}` }}
              steps={trailSteps}
            />
          </div>

          <Card>
            <CardHeader title="归属与执行上下文" titleAs="h4" />
            <CardContent>
              <div className="dl-prop-list">
                <div className="dl-prop-row">
                  <span>当前阶段</span>
                  <span>{humanPhaseLabel(prog?.phase || task.phase)}</span>
                </div>
                <div className="dl-prop-row">
                  <span>关联 PR</span>
                  <span className="mono">{task.pr || "—"}</span>
                </div>
                <div className="dl-prop-row">
                  <span>所属组织</span>
                  <span>{org.name}</span>
                </div>
                <div className="dl-prop-row">
                  <span>所属项目</span>
                  <span>{project?.name ?? "—"}</span>
                </div>
                <div className="dl-prop-row">
                  <span>代码仓库</span>
                  <span className="mono">{repo?.fullName ?? "—"}</span>
                </div>
                <div className="dl-prop-row">
                  <span>Execution Key</span>
                  <span className="mono">{task.executionKey}</span>
                </div>
                <div className="dl-prop-row">
                  <span>Lody 会话</span>
                  <span className="mono">{task.session}</span>
                </div>
              </div>
            </CardContent>
          </Card>
        </div>
      </div>
    </div>
  );
}
