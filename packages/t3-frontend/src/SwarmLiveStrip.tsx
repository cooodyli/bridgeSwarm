import { useEffect, useRef, useState } from "react";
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

function SparklesIcon({ className }: { readonly className?: string }) {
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
      <path d="M9.937 15.5A2 2 0 0 0 8.5 14.063l-6.135-1.582a.5.5 0 0 1 0-.962L8.5 9.936A2 2 0 0 0 9.937 8.5l1.582-6.135a.5.5 0 0 1 .963 0L14.063 8.5A2 2 0 0 0 15.5 9.937l6.135 1.581a.5.5 0 0 1 0 .964L15.5 14.063a2 2 0 0 0-1.437 1.437l-1.582 6.135a.5.5 0 0 1-.963 0z" />
      <path d="M20 3v4" />
      <path d="M22 5h-4" />
      <path d="M4 17v2" />
      <path d="M5 18H3" />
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

/**
 * Single-line high-signal Swarm pulse bar above the composer.
 * Shows aligned progress + currently active workers (or latest board update).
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
          title="Open Swarm Board for this thread (type /swarm or $bswarm to start)"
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
        <SwarmGlyph className="size-5" active={summary.workingCount > 0} />
        <MiniProgressRing done={summary.doneCount} total={summary.totalWorkers} />
        <span className="tabular-nums">
          {summary.doneCount}/{summary.totalWorkers}
        </span>
      </button>

      <div className="flex min-w-0 flex-1 items-center gap-1.5 overflow-hidden">
        {activeWorkers.length > 0 ? (
          activeWorkers.slice(0, 2).map((w) => (
            <button
              key={w.name}
              type="button"
              onClick={onOpenPanel}
              title={w.activity ? `${w.name}: ${w.activity}` : w.name}
              className={cn(
                "inline-flex min-w-0 max-w-[260px] items-center gap-1.5 rounded-full border px-2 py-0.5 text-[11px]",
                w.state === "error"
                  ? "border-amber-500/40 bg-amber-500/10 text-amber-600 dark:text-amber-400"
                  : "border-emerald-500/35 bg-emerald-500/10 text-foreground",
              )}
            >
              <span
                className={cn(
                  "size-1.5 shrink-0 rounded-full",
                  w.state === "error"
                    ? "bg-amber-500 animate-ping"
                    : "bg-emerald-500 animate-pulse",
                )}
              />
              <span className="shrink-0 font-mono font-medium">{w.name}</span>
              {w.activity ? (
                <span className="truncate text-[10.5px] text-muted-foreground">
                  · {w.activity}
                </span>
              ) : null}
            </button>
          ))
        ) : summary.latestMessage ? (
          <button
            type="button"
            onClick={onOpenPanel}
            className="flex min-w-0 flex-1 items-center gap-1.5 text-left text-[11px] text-muted-foreground hover:text-foreground"
            title={`#${summary.latestMessage.seq} ${summary.latestMessage.agent}: ${summary.latestMessage.preview}`}
          >
            <SparklesIcon
              className={cn(
                "size-3 shrink-0",
                summary.latestMessage.isDone ? "text-emerald-500" : "text-primary/80",
              )}
            />
            <span className="shrink-0 font-mono font-medium text-foreground/90">
              #{summary.latestMessage.seq} {summary.latestMessage.agent}
            </span>
            <span className="truncate">{summary.latestMessage.preview}</span>
          </button>
        ) : (
          <span className="truncate text-[11px] text-muted-foreground">{summary.title}</span>
        )}
        {activeWorkers.length > 2 ? (
          <span className="shrink-0 text-[10.5px] text-muted-foreground">
            +{activeWorkers.length - 2}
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
