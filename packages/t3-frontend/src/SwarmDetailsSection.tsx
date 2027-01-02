import { ProviderStatusBadge } from "./ProviderBadge.tsx";
import { SwarmGlyph } from "./SwarmGlyph.tsx";
import type {
  SwarmLiveSummary,
  SwarmMemberVisualState,
  SwarmTaskSummary,
} from "./swarmBoard.logic.ts";

export interface SwarmDetailsSectionProps {
  readonly summary: SwarmLiveSummary | null;
  readonly onOpenSwarmPanel?: (() => void) | undefined;
  readonly onOpenThread?: ((threadId: string) => void) | undefined;
}

const MAX_VISIBLE_TASKS = 5;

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

function taskStatusLabel(state: SwarmMemberVisualState): {
  readonly text: string;
  readonly className: string;
} {
  switch (state) {
    case "working":
      return { text: "Running", className: "text-emerald-600 dark:text-emerald-400" };
    case "error":
      return { text: "Error", className: "text-destructive" };
    case "done":
      return { text: "Done", className: "text-muted-foreground/75" };
    case "waiting":
    default:
      return { text: "Waiting", className: "text-muted-foreground" };
  }
}

/**
 * Swarm progress section inside ThreadDetailsCard:
 * header bar + curved tree-connected list of up to 5 status-ordered tasks
 * with provider icons & status dots, plus a "View all" row when more tasks exist.
 */
export function SwarmDetailsSection({
  summary,
  onOpenSwarmPanel,
  onOpenThread,
}: SwarmDetailsSectionProps) {
  if (!onOpenSwarmPanel || !summary) return null;

  const tasks = summary.tasks ?? [];
  const visibleTasks = tasks.slice(0, MAX_VISIBLE_TASKS);
  const remainingCount = Math.max(0, tasks.length - visibleTasks.length);
  const hasViewAll = remainingCount > 0;

  const handleTaskClick = (task: SwarmTaskSummary) => {
    if (task.t3ThreadId && onOpenThread) {
      onOpenThread(task.t3ThreadId);
      return;
    }
    onOpenSwarmPanel();
  };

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
              {summary.workingCount} running
            </span>
          ) : null}
          <span className="tabular-nums">
            {summary.doneCount}/{summary.totalWorkers}
          </span>
          <ChevronRightIcon className="size-3.5 transition-transform group-hover:translate-x-0.5" />
        </span>
      </button>

      {visibleTasks.length > 0 ? (
        <div className="relative mt-0.5 flex flex-col">
          {visibleTasks.map((task, idx) => {
            const status = taskStatusLabel(task.state);
            const isLast = !hasViewAll && idx === visibleTasks.length - 1;
            return (
              <div key={task.id} className="relative pl-6">
                {!isLast ? (
                  <span
                    aria-hidden
                    className="pointer-events-none absolute bottom-0 left-[15px] top-0 w-px bg-border/80"
                  />
                ) : null}
                <span
                  aria-hidden
                  className="pointer-events-none absolute left-[15px] top-0 h-[50%] w-2.5 rounded-bl-md border-b border-l border-border/80"
                />
                <button
                  type="button"
                  onClick={() => handleTaskClick(task)}
                  title={`@${task.worker}${task.model ? ` (${task.model})` : ""} — ${task.title}`}
                  className="group flex w-full items-center justify-between gap-2 rounded-md px-1.5 py-1 text-left transition-colors hover:bg-muted/60"
                >
                  <span className="flex min-w-0 flex-1 items-center gap-1.5">
                    <ProviderStatusBadge
                      model={task.model}
                      source={summary.source}
                      state={task.state}
                    />
                    <span className="shrink-0 font-mono text-[11px] font-semibold text-foreground">
                      @{task.worker}
                    </span>
                    <span className="min-w-0 flex-1 truncate text-[11px] text-muted-foreground">
                      {task.title}
                    </span>
                  </span>
                  <span className={`shrink-0 text-[10.5px] ${status.className}`}>
                    {status.text}
                  </span>
                </button>
              </div>
            );
          })}

          {hasViewAll ? (
            <div className="relative pl-6">
              <span
                aria-hidden
                className="pointer-events-none absolute left-[15px] top-0 h-[50%] w-2.5 rounded-bl-md border-b border-l border-border/80"
              />
              <button
                type="button"
                onClick={onOpenSwarmPanel}
                className="flex w-full items-center justify-between rounded-md px-1.5 py-1 text-left text-[11px] text-muted-foreground transition-colors hover:bg-muted/60 hover:text-foreground"
              >
                <span>+ View all ({tasks.length})</span>
                <ChevronRightIcon className="size-3 opacity-70" />
              </button>
            </div>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}
