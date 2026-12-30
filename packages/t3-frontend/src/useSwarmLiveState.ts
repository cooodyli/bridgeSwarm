import { useCallback, useEffect, useMemo, useState } from "react";
import {
  SWARM_BOARD_BASE_URL,
  resolveSwarmLookupIds,
  summarizeSwarmState,
  type SwarmApiResponse,
  type SwarmListItem,
  type SwarmLiveSummary,
  type SwarmLookupIds,
} from "./swarmBoard.logic.ts";

const DEFAULT_POLL_INTERVAL_MS = 2500;
const DEFAULT_LIST_POLL_INTERVAL_MS = 10000;

export interface UseSwarmLiveStateOptions extends SwarmLookupIds {
  /** Override board server base URL (defaults to http://127.0.0.1:19388). */
  readonly baseUrl?: string | undefined;
  /** Polling interval in ms (defaults to 2500). */
  readonly pollIntervalMs?: number | undefined;
}

export interface UseSwarmLiveStateResult {
  readonly summary: SwarmLiveSummary | null;
  readonly reachable: boolean;
  /** The specific lookup ID (AGY nativeId or bridgeSwarm threadId) that matched, if any. */
  readonly matchedId: string | null;
}

/**
 * Dual-source live state hook that polls the local Hive Board server and matches
 * either an AGY `nativeId` or a bridgeSwarm T3 `threadId`.
 *
 * Accepts either a plain `conversationId: string | null` or `{ nativeId, threadId, baseUrl }`.
 */
export function useSwarmLiveState(
  input: string | null | undefined | UseSwarmLiveStateOptions,
): UseSwarmLiveStateResult {
  const baseUrl = (
    (typeof input === "object" && input !== null ? input.baseUrl : undefined) ??
    SWARM_BOARD_BASE_URL
  ).replace(/\/+$/, "");
  const pollIntervalMs =
    (typeof input === "object" && input !== null ? input.pollIntervalMs : undefined) ??
    DEFAULT_POLL_INTERVAL_MS;

  const lookupIds = useMemo(() => resolveSwarmLookupIds(input), [
    typeof input === "string" || input == null ? input : null,
    typeof input === "object" && input !== null ? input.nativeId : null,
    typeof input === "object" && input !== null ? input.threadId : null,
    typeof input === "object" && input !== null ? input.conversationId : null,
  ]);
  const lookupKey = lookupIds.join("\0");

  const [summary, setSummary] = useState<SwarmLiveSummary | null>(null);
  const [matchedId, setMatchedId] = useState<string | null>(null);
  const [reachable, setReachable] = useState<boolean>(true);

  useEffect(() => {
    if (lookupIds.length === 0) {
      setSummary(null);
      setMatchedId(null);
      return;
    }

    let cancelled = false;
    let timer: ReturnType<typeof setTimeout> | null = null;

    const poll = async () => {
      if (cancelled) return;
      if (typeof document !== "undefined" && document.visibilityState === "hidden") {
        timer = setTimeout(poll, pollIntervalMs);
        return;
      }

      let anyReachable = false;
      let foundSummary: SwarmLiveSummary | null = null;
      let foundId: string | null = null;

      for (const candidateId of lookupIds) {
        try {
          const res = await fetch(
            `${baseUrl}/api/swarm?conversationId=${encodeURIComponent(candidateId)}`,
            { cache: "no-store" },
          );
          if (!res.ok) {
            continue;
          }
          anyReachable = true;
          const data = (await res.json()) as SwarmApiResponse;
          const nextSummary = summarizeSwarmState(data);
          if (nextSummary) {
            foundSummary = nextSummary;
            foundId = candidateId;
            break;
          }
        } catch {
          // Network error or board server down; try remaining candidates or mark unreachable.
        }
      }

      if (!cancelled) {
        setReachable(anyReachable);
        setSummary(foundSummary);
        setMatchedId(foundId);
        timer = setTimeout(poll, pollIntervalMs);
      }
    };

    void poll();
    return () => {
      cancelled = true;
      if (timer) clearTimeout(timer);
    };
  }, [lookupKey, baseUrl, pollIntervalMs]);

  return { summary, reachable, matchedId };
}

export interface UseLocalSwarmListResult {
  readonly swarms: readonly SwarmListItem[];
  readonly reachable: boolean;
  readonly refresh: () => Promise<void>;
}

export function useLocalSwarmList(
  enabled = true,
  baseUrl: string = SWARM_BOARD_BASE_URL,
  pollIntervalMs: number = DEFAULT_LIST_POLL_INTERVAL_MS,
): UseLocalSwarmListResult {
  const cleanBase = baseUrl.replace(/\/+$/, "");
  const [swarms, setSwarms] = useState<readonly SwarmListItem[]>([]);
  const [reachable, setReachable] = useState<boolean>(true);

  const refresh = useCallback(async () => {
    try {
      const res = await fetch(`${cleanBase}/api/swarms`, { cache: "no-store" });
      if (!res.ok) {
        setReachable(false);
        return;
      }
      const data = (await res.json()) as { swarms?: SwarmListItem[] };
      setReachable(true);
      setSwarms(Array.isArray(data.swarms) ? data.swarms : []);
    } catch {
      setReachable(false);
    }
  }, [cleanBase]);

  useEffect(() => {
    if (!enabled) return;
    void refresh();
    const id = setInterval(() => {
      if (typeof document !== "undefined" && document.visibilityState === "hidden") return;
      void refresh();
    }, pollIntervalMs);
    return () => clearInterval(id);
  }, [enabled, refresh, pollIntervalMs]);

  return { swarms, reachable, refresh };
}
