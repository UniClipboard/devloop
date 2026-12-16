import { FixtureDataSource } from "./fixture";
import { HttpDataSource } from "./http";
import type { DevLoopDataSource, FixtureScenarioName } from "./types";

declare global {
  interface Window {
    __DEVLOOP_DATASOURCE__?: DevLoopDataSource;
    __DEVLOOP_TEST__?: {
      getState: () => unknown;
      useSource: (kind: "api" | "fixture", scenario?: FixtureScenarioName) => Promise<void>;
      loadScenario: (scenario: FixtureScenarioName) => Promise<void>;
      loadSnapshot: (snapshot: unknown) => Promise<void>;
      setDataSource: (ds: DevLoopDataSource) => Promise<void>;
      refresh: () => Promise<void>;
    };
  }
}

export function resolveInitialDataSource(): DevLoopDataSource {
  if (typeof window !== "undefined" && window.__DEVLOOP_DATASOURCE__) {
    return window.__DEVLOOP_DATASOURCE__;
  }

  const params =
    typeof window !== "undefined"
      ? new URLSearchParams(window.location.search)
      : new URLSearchParams();

  const sourceParam =
    params.get("source") ||
    (import.meta.env.VITE_DATA_SOURCE as string | undefined) ||
    "api";

  if (sourceParam === "fixture") {
    const scenario = (params.get("scenario") as FixtureScenarioName) || "default";
    const view = params.get("view");
    const startAuthed = view !== "email" && view !== "otp";
    return new FixtureDataSource(scenario, startAuthed);
  }

  const apiBase =
    params.get("apiBase") || (import.meta.env.VITE_API_BASE as string | undefined) || "";
  return new HttpDataSource(apiBase);
}

export * from "./types";
export { FixtureDataSource, buildFixtureScenario } from "./fixture";
export { ApiNotMountedError, HttpDataSource } from "./http";
