"use client";

import { useEffect, useId, useMemo, useRef, useState, type ReactNode } from "react";

/*
 * Agent Trail – the steps an agent works through, as one quiet trail, in a single self-contained file.
 * Done steps carry a check and their duration; the running step branches into live sub-steps with a
 * flowing light; approval gates wait with a dashed orange ring and inline Approve / Decline actions.
 * The styles are injected below, so no extra files are needed.
 */

export type TrailStepState = "done" | "running" | "pending" | "waiting" | "failed" | "declined";

export type TrailSubstepState = "done" | "running" | "pending";

export type TrailSubstep = {
  id?: string;
  title: string;
  state?: TrailSubstepState;
  detail?: string;
};

export type TrailStep = {
  id: string;
  title: string;
  state: TrailStepState;
  duration?: number | string;
  status?: string;
  startedAt?: number;
  gate?: boolean;
  tool?: { logo: ReactNode; name: string };
  substeps?: TrailSubstep[];
  ask?: string;
};

export type AgentTrailLabels = {
  title: string;
  running: string;
  approval: string;
  waiting: string;
  failed: string;
  declined: string;
  done: string;
  pending: string;
  empty: string;
  untitled: string;
  earlier: (n: number) => string;
  more: (n: number) => string;
  fewer: string;
  approve: string;
  decline: string;
};

export type AgentTrailProps = {
  steps: TrailStep[];
  title?: string;
  agent?: { name: string; logo?: ReactNode };
  expanded?: string[];
  onExpandedChange?: (ids: string[]) => void;
  onApprove?: (step: TrailStep) => void;
  onDecline?: (step: TrailStep) => void;
  labels?: Partial<AgentTrailLabels>;
  className?: string;
};

const DEFAULT_LABELS: AgentTrailLabels = {
  title: "Agent progress",
  running: "Working",
  approval: "Approval",
  waiting: "Needs you",
  failed: "Failed",
  declined: "Declined",
  done: "Done",
  pending: "Pending",
  empty: "No steps yet",
  untitled: "Untitled step",
  earlier: (n) => `+${n} earlier`,
  more: (n) => `+${n} more`,
  fewer: "Show fewer",
  approve: "Approve",
  decline: "Decline",
};

function formatDuration(value: number | string | undefined): string {
  if (value === undefined) return "";
  if (typeof value === "string") return value;
  if (!Number.isFinite(value) || value < 0) return "";
  if (value < 1000) return "<1s";
  const sec = Math.floor(value / 1000);
  if (sec < 60) return `${sec}s`;
  const min = Math.floor(sec / 60);
  if (min < 60) return sec % 60 === 0 ? `${min}m` : `${min}m ${sec % 60}s`;
  const hr = Math.floor(min / 60);
  if (hr < 24) return min % 60 === 0 ? `${hr}h` : `${hr}h ${min % 60}m`;
  const days = Math.floor(hr / 24);
  return hr % 24 === 0 ? `${days}d` : `${days}d ${hr % 24}h`;
}

function formatDetailMiddle(detail: string, maxLen = 22): string {
  if (detail.length <= maxLen) return detail;
  const keepStart = Math.max(4, Math.floor((maxLen - 1) * 0.3));
  const keepEnd = Math.max(8, maxLen - 1 - keepStart);
  return `${detail.slice(0, keepStart)}…${detail.slice(-keepEnd)}`;
}

function useLiveElapsed(active: boolean, startedAt?: number): number | null {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!active || startedAt === undefined) return;
    setNow(Date.now());
    const id = window.setInterval(() => setNow(Date.now()), 500);
    return () => window.clearInterval(id);
  }, [active, startedAt]);
  if (!active || startedAt === undefined) return null;
  return Math.max(0, now - startedAt);
}

export function AgentTrail({
  steps,
  title,
  agent,
  expanded: expandedProp,
  onExpandedChange,
  onApprove,
  onDecline,
  labels: labelsProp,
  className,
}: AgentTrailProps) {
  const uid = useId();
  const labels: AgentTrailLabels = useMemo(() => ({ ...DEFAULT_LABELS, ...labelsProp }), [labelsProp]);

  const [internalExpanded, setInternalExpanded] = useState<string[]>(() =>
    steps.filter((s) => s.state === "running" && s.substeps && s.substeps.length > 0).map((s) => s.id),
  );
  const [unfoldedSubs, setUnfoldedSubs] = useState<Record<string, boolean>>({});
  const [openGateId, setOpenGateId] = useState<string | null>(null);
  const [announcement, setAnnouncement] = useState("");

  const prevStatesRef = useRef<Map<string, TrailStepState>>(new Map());
  const prevHasSubsRef = useRef<Map<string, boolean>>(new Map());
  const rowRefs = useRef<Map<string, HTMLElement>>(new Map());
  const approveBtnRefs = useRef<Map<string, HTMLButtonElement>>(new Map());
  const needsYouBtnRefs = useRef<Map<string, HTMLButtonElement>>(new Map());

  const expandedIds = expandedProp ?? internalExpanded;
  const expandedSet = useMemo(() => new Set(expandedIds), [expandedIds]);

  const setExpandedIds = (next: string[]) => {
    if (expandedProp === undefined) {
      setInternalExpanded(next);
    }
    onExpandedChange?.(next);
  };

  // Auto-open newly running steps (uncontrolled), announce transitions, and preserve focus if substeps vanish.
  useEffect(() => {
    const prevStates = prevStatesRef.current;
    const prevHasSubs = prevHasSubsRef.current;
    let newlyRunning: string[] = [];
    let latestMsg = "";

    for (const s of steps) {
      const prev = prevStates.get(s.id);
      const stepTitle = s.title?.trim() || labels.untitled;
      if (prev && prev !== s.state) {
        if (s.state === "done") latestMsg = `${stepTitle} – ${labels.done}`;
        else if (s.state === "failed") latestMsg = `${stepTitle} – ${labels.failed}`;
        else if (s.state === "waiting") latestMsg = `${stepTitle} – ${labels.waiting}`;
        else if (s.state === "running" && s.substeps && s.substeps.length > 0) newlyRunning.push(s.id);
      }
      const hadSubs = prevHasSubs.get(s.id) ?? false;
      const hasSubs = Boolean(s.substeps && s.substeps.length > 0);
      if (hadSubs && !hasSubs) {
        const el = rowRefs.current.get(s.id);
        if (el && document.activeElement === document.body) {
          el.focus();
        }
      }
      prevStates.set(s.id, s.state);
      prevHasSubs.set(s.id, hasSubs);
    }

    if (latestMsg) setAnnouncement(latestMsg);
    if (expandedProp === undefined && newlyRunning.length > 0) {
      setInternalExpanded((cur) => Array.from(new Set([...cur, ...newlyRunning])));
    }
  }, [steps, expandedProp, labels.done, labels.failed, labels.untitled, labels.waiting]);

  // Focus Approve button when gate answer panel opens.
  useEffect(() => {
    if (!openGateId) return;
    const btn = approveBtnRefs.current.get(openGateId);
    if (btn) btn.focus();
  }, [openGateId]);

  const toggleExpanded = (id: string) => {
    const next = new Set(expandedSet);
    if (next.has(id)) next.delete(id);
    else next.add(id);
    setExpandedIds(Array.from(next));
  };

  const doneCount = steps.filter((s) => s.state === "done").length;
  const listLabel = title?.trim() || labels.title;
  const canDecide = Boolean(onApprove || onDecline);

  return (
    <section className={["ui-at", className].filter(Boolean).join(" ")} aria-label={listLabel}>
      <style href="ui-agent-trail" precedence="default">
        {css}
      </style>
      <span className="ui-at__sr" role="status" aria-live="polite">
        {announcement}
      </span>

      {(title || agent) && (
        <header className="ui-at__head">
          <div className="ui-at__head-left">
            {title && (
              <span className="ui-at__title" dir="auto" title={title}>
                {title}
              </span>
            )}
          </div>
          <div className="ui-at__head-right">
            {agent && (
              <span className="ui-at__agent" title={agent.name}>
                {agent.logo && (
                  <span className="ui-at__agent-logo" aria-hidden="true">
                    {agent.logo}
                  </span>
                )}
                <span className="ui-at__agent-name">{agent.name}</span>
              </span>
            )}
            <span
              className="ui-at__count"
              dir="ltr"
              aria-label={`${doneCount} of ${steps.length} steps done`}
            >
              {doneCount}/{steps.length}
            </span>
          </div>
        </header>
      )}

      {steps.length === 0 ? (
        <p className="ui-at__empty">{labels.empty}</p>
      ) : (
        <ol className="ui-at__list" aria-label={listLabel}>
          {steps.map((step, index) => {
            const isLast = index === steps.length - 1;
            const hasSubs = Boolean(step.substeps && step.substeps.length > 0);
            const isOpen = hasSubs && expandedSet.has(step.id);
            const stepTitle = step.title?.trim() || labels.untitled;
            const gateOpen = openGateId === step.id && step.state === "waiting";
            const railLit = step.state === "done" || step.state === "running";

            return (
              <TrailStepRow
                key={step.id}
                uid={uid}
                step={step}
                stepTitle={stepTitle}
                isLast={isLast}
                hasSubs={hasSubs}
                isOpen={isOpen}
                railLit={railLit}
                canDecide={canDecide}
                gateOpen={gateOpen}
                unfolded={Boolean(unfoldedSubs[step.id])}
                labels={labels}
                onToggleExpand={() => toggleExpanded(step.id)}
                onToggleUnfold={() =>
                  setUnfoldedSubs((cur) => ({ ...cur, [step.id]: !cur[step.id] }))
                }
                onOpenGate={() => setOpenGateId((cur) => (cur === step.id ? null : step.id))}
                onCloseGate={() => {
                  setOpenGateId(null);
                  window.requestAnimationFrame(() => needsYouBtnRefs.current.get(step.id)?.focus());
                }}
                onApprove={() => {
                  setOpenGateId(null);
                  onApprove?.(step);
                }}
                onDecline={() => {
                  setOpenGateId(null);
                  onDecline?.(step);
                }}
                registerRow={(el) => {
                  if (el) rowRefs.current.set(step.id, el);
                  else rowRefs.current.delete(step.id);
                }}
                registerApproveBtn={(el) => {
                  if (el) approveBtnRefs.current.set(step.id, el);
                  else approveBtnRefs.current.delete(step.id);
                }}
                registerNeedsYouBtn={(el) => {
                  if (el) needsYouBtnRefs.current.set(step.id, el);
                  else needsYouBtnRefs.current.delete(step.id);
                }}
              />
            );
          })}
        </ol>
      )}
    </section>
  );
}

type TrailStepRowProps = {
  uid: string;
  step: TrailStep;
  stepTitle: string;
  isLast: boolean;
  hasSubs: boolean;
  isOpen: boolean;
  railLit: boolean;
  canDecide: boolean;
  gateOpen: boolean;
  unfolded: boolean;
  labels: AgentTrailLabels;
  onToggleExpand: () => void;
  onToggleUnfold: () => void;
  onOpenGate: () => void;
  onCloseGate: () => void;
  onApprove: () => void;
  onDecline: () => void;
  registerRow: (el: HTMLElement | null) => void;
  registerApproveBtn: (el: HTMLButtonElement | null) => void;
  registerNeedsYouBtn: (el: HTMLButtonElement | null) => void;
};

function TrailStepRow({
  uid,
  step,
  stepTitle,
  isLast,
  hasSubs,
  isOpen,
  railLit,
  canDecide,
  gateOpen,
  unfolded,
  labels,
  onToggleExpand,
  onToggleUnfold,
  onOpenGate,
  onCloseGate,
  onApprove,
  onDecline,
  registerRow,
  registerApproveBtn,
  registerNeedsYouBtn,
}: TrailStepRowProps) {
  const liveMs = useLiveElapsed(step.state === "running", step.startedAt);
  const doneTime = step.state === "done" ? formatDuration(step.duration) : "";
  const liveTime = liveMs !== null ? formatDuration(liveMs) : "";
  const subsId = `${uid}-sub-${step.id}`;

  const stateWord =
    step.state === "done"
      ? labels.done
      : step.state === "running"
        ? step.status || labels.running
        : step.state === "waiting"
          ? labels.waiting
          : step.state === "failed"
            ? labels.failed
            : step.state === "declined"
              ? labels.declined
              : step.gate
                ? labels.approval
                : labels.pending;

  const ariaLabel = [stepTitle, stateWord, doneTime || liveTime].filter(Boolean).join(" – ");

  const substeps = step.substeps ?? [];
  const foldInfo = useMemo(() => {
    if (substeps.length <= 6 || unfolded) {
      return { visible: substeps.map((sub, idx) => ({ sub, idx })), earlier: 0, more: 0, canFoldBack: substeps.length > 6 && unfolded };
    }
    let focusIdx = substeps.findIndex((s) => s.state === "running");
    if (focusIdx < 0) {
      let lastDone = -1;
      substeps.forEach((s, i) => {
        if ((s.state ?? "done") === "done") lastDone = i;
      });
      focusIdx = lastDone >= 0 ? lastDone : 0;
    }
    const windowSize = 5;
    let start = Math.max(0, Math.min(focusIdx - 2, substeps.length - windowSize));
    let end = Math.min(substeps.length, start + windowSize);
    start = Math.max(0, end - windowSize);
    return {
      visible: substeps.slice(start, end).map((sub, i) => ({ sub, idx: start + i })),
      earlier: start,
      more: substeps.length - end,
      canFoldBack: false,
    };
  }, [substeps, unfolded]);

  const activeSubIdx = useMemo(() => {
    const runningIdx = substeps.findIndex((s) => s.state === "running");
    if (runningIdx >= 0) return runningIdx;
    let lastDone = -1;
    substeps.forEach((s, i) => {
      if ((s.state ?? "done") === "done") lastDone = i;
    });
    return lastDone;
  }, [substeps]);

  const rightContent = (() => {
    if (step.state === "done") {
      return doneTime ? (
        <span className="ui-at__time" dir="ltr">
          {doneTime}
        </span>
      ) : null;
    }
    if (step.state === "running") {
      const statusText = step.status || labels.running;
      return (
        <span className="ui-at__meta" dir="ltr">
          <span className="ui-at__shimmer" data-text={statusText}>
            {statusText}
          </span>
          {liveTime && <span className="ui-at__time">{liveTime}</span>}
        </span>
      );
    }
    if (step.state === "waiting") {
      if (canDecide) {
        return (
          <button
            ref={registerNeedsYouBtn}
            type="button"
            className="ui-at__pill ui-at__pill--waiting ui-at__pill--btn"
            aria-expanded={gateOpen}
            dir="ltr"
            onClick={(e) => {
              e.stopPropagation();
              onOpenGate();
            }}
          >
            {labels.waiting}
          </button>
        );
      }
      return (
        <span className="ui-at__pill ui-at__pill--waiting" dir="ltr">
          {labels.waiting}
        </span>
      );
    }
    if (step.state === "failed") {
      return (
        <span className="ui-at__pill ui-at__pill--failed" dir="ltr">
          {labels.failed}
        </span>
      );
    }
    if (step.state === "declined") {
      return (
        <span className="ui-at__pill ui-at__pill--declined" dir="ltr">
          {labels.declined}
        </span>
      );
    }
    if (step.gate) {
      return (
        <span className="ui-at__pill ui-at__pill--gate" dir="ltr">
          {labels.approval}
        </span>
      );
    }
    return null;
  })();

  const titleInner = (
    <>
      <span className="ui-at__node-col" aria-hidden="true">
        <StepIndicator state={step.state} gate={step.gate} />
      </span>
      <span className="ui-at__step-main">
        {step.tool && (
          <span className="ui-at__tool" title={step.tool.name} aria-hidden="true">
            {step.tool.logo}
          </span>
        )}
        <span className="ui-at__step-title" dir="auto" title={stepTitle}>
          {stepTitle}
        </span>
        {hasSubs && (
          <span className="ui-at__chev" aria-hidden="true">
            <ChevronIcon />
          </span>
        )}
      </span>
    </>
  );

  return (
    <li
      className="ui-at__item"
      data-state={step.state}
      data-gate={step.gate || undefined}
      data-open={isOpen || undefined}
      data-last={isLast || undefined}
      data-lit={railLit || undefined}
      aria-current={step.state === "running" ? "step" : undefined}
    >
      {!isLast && <span className="ui-at__rail" aria-hidden="true" />}

      <div className="ui-at__row-wrap">
        {hasSubs ? (
          <button
            ref={(el) => registerRow(el)}
            type="button"
            className="ui-at__row ui-at__row--btn"
            aria-expanded={isOpen}
            aria-controls={subsId}
            aria-label={ariaLabel}
            onClick={onToggleExpand}
          >
            {titleInner}
            <span className="ui-at__right" aria-hidden="true">
              {rightContent}
            </span>
          </button>
        ) : (
          <div
            ref={(el) => registerRow(el)}
            tabIndex={-1}
            className="ui-at__row"
            aria-label={ariaLabel}
          >
            {titleInner}
            <span className="ui-at__right">{rightContent}</span>
          </div>
        )}
      </div>

      {gateOpen && (
        <div
          className="ui-at__gate-panel"
          role="region"
          aria-label={step.ask || stepTitle}
          onKeyDown={(e) => {
            if (e.key === "Escape") {
              e.stopPropagation();
              onCloseGate();
            }
          }}
        >
          {step.ask && (
            <p className="ui-at__gate-ask" dir="auto">
              {step.ask}
            </p>
          )}
          <div className="ui-at__gate-actions">
            {onApprove && (
              <button
                ref={registerApproveBtn}
                type="button"
                className="ui-at__btn ui-at__btn--primary"
                onClick={onApprove}
              >
                {labels.approve}
              </button>
            )}
            {onDecline && (
              <button type="button" className="ui-at__btn" onClick={onDecline}>
                {labels.decline}
              </button>
            )}
          </div>
        </div>
      )}

      {hasSubs && (
        <div className="ui-at__subs-wrap" id={subsId} inert={!isOpen}>
          <div className="ui-at__subs-clip">
            <ul className="ui-at__subs">
              {foldInfo.earlier > 0 && (
                <li className="ui-at__sub ui-at__sub--fold">
                  <span className="ui-at__sub-dot ui-at__sub-dot--muted" aria-hidden="true" />
                  <button type="button" className="ui-at__fold-btn" onClick={onToggleUnfold}>
                    {labels.earlier(foldInfo.earlier)}
                  </button>
                </li>
              )}

              {foldInfo.visible.map(({ sub, idx }) => {
                const subState = sub.state ?? "done";
                const isLit = idx <= activeSubIdx;
                return (
                  <li
                    key={sub.id ?? `${step.id}-${idx}`}
                    className="ui-at__sub"
                    data-sub-state={subState}
                    data-lit={isLit || undefined}
                    aria-current={subState === "running" ? "step" : undefined}
                  >
                    <span className="ui-at__sub-dot" aria-hidden="true">
                      {subState === "running" && <span className="ui-at__sub-pulse" />}
                    </span>
                    <span className="ui-at__sub-title" dir="auto" title={sub.title}>
                      {sub.title}
                    </span>
                    {sub.detail && (
                      <span className="ui-at__sub-detail" dir="ltr" title={sub.detail}>
                        {formatDetailMiddle(sub.detail)}
                      </span>
                    )}
                  </li>
                );
              })}

              {foldInfo.more > 0 && (
                <li className="ui-at__sub ui-at__sub--fold">
                  <span className="ui-at__sub-dot ui-at__sub-dot--muted" aria-hidden="true" />
                  <button type="button" className="ui-at__fold-btn" onClick={onToggleUnfold}>
                    {labels.more(foldInfo.more)}
                  </button>
                </li>
              )}

              {foldInfo.canFoldBack && (
                <li className="ui-at__sub ui-at__sub--fold">
                  <span className="ui-at__sub-dot ui-at__sub-dot--muted" aria-hidden="true" />
                  <button type="button" className="ui-at__fold-btn" onClick={onToggleUnfold}>
                    {labels.fewer}
                  </button>
                </li>
              )}
            </ul>
          </div>
        </div>
      )}
    </li>
  );
}

function StepIndicator({ state, gate }: { state: TrailStepState; gate?: boolean }) {
  if (state === "done") {
    return (
      <span className="ui-at__ind ui-at__ind--done">
        <svg viewBox="0 0 16 16" width="12" height="12">
          <path d="M3.5 8.4 6.6 11.3 12.5 4.9" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" />
        </svg>
      </span>
    );
  }
  if (state === "running") {
    return (
      <span className="ui-at__ind ui-at__ind--running">
        <svg className="ui-at__spin" viewBox="0 0 16 16" width="16" height="16">
          <circle cx="8" cy="8" r="5.5" fill="none" stroke="currentColor" strokeWidth="1.7" opacity="0.22" />
          <path d="M8 2.5A5.5 5.5 0 0 1 13.5 8" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" />
        </svg>
      </span>
    );
  }
  if (state === "waiting") {
    return (
      <span className="ui-at__ind ui-at__ind--waiting">
        <svg viewBox="0 0 16 16" width="10" height="10">
          <rect x="4.5" y="3.5" width="2.3" height="9" rx="0.9" fill="currentColor" />
          <rect x="9.2" y="3.5" width="2.3" height="9" rx="0.9" fill="currentColor" />
        </svg>
      </span>
    );
  }
  if (state === "failed") {
    return (
      <span className="ui-at__ind ui-at__ind--failed">
        <svg viewBox="0 0 16 16" width="11" height="11">
          <path d="M4.5 4.5 11.5 11.5M11.5 4.5 4.5 11.5" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" />
        </svg>
      </span>
    );
  }
  if (state === "declined") {
    return (
      <span className="ui-at__ind ui-at__ind--declined">
        <svg viewBox="0 0 16 16" width="11" height="11">
          <path d="M4 8h8" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" />
        </svg>
      </span>
    );
  }
  if (gate) {
    return (
      <span className="ui-at__ind ui-at__ind--gate">
        <svg viewBox="0 0 16 16" width="16" height="16">
          <circle cx="8" cy="8" r="5.5" fill="none" stroke="currentColor" strokeWidth="1.5" strokeDasharray="2.4 2.2" />
        </svg>
      </span>
    );
  }
  return <span className="ui-at__ind ui-at__ind--pending" />;
}

function ChevronIcon() {
  return (
    <svg viewBox="0 0 16 16" width="12" height="12">
      <path d="M4.5 6.25 8 9.75l3.5-3.5" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  );
}

const css = /* css */ `
.ui-at {
  --ui-at-bg: var(--aui-surface, #ffffff);
  --ui-at-subtle: var(--aui-subtle, #f7f7f8);
  --ui-at-line: var(--aui-border, #e7e7e7);
  --ui-at-rail: #e2e2e5;
  --ui-at-rail-lit: #171717;
  --ui-at-ink: var(--aui-ink, #171717);
  --ui-at-text: var(--aui-ink, #3f3f46);
  --ui-at-muted: var(--aui-muted, #71717a);
  --ui-at-faint: #a1a1aa;
  --ui-at-accent: #2563eb;
  --ui-at-done: var(--aui-success, #16a34a);
  --ui-at-done-bg: color-mix(in srgb, var(--ui-at-done) 12%, transparent);
  --ui-at-warn: #ea580c;
  --ui-at-warn-bg: color-mix(in srgb, var(--ui-at-warn) 12%, transparent);
  --ui-at-red: var(--aui-danger, #dc2626);
  --ui-at-red-bg: color-mix(in srgb, var(--ui-at-red) 12%, transparent);
  --ui-at-focus: var(--aui-focus, rgba(0, 96, 226, 0.7));
  --ui-at-ease: var(--aui-ease, cubic-bezier(0.22, 1, 0.36, 1));
  --ui-at-font: var(--aui-font, "Inter", ui-sans-serif, system-ui, -apple-system, "Segoe UI", Roboto, sans-serif);
  --ui-at-mono: var(--aui-font-mono, ui-monospace, "SF Mono", Menlo, monospace);
  --ui-at-step-h: 32px;
  --ui-at-sub-h: 24px;
  box-sizing: border-box;
  width: 100%;
  background: var(--ui-at-bg);
  border: 1px solid var(--ui-at-line);
  border-radius: var(--aui-radius-lg, 14px);
  box-shadow: var(--aui-shadow-card, 0 1px 2px rgba(0, 0, 0, 0.04));
  color: var(--ui-at-ink);
  font-family: var(--ui-at-font);
  font-size: 13px;
  line-height: 1.4;
  -webkit-font-smoothing: antialiased;
}
.ui-at *, .ui-at *::before, .ui-at *::after { box-sizing: border-box; }
.ui-at__sr {
  position: absolute;
  width: 1px;
  height: 1px;
  overflow: hidden;
  clip-path: inset(50%);
  white-space: nowrap;
}

.ui-at__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 11px 14px;
  border-bottom: 1px solid var(--ui-at-line);
}
.ui-at__head-left { min-width: 0; flex: 1; }
.ui-at__title {
  display: block;
  font-size: 13px;
  font-weight: 600;
  color: var(--ui-at-ink);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.ui-at__head-right {
  display: inline-flex;
  align-items: center;
  gap: 10px;
  flex: none;
}
.ui-at__agent {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  color: var(--ui-at-muted);
  font-size: 12px;
}
.ui-at__agent-logo {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 14px;
  height: 14px;
  flex: none;
}
.ui-at__agent-logo svg { width: 14px; height: 14px; }
.ui-at__count {
  font-family: var(--ui-at-mono);
  font-size: 11.5px;
  font-variant-numeric: tabular-nums;
  color: var(--ui-at-muted);
}

.ui-at__empty {
  margin: 0;
  padding: 16px 14px;
  color: var(--ui-at-muted);
  font-size: 12.5px;
}

.ui-at__list {
  list-style: none;
  margin: 0;
  padding: 8px 10px;
  display: flex;
  flex-direction: column;
}

.ui-at__item {
  position: relative;
  display: flex;
  flex-direction: column;
}

.ui-at__rail {
  position: absolute;
  inset-inline-start: 14px;
  top: calc(var(--ui-at-step-h) / 2 + 8px);
  bottom: calc(-1 * var(--ui-at-step-h) / 2 + 8px);
  width: 1.5px;
  background: var(--ui-at-rail);
  pointer-events: none;
}
.ui-at__item[data-lit] > .ui-at__rail {
  background: var(--ui-at-rail-lit);
  opacity: 0.28;
}

.ui-at__row-wrap { position: relative; }
.ui-at__row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  width: 100%;
  height: var(--ui-at-step-h);
  padding: 0 6px;
  border: 0;
  border-radius: 8px;
  background: transparent;
  color: inherit;
  font: inherit;
  text-align: start;
}
.ui-at__row--btn {
  cursor: pointer;
  transition: background-color 140ms ease;
}
.ui-at__row--btn:hover { background: var(--ui-at-subtle); }
.ui-at__row--btn:focus-visible,
.ui-at__pill--btn:focus-visible,
.ui-at__fold-btn:focus-visible,
.ui-at__btn:focus-visible {
  outline: 2px solid var(--ui-at-focus);
  outline-offset: 2px;
}

.ui-at__node-col {
  width: 18px;
  height: 18px;
  border-radius: 999px;
  background: var(--ui-at-bg);
  display: grid;
  place-items: center;
  flex: none;
  position: relative;
  z-index: 1;
}

.ui-at__ind {
  display: grid;
  place-items: center;
  width: 16px;
  height: 16px;
  border-radius: 999px;
}
.ui-at__ind--done {
  background: var(--ui-at-done-bg);
  color: var(--ui-at-done);
}
.ui-at__ind--running {
  color: var(--ui-at-accent);
}
.ui-at__spin { animation: ui-at-spin 850ms linear infinite; }
.ui-at__ind--waiting {
  background: var(--ui-at-warn);
  color: #ffffff;
}
.ui-at__ind--failed {
  background: var(--ui-at-red-bg);
  color: var(--ui-at-red);
}
.ui-at__ind--declined {
  background: var(--ui-at-subtle);
  color: var(--ui-at-muted);
}
.ui-at__ind--gate {
  color: var(--ui-at-warn);
}
.ui-at__ind--pending {
  width: 8px;
  height: 8px;
  background: var(--ui-at-bg);
  border: 1.5px solid var(--ui-at-faint);
}

.ui-at__step-main {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  flex: 1 1 60%;
  min-width: 0;
}
.ui-at__tool {
  width: 14px;
  height: 14px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex: none;
  color: var(--ui-at-muted);
}
.ui-at__tool svg { width: 14px; height: 14px; }
.ui-at__item[data-state="pending"] .ui-at__tool { opacity: 0.45; }

.ui-at__step-title {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 13px;
  font-weight: 450;
  color: var(--ui-at-ink);
}
.ui-at__item[data-state="pending"] .ui-at__step-title { color: var(--ui-at-muted); }
.ui-at__item[data-state="running"] .ui-at__step-title { font-weight: 550; }
.ui-at__item[data-state="declined"] .ui-at__step-title {
  color: var(--ui-at-muted);
  text-decoration: line-through;
}

.ui-at__chev {
  display: inline-flex;
  color: var(--ui-at-faint);
  transition: transform 240ms var(--ui-at-ease);
  flex: none;
}
.ui-at__item[data-open] .ui-at__chev { transform: rotate(180deg); }

.ui-at__right {
  display: inline-flex;
  align-items: center;
  justify-content: flex-end;
  max-width: 40%;
  flex: none;
  gap: 6px;
}
.ui-at__meta {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}
.ui-at__time {
  font-family: var(--ui-at-mono);
  font-size: 11.5px;
  font-variant-numeric: tabular-nums;
  color: var(--ui-at-muted);
  white-space: nowrap;
}
.ui-at__shimmer {
  position: relative;
  font-size: 12px;
  font-weight: 500;
  color: var(--ui-at-accent);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.ui-at__shimmer::after {
  content: attr(data-text);
  position: absolute;
  inset: 0;
  color: transparent;
  background: linear-gradient(90deg, transparent 35%, rgba(255, 255, 255, 0.85) 50%, transparent 65%) 100% 0 / 300% 100% no-repeat;
  -webkit-background-clip: text;
  background-clip: text;
  animation: ui-at-sweep 1.8s linear infinite;
  pointer-events: none;
}

.ui-at__pill {
  display: inline-flex;
  align-items: center;
  height: 20px;
  padding: 0 7px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 550;
  line-height: 1;
  white-space: nowrap;
  border: 0;
}
.ui-at__pill--waiting {
  background: var(--ui-at-warn-bg);
  color: var(--ui-at-warn);
}
.ui-at__pill--btn {
  cursor: pointer;
  transition: filter 140ms ease, transform 120ms ease;
}
.ui-at__pill--btn:hover { filter: brightness(0.95); }
.ui-at__pill--btn:active { transform: scale(0.97); }
.ui-at__pill--gate {
  background: transparent;
  box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--ui-at-warn) 35%, transparent);
  color: var(--ui-at-warn);
}
.ui-at__pill--failed {
  background: var(--ui-at-red-bg);
  color: var(--ui-at-red);
}
.ui-at__pill--declined {
  background: var(--ui-at-subtle);
  color: var(--ui-at-muted);
}

/* Inline gate approval panel */
.ui-at__gate-panel {
  margin: 4px 6px 8px 30px;
  padding: 10px 12px;
  border-radius: 10px;
  background: var(--ui-at-subtle);
  border: 1px solid color-mix(in srgb, var(--ui-at-warn) 28%, var(--ui-at-line));
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.ui-at__gate-ask {
  margin: 0;
  font-size: 12.5px;
  line-height: 1.45;
  color: var(--ui-at-text);
}
.ui-at__gate-actions {
  display: flex;
  align-items: center;
  gap: 6px;
}
.ui-at__btn {
  height: 26px;
  padding: 0 10px;
  border-radius: 7px;
  border: 1px solid var(--ui-at-line);
  background: var(--ui-at-bg);
  color: var(--ui-at-ink);
  font: inherit;
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  transition: background-color 140ms ease;
}
.ui-at__btn:hover { background: var(--ui-at-subtle); }
.ui-at__btn--primary {
  border-color: #171717;
  background: #171717;
  color: #ffffff;
}
.ui-at__btn--primary:hover { background: #2d2d30; }

/* Substeps with curved branch rail */
.ui-at__subs-wrap {
  display: grid;
  grid-template-rows: 0fr;
  opacity: 0;
  transition: grid-template-rows 280ms var(--ui-at-ease), opacity 200ms ease;
}
.ui-at__item[data-open] > .ui-at__subs-wrap {
  grid-template-rows: 1fr;
  opacity: 1;
}
.ui-at__subs-clip { min-height: 0; overflow: hidden; }
.ui-at__subs {
  position: relative;
  list-style: none;
  margin: 2px 0 6px;
  padding: 0 6px 0 32px;
  display: flex;
  flex-direction: column;
}
.ui-at__subs::before {
  content: "";
  position: absolute;
  inset-inline-start: 14px;
  top: -4px;
  bottom: 12px;
  width: 12px;
  border-inline-start: 1.5px solid var(--ui-at-rail);
  border-bottom-left-radius: 8px;
  pointer-events: none;
}
:dir(rtl) .ui-at__subs::before {
  border-bottom-left-radius: 0;
  border-bottom-right-radius: 8px;
}

.ui-at__sub {
  position: relative;
  display: flex;
  align-items: center;
  gap: 8px;
  height: var(--ui-at-sub-h);
  min-width: 0;
  font-size: 12px;
  color: var(--ui-at-muted);
}
.ui-at__sub[data-sub-state="running"] {
  color: var(--ui-at-ink);
  font-weight: 500;
}
.ui-at__sub-dot {
  position: relative;
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: var(--ui-at-faint);
  flex: none;
}
.ui-at__sub[data-lit] .ui-at__sub-dot { background: var(--ui-at-done); }
.ui-at__sub[data-sub-state="running"] .ui-at__sub-dot { background: var(--ui-at-accent); }
.ui-at__sub-dot--muted { background: transparent; border: 1px dashed var(--ui-at-faint); }
.ui-at__sub-pulse {
  position: absolute;
  inset: -3px;
  border-radius: 999px;
  border: 1.5px solid var(--ui-at-accent);
  animation: ui-at-pulse 1.5s ease-out infinite;
}
.ui-at__sub-title {
  flex: 1 1 auto;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.ui-at__sub-detail {
  flex: none;
  max-width: 48%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-family: var(--ui-at-mono);
  font-size: 11px;
  color: var(--ui-at-faint);
}
.ui-at__fold-btn {
  border: 0;
  padding: 0 4px;
  margin-inline-start: -4px;
  border-radius: 5px;
  background: transparent;
  color: var(--ui-at-muted);
  font: inherit;
  font-size: 11.5px;
  cursor: pointer;
}
.ui-at__fold-btn:hover { color: var(--ui-at-ink); }

@media (pointer: coarse) {
  .ui-at {
    --ui-at-step-h: 40px;
    --ui-at-sub-h: 28px;
  }
}

@keyframes ui-at-spin { to { transform: rotate(360deg); } }
@keyframes ui-at-sweep { from { background-position: 100% 0; } to { background-position: 0% 0; } }
@keyframes ui-at-pulse {
  0% { transform: scale(0.8); opacity: 0.7; }
  100% { transform: scale(2.1); opacity: 0; }
}

@media (prefers-reduced-motion: reduce) {
  .ui-at__spin, .ui-at__shimmer::after, .ui-at__sub-pulse { animation: none !important; }
  .ui-at__subs-wrap, .ui-at__chev { transition: none !important; }
}

:where(.dark, [data-theme="dark"]) .ui-at {
  --ui-at-bg: var(--aui-surface, #18181b);
  --ui-at-subtle: var(--aui-subtle, #202024);
  --ui-at-line: var(--aui-border, rgba(255, 255, 255, 0.09));
  --ui-at-rail: rgba(255, 255, 255, 0.12);
  --ui-at-rail-lit: #ededef;
  --ui-at-ink: var(--aui-ink, #ededef);
  --ui-at-text: #d4d4d8;
  --ui-at-muted: var(--aui-muted, #9898a2);
  --ui-at-faint: #6c6c75;
  --ui-at-accent: #6c8cff;
  --ui-at-done: #4ade80;
  --ui-at-warn: #fb923c;
  --ui-at-red: #f87171;
  --ui-at-focus: var(--aui-focus, rgba(77, 141, 255, 0.8));
}
:where(.dark, [data-theme="dark"]) .ui-at__btn--primary {
  background: #f4f4f5;
  border-color: #f4f4f5;
  color: #121213;
}
:where(.dark, [data-theme="dark"]) .ui-at__btn--primary:hover { background: #ffffff; }
`;
