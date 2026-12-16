import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Avatar } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Breadcrumb, type BreadcrumbItem } from "@/components/ui/breadcrumb";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader } from "@/components/ui/card";
import { DecisionInbox, type Decision } from "@/components/ui/decision-inbox";
import { Dialog } from "@/components/ui/dialog";
import { IconButton } from "@/components/ui/icon-button";
import { NumberTicker } from "@/components/ui/number-ticker";
import { SegmentedControl } from "@/components/ui/segmented-control";
import { Select } from "@/components/ui/select";
import { Separator } from "@/components/ui/separator";
import { TextField } from "@/components/ui/text-field";
import { ThinkingLoader } from "@/components/ui/thinking-loader";
import { ToolCallCard } from "@/components/ui/tool-call-card";
import { Tooltip } from "@/components/ui/tooltip";
import { AuthGate } from "@/components/AuthGate";
import {
  AlertIcon,
  DeviceIcon,
  FolderIcon,
  LayersIcon,
  LockIcon,
  MoonIcon,
  PauseIcon,
  PlayIcon,
  PlusIcon,
  PulseIcon,
  RefreshIcon,
  RepoIcon,
  SunIcon,
} from "@/components/Icons";
import {
  CURRENT_ORG,
  formatTokens,
  LEVEL_META,
  type DevLoopTask,
  type ProjectItem,
  type RepoItem,
  type TaskGroup,
  type TaskLevel,
} from "@/data/tasks";
import {
  FixtureDataSource,
  HttpDataSource,
  resolveInitialDataSource,
  type AuthSession,
  type DeviceItem,
  type DevLoopDataSource,
  type EnrollTokenResult,
  type FixtureScenarioName,
  type WorkspaceSnapshot,
} from "@/datasource";

type StatusView = "all" | "running" | "attention";
type LevelFilter = "ALL" | TaskLevel;

const GROUPS: { id: TaskGroup; label: string }[] = [
  { id: "running", label: "正在执行" },
  { id: "attention", label: "待人工处理" },
  { id: "completed", label: "已完成" },
  { id: "queued", label: "排队等待中" },
];

function taskKey(task: DevLoopTask) {
  return JSON.stringify([task.deviceId, task.repoId, task.id]);
}

function githubIssueUrl(task: DevLoopTask, repo?: RepoItem) {
  if (!repo || repo.id === "repo-default" || !Number.isSafeInteger(task.id) || task.id <= 0) return;
  // UI dispatch allocates a local number before a GitHub issue exists.
  if (/^(ui-dispatch-|deliv-(ui|pages|cloud)-)/.test(task.deliveryGuid)) return;
  const repoNumber = Number(task.executionKey.split(":")[0]);
  if (repoNumber && repo.repoNumId && repoNumber !== repo.repoNumId) return;
  if (!/^[a-zA-Z0-9-]+\/[a-zA-Z0-9_.-]+$/.test(repo.fullName) || /\/\.{1,2}$/.test(repo.fullName)) return;
  return `https://github.com/${repo.fullName}/issues/${task.id}`;
}

function TaskLinks({ task, repo }: { task: DevLoopTask; repo?: RepoItem }) {
  const { session, lodyWorkspaceId, lodyWorkspaceSlug } = task;
  const workspace = lodyWorkspaceId ? `?workspace=${encodeURIComponent(lodyWorkspaceId)}` : "";
  const lody = session && /^[a-zA-Z0-9_-]+$/.test(session) ? `lody://session/${session}${workspace}` : undefined;
  const web = lody && lodyWorkspaceSlug && /^[a-z0-9]+(?:-[a-z0-9]+)*$/.test(lodyWorkspaceSlug)
    ? `https://lody.ai/${lodyWorkspaceSlug}/sessions/${session}` : undefined;
  const github = githubIssueUrl(task, repo);
  const webLink = useRef<HTMLAnchorElement>(null);
  const pending = useRef<AbortController | null>(null);
  useEffect(() => () => pending.current?.abort(), [lody, web]);

  function scheduleFallback(event: React.MouseEvent<HTMLAnchorElement>) {
    if (!web || event.button !== 0 || event.metaKey || event.ctrlKey || event.altKey || event.shiftKey) return;
    pending.current?.abort();
    // External protocols have no success callback. Stop if the user leaves or interacts again.
    const controller = new AbortController();
    pending.current = controller;
    const cancel = () => controller.abort();
    const options = { signal: controller.signal };
    window.addEventListener("blur", cancel, options);
    window.addEventListener("pagehide", cancel, options);
    document.addEventListener("visibilitychange", cancel, options);
    document.addEventListener("pointerdown", cancel, options);
    document.addEventListener("keydown", cancel, options);
    const timer = window.setTimeout(() => {
      cancel();
      if (!document.hidden && webLink.current?.href === web) webLink.current.click();
    }, 1800);
    controller.signal.addEventListener("abort", () => window.clearTimeout(timer));
  }

  return (
    <div style={{ display: "flex", gap: 6, flexShrink: 0 }}>
      {lody ? (
        <a className="ui-button" data-variant="ghost" data-size="sm" href={lody} onClick={scheduleFallback} title="在 Lody 中打开会话">
          Lody ↗
        </a>
      ) : (
        <Button variant="ghost" size="sm" disabled title="尚未绑定 Lody 会话">Lody ↗</Button>
      )}
      {web && (
        <a ref={webLink} className="ui-button" data-variant="ghost" data-size="sm" href={web}
          referrerPolicy="no-referrer" title="在浏览器中打开 Lody 会话">
          网页版 ↗
        </a>
      )}
      {github ? (
        <a className="ui-button" data-variant="ghost" data-size="sm" href={github}
          target="_blank" rel="noopener noreferrer" title="在 GitHub 中打开 Issue">
          GitHub ↗
        </a>
      ) : (
        <Button variant="ghost" size="sm" disabled title="无法确定关联的 GitHub Issue">GitHub ↗</Button>
      )}
    </div>
  );
}

export function App() {
  const params = new URLSearchParams(window.location.search);
  const initView = params.get("view") || "";
  const initProject = params.get("project") || null;
  const initRepo = params.get("repo") || null;
  const initTask = Number(params.get("task")) || 0;
  const initTheme = params.get("theme") || "dark";
  const initDispatch = params.get("dispatch") === "1";
  const initReposModal = params.get("repos") === "1";

  const [dark, setDark] = useState(initTheme !== "light");
  const [dataSource, setDataSource] = useState<DevLoopDataSource>(() => resolveInitialDataSource());
  const dataSourceRef = useRef<DevLoopDataSource>(dataSource);
  dataSourceRef.current = dataSource;

  const [session, setSession] = useState<AuthSession | null>(null);
  const [workspace, setWorkspace] = useState<WorkspaceSnapshot | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<string | null>(null);

  const [statusView, setStatusView] = useState<StatusView>("all");
  const [selectedProjectId, setSelectedProjectId] = useState<string | null>(initProject);
  const [selectedRepoId, setSelectedRepoId] = useState<string | null>(initRepo);
  const [expandedProjects, setExpandedProjects] = useState<Record<string, boolean>>({});
  const [levelFilter, setLevelFilter] = useState<LevelFilter>("ALL");
  const [selection, setSelection] = useState({ id: initTask, key: "" });
  const selectedId = selection.id;
  const [sortByTokens, setSortByTokens] = useState(false);

  // Dispatch modal
  const [dispatchOpen, setDispatchOpen] = useState(initDispatch);
  const [newTitle, setNewTitle] = useState("");
  const [newLevel, setNewLevel] = useState<TaskLevel>("L2");
  const [newProjectId, setNewProjectId] = useState<string>(initProject || "");
  const [newRepoId, setNewRepoId] = useState<string>(initRepo || "");

  // Project Multi-Repo Manager modal
  const [repoModalOpen, setRepoModalOpen] = useState(initReposModal);
  const [manageProjectId, setManageProjectId] = useState<string>(initProject || "");
  const [newRepoSlug, setNewRepoSlug] = useState("");

  // Multi-Device filter & Add Device enrollment modal
  const [selectedDeviceId, setSelectedDeviceId] = useState<string | null>(null);
  const [deviceModalOpen, setDeviceModalOpen] = useState(false);
  const [enrollLabel, setEnrollLabel] = useState("");
  const [enrollResult, setEnrollResult] = useState<EnrollTokenResult | null>(null);
  const [enrollOnlineName, setEnrollOnlineName] = useState<string | null>(null);
  const [enrollLoading, setEnrollLoading] = useState(false);
  const [enrollError, setEnrollError] = useState("");
  const [copiedCmd, setCopiedCmd] = useState(false);

  useEffect(() => {
    const html = document.documentElement;
    html.classList.toggle("dark", dark);
    html.setAttribute("data-theme", dark ? "dark" : "light");
  }, [dark]);

  const loadAll = useCallback(async (ds: DevLoopDataSource) => {
    setLoading(true);
    setLoadError(null);
    try {
      const sess = await ds.getSession();
      setSession(sess);
      if (sess.authenticated) {
        const snap = await ds.getWorkspace();
        setWorkspace(snap);
        setExpandedProjects((prev) => {
          const next = { ...prev };
          for (const p of snap.projects) {
            if (!(p.id in next)) next[p.id] = true;
          }
          return next;
        });
      } else {
        setWorkspace(null);
      }
    } catch (err) {
      setSession(null);
      setWorkspace(null);
      setLoadError(err instanceof Error ? err.message : "数据源不可用");
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadAll(dataSource);
  }, [dataSource, loadAll]);

  const refreshWorkspace = useCallback(async () => {
    try {
      const snap = await dataSourceRef.current.getWorkspace();
      setWorkspace(snap);
      setLoadError(null);
    } catch (err) {
      setLoadError(err instanceof Error ? err.message : "同步失败");
    }
  }, []);

  // Expose runtime test & UI AI automation hook on window.__DEVLOOP_TEST__
  useEffect(() => {
    window.__DEVLOOP_TEST__ = {
      getState: () => ({
        dataSourceKind: dataSourceRef.current.kind,
        workspaceSource: workspace?.source ?? null,
        authenticated: session?.authenticated ?? false,
        authMode: session?.mode ?? null,
        email: session?.email ?? null,
        selectedProjectId,
        selectedRepoId,
        selectedTaskId: selectedId,
        taskCount: workspace?.tasks.length ?? 0,
        projectCount: workspace?.projects.length ?? 0,
      }),
      useSource: async (kind: "api" | "fixture", scenario: FixtureScenarioName = "default") => {
        const next: DevLoopDataSource =
          kind === "fixture" ? new FixtureDataSource(scenario, true) : new HttpDataSource("");
        setDataSource(next);
        await loadAll(next);
      },
      loadScenario: async (scenario: FixtureScenarioName) => {
        const next = new FixtureDataSource(scenario, true);
        setDataSource(next);
        await loadAll(next);
      },
      loadSnapshot: async (snap: unknown) => {
        const next = new FixtureDataSource("default", true);
        next.loadSnapshot(snap as WorkspaceSnapshot);
        setDataSource(next);
        await loadAll(next);
      },
      setDataSource: async (ds: DevLoopDataSource) => {
        setDataSource(ds);
        await loadAll(ds);
      },
      refresh: refreshWorkspace,
    };
  }, [workspace, session, selectedProjectId, selectedRepoId, selectedId, loadAll, refreshWorkspace]);

  const projects: ProjectItem[] = workspace?.projects ?? [];
  const tasks: DevLoopTask[] = workspace?.tasks ?? [];
  const devices: DeviceItem[] = workspace?.devices ?? [];
  const org = workspace?.org ?? session?.org ?? CURRENT_ORG;
  const paused = workspace?.daemon.paused ?? false;

  // Live workspace refresh when connected to cloud API/D1 and tab is visible
  useEffect(() => {
    if (!session?.authenticated || dataSource.kind !== "api") return;
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") {
        void refreshWorkspace();
      }
    }, 8000);
    return () => window.clearInterval(timer);
  }, [session?.authenticated, dataSource.kind, refreshWorkspace]);

  // Poll enrollment status until the newly enrolled machine comes online
  useEffect(() => {
    if (!deviceModalOpen || !enrollResult || enrollOnlineName || !dataSource.checkEnrollStatus) {
      return;
    }
    const check = async () => {
      try {
        const st = await dataSource.checkEnrollStatus!(enrollResult.id);
        if (st.used) {
          setEnrollOnlineName(st.deviceName || st.deviceId || "新设备");
          await refreshWorkspace();
        }
      } catch {
        // ignore transient poll error
      }
    };
    const timer = window.setInterval(() => void check(), 2500);
    return () => window.clearInterval(timer);
  }, [deviceModalOpen, enrollResult, enrollOnlineName, dataSource, refreshWorkspace]);

  const handleCreateEnrollToken = async () => {
    if (!dataSource.createEnrollToken) {
      setEnrollError("当前数据源不支持云端设备注册");
      return;
    }
    setEnrollLoading(true);
    setEnrollError("");
    setEnrollOnlineName(null);
    setCopiedCmd(false);
    try {
      const res = await dataSource.createEnrollToken(enrollLabel.trim());
      setEnrollResult(res);
    } catch (err) {
      setEnrollError(err instanceof Error ? err.message : "生成上线命令失败");
    } finally {
      setEnrollLoading(false);
    }
  };

  const handleCopyCommand = async () => {
    if (!enrollResult) return;
    try {
      await navigator.clipboard.writeText(enrollResult.command);
      setCopiedCmd(true);
      setTimeout(() => setCopiedCmd(false), 2000);
    } catch {
      setCopiedCmd(false);
    }
  };

  const handleRevokeDevice = async (deviceId: string) => {
    if (!dataSource.revokeDevice) return;
    await dataSource.revokeDevice(deviceId);
    if (selectedDeviceId === deviceId) setSelectedDeviceId(null);
    await refreshWorkspace();
  };

  const findProject = useCallback(
    (id: string): ProjectItem | undefined => projects.find((p) => p.id === id) ?? projects[0],
    [projects],
  );
  const findRepo = useCallback(
    (id: string): RepoItem | undefined => {
      for (const p of projects) {
        const r = p.repos.find((x) => x.id === id);
        if (r) return r;
      }
      return undefined;
    },
    [projects],
  );

  const openDispatchDialog = useCallback(() => {
    const proj = findProject(selectedProjectId || projects[0]?.id || "");
    if (!proj) return;
    const repo =
      selectedRepoId && proj.repos.some((r) => r.id === selectedRepoId)
        ? selectedRepoId
        : proj.repos[0]?.id || "";
    setNewProjectId(proj.id);
    setNewRepoId(repo);
    setDispatchOpen(true);
  }, [findProject, projects, selectedProjectId, selectedRepoId]);

  const openRepoManager = (projId?: string) => {
    const proj = findProject(projId || selectedProjectId || projects[0]?.id || "");
    if (!proj) return;
    setManageProjectId(proj.id);
    setNewRepoSlug("");
    setRepoModalOpen(true);
  };

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!session?.authenticated) return;
      const tag = (e.target as HTMLElement)?.tagName;
      if (tag === "INPUT" || tag === "TEXTAREA") return;
      if (e.key.toLowerCase() === "c") {
        e.preventDefault();
        openDispatchDialog();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [session?.authenticated, openDispatchDialog]);

  const scopedTasks = useMemo(() => {
    return tasks.filter((t) => {
      if (selectedProjectId && t.projectId !== selectedProjectId) return false;
      if (selectedRepoId && t.repoId !== selectedRepoId) return false;
      if (selectedDeviceId && t.deviceId !== selectedDeviceId) return false;
      return true;
    });
  }, [tasks, selectedProjectId, selectedRepoId, selectedDeviceId]);

  const visibleTasks = useMemo(() => {
    return scopedTasks.filter((t) => {
      if (statusView === "running" && t.group !== "running") return false;
      if (statusView === "attention" && t.group !== "attention") return false;
      if (levelFilter !== "ALL" && t.level !== levelFilter) return false;
      return true;
    });
  }, [scopedTasks, statusView, levelFilter]);

  const totalTokens = useMemo(
    () => scopedTasks.reduce((sum, t) => sum + (t.tokens ?? 0), 0),
    [scopedTasks],
  );
  const totalRevisions = useMemo(
    () => scopedTasks.reduce((sum, t) => sum + t.revisions, 0),
    [scopedTasks],
  );
  const maxTaskTokens = useMemo(
    () => Math.max(...scopedTasks.map((t) => t.tokens ?? 0), 1),
    [scopedTasks],
  );
  const scopeRunningCount = scopedTasks.filter((t) => t.group === "running").length;
  const orgRunningCount = tasks.filter((t) => t.group === "running").length;
  const orgAttentionCount = tasks.filter((t) => t.group === "attention").length;

  const matchesSelection = (t: DevLoopTask) => selection.key ? taskKey(t) === selection.key : t.id === selectedId;
  const selectedTask: DevLoopTask | undefined =
    visibleTasks.find(matchesSelection) ??
    scopedTasks.find(matchesSelection) ??
    visibleTasks[0] ??
    tasks[0];

  const activeProject = selectedProjectId ? findProject(selectedProjectId) : undefined;
  const activeRepo = selectedRepoId ? findRepo(selectedRepoId) : undefined;

  const breadcrumbItems: BreadcrumbItem[] = useMemo(() => {
    const items: BreadcrumbItem[] = [
      {
        label: org.name,
        onClick: () => {
          setSelectedProjectId(null);
          setSelectedRepoId(null);
          setStatusView("all");
        },
      },
    ];
    if (activeProject) {
      items.push({
        label: activeProject.name,
        onClick: () => setSelectedRepoId(null),
      });
    } else if (statusView === "running") {
      items.push({ label: "执行中" });
    } else if (statusView === "attention") {
      items.push({ label: "待处理" });
    } else {
      items.push({ label: "全部项目" });
    }
    if (activeRepo) {
      items.push({ label: activeRepo.name });
    } else if (activeProject) {
      items.push({ label: `全部仓库 (${activeProject.repos.length})` });
    }
    return items;
  }, [org.name, activeProject, activeRepo, statusView]);

  // Actions wired through active DataSource
  const handleTogglePause = async () => {
    await dataSource.setPaused(!paused);
    await refreshWorkspace();
  };

  const handleToggleGui = async (taskId: number) => {
    await dataSource.toggleGuiConfirm(taskId);
    await refreshWorkspace();
  };

  const handleResolveUncertain = async (taskId: number, action: "primary" | "secondary") => {
    await dataSource.resolveUncertain(taskId, action === "primary" ? "rebind" : "stop");
    await refreshWorkspace();
  };

  const handleDispatch = async () => {
    if (!newTitle.trim()) return;
    const created = await dataSource.dispatchTask({
      projectId: newProjectId || projects[0]?.id || "",
      repoId: newRepoId || projects[0]?.repos[0]?.id || "",
      title: newTitle.trim(),
      level: newLevel,
    });
    setSelection({ id: created.id, key: taskKey(created) });
    setNewTitle("");
    setDispatchOpen(false);
    await refreshWorkspace();
  };

  const handleAddRepo = async () => {
    if (!newRepoSlug.trim() || !manageProjectId) return;
    await dataSource.addRepo(manageProjectId, newRepoSlug.trim());
    setNewRepoSlug("");
    await refreshWorkspace();
  };

  const handleRemoveRepo = async (projId: string, repoId: string) => {
    await dataSource.removeRepo(projId, repoId);
    if (selectedRepoId === repoId) setSelectedRepoId(null);
    await refreshWorkspace();
  };

  const handleLogout = async () => {
    const res = await dataSource.logout();
    if (res.logoutUrl) {
      window.location.assign(res.logoutUrl);
      return;
    }
    await loadAll(dataSource);
  };

  // Error screen when Live API is unreachable (with instant 1-click fallback to Fixture mode)
  if (!loading && loadError && !session) {
    return (
      <div className="dl-auth-wrap" data-testid="datasource-error">
        <div className="dl-auth-box">
          <Card>
            <CardHeader
              title="无法连接后端数据源"
              description={loadError}
              action={<Badge tone="danger">API 离线</Badge>}
            />
            <CardContent>
              <div style={{ display: "flex", gap: 8 }}>
                <Button variant="secondary" size="sm" onClick={() => void loadAll(dataSource)}>
                  重试连接
                </Button>
                <Button
                  variant="primary"
                  size="sm"
                  data-testid="fallback-fixture-btn"
                  onClick={() => setDataSource(new FixtureDataSource("default", true))}
                >
                  切换合成测试数据源
                </Button>
              </div>
            </CardContent>
          </Card>
        </div>
      </div>
    );
  }

  if (loading && !session && !loadError) {
    return (
      <div className="dl-auth-wrap" data-testid="loading-screen">
        <ThinkingLoader phases={["正在连接 DevLoop 数据源…"]} />
      </div>
    );
  }

  if (!session?.authenticated) {
    return (
      <AuthGate
        dataSource={dataSource}
        authMode={session?.mode ?? "cf-access"}
        orgName={org.name}
        initialStep={initView === "otp" ? "otp" : "email"}
        statusReason={session?.reason}
        statusMessage={session?.message}
        dark={dark}
        onToggleTheme={() => setDark((d) => !d)}
        onSwitchToFixture={() => setDataSource(new FixtureDataSource("default", true))}
        onAuthenticated={() => void loadAll(dataSource)}
      />
    );
  }

  const selectedTaskProject = selectedTask ? findProject(selectedTask.projectId) : undefined;
  const selectedTaskRepo = selectedTask ? findRepo(selectedTask.repoId) : undefined;
  const dispatchProjectObj = findProject(newProjectId || projects[0]?.id || "");
  const managedProjectObj = findProject(manageProjectId || projects[0]?.id || "");
  const syncedLabel = workspace?.daemon.syncedAt
    ? new Date(workspace.daemon.syncedAt).toLocaleTimeString("zh-CN", { hour12: false })
    : "—";

  const attentionDecisions: Decision[] =
    selectedTask && selectedTask.group === "attention"
      ? [
          {
            id: `hold-${selectedTask.id}`,
            title: "启动结果未知（退出码 3）",
            detail: `仓库 ${selectedTaskRepo?.fullName ?? ""} 已持久化启动意图但未收到会话 ID。请先核对 Lody 目录，避免重复开启会话。`,
            primary: "绑定已有会话",
            secondary: "标记为已停止",
          },
        ]
      : [];

  const renderTaskRow = (t: DevLoopTask) => {
    const lvl = LEVEL_META[t.level] ?? LEVEL_META.L2;
    const repo = findRepo(t.repoId);
    const pct = t.tokens ? Math.max(8, Math.round((t.tokens / maxTaskTokens) * 100)) : 0;
    const isHighRev = t.revisions >= 4;

    return (
      <div
        key={taskKey(t)}
        data-testid={`task-row-${t.id}`}
        className={`dl-row ${t === selectedTask ? "is-selected" : ""}`}
        onClick={() => setSelection({ id: t.id, key: taskKey(t) })}
      >
        <div
          className="mono"
          style={{ display: "flex", flexDirection: "column", minWidth: 0, lineHeight: 1.25 }}
        >
          <span
            style={{
              fontSize: 11.5,
              color: "var(--ink-2)",
              whiteSpace: "nowrap",
              overflow: "hidden",
              textOverflow: "ellipsis",
            }}
          >
            {repo?.name ?? "repo"}
          </span>
          <span style={{ fontSize: 11, color: "var(--ink-3)" }}>#{t.id}</span>
        </div>

        <span>
          <Badge tone={lvl.tone} size="sm" data-testid={`task-level-${t.id}`}>
            {lvl.label}
          </Badge>
        </span>

        <div className="dl-row-title-wrap">
          <span className="dl-row-title">{t.title}</span>
          <span className="dl-row-sub">{t.subtitle}</span>
        </div>

        <div
          className="mono"
          data-testid={`task-revs-${t.id}`}
          style={{
            textAlign: "right",
            fontSize: 12,
            color: isHighRev ? "var(--amber)" : "var(--ink-2)",
          }}
        >
          {t.revisions > 0 ? `${t.revisions} 轮` : "—"}
        </div>

        <div className="dl-tok-cell mono" data-testid={`task-tokens-${t.id}`}>
          <span style={{ fontSize: 12, color: t.tokens === null ? "var(--ink-3)" : "var(--ink)", lineHeight: 1 }}>
            {t.tokens === null ? "—" : formatTokens(t.tokens)}
          </span>
          <div className="dl-tok-bar">
            <div
              className="dl-tok-fill"
              style={{
                width: `${pct}%`,
                background: isHighRev
                  ? "var(--amber)"
                  : t.group === "completed"
                    ? "var(--green)"
                    : "var(--accent)",
              }}
            />
          </div>
        </div>

        <div style={{ display: "flex", justifyContent: "flex-end" }}>
          {t.group === "running" && (
            <Badge tone="info" size="sm" live>
              执行中 · {t.elapsed}
            </Badge>
          )}
          {t.group === "attention" && (
            <Badge tone="warning" size="sm" dot>
              挂起待查
            </Badge>
          )}
          {t.group === "completed" && (
            <Badge tone="success" size="sm" dot>
              已完成
            </Badge>
          )}
          {t.group === "queued" && (
            <Badge tone="neutral" size="sm">
              排队中
            </Badge>
          )}
        </div>
      </div>
    );
  };

  return (
    <div className="dl-shell" data-testid="workspace-shell" data-source={workspace?.source ?? dataSource.kind}>
      {/* 左侧导航 */}
      <aside className="dl-sidebar" data-testid="sidebar">
        <div style={{ overflowY: "auto", minHeight: 0 }}>
          <div className="dl-ws-head">
            <div className="dl-ws-brand" data-testid="sidebar-org">
              <Avatar name={org.name} kind="agent" shape="square" size={24} />
              <span className="dl-ws-name">{org.name}</span>
            </div>
            <div style={{ display: "flex", alignItems: "center", gap: 2, flexShrink: 0 }}>
              <Tooltip content={dark ? "切换浅色模式" : "切换深色模式"} side="bottom">
                <IconButton
                  icon={dark ? <SunIcon /> : <MoonIcon />}
                  label={dark ? "切换浅色模式" : "切换深色模式"}
                  size="sm"
                  data-testid="btn-theme"
                  onClick={() => setDark((d) => !d)}
                />
              </Tooltip>
              <Tooltip content="派发新任务" shortcut="C" side="bottom">
                <IconButton
                  icon={<PlusIcon />}
                  label="派发新任务"
                  variant="secondary"
                  size="sm"
                  data-testid="btn-dispatch"
                  onClick={openDispatchDialog}
                />
              </Tooltip>
            </div>
          </div>

          <div style={{ display: "flex", flexDirection: "column", gap: 1, marginTop: 4 }}>
            <button
              type="button"
              data-testid="nav-all"
              className={`dl-nav-item ${!selectedProjectId && statusView === "all" ? "is-active" : ""}`}
              onClick={() => {
                setSelectedProjectId(null);
                setSelectedRepoId(null);
                setStatusView("all");
              }}
            >
              <span className="dl-nav-left">
                <LayersIcon />
                <span>全部</span>
              </span>
              <Badge tone="neutral" size="sm" count={tasks.length} />
            </button>
            <button
              type="button"
              data-testid="nav-running"
              className={`dl-nav-item ${!selectedProjectId && statusView === "running" ? "is-active" : ""}`}
              onClick={() => {
                setSelectedProjectId(null);
                setSelectedRepoId(null);
                setStatusView("running");
              }}
            >
              <span className="dl-nav-left">
                <PulseIcon />
                <span>执行中</span>
              </span>
              <Badge tone={orgRunningCount > 0 ? "info" : "neutral"} size="sm" count={orgRunningCount} />
            </button>
            <button
              type="button"
              data-testid="nav-attention"
              className={`dl-nav-item ${!selectedProjectId && statusView === "attention" ? "is-active" : ""}`}
              onClick={() => {
                setSelectedProjectId(null);
                setSelectedRepoId(null);
                setStatusView("attention");
              }}
            >
              <span className="dl-nav-left">
                <AlertIcon />
                <span>待处理</span>
              </span>
              <Badge tone={orgAttentionCount > 0 ? "warning" : "neutral"} size="sm" count={orgAttentionCount} />
            </button>
          </div>

          <div className="dl-nav-label" style={{ marginTop: 6 }}>
            <span>项目</span>
            <Tooltip content="管理项目关联仓库" side="right">
              <IconButton
                icon={<PlusIcon />}
                label="管理项目关联仓库"
                size="sm"
                data-testid="btn-manage-repos"
                onClick={() => openRepoManager()}
              />
            </Tooltip>
          </div>

          {projects.map((proj) => {
            const isOpen = expandedProjects[proj.id] ?? true;
            const projTasks = tasks.filter((t) => t.projectId === proj.id);
            const projRunning = projTasks.some((t) => t.group === "running");
            const isProjSelected = selectedProjectId === proj.id && !selectedRepoId;

            return (
              <div key={proj.id} className="dl-proj-group">
                <button
                  type="button"
                  data-testid={`project-row-${proj.id}`}
                  className={`dl-proj-row ${isProjSelected ? "is-active" : ""}`}
                  onClick={() => {
                    setSelectedProjectId(proj.id);
                    setSelectedRepoId(null);
                    setStatusView("all");
                    setExpandedProjects((prev) => ({ ...prev, [proj.id]: true }));
                  }}
                >
                  <span className="dl-proj-left">
                    <span
                      className={`dl-caret ${isOpen ? "is-open" : ""}`}
                      onClick={(e) => {
                        e.stopPropagation();
                        setExpandedProjects((prev) => ({ ...prev, [proj.id]: !prev[proj.id] }));
                      }}
                    >
                      ▸
                    </span>
                    <FolderIcon />
                    <span style={{ whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" }}>
                      {proj.name}
                    </span>
                  </span>
                  <Badge tone={projRunning ? "info" : "neutral"} size="sm" count={projTasks.length} />
                </button>

                {isOpen && (
                  <div className="dl-repo-branch">
                    {proj.repos.map((repo) => {
                      const repoTasks = tasks.filter((t) => t.repoId === repo.id);
                      const hasRun = repoTasks.some((t) => t.group === "running");
                      const hasWarn = repoTasks.some((t) => t.group === "attention");
                      const isRepoActive = selectedRepoId === repo.id;
                      return (
                        <button
                          key={repo.id}
                          type="button"
                          data-testid={`repo-row-${repo.id}`}
                          className={`dl-repo-item ${isRepoActive ? "is-active" : ""}`}
                          onClick={() => {
                            setSelectedProjectId(proj.id);
                            setSelectedRepoId(repo.id);
                            setStatusView("all");
                          }}
                        >
                          <span style={{ display: "flex", alignItems: "center", gap: 6, minWidth: 0 }}>
                            <RepoIcon />
                            <span style={{ whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" }}>
                              {repo.name}
                            </span>
                          </span>
                          <span style={{ display: "inline-flex", alignItems: "center", gap: 6, flexShrink: 0 }}>
                            {(hasRun || hasWarn) && (
                              <span className={`dl-repo-dot ${hasRun ? "is-run" : "is-warn"}`} />
                            )}
                            <span style={{ fontSize: 11, color: "var(--ink-3)" }}>{repoTasks.length}</span>
                          </span>
                        </button>
                      );
                    })}
                  </div>
                )}
              </div>
            );
          })}

          <div className="dl-nav-label" style={{ marginTop: 10 }}>
            <span>设备</span>
            <Tooltip content="添加或管理同步设备" side="right">
              <IconButton
                icon={<PlusIcon />}
                label="添加设备"
                size="sm"
                data-testid="btn-add-device"
                onClick={() => {
                  setEnrollError("");
                  setEnrollOnlineName(null);
                  setDeviceModalOpen(true);
                }}
              />
            </Tooltip>
          </div>

          <div style={{ display: "flex", flexDirection: "column", gap: 1 }}>
            {devices.length === 0 ? (
              <button
                type="button"
                className="dl-repo-item"
                data-testid="btn-empty-add-device"
                onClick={() => setDeviceModalOpen(true)}
              >
                <span style={{ display: "flex", alignItems: "center", gap: 6, color: "var(--ink-3)" }}>
                  <DeviceIcon />
                  <span>点击添加第一台设备</span>
                </span>
              </button>
            ) : (
              devices
                .filter((d) => d.status !== "revoked")
                .map((dev) => {
                  const isActive = selectedDeviceId === dev.id;
                  const isOnline = dev.status === "online";
                  return (
                    <button
                      key={dev.id}
                      type="button"
                      data-testid={`device-row-${dev.id}`}
                      className={`dl-repo-item ${isActive ? "is-active" : ""}`}
                      onClick={() => setSelectedDeviceId((prev) => (prev === dev.id ? null : dev.id))}
                    >
                      <span style={{ display: "flex", alignItems: "center", gap: 6, minWidth: 0 }}>
                        <span
                          className={`dl-hb-dot ${isOnline ? "" : "is-paused"}`}
                          style={{ width: 6, height: 6, flexShrink: 0 }}
                        />
                        <span style={{ whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" }}>
                          {dev.name}
                        </span>
                      </span>
                      <span className="mono" style={{ fontSize: 11, color: "var(--ink-3)", flexShrink: 0 }}>
                        {dev.taskCount}
                      </span>
                    </button>
                  );
                })
            )}
          </div>
        </div>

        <div className="dl-sidebar-foot">
          <Separator />
          <div className="dl-foot-row">
            <Tooltip
              content={`数据源：${workspace?.source ?? dataSource.kind} · ${paused ? "已暂停" : "运行中"} · 空闲 0 token`}
              side="top"
            >
              <span
                data-testid="source-badge"
                style={{ display: "inline-flex", alignItems: "center", gap: 7, cursor: "default" }}
              >
                <span className={`dl-hb-dot ${paused ? "is-paused" : ""}`} />
                <span className="mono" style={{ fontSize: 11.5, color: "var(--ink-2)" }}>
                  {workspace?.daemon.activeSlot ?? 0}/{workspace?.daemon.maxSlot ?? 1} · {workspace?.source ?? dataSource.kind}
                </span>
              </span>
            </Tooltip>
            <div style={{ display: "flex", alignItems: "center", gap: 2 }}>
              <Tooltip content="刷新数据源" side="top">
                <IconButton
                  icon={<RefreshIcon />}
                  label="刷新数据源"
                  size="sm"
                  data-testid="btn-sync"
                  onClick={() => void refreshWorkspace()}
                />
              </Tooltip>
              <Tooltip content={paused ? "恢复调度" : "暂停调度"} side="top">
                <IconButton
                  icon={paused ? <PlayIcon /> : <PauseIcon />}
                  label={paused ? "恢复调度" : "暂停调度"}
                  size="sm"
                  pressed={paused}
                  data-testid="btn-pause"
                  onClick={() => void handleTogglePause()}
                />
              </Tooltip>
            </div>
          </div>

          <div className="dl-foot-row">
            <Tooltip content={`已认证身份 · ${session.email ?? org.ownerEmail}`} side="top">
              <div style={{ display: "flex", alignItems: "center", gap: 8, minWidth: 0 }}>
                <Avatar name={session.email ?? org.ownerEmail} size={24} status="online" />
                <span
                  data-testid="sidebar-email"
                  style={{
                    fontSize: 12,
                    color: "var(--ink-2)",
                    whiteSpace: "nowrap",
                    overflow: "hidden",
                    textOverflow: "ellipsis",
                  }}
                >
                  {session.email ?? org.ownerEmail}
                </span>
              </div>
            </Tooltip>
            <Tooltip content="锁定并退出" side="top">
              <IconButton
                icon={<LockIcon />}
                label="锁定并退出"
                size="sm"
                data-testid="btn-lock"
                onClick={() => void handleLogout()}
              />
            </Tooltip>
          </div>
        </div>
      </aside>

      {/* 中栏 */}
      <main className="dl-main">
        <header className="dl-topbar">
          <div style={{ display: "flex", alignItems: "center", gap: 12, minWidth: 0 }}>
            <Breadcrumb items={breadcrumbItems} />
            <span className="mono" style={{ fontSize: 11, color: "var(--ink-3)", whiteSpace: "nowrap" }}>
              {syncedLabel}
            </span>
          </div>
          <div style={{ display: "flex", alignItems: "center", gap: 8, flexShrink: 0 }}>
            {activeProject && (
              <Button
                variant="ghost"
                size="sm"
                icon={<PlusIcon />}
                data-testid="topbar-manage-repos"
                onClick={() => openRepoManager(activeProject.id)}
              >
                关联仓库
              </Button>
            )}
            <Button
              variant="secondary"
              size="sm"
              data-testid="btn-sort"
              onClick={() => setSortByTokens((s) => !s)}
            >
              {sortByTokens ? "排序：Token ↓" : "排序：状态"}
            </Button>
          </div>
        </header>

        <div className="dl-filter-bar">
          {activeProject ? (
            <SegmentedControl<string>
              size="sm"
              value={selectedRepoId ?? "ALL_REPOS"}
              onChange={(val) => setSelectedRepoId(val === "ALL_REPOS" ? null : val)}
              options={[
                { value: "ALL_REPOS", label: "全部仓库", count: activeProject.repos.length },
                ...activeProject.repos.map((r) => ({
                  value: r.id,
                  label: r.name,
                  count: tasks.filter((t) => t.repoId === r.id).length,
                })),
              ]}
            />
          ) : (
            <SegmentedControl<string>
              size="sm"
              value={selectedProjectId ?? "ALL_PROJECTS"}
              onChange={(val) => {
                setSelectedProjectId(val === "ALL_PROJECTS" ? null : val);
                setSelectedRepoId(null);
              }}
              options={[
                { value: "ALL_PROJECTS", label: "全部项目", count: projects.length },
                ...projects.map((p) => ({
                  value: p.id,
                  label: p.name,
                  count: tasks.filter((t) => t.projectId === p.id).length,
                })),
              ]}
            />
          )}

          <SegmentedControl<LevelFilter>
            size="sm"
            value={levelFilter}
            onChange={setLevelFilter}
            options={[
              { value: "ALL", label: "全评级" },
              { value: "L3", label: "L3" },
              { value: "L2", label: "L2" },
              { value: "L1", label: "L1" },
            ]}
          />
        </div>

        <section className="dl-summary-strip" aria-label="当前范围执行与 Token 用量">
          <div className="dl-summary-row">
            <div className="dl-summary-metrics">
              <span className="dl-metric" data-testid="summary-running">
                <span>正在执行</span>
                <strong className="mono">{scopeRunningCount} 个</strong>
              </span>
              <span className="dl-metric" data-testid="summary-tokens">
                <span>Token 消耗</span>
                <strong className="mono">
                  <NumberTicker value={Math.round(totalTokens / 1000)} />k
                </strong>
                <Badge tone="success" size="sm">
                  空闲 0
                </Badge>
              </span>
              <span className="dl-metric" data-testid="summary-revisions">
                <span>累计 Revision</span>
                <strong className="mono">
                  <NumberTicker value={totalRevisions} /> 轮
                </strong>
              </span>
            </div>
            <span className="mono" style={{ fontSize: 11, color: "var(--ink-3)" }}>
              L3:{scopedTasks.filter((t) => t.level === "L3").length} · L2:
              {scopedTasks.filter((t) => t.level === "L2").length} · L1:
              {scopedTasks.filter((t) => t.level === "L1").length}
            </span>
          </div>

          <div className="dl-tok-stack">
            {scopedTasks
              .filter((t) => t.tokens)
              .map((t) => (
                <div
                  key={taskKey(t)}
                  style={{
                    width: `${((t.tokens! / Math.max(totalTokens, 1)) * 100).toFixed(1)}%`,
                    background:
                      t.revisions >= 4
                        ? "var(--amber)"
                        : t.group === "completed"
                          ? "var(--green)"
                          : "var(--accent)",
                  }}
                />
              ))}
          </div>
        </section>

        <div className="dl-col-head">
          <span>仓库 / ID</span>
          <span>评级</span>
          <span>任务</span>
          <span style={{ textAlign: "right" }}>Revision</span>
          <span style={{ textAlign: "right" }}>Token</span>
          <span style={{ textAlign: "right" }}>状态</span>
        </div>

        <div className="dl-list" data-testid="task-list">
          {visibleTasks.length === 0 ? (
            <div
              data-testid="empty-task-list"
              style={{ padding: "48px 20px", textAlign: "center", color: "var(--ink-3)", fontSize: 12.5 }}
            >
              当前范围内暂无任务（空闲 0 token）。
            </div>
          ) : sortByTokens ? (
            [...visibleTasks]
              .sort((a, b) => (b.tokens ?? -1) - (a.tokens ?? -1))
              .map(renderTaskRow)
          ) : (
            GROUPS.map((g) => {
              const items = visibleTasks.filter((t) => t.group === g.id);
              if (!items.length) return null;
              const hasTokens = items.some((t) => t.tokens !== null);
              const gTok = items.reduce((s, t) => s + (t.tokens ?? 0), 0);
              const groupTitle =
                g.id === "running"
                  ? `${g.label} · ${workspace?.daemon.activeSlot ?? items.length} / ${workspace?.daemon.maxSlot ?? 4} 槽位`
                  : g.label;
              return (
                <div key={g.id}>
                  <div className="dl-group-head">
                    <span>
                      {groupTitle}{" "}
                      <span className="mono" style={{ color: "var(--ink-3)", marginLeft: 4 }}>
                        {items.length}
                      </span>
                    </span>
                    <span className="mono" style={{ fontSize: 11, color: "var(--ink-3)" }}>
                      {hasTokens ? `${formatTokens(gTok)} tokens` : "tokens 未上报"}
                    </span>
                  </div>
                  {items.map(renderTaskRow)}
                </div>
              );
            })
          )}
        </div>
      </main>

      {/* 右侧详情抽屉 */}
      <aside className="dl-drawer" data-testid="task-drawer">
        {selectedTask ? (
          <>
            <div className="dl-drawer-top">
              <div style={{ display: "flex", alignItems: "center", gap: 8, minWidth: 0 }}>
                <span className="mono" style={{ color: "var(--ink-2)", fontSize: 12, whiteSpace: "nowrap" }}>
                  {selectedTaskRepo?.name ?? "repo"} #{selectedTask.id}
                </span>
                <Badge tone={(LEVEL_META[selectedTask.level] ?? LEVEL_META.L2).tone} size="sm">
                  {selectedTask.level}
                </Badge>
              </div>
              <TaskLinks task={selectedTask} repo={selectedTaskRepo} />
            </div>

            <div className="dl-drawer-body">
              <div>
                <h2 style={{ fontSize: 16, fontWeight: 600, lineHeight: 1.4 }} data-testid="drawer-task-title">
                  {selectedTask.title}
                </h2>
                <p style={{ fontSize: 12, color: "var(--ink-2)", marginTop: 5 }}>
                  {(LEVEL_META[selectedTask.level] ?? LEVEL_META.L2).rule}
                </p>
              </div>

              {selectedTask.group === "running" && (
                <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 10 }}>
                  <ThinkingLoader
                    size="sm"
                    phases={[
                      `Rev ${Math.max(selectedTask.revisions, 1)} 正在执行…`,
                      "等待仓库状态检查…",
                    ]}
                  />
                  <Button
                    variant={selectedTask.guiConfirmed ? "secondary" : "primary"}
                    size="sm"
                    style={{ flexShrink: 0 }}
                    data-testid="btn-confirm-gui"
                    onClick={() => void handleToggleGui(selectedTask.id)}
                  >
                    {selectedTask.guiConfirmed ? "✓ GUI 已确认" : "确认 GUI 可见"}
                  </Button>
                </div>
              )}

              {attentionDecisions.length > 0 && (
                <div data-testid="decision-inbox">
                  <DecisionInbox
                    decisions={attentionDecisions}
                    onDecide={(_, ans) => void handleResolveUncertain(selectedTask.id, ans)}
                  />
                </div>
              )}

              <div className="dl-kv-grid">
                <div className="dl-kv-box">
                  <div className="dl-kv-label">任务评级</div>
                  <div className="dl-kv-val mono" data-testid="drawer-level">
                    {selectedTask.level}
                  </div>
                </div>
                <div className="dl-kv-box">
                  <div className="dl-kv-label">已执行 Revision</div>
                  <div className="dl-kv-val mono" data-testid="drawer-revisions">
                    {selectedTask.revisions} 轮
                  </div>
                </div>
                <div className="dl-kv-box">
                  <div className="dl-kv-label">Token 消耗</div>
                  <div className="dl-kv-val mono" data-testid="drawer-tokens">
                    {selectedTask.tokens === null ? "unknown" : formatTokens(selectedTask.tokens)}
                  </div>
                </div>
              </div>

              <div style={{ display: "flex", flexDirection: "column", gap: 8 }}>
                <div style={{ display: "flex", justifyContent: "space-between", fontSize: 11.5, color: "var(--ink-3)" }}>
                  <span>Revision 执行明细（点击展开）</span>
                  <span className="mono">累计耗时 {selectedTask.elapsed}</span>
                </div>

                {selectedTask.revHistory.length > 0 ? (
                  selectedTask.revHistory.map((r) => (
                    <div key={r.rev} data-testid={`revision-card-${r.rev}`}>
                      <ToolCallCard
                        name={r.name}
                        summary={r.summary}
                        status={r.status}
                        duration={r.status === "running" ? undefined : r.durationMs}
                        startedAt={r.status === "running" ? Date.now() - 180000 : undefined}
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

              <Card>
                <CardHeader title="归属与执行上下文" titleAs="h4" />
                <CardContent>
                  <div className="dl-prop-list">
                    <div className="dl-prop-row">
                      <span>所属组织</span>
                      <span>{org.name}</span>
                    </div>
                    <div className="dl-prop-row">
                      <span>所属项目</span>
                      <span>{selectedTaskProject?.name ?? "—"}</span>
                    </div>
                    <div className="dl-prop-row">
                      <span>代码仓库</span>
                      <span className="mono">{selectedTaskRepo?.fullName ?? "—"}</span>
                    </div>
                    <div className="dl-prop-row">
                      <span>Execution Key</span>
                      <span className="mono">{selectedTask.executionKey}</span>
                    </div>
                    <div className="dl-prop-row">
                      <span>Lody 会话</span>
                      <span className="mono">{selectedTask.session}</span>
                    </div>
                    <div className="dl-prop-row">
                      <span>GUI 可见确认</span>
                      <span className="mono" data-testid="drawer-gui-status">
                        {selectedTask.guiConfirmed ? "已人工确认" : "unknown"}
                      </span>
                    </div>
                  </div>
                </CardContent>
              </Card>
            </div>
          </>
        ) : (
          <div style={{ padding: 24, color: "var(--ink-3)", fontSize: 12.5 }}>
            暂无选中任务。
          </div>
        )}
      </aside>

      {/* Dialog 1: 派发新任务 */}
      <Dialog
        open={dispatchOpen}
        onOpenChange={setDispatchOpen}
        title="派发新任务"
        description={`归属组织：${org.name}，请选择项目、目标仓库与评级。`}
        size="sm"
        footer={
          <div style={{ display: "flex", gap: 8 }}>
            <Button variant="ghost" size="sm" onClick={() => setDispatchOpen(false)}>
              取消
            </Button>
            <Button
              variant="primary"
              size="sm"
              data-testid="dispatch-submit-btn"
              onClick={() => void handleDispatch()}
            >
              加入队列
            </Button>
          </div>
        }
      >
        <div style={{ display: "flex", flexDirection: "column", gap: 14 }}>
          <Select
            label="所属项目"
            value={newProjectId || projects[0]?.id || ""}
            onChange={(val) => {
              setNewProjectId(val);
              setNewRepoId(findProject(val)?.repos[0]?.id ?? "");
            }}
            options={projects.map((p) => ({
              value: p.id,
              label: p.name,
              description: `${p.repos.length} 个仓库`,
            }))}
          />
          <Select
            label="目标仓库"
            value={newRepoId || dispatchProjectObj?.repos[0]?.id || ""}
            onChange={setNewRepoId}
            options={(dispatchProjectObj?.repos ?? []).map((r) => ({
              value: r.id,
              label: r.name,
              description: `${r.fullName} · ${r.defaultBranch}`,
            }))}
          />
          <TextField
            label="任务标题"
            value={newTitle}
            onChange={(e) => setNewTitle(e.target.value)}
            placeholder="例如：修复唤醒后租约超时检测边界"
            size="md"
            data-testid="dispatch-title-input"
          />
          <div>
            <div style={{ fontSize: 12, color: "var(--ink-2)", marginBottom: 6 }}>任务评级</div>
            <SegmentedControl<TaskLevel>
              fullWidth
              value={newLevel}
              onChange={setNewLevel}
              options={[
                { value: "L1", label: "L1 · 低" },
                { value: "L2", label: "L2 · 中" },
                { value: "L3", label: "L3 · 高" },
              ]}
            />
          </div>
        </div>
      </Dialog>

      {/* Dialog 2: 项目多仓库管理 */}
      <Dialog
        open={repoModalOpen}
        onOpenChange={setRepoModalOpen}
        title="管理项目关联仓库"
        description="一个项目下可绑定多个 GitHub 仓库，任务与 Token 统计将自动按项目聚合。"
        size="md"
        footer={
          <Button variant="secondary" size="sm" onClick={() => setRepoModalOpen(false)}>
            完成
          </Button>
        }
      >
        <div style={{ display: "flex", flexDirection: "column", gap: 14 }}>
          <Select
            label="选择项目"
            value={manageProjectId || projects[0]?.id || ""}
            onChange={setManageProjectId}
            options={projects.map((p) => ({
              value: p.id,
              label: p.name,
              description: `已绑定 ${p.repos.length} 个仓库`,
            }))}
          />

          <div style={{ display: "flex", flexDirection: "column", gap: 6 }}>
            <div style={{ fontSize: 12, color: "var(--ink-2)" }}>
              已关联仓库（{managedProjectObj?.repos.length ?? 0}）
            </div>
            {(managedProjectObj?.repos ?? []).map((r) => {
              const cnt = tasks.filter((t) => t.repoId === r.id).length;
              return (
                <div key={r.id} className="dl-repo-chip-row" data-testid={`managed-repo-${r.name}`}>
                  <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
                    <RepoIcon />
                    <div>
                      <div className="mono" style={{ fontWeight: 500 }}>
                        {r.fullName}
                      </div>
                      <div style={{ fontSize: 11, color: "var(--ink-3)" }}>
                        默认分支 {r.defaultBranch} · {cnt} 条任务
                      </div>
                    </div>
                  </div>
                  <Button
                    variant="ghost"
                    size="sm"
                    disabled={(managedProjectObj?.repos.length ?? 0) <= 1}
                    onClick={() => managedProjectObj && void handleRemoveRepo(managedProjectObj.id, r.id)}
                  >
                    移除
                  </Button>
                </div>
              );
            })}
          </div>

          <div style={{ display: "flex", gap: 8, alignItems: "flex-end" }}>
            <div style={{ flex: 1 }}>
              <TextField
                label="新增仓库到此项目"
                value={newRepoSlug}
                onChange={(e) => setNewRepoSlug(e.target.value)}
                placeholder="例如：acme-org/ios-client"
                size="md"
                data-testid="bind-repo-input"
              />
            </div>
            <Button
              variant="primary"
              size="md"
              data-testid="bind-repo-submit"
              onClick={() => void handleAddRepo()}
            >
              绑定仓库
            </Button>
          </div>
        </div>
      </Dialog>

      {/* Dialog 3: 多设备管理与添加设备（生成一行上线命令） */}
      <Dialog
        open={deviceModalOpen}
        onOpenChange={setDeviceModalOpen}
        title="设备管理与添加设备"
        description="生成 15 分钟一次性注册命令，在任意 Mac 或 Linux 机器上执行即可自动上线并实时/离线同步到云端 D1。"
        size="md"
        footer={
          <Button variant="secondary" size="sm" onClick={() => setDeviceModalOpen(false)}>
            完成
          </Button>
        }
      >
        <div style={{ display: "flex", flexDirection: "column", gap: 16 }} data-testid="device-manager-dialog">
          <div style={{ display: "flex", gap: 8, alignItems: "flex-end" }}>
            <div style={{ flex: 1 }}>
              <TextField
                label="新设备名称（可选）"
                value={enrollLabel}
                onChange={(e) => setEnrollLabel(e.target.value)}
                placeholder="例如：MacBook Pro · 办公室"
                size="md"
                error={enrollError || undefined}
                data-testid="enroll-label-input"
              />
            </div>
            <Button
              variant="primary"
              size="md"
              loading={enrollLoading}
              data-testid="enroll-generate-btn"
              onClick={() => void handleCreateEnrollToken()}
            >
              生成上线命令
            </Button>
          </div>

          {enrollResult && (
            <div
              data-testid="enroll-command-panel"
              style={{
                display: "flex",
                flexDirection: "column",
                gap: 10,
                padding: 12,
                borderRadius: 8,
                border: "1px solid var(--line)",
                background: "var(--bg-subtle)",
              }}
            >
              <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
                <span style={{ fontSize: 12, fontWeight: 500, color: "var(--ink)" }}>
                  在目标机器终端执行以下一行命令
                </span>
                {enrollOnlineName ? (
                  <Badge tone="success" size="sm" dot data-testid="enroll-online-badge">
                    {enrollOnlineName} 已上线
                  </Badge>
                ) : (
                  <Badge tone="info" size="sm" live>
                    等待上线 · 15 分钟有效
                  </Badge>
                )}
              </div>
              <pre
                className="mono"
                data-testid="enroll-command-box"
                style={{
                  margin: 0,
                  padding: "9px 10px",
                  borderRadius: 6,
                  background: "var(--panel)",
                  border: "1px solid var(--line)",
                  fontSize: 11.5,
                  color: "var(--ink)",
                  whiteSpace: "pre-wrap",
                  wordBreak: "break-all",
                }}
              >
                {enrollResult.command}
              </pre>
              <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
                <span style={{ fontSize: 11, color: "var(--ink-3)" }}>
                  单次有效，执行后自动换取该设备独立凭证并开启后台同步
                </span>
                <Button
                  variant="secondary"
                  size="sm"
                  data-testid="enroll-copy-btn"
                  onClick={() => void handleCopyCommand()}
                >
                  {copiedCmd ? "已复制" : "复制命令"}
                </Button>
              </div>
            </div>
          )}

          <div style={{ display: "flex", flexDirection: "column", gap: 6 }}>
            <div style={{ fontSize: 12, color: "var(--ink-2)" }}>
              已注册设备（{devices.filter((d) => d.status !== "revoked").length}）
            </div>
            {devices.filter((d) => d.status !== "revoked").length === 0 ? (
              <div style={{ fontSize: 12, color: "var(--ink-3)", padding: "8px 0" }}>
                暂无已注册设备，点击上方「生成上线命令」接入第一台机器。
              </div>
            ) : (
              devices
                .filter((d) => d.status !== "revoked")
                .map((dev) => (
                  <div key={dev.id} className="dl-repo-chip-row dl-device-row" data-testid={`managed-device-${dev.id}`}>
                    <div style={{ display: "flex", alignItems: "center", gap: 8, minWidth: 0 }}>
                      <DeviceIcon />
                      <div style={{ minWidth: 0 }}>
                        <div style={{ display: "flex", alignItems: "center", gap: 6 }}>
                          <span style={{ fontWeight: 500, fontSize: 12.5 }}>{dev.name}</span>
                          <Badge tone={dev.status === "online" ? "success" : "neutral"} size="sm" dot>
                            {dev.status === "online" ? "在线" : "离线"}
                          </Badge>
                        </div>
                        <div className="mono" style={{ fontSize: 11, color: "var(--ink-3)" }}>
                          {dev.hostname || dev.id} · {dev.os}/{dev.arch} · {dev.taskCount} 条任务
                        </div>
                      </div>
                    </div>
                    <Button
                      variant="ghost"
                      size="sm"
                      data-testid={`revoke-device-${dev.id}`}
                      onClick={() => void handleRevokeDevice(dev.id)}
                    >
                      吊销
                    </Button>
                    <DeviceLimit
                      device={dev}
                      onSave={async (limit) => {
                        await dataSource.setDeviceLimit(dev.id, limit);
                        await refreshWorkspace();
                      }}
                    />
                  </div>
                ))
            )}
          </div>
        </div>
      </Dialog>
    </div>
  );
}

function DeviceLimit({ device, onSave }: {
  device: DeviceItem;
  onSave: (limit: number) => Promise<void>;
}) {
  const saved = device.desiredMaxParallel ?? device.maxParallel;
  const [draft, setDraft] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const value = draft ?? String(saved);
  const limit = Number(value);
  const valid = Number.isSafeInteger(limit) && limit > 0;

  async function save() {
    if (!valid || saving || limit === saved) return;
    setSaving(true);
    setError("");
    try {
      await onSave(limit);
      setDraft(null);
    } catch (err) {
      setError(err instanceof Error ? err.message : "保存失败");
    } finally {
      setSaving(false);
    }
  }

  return (
    <form className="dl-device-limit" onSubmit={(event) => {
      event.preventDefault();
      void save();
    }}>
      <label>
        并发任务上限
        <input
          type="number"
          min={1}
          step={1}
          required
          aria-label={`${device.name} 并发任务上限`}
          data-testid={`device-limit-${device.id}`}
          value={value}
          disabled={saving}
          onChange={(event) => {
            setDraft(event.target.value);
            setError("");
          }}
        />
      </label>
      <Button type="submit" size="sm" variant="secondary" disabled={saving || !valid || limit === saved}>
        {saving ? "保存中…" : "保存"}
      </Button>
      {error || !valid ? (
        <span role="alert">{error || "请输入正整数"}</span>
      ) : saved !== device.maxParallel ? (
        <span role="status">待同步 · 上次上报 {device.maxParallel}</span>
      ) : null}
    </form>
  );
}
