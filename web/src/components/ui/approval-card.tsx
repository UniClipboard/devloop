"use client";

import { useCallback, useEffect, useId, useRef, useState, type KeyboardEvent, type ReactNode } from "react";

/*
 * Approval Card – an agent asks before it acts, in a single self-contained file.
 * Risk badge, structured details/preview, Approve & Deny with ⌘↵ / Esc shortcuts, pausing countdown,
 * async pending spinner, and a smooth morph into a compact resolved row.
 * The styles are injected below, so no extra files are needed.
 */

export type ApprovalRisk = "low" | "medium" | "high";
export type ApprovalStatus = "pending" | "approved" | "denied";

export type ApprovalDetail = {
  label: string;
  value: ReactNode;
};

export type ApprovalCardProps = {
  title: string;
  description?: ReactNode;
  risk?: ApprovalRisk;
  icon?: ReactNode;
  details?: ApprovalDetail[];
  preview?: ReactNode;
  children?: ReactNode;
  status?: ApprovalStatus;
  defaultStatus?: ApprovalStatus;
  onApprove?: (opts: { always: boolean }) => void | Promise<unknown>;
  onDeny?: (opts: { reason: "user" | "timeout" }) => void | Promise<unknown>;
  onEdit?: () => void;
  expiresIn?: number;
  onExpire?: () => void;
  allowAlways?: boolean;
  alwaysLabel?: string;
  approveLabel?: string;
  denyLabel?: string;
  editLabel?: string;
  shortcuts?: boolean;
  label?: ReactNode;
  actions?: "tray" | "card";
  className?: string;
};

function formatCountdown(sec: number): string {
  const s = Math.max(0, Math.ceil(sec));
  const m = Math.floor(s / 60);
  const rem = s % 60;
  return `${m}:${String(rem).padStart(2, "0")}`;
}

function isMacPlatform(): boolean {
  if (typeof navigator === "undefined") return false;
  return /mac|iphone|ipad/i.test(navigator.platform || navigator.userAgent);
}

export function ApprovalCard({
  title,
  description,
  risk,
  icon,
  details,
  preview,
  children,
  status: statusProp,
  defaultStatus = "pending",
  onApprove,
  onDeny,
  onEdit,
  expiresIn,
  onExpire,
  allowAlways = true,
  alwaysLabel = "Always allow this action",
  approveLabel = "Approve",
  denyLabel = "Deny",
  editLabel = "Edit",
  shortcuts = true,
  label,
  actions = "tray",
  className,
}: ApprovalCardProps) {
  const uid = useId();
  const [internalStatus, setInternalStatus] = useState<ApprovalStatus>(defaultStatus);
  const status = statusProp ?? internalStatus;

  const [always, setAlways] = useState(false);
  const [busyAction, setBusyAction] = useState<"approve" | "deny" | null>(null);
  const [remaining, setRemaining] = useState<number | null>(() =>
    expiresIn !== undefined && expiresIn > 0 ? expiresIn : null,
  );
  const [paused, setPaused] = useState(false);
  const [resolvedTime, setResolvedTime] = useState<string>("");
  const [announcement, setAnnouncement] = useState("");

  const rootRef = useRef<HTMLDivElement>(null);
  const resolvedRef = useRef<HTMLDivElement>(null);
  const prevStatusRef = useRef<ApprovalStatus>(status);
  const expiredFiredRef = useRef(false);
  const isMac = isMacPlatform();

  // Reset countdown & flags when status returns to pending or expiresIn changes.
  useEffect(() => {
    if (status === "pending") {
      expiredFiredRef.current = false;
      setRemaining(expiresIn !== undefined && expiresIn > 0 ? expiresIn : null);
      setAlways(false);
    }
  }, [status, expiresIn]);

  // Announce resolution & move focus to resolved row if focus was inside the card.
  useEffect(() => {
    const prev = prevStatusRef.current;
    prevStatusRef.current = status;
    if (prev === "pending" && status !== "pending") {
      const timeStr = new Date().toLocaleTimeString("en-US", { hour: "numeric", minute: "2-digit" });
      setResolvedTime(timeStr);
      setAnnouncement(`${status === "approved" ? "Approved" : "Denied"}: ${title}`);
      if (rootRef.current && rootRef.current.contains(document.activeElement)) {
        window.requestAnimationFrame(() => resolvedRef.current?.focus());
      }
    }
  }, [status, title]);

  const setResolved = useCallback(
    (next: ApprovalStatus) => {
      if (statusProp === undefined) {
        setInternalStatus(next);
      }
    },
    [statusProp],
  );

  const handleApprove = useCallback(async () => {
    if (status !== "pending" || busyAction) return;
    try {
      const res = onApprove?.({ always });
      if (res && typeof (res as Promise<unknown>).then === "function") {
        setBusyAction("approve");
        await res;
      }
      setResolved("approved");
    } catch {
      // Rejection keeps the request pending so the operator can retry.
    } finally {
      setBusyAction(null);
    }
  }, [status, busyAction, onApprove, always, setResolved]);

  const handleDeny = useCallback(
    async (reason: "user" | "timeout") => {
      if (status !== "pending" || busyAction) return;
      try {
        const res = onDeny?.({ reason });
        if (res && typeof (res as Promise<unknown>).then === "function") {
          setBusyAction("deny");
          await res;
        }
        setResolved("denied");
      } catch {
        // Rejection keeps the request pending.
      } finally {
        setBusyAction(null);
      }
    },
    [status, busyAction, onDeny, setResolved],
  );

  // Countdown timer: ticks every second while pending, unpaused, and not busy.
  useEffect(() => {
    if (status !== "pending" || remaining === null || paused || busyAction) return;
    if (remaining <= 0) {
      if (!expiredFiredRef.current) {
        expiredFiredRef.current = true;
        onExpire?.();
        void handleDeny("timeout");
      }
      return;
    }
    const id = window.setTimeout(() => {
      setRemaining((r) => (r !== null ? Math.max(0, r - 1) : null));
    }, 1000);
    return () => window.clearTimeout(id);
  }, [status, remaining, paused, busyAction, onExpire, handleDeny]);

  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (status !== "pending" || busyAction) return;
    if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
      e.preventDefault();
      e.stopPropagation();
      void handleApprove();
    } else if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      void handleDeny("user");
    }
  };

  const titleId = `${uid}-title`;
  const descId = description ? `${uid}-desc` : undefined;
  const expiryId = remaining !== null && status === "pending" ? `${uid}-exp` : undefined;
  const describedBy = [descId, expiryId].filter(Boolean).join(" ") || undefined;

  const previewNode = preview ?? children;
  const urgent = remaining !== null && remaining <= 10;

  const actionsBlock = (
    <div className="ui-ac__actions" data-placement={actions}>
      {remaining !== null && (
        <span className="ui-ac__expiry" data-urgent={urgent || undefined} aria-hidden="true">
          Expires in {formatCountdown(remaining)}
        </span>
      )}
      <div className="ui-ac__btns">
        {onEdit && (
          <button
            type="button"
            className="ui-ac__btn ui-ac__btn--ghost"
            aria-disabled={Boolean(busyAction) || undefined}
            onClick={() => !busyAction && onEdit()}
          >
            {editLabel}
          </button>
        )}
        <button
          type="button"
          className="ui-ac__btn"
          aria-disabled={Boolean(busyAction) || undefined}
          aria-keyshortcuts="Escape"
          onClick={() => void handleDeny("user")}
        >
          {busyAction === "deny" && <Spinner />}
          <span>{denyLabel}</span>
          {shortcuts && (
            <kbd className="ui-ac__kbd" aria-hidden="true">
              Esc
            </kbd>
          )}
        </button>
        <button
          type="button"
          className="ui-ac__btn ui-ac__btn--primary"
          aria-disabled={Boolean(busyAction) || undefined}
          aria-keyshortcuts={isMac ? "Meta+Enter" : "Control+Enter"}
          onClick={() => void handleApprove()}
        >
          {busyAction === "approve" && <Spinner />}
          <span>{approveLabel}</span>
          {shortcuts && (
            <kbd className="ui-ac__kbd ui-ac__kbd--inv" aria-hidden="true">
              {isMac ? "⌘↵" : "Ctrl↵"}
            </kbd>
          )}
        </button>
      </div>
    </div>
  );

  return (
    <div
      ref={rootRef}
      className={["ui-ac", className].filter(Boolean).join(" ")}
      data-status={status}
      data-actions={actions}
      role="group"
      aria-labelledby={titleId}
      aria-describedby={describedBy}
      aria-busy={Boolean(busyAction) || undefined}
      onMouseEnter={() => setPaused(true)}
      onMouseLeave={() => setPaused(false)}
      onFocus={() => setPaused(true)}
      onBlur={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget as Node | null)) {
          setPaused(false);
        }
      }}
      onKeyDown={onKeyDown}
    >
      <style href="ui-approval-card" precedence="default">
        {css}
      </style>

      <span className="ui-ac__sr" role="status" aria-live="polite">
        {announcement}
      </span>
      {expiryId && remaining !== null && (
        <span id={expiryId} className="ui-ac__sr">
          Expires in {remaining} seconds unless approved or denied.
        </span>
      )}

      {label && status === "pending" && <div className="ui-ac__tray-label">{label}</div>}

      {status !== "pending" ? (
        <div
          ref={resolvedRef}
          tabIndex={-1}
          className="ui-ac__resolved"
          data-resolved={status}
        >
          <span className="ui-ac__resolved-icon" aria-hidden="true">
            {status === "approved" ? <CheckIcon /> : <CrossIcon />}
          </span>
          <span id={titleId} className="ui-ac__resolved-title" dir="auto" title={title}>
            {title}
          </span>
          <span className="ui-ac__resolved-state">
            {status === "approved" ? "Approved" : "Denied"}
          </span>
          {resolvedTime && <span className="ui-ac__resolved-time">{resolvedTime}</span>}
        </div>
      ) : (
        <>
          <div className="ui-ac__card">
            <header className="ui-ac__head">
              <span className="ui-ac__tile" aria-hidden="true">
                {icon ?? <ShieldIcon />}
              </span>
              <div className="ui-ac__head-text">
                <div id={titleId} className="ui-ac__title" dir="auto" title={title}>
                  {title}
                </div>
                {description && (
                  <div id={descId} className="ui-ac__desc" dir="auto">
                    {description}
                  </div>
                )}
              </div>
              {risk && (
                <span className="ui-ac__risk" data-risk={risk}>
                  <span className="ui-ac__risk-word">{risk.charAt(0).toUpperCase() + risk.slice(1)}</span>
                  <span className="ui-ac__risk-suffix"> risk</span>
                </span>
              )}
            </header>

            {(previewNode || (details && details.length > 0)) && (
              <div className="ui-ac__panel">
                {previewNode && <div className="ui-ac__preview">{previewNode}</div>}
                {details && details.length > 0 && (
                  <dl className="ui-ac__details">
                    {details.map((row, idx) => (
                      <div key={`${row.label}-${idx}`} className="ui-ac__detail-row">
                        <dt className="ui-ac__detail-k">{row.label}</dt>
                        <dd className="ui-ac__detail-v" dir="auto">
                          {row.value}
                        </dd>
                      </div>
                    ))}
                  </dl>
                )}
              </div>
            )}

            {allowAlways && (
              <label className="ui-ac__always">
                <input
                  type="checkbox"
                  checked={always}
                  disabled={Boolean(busyAction)}
                  onChange={(e) => setAlways(e.target.checked)}
                />
                <span>{alwaysLabel}</span>
              </label>
            )}

            {actions === "card" && <div className="ui-ac__card-foot">{actionsBlock}</div>}
          </div>

          {actions === "tray" && <div className="ui-ac__tray-foot">{actionsBlock}</div>}
        </>
      )}
    </div>
  );
}

const ShieldIcon = () => (
  <svg viewBox="0 0 16 16" width="16" height="16">
    <path
      d="M8 1.8 13 3.8v3.9c0 3.2-2.1 5.6-5 6.6-2.9-1-5-3.4-5-6.6V3.8z"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.4"
      strokeLinejoin="round"
    />
  </svg>
);

const CheckIcon = () => (
  <svg viewBox="0 0 16 16" width="14" height="14">
    <path
      d="M3.5 8.4 6.6 11.3 12.5 4.9"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.9"
      strokeLinecap="round"
      strokeLinejoin="round"
    />
  </svg>
);

const CrossIcon = () => (
  <svg viewBox="0 0 16 16" width="13" height="13">
    <path
      d="M4.5 4.5 11.5 11.5M11.5 4.5 4.5 11.5"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.8"
      strokeLinecap="round"
    />
  </svg>
);

const Spinner = () => (
  <svg className="ui-ac__spin" viewBox="0 0 16 16" width="13" height="13" aria-hidden="true">
    <circle cx="8" cy="8" r="5.5" fill="none" stroke="currentColor" strokeWidth="1.7" opacity="0.25" />
    <path d="M8 2.5A5.5 5.5 0 0 1 13.5 8" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" />
  </svg>
);

const css = /* css */ `
.ui-ac {
  --ui-ac-tray: var(--aui-subtle, #f0f0f2);
  --ui-ac-card: var(--aui-surface, #ffffff);
  --ui-ac-well: #f7f7f8;
  --ui-ac-line: var(--aui-border, #e6e6e9);
  --ui-ac-ink: var(--aui-ink, #171717);
  --ui-ac-muted: var(--aui-muted, #71717a);
  --ui-ac-faint: #a1a1aa;
  --ui-ac-amber: #d97706;
  --ui-ac-amber-bg: color-mix(in srgb, var(--ui-ac-amber) 14%, transparent);
  --ui-ac-green: var(--aui-success, #16a34a);
  --ui-ac-green-bg: color-mix(in srgb, var(--ui-ac-green) 12%, transparent);
  --ui-ac-red: var(--aui-danger, #dc2626);
  --ui-ac-red-bg: color-mix(in srgb, var(--ui-ac-red) 12%, transparent);
  --ui-ac-focus: var(--aui-focus, rgba(0, 96, 226, 0.7));
  --ui-ac-ease: var(--aui-ease, cubic-bezier(0.22, 1, 0.36, 1));
  --ui-ac-font: var(--aui-font, "Inter", ui-sans-serif, system-ui, -apple-system, "Segoe UI", Roboto, sans-serif);
  --ui-ac-mono: var(--aui-font-mono, ui-monospace, "SF Mono", Menlo, monospace);
  box-sizing: border-box;
  width: 100%;
  container-type: inline-size;
  background: var(--ui-ac-tray);
  padding: 5px;
  border-radius: calc(var(--aui-radius-lg, 14px) + 4px);
  font-family: var(--ui-ac-font);
  color: var(--ui-ac-ink);
  -webkit-font-smoothing: antialiased;
}
.ui-ac *, .ui-ac *::before, .ui-ac *::after { box-sizing: border-box; }
.ui-ac[data-actions="card"][data-status="pending"] {
  background: transparent;
  padding: 0;
}
.ui-ac__sr {
  position: absolute;
  width: 1px;
  height: 1px;
  overflow: hidden;
  clip-path: inset(50%);
  white-space: nowrap;
}

.ui-ac__tray-label {
  padding: 4px 10px 6px;
  font-family: var(--ui-ac-mono);
  font-size: 11px;
  color: var(--ui-ac-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.ui-ac__card {
  background: var(--ui-ac-card);
  border: 1px solid var(--ui-ac-line);
  border-radius: var(--aui-radius-lg, 14px);
  box-shadow: var(--aui-shadow-card, 0 1px 2px rgba(0, 0, 0, 0.05));
  overflow: hidden;
}

.ui-ac__head {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 12px 14px;
}
.ui-ac__tile {
  width: 32px;
  height: 32px;
  border-radius: 8px;
  background: var(--ui-ac-well);
  border: 1px solid var(--ui-ac-line);
  display: grid;
  place-items: center;
  color: var(--ui-ac-ink);
  flex: none;
}
.ui-ac__tile svg { width: 16px; height: 16px; }
.ui-ac__head-text {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.ui-ac__title {
  font-size: 13.5px;
  font-weight: 600;
  line-height: 1.3;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.ui-ac__desc {
  font-size: 12px;
  color: var(--ui-ac-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.ui-ac__risk {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  height: 21px;
  padding: 0 8px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 550;
  flex: none;
  white-space: nowrap;
}
.ui-ac__risk[data-risk="low"] { background: var(--ui-ac-well); color: var(--ui-ac-muted); }
.ui-ac__risk[data-risk="medium"] { background: var(--ui-ac-amber-bg); color: var(--ui-ac-amber); }
.ui-ac__risk[data-risk="high"] { background: var(--ui-ac-red-bg); color: var(--ui-ac-red); }

.ui-ac__panel {
  margin: 0 12px 12px;
  padding: 10px 12px;
  border-radius: 10px;
  background: var(--ui-ac-well);
  border: 1px solid var(--ui-ac-line);
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.ui-ac__preview { font-size: 12.5px; color: var(--ui-ac-ink); }
.ui-ac__details {
  margin: 0;
  display: flex;
  flex-direction: column;
  gap: 6px;
}
.ui-ac__detail-row {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 12px;
  font-size: 12px;
}
.ui-ac__detail-k { color: var(--ui-ac-muted); flex: none; }
.ui-ac__detail-v {
  margin: 0;
  color: var(--ui-ac-ink);
  font-weight: 500;
  text-align: end;
  min-width: 0;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.ui-ac__always {
  display: flex;
  align-items: center;
  gap: 7px;
  padding: 0 14px 12px;
  font-size: 12px;
  color: var(--ui-ac-muted);
  cursor: pointer;
  user-select: none;
}
.ui-ac__always input {
  width: 14px;
  height: 14px;
  accent-color: var(--ui-ac-ink);
  margin: 0;
}

.ui-ac__card-foot {
  padding: 10px 14px;
  border-top: 1px solid var(--ui-ac-line);
  background: var(--ui-ac-well);
}
.ui-ac__tray-foot {
  padding: 7px 6px 2px;
}

.ui-ac__actions {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  flex-wrap: wrap;
}
.ui-ac__expiry {
  font-family: var(--ui-ac-mono);
  font-size: 11.5px;
  font-variant-numeric: tabular-nums;
  color: var(--ui-ac-muted);
}
.ui-ac__expiry[data-urgent] { color: var(--ui-ac-amber); font-weight: 550; }
.ui-ac__btns {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  margin-inline-start: auto;
}

.ui-ac__btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  height: 30px;
  padding: 0 11px;
  border-radius: 8px;
  border: 1px solid var(--ui-ac-line);
  background: var(--ui-ac-card);
  color: var(--ui-ac-ink);
  font: inherit;
  font-size: 12.5px;
  font-weight: 500;
  cursor: pointer;
  transition: background-color 140ms ease, opacity 140ms ease;
}
.ui-ac__btn:hover { background: var(--ui-ac-well); }
.ui-ac__btn[aria-disabled="true"] { opacity: 0.65; cursor: progress; }
.ui-ac__btn--ghost {
  background: transparent;
  border-color: transparent;
  color: var(--ui-ac-muted);
}
.ui-ac__btn--ghost:hover { background: var(--ui-ac-well); color: var(--ui-ac-ink); }
.ui-ac__btn--primary {
  background: linear-gradient(#323137, #201e25);
  border-color: #0d0d0d;
  color: #ffffff;
}
.ui-ac__btn--primary:hover { background: linear-gradient(#3b3a41, #26242b); }

.ui-ac__kbd {
  font-family: var(--ui-ac-mono);
  font-size: 10.5px;
  padding: 1px 4px;
  border-radius: 4px;
  background: var(--ui-ac-well);
  color: var(--ui-ac-muted);
  border: 1px solid var(--ui-ac-line);
  line-height: 1.2;
}
.ui-ac__kbd--inv {
  background: rgba(255, 255, 255, 0.14);
  border-color: rgba(255, 255, 255, 0.18);
  color: rgba(255, 255, 255, 0.85);
}

/* Resolved morph row */
.ui-ac__resolved {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 9px 12px;
  background: var(--ui-ac-card);
  border: 1px solid var(--ui-ac-line);
  border-radius: var(--aui-radius-lg, 14px);
  animation: ui-ac-in 260ms var(--ui-ac-ease);
}
.ui-ac__resolved:focus-visible,
.ui-ac__btn:focus-visible,
.ui-ac__always input:focus-visible {
  outline: 2px solid var(--ui-ac-focus);
  outline-offset: 2px;
}
.ui-ac__resolved-icon {
  width: 20px;
  height: 20px;
  border-radius: 999px;
  display: grid;
  place-items: center;
  flex: none;
}
.ui-ac__resolved[data-resolved="approved"] .ui-ac__resolved-icon {
  background: var(--ui-ac-green-bg);
  color: var(--ui-ac-green);
}
.ui-ac__resolved[data-resolved="denied"] .ui-ac__resolved-icon {
  background: var(--ui-ac-red-bg);
  color: var(--ui-ac-red);
}
.ui-ac__resolved-title {
  flex: 1;
  min-width: 0;
  font-size: 13px;
  font-weight: 500;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.ui-ac__resolved-state {
  font-size: 12px;
  font-weight: 550;
  flex: none;
}
.ui-ac__resolved[data-resolved="approved"] .ui-ac__resolved-state { color: var(--ui-ac-green); }
.ui-ac__resolved[data-resolved="denied"] .ui-ac__resolved-state { color: var(--ui-ac-muted); }
.ui-ac__resolved-time {
  font-family: var(--ui-ac-mono);
  font-size: 11px;
  color: var(--ui-ac-faint);
  flex: none;
}

.ui-ac__spin { animation: ui-ac-spin 800ms linear infinite; }
@keyframes ui-ac-spin { to { transform: rotate(360deg); } }
@keyframes ui-ac-in { from { opacity: 0; transform: translateY(2px); } }

@container (max-width: 400px) {
  .ui-ac__kbd { display: none; }
  .ui-ac__btns { width: 100%; }
  .ui-ac__btn { flex: 1; }
}
@container (max-width: 340px) {
  .ui-ac__risk-suffix,
  .ui-ac__resolved-time { display: none; }
}
@media (pointer: coarse) {
  .ui-ac__kbd { display: none; }
}
@media (prefers-reduced-motion: reduce) {
  .ui-ac__spin, .ui-ac__resolved { animation: none !important; }
}

:where(.dark, [data-theme="dark"]) .ui-ac {
  --ui-ac-tray: var(--aui-subtle, #141416);
  --ui-ac-card: var(--aui-surface, #1d1d21);
  --ui-ac-well: #151518;
  --ui-ac-line: var(--aui-border, rgba(255, 255, 255, 0.09));
  --ui-ac-ink: var(--aui-ink, #ededef);
  --ui-ac-muted: var(--aui-muted, #9898a2);
  --ui-ac-faint: #6c6c75;
  --ui-ac-amber: #fbbf24;
  --ui-ac-green: #4ade80;
  --ui-ac-red: #f87171;
  --ui-ac-focus: var(--aui-focus, rgba(77, 141, 255, 0.8));
}
:where(.dark, [data-theme="dark"]) .ui-ac__btn--primary {
  background: linear-gradient(#f4f4f5, #e4e4e7);
  border-color: rgba(0, 0, 0, 0.6);
  color: #121213;
}
:where(.dark, [data-theme="dark"]) .ui-ac__btn--primary:hover {
  background: linear-gradient(#ffffff, #ececef);
}
:where(.dark, [data-theme="dark"]) .ui-ac__kbd--inv {
  background: rgba(0, 0, 0, 0.1);
  border-color: rgba(0, 0, 0, 0.15);
  color: #27272a;
}
`;
