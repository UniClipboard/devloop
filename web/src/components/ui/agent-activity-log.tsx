"use client";

import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
} from "react";

/*
 * Agent Activity Log – everything an agent did on a run as a story-like log, in a single self-contained file.
 * Sub-agents branch off into their own colored lanes and merge back in via measured SVG rails;
 * quotes and inline questions (Approve / Not now) sit right inside the log stream.
 * The styles are injected below, so no extra files are needed.
 */

export type ActivityEntryKind = "read" | "edit" | "tool" | "message" | "test" | "ask" | "done" | "error";

export type ActivityEntryStatus = "running" | "done" | "failed";

export type ActivityChip = {
  label: string;
  icon?: ReactNode;
  href?: string;
};

export type ActivityAgent = {
  id: string;
  name: string;
  color?: string;
  person?: boolean;
};

export type ActivityEntry = {
  id: string;
  kind: ActivityEntryKind;
  agent?: string;
  action: string;
  chip?: ActivityChip;
  after?: string;
  quote?: string;
  badge?: string;
  status?: ActivityEntryStatus;
  answer?: "approved" | "denied";
  at?: number | Date;
  group?: string;
  thread?: string;
  merges?: string[];
};

export type AgentActivityLogProps = {
  entries: ActivityEntry[];
  agents?: ActivityAgent[];
  onAnswer?: (entry: ActivityEntry, answer: "approved" | "denied") => void;
  task?: string;
  formatTime?: (at: Date) => string;
  title?: string;
  empty?: string;
  className?: string;
};

const KIND_SR: Record<ActivityEntryKind, string> = {
  read: "Read",
  edit: "Edit",
  tool: "Tool",
  message: "Message",
  test: "Test",
  ask: "Question",
  done: "Done",
  error: "Error",
};

const FALLBACK_COLORS = ["#8b5cf6", "#0ea5e9", "#f59e0b", "#ec4899", "#10b981"];

function defaultFormatTime(at: Date): string {
  return at.toLocaleTimeString("en-US", { hour: "numeric", minute: "2-digit" });
}

function toDate(at?: number | Date): Date | null {
  if (at === undefined) return null;
  const d = at instanceof Date ? at : new Date(at);
  return Number.isNaN(d.getTime()) ? null : d;
}

type RailPath = {
  key: string;
  d: string;
  color: string;
  isMain?: boolean;
};

export function AgentActivityLog({
  entries,
  agents = [],
  onAnswer,
  task,
  formatTime = defaultFormatTime,
  title = "Activity",
  empty = "Nothing happened yet",
  className,
}: AgentActivityLogProps) {
  const scrollRef = useRef<HTMLDivElement>(null);
  const contentRef = useRef<HTMLDivElement>(null);
  const dotRefs = useRef<Map<string, HTMLSpanElement>>(new Map());
  const pinnedToBottomRef = useRef(true);

  const [railHeight, setRailHeight] = useState(0);
  const [dotYs, setDotYs] = useState<Record<string, number>>({});
  const [fadeTop, setFadeTop] = useState(false);
  const [fadeBottom, setFadeBottom] = useState(false);

  const agentMap = useMemo(() => {
    const m = new Map<string, ActivityAgent>();
    agents.forEach((a) => m.set(a.id, a));
    return m;
  }, [agents]);

  // Assign each unique thread a lane index (1, 2, ...) and color.
  const threadMeta = useMemo(() => {
    const laneByThread = new Map<string, number>();
    const colorByThread = new Map<string, string>();
    let nextLane = 1;
    for (const e of entries) {
      if (e.thread && !laneByThread.has(e.thread)) {
        laneByThread.set(e.thread, nextLane);
        const ag = e.agent ? agentMap.get(e.agent) : undefined;
        colorByThread.set(e.thread, ag?.color ?? FALLBACK_COLORS[(nextLane - 1) % FALLBACK_COLORS.length]);
        nextLane++;
      }
    }
    return { laneByThread, colorByThread, laneCount: nextLane };
  }, [entries, agentMap]);

  const laneSpacing = 14;
  const railPadLeft = 10;
  const railWidth = railPadLeft + threadMeta.laneCount * laneSpacing + 6;
  const laneX = useCallback((lane: number) => railPadLeft + lane * laneSpacing, []);

  const measureRail = useCallback(() => {
    const content = contentRef.current;
    if (!content) return;
    const baseRect = content.getBoundingClientRect();
    const nextYs: Record<string, number> = {};
    for (const e of entries) {
      const dot = dotRefs.current.get(e.id);
      if (dot) {
        const r = dot.getBoundingClientRect();
        nextYs[e.id] = r.top - baseRect.top + r.height / 2;
      }
    }
    setRailHeight(content.scrollHeight);
    setDotYs(nextYs);
  }, [entries]);

  const updateFades = useCallback((fromUserScroll = false) => {
    const el = scrollRef.current;
    if (!el) return;
    const atTop = el.scrollTop <= 2;
    const atBottom = el.scrollTop + el.clientHeight >= el.scrollHeight - 4;
    if (fromUserScroll) {
      pinnedToBottomRef.current = atBottom;
    }
    setFadeTop(!atTop);
    setFadeBottom(!atBottom && el.scrollHeight > el.clientHeight + 4);
  }, []);

  useLayoutEffect(() => {
    measureRail();
    const el = scrollRef.current;
    if (el && pinnedToBottomRef.current) {
      el.scrollTop = el.scrollHeight;
    }
    updateFades(false);
  }, [measureRail, updateFades, entries.length]);

  useEffect(() => {
    const content = contentRef.current;
    if (!content || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(() => {
      measureRail();
      updateFades(false);
    });
    ro.observe(content);
    return () => ro.disconnect();
  }, [measureRail, updateFades]);

  // Compute SVG rail paths (main vertical trunk + thread forks, vertical lanes, and merges).
  const railPaths = useMemo<RailPath[]>(() => {
    if (entries.length === 0) return [];
    const paths: RailPath[] = [];

    const mainEntries = entries.filter((e) => !e.thread);
    if (mainEntries.length >= 2) {
      const yFirst = dotYs[mainEntries[0].id];
      const yLast = dotYs[mainEntries[mainEntries.length - 1].id];
      if (yFirst !== undefined && yLast !== undefined) {
        const x0 = laneX(0);
        paths.push({
          key: "main-trunk",
          d: `M ${x0} ${yFirst} L ${x0} ${yLast}`,
          color: "var(--ui-aal-rail)",
          isMain: true,
        });
      }
    }

    for (const [thread, lane] of threadMeta.laneByThread.entries()) {
      const color = threadMeta.colorByThread.get(thread) ?? "#8b5cf6";
      const tx = laneX(lane);
      const x0 = laneX(0);

      const firstIdx = entries.findIndex((e) => e.thread === thread);
      if (firstIdx < 0) continue;
      const threadEntries = entries.filter((e) => e.thread === thread);
      const firstThreadY = dotYs[threadEntries[0].id];
      const lastThreadY = dotYs[threadEntries[threadEntries.length - 1].id];
      if (firstThreadY === undefined || lastThreadY === undefined) continue;

      // Fork off the main entry right before the thread's first entry.
      let forkSource: ActivityEntry | undefined;
      for (let i = firstIdx - 1; i >= 0; i--) {
        if (!entries[i].thread) {
          forkSource = entries[i];
          break;
        }
      }
      if (forkSource && dotYs[forkSource.id] !== undefined) {
        const yStart = dotYs[forkSource.id];
        const midY = (yStart + firstThreadY) / 2;
        paths.push({
          key: `fork-${thread}`,
          d: `M ${x0} ${yStart} C ${x0} ${midY}, ${tx} ${midY}, ${tx} ${firstThreadY}`,
          color,
        });
      }

      // Thread vertical span.
      if (threadEntries.length >= 2) {
        paths.push({
          key: `lane-${thread}`,
          d: `M ${tx} ${firstThreadY} L ${tx} ${lastThreadY}`,
          color,
        });
      }

      // Merge back into the main entry whose `merges` includes this thread.
      const mergeTarget = entries.find((e) => !e.thread && e.merges?.includes(thread));
      if (mergeTarget && dotYs[mergeTarget.id] !== undefined) {
        const yEnd = dotYs[mergeTarget.id];
        const midY = (lastThreadY + yEnd) / 2;
        paths.push({
          key: `merge-${thread}`,
          d: `M ${tx} ${lastThreadY} C ${tx} ${midY}, ${x0} ${midY}, ${x0} ${yEnd}`,
          color,
        });
      }
    }

    return paths;
  }, [entries, dotYs, threadMeta, laneX]);

  const isWorking = entries.some((e) => e.status === "running");
  const isSingleAgent = agents.filter((a) => !a.person).length <= 1;

  const onLogKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    const el = scrollRef.current;
    if (!el) return;
    if (e.key === "ArrowDown") {
      e.preventDefault();
      el.scrollBy({ top: 44, behavior: "smooth" });
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      el.scrollBy({ top: -44, behavior: "smooth" });
    }
  };

  return (
    <section
      className={["ui-aal", className].filter(Boolean).join(" ")}
      aria-label={task ? `${title}: ${task}` : title}
    >
      <style href="ui-agent-activity-log" precedence="default">
        {css}
      </style>

      <header className="ui-aal__head">
        <div className="ui-aal__head-left">
          <span className="ui-aal__title">{title}</span>
          {task && (
            <span className="ui-aal__task" dir="auto" title={task}>
              {task}
            </span>
          )}
        </div>
        <span className="ui-aal__status" data-working={isWorking || undefined} aria-live="polite">
          {isWorking ? (
            <>
              <span className="ui-aal__live-dot" aria-hidden="true" />
              Working
            </>
          ) : (
            `${entries.length}`
          )}
        </span>
      </header>

      {entries.length === 0 ? (
        <p className="ui-aal__empty">{empty}</p>
      ) : (
        <div className="ui-aal__viewport" data-fade-top={fadeTop || undefined} data-fade-bottom={fadeBottom || undefined}>
          <div
            ref={scrollRef}
            className="ui-aal__scroll"
            tabIndex={0}
            role="region"
            aria-label={task ? `${title} log for ${task}` : `${title} log`}
            onScroll={() => updateFades(true)}
            onKeyDown={onLogKeyDown}
          >
            <div ref={contentRef} className="ui-aal__content">
              <svg
                className="ui-aal__rail-svg"
                width={railWidth}
                height={Math.max(railHeight, 1)}
                aria-hidden="true"
              >
                {railPaths.map((p) => (
                  <path
                    key={p.key}
                    d={p.d}
                    fill="none"
                    stroke={p.color}
                    strokeWidth={p.isMain ? 1.5 : 1.75}
                    strokeLinecap="round"
                    opacity={p.isMain ? 1 : 0.72}
                  />
                ))}
              </svg>

              <ol className="ui-aal__list">
                {entries.map((entry, idx) => {
                  const prevGroup = idx > 0 ? entries[idx - 1].group : undefined;
                  const showGroup = Boolean(entry.group && entry.group !== prevGroup);
                  const lane = entry.thread ? (threadMeta.laneByThread.get(entry.thread) ?? 1) : 0;
                  const ag = entry.agent ? agentMap.get(entry.agent) : undefined;
                  const status: ActivityEntryStatus =
                    entry.status ?? (entry.kind === "error" ? "failed" : "done");
                  const isFailed = status === "failed" || entry.kind === "error";
                  const isRunning = status === "running";
                  const agentColor = ag?.person
                    ? "var(--ui-aal-ink)"
                    : ag?.color ?? (entry.thread ? threadMeta.colorByThread.get(entry.thread) : undefined) ?? (isSingleAgent ? "var(--ui-aal-blue)" : "var(--ui-aal-blue)");
                  const dotColor = isFailed
                    ? "var(--ui-aal-red)"
                    : isRunning
                      ? "var(--ui-aal-blue-strong)"
                      : entry.thread
                        ? (threadMeta.colorByThread.get(entry.thread) ?? agentColor)
                        : "var(--ui-aal-dot)";
                  const dateObj = toDate(entry.at);
                  const formattedTime = dateObj ? formatTime(dateObj) : "";

                  return (
                    <li key={entry.id} className="ui-aal__li">
                      {showGroup && (
                        <div className="ui-aal__group" style={{ paddingInlineStart: railWidth + 4 }}>
                          <span>{entry.group}</span>
                        </div>
                      )}

                      <div
                        className="ui-aal__row"
                        data-status={status}
                        data-kind={entry.kind}
                        style={{ paddingInlineStart: railWidth + 4 }}
                      >
                        <span
                          ref={(el) => {
                            if (el) dotRefs.current.set(entry.id, el);
                            else dotRefs.current.delete(entry.id);
                          }}
                          className="ui-aal__dot"
                          data-running={isRunning || undefined}
                          data-failed={isFailed || undefined}
                          style={{ left: laneX(lane) - 4, background: dotColor }}
                          aria-hidden="true"
                        />

                        <div className="ui-aal__body">
                          <div className="ui-aal__line">
                            <span className="ui-aal__sr">{KIND_SR[entry.kind]}: </span>
                            <span className="ui-aal__sentence" dir="auto">
                              {ag && (
                                <span className="ui-aal__agent" data-person={ag.person || undefined}>
                                  <span
                                    className="ui-aal__agent-mark"
                                    style={{ background: agentColor }}
                                    aria-hidden="true"
                                  />
                                  <span className="ui-aal__agent-name">{ag.name}</span>
                                </span>
                              )}{" "}
                              <span className="ui-aal__action">{entry.action}</span>
                              {entry.chip && (
                                <>
                                  {" "}
                                  {entry.chip.href ? (
                                    <a
                                      className="ui-aal__chip ui-aal__chip--link"
                                      href={entry.chip.href}
                                      target="_blank"
                                      rel="noopener noreferrer"
                                    >
                                      {entry.chip.icon && (
                                        <span className="ui-aal__chip-icon" aria-hidden="true">
                                          {entry.chip.icon}
                                        </span>
                                      )}
                                      <span>{entry.chip.label}</span>
                                    </a>
                                  ) : (
                                    <span className="ui-aal__chip">
                                      {entry.chip.icon && (
                                        <span className="ui-aal__chip-icon" aria-hidden="true">
                                          {entry.chip.icon}
                                        </span>
                                      )}
                                      <span>{entry.chip.label}</span>
                                    </span>
                                  )}
                                </>
                              )}
                              {entry.after && <span className="ui-aal__after">{entry.after}</span>}
                              {(entry.badge || isFailed) && (
                                <span className="ui-aal__badge" data-failed={isFailed || undefined}>
                                  {entry.badge ?? "Failed"}
                                </span>
                              )}
                            </span>

                            {dateObj && (
                              <time className="ui-aal__time" dateTime={dateObj.toISOString()}>
                                {formattedTime}
                              </time>
                            )}
                          </div>

                          {entry.quote && (
                            <blockquote className="ui-aal__quote" dir="auto">
                              {entry.quote}
                            </blockquote>
                          )}

                          {entry.kind === "ask" && (
                            <div className="ui-aal__ask">
                              {entry.answer ? (
                                <span className="ui-aal__answered" data-answer={entry.answer}>
                                  {entry.answer === "approved" ? "Approved" : "Not now"}
                                </span>
                              ) : onAnswer ? (
                                <div className="ui-aal__ask-btns">
                                  <button
                                    type="button"
                                    className="ui-aal__btn ui-aal__btn--primary"
                                    onClick={() => onAnswer(entry, "approved")}
                                  >
                                    Approve
                                  </button>
                                  <button
                                    type="button"
                                    className="ui-aal__btn"
                                    onClick={() => onAnswer(entry, "denied")}
                                  >
                                    Not now
                                  </button>
                                </div>
                              ) : null}
                            </div>
                          )}
                        </div>
                      </div>
                    </li>
                  );
                })}
              </ol>
            </div>
          </div>
        </div>
      )}
    </section>
  );
}

const css = /* css */ `
.ui-aal {
  --ui-aal-bg: var(--aui-surface, #ffffff);
  --ui-aal-subtle: var(--aui-subtle, #f7f7f8);
  --ui-aal-line: var(--aui-border, #e6e6e9);
  --ui-aal-rail: #d8d8de;
  --ui-aal-dot: #9898a2;
  --ui-aal-ink: var(--aui-ink, #171717);
  --ui-aal-text: #3f3f46;
  --ui-aal-muted: var(--aui-muted, #71717a);
  --ui-aal-faint: #a1a1aa;
  --ui-aal-blue: #2563eb;
  --ui-aal-blue-strong: #1d4ed8;
  --ui-aal-green: var(--aui-success, #16a34a);
  --ui-aal-red: var(--aui-danger, #dc2626);
  --ui-aal-focus: var(--aui-focus, rgba(0, 96, 226, 0.7));
  --ui-aal-font: var(--aui-font, "Inter", ui-sans-serif, system-ui, -apple-system, "Segoe UI", Roboto, sans-serif);
  --ui-aal-mono: var(--aui-font-mono, ui-monospace, "SF Mono", Menlo, monospace);
  box-sizing: border-box;
  width: 100%;
  container-type: inline-size;
  background: var(--ui-aal-bg);
  border: 1px solid var(--ui-aal-line);
  border-radius: var(--aui-radius-lg, 14px);
  box-shadow: var(--aui-shadow-card, 0 1px 2px rgba(0, 0, 0, 0.04));
  color: var(--ui-aal-ink);
  font-family: var(--ui-aal-font);
  font-size: 13px;
  line-height: 1.45;
  overflow: hidden;
  -webkit-font-smoothing: antialiased;
}
.ui-aal *, .ui-aal *::before, .ui-aal *::after { box-sizing: border-box; }
.ui-aal__sr {
  position: absolute;
  width: 1px;
  height: 1px;
  overflow: hidden;
  clip-path: inset(50%);
  white-space: nowrap;
}

.ui-aal__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 10px 14px;
  border-bottom: 1px solid var(--ui-aal-line);
}
.ui-aal__head-left {
  display: flex;
  align-items: baseline;
  gap: 8px;
  min-width: 0;
  flex: 1;
}
.ui-aal__title { font-size: 13px; font-weight: 600; flex: none; }
.ui-aal__task {
  font-size: 12px;
  color: var(--ui-aal-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.ui-aal__status {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-family: var(--ui-aal-mono);
  font-size: 11.5px;
  color: var(--ui-aal-muted);
  flex: none;
}
.ui-aal__status[data-working] {
  font-family: var(--ui-aal-font);
  font-weight: 550;
  color: var(--ui-aal-blue);
}
.ui-aal__live-dot {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: var(--ui-aal-blue);
  animation: ui-aal-pulse 1.4s ease-in-out infinite;
}

.ui-aal__empty {
  margin: 0;
  padding: 16px 14px;
  color: var(--ui-aal-muted);
  font-size: 12.5px;
}

.ui-aal__viewport { position: relative; }
.ui-aal__viewport::before,
.ui-aal__viewport::after {
  content: "";
  position: absolute;
  left: 0;
  right: 0;
  height: 22px;
  pointer-events: none;
  z-index: 2;
  opacity: 0;
  transition: opacity 180ms ease;
}
.ui-aal__viewport::before {
  top: 0;
  background: linear-gradient(to bottom, var(--ui-aal-bg), transparent);
}
.ui-aal__viewport::after {
  bottom: 0;
  background: linear-gradient(to top, var(--ui-aal-bg), transparent);
}
.ui-aal__viewport[data-fade-top]::before,
.ui-aal__viewport[data-fade-bottom]::after { opacity: 1; }

.ui-aal__scroll {
  max-height: 360px;
  overflow-y: auto;
  padding: 8px 12px 10px 8px;
}
.ui-aal__scroll:focus-visible {
  outline: 2px solid var(--ui-aal-focus);
  outline-offset: -2px;
  border-radius: 0 0 var(--aui-radius-lg, 14px) var(--aui-radius-lg, 14px);
}

.ui-aal__content { position: relative; }
.ui-aal__rail-svg {
  position: absolute;
  top: 0;
  left: 0;
  pointer-events: none;
  overflow: visible;
}

.ui-aal__list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
}
.ui-aal__li { display: flex; flex-direction: column; }

.ui-aal__group {
  margin: 8px 0 4px;
  font-size: 10.5px;
  font-weight: 600;
  letter-spacing: 0.04em;
  text-transform: uppercase;
  color: var(--ui-aal-faint);
}
.ui-aal__li:first-child .ui-aal__group { margin-top: 2px; }

.ui-aal__row {
  position: relative;
  padding: 5px 6px 5px 0;
  border-radius: 7px;
}
.ui-aal__row[data-status="running"] {
  background: linear-gradient(90deg, transparent, color-mix(in srgb, var(--ui-aal-blue) 6%, transparent), transparent);
  background-size: 200% 100%;
  animation: ui-aal-shimmer 2.2s linear infinite;
}

.ui-aal__dot {
  position: absolute;
  top: 11px;
  width: 8px;
  height: 8px;
  border-radius: 999px;
  box-shadow: 0 0 0 2px var(--ui-aal-bg);
  z-index: 1;
}
.ui-aal__dot[data-running]::after {
  content: "";
  position: absolute;
  inset: -3px;
  border-radius: 999px;
  border: 1.5px solid var(--ui-aal-blue-strong);
  animation: ui-aal-ring 1.5s ease-out infinite;
}

.ui-aal__body {
  display: flex;
  flex-direction: column;
  gap: 5px;
  min-width: 0;
}
.ui-aal__line {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 8px;
}
.ui-aal__sentence {
  flex: 1;
  min-width: 0;
  color: var(--ui-aal-text);
  overflow-wrap: anywhere;
}
.ui-aal__agent {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-weight: 550;
  color: var(--ui-aal-ink);
  vertical-align: baseline;
}
.ui-aal__agent-mark {
  width: 7px;
  height: 7px;
  border-radius: 2px;
  display: inline-block;
  flex: none;
}
.ui-aal__agent[data-person] .ui-aal__agent-mark {
  border-radius: 999px;
}
.ui-aal__action { color: var(--ui-aal-text); }

.ui-aal__chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 0 6px;
  height: 20px;
  border-radius: 5px;
  background: var(--ui-aal-subtle);
  border: 1px solid var(--ui-aal-line);
  font-family: var(--ui-aal-mono);
  font-size: 11.5px;
  color: var(--ui-aal-ink);
  vertical-align: middle;
  text-decoration: none;
  max-width: 100%;
}
.ui-aal__chip--link:hover {
  border-color: var(--ui-aal-blue);
  color: var(--ui-aal-blue);
}
.ui-aal__chip--link:focus-visible,
.ui-aal__btn:focus-visible {
  outline: 2px solid var(--ui-aal-focus);
  outline-offset: 2px;
}
.ui-aal__chip-icon { display: inline-flex; width: 12px; height: 12px; }
.ui-aal__chip-icon svg { width: 12px; height: 12px; }

.ui-aal__after {
  margin-inline-start: 6px;
  font-family: var(--ui-aal-mono);
  font-size: 11.5px;
  color: var(--ui-aal-muted);
}
.ui-aal__badge {
  display: inline-flex;
  align-items: center;
  margin-inline-start: 6px;
  padding: 0 6px;
  height: 18px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 550;
  background: var(--ui-aal-subtle);
  color: var(--ui-aal-muted);
  vertical-align: middle;
}
.ui-aal__badge[data-failed] {
  background: color-mix(in srgb, var(--ui-aal-red) 12%, transparent);
  color: var(--ui-aal-red);
}

.ui-aal__time {
  font-family: var(--ui-aal-mono);
  font-size: 11px;
  font-variant-numeric: tabular-nums;
  color: var(--ui-aal-faint);
  white-space: nowrap;
  flex: none;
}

.ui-aal__quote {
  margin: 0;
  padding: 7px 10px;
  border-radius: 8px;
  background: var(--ui-aal-subtle);
  border-inline-start: 2px solid var(--ui-aal-line);
  color: var(--ui-aal-text);
  font-size: 12.5px;
  line-height: 1.45;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

.ui-aal__ask { display: flex; align-items: center; gap: 6px; }
.ui-aal__ask-btns { display: flex; align-items: center; gap: 6px; }
.ui-aal__btn {
  height: 25px;
  padding: 0 10px;
  border-radius: 7px;
  border: 1px solid var(--ui-aal-line);
  background: var(--ui-aal-bg);
  color: var(--ui-aal-ink);
  font: inherit;
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
}
.ui-aal__btn:hover { background: var(--ui-aal-subtle); }
.ui-aal__btn--primary {
  background: #171717;
  border-color: #171717;
  color: #ffffff;
}
.ui-aal__btn--primary:hover { background: #2d2d30; }

.ui-aal__answered {
  display: inline-flex;
  align-items: center;
  padding: 1px 8px;
  border-radius: 999px;
  font-size: 11.5px;
  font-weight: 550;
  background: var(--ui-aal-subtle);
  color: var(--ui-aal-muted);
}
.ui-aal__answered[data-answer="approved"] {
  background: color-mix(in srgb, var(--ui-aal-green) 12%, transparent);
  color: var(--ui-aal-green);
}

@container (max-width: 380px) {
  .ui-aal__task { display: none; }
  .ui-aal__line {
    flex-direction: column;
    align-items: flex-start;
    gap: 2px;
  }
}

@keyframes ui-aal-pulse {
  0%, 100% { opacity: 1; }
  50% { opacity: 0.35; }
}
@keyframes ui-aal-ring {
  0% { transform: scale(0.9); opacity: 0.7; }
  100% { transform: scale(2.2); opacity: 0; }
}
@keyframes ui-aal-shimmer {
  from { background-position: 100% 0; }
  to { background-position: -100% 0; }
}

@media (prefers-reduced-motion: reduce) {
  .ui-aal__live-dot, .ui-aal__dot[data-running]::after, .ui-aal__row[data-status="running"] {
    animation: none !important;
  }
}

:where(.dark, [data-theme="dark"]) .ui-aal {
  --ui-aal-bg: var(--aui-surface, #18181b);
  --ui-aal-subtle: var(--aui-subtle, #202024);
  --ui-aal-line: var(--aui-border, rgba(255, 255, 255, 0.09));
  --ui-aal-rail: rgba(255, 255, 255, 0.16);
  --ui-aal-dot: #71717a;
  --ui-aal-ink: var(--aui-ink, #ededef);
  --ui-aal-text: #d4d4d8;
  --ui-aal-muted: var(--aui-muted, #9898a2);
  --ui-aal-faint: #6c6c75;
  --ui-aal-blue: #6c8cff;
  --ui-aal-blue-strong: #60a5fa;
  --ui-aal-green: #4ade80;
  --ui-aal-red: #f87171;
  --ui-aal-focus: var(--aui-focus, rgba(77, 141, 255, 0.8));
}
:where(.dark, [data-theme="dark"]) .ui-aal__btn--primary {
  background: #f4f4f5;
  border-color: #f4f4f5;
  color: #121213;
}
:where(.dark, [data-theme="dark"]) .ui-aal__btn--primary:hover { background: #ffffff; }
`;
