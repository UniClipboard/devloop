import {
  CURRENT_ORG,
  INITIAL_TASKS,
  PROJECTS,
  type DevLoopTask,
  type RepoItem,
} from "@/data/tasks";
import type {
  AuthSession,
  DeviceItem,
  DevLoopDataSource,
  DispatchInput,
  EnrollTokenResult,
  EnrollTokenStatus,
  FixtureScenarioName,
  WorkspaceSnapshot,
} from "./types";

const ALLOWLIST = ["operator@example.org", "maintainer@example.org"];
const DEMO_PIN = "482910";

function clone<T>(v: T): T {
  return JSON.parse(JSON.stringify(v));
}

export function buildFixtureScenario(name: FixtureScenarioName): WorkspaceSnapshot {
  const nowIso = new Date().toISOString();
  const sampleDevices: DeviceItem[] = [
    {
      id: "dev_macbook_01",
      name: "MacBook Pro · 办公室",
      hostname: "macbook-pro.local",
      os: "darwin",
      arch: "arm64",
      status: "online",
      paused: false,
      maxParallel: 4,
      lastSeenAt: nowIso,
      taskCount: INITIAL_TASKS.length,
    },
    {
      id: "dev_linux_02",
      name: "Ubuntu Build Box",
      hostname: "build-02.internal",
      os: "linux",
      arch: "amd64",
      status: "offline",
      paused: false,
      maxParallel: 2,
      lastSeenAt: new Date(Date.now() - 18 * 60 * 1000).toISOString(),
      taskCount: 0,
    },
  ];

  const base: WorkspaceSnapshot = {
    source: `fixture:${name}`,
    org: clone(CURRENT_ORG),
    projects: clone(PROJECTS),
    tasks: clone(INITIAL_TASKS).map((t: DevLoopTask) => ({
      ...t,
      deviceId: "dev_macbook_01",
      deviceName: "MacBook Pro · 办公室",
    })),
    devices: sampleDevices,
    daemon: {
      running: true,
      paused: false,
      idleTokens: 0,
      activeSlot: 1,
      maxSlot: 4,
      syncedAt: nowIso,
    },
  };

  if (name === "empty") {
    base.tasks = [];
    base.daemon.activeSlot = 0;
  } else if (name === "uncertain") {
    base.tasks = base.tasks.filter((t) => t.group === "attention" || t.group === "queued");
    base.daemon.activeSlot = 0;
  } else if (name === "high-tokens") {
    base.tasks = base.tasks.map((t) =>
      t.tokens !== null ? { ...t, revisions: Math.max(t.revisions, 4), tokens: t.tokens * 2 } : t,
    );
  }
  return base;
}

export class FixtureDataSource implements DevLoopDataSource {
  readonly kind = "fixture" as const;
  readonly label = "Fixture";
  private snapshot: WorkspaceSnapshot;
  private authedEmail: string | null;

  constructor(scenario: FixtureScenarioName = "default", startAuthed = true) {
    this.snapshot = buildFixtureScenario(scenario);
    this.authedEmail = startAuthed ? CURRENT_ORG.ownerEmail : null;
  }

  loadScenario(scenario: FixtureScenarioName) {
    this.snapshot = buildFixtureScenario(scenario);
  }

  loadSnapshot(custom: WorkspaceSnapshot) {
    this.snapshot = clone(custom);
  }

  setAuthenticated(email: string | null) {
    this.authedEmail = email;
  }

  async getSession(): Promise<AuthSession> {
    return {
      authenticated: this.authedEmail !== null,
      mode: "dev-otp",
      email: this.authedEmail ?? undefined,
      org: clone(this.snapshot.org),
    };
  }

  async requestOtp(email: string): Promise<void> {
    const cleaned = email.trim().toLowerCase();
    if (!ALLOWLIST.includes(cleaned)) {
      throw new Error("Cloudflare Access 策略拒绝：该邮箱不在允许白名单内。");
    }
  }

  async verifyOtp(email: string, code: string): Promise<{ authenticated: boolean; email: string }> {
    const cleaned = email.trim().toLowerCase();
    if (!ALLOWLIST.includes(cleaned)) {
      throw new Error("邮箱不在白名单内。");
    }
    if (code.trim() !== DEMO_PIN) {
      throw new Error("验证码无效或已过期，演示环境请输入 482910。");
    }
    this.authedEmail = cleaned;
    return { authenticated: true, email: cleaned };
  }

  async logout(): Promise<{ logoutUrl?: string }> {
    this.authedEmail = null;
    return {};
  }

  async getWorkspace(): Promise<WorkspaceSnapshot> {
    const snap = clone(this.snapshot);
    snap.daemon.syncedAt = new Date().toISOString();
    return snap;
  }

  async setPaused(paused: boolean): Promise<boolean> {
    this.snapshot.daemon.paused = paused;
    this.snapshot.daemon.running = !paused;
    return paused;
  }

  async toggleGuiConfirm(taskId: number): Promise<boolean> {
    const task = this.snapshot.tasks.find((t) => t.id === taskId);
    if (!task) throw new Error("task not found");
    task.guiConfirmed = !task.guiConfirmed;
    return task.guiConfirmed;
  }

  async resolveUncertain(taskId: number, action: "rebind" | "stop"): Promise<void> {
    const task = this.snapshot.tasks.find((t) => t.id === taskId);
    if (!task) throw new Error("task not found");
    if (action === "rebind") {
      task.group = "running";
      task.session = `lody-sess-0${taskId}b`;
      task.subtitle = `已重新绑定 · ${task.session}`;
      task.revHistory = task.revHistory.map((r) => ({
        ...r,
        status: "running",
        summary: `已人工绑定 ${task.session}，继续执行中`,
        error: undefined,
      }));
    } else {
      task.group = "completed";
      task.session = "—";
      task.subtitle = "已由人工标记停止";
    }
  }

  async dispatchTask(input: DispatchInput): Promise<DevLoopTask> {
    const title = input.title.trim();
    if (!title) throw new Error("任务标题不能为空");
    const proj = this.snapshot.projects.find((p) => p.id === input.projectId) ?? this.snapshot.projects[0];
    const repo = proj.repos.find((r) => r.id === input.repoId) ?? proj.repos[0];
    const nextId = Math.max(40, ...this.snapshot.tasks.map((t) => t.id)) + 1;
    const created: DevLoopTask = {
      id: nextId,
      projectId: proj.id,
      repoId: repo.id,
      level: input.level,
      group: "queued",
      title,
      subtitle: "排队中 · 等待 1/1 槽位释放",
      session: "—",
      pr: "—",
      executionKey: `${repo.repoNumId}:${nextId}:intake`,
      deliveryGuid: `deliv-ui-00${nextId}`,
      revisions: 0,
      tokens: null,
      elapsed: "—",
      guiConfirmed: false,
      gate1Approved: false,
      revHistory: [],
    };
    this.snapshot.tasks.push(created);
    return clone(created);
  }

  async addRepo(projectId: string, fullName: string): Promise<RepoItem> {
    const cleaned = fullName.trim().replace(/^\/+|\/+$/g, "");
    if (!cleaned) throw new Error("仓库名不能为空");
    const shortName = cleaned.includes("/") ? cleaned.split("/").pop()! : cleaned;
    const full = cleaned.includes("/") ? cleaned : `${this.snapshot.org.slug}/${cleaned}`;
    const repo: RepoItem = {
      id: `repo-${Date.now()}`,
      name: shortName,
      fullName: full,
      repoNumId: 400 + Math.floor(Math.random() * 500),
      defaultBranch: "main",
    };
    const proj = this.snapshot.projects.find((p) => p.id === projectId);
    if (!proj) throw new Error("project not found");
    proj.repos.push(repo);
    return clone(repo);
  }

  async removeRepo(projectId: string, repoId: string): Promise<void> {
    const proj = this.snapshot.projects.find((p) => p.id === projectId);
    if (!proj) throw new Error("project not found");
    if (proj.repos.length <= 1) throw new Error("项目至少保留一个仓库");
    proj.repos = proj.repos.filter((r) => r.id !== repoId);
  }

  async createEnrollToken(label?: string): Promise<EnrollTokenResult> {
    const token = `dlv_enr_fixture_${Date.now().toString(36)}`;
    const server = "https://devloop-sync.example.workers.dev";
    const nameArg = label?.trim() ? ` --name "${label.trim()}"` : "";
    return {
      id: `enr_${Date.now()}`,
      token,
      expiresAt: new Date(Date.now() + 15 * 60 * 1000).toISOString(),
      server,
      command: `devloop enroll --server ${server} --token ${token}${nameArg}`,
    };
  }

  async checkEnrollStatus(id: string): Promise<EnrollTokenStatus> {
    return { id, used: false, expired: false };
  }

  async setDeviceLimit(deviceId: string, maxParallel: number): Promise<void> {
    const device = this.snapshot.devices?.find((d) => d.id === deviceId && d.status !== "revoked");
    if (!device) throw new Error("设备不存在或已吊销");
    device.desiredMaxParallel = maxParallel;
    if (device.status === "online") {
      this.snapshot.daemon.maxSlot += maxParallel - device.maxParallel;
      device.maxParallel = maxParallel;
    }
  }

  async revokeDevice(deviceId: string): Promise<void> {
    this.snapshot.devices = (this.snapshot.devices || []).map((d) =>
      d.id === deviceId ? { ...d, status: "revoked" } : d,
    );
  }
}
