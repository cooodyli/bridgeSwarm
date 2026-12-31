import { SwarmGlyph } from "./SwarmGlyph.tsx";
import type { SwarmLiveSummary } from "./swarmBoard.logic.ts";

export interface SwarmDetailsSectionProps {
  readonly summary: SwarmLiveSummary | null;
  readonly onOpenSwarmPanel?: (() => void) | undefined;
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

/**
 * Compact 1-row Swarm progress entry inside ThreadDetailsCard.
 * Leaves detailed worker listing to the built-in thread relationship section and SwarmPanel.
 */
export function SwarmDetailsSection({ summary, onOpenSwarmPanel }: SwarmDetailsSectionProps) {
  if (!onOpenSwarmPanel || !summary) return null;

  return (
    <div className="border-t border-border/60 pt-1.5">
      <button
        type="button"
        onClick={onOpenSwarmPanel}
        className="group flex w-full items-center justify-between gap-2 rounded-lg px-2 py-1.5 text-left transition-colors hover:bg-muted/70"
        title={`Open Swarm Board: ${summary.title}`}
      >
        <span className="flex min-w-0 items-center gap-2">
          <SwarmGlyph className="size-4 shrink-0" active={summary.workingCount > 0} />
          <span className="truncate text-xs font-medium text-foreground">Swarm Progress</span>
        </span>
        <span className="flex shrink-0 items-center gap-1.5 text-[11px] text-muted-foreground">
          {summary.workingCount > 0 ? (
            <span className="inline-flex items-center gap-1 text-emerald-600 dark:text-emerald-400">
              <span className="size-1.5 rounded-full bg-emerald-500 animate-pulse" />
              {summary.workingCount} active
            </span>
          ) : null}
          <span className="tabular-nums">
            {summary.doneCount}/{summary.totalWorkers}
          </span>
          <ChevronRightIcon className="size-3.5 transition-transform group-hover:translate-x-0.5" />
        </span>
      </button>
    </div>
  );
}
