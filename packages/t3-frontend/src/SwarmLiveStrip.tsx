import { useEffect, useRef, useState } from "react";
import { ProviderStatusBadge } from "./ProviderBadge.tsx";
import { SwarmGlyph } from "./SwarmGlyph.tsx";
import type { SwarmLiveSummary } from "./swarmBoard.logic.ts";
import { cn } from "./utils.ts";

export interface SwarmLiveStripProps {
  readonly summary: SwarmLiveSummary | null;
  readonly onOpenPanel: () => void;
}

function ChevronRightIcon({ className }: { readonly className?: string }) {
  return (
    <svg
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="2"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden
      className={className}
    >
      <path d="m9 18 6-6-6-6" />
    </svg>
  );
}

function MiniProgressRing({ done, total }: { readonly done: number; readonly total: number }) {
  const radius = 6.5;
  const circumference = 2 * Math.PI * radius;
  const ratio = total > 0 ? Math.min(1, Math.max(0, done / total)) : 0;
  const dashOffset = circumference * (1 - ratio);

  return (
    <svg width="16" height="16" viewBox="0 0 16 16" className="shrink-0 -rotate-90" aria-hidden>
      <circle
        cx="8"
        cy="8"
        r={radius}
        fill="none"
        stroke="currentColor"
        strokeWidth="1.8"
        className="text-border"
      />
      <circle
        cx="8"
        cy="8"
        r={radius}
        fill="none"
        stroke="currentColor"
        strokeWidth="1.8"
        strokeLinecap="round"
        strokeDasharray={circumference}
        strokeDashoffset={dashOffset}
        className={cn(
          "transition-all duration-500",
          ratio >= 1 ? "text-emerald-500" : "text-primary",
        )}
      />
    </svg>
  );
}

function stripLeadingDoneTag(text: string): string {
  return text.replace(/^\s*(?:@[A-Za-z0-9_-]+[\s,:–—-]*)*(?:\*\*|\*|_|`)?\[done\](?:\*\*|\*|_|`)?[\s:,.–—-]*/i, "");
}

/**
 * Single-line high-signal Swarm pulse bar above the composer.
 * Shows aligned Tasks progress + currently running workers with provider badges (or latest board update).
 */
export function SwarmLiveStrip({ summary, onOpenPanel }: SwarmLiveStripProps) {
  const [flashSeq, setFlashSeq] = useState<number | null>(null);
  const lastSeqRef = useRef<number | null>(null);

  useEffect(() => {
    const seq = summary?.latestMessage?.seq ?? null;
    if (seq !== null && lastSeqRef.current !== null && seq > lastSeqRef.current) {
      setFlashSeq(seq);
      const t = setTimeout(() => setFlashSeq(null), 1600);
      lastSeqRef.current = seq;
      return () => clearTimeout(t);
    }
    lastSeqRef.current = seq;
    return undefined;
  }, [summary?.latestMessage?.seq]);

  if (!summary) {
    return (
      <div
        data-slot="swarm-quick-bar"
        className="mb-1.5 flex items-center justify-end gap-1.5 px-0.5"
      >
        <button
          type="button"
          onClick={onOpenPanel}
          title="Open Swarm Board for this thread (type /swarm or /bswarm to start)"
          className="group inline-flex items-center gap-1.5 rounded-full border border-border/75 bg-card/85 px-2.5 py-1 text-[11.5px] font-medium text-muted-foreground shadow-2xs backdrop-blur-sm transition-all hover:border-primary/40 hover:bg-card hover:text-foreground"
        >
          <span className="relative flex size-4 items-center justify-center">
            <SwarmGlyph className="size-4" active={false} />
          </span>
          <span>Swarm</span>
          <ChevronRightIcon className="size-3 opacity-60 transition-transform group-hover:translate-x-0.5 group-hover:opacity-100" />
        </button>
      </div>
    );
  }

  const isFlashing = flashSeq !== null && flashSeq === summary.latestMessage?.seq;
  const activeWorkers = summary.workers.filter((w) => w.state === "working" || w.state === "error");
  const latest = summary.latestMessage;
  const latestPreview = latest
    ? (latest.isDone ? stripLeadingDoneTag(latest.preview) : latest.preview) || latest.preview
    : "";
  const latestAgentLabel = latest
    ? latest.agent.toLowerCase() === "coordinator"
      ? "coordinator"
      : `@${latest.agent}`
    : "";

  return (
    <div
      data-slot="swarm-live-strip"
      className={cn(
        "mb-1.5 flex items-center gap-2 rounded-xl border border-border/80 bg-card/90 px-2.5 py-1.5 shadow-2xs backdrop-blur-sm transition-all duration-300",
        summary.workingCount > 0 && "border-emerald-500/30",
        isFlashing && "ring-1 ring-primary/45",
      )}
    >
      <button
        type="button"
        onClick={onOpenPanel}
        className="inline-flex shrink-0 items-center gap-1.5 rounded-full border border-border/70 bg-muted/60 px-2.5 py-0.5 text-[11px] font-medium text-foreground transition-colors hover:bg-muted"
        title={`${summary.title} · ${summary.doneCount}/${summary.totalWorkers} done`}
      >
        <SwarmGlyph className="size-4" active={summary.workingCount > 0} />
        <MiniProgressRing done={summary.doneCount} total={summary.totalWorkers} />
        <span className="tabular-nums font-medium">
          {summary.doneCount}/{summary.totalWorkers}
        </span>
      </button>

      <div className="flex min-w-0 flex-1 items-center gap-1.5 overflow-hidden">
        {activeWorkers.length > 0 ? (
          activeWorkers.slice(0, 3).map((w) => (
            <button
              key={w.name}
              type="button"
              onClick={onOpenPanel}
              title={w.activity ? `@${w.name}: ${w.activity}` : `@${w.name}`}
              className={cn(
                "inline-flex min-w-0 max-w-[240px] items-center gap-1.5 rounded-full border px-2 py-0.5 text-[11px] transition-colors",
                w.state === "error"
                  ? "border-destructive/35 bg-destructive/8 text-destructive"
                  : "border-emerald-500/25 bg-emerald-500/8 text-foreground hover:bg-emerald-500/12",
              )}
            >
              <ProviderStatusBadge model={w.model} source={summary.source} state={w.state} />
              <span className="shrink-0 font-mono font-semibold">@{w.name}</span>
              {w.activity ? (
                <span className="truncate text-[10.5px] text-muted-foreground">
                  · {w.activity}
                </span>
              ) : null}
            </button>
          ))
        ) : latest ? (
          <button
            type="button"
            onClick={onOpenPanel}
            className="flex min-w-0 flex-1 items-center gap-1.5 text-left text-[11px] text-muted-foreground transition-colors hover:text-foreground"
            title={`#${latest.seq} ${latestAgentLabel}: ${latest.preview}`}
          >
            <span className="shrink-0 rounded bg-muted px-1.5 py-px font-mono text-[10px] font-medium text-muted-foreground">
              #{latest.seq}
            </span>
            <span className="shrink-0 font-mono font-semibold text-foreground">
              {latestAgentLabel}
            </span>
            {latest.isDone ? (
              <span className="inline-flex shrink-0 items-center rounded bg-emerald-500/12 px-1.5 py-px text-[10px] font-semibold text-emerald-600 dark:text-emerald-400">
                ✓ Done
              </span>
            ) : null}
            <span className="truncate">{latestPreview}</span>
          </button>
        ) : (
          <span className="truncate text-[11px] text-muted-foreground">{summary.title}</span>
        )}
        {activeWorkers.length > 3 ? (
          <span className="shrink-0 rounded-full bg-muted/80 px-1.5 py-0.5 font-mono text-[10px] font-medium text-muted-foreground">
            +{activeWorkers.length - 3}
          </span>
        ) : null}
      </div>

      <button
        type="button"
        onClick={onOpenPanel}
        className="inline-flex shrink-0 items-center gap-0.5 rounded-md px-1.5 py-0.5 text-[11px] font-medium text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
      >
        <span>Board</span>
        <ChevronRightIcon className="size-3" />
      </button>
    </div>
  );
}
