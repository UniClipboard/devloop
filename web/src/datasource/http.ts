import type { DevLoopTask, RepoItem } from "@/data/tasks";
import type {
  AuthSession,
  DevLoopDataSource,
  DispatchInput,
  EnrollTokenResult,
  EnrollTokenStatus,
  WorkspaceSnapshot,
} from "./types";

export class ApiNotMountedError extends Error {
  readonly code = "API_NOT_MOUNTED" as const;

  constructor(path: string, contentType: string) {
    super(
      `API 端点 ${path} 返回了非 JSON 响应（${contentType || "unknown"}）。当前部署可能仅提供静态资源，未挂载 /api/v1 后端或 Cloudflare Pages Functions。`,
    );
    this.name = "ApiNotMountedError";
  }
}

export class HttpDataSource implements DevLoopDataSource {
  readonly kind = "api" as const;
  readonly label = "Live API";
  private readonly base: string;

  constructor(apiBase = "") {
    this.base = apiBase.replace(/\/+$/, "");
  }

  private async request<T>(path: string, init?: RequestInit): Promise<T> {
    const res = await fetch(`${this.base}${path}`, {
      credentials: "include",
      headers: {
        "Content-Type": "application/json",
        ...(init?.headers || {}),
      },
      ...init,
    });
    if (res.status === 204) {
      return undefined as T;
    }
    const contentType = (res.headers.get("content-type") || "").toLowerCase();
    const isJson = contentType.includes("application/json");
    if (!res.ok) {
      const data = isJson ? await res.json().catch(() => ({})) : {};
      const msg = (data as { error?: string })?.error || `HTTP ${res.status}`;
      throw new Error(msg);
    }
    if (!isJson) {
      throw new ApiNotMountedError(path, contentType);
    }
    return (await res.json()) as T;
  }

  getSession(): Promise<AuthSession> {
    return this.request<AuthSession>("/api/v1/auth/session");
  }

  async requestOtp(email: string): Promise<void> {
    await this.request("/api/v1/auth/otp/request", {
      method: "POST",
      body: JSON.stringify({ email }),
    });
  }

  verifyOtp(email: string, code: string): Promise<{ authenticated: boolean; email: string }> {
    return this.request("/api/v1/auth/otp/verify", {
      method: "POST",
      body: JSON.stringify({ email, code }),
    });
  }

  logout(): Promise<{ logoutUrl?: string }> {
    return this.request("/api/v1/auth/logout", { method: "POST" });
  }

  getWorkspace(): Promise<WorkspaceSnapshot> {
    return this.request<WorkspaceSnapshot>("/api/v1/workspace");
  }

  async setPaused(paused: boolean): Promise<boolean> {
    const res = await this.request<{ paused: boolean }>("/api/v1/daemon/pause", {
      method: "POST",
      body: JSON.stringify({ paused }),
    });
    return res.paused;
  }

  async toggleGuiConfirm(taskId: number): Promise<boolean> {
    const res = await this.request<{ guiConfirmed: boolean }>(
      `/api/v1/tasks/${taskId}/gui-confirm`,
      { method: "POST" },
    );
    return res.guiConfirmed;
  }

  async resolveUncertain(taskId: number, action: "rebind" | "stop"): Promise<void> {
    await this.request(`/api/v1/tasks/${taskId}/resolve`, {
      method: "POST",
      body: JSON.stringify({ action }),
    });
  }

  dispatchTask(input: DispatchInput): Promise<DevLoopTask> {
    return this.request<DevLoopTask>("/api/v1/tasks/dispatch", {
      method: "POST",
      body: JSON.stringify(input),
    });
  }

  addRepo(projectId: string, fullName: string): Promise<RepoItem> {
    return this.request<RepoItem>(`/api/v1/projects/${projectId}/repos`, {
      method: "POST",
      body: JSON.stringify({ fullName }),
    });
  }

  async removeRepo(projectId: string, repoId: string): Promise<void> {
    await this.request(`/api/v1/projects/${projectId}/repos/${repoId}`, {
      method: "DELETE",
    });
  }

  createEnrollToken(label?: string): Promise<EnrollTokenResult> {
    return this.request<EnrollTokenResult>("/api/v1/devices/enroll-token", {
      method: "POST",
      body: JSON.stringify({ label: label || "" }),
    });
  }

  checkEnrollStatus(id: string): Promise<EnrollTokenStatus> {
    return this.request<EnrollTokenStatus>(`/api/v1/devices/enroll-token/${encodeURIComponent(id)}`);
  }

  async setDeviceLimit(deviceId: string, maxParallel: number): Promise<void> {
    await this.request(`/api/v1/devices/${encodeURIComponent(deviceId)}/max-parallel`, {
      method: "POST",
      body: JSON.stringify({ maxParallel }),
    });
  }

  async revokeDevice(deviceId: string): Promise<void> {
    await this.request(`/api/v1/devices/${encodeURIComponent(deviceId)}`, {
      method: "DELETE",
    });
  }
}
