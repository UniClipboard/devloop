import type {
  DevLoopTask,
  OrgProfile,
  ProjectItem,
  RepoItem,
  TaskLevel,
} from "@/data/tasks";

export type DataSourceKind = "api" | "fixture" | "custom";
export type FixtureScenarioName = "default" | "empty" | "uncertain" | "high-tokens";

export interface AuthSession {
  authenticated: boolean;
  mode: "cf-access" | "dev-otp";
  email?: string;
  org: OrgProfile;
  logoutUrl?: string;
  reason?: string;
  message?: string;
}

export interface DaemonStatus {
  running: boolean;
  paused: boolean;
  idleTokens: number;
  activeSlot: number;
  maxSlot: number;
  syncedAt: string;
}

export interface DeviceItem {
  id: string;
  name: string;
  hostname: string;
  os: string;
  arch: string;
  status: "online" | "offline" | "revoked";
  paused: boolean;
  maxParallel: number;
  desiredMaxParallel?: number;
  lastSeenAt: string;
  taskCount: number;
}

export interface EnrollTokenResult {
  id: string;
  token: string;
  expiresAt: string;
  server: string;
  command: string;
}

export interface EnrollTokenStatus {
  id: string;
  used: boolean;
  expired: boolean;
  deviceId?: string;
  deviceName?: string;
}

export interface WorkspaceSnapshot {
  source: string; // "d1" | "sqlite" | "fixture" | "custom"
  org: OrgProfile;
  projects: ProjectItem[];
  tasks: DevLoopTask[];
  devices?: DeviceItem[];
  daemon: DaemonStatus;
}

export interface DispatchInput {
  projectId: string;
  repoId: string;
  title: string;
  level: TaskLevel;
}

export interface DevLoopDataSource {
  readonly kind: DataSourceKind;
  readonly label: string;
  getSession(): Promise<AuthSession>;
  requestOtp(email: string): Promise<void>;
  verifyOtp(email: string, code: string): Promise<{ authenticated: boolean; email: string }>;
  logout(): Promise<{ logoutUrl?: string }>;
  getWorkspace(): Promise<WorkspaceSnapshot>;
  setPaused(paused: boolean): Promise<boolean>;
  toggleGuiConfirm(taskId: number): Promise<boolean>;
  resolveUncertain(taskId: number, action: "rebind" | "stop"): Promise<void>;
  dispatchTask(input: DispatchInput): Promise<DevLoopTask>;
  addRepo(projectId: string, fullName: string): Promise<RepoItem>;
  removeRepo(projectId: string, repoId: string): Promise<void>;
  createEnrollToken?(label?: string): Promise<EnrollTokenResult>;
  checkEnrollStatus?(id: string): Promise<EnrollTokenStatus>;
  setDeviceLimit(deviceId: string, maxParallel: number): Promise<void>;
  revokeDevice?(deviceId: string): Promise<void>;
}
