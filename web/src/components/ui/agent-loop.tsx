"use client";

import {
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
} from "react";

/*
 * Agent Loop – a run of agents working in steps (Plan, Build, QA, Review, Security),
 * with counted return-loop arcs underneath (or along the right edge when stacked < 560px),
 * tied artifacts, and inspectable detail cards, in a single self-contained file.
 * The styles are injected below, so no extra files are needed.
 */

export type LoopStepStatus = "queued" | "running" | "done" | "failed";

export type LoopTool = {
  name: string;
  logo?: ReactNode;
};

export type LoopStepAgent = {
  id?: string;
  name?: string;
  color?: string;
};

export type LoopStep = {
  id: string;
  label: string;
  status: LoopStepStatus;
  agent?: LoopStepAgent;
  model?: string;
  logo?: ReactNode;
  summary?: string;
  time?: number;
  tokens?: number;
  progress?: number;
  tools?: LoopTool[];
};

export type LoopBack = {
  id?: string;
  from: string;
  to: string;
  count: number;
  label?: string;
  reasons?: string[];
};

export type LoopArtifact = {
  id: string;
  title: string;
  kind: "screenshot" | "log";
  step?: string;
  status?: "pass" | "fail";
  src?: string;
  preview?: ReactNode;
  lines?: string[];
  meta?: string;
  logo?: ReactNode;
};

export type LoopSelection =
  | { step: LoopStep }
  | { loop: LoopBack }
  | { artifact: LoopArtifact }
  | null;

export type AgentLoopProps = {
  steps: LoopStep[];
  loops?: LoopBack[];
  artifacts?: LoopArtifact[];
  title?: string;
  subtitle?: string;
  logo?: ReactNode;
  iteration?: number;
  onSelect?: (selection: LoopSelection) => void;
  children?: ReactNode;
  formatTime?: (ms: number) => string;
  className?: string;
};

const PALETTE = ["#a855f7", "#22c55e", "#f59e0b", "#3b82f6", "#ec4899", "#14b8a6"];

function defaultFormatTime(ms: number): string {
  if (!Number.isFinite(ms) || ms < 0) return "";
  const totalSec = Math.floor(ms / 1000);
  if (totalSec < 60) return `${totalSec}s`;
  const m = Math.floor(totalSec / 60);
  const s = totalSec % 60;
  if (m < 60) return `${m}m ${String(s).padStart(2, "0")}s`;
  const h = Math.floor(m / 60);
  return `${h}h ${String(m % 60).padStart(2, "0")}m`;
}

function formatShortTokens(tokens: number | undefined): string {
  if (typeof tokens !== "number" || !Number.isFinite(tokens) || tokens < 0) return "";
  if (tokens >= 1_000_000) return `${(tokens / 1_000_000).toFixed(1).replace(/\.0$/, "")}M`;
  if (tokens >= 1_000) {
    const k = tokens / 1_000;
    return `${k >= 10 ? Math.round(k) : Number(k.toFixed(1))}K`;
  }
  return String(Math.round(tokens));
}

function hashSeed(input: string): number {
  let h = 2166136261;
  for (let i = 0; i < input.length; i++) {
    h ^= input.charCodeAt(i);
    h = Math.imul(h, 16777619);
  }
  return h >>> 0;
}

function PixelMark({ seed, color }: { seed: string; color: string }) {
  const h = hashSeed(seed);
  // Symmetric 3x3 pixel pattern, guaranteed at least 5 lit cells
  const cells: boolean[] = [];
  for (let r = 0; r < 3; r++) {
    const left = ((h >> (r * 2)) & 1) === 1 || r === 1;
    const mid = ((h >> (r * 2 + 1)) & 1) === 1 || r !== 1;
    cells.push(left, mid, left);
  }
  return (
    <svg className="ui-al__mark" viewBox="0 0 11 11" width="11" height="11" aria-hidden="true">
      {cells.map((on, i) => {
        if (!on) return null;
        const x = (i % 3) * 4;
        const y = Math.floor(i / 3) * 4;
        return <rect key={i} x={x} y={y} width="2.8" height="2.8" rx="0.6" fill={color} />;
      })}
    </svg>
  );
}

type ValidLoop = LoopBack & { key: string; fromIdx: number; toIdx: number };

type SelectedKey =
  | { type: "step"; id: string }
  | { type: "loop"; id: string }
  | { type: "artifact"; id: string }
  | null;

type HorizontalArcGeom = {
  loop: ValidLoop;
  path: string;
  arrowX: number;
  arrowY: number;
  pillX: number;
  pillY: number;
};

type StackedArcGeom = {
  loop: ValidLoop;
  path: string;
  arrowX: number;
  arrowY: number;
  pillX: number;
  pillY: number;
};

export function AgentLoop({
  steps,
  loops = [],
  artifacts = [],
  title = "Agent loop",
  subtitle,
  logo,
  iteration: iterationProp,
  onSelect,
  children,
  formatTime = defaultFormatTime,
  className,
}: AgentLoopProps) {
  const uid = useId();
  const rootRef = useRef<HTMLElement>(null);
  const trackRef = useRef<HTMLDivElement>(null);
  const stepBtnRefs = useRef<Map<string, HTMLButtonElement>>(new Map());
  const triggerRefs = useRef<Map<string, HTMLButtonElement>>(new Map());
  const detailRef = useRef<HTMLDivElement>(null);

  const [stacked, setStacked] = useState(false);
  const [selected, setSelected] = useState<SelectedKey>(null);
  const [narrowCards, setNarrowCards] = useState(false);
  const [trackSize, setTrackSize] = useState({ width: 0, height: 0 });
  const [stepRects, setStepRects] = useState<Record<string, { x: number; y: number; w: number; h: number }>>({});

  const stepIndexById = useMemo(() => {
    const m = new Map<string, number>();
    steps.forEach((s, i) => m.set(s.id, i));
    return m;
  }, [steps]);

  const stepById = useMemo(() => {
    const m = new Map<string, LoopStep>();
    steps.forEach((s) => m.set(s.id, s));
    return m;
  }, [steps]);

  // Filter out loops to non-existent steps, forward loops, and repeated IDs.
  const validLoops = useMemo<ValidLoop[]>(() => {
    const seen = new Set<string>();
    const out: ValidLoop[] = [];
    loops.forEach((loop, idx) => {
      const fromIdx = stepIndexById.get(loop.from);
      const toIdx = stepIndexById.get(loop.to);
      if (fromIdx === undefined || toIdx === undefined) return;
      if (fromIdx < toIdx) return; // forward loop omitted
      const key = loop.id ?? `${loop.from}->${loop.to}#${idx}`;
      if (seen.has(key)) return;
      seen.add(key);
      out.push({ ...loop, key, fromIdx, toIdx });
    });
    return out;
  }, [loops, stepIndexById]);

  const iteration = useMemo(() => {
    if (iterationProp !== undefined && Number.isFinite(iterationProp)) return Math.max(1, Math.floor(iterationProp));
    return 1 + validLoops.reduce((sum, l) => sum + Math.max(0, Number(l.count) || 0), 0);
  }, [iterationProp, validLoops]);

  const totalTime = useMemo(() => {
    const nums = steps.map((s) => s.time).filter((v): v is number => typeof v === "number" && Number.isFinite(v) && v >= 0);
    return nums.length > 0 ? nums.reduce((a, b) => a + b, 0) : null;
  }, [steps]);

  const totalTokens = useMemo(() => {
    const nums = steps.map((s) => s.tokens).filter((v): v is number => typeof v === "number" && Number.isFinite(v) && v >= 0);
    return nums.length > 0 ? nums.reduce((a, b) => a + b, 0) : null;
  }, [steps]);

  const runSummary = useMemo(() => {
    const failed = steps.find((s) => s.status === "failed");
    if (failed) return { state: "failed" as const, text: `Failed · ${failed.label}` };
    const running = steps.find((s) => s.status === "running");
    if (running) return { state: "running" as const, text: `Running · ${running.label}` };
    if (steps.length > 0 && steps.every((s) => s.status === "done")) return { state: "done" as const, text: "Done" };
    return { state: "queued" as const, text: "Queued" };
  }, [steps]);

  const colorForStep = useCallback((step: LoopStep, idx: number) => {
    return step.agent?.color ?? PALETTE[idx % PALETTE.length];
  }, []);

  const measure = useCallback(() => {
    const root = rootRef.current;
    const track = trackRef.current;
    if (!root || !track) return;
    const rootW = root.clientWidth;
    setStacked(rootW > 0 && rootW < 560);
    const trackRect = track.getBoundingClientRect();
    const nextRects: Record<string, { x: number; y: number; w: number; h: number }> = {};
    let minW = Infinity;
    for (const s of steps) {
      const btn = stepBtnRefs.current.get(s.id);
      if (btn) {
        const r = btn.getBoundingClientRect();
        nextRects[s.id] = {
          x: r.left - trackRect.left,
          y: r.top - trackRect.top,
          w: r.width,
          h: r.height,
        };
        if (r.width < minW) minW = r.width;
      }
    }
    setNarrowCards(minW < 156);
    setTrackSize({ width: trackRect.width, height: trackRect.height });
    setStepRects(nextRects);
  }, [steps]);

  useLayoutEffect(() => {
    measure();
  }, [measure, stacked]);

  useEffect(() => {
    const root = rootRef.current;
    if (!root || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(() => measure());
    ro.observe(root);
    return () => ro.disconnect();
  }, [measure]);

  // Compute horizontal return-loop SVG paths under the step cards.
  const hArcLayout = useMemo(() => {
    if (stacked || validLoops.length === 0) return { height: 0, arcs: [] as HorizontalArcGeom[] };
    const rowGap = 28;
    const firstRowY = 24;
    // Order shorter spans first so inner arcs stay higher and outer arcs nest cleanly below them.
    const sorted = [...validLoops].sort((a, b) => a.fromIdx - a.toIdx - (b.fromIdx - b.toIdx));
    const arrivalsByTo = new Map<string, number>();
    sorted.forEach((l) => arrivalsByTo.set(l.to, (arrivalsByTo.get(l.to) ?? 0) + 1));
    const arrivalCursor = new Map<string, number>();

    const arcs: HorizontalArcGeom[] = [];
    sorted.forEach((loop, laneIdx) => {
      const fromR = stepRects[loop.from];
      const toR = stepRects[loop.to];
      if (!fromR || !toR) return;

      const totalArrivals = arrivalsByTo.get(loop.to) ?? 1;
      const arrivalIdx = arrivalCursor.get(loop.to) ?? 0;
      arrivalCursor.set(loop.to, arrivalIdx + 1);

      // Spread multiple arrows arriving at the same target card neatly side-by-side.
      const offsetSpread = 10;
      const toBaseX = toR.x + Math.min(toR.w * 0.36, 44);
      const xTo = toBaseX + (totalArrivals - 1 - arrivalIdx) * offsetSpread;
      const xFrom =
        loop.from === loop.to
          ? fromR.x + fromR.w * 0.72
          : fromR.x + fromR.w * 0.5;
      const yRow = firstRowY + laneIdx * rowGap;
      const r = 7;

      const dir = xFrom >= xTo ? -1 : 1;
      const dx = Math.abs(xFrom - xTo);
      const rad = Math.min(r, dx / 2, yRow / 2);

      const d = [
        `M ${xFrom} 0`,
        `L ${xFrom} ${yRow - rad}`,
        `Q ${xFrom} ${yRow}, ${xFrom + dir * rad} ${yRow}`,
        `L ${xTo - dir * rad} ${yRow}`,
        `Q ${xTo} ${yRow}, ${xTo} ${yRow - rad}`,
        `L ${xTo} 4`,
      ].join(" ");

      arcs.push({
        loop,
        path: d,
        arrowX: xTo,
        arrowY: 3,
        pillX: (xFrom + xTo) / 2,
        pillY: yRow,
      });
    });

    const height = firstRowY + Math.max(0, sorted.length - 1) * rowGap + 22;
    return { height, arcs };
  }, [stacked, validLoops, stepRects]);

  // Compute stacked (<560px) return-loop SVG paths down the right side.
  const vArcLayout = useMemo(() => {
    if (!stacked || validLoops.length === 0) return { width: 0, arcs: [] as StackedArcGeom[] };
    const laneSpacing = 22;
    const baseOffset = 18;
    const sorted = [...validLoops].sort((a, b) => a.fromIdx - a.toIdx - (b.fromIdx - b.toIdx));
    const arcs: StackedArcGeom[] = [];

    sorted.forEach((loop, laneIdx) => {
      const fromR = stepRects[loop.from];
      const toR = stepRects[loop.to];
      if (!fromR || !toR) return;

      const xStart = fromR.x + fromR.w;
      const yFrom = fromR.y + fromR.h * 0.55;
      const yTo = toR.y + toR.h * 0.45;
      const xLane = xStart + baseOffset + laneIdx * laneSpacing;
      const r = 7;

      const dy = Math.abs(yFrom - yTo);
      const rad = Math.min(r, dy / 2, 10);
      const dir = yTo <= yFrom ? -1 : 1;

      const d =
        loop.from === loop.to
          ? `M ${xStart} ${yFrom + 8} L ${xLane - 6} ${yFrom + 8} Q ${xLane} ${yFrom + 8}, ${xLane} ${yFrom} Q ${xLane} ${yFrom - 8}, ${xLane - 6} ${yFrom - 8} L ${xStart + 4} ${yFrom - 8}`
          : [
              `M ${xStart} ${yFrom}`,
              `L ${xLane - rad} ${yFrom}`,
              `Q ${xLane} ${yFrom}, ${xLane} ${yFrom + dir * rad}`,
              `L ${xLane} ${yTo - dir * rad}`,
              `Q ${xLane} ${yTo}, ${xLane - rad} ${yTo}`,
              `L ${xStart + 4} ${yTo}`,
            ].join(" ");

      arcs.push({
        loop,
        path: d,
        arrowX: xStart + 3,
        arrowY: loop.from === loop.to ? yFrom - 8 : yTo,
        pillX: xLane,
        pillY: (yFrom + yTo) / 2,
      });
    });

    const width = baseOffset + sorted.length * laneSpacing + 12;
    return { width, arcs };
  }, [stacked, validLoops, stepRects]);

  const emitSelection = useCallback(
    (next: SelectedKey) => {
      setSelected(next);
      if (!next) {
        onSelect?.(null);
        return;
      }
      if (next.type === "step") {
        const s = stepById.get(next.id);
        onSelect?.(s ? { step: s } : null);
      } else if (next.type === "loop") {
        const l = validLoops.find((x) => x.key === next.id);
        onSelect?.(l ? { loop: l } : null);
      } else if (next.type === "artifact") {
        const a = artifacts.find((x) => x.id === next.id);
        onSelect?.(a ? { artifact: a } : null);
      }
    },
    [onSelect, stepById, validLoops, artifacts],
  );

  const toggleSelect = (next: Exclude<SelectedKey, null>) => {
    const isSame = selected?.type === next.type && selected.id === next.id;
    emitSelection(isSame ? null : next);
  };

  const closeDetail = useCallback(
    (restoreFocus = true) => {
      const prev = selected;
      emitSelection(null);
      if (restoreFocus && prev) {
        const key = `${prev.type}:${prev.id}`;
        window.requestAnimationFrame(() => triggerRefs.current.get(key)?.focus());
      }
    },
    [selected, emitSelection],
  );

  // Move focus to opened detail card when opened via keyboard.
  useEffect(() => {
    if (selected) {
      detailRef.current?.focus();
    }
  }, [selected]);

  const onStepKeyDown = (e: KeyboardEvent<HTMLButtonElement>, idx: number) => {
    const prevKey = stacked ? "ArrowUp" : "ArrowLeft";
    const nextKey = stacked ? "ArrowDown" : "ArrowRight";
    let targetIdx: number | null = null;
    if (e.key === prevKey) targetIdx = Math.max(0, idx - 1);
    else if (e.key === nextKey) targetIdx = Math.min(steps.length - 1, idx + 1);
    else if (e.key === "Home") targetIdx = 0;
    else if (e.key === "End") targetIdx = steps.length - 1;
    if (targetIdx !== null && targetIdx !== idx) {
      e.preventDefault();
      const targetStep = steps[targetIdx];
      if (targetStep) stepBtnRefs.current.get(targetStep.id)?.focus();
    }
  };

  const onRootKeyDown = (e: KeyboardEvent<HTMLElement>) => {
    if (e.key === "Escape" && selected) {
      e.preventDefault();
      e.stopPropagation();
      closeDetail(true);
    }
  };

  const selectedStep = selected?.type === "step" ? stepById.get(selected.id) : undefined;
  const selectedLoop = selected?.type === "loop" ? validLoops.find((l) => l.key === selected.id) : undefined;
  const selectedArtifact = selected?.type === "artifact" ? artifacts.find((a) => a.id === selected.id) : undefined;

  // How many times each step ran (1 + loops returning to it)
  const runCountByStep = useMemo(() => {
    const map = new Map<string, number>();
    steps.forEach((s) => map.set(s.id, s.status === "queued" ? 0 : 1));
    validLoops.forEach((l) => {
      if (l.count > 0) {
        map.set(l.to, (map.get(l.to) ?? 0) + l.count);
      }
    });
    return map;
  }, [steps, validLoops]);

  return (
    <section
      ref={rootRef}
      className={["ui-al", className].filter(Boolean).join(" ")}
      data-stacked={stacked || undefined}
      data-narrow-cards={narrowCards || undefined}
      aria-label={subtitle ? `${title}: ${subtitle}` : title}
      onKeyDown={onRootKeyDown}
    >
      <style href="ui-agent-loop" precedence="default">
        {css}
      </style>

      <header className="ui-al__head">
        <div className="ui-al__head-left">
          <span className="ui-al__title">{title}</span>
          {logo && (
            <span className="ui-al__head-logo" aria-hidden="true">
              {logo}
            </span>
          )}
          {subtitle && (
            <span className="ui-al__subtitle" dir="auto" title={subtitle}>
              {subtitle}
            </span>
          )}
        </div>

        <div className="ui-al__head-right">
          <span className="ui-al__meta">Iteration {iteration}</span>
          {totalTime !== null && <span className="ui-al__meta">{formatTime(totalTime)}</span>}
          {totalTokens !== null && (
            <span className="ui-al__meta">{formatShortTokens(totalTokens)} tokens</span>
          )}
          <span className="ui-al__status-pill" data-state={runSummary.state} aria-live="polite">
            {runSummary.state === "running" && <span className="ui-al__live-dot" aria-hidden="true" />}
            {runSummary.text}
          </span>
        </div>
      </header>

      {/* Steps + Return-loop arcs */}
      <div
        className="ui-al__stage"
        style={stacked && vArcLayout.width > 0 ? { paddingRight: vArcLayout.width } : undefined}
      >
        <div ref={trackRef} className="ui-al__track" role="list" aria-label="Loop steps">
          {steps.map((step, idx) => {
            const color = colorForStep(step, idx);
            const isSelected = selected?.type === "step" && selected.id === step.id;
            const tokShort = formatShortTokens(step.tokens);
            const runCount = runCountByStep.get(step.id) ?? 0;
            const summaryText =
              step.summary || (step.status === "queued" ? "Waiting for its turn" : "");
            const stepAria = [
              step.label,
              `step ${idx + 1} of ${steps.length}`,
              step.status,
              step.model,
              summaryText,
              step.time !== undefined ? formatTime(step.time) : "",
              tokShort ? `${tokShort} tokens` : "",
              runCount > 1 ? `ran ${runCount} times` : "",
            ]
              .filter(Boolean)
              .join(", ");

            return (
              <div key={step.id} className="ui-al__step-slot" role="listitem">
                {idx > 0 && (
                  <span className="ui-al__arrow" aria-hidden="true">
                    {stacked ? "▾" : "▸"}
                  </span>
                )}
                <button
                  ref={(el) => {
                    if (el) {
                      stepBtnRefs.current.set(step.id, el);
                      triggerRefs.current.set(`step:${step.id}`, el);
                    } else {
                      stepBtnRefs.current.delete(step.id);
                      triggerRefs.current.delete(`step:${step.id}`);
                    }
                  }}
                  type="button"
                  className="ui-al__card"
                  data-status={step.status}
                  data-selected={isSelected || undefined}
                  style={{ "--step-color": color } as React.CSSProperties}
                  aria-expanded={isSelected}
                  aria-controls={isSelected ? `${uid}-detail` : undefined}
                  aria-label={stepAria}
                  onKeyDown={(e) => onStepKeyDown(e, idx)}
                  onClick={() => toggleSelect({ type: "step", id: step.id })}
                >
                  {/* Line 1: Pixel mark + Label + Model badge + Status glyph */}
                  <div className="ui-al__card-row1">
                    <span className="ui-al__card-id">
                      <PixelMark seed={step.agent?.id ?? step.id} color={color} />
                      <span className="ui-al__card-label" title={step.label}>
                        {step.label}
                      </span>
                      {(step.logo || step.model) && (
                        <span className="ui-al__model-badge" title={step.model}>
                          {step.logo && (
                            <span className="ui-al__model-logo" aria-hidden="true">
                              {step.logo}
                            </span>
                          )}
                          {step.model && !step.logo && (
                            <span className="ui-al__model-text">{step.model}</span>
                          )}
                        </span>
                      )}
                    </span>
                    <StepStatusGlyph status={step.status} />
                  </div>

                  {/* Line 2: Summary */}
                  <div className="ui-al__card-row2" dir="auto" title={summaryText}>
                    {summaryText || "—"}
                  </div>

                  {/* Line 3: Tokens + Tools */}
                  <div className="ui-al__card-row3">
                    <span className="ui-al__tokens">
                      {tokShort ? `${tokShort} tokens` : "–"}
                    </span>
                    {step.tools && step.tools.length > 0 && (
                      <span className="ui-al__tools" aria-hidden="true">
                        {step.tools.slice(0, 3).map((tool, tIdx) => (
                          <span key={`${tool.name}-${tIdx}`} className="ui-al__tool-tile" title={tool.name}>
                            {tool.logo ?? tool.name.charAt(0).toUpperCase()}
                          </span>
                        ))}
                      </span>
                    )}
                  </div>

                  {/* Running progress bar */}
                  {step.status === "running" && (
                    <span className="ui-al__prog-track" aria-hidden="true">
                      {typeof step.progress === "number" && Number.isFinite(step.progress) ? (
                        <span
                          className="ui-al__prog-fill"
                          style={{ width: `${Math.min(100, Math.max(4, step.progress * 100))}%` }}
                        />
                      ) : (
                        <span className="ui-al__prog-sweep" />
                      )}
                    </span>
                  )}
                </button>
              </div>
            );
          })}
        </div>

        {/* Horizontal return-loop SVG & interactive pills underneath */}
        {!stacked && hArcLayout.arcs.length > 0 && (
          <div className="ui-al__loops-h" style={{ height: hArcLayout.height }}>
            <svg
              className="ui-al__svg"
              width={Math.max(trackSize.width, 1)}
              height={hArcLayout.height}
              aria-hidden="true"
            >
              {hArcLayout.arcs.map(({ loop, path, arrowX, arrowY }) => {
                const active = loop.count > 0 || (selected?.type === "loop" && selected.id === loop.key);
                return (
                  <g key={loop.key} className="ui-al__arc" data-active={active || undefined}>
                    <path d={path} fill="none" strokeWidth="1.25" strokeLinecap="round" />
                    <path
                      d={`M ${arrowX - 3} ${arrowY + 4} L ${arrowX} ${arrowY} L ${arrowX + 3} ${arrowY + 4}`}
                      fill="none"
                      strokeWidth="1.25"
                      strokeLinecap="round"
                      strokeLinejoin="round"
                    />
                  </g>
                );
              })}
            </svg>

            {hArcLayout.arcs.map(({ loop, pillX, pillY }) => {
              const fromStep = stepById.get(loop.from);
              const toStep = stepById.get(loop.to);
              const isSelected = selected?.type === "loop" && selected.id === loop.key;
              const pillLabel = loop.label ? `${loop.label} ${loop.count}×` : `${loop.count}×`;
              const ariaText = `${loop.label || "Return loop"}: ${fromStep?.label ?? loop.from} back to ${toStep?.label ?? loop.to}, ${loop.count} ${loop.count === 1 ? "time" : "times"}`;
              return (
                <button
                  key={loop.key}
                  ref={(el) => {
                    if (el) triggerRefs.current.set(`loop:${loop.key}`, el);
                    else triggerRefs.current.delete(`loop:${loop.key}`);
                  }}
                  type="button"
                  className="ui-al__loop-pill"
                  data-hit={loop.count > 0 || undefined}
                  data-selected={isSelected || undefined}
                  style={{ left: pillX, top: pillY }}
                  aria-expanded={isSelected}
                  aria-controls={isSelected ? `${uid}-detail` : undefined}
                  aria-label={ariaText}
                  onClick={() => toggleSelect({ type: "loop", id: loop.key })}
                >
                  <span>{loop.label || "loop"}</span>
                  <span className="ui-al__loop-count">{loop.count}×</span>
                </button>
              );
            })}
          </div>
        )}

        {/* Stacked (<560px) return-loop SVG & pills down the right side */}
        {stacked && vArcLayout.arcs.length > 0 && (
          <div className="ui-al__loops-v">
            <svg
              className="ui-al__svg-v"
              width={Math.max(trackSize.width + vArcLayout.width, 1)}
              height={Math.max(trackSize.height, 1)}
              aria-hidden="true"
            >
              {vArcLayout.arcs.map(({ loop, path, arrowX, arrowY }) => {
                const active = loop.count > 0 || (selected?.type === "loop" && selected.id === loop.key);
                return (
                  <g key={loop.key} className="ui-al__arc" data-active={active || undefined}>
                    <path d={path} fill="none" strokeWidth="1.25" strokeLinecap="round" />
                    <path
                      d={`M ${arrowX + 4} ${arrowY - 3} L ${arrowX} ${arrowY} L ${arrowX + 4} ${arrowY + 3}`}
                      fill="none"
                      strokeWidth="1.25"
                      strokeLinecap="round"
                      strokeLinejoin="round"
                    />
                  </g>
                );
              })}
            </svg>
            {vArcLayout.arcs.map(({ loop, pillX, pillY }) => {
              const fromStep = stepById.get(loop.from);
              const toStep = stepById.get(loop.to);
              const isSelected = selected?.type === "loop" && selected.id === loop.key;
              const ariaText = `${loop.label || "Return loop"}: ${fromStep?.label ?? loop.from} back to ${toStep?.label ?? loop.to}, ${loop.count} ${loop.count === 1 ? "time" : "times"}`;
              return (
                <button
                  key={loop.key}
                  ref={(el) => {
                    if (el) triggerRefs.current.set(`loop:${loop.key}`, el);
                    else triggerRefs.current.delete(`loop:${loop.key}`);
                  }}
                  type="button"
                  className="ui-al__loop-pill ui-al__loop-pill--compact"
                  data-hit={loop.count > 0 || undefined}
                  data-selected={isSelected || undefined}
                  style={{ left: pillX, top: pillY }}
                  aria-expanded={isSelected}
                  aria-controls={isSelected ? `${uid}-detail` : undefined}
                  aria-label={ariaText}
                  title={ariaText}
                  onClick={() => toggleSelect({ type: "loop", id: loop.key })}
                >
                  {loop.count}×
                </button>
              );
            })}
          </div>
        )}
      </div>

      {/* Artifacts section */}
      {artifacts.length > 0 && (
        <div className="ui-al__art-section">
          <div className="ui-al__art-head">
            <span className="ui-al__art-heading">Artifacts</span>
            <span className="ui-al__art-count">{artifacts.length}</span>
          </div>
          <div className="ui-al__artifacts" role="list" aria-label="Run artifacts">
            {artifacts.map((art) => {
              const isSelected = selected?.type === "artifact" && selected.id === art.id;
              const stepLabel = art.step ? (stepById.get(art.step)?.label ?? art.step) : undefined;
              const kindLabel = art.kind === "screenshot" ? "Screenshot" : "Log";
              return (
                <div key={art.id} role="listitem">
                  <button
                    ref={(el) => {
                      if (el) triggerRefs.current.set(`artifact:${art.id}`, el);
                      else triggerRefs.current.delete(`artifact:${art.id}`);
                    }}
                    type="button"
                    className="ui-al__art"
                    data-status={art.status}
                    data-selected={isSelected || undefined}
                    aria-expanded={isSelected}
                    aria-controls={isSelected ? `${uid}-detail` : undefined}
                    onClick={() => toggleSelect({ type: "artifact", id: art.id })}
                  >
                    <div className="ui-al__art-preview">
                      {art.status && (
                        <span className="ui-al__art-badge" data-status={art.status}>
                          {art.status === "pass" ? "Pass" : "Fail"}
                        </span>
                      )}
                      {art.kind === "screenshot" ? (
                        art.src ? (
                          <img src={art.src} alt={art.title} />
                        ) : art.preview ? (
                          art.preview
                        ) : (
                          <span className="ui-al__art-placeholder">Screenshot</span>
                        )
                      ) : (
                        <div className="ui-al__art-sheet">
                          <pre className="ui-al__art-lines">
                            {(art.lines ?? []).slice(0, 4).join("\n") || "$ log"}
                          </pre>
                        </div>
                      )}
                    </div>
                    <div className="ui-al__art-foot">
                      <div className="ui-al__art-row1">
                        {art.logo && (
                          <span className="ui-al__art-logo" aria-hidden="true">
                            {art.logo}
                          </span>
                        )}
                        <span className="ui-al__art-title" title={art.title}>
                          {art.title}
                        </span>
                      </div>
                      <span className="ui-al__art-sub">
                        {stepLabel ? `${kindLabel} · ${stepLabel}` : kindLabel}
                      </span>
                    </div>
                  </button>
                </div>
              );
            })}
          </div>
        </div>
      )}

      {/* Inspectable detail card for selected step, loop, or artifact */}
      {(selectedStep || selectedLoop || selectedArtifact) && (
        <div
          ref={detailRef}
          id={`${uid}-detail`}
          tabIndex={-1}
          className="ui-al__detail"
          role="region"
          aria-label="Selection details"
        >
          {selectedStep && (
            <>
              <div className="ui-al__detail-head">
                <div className="ui-al__detail-title">
                  <span>{selectedStep.label}</span>
                  <span className="ui-al__detail-chip" data-state={selectedStep.status}>
                    {selectedStep.status}
                  </span>
                  {selectedStep.model && <span className="ui-al__detail-sub">{selectedStep.model}</span>}
                </div>
                <button type="button" className="ui-al__close" aria-label="Close details" onClick={() => closeDetail(true)}>
                  ×
                </button>
              </div>
              {selectedStep.summary && <p className="ui-al__detail-text" dir="auto">{selectedStep.summary}</p>}
              <div className="ui-al__detail-kv">
                {selectedStep.time !== undefined && <span>Time: {formatTime(selectedStep.time)}</span>}
                {selectedStep.tokens !== undefined && <span>Tokens: {formatShortTokens(selectedStep.tokens)}</span>}
                <span>Runs: {runCountByStep.get(selectedStep.id) ?? 0}</span>
                {selectedStep.tools && selectedStep.tools.length > 0 && (
                  <span>Tools: {selectedStep.tools.map((t) => t.name).join(", ")}</span>
                )}
              </div>
            </>
          )}

          {selectedLoop && (
            <>
              <div className="ui-al__detail-head">
                <div className="ui-al__detail-title">
                  <span>{selectedLoop.label || "Return loop"}</span>
                  <span className="ui-al__detail-sub">
                    {stepById.get(selectedLoop.from)?.label ?? selectedLoop.from} →{" "}
                    {stepById.get(selectedLoop.to)?.label ?? selectedLoop.to} · {selectedLoop.count}×
                  </span>
                </div>
                <button type="button" className="ui-al__close" aria-label="Close details" onClick={() => closeDetail(true)}>
                  ×
                </button>
              </div>
              {selectedLoop.reasons && selectedLoop.reasons.length > 0 ? (
                <ul className="ui-al__reasons">
                  {selectedLoop.reasons.map((r, i) => (
                    <li key={i} dir="auto">
                      {r}
                    </li>
                  ))}
                </ul>
              ) : (
                <p className="ui-al__detail-text">
                  {selectedLoop.count === 0 ? "No retries triggered on this edge yet." : "Returned to earlier step."}
                </p>
              )}
            </>
          )}

          {selectedArtifact && (
            <>
              <div className="ui-al__detail-head">
                <div className="ui-al__detail-title">
                  <span>{selectedArtifact.title}</span>
                  {selectedArtifact.step && (
                    <span className="ui-al__detail-sub">
                      {stepById.get(selectedArtifact.step)?.label ?? selectedArtifact.step}
                    </span>
                  )}
                  {selectedArtifact.status && (
                    <span className="ui-al__detail-chip" data-state={selectedArtifact.status === "pass" ? "done" : "failed"}>
                      {selectedArtifact.status}
                    </span>
                  )}
                </div>
                <button type="button" className="ui-al__close" aria-label="Close details" onClick={() => closeDetail(true)}>
                  ×
                </button>
              </div>
              {selectedArtifact.meta && <p className="ui-al__detail-text">{selectedArtifact.meta}</p>}
              {selectedArtifact.kind === "log" && selectedArtifact.lines && (
                <pre className="ui-al__detail-code">
                  <code>{selectedArtifact.lines.join("\n")}</code>
                </pre>
              )}
              {selectedArtifact.kind === "screenshot" && selectedArtifact.src && (
                <img className="ui-al__detail-img" src={selectedArtifact.src} alt={selectedArtifact.title} />
              )}
            </>
          )}
        </div>
      )}

      {children && <div className="ui-al__slot">{children}</div>}
    </section>
  );
}

function StepStatusGlyph({ status }: { status: LoopStepStatus }) {
  if (status === "done") {
    return (
      <span className="ui-al__sg ui-al__sg--done" aria-hidden="true">
        <svg viewBox="0 0 16 16" width="14" height="14">
          <circle cx="8" cy="8" r="6" fill="currentColor" />
          <path d="M5.2 8.2 7.2 10.1 11 6.2" fill="none" stroke="var(--ui-al-check-ink)" strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round" />
        </svg>
      </span>
    );
  }
  if (status === "running") {
    return (
      <span className="ui-al__sg ui-al__sg--running" aria-hidden="true">
        <svg className="ui-al__spin" viewBox="0 0 16 16" width="14" height="14">
          <circle cx="8" cy="8" r="5.5" fill="none" stroke="currentColor" strokeWidth="1.5" opacity="0.24" />
          <path d="M8 2.5A5.5 5.5 0 0 1 13.5 8" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" />
        </svg>
      </span>
    );
  }
  if (status === "failed") {
    return (
      <span className="ui-al__sg ui-al__sg--failed" aria-hidden="true">
        <svg viewBox="0 0 16 16" width="14" height="14">
          <circle cx="8" cy="8" r="6" fill="currentColor" opacity="0.18" />
          <path d="M5.8 5.8 10.2 10.2M10.2 5.8 5.8 10.2" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" />
        </svg>
      </span>
    );
  }
  return (
    <span className="ui-al__sg ui-al__sg--queued" aria-hidden="true">
      <svg viewBox="0 0 16 16" width="14" height="14">
        <circle cx="8" cy="8" r="5.5" fill="none" stroke="currentColor" strokeWidth="1.35" strokeDasharray="2.2 2.2" />
      </svg>
    </span>
  );
}

const css = /* css */ `
.ui-al {
  --ui-al-bg: var(--aui-surface, #ffffff);
  --ui-al-card: #ffffff;
  --ui-al-subtle: #f5f5f7;
  --ui-al-pill-bg: #ffffff;
  --ui-al-sheet: #ffffff;
  --ui-al-line: #ebebee;
  --ui-al-line-strong: #d4d4da;
  --ui-al-arc-idle: #d8d8de;
  --ui-al-arc-active: #9898a2;
  --ui-al-check-ink: #ffffff;
  --ui-al-ink: var(--aui-ink, #171717);
  --ui-al-text: #45454d;
  --ui-al-muted: #787882;
  --ui-al-faint: #a1a1aa;
  --ui-al-blue: #2563eb;
  --ui-al-blue-bg: #e8f1ff;
  --ui-al-green: #15803d;
  --ui-al-green-bg: #e8f7ee;
  --ui-al-amber: #d97706;
  --ui-al-red: #dc2626;
  --ui-al-red-bg: #feecec;
  --ui-al-focus: var(--aui-focus, rgba(0, 96, 226, 0.7));
  --ui-al-font: var(--aui-font, "Inter", ui-sans-serif, system-ui, -apple-system, "Segoe UI", Roboto, sans-serif);
  --ui-al-mono: var(--aui-font-mono, ui-monospace, "SF Mono", Menlo, monospace);
  box-sizing: border-box;
  width: 100%;
  background: var(--ui-al-bg);
  border: 1px solid var(--ui-al-line);
  border-radius: var(--aui-radius-lg, 16px);
  box-shadow: 0 1px 3px rgba(0, 0, 0, 0.03);
  padding: 16px 18px;
  color: var(--ui-al-ink);
  font-family: var(--ui-al-font);
  font-size: 13px;
  line-height: 1.4;
  display: flex;
  flex-direction: column;
  gap: 14px;
  -webkit-font-smoothing: antialiased;
}
.ui-al *, .ui-al *::before, .ui-al *::after { box-sizing: border-box; }

.ui-al__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  flex-wrap: wrap;
}
.ui-al__head-left {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  min-width: 0;
}
.ui-al__title { font-size: 13.5px; font-weight: 650; color: var(--ui-al-ink); white-space: nowrap; }
.ui-al__head-logo {
  display: inline-flex;
  align-items: center;
  color: var(--ui-al-muted);
  flex: none;
}
.ui-al__head-logo svg { width: 14px; height: 14px; }
.ui-al__subtitle {
  font-size: 12.5px;
  color: var(--ui-al-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.ui-al__head-right {
  display: inline-flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}
.ui-al__meta {
  font-family: var(--ui-al-mono);
  font-size: 11.5px;
  font-variant-numeric: tabular-nums;
  color: var(--ui-al-muted);
  white-space: nowrap;
}
.ui-al__status-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 22px;
  padding: 0 9px;
  border-radius: 6px;
  font-size: 11.5px;
  font-weight: 550;
  background: var(--ui-al-subtle);
  color: var(--ui-al-muted);
  white-space: nowrap;
}
.ui-al__status-pill[data-state="running"] { background: var(--ui-al-blue-bg); color: var(--ui-al-blue); }
.ui-al__status-pill[data-state="done"] { background: var(--ui-al-green-bg); color: var(--ui-al-green); }
.ui-al__status-pill[data-state="failed"] { background: var(--ui-al-red-bg); color: var(--ui-al-red); }
.ui-al__live-dot {
  width: 6px;
  height: 6px;
  border-radius: 999px;
  background: currentColor;
  animation: ui-al-pulse 1.4s ease-in-out infinite;
}

/* Stage & step cards */
.ui-al__stage { position: relative; }
.ui-al__track {
  display: flex;
  align-items: stretch;
  gap: 0;
  width: 100%;
}
.ui-al[data-stacked] .ui-al__track {
  flex-direction: column;
}
.ui-al__step-slot {
  display: flex;
  align-items: center;
  flex: 1 1 0;
  min-width: 0;
}
.ui-al[data-stacked] .ui-al__step-slot {
  flex-direction: column;
  align-items: stretch;
}
.ui-al__arrow {
  width: 14px;
  flex: none;
  text-align: center;
  font-size: 10px;
  color: var(--ui-al-faint);
  user-select: none;
}
.ui-al[data-stacked] .ui-al__arrow {
  width: auto;
  height: 14px;
  line-height: 14px;
}

.ui-al__card {
  position: relative;
  width: 100%;
  min-width: 0;
  padding: 11px 12px 12px;
  border-radius: 14px;
  border: 1px solid var(--ui-al-line);
  background: var(--ui-al-card);
  box-shadow: 0 1px 2px rgba(0, 0, 0, 0.025);
  color: var(--ui-al-ink);
  font: inherit;
  text-align: start;
  cursor: pointer;
  display: flex;
  flex-direction: column;
  gap: 6px;
  overflow: hidden;
  transition: border-color 140ms ease, box-shadow 140ms ease;
}
.ui-al__card:hover { border-color: var(--ui-al-line-strong); }
.ui-al__card[data-selected] {
  border-color: var(--ui-al-blue);
  box-shadow: 0 0 0 1px color-mix(in srgb, var(--ui-al-blue) 35%, transparent);
}
.ui-al__card[data-status="running"] {
  border-color: color-mix(in srgb, var(--ui-al-blue) 45%, var(--ui-al-line));
  background:
    radial-gradient(ellipse 90% 75% at 15% 0%, color-mix(in srgb, var(--ui-al-blue) 14%, transparent), transparent 72%),
    var(--ui-al-card);
}
.ui-al__card[data-status="failed"] {
  border-color: color-mix(in srgb, var(--ui-al-red) 55%, var(--ui-al-line));
}
.ui-al__card[data-status="queued"] { opacity: 0.78; }

.ui-al__card-row1 {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  min-width: 0;
}
.ui-al__card-id {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
  flex: 1;
}
.ui-al__mark { flex: none; }
.ui-al__card-label {
  font-size: 12.5px;
  font-weight: 600;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.ui-al__model-badge {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  height: 18px;
  padding: 0 4px;
  border-radius: 5px;
  background: var(--ui-al-subtle);
  color: var(--ui-al-muted);
  font-size: 10.5px;
  flex: none;
  max-width: 68px;
  overflow: hidden;
}
.ui-al__model-logo { display: inline-flex; width: 12px; height: 12px; }
.ui-al__model-logo svg { width: 12px; height: 12px; }
.ui-al__model-text { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.ui-al[data-narrow-cards] .ui-al__model-text { display: none; }

.ui-al__sg { display: inline-flex; flex: none; color: var(--ui-al-faint); }
.ui-al__sg--done { color: var(--ui-al-muted); }
.ui-al__sg--running { color: var(--ui-al-blue); }
.ui-al__sg--failed { color: var(--ui-al-red); }
.ui-al__spin { animation: ui-al-spin 900ms linear infinite; }

.ui-al__card-row2 {
  font-size: 12px;
  color: var(--ui-al-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  min-height: 17px;
}
.ui-al__card[data-status="running"] .ui-al__card-row2 { color: var(--ui-al-text); }

.ui-al__card-row3 {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
  min-height: 18px;
}
.ui-al__tokens {
  font-family: var(--ui-al-mono);
  font-size: 11px;
  font-variant-numeric: tabular-nums;
  color: var(--ui-al-muted);
  white-space: nowrap;
}
.ui-al__tools {
  display: inline-flex;
  align-items: center;
  flex: 0 1 auto;
  overflow: hidden;
}
.ui-al__tool-tile {
  width: 17px;
  height: 17px;
  border-radius: 5px;
  background: var(--ui-al-bg);
  border: 1px solid var(--ui-al-line);
  display: grid;
  place-items: center;
  font-size: 9.5px;
  font-weight: 600;
  color: var(--ui-al-muted);
  margin-inline-start: -3px;
}
.ui-al__tool-tile:first-child { margin-inline-start: 0; }
.ui-al__tool-tile svg { width: 11px; height: 11px; }
.ui-al[data-narrow-cards] .ui-al__tools { display: none; }

/* Running progress bar */
.ui-al__prog-track {
  position: absolute;
  left: 10px;
  right: 10px;
  bottom: 4px;
  height: 2.5px;
  border-radius: 999px;
  background: color-mix(in srgb, var(--ui-al-blue) 18%, transparent);
  overflow: hidden;
}
.ui-al__prog-fill {
  display: block;
  height: 100%;
  border-radius: 999px;
  background: linear-gradient(90deg, var(--ui-al-blue), #93c5fd);
  transition: width 320ms ease;
}
.ui-al__prog-sweep {
  display: block;
  width: 40%;
  height: 100%;
  border-radius: 999px;
  background: linear-gradient(90deg, transparent, var(--ui-al-blue), transparent);
  animation: ui-al-sweep 1.5s ease-in-out infinite;
}

/* Horizontal return-loop arcs */
.ui-al__loops-h {
  position: relative;
  width: 100%;
  margin-top: 2px;
}
.ui-al__svg {
  display: block;
  overflow: visible;
  pointer-events: none;
}
.ui-al__loops-v {
  position: absolute;
  inset: 0;
  pointer-events: none;
}
.ui-al__svg-v {
  position: absolute;
  top: 0;
  left: 0;
  overflow: visible;
  pointer-events: none;
}
.ui-al__arc path { stroke: var(--ui-al-arc-idle); }
.ui-al__arc[data-active] path { stroke: var(--ui-al-arc-active); }

.ui-al__loop-pill {
  position: absolute;
  transform: translate(-50%, -50%);
  pointer-events: auto;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 22px;
  padding: 0 10px;
  border-radius: 999px;
  border: 1px solid var(--ui-al-line);
  background: var(--ui-al-pill-bg);
  box-shadow: 0 1px 2px rgba(0, 0, 0, 0.03);
  color: var(--ui-al-faint);
  font: inherit;
  font-size: 11px;
  white-space: nowrap;
  cursor: pointer;
  transition: border-color 140ms ease, color 140ms ease;
}
.ui-al__loop-pill--compact { padding: 0 6px; font-family: var(--ui-al-mono); }
.ui-al__loop-pill:hover { border-color: var(--ui-al-line-strong); color: var(--ui-al-ink); }
.ui-al__loop-pill[data-hit] {
  border-color: var(--ui-al-line-strong);
  color: var(--ui-al-text);
}
.ui-al__loop-pill[data-selected] {
  border-color: var(--ui-al-blue);
  color: var(--ui-al-ink);
}
.ui-al__loop-count {
  font-family: var(--ui-al-mono);
  font-variant-numeric: tabular-nums;
  color: var(--ui-al-faint);
}
.ui-al__loop-pill[data-hit] .ui-al__loop-count { color: var(--ui-al-ink); font-weight: 600; }

/* Artifacts */
.ui-al__art-section {
  border-top: 1px solid var(--ui-al-line);
  padding-top: 14px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.ui-al__art-head {
  display: flex;
  align-items: baseline;
  gap: 6px;
}
.ui-al__art-heading {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--ui-al-ink);
}
.ui-al__art-count {
  font-family: var(--ui-al-mono);
  font-size: 11.5px;
  color: var(--ui-al-faint);
}
.ui-al__artifacts {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(140px, 1fr));
  gap: 12px;
}
.ui-al__art {
  width: 100%;
  padding: 0;
  border: 0;
  border-radius: 10px;
  background: transparent;
  cursor: pointer;
  text-align: start;
  display: flex;
  flex-direction: column;
  gap: 7px;
  font: inherit;
  color: var(--ui-al-ink);
}
.ui-al__art-preview {
  position: relative;
  height: 84px;
  padding: 8px 8px 0;
  border-radius: 10px;
  background: var(--ui-al-subtle);
  border: 1px solid transparent;
  overflow: hidden;
  display: flex;
  align-items: flex-end;
  justify-content: center;
  transition: border-color 140ms ease;
}
.ui-al__art:hover .ui-al__art-preview { border-color: var(--ui-al-line-strong); }
.ui-al__art[data-selected] .ui-al__art-preview { border-color: var(--ui-al-blue); }
.ui-al__art-preview img { width: 100%; height: 100%; object-fit: cover; display: block; border-radius: 7px 7px 0 0; }
.ui-al__art-badge {
  position: absolute;
  top: 6px;
  right: 6px;
  z-index: 2;
  padding: 1px 6px;
  border-radius: 5px;
  font-size: 10.5px;
  font-weight: 600;
  line-height: 1.4;
}
.ui-al__art-badge[data-status="pass"] { background: var(--ui-al-green-bg); color: var(--ui-al-green); }
.ui-al__art-badge[data-status="fail"] { background: var(--ui-al-red-bg); color: var(--ui-al-red); }
.ui-al__art-sheet {
  width: 100%;
  height: 100%;
  border-radius: 7px 7px 0 0;
  background: var(--ui-al-sheet);
  border: 1px solid var(--ui-al-line);
  border-bottom: 0;
  box-shadow: 0 1px 2px rgba(0, 0, 0, 0.04);
  overflow: hidden;
}
.ui-al__art-lines {
  margin: 0;
  padding: 18px 8px 4px;
  width: 100%;
  height: 100%;
  font-family: var(--ui-al-mono);
  font-size: 9.5px;
  line-height: 1.45;
  color: var(--ui-al-muted);
  overflow: hidden;
  white-space: pre;
}
.ui-al__art-placeholder { font-size: 10.5px; color: var(--ui-al-faint); align-self: center; }
.ui-al__art-foot {
  display: flex;
  flex-direction: column;
  gap: 1px;
  padding: 0 2px;
  min-width: 0;
}
.ui-al__art-row1 {
  display: flex;
  align-items: center;
  gap: 5px;
  min-width: 0;
}
.ui-al__art-logo { display: inline-flex; width: 13px; height: 13px; color: var(--ui-al-ink); flex: none; }
.ui-al__art-logo svg { width: 13px; height: 13px; }
.ui-al__art-title {
  flex: 1;
  min-width: 0;
  font-size: 12px;
  font-weight: 550;
  color: var(--ui-al-ink);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.ui-al__art-sub {
  font-size: 11px;
  color: var(--ui-al-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

/* Detail panel */
.ui-al__detail {
  padding: 10px 12px;
  border-radius: 10px;
  background: var(--ui-al-subtle);
  border: 1px solid var(--ui-al-line);
  display: flex;
  flex-direction: column;
  gap: 7px;
}
.ui-al__detail:focus-visible,
.ui-al button:focus-visible {
  outline: 2px solid var(--ui-al-focus);
  outline-offset: 2px;
}
.ui-al__detail-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.ui-al__detail-title {
  display: flex;
  align-items: center;
  gap: 7px;
  flex-wrap: wrap;
  font-size: 12.5px;
  font-weight: 600;
}
.ui-al__detail-sub { font-size: 11.5px; font-weight: 450; color: var(--ui-al-muted); }
.ui-al__detail-chip {
  font-size: 10.5px;
  font-weight: 550;
  padding: 1px 6px;
  border-radius: 999px;
  background: var(--ui-al-card);
  color: var(--ui-al-muted);
  text-transform: capitalize;
}
.ui-al__detail-chip[data-state="done"] { color: var(--ui-al-green); }
.ui-al__detail-chip[data-state="running"] { color: var(--ui-al-blue); }
.ui-al__detail-chip[data-state="failed"] { color: var(--ui-al-red); }
.ui-al__close {
  width: 22px;
  height: 22px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--ui-al-muted);
  cursor: pointer;
  font-size: 15px;
  line-height: 1;
}
.ui-al__close:hover { background: var(--ui-al-card); color: var(--ui-al-ink); }
.ui-al__detail-text { margin: 0; font-size: 12px; color: var(--ui-al-text); }
.ui-al__detail-kv {
  display: flex;
  gap: 12px;
  flex-wrap: wrap;
  font-family: var(--ui-al-mono);
  font-size: 11px;
  color: var(--ui-al-muted);
}
.ui-al__reasons {
  margin: 0;
  padding-inline-start: 16px;
  font-size: 12px;
  color: var(--ui-al-text);
  display: flex;
  flex-direction: column;
  gap: 3px;
}
.ui-al__detail-code {
  margin: 0;
  padding: 8px 10px;
  border-radius: 7px;
  background: var(--ui-al-card);
  border: 1px solid var(--ui-al-line);
  font-family: var(--ui-al-mono);
  font-size: 11px;
  color: var(--ui-al-ink);
  white-space: pre-wrap;
  max-height: 140px;
  overflow-y: auto;
}
.ui-al__detail-img {
  max-width: 100%;
  max-height: 220px;
  object-fit: contain;
  border-radius: 7px;
  border: 1px solid var(--ui-al-line);
}
.ui-al__slot { padding-top: 2px; }

@keyframes ui-al-spin { to { transform: rotate(360deg); } }
@keyframes ui-al-pulse { 0%, 100% { opacity: 1; } 50% { opacity: 0.35; } }
@keyframes ui-al-sweep {
  0% { transform: translateX(-100%); }
  100% { transform: translateX(350%); }
}
@media (prefers-reduced-motion: reduce) {
  .ui-al__spin, .ui-al__live-dot, .ui-al__prog-sweep { animation: none !important; }
}

:where(.dark, [data-theme="dark"]) .ui-al {
  --ui-al-bg: var(--aui-surface, #141417);
  --ui-al-card: #1b1b1f;
  --ui-al-subtle: #18181c;
  --ui-al-pill-bg: #1e1e23;
  --ui-al-sheet: #141417;
  --ui-al-line: var(--aui-border, rgba(255, 255, 255, 0.08));
  --ui-al-line-strong: rgba(255, 255, 255, 0.16);
  --ui-al-arc-idle: rgba(255, 255, 255, 0.12);
  --ui-al-arc-active: rgba(255, 255, 255, 0.36);
  --ui-al-check-ink: #141417;
  --ui-al-ink: var(--aui-ink, #ededef);
  --ui-al-text: #d4d4d8;
  --ui-al-muted: var(--aui-muted, #9898a2);
  --ui-al-faint: #6c6c75;
  --ui-al-blue: #60a5fa;
  --ui-al-blue-bg: rgba(59, 130, 246, 0.16);
  --ui-al-green: #4ade80;
  --ui-al-green-bg: rgba(74, 222, 128, 0.14);
  --ui-al-amber: #fbbf24;
  --ui-al-red: #f87171;
  --ui-al-red-bg: rgba(248, 113, 113, 0.14);
  --ui-al-focus: var(--aui-focus, rgba(77, 141, 255, 0.8));
}
`;
