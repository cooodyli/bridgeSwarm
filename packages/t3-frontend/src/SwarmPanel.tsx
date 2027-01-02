import { useEffect, useMemo, useRef, useState } from "react";
import { SwarmGlyph } from "./SwarmGlyph.tsx";
import {
  SWARM_BOARD_BASE_URL,
  buildSwarmBoardIframeUrl,
  isOpenThreadMessage,
  resolveSwarmLookupIds,
} from "./swarmBoard.logic.ts";
import { useLocalSwarmList, useSwarmLiveState } from "./useSwarmLiveState.ts";
import { cn } from "./utils.ts";

export interface SwarmPanelProps {
  /** Active Antigravity native conversation ID (optional, for Antigravity /swarm). */
  readonly nativeId?: string | null | undefined;
  /** Active T3 thread ID (optional, for bridgeSwarm /bswarm). */
  readonly threadId?: string | null | undefined;
  /** Legacy/direct conversationId alias. */
  readonly currentConversationId?: string | null | undefined;
  /** Theme forwarded to the embedded board (`?theme=dark|light`). Auto-detected if omitted. */
  readonly theme?: "dark" | "light" | undefined;
  /** Override board server base URL (defaults to http://127.0.0.1:19388). */
  readonly baseUrl?: string | undefined;
  /**
   * Host callback invoked when the embedded Hive Board posts
   * `{ type: "bridgeswarm:open-thread", threadId }` via `window.parent.postMessage`.
   */
  readonly onOpenThread?: ((threadId: string) => void) | undefined;
}

function RefreshCwIcon({ className }: { readonly className?: string }) {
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
      <path d="M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8" />
      <path d="M21 3v5h-5" />
      <path d="M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16" />
      <path d="M8 16H3v5" />
    </svg>
  );
}

function ExternalLinkIcon({ className }: { readonly className?: string }) {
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
      <path d="M15 3h6v6" />
      <path d="M10 14 21 3" />
      <path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6" />
    </svg>
  );
}

function ChevronDownIcon({ className }: { readonly className?: string }) {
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
      <path d="m6 9 6 6 6-6" />
    </svg>
  );
}

function CheckIcon({ className }: { readonly className?: string }) {
  return (
    <svg
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="2.2"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden
      className={className}
    >
      <path d="M20 6 9 17l-5-5" />
    </svg>
  );
}

function detectDocumentTheme(): "dark" | "light" {
  if (typeof document === "undefined") return "light";
  const root = document.documentElement;
  if (root.classList.contains("dark") || root.dataset.theme === "dark") {
    return "dark";
  }
  if (
    typeof window !== "undefined" &&
    typeof window.matchMedia === "function" &&
    window.matchMedia("(prefers-color-scheme: dark)").matches
  ) {
    return "dark";
  }
  return "light";
}

function resolveOrigin(url: string): string | null {
  try {
    return new URL(url).origin;
  } catch {
    return null;
  }
}

export function SwarmPanel({
  nativeId,
  threadId,
  currentConversationId,
  theme,
  baseUrl = SWARM_BOARD_BASE_URL,
  onOpenThread,
}: SwarmPanelProps) {
  const { swarms, reachable, refresh } = useLocalSwarmList(true, baseUrl);
  // Always follow the active conversation by default; user may manually inspect another swarm from the selector.
  const [manualOverrideId, setManualOverrideId] = useState<string | null>(null);
  const [reloadNonce, setReloadNonce] = useState(0);
  const [menuOpen, setMenuOpen] = useState(false);
  const iframeRef = useRef<HTMLIFrameElement | null>(null);
  const menuContainerRef = useRef<HTMLDivElement | null>(null);
  const onOpenThreadRef = useRef(onOpenThread);
  onOpenThreadRef.current = onOpenThread;

  const candidateIds = useMemo(
    () => resolveSwarmLookupIds({ nativeId, threadId, conversationId: currentConversationId }),
    [nativeId, threadId, currentConversationId],
  );
  const candidateKey = candidateIds.join("\0");

  // Reset manual override & close menu whenever the user switches to a different thread/conversation.
  useEffect(() => {
    setManualOverrideId(null);
    setMenuOpen(false);
  }, [candidateKey]);

  // Close custom switcher popover on outside click or Escape.
  useEffect(() => {
    if (!menuOpen || typeof document === "undefined") return;

    const handlePointerDown = (event: MouseEvent) => {
      if (
        menuContainerRef.current &&
        event.target instanceof Node &&
        !menuContainerRef.current.contains(event.target)
      ) {
        setMenuOpen(false);
      }
    };
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        setMenuOpen(false);
      }
    };

    document.addEventListener("mousedown", handlePointerDown);
    document.addEventListener("keydown", handleKeyDown);
    return () => {
      document.removeEventListener("mousedown", handlePointerDown);
      document.removeEventListener("keydown", handleKeyDown);
    };
  }, [menuOpen]);

  // Listen for postMessage events from the embedded Hive Board (e.g. clicking a worker to open its T3 thread).
  useEffect(() => {
    if (typeof window === "undefined") return;
    const expectedOrigin = resolveOrigin(baseUrl);

    const handleMessage = (event: MessageEvent) => {
      if (expectedOrigin && event.origin && event.origin !== expectedOrigin) {
        return;
      }
      if (
        iframeRef.current?.contentWindow &&
        event.source &&
        event.source !== iframeRef.current.contentWindow
      ) {
        return;
      }
      if (isOpenThreadMessage(event.data)) {
        onOpenThreadRef.current?.(event.data.threadId.trim());
      }
    };

    window.addEventListener("message", handleMessage);
    return () => window.removeEventListener("message", handleMessage);
  }, [baseUrl]);

  const matchedCurrentItem =
    candidateIds
      .map((id) => swarms.find((s) => s.swarmId === id))
      .find((item) => item !== undefined) ?? null;

  const primaryCurrentId = matchedCurrentItem?.swarmId ?? candidateIds[0] ?? null;
  const effectiveId = manualOverrideId ?? primaryCurrentId;
  const themeMode: "dark" | "light" = theme ?? detectDocumentTheme();
  const iframeUrl = buildSwarmBoardIframeUrl(effectiveId, themeMode, baseUrl);
  const selectedItem = swarms.find((s) => s.swarmId === effectiveId) ?? null;
  const { summary: selectedSummary } = useSwarmLiveState(effectiveId, baseUrl);
  const selectedWorkingCount = selectedSummary?.workingCount ?? 0;
  const selectedActive = selectedWorkingCount > 0;
  const selectedTaskProgress =
    selectedSummary && selectedSummary.totalWorkers > 0
      ? `${selectedSummary.doneCount}/${selectedSummary.totalWorkers}`
      : null;
  const currentHasSwarm = matchedCurrentItem !== null;
  const candidateSet = new Set(candidateIds);
  const otherSwarms = swarms.filter((s) => !candidateSet.has(s.swarmId));

  const displayHost = baseUrl.replace(/^https?:\/\//, "").replace(/\/+$/, "");

  const isViewingCurrent = manualOverrideId === null;
  const triggerLabel = isViewingCurrent
    ? currentHasSwarm
      ? matchedCurrentItem.title
      : "No active Swarm (type /swarm or /bswarm)"
    : (selectedItem?.title ?? manualOverrideId ?? "Select Swarm");

  if (!reachable) {
    return (
      <div className="flex h-full flex-col items-center justify-center gap-3 p-6 text-center">
        <SwarmGlyph className="size-8 opacity-70" />
        <div className="space-y-1">
          <p className="text-sm font-medium text-foreground">Local Swarm Board unreachable</p>
          <p className="text-xs text-muted-foreground">
            Ensure the local board daemon on <code className="font-mono">{displayHost}</code> is running (run{" "}
            <code className="font-mono">bswarm board</code>).
          </p>
        </div>
        <button
          type="button"
          onClick={() => void refresh()}
          className="inline-flex items-center gap-1.5 rounded-md border border-border bg-card px-3 py-1.5 text-xs font-medium text-foreground hover:bg-muted"
        >
          <RefreshCwIcon className="size-3.5" />
          Retry Connection
        </button>
      </div>
    );
  }

  return (
    <div className="flex h-full w-full flex-col overflow-hidden bg-background">
      <div className="relative z-20 flex shrink-0 items-center gap-2 border-b border-border/70 bg-card/60 px-3 py-1.5">
        <SwarmGlyph className="size-4 shrink-0" active={selectedActive} />

        {/* Custom Theme-Matched Swarm Session Switcher */}
        <div ref={menuContainerRef} className="relative min-w-0 flex-1">
          <button
            type="button"
            aria-haspopup="listbox"
            aria-expanded={menuOpen}
            aria-label="Select Swarm session"
            onClick={() => setMenuOpen((prev) => !prev)}
            className={cn(
              "flex w-full min-w-0 items-center justify-between gap-2 rounded-lg border px-2.5 py-1 text-left text-xs transition-colors",
              menuOpen
                ? "border-border bg-muted/70 text-foreground"
                : "border-border/70 bg-background/90 text-foreground hover:border-border hover:bg-muted/40",
            )}
          >
            <span className="flex min-w-0 flex-1 items-center gap-1.5">
              {isViewingCurrent ? (
                <span className="shrink-0 rounded bg-primary/10 px-1.5 py-0.5 text-[10px] font-semibold text-primary">
                  Current
                </span>
              ) : selectedItem?.source === "bridgeswarm" ? (
                <span className="shrink-0 rounded bg-sky-500/12 px-1.5 py-0.5 text-[10px] font-semibold text-sky-600 dark:text-sky-400">
                  bridgeSwarm
                </span>
              ) : null}
              <span className="min-w-0 flex-1 truncate font-medium">{triggerLabel}</span>
              {selectedActive ? (
                <span className="inline-flex shrink-0 items-center gap-1 text-[10.5px] font-medium text-emerald-600 dark:text-emerald-400">
                  <span className="size-1.5 rounded-full bg-emerald-500 animate-pulse" />
                  {selectedTaskProgress ?? selectedWorkingCount}
                </span>
              ) : selectedTaskProgress ? (
                <span className="shrink-0 text-[10.5px] font-mono text-muted-foreground">
                  {selectedTaskProgress}
                </span>
              ) : null}
            </span>
            <ChevronDownIcon
              className={cn(
                "size-3.5 shrink-0 text-muted-foreground transition-transform duration-150",
                menuOpen && "rotate-180",
              )}
            />
          </button>

          {menuOpen ? (
            <div
              role="listbox"
              aria-label="Swarm sessions"
              className="absolute left-0 right-0 top-[calc(100%+4px)] z-50 max-h-72 overflow-y-auto rounded-xl border border-border/80 bg-popover/98 p-1 text-popover-foreground shadow-lg backdrop-blur-md"
            >
              <div className="px-2 py-1 text-[10px] font-semibold uppercase tracking-wider text-muted-foreground">
                Current Thread
              </div>
              <button
                type="button"
                role="option"
                aria-selected={isViewingCurrent}
                onClick={() => {
                  setManualOverrideId(null);
                  setMenuOpen(false);
                }}
                className={cn(
                  "flex w-full items-center gap-2 rounded-lg px-2 py-1.5 text-left text-xs transition-colors",
                  isViewingCurrent
                    ? "bg-accent text-accent-foreground font-medium"
                    : "hover:bg-muted/70 text-foreground",
                )}
              >
                <CheckIcon
                  className={cn(
                    "size-3.5 shrink-0 text-primary",
                    isViewingCurrent ? "opacity-100" : "opacity-0",
                  )}
                />
                <span className="min-w-0 flex-1 truncate">
                  {currentHasSwarm
                    ? matchedCurrentItem.title
                    : "No active Swarm · type /swarm or /bswarm"}
                </span>
                {matchedCurrentItem && matchedCurrentItem.activeWorkers > 0 ? (
                  <span className="inline-flex shrink-0 items-center gap-1 text-[10.5px] text-emerald-600 dark:text-emerald-400">
                    <span className="size-1.5 rounded-full bg-emerald-500 animate-pulse" />
                    {matchedCurrentItem.activeWorkers} active
                  </span>
                ) : null}
              </button>

              {otherSwarms.length > 0 ? (
                <>
                  <div className="my-1 border-t border-border/60" />
                  <div className="px-2 py-1 text-[10px] font-semibold uppercase tracking-wider text-muted-foreground">
                    Other Swarms ({otherSwarms.length})
                  </div>
                  {otherSwarms.map((item) => {
                    const isSelected = manualOverrideId === item.swarmId;
                    return (
                      <button
                        key={item.swarmId}
                        type="button"
                        role="option"
                        aria-selected={isSelected}
                        onClick={() => {
                          setManualOverrideId(item.swarmId);
                          setMenuOpen(false);
                        }}
                        className={cn(
                          "flex w-full items-center gap-2 rounded-lg px-2 py-1.5 text-left text-xs transition-colors",
                          isSelected
                            ? "bg-accent text-accent-foreground font-medium"
                            : "hover:bg-muted/70 text-foreground",
                        )}
                      >
                        <CheckIcon
                          className={cn(
                            "size-3.5 shrink-0 text-primary",
                            isSelected ? "opacity-100" : "opacity-0",
                          )}
                        />
                        <span className="min-w-0 flex-1 truncate">{item.title}</span>
                        {item.source === "bridgeswarm" ? (
                          <span className="shrink-0 rounded bg-sky-500/12 px-1.5 py-0.5 text-[10px] font-medium text-sky-600 dark:text-sky-400">
                            bridgeSwarm
                          </span>
                        ) : null}
                        {item.activeWorkers > 0 ? (
                          <span className="inline-flex shrink-0 items-center gap-1 text-[10.5px] text-emerald-600 dark:text-emerald-400">
                            <span className="size-1.5 rounded-full bg-emerald-500 animate-pulse" />
                            {item.activeWorkers} active
                          </span>
                        ) : null}
                      </button>
                    );
                  })}
                </>
              ) : null}
            </div>
          ) : null}
        </div>

        <button
          type="button"
          onClick={() => {
            void refresh();
            setReloadNonce((n) => n + 1);
          }}
          title="Refresh Board"
          className="inline-flex size-6 shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground"
        >
          <RefreshCwIcon className="size-3.5" />
        </button>
        <a
          href={iframeUrl}
          target="_blank"
          rel="noopener noreferrer"
          title="Open in Browser"
          className="inline-flex size-6 shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground"
        >
          <ExternalLinkIcon className="size-3.5" />
        </a>
      </div>

      <iframe
        ref={iframeRef}
        key={`${iframeUrl}:${reloadNonce}`}
        src={iframeUrl}
        title="Swarm Board"
        className={cn(
          "h-full w-full flex-1 border-0 bg-background",
          menuOpen && "pointer-events-none",
        )}
      />
    </div>
  );
}
