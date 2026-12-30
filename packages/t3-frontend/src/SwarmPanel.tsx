import { useEffect, useMemo, useRef, useState } from "react";
import { SwarmGlyph } from "./SwarmGlyph.tsx";
import {
  SWARM_BOARD_BASE_URL,
  buildSwarmBoardIframeUrl,
  isOpenThreadMessage,
  resolveSwarmLookupIds,
} from "./swarmBoard.logic.ts";
import { useLocalSwarmList } from "./useSwarmLiveState.ts";

export interface SwarmPanelProps {
  /** Active Antigravity native conversation ID (optional, for AGY /swarm). */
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
  const iframeRef = useRef<HTMLIFrameElement | null>(null);
  const onOpenThreadRef = useRef(onOpenThread);
  onOpenThreadRef.current = onOpenThread;

  const candidateIds = useMemo(
    () => resolveSwarmLookupIds({ nativeId, threadId, conversationId: currentConversationId }),
    [nativeId, threadId, currentConversationId],
  );
  const candidateKey = candidateIds.join("\0");

  // Reset manual override whenever the user switches to a different thread/conversation.
  useEffect(() => {
    setManualOverrideId(null);
  }, [candidateKey]);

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
  const selectedActive = (selectedItem?.activeWorkers ?? 0) > 0;
  const currentHasSwarm = matchedCurrentItem !== null;
  const candidateSet = new Set(candidateIds);
  const otherSwarms = swarms.filter((s) => !candidateSet.has(s.swarmId));

  const displayHost = baseUrl.replace(/^https?:\/\//, "").replace(/\/+$/, "");

  if (!reachable) {
    return (
      <div className="flex h-full flex-col items-center justify-center gap-3 p-6 text-center">
        <SwarmGlyph className="size-8 opacity-70" />
        <div className="space-y-1">
          <p className="text-sm font-medium text-foreground">本地 Swarm 看板服务未响应</p>
          <p className="text-xs text-muted-foreground">
            请确认本机常驻服务 <code className="font-mono">{displayHost}</code> 已启动（运行{" "}
            <code className="font-mono">bswarm board</code>）。
          </p>
        </div>
        <button
          type="button"
          onClick={() => void refresh()}
          className="inline-flex items-center gap-1.5 rounded-md border border-border bg-card px-3 py-1.5 text-xs font-medium text-foreground hover:bg-muted"
        >
          <RefreshCwIcon className="size-3.5" />
          重试连接
        </button>
      </div>
    );
  }

  return (
    <div className="flex h-full w-full flex-col overflow-hidden bg-background">
      <div className="flex shrink-0 items-center gap-2 border-b border-border/70 bg-card/60 px-3 py-1.5">
        <SwarmGlyph className="size-4 shrink-0" active={selectedActive} />
        <select
          aria-label="选择 Swarm 会话"
          value={manualOverrideId ?? "__current__"}
          onChange={(e) =>
            setManualOverrideId(e.target.value === "__current__" ? null : e.target.value)
          }
          className="min-w-0 flex-1 truncate rounded-md border border-border/70 bg-background px-2 py-1 text-xs text-foreground focus:outline-none focus:ring-1 focus:ring-ring"
        >
          <option value="__current__">
            {currentHasSwarm
              ? `当前对话：${matchedCurrentItem.title}`
              : "当前对话（尚无 Swarm · 输入 /swarm 或 /bswarm 启动）"}
          </option>
          {otherSwarms.map((item) => (
            <option key={item.swarmId} value={item.swarmId}>
              其他对话：{item.title}
              {item.source === "bridgeswarm" ? " [bridgeSwarm]" : ""}
              {item.activeWorkers > 0 ? ` · ${item.activeWorkers} 运行中` : ""}
            </option>
          ))}
        </select>

        <button
          type="button"
          onClick={() => {
            void refresh();
            setReloadNonce((n) => n + 1);
          }}
          title="刷新看板"
          className="inline-flex size-6 shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground"
        >
          <RefreshCwIcon className="size-3.5" />
        </button>
        <a
          href={iframeUrl}
          target="_blank"
          rel="noopener noreferrer"
          title="在外部浏览器打开"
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
        className="h-full w-full flex-1 border-0 bg-background"
      />
    </div>
  );
}
