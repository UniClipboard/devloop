export type TaskLevel = string;
export type TaskGroup = "running" | "attention" | "completed" | "queued";

export interface RepoItem {
  id: string;
  name: string; // short name e.g. core-daemon
  fullName: string; // e.g. acme-org/core-daemon
  repoNumId: number;
  defaultBranch: string;
}

export interface ProjectItem {
  id: string;
  name: string;
  description: string;
  repos: RepoItem[];
}

export interface OrgProfile {
  id: string;
  name: string;
  slug: string;
  ownerEmail: string;
}

export const CURRENT_ORG: OrgProfile = {
  id: "org-acme",
  name: "Acme Org",
  slug: "acme-org",
  ownerEmail: "operator@example.org",
};

export const PROJECTS: ProjectItem[] = [
  {
    id: "proj-clipboard",
    name: "Clipboard Suite",
    description: "跨端剪贴板同步套件（守护进程 / macOS 端 / 中继服务）",
    repos: [
      { id: "repo-core", name: "core-daemon", fullName: "acme-org/core-daemon", repoNumId: 202, defaultBranch: "main" },
      { id: "repo-macos", name: "macos-client", fullName: "acme-org/macos-client", repoNumId: 203, defaultBranch: "main" },
      { id: "repo-sync", name: "sync-relay", fullName: "acme-org/sync-relay", repoNumId: 204, defaultBranch: "main" },
    ],
  },
  {
    id: "proj-devloop",
    name: "DevLoop Infra",
    description: "事件驱动任务调度器与 Cloudflare Worker 收件箱",
    repos: [
      { id: "repo-orch", name: "orchestrator", fullName: "acme-org/orchestrator", repoNumId: 301, defaultBranch: "main" },
      { id: "repo-worker", name: "cf-worker", fullName: "acme-org/cf-worker", repoNumId: 302, defaultBranch: "main" },
    ],
  },
];

export interface RevisionRecord {
  rev: number;
  name: string;
  summary: string;
  status: "running" | "success" | "error";
  tokens: number;
  durationMs: number;
  args: Record<string, unknown>;
  result?: Record<string, unknown>;
  error?: string;
}

export interface GateObservation {
  gate: number;
  result: "passed" | "failed" | "blocked" | "running" | string;
  harness?: string;
  execution?: string;
  environment?: string;
  head?: string;
  actor?: string;
  time?: string;
}

export interface WorkflowEvent {
  revision: number;
  action: string;
  fromPhase?: string;
  toPhase?: string;
  actor?: string;
  at?: string;
  reason?: string;
  gate?: number;
  result?: string;
  summary?: string;
}

export interface LiveSessionInfo {
  id: string;
  title?: string;
  state: "busy" | "idle" | "unknown" | string;
  machineOnline?: boolean;
  branch?: string;
  lastActivityAt?: string;
  settledAt?: string;
  latestSummary?: string;
  observedAt?: string;
}

export interface TaskProgress {
  phase?: string;
  owner?: string;
  generation?: number;
  leaseUntil?: string;
  activityAt?: string;
  plan?: string;
  blockers?: string[];
  missingCapabilities?: string[];
  missingChannels?: string[];
  actions?: string[];
  prGuards?: string[];
  requirePRMedia?: boolean;
  firstFailure?: string;
  repairs?: Record<string, number>;
  gates?: GateObservation[];
  events?: WorkflowEvent[];
  liveSession?: LiveSessionInfo;
  childSessions?: LiveSessionInfo[];
}

export interface DevLoopTask {
  gate4?: {
    Repo: string; Issue: number; PR: number; Revision: number; Generation: number;
    Head: string; Base: string; Gate2: string; Gate3: string; Token: string;
    Key: string; Level: string; Merge: string; Mode: string; Commit: string;
    Status: "pending" | "external" | "integrating" | "merged";
    Blocker: string; Checks: string; Until: string; Delivery: string;
    Guards: string[] | null; MediaRequired: boolean; BranchEvidence: boolean[];
  };
  id: number;
  projectId: string;
  repoId: string;
  deviceId?: string;
  deviceName?: string;
  level: TaskLevel;
  group: TaskGroup;
  phase?: string;
  title: string;
  subtitle: string;
  session: string;
  lodyWorkspaceId?: string;
  lodyWorkspaceSlug?: string;
  pr: string;
  executionKey: string;
  deliveryGuid: string;
  revisions: number;
  tokens: number | null;
  elapsed: string;
  gate1Approved: boolean;
  revHistory: RevisionRecord[];
  progress?: TaskProgress;
}

export interface LevelMeta {
  label: string;
  tone: "purple" | "info" | "neutral" | "warning";
  rule: string;
}

export const LEVEL_META: Record<string, LevelMeta> = {
  L4: {
    label: "L4",
    tone: "purple",
    rule: "高风险架构/安全 · 需人工 Gate 1 方案审批、独立 Gate 3 与人工合入",
  },
  L3: {
    label: "L3",
    tone: "warning",
    rule: "高复杂度 · 独立 Gate 3 验证与 Gate 4 人工审批",
  },
  L2: {
    label: "L2",
    tone: "info",
    rule: "中复杂度 · 标准实现与独立 Gate 3 自动化验证",
  },
  L1: {
    label: "L1",
    tone: "neutral",
    rule: "低复杂度 · 单目录改动，快速收敛",
  },
  L0: {
    label: "L0",
    tone: "neutral",
    rule: "白名单文档/本地化 · 快速 CI 通道",
  },
};

export function getLevelMeta(level: string): LevelMeta {
  if (LEVEL_META[level]) return LEVEL_META[level];
  return {
    label: level,
    tone: "info",
    rule: `策略层级 ${level}`,
  };
}

export function sortLevelsDescending(levels: Iterable<string>): string[] {
  const unique = Array.from(new Set(Array.from(levels).filter(Boolean)));
  const parseNumeric = (lvl: string): number | null => {
    const m = /^[A-Za-z](\d+)$/.exec(lvl);
    return m ? Number(m[1]) : null;
  };
  return unique.sort((a, b) => {
    const na = parseNumeric(a);
    const nb = parseNumeric(b);
    if (na !== null && nb !== null) return nb - na;
    if (na !== null) return -1;
    if (nb !== null) return 1;
    return a.localeCompare(b);
  });
}

export const INITIAL_TASKS: DevLoopTask[] = [
  {
    id: 42,
    projectId: "proj-clipboard",
    repoId: "repo-core",
    level: "L3",
    group: "running",
    phase: "in-progress",
    title: "为 Relay 轮询增加确定性重试预算控制",
    subtitle: "PR #122 · 开发实施中",
    session: "lody-sess-042a",
    lodyWorkspaceId: "ws-demo",
    lodyWorkspaceSlug: "demo-team",
    pr: "PR #122（草稿）",
    executionKey: "202:42:intake",
    deliveryGuid: "deliv-8f3a-0042",
    revisions: 2,
    tokens: 142400,
    elapsed: "14m",
    gate1Approved: true,
    progress: {
      phase: "in-progress",
      owner: "operator-a",
      generation: 1,
      plan: "Add bounded retry budget to relay lease poller, preserve backoff metrics, and verify recovery under transient 503.",
      gates: [
        {
          gate: 1,
          result: "passed",
          harness: "DevLoop L3 human plan review",
          execution: "Approved bounded retry budget plan and failure matrix.",
          actor: "operator-a",
          time: "2026-12-16T00:09:00Z",
        },
      ],
      events: [
        { revision: 1, action: "create", fromPhase: "new", toPhase: "triage", actor: "operator-a", at: "2026-12-16T00:01:00Z" },
        { revision: 2, action: "ready", fromPhase: "planning", toPhase: "ready", actor: "operator-a", at: "2026-12-16T00:09:00Z", summary: "Approved bounded retry budget plan." },
        { revision: 3, action: "claim", fromPhase: "ready", toPhase: "in-progress", actor: "operator-a", at: "2026-12-16T00:10:00Z" },
      ],
      liveSession: {
        id: "lody-sess-042a",
        state: "busy",
        machineOnline: true,
        branch: "intake-42",
        latestSummary: "Delegated retry budget patch to isolated worker session.",
      },
      childSessions: [
        {
          id: "lody-worker-042b",
          title: "#42 Retry budget implementation",
          state: "busy",
          branch: "feat/relay-retry-budget",
          latestSummary: "Running deterministic 503 backoff unit tests.",
        },
      ],
    },
    revHistory: [
      {
        rev: 1,
        name: "Rev 1 · 方案与 Gate 1",
        summary: "24.2k tok · 已放行",
        status: "success",
        tokens: 24200,
        durationMs: 182000,
        args: { repo: "acme-org/core-daemon", issue: 42, level: "L3" },
        result: { gate1: "approved", files: ["cmd/daemon/worker.go", "docs/contracts.md"] },
      },
      {
        rev: 2,
        name: "Rev 2 · 编码与验证",
        summary: "118.2k tok · 进行中",
        status: "running",
        tokens: 118200,
        durationMs: 660000,
        args: { session: "lody-sess-042a", turn: "turn-u-0091", level: "L3" },
      },
    ],
  },
  {
    id: 44,
    projectId: "proj-clipboard",
    repoId: "repo-core",
    level: "L3",
    group: "attention",
    phase: "in-progress",
    title: "Fedora 45: Make current RPMs available through COPR",
    subtitle: "开发实施中 · 外部阻塞（缺少通道: copr-alpha, copr-stable）",
    session: "lody-sess-044a",
    lodyWorkspaceId: "ws-demo",
    lodyWorkspaceSlug: "demo-team",
    pr: "—",
    executionKey: "202:44:intake",
    deliveryGuid: "deliv-9c44-0044",
    revisions: 6,
    tokens: null,
    elapsed: "7h",
    gate1Approved: true,
    progress: {
      phase: "in-progress",
      owner: "operator-a",
      generation: 1,
      leaseUntil: "2026-12-16T00:41:20Z",
      plan: "Compare Fedora 45 metadata for Stable and Alpha, verify isolated rpmbuild on aarch64/x86_64, and confirm DNF install/upgrade.",
      blockers: ["external"],
      missingChannels: ["copr-alpha", "copr-stable"],
      actions: ["unblock"],
      gates: [
        {
          gate: 1,
          result: "passed",
          harness: "DevLoop L3 human plan review",
          execution: "Explicit approval of 5-step Fedora 45 COPR diagnosis and verification plan.",
          actor: "operator-a",
          time: "2026-12-16T00:09:00Z",
        },
        {
          gate: 2,
          result: "blocked",
          harness: "COPR metadata & repodata probe",
          execution: "Stable build lacks Fedora 45 targets (HTTP 404). Alpha includes both fc45 targets. External COPR config required.",
          actor: "operator-a",
          time: "2026-12-16T00:16:51Z",
        },
      ],
      events: [
        { revision: 1, action: "create", fromPhase: "new", toPhase: "triage", actor: "operator-a", at: "2026-12-16T00:01:56Z" },
        { revision: 3, action: "ready", fromPhase: "planning", toPhase: "ready", actor: "operator-a", at: "2026-12-16T00:10:48Z", summary: "Approved 5-step plan." },
        { revision: 4, action: "claim", fromPhase: "ready", toPhase: "in-progress", actor: "operator-a", at: "2026-12-16T00:11:20Z" },
        { revision: 5, action: "evidence", fromPhase: "in-progress", toPhase: "in-progress", actor: "operator-a", gate: 2, result: "blocked", at: "2026-12-16T00:18:28Z", summary: "Stable fc45 returned HTTP 404; external config required." },
        { revision: 6, action: "block", fromPhase: "in-progress", toPhase: "in-progress", actor: "operator-a", reason: "external", at: "2026-12-16T00:19:10Z" },
      ],
      liveSession: {
        id: "lody-sess-044a",
        state: "idle",
        machineOnline: true,
        branch: "intake-44",
        lastActivityAt: "2026-12-16T06:58:02Z",
        latestSummary: "已复核本地 Fedora 45 RPM 构建与校验清单，等待外部 COPR Stable 启用 fc45 目标。",
      },
      childSessions: [
        {
          id: "lody-worker-044b",
          title: "#44 Fedora 45 COPR 验证与修复",
          state: "idle",
          branch: "fix/fedora45-copr",
          lastActivityAt: "2026-12-16T06:57:21Z",
          settledAt: "2026-12-16T06:57:34Z",
          latestSummary: "Fedora 45 aarch64 原生 rpmbuild 通过，17/17 文件与依赖摘要全部一致。",
        },
      ],
    },
    revHistory: [],
  },
  {
    id: 43,
    projectId: "proj-clipboard",
    repoId: "repo-macos",
    level: "L2",
    group: "attention",
    title: "修复主机休眠唤醒后的陈旧租约状态同步",
    subtitle: "create_uncertain · 退出码 3 暂停保护",
    session: "待人工核对目录",
    pr: "—",
    executionKey: "203:43:intake",
    deliveryGuid: "deliv-9b2c-0043",
    revisions: 1,
    tokens: 18100,
    elapsed: "4m",
    gate1Approved: false,
    revHistory: [
      {
        rev: 1,
        name: "Rev 1 · 创建会话",
        summary: "18.1k tok · 启动超时锁槽",
        status: "error",
        tokens: 18100,
        durationMs: 240000,
        args: { repo: "acme-org/macos-client", key: "203:43:intake" },
        error: "create_uncertain: CLI exited before returning session_id. Inspect Lody catalog before retrying.",
      },
    ],
  },
  {
    id: 41,
    projectId: "proj-clipboard",
    repoId: "repo-sync",
    level: "L2",
    group: "completed",
    title: "补齐 X-Hub-Signature-256 常量时间签名校验",
    subtitle: "PR #119 已合并 · lody-sess-041c",
    session: "lody-sess-041c",
    pr: "PR #119 · 已合并",
    executionKey: "204:41:intake",
    deliveryGuid: "deliv-7e11-0041",
    revisions: 4,
    tokens: 284600,
    elapsed: "34m",
    gate1Approved: true,
    revHistory: [
      {
        rev: 1,
        name: "Rev 1 · 方案与边界",
        summary: "22.0k tok",
        status: "success",
        tokens: 22000,
        durationMs: 240000,
        args: { repo: "acme-org/sync-relay", issue: 41, level: "L2" },
        result: { status: "ready_for_impl" },
      },
      {
        rev: 2,
        name: "Rev 2 · 首次实现",
        summary: "126.4k tok · CI 报错",
        status: "error",
        tokens: 126400,
        durationMs: 720000,
        args: { pr: 119, commit: "a1b2c3d" },
        error: "CI failed: go vet reported unchecked error in signature parser",
      },
      {
        rev: 3,
        name: "Rev 3 · CI 修复",
        summary: "98.1k tok · 通过",
        status: "success",
        tokens: 98100,
        durationMs: 660000,
        args: { pr: 119, repair_round: 1 },
        result: { ci: "passed" },
      },
      {
        rev: 4,
        name: "Rev 4 · 审查合并",
        summary: "38.1k tok · PR #119 合并",
        status: "success",
        tokens: 38100,
        durationMs: 420000,
        args: { pr: 119, head: "d4e5f6a" },
        result: { merged: true },
      },
    ],
  },
  {
    id: 38,
    projectId: "proj-devloop",
    repoId: "repo-worker",
    level: "L3",
    group: "completed",
    title: "实现 Cloudflare Durable Object 原子租约锁",
    subtitle: "PR #114 已合并 · lody-sess-038e",
    session: "lody-sess-038e",
    pr: "PR #114 · 已合并",
    executionKey: "302:38:intake",
    deliveryGuid: "deliv-6c38-0038",
    revisions: 5,
    tokens: 412300,
    elapsed: "52m",
    gate1Approved: true,
    revHistory: [
      {
        rev: 1,
        name: "Rev 1 · 初始方案",
        summary: "34.0k tok",
        status: "success",
        tokens: 34000,
        durationMs: 360000,
        args: { repo: "acme-org/cf-worker", issue: 38, level: "L3" },
        result: { gate1: "needs_clarification" },
      },
      {
        rev: 2,
        name: "Rev 2 · 补充 TTL 边界",
        summary: "42.3k tok · Gate 1 通过",
        status: "success",
        tokens: 42300,
        durationMs: 300000,
        args: { ttl_seconds: 60 },
        result: { gate1: "approved" },
      },
      {
        rev: 3,
        name: "Rev 3 · 首次编码",
        summary: "158.0k tok · 夹具报错",
        status: "error",
        tokens: 158000,
        durationMs: 1020000,
        args: { file: "cloudflare/relay.js" },
        error: "Local SQLite fixture mismatch on RETURNING clause",
      },
      {
        rev: 4,
        name: "Rev 4 · 夹具对齐修复",
        summary: "124.0k tok · 15 场景通过",
        status: "success",
        tokens: 124000,
        durationMs: 900000,
        args: { repair_round: 1 },
        result: { e2e_scenarios_passed: 15 },
      },
      {
        rev: 5,
        name: "Rev 5 · 最终验证合并",
        summary: "54.0k tok · PR #114 合并",
        status: "success",
        tokens: 54000,
        durationMs: 540000,
        args: { pr: 114 },
        result: { merged: true },
      },
    ],
  },
  {
    id: 39,
    projectId: "proj-devloop",
    repoId: "repo-orch",
    level: "L1",
    group: "completed",
    title: "通过临时文件原子重命名输出 status.json 收据",
    subtitle: "PR #116 已关闭（合并待核验） · lody-sess-039a",
    session: "lody-sess-039a",
    pr: "PR #116 · 已关闭",
    executionKey: "301:39:intake",
    deliveryGuid: "deliv-6d39-0039",
    revisions: 1,
    tokens: 64200,
    elapsed: "9m",
    gate1Approved: true,
    revHistory: [
      {
        rev: 1,
        name: "Rev 1 · 单轮收敛交付",
        summary: "64.2k tok · 一次通过",
        status: "success",
        tokens: 64200,
        durationMs: 540000,
        args: { repo: "acme-org/orchestrator", issue: 39, level: "L1" },
        result: { closure_observed: true, integration_verified: "unknown" },
      },
    ],
  },
  {
    id: 45,
    projectId: "proj-clipboard",
    repoId: "repo-core",
    level: "L2",
    group: "queued",
    title: "在状态收据中透出 Relay 租约剩余时长",
    subtitle: "排队中 · 等待 1/1 槽位释放",
    session: "—",
    pr: "—",
    executionKey: "202:45:intake",
    deliveryGuid: "deliv-aa12-0045",
    revisions: 0,
    tokens: null,
    elapsed: "—",
    gate1Approved: false,
    revHistory: [],
  },
];

export function findProject(projectId: string): ProjectItem {
  return PROJECTS.find((p) => p.id === projectId) ?? PROJECTS[0];
}

export function findRepo(repoId: string): RepoItem {
  for (const p of PROJECTS) {
    const r = p.repos.find((x) => x.id === repoId);
    if (r) return r;
  }
  return PROJECTS[0].repos[0];
}

export function formatTokens(n: number | null): string {
  if (n === null) return "0";
  if (n >= 1000) return `${(n / 1000).toFixed(1).replace(/\.0$/, "")}k`;
  return String(n);
}
