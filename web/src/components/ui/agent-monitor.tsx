"use client";

import { useEffect, useId, useMemo, useRef, useState, type KeyboardEvent, type ReactNode } from "react";

/*
 * Agent Monitor – one agent at work, as a white card on a gray tray, in a single self-contained file.
 * Shows the current step with a live clock and cost, a proportional time strip, scrollable finished
 * step rows with an inspectable info dialog, approval asks, fold-to-bar mode, and run controls.
 * The styles are injected below, so no extra files are needed.
 */

export type AgentMonitorState =
  | "idle"
  | "running"
  | "waiting"
  | "paused"
  | "finished"
  | "failed"
  | "cancelled";

export type AgentRunStepKind = "read" | "search" | "edit" | "run" | "think" | "web";

export type AgentRunStep = {
  id: string;
  label: string;
  kind?: AgentRunStepKind;
  icon?: ReactNode;
  state: "queued" | "running" | "done" | "failed";
  since?: number;
  took?: number;
  tool?: string;
  detail?: string;
  output?: string;
};

export type AgentMonitorAgent = {
  name: string;
  role?: string;
  mark?: ReactNode;
};

export type AgentMonitorAsk = {
  title: string;
  command?: string;
  icon?: ReactNode;
};

export type AgentMonitorOutcome = {
  added?: number;
  removed?: number;
  files?: number;
  note?: string;
};

export type AgentMonitorProps = {
  state?: AgentMonitorState;
  agent?: AgentMonitorAgent;
  steps?: AgentRunStep[];
  current?: { label: string; kind?: AgentRunStepKind; icon?: ReactNode };
  since?: number;
  until?: number;
  pausedFor?: number;
  cost?: number;
  ask?: AgentMonitorAsk;
  outcome?: AgentMonitorOutcome;
  error?: string;
  onAllow?: () => void;
  onDecline?: () => void;
  onPause?: () => void;
  onResume?: () => void;
  onCancel?: () => void;
  onRetry?: () => void;
  onOpenLog?: () => void;
  defaultFolded?: boolean;
  className?: string;
};

const STATE_LABEL: Record<AgentMonitorState, string> = {
  idle: "Idle",
  running: "Running",
  waiting: "Needs you",
  paused: "Paused",
  finished: "Finished",
  failed: "Failed",
  cancelled: "Cancelled",
};

function formatDurationMs(ms: number): string {
  const safe = Math.max(0, Math.round(ms));
  if (safe < 1000) return `${Math.max(1, safe)}ms`;
  const sec = Math.floor(safe / 1000);
  if (sec < 60) return `${sec}s`;
  const min = Math.floor(sec / 60);
  if (min < 60) return sec % 60 === 0 ? `${min}m` : `${min}m ${sec % 60}s`;
  const hr = Math.floor(min / 60);
  return hr < 24 ? `${hr}h ${String(min % 60).padStart(2, "0")}m` : `${Math.floor(hr / 24)}d ${hr % 24}h`;
}

function formatClock(ms: number): string {
  const totalSec = Math.max(0, Math.floor(ms / 1000));
  if (totalSec < 60) return `${totalSec}s`;
  const m = Math.floor(totalSec / 60);
  const s = totalSec % 60;
  if (m < 60) return `${m}m ${String(s).padStart(2, "0")}s`;
  const h = Math.floor(m / 60);
  return `${h}h ${String(m % 60).padStart(2, "0")}m`;
}

function formatCost(cost: number): string {
  if (!Number.isFinite(cost) || cost < 0) return "$0.00";
  if (cost < 0.01 && cost > 0) return `$${cost.toFixed(4)}`;
  return `$${cost.toFixed(2)}`;
}

function spokenCost(cost: number): string {
  if (!Number.isFinite(cost) || cost <= 0) return "zero dollars";
  const cents = Math.round(cost * 100);
  if (cents < 100) return `${cents} cents`;
  return `${cost.toFixed(2)} dollars`;
}

export function AgentMonitor({
  state = "idle",
  agent = { name: "Agent" },
  steps = [],
  current,
  since,
  until,
  pausedFor = 0,
  cost,
  ask,
  outcome,
  error,
  onAllow,
  onDecline,
  onPause,
  onResume,
  onCancel,
  onRetry,
  onOpenLog,
  defaultFolded = false,
  className,
}: AgentMonitorProps) {
  const uid = useId();
  const [folded, setFolded] = useState(defaultFolded);
  const [openStepId, setOpenStepId] = useState<string | null>(null);
  const [now, setNow] = useState(() => Date.now());

  const foldBtnRef = useRef<HTMLButtonElement>(null);
  const foldedBarRef = useRef<HTMLButtonElement>(null);
  const stepListRef = useRef<HTMLDivElement>(null);
  const infoCloseRef = useRef<HTMLButtonElement>(null);
  const infoDialogRef = useRef<HTMLDivElement>(null);
  const rowBtnRefs = useRef<Map<string, HTMLButtonElement>>(new Map());

  const isTicking = state === "running" && since !== undefined && until === undefined;
  useEffect(() => {
    if (!isTicking) return;
    setNow(Date.now());
    const id = window.setInterval(() => setNow(Date.now()), 500);
    return () => window.clearInterval(id);
  }, [isTicking]);

  const elapsedMs = useMemo(() => {
    if (since === undefined) {
      const sum = steps.reduce((acc, s) => acc + (s.took ?? 0), 0);
      return sum > 0 ? sum : null;
    }
    const end = until ?? now;
    return Math.max(0, end - since - pausedFor);
  }, [since, until, now, pausedFor, steps]);

  const runningStep = useMemo(() => steps.find((s) => s.state === "running"), [steps]);
  const finishedSteps = useMemo(() => steps.filter((s) => s.state === "done" || s.state === "failed"), [steps]);
  const doneCount = finishedSteps.length;
  const activeStep = openStepId ? steps.find((s) => s.id === openStepId) : undefined;

  // Focus management when opening info card dialog and closing on outside click.
  useEffect(() => {
    if (!openStepId) return;
    infoCloseRef.current?.focus();
    const onPointerDown = (e: PointerEvent) => {
      if (infoDialogRef.current && !infoDialogRef.current.contains(e.target as Node)) {
        setOpenStepId(null);
      }
    };
    document.addEventListener("pointerdown", onPointerDown);
    return () => document.removeEventListener("pointerdown", onPointerDown);
  }, [openStepId]);

  const closeInfoCard = (restoreFocus = true) => {
    const id = openStepId;
    setOpenStepId(null);
    if (restoreFocus && id) {
      window.requestAnimationFrame(() => rowBtnRefs.current.get(id)?.focus());
    }
  };

  const toggleFold = (nextFolded: boolean) => {
    setFolded(nextFolded);
    setOpenStepId(null);
    window.requestAnimationFrame(() => {
      if (nextFolded) foldedBarRef.current?.focus();
      else foldBtnRef.current?.focus();
    });
  };

  const currentLabel =
    current?.label ??
    (state === "waiting" && ask?.title
      ? ask.title
      : runningStep?.label ??
        (state === "finished"
          ? outcome?.note || "Run complete"
          : state === "failed"
            ? error || "Run failed"
            : state === "paused"
              ? "Paused"
              : state === "cancelled"
                ? "Cancelled"
                : "Ready"));

  const regionName = `${agent.name}, ${STATE_LABEL[state]}, ${currentLabel}`;

  const stripSteps = useMemo(() => {
    return steps
      .filter((s) => s.state === "done" || s.state === "failed" || s.state === "running")
      .map((s) => {
        const ms =
          s.took !== undefined
            ? s.took
            : s.state === "running" && s.since !== undefined
              ? Math.max(400, now - s.since)
              : 1000;
        return { step: s, ms: Math.max(200, ms) };
      });
  }, [steps, now]);

  const totalStripMs = stripSteps.reduce((acc, item) => acc + item.ms, 0) || 1;
  const stripAriaLabel = stripSteps.length
    ? stripSteps.map((s) => `${s.step.label}: ${formatDurationMs(s.ms)}`).join(", ")
    : "No recorded steps";

  const onRootKeyDown = (e: KeyboardEvent<HTMLElement>) => {
    if (openStepId && e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      closeInfoCard(true);
      return;
    }
    if (state === "waiting") {
      const targetTag = (e.target as HTMLElement)?.tagName;
      if (e.key === "Enter" && targetTag !== "BUTTON" && onAllow) {
        e.preventDefault();
        onAllow();
      } else if (e.key === "Escape" && onDecline) {
        e.preventDefault();
        onDecline();
      }
    }
  };

  const onStepListKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (!stepListRef.current) return;
    if (e.key === "ArrowDown") {
      e.preventDefault();
      stepListRef.current.scrollBy({ top: 32, behavior: "smooth" });
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      stepListRef.current.scrollBy({ top: -32, behavior: "smooth" });
    }
  };

  const hasTrayControls =
    (state === "waiting" && (onAllow || onDecline)) ||
    (state === "running" && (onPause || onCancel)) ||
    (state === "paused" && (onResume || onCancel)) ||
    (state === "failed" && onRetry) ||
    Boolean(onOpenLog);

  const initialLetter = (agent.name || "A").trim().charAt(0).toUpperCase() || "A";

  if (folded) {
    return (
      <>
        <style href="ui-agent-monitor" precedence="default">
          {css}
        </style>
        <button
          ref={foldedBarRef}
          type="button"
          className={["ui-am-folded", className].filter(Boolean).join(" ")}
          data-state={state}
          aria-label={regionName}
          onClick={() => toggleFold(false)}
        >
          <span className="ui-am__mark" aria-hidden="true">
            {agent.mark ?? <span className="ui-am__initial">{initialLetter}</span>}
          </span>
          <span className="ui-am-folded__name">{agent.name}</span>
          <span className="ui-am__pill" data-state={state}>
            {state === "running" && <span className="ui-am__dot" aria-hidden="true" />}
            {STATE_LABEL[state]}
          </span>
          <span className="ui-am-folded__cur" dir="auto">
            {currentLabel}
          </span>
          {elapsedMs !== null && (
            <span className="ui-am__clock" aria-label={`Elapsed time ${formatClock(elapsedMs)}`}>
              {formatClock(elapsedMs)}
            </span>
          )}
          <span className="ui-am__chev" aria-hidden="true">
            <ChevronDownIcon />
          </span>
        </button>
      </>
    );
  }

  return (
    <section
      className={["ui-am", className].filter(Boolean).join(" ")}
      data-state={state}
      aria-label={regionName}
      onKeyDown={onRootKeyDown}
    >
      <style href="ui-agent-monitor" precedence="default">
        {css}
      </style>

      <div className="ui-am__card">
        <header className="ui-am__head">
          <div className="ui-am__who">
            <span className="ui-am__mark" aria-hidden="true">
              {agent.mark ?? <span className="ui-am__initial">{initialLetter}</span>}
            </span>
            <div className="ui-am__who-text">
              <span className="ui-am__name">{agent.name}</span>
              {agent.role && <span className="ui-am__role">{agent.role}</span>}
            </div>
          </div>

          <div className="ui-am__head-right">
            {cost !== undefined && (
              <span
                className={["ui-am__cost", state === "running" && "ui-am__shimmer"].filter(Boolean).join(" ")}
                data-text={formatCost(cost)}
                aria-label={`Cost ${spokenCost(cost)}`}
              >
                {formatCost(cost)}
              </span>
            )}
            <span className="ui-am__pill" data-state={state}>
              {state === "running" && <span className="ui-am__dot" aria-hidden="true" />}
              {STATE_LABEL[state]}
            </span>
            <button
              ref={foldBtnRef}
              type="button"
              className="ui-am__fold"
              aria-label="Fold away"
              title="Fold away"
              onClick={() => toggleFold(true)}
            >
              <ChevronUpIcon />
            </button>
          </div>
        </header>

        {/* Well: current step, waiting ask, outcome or failure */}
        <div className="ui-am__well" data-state={state}>
          {state === "waiting" && ask ? (
            <div className="ui-am__ask">
              <div className="ui-am__ask-top">
                {ask.icon && (
                  <span className="ui-am__step-icon" aria-hidden="true">
                    {ask.icon}
                  </span>
                )}
                <span className="ui-am__ask-title" dir="auto">
                  {ask.title}
                </span>
              </div>
              {ask.command && (
                <code className="ui-am__cmd" title={ask.command}>
                  {ask.command}
                </code>
              )}
            </div>
          ) : state === "finished" ? (
            <div className="ui-am__outcome">
              <div className="ui-am__well-row">
                <span className="ui-am__ok-icon" aria-hidden="true">
                  <CheckIcon />
                </span>
                <span className="ui-am__well-label">
                  {elapsedMs !== null ? `Finished in ${formatClock(elapsedMs)}` : "Finished"}
                </span>
                {steps.length > 0 && (
                  <span className="ui-am__step-count">
                    {doneCount}/{steps.length}
                  </span>
                )}
              </div>
              {outcome && (
                <div className="ui-am__outcome-meta">
                  {outcome.added !== undefined && <span className="ui-am__add">+{outcome.added}</span>}
                  {outcome.removed !== undefined && <span className="ui-am__rem">−{outcome.removed}</span>}
                  {outcome.files !== undefined && (
                    <span>
                      {outcome.files} {outcome.files === 1 ? "file" : "files"}
                    </span>
                  )}
                  {outcome.note && (
                    <span className="ui-am__outcome-note" dir="auto" title={outcome.note}>
                      {outcome.note}
                    </span>
                  )}
                </div>
              )}
            </div>
          ) : state === "failed" ? (
            <div className="ui-am__error">
              <span className="ui-am__err-icon" aria-hidden="true">
                <ErrorIcon />
              </span>
              <span className="ui-am__error-text" dir="auto">
                {error || "The run stopped with an error."}
              </span>
            </div>
          ) : (
            <div className="ui-am__well-row">
              <span className="ui-am__step-icon" aria-hidden="true">
                {current?.icon ?? runningStep?.icon ?? <KindGlyph kind={current?.kind ?? runningStep?.kind ?? "think"} />}
              </span>
              <span
                className={["ui-am__well-label", state === "running" && "ui-am__shimmer"].filter(Boolean).join(" ")}
                data-text={currentLabel}
                dir="auto"
                title={currentLabel}
              >
                {currentLabel}
              </span>
              {steps.length > 0 && (
                <span className="ui-am__step-count">
                  {doneCount}/{steps.length}
                </span>
              )}
              {elapsedMs !== null && (
                <span className="ui-am__clock" aria-label={`Elapsed time ${formatClock(elapsedMs)}`}>
                  {formatClock(elapsedMs)}
                </span>
              )}
            </div>
          )}
        </div>

        {/* Time strip */}
        {stripSteps.length > 0 && (
          <div className="ui-am__strip-wrap">
            <div className="ui-am__strip" role="img" aria-label={stripAriaLabel}>
              {stripSteps.map(({ step, ms }) => {
                const pct = Math.max(4, (ms / totalStripMs) * 100);
                const selected = openStepId === step.id;
                return (
                  <button
                    key={step.id}
                    type="button"
                    tabIndex={-1}
                    className="ui-am__seg"
                    data-step-state={step.state}
                    data-paused={state === "paused" || undefined}
                    data-selected={selected || undefined}
                    style={{ flexGrow: pct }}
                    title={`${step.label} · ${formatDurationMs(ms)}`}
                    onClick={() => setOpenStepId((cur) => (cur === step.id ? null : step.id))}
                  />
                );
              })}
            </div>
          </div>
        )}

        {/* Finished steps list (3 rows tall, scrollable) */}
        {finishedSteps.length > 0 && (
          <div
            ref={stepListRef}
            className="ui-am__steps"
            tabIndex={finishedSteps.length > 3 ? 0 : undefined}
            role="list"
            aria-label="Finished steps"
            onKeyDown={onStepListKeyDown}
          >
            {finishedSteps.map((step) => {
              const isSelected = openStepId === step.id;
              return (
                <div key={step.id} role="listitem" className="ui-am__step-item">
                  <button
                    ref={(el) => {
                      if (el) rowBtnRefs.current.set(step.id, el);
                      else rowBtnRefs.current.delete(step.id);
                    }}
                    type="button"
                    className="ui-am__step-row"
                    aria-expanded={isSelected}
                    aria-controls={isSelected ? `${uid}-info` : undefined}
                    data-selected={isSelected || undefined}
                    data-step-state={step.state}
                    onClick={() => setOpenStepId((cur) => (cur === step.id ? null : step.id))}
                  >
                    <span className="ui-am__step-icon" aria-hidden="true">
                      {step.icon ?? <KindGlyph kind={step.kind ?? "run"} />}
                    </span>
                    <span className="ui-am__step-label" dir="auto" title={step.label}>
                      {step.label}
                    </span>
                    {step.took !== undefined && (
                      <span className="ui-am__step-took" aria-label={`Took ${formatDurationMs(step.took)}`}>
                        {formatDurationMs(step.took)}
                      </span>
                    )}
                  </button>
                </div>
              );
            })}
          </div>
        )}

        {/* Inspectable step info dialog */}
        {activeStep && (
          <div
            ref={infoDialogRef}
            id={`${uid}-info`}
            className="ui-am__info"
            role="dialog"
            aria-label={activeStep.tool || activeStep.label}
          >
            <div className="ui-am__info-head">
              <span className="ui-am__info-tool">{activeStep.tool || activeStep.label}</span>
              <button
                ref={infoCloseRef}
                type="button"
                className="ui-am__info-close"
                aria-label="Close step details"
                onClick={() => closeInfoCard(true)}
              >
                ×
              </button>
            </div>
            {activeStep.detail && (
              <p className="ui-am__info-detail" dir="auto">
                {activeStep.detail}
              </p>
            )}
            {activeStep.output && (
              <pre className="ui-am__info-output">
                <code>{activeStep.output}</code>
              </pre>
            )}
            {!activeStep.detail && !activeStep.output && (
              <p className="ui-am__info-detail">
                {activeStep.label}
                {activeStep.took !== undefined ? ` · ${formatDurationMs(activeStep.took)}` : ""}
              </p>
            )}
          </div>
        )}
      </div>

      {/* Controls on the gray tray */}
      {hasTrayControls && (
        <footer className="ui-am__tray">
          <div className="ui-am__tray-left">
            {state === "waiting" && (
              <>
                {onAllow && (
                  <button type="button" className="ui-am__btn ui-am__btn--primary" onClick={onAllow}>
                    Allow
                  </button>
                )}
                {onDecline && (
                  <button type="button" className="ui-am__btn" onClick={onDecline}>
                    Decline
                  </button>
                )}
              </>
            )}
            {state === "running" && (
              <>
                {onPause && (
                  <button type="button" className="ui-am__btn" onClick={onPause}>
                    Pause
                  </button>
                )}
                {onCancel && (
                  <button type="button" className="ui-am__btn" onClick={onCancel}>
                    Cancel
                  </button>
                )}
              </>
            )}
            {state === "paused" && (
              <>
                {onResume && (
                  <button type="button" className="ui-am__btn ui-am__btn--primary" onClick={onResume}>
                    Resume
                  </button>
                )}
                {onCancel && (
                  <button type="button" className="ui-am__btn" onClick={onCancel}>
                    Cancel
                  </button>
                )}
              </>
            )}
            {state === "failed" && onRetry && (
              <button type="button" className="ui-am__btn ui-am__btn--primary" onClick={onRetry}>
                Retry
              </button>
            )}
          </div>
          {onOpenLog && (
            <button type="button" className="ui-am__log-btn" onClick={onOpenLog}>
              Log ↗
            </button>
          )}
        </footer>
      )}
    </section>
  );
}

function KindGlyph({ kind }: { kind: AgentRunStepKind }) {
  switch (kind) {
    case "read":
      return (
        <svg viewBox="0 0 16 16" width="13" height="13">
          <path d="M3 2.5h7l3 3v8H3z" fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinejoin="round" />
          <path d="M5.5 7.5h5M5.5 10h3.5" fill="none" stroke="currentColor" strokeWidth="1.3" strokeLinecap="round" />
        </svg>
      );
    case "search":
      return (
        <svg viewBox="0 0 16 16" width="13" height="13">
          <circle cx="7" cy="7" r="4.2" fill="none" stroke="currentColor" strokeWidth="1.4" />
          <path d="m10.3 10.3 3 3" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />
        </svg>
      );
    case "edit":
      return (
        <svg viewBox="0 0 16 16" width="13" height="13">
          <path d="m10.8 3.2 2 2-7.3 7.3-2.5.5.5-2.5z" fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinejoin="round" />
        </svg>
      );
    case "web":
      return (
        <svg viewBox="0 0 16 16" width="13" height="13">
          <circle cx="8" cy="8" r="5.5" fill="none" stroke="currentColor" strokeWidth="1.4" />
          <path d="M2.7 8h10.6M8 2.5c1.6 1.5 1.6 9.5 0 11M8 2.5c-1.6 1.5-1.6 9.5 0 11" fill="none" stroke="currentColor" strokeWidth="1.2" />
        </svg>
      );
    case "think":
      return (
        <svg viewBox="0 0 16 16" width="13" height="13">
          <circle cx="8" cy="8" r="2.2" fill="currentColor" />
          <path d="M8 2v2M8 12v2M2 8h2M12 8h2" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" />
        </svg>
      );
    default:
      return (
        <svg viewBox="0 0 16 16" width="13" height="13">
          <path d="m4 4.5 3.5 3.5L4 11.5M8.5 11.5h3.5" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
        </svg>
      );
  }
}

const CheckIcon = () => (
  <svg viewBox="0 0 16 16" width="14" height="14">
    <path d="M3.5 8.4 6.6 11.3 12.5 4.9" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" />
  </svg>
);

const ErrorIcon = () => (
  <svg viewBox="0 0 16 16" width="14" height="14">
    <circle cx="8" cy="8" r="6" fill="none" stroke="currentColor" strokeWidth="1.5" />
    <path d="M8 5v3.4M8 10.9v.1" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" />
  </svg>
);

const ChevronUpIcon = () => (
  <svg viewBox="0 0 16 16" width="13" height="13">
    <path d="M4.5 9.75 8 6.25l3.5 3.5" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
  </svg>
);

const ChevronDownIcon = () => (
  <svg viewBox="0 0 16 16" width="13" height="13">
    <path d="M4.5 6.25 8 9.75l3.5-3.5" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
  </svg>
);

const css = /* css */ `
.ui-am,
.ui-am-folded {
  --ui-am-tray: var(--aui-subtle, #f0f0f2);
  --ui-am-card: var(--aui-surface, #ffffff);
  --ui-am-well: #f7f7f8;
  --ui-am-line: var(--aui-border, #e6e6e9);
  --ui-am-ink: var(--aui-ink, #171717);
  --ui-am-muted: var(--aui-muted, #71717a);
  --ui-am-faint: #a1a1aa;
  --ui-am-blue: #2563eb;
  --ui-am-blue-bg: color-mix(in srgb, var(--ui-am-blue) 12%, transparent);
  --ui-am-amber: #d97706;
  --ui-am-amber-bg: color-mix(in srgb, var(--ui-am-amber) 14%, transparent);
  --ui-am-green: var(--aui-success, #16a34a);
  --ui-am-green-bg: color-mix(in srgb, var(--ui-am-green) 12%, transparent);
  --ui-am-red: var(--aui-danger, #dc2626);
  --ui-am-red-bg: color-mix(in srgb, var(--ui-am-red) 12%, transparent);
  --ui-am-focus: var(--aui-focus, rgba(0, 96, 226, 0.7));
  --ui-am-font: var(--aui-font, "Inter", ui-sans-serif, system-ui, -apple-system, "Segoe UI", Roboto, sans-serif);
  --ui-am-mono: var(--aui-font-mono, ui-monospace, "SF Mono", Menlo, monospace);
  box-sizing: border-box;
  font-family: var(--ui-am-font);
  color: var(--ui-am-ink);
  -webkit-font-smoothing: antialiased;
}
.ui-am *, .ui-am *::before, .ui-am *::after { box-sizing: border-box; }

.ui-am {
  width: 100%;
  background: var(--ui-am-tray);
  padding: 5px;
  border-radius: calc(var(--aui-radius-lg, 14px) + 4px);
}
.ui-am__card {
  position: relative;
  background: var(--ui-am-card);
  border: 1px solid var(--ui-am-line);
  border-radius: var(--aui-radius-lg, 14px);
  box-shadow: var(--aui-shadow-card, 0 1px 2px rgba(0, 0, 0, 0.05));
  overflow: hidden;
}

.ui-am-folded {
  width: 100%;
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 8px 12px;
  border-radius: 12px;
  border: 1px solid var(--ui-am-line);
  background: var(--ui-am-card);
  cursor: pointer;
  text-align: start;
  font-size: 12.5px;
  box-shadow: var(--aui-shadow-card, 0 1px 2px rgba(0, 0, 0, 0.05));
}
.ui-am-folded:hover { background: var(--ui-am-well); }
.ui-am-folded__name { font-weight: 600; white-space: nowrap; }
.ui-am-folded__cur {
  flex: 1;
  min-width: 0;
  color: var(--ui-am-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.ui-am__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 10px 12px;
}
.ui-am__who {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}
.ui-am__mark {
  width: 22px;
  height: 22px;
  border-radius: 6px;
  background: var(--ui-am-well);
  border: 1px solid var(--ui-am-line);
  display: grid;
  place-items: center;
  flex: none;
}
.ui-am__mark svg { width: 14px; height: 14px; }
.ui-am__initial { font-size: 11px; font-weight: 650; color: var(--ui-am-ink); }
.ui-am__who-text {
  display: flex;
  flex-direction: column;
  min-width: 0;
  line-height: 1.25;
}
.ui-am__name {
  font-size: 12.5px;
  font-weight: 600;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.ui-am__role {
  font-size: 11px;
  color: var(--ui-am-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.ui-am__head-right {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  flex: none;
}
.ui-am__cost {
  position: relative;
  font-family: var(--ui-am-mono);
  font-size: 11.5px;
  font-variant-numeric: tabular-nums;
  color: var(--ui-am-muted);
}
.ui-am__pill {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 20px;
  padding: 0 7px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 550;
  background: var(--ui-am-well);
  color: var(--ui-am-muted);
  white-space: nowrap;
}
.ui-am__pill[data-state="running"] { background: var(--ui-am-blue-bg); color: var(--ui-am-blue); }
.ui-am__pill[data-state="waiting"] { background: var(--ui-am-amber-bg); color: var(--ui-am-amber); }
.ui-am__pill[data-state="finished"] { background: var(--ui-am-green-bg); color: var(--ui-am-green); }
.ui-am__pill[data-state="failed"] { background: var(--ui-am-red-bg); color: var(--ui-am-red); }
.ui-am__dot {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: currentColor;
  animation: ui-am-pulse 1.4s ease-in-out infinite;
}

.ui-am__fold {
  width: 22px;
  height: 22px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--ui-am-muted);
  display: grid;
  place-items: center;
  cursor: pointer;
}
.ui-am__fold:hover { background: var(--ui-am-well); color: var(--ui-am-ink); }
.ui-am__chev { color: var(--ui-am-muted); display: inline-flex; }

.ui-am__well {
  margin: 0 10px 10px;
  padding: 9px 10px;
  border-radius: 9px;
  background: var(--ui-am-well);
  border: 1px solid var(--ui-am-line);
}
.ui-am__well[data-state="waiting"] {
  border-color: color-mix(in srgb, var(--ui-am-amber) 36%, var(--ui-am-line));
}
.ui-am__well[data-state="failed"] {
  border-color: color-mix(in srgb, var(--ui-am-red) 34%, var(--ui-am-line));
}
.ui-am__well-row {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}
.ui-am__step-icon {
  width: 15px;
  height: 15px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: var(--ui-am-muted);
  flex: none;
}
.ui-am__step-icon svg { width: 14px; height: 14px; }
.ui-am__well-label {
  position: relative;
  flex: 1;
  min-width: 0;
  font-size: 12.5px;
  font-weight: 500;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.ui-am__step-count,
.ui-am__clock {
  font-family: var(--ui-am-mono);
  font-size: 11px;
  font-variant-numeric: tabular-nums;
  color: var(--ui-am-muted);
  flex: none;
}
.ui-am__shimmer::after {
  content: attr(data-text);
  position: absolute;
  inset: 0;
  color: transparent;
  background: linear-gradient(90deg, transparent 35%, rgba(255, 255, 255, 0.85) 50%, transparent 65%) 100% 0 / 300% 100% no-repeat;
  -webkit-background-clip: text;
  background-clip: text;
  animation: ui-am-sweep 1.8s linear infinite;
  pointer-events: none;
}

.ui-am__ask { display: flex; flex-direction: column; gap: 6px; }
.ui-am__ask-top { display: flex; align-items: center; gap: 7px; }
.ui-am__ask-title { font-size: 12.5px; font-weight: 550; }
.ui-am__cmd {
  display: block;
  padding: 6px 8px;
  border-radius: 6px;
  background: var(--ui-am-card);
  border: 1px solid var(--ui-am-line);
  font-family: var(--ui-am-mono);
  font-size: 11.5px;
  color: var(--ui-am-ink);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.ui-am__outcome { display: flex; flex-direction: column; gap: 4px; }
.ui-am__ok-icon { color: var(--ui-am-green); display: inline-flex; flex: none; }
.ui-am__outcome-meta {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  padding-inline-start: 22px;
  font-size: 11.5px;
  color: var(--ui-am-muted);
  font-family: var(--ui-am-mono);
}
.ui-am__add { color: var(--ui-am-green); }
.ui-am__rem { color: var(--ui-am-red); }
.ui-am__outcome-note {
  font-family: var(--ui-am-font);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.ui-am__error { display: flex; align-items: flex-start; gap: 7px; color: var(--ui-am-red); font-size: 12.5px; }
.ui-am__err-icon { display: inline-flex; margin-top: 1px; flex: none; }
.ui-am__error-text { min-width: 0; overflow-wrap: anywhere; }

/* Time strip */
.ui-am__strip-wrap { padding: 0 10px 8px; }
.ui-am__strip {
  display: flex;
  gap: 2px;
  height: 6px;
  border-radius: 999px;
  overflow: hidden;
  background: var(--ui-am-well);
}
.ui-am__seg {
  border: 0;
  padding: 0;
  min-width: 4px;
  height: 100%;
  border-radius: 2px;
  background: color-mix(in srgb, var(--ui-am-ink) 28%, transparent);
  cursor: pointer;
  transition: opacity 140ms ease;
}
.ui-am__seg[data-step-state="running"] {
  background: var(--ui-am-blue);
  animation: ui-am-pulse 1.5s ease-in-out infinite;
}
.ui-am__seg[data-paused] { animation: none; }
.ui-am__seg[data-step-state="failed"] { background: var(--ui-am-red); }
.ui-am__seg[data-selected] { opacity: 1; background: var(--ui-am-ink); }
.ui-am__seg:hover { opacity: 0.85; }

/* Finished step rows */
.ui-am__steps {
  max-height: 92px;
  overflow-y: auto;
  border-top: 1px solid var(--ui-am-line);
  padding: 4px 6px;
  display: flex;
  flex-direction: column;
  gap: 1px;
}
.ui-am__step-item { list-style: none; }
.ui-am__step-row {
  width: 100%;
  height: 28px;
  padding: 0 6px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--ui-am-muted);
  display: flex;
  align-items: center;
  gap: 7px;
  cursor: pointer;
  font: inherit;
  font-size: 12px;
  text-align: start;
}
.ui-am__step-row:hover,
.ui-am__step-row[data-selected] {
  background: var(--ui-am-well);
  color: var(--ui-am-ink);
}
.ui-am__step-row[data-step-state="failed"] .ui-am__step-label { color: var(--ui-am-red); }
.ui-am__step-label {
  flex: 1;
  min-width: 0;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.ui-am__step-took {
  font-family: var(--ui-am-mono);
  font-size: 11px;
  color: var(--ui-am-faint);
  flex: none;
}

/* Info card dialog */
.ui-am__info {
  margin: 0 10px 10px;
  padding: 10px;
  border-radius: 9px;
  background: var(--ui-am-well);
  border: 1px solid var(--ui-am-line);
  display: flex;
  flex-direction: column;
  gap: 6px;
}
.ui-am__info-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.ui-am__info-tool {
  font-family: var(--ui-am-mono);
  font-size: 11.5px;
  font-weight: 600;
  color: var(--ui-am-ink);
}
.ui-am__info-close {
  width: 20px;
  height: 20px;
  border: 0;
  border-radius: 5px;
  background: transparent;
  color: var(--ui-am-muted);
  cursor: pointer;
  font-size: 14px;
  line-height: 1;
}
.ui-am__info-close:hover { background: var(--ui-am-card); color: var(--ui-am-ink); }
.ui-am__info-detail { margin: 0; font-size: 12px; color: var(--ui-am-muted); line-height: 1.45; }
.ui-am__info-output {
  margin: 0;
  padding: 7px 8px;
  border-radius: 6px;
  background: var(--ui-am-card);
  border: 1px solid var(--ui-am-line);
  font-family: var(--ui-am-mono);
  font-size: 11px;
  color: var(--ui-am-ink);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  max-height: 120px;
  overflow-y: auto;
}

/* Tray footer */
.ui-am__tray {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 6px 6px 2px;
}
.ui-am__tray-left { display: flex; align-items: center; gap: 6px; }
.ui-am__btn {
  height: 26px;
  padding: 0 10px;
  border-radius: 7px;
  border: 1px solid var(--ui-am-line);
  background: var(--ui-am-card);
  color: var(--ui-am-ink);
  font: inherit;
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
}
.ui-am__btn:hover { background: var(--ui-am-well); }
.ui-am__btn--primary {
  background: #171717;
  border-color: #171717;
  color: #ffffff;
}
.ui-am__btn--primary:hover { background: #2c2c30; }
.ui-am__log-btn {
  border: 0;
  padding: 2px 6px;
  border-radius: 6px;
  background: transparent;
  color: var(--ui-am-muted);
  font: inherit;
  font-size: 12px;
  cursor: pointer;
}
.ui-am__log-btn:hover { color: var(--ui-am-ink); }

.ui-am button:focus-visible,
.ui-am__steps:focus-visible,
.ui-am-folded:focus-visible {
  outline: 2px solid var(--ui-am-focus);
  outline-offset: 2px;
}

@keyframes ui-am-pulse {
  0%, 100% { opacity: 1; }
  50% { opacity: 0.4; }
}
@keyframes ui-am-sweep { from { background-position: 100% 0; } to { background-position: 0% 0; } }

@media (prefers-reduced-motion: reduce) {
  .ui-am__dot, .ui-am__seg, .ui-am__shimmer::after { animation: none !important; }
}

:where(.dark, [data-theme="dark"]) .ui-am,
:where(.dark, [data-theme="dark"]) .ui-am-folded {
  --ui-am-tray: var(--aui-subtle, #141416);
  --ui-am-card: var(--aui-surface, #1d1d21);
  --ui-am-well: #151518;
  --ui-am-line: var(--aui-border, rgba(255, 255, 255, 0.09));
  --ui-am-ink: var(--aui-ink, #ededef);
  --ui-am-muted: var(--aui-muted, #9898a2);
  --ui-am-faint: #6c6c75;
  --ui-am-blue: #6c8cff;
  --ui-am-amber: #fbbf24;
  --ui-am-green: #4ade80;
  --ui-am-red: #f87171;
  --ui-am-focus: var(--aui-focus, rgba(77, 141, 255, 0.8));
}
:where(.dark, [data-theme="dark"]) .ui-am__btn--primary {
  background: #f4f4f5;
  border-color: #f4f4f5;
  color: #121213;
}
:where(.dark, [data-theme="dark"]) .ui-am__btn--primary:hover { background: #ffffff; }
`;
