export const SWARM_BOARD_BASE_URL = "http://127.0.0.1:19388";
export const BRIDGE_SWARM_OPEN_THREAD_EVENT = "bridgeswarm:open-thread" as const;

export type SwarmSource = "agy" | "bridgeswarm";

export interface SwarmListItem {
  readonly swarmId: string;
  readonly title: string;
  readonly source?: SwarmSource | string | null;
  readonly createdAt: string | null;
  readonly updatedAt: string;
  readonly updatedAtMs: number;
  readonly memberCount: number;
  readonly workerCount: number;
  readonly activeWorkers: number;
  readonly killedWorkers: number;
}

export interface SwarmRawMember {
  readonly name?: string;
  readonly conversation_id?: string;
  readonly t3_thread_id?: string;
  readonly role?: string;
  readonly model?: string;
  readonly phase?: string;
  readonly state?: string;
  readonly status?: string;
  readonly wake_mode?: string;
  readonly killed?: boolean;
  readonly activity?: string;
  readonly stepCount?: number;
  readonly postCount?: number;
  readonly unread?: number;
  readonly error?: string | null;
  readonly stuck?: boolean;
}

export interface SwarmRawMessage {
  readonly seq: number;
  readonly agent: string;
  readonly text: string;
  readonly time?: string;
  readonly kind?: string;
}

export interface SwarmApiResponse {
  readonly conversationId?: string | null;
  readonly swarm?: string | null;
  readonly id?: string | null;
  readonly title?: string | null;
  readonly source?: SwarmSource | string | null;
  readonly member?: string | null;
  readonly members?: ReadonlyArray<SwarmRawMember> | Readonly<Record<string, SwarmRawMember>>;
  readonly messages?: ReadonlyArray<SwarmRawMessage>;
  readonly plan?: {
    readonly goal?: { readonly title?: string; readonly line?: string };
    readonly tasks?: Readonly<Record<string, string>>;
    readonly threads?: ReadonlyArray<{
      readonly id?: string;
      readonly title?: string;
      readonly tasks?: ReadonlyArray<string>;
    }>;
  } | null;
  readonly view?: {
    readonly json?: {
      readonly workstreams?: ReadonlyArray<{
        readonly id?: string;
        readonly title?: string;
        readonly state?: string;
      }>;
    } | null;
  } | null;
  readonly systemAttention?: ReadonlyArray<{
    readonly kind?: string;
    readonly title?: string;
    readonly member?: string;
  }>;
}

export type SwarmMemberVisualState = "working" | "waiting" | "done" | "error";

export interface SwarmMemberSummary {
  readonly name: string;
  readonly role: string;
  readonly model: string;
  readonly state: SwarmMemberVisualState;
  readonly activity: string | null;
  readonly unread: number;
  readonly t3ThreadId: string | null;
}

export interface SwarmLiveSummary {
  readonly swarmId: string;
  readonly title: string;
  readonly source: SwarmSource | string | null;
  readonly goalLine: string | null;
  readonly workers: readonly SwarmMemberSummary[];
  readonly totalWorkers: number;
  readonly workingCount: number;
  readonly waitingCount: number;
  readonly doneCount: number;
  readonly errorCount: number;
  readonly isActive: boolean;
  readonly messageCount: number;
  readonly latestMessage: {
    readonly seq: number;
    readonly agent: string;
    readonly preview: string;
    readonly time: string | null;
    readonly isDone: boolean;
  } | null;
}

export interface SwarmLookupIds {
  /** Antigravity native conversation ID (AGY /swarm). */
  readonly nativeId?: string | null | undefined;
  /** T3 thread ID (bridgeSwarm /bswarm). */
  readonly threadId?: string | null | undefined;
  /** Legacy/direct conversation ID alias. */
  readonly conversationId?: string | null | undefined;
}

export interface BridgeSwarmOpenThreadMessage {
  readonly type: typeof BRIDGE_SWARM_OPEN_THREAD_EVENT;
  readonly threadId: string;
}

function normalizeMembers(raw: SwarmApiResponse["members"]): SwarmRawMember[] {
  if (!raw) return [];
  if (Array.isArray(raw)) return raw;
  return Object.entries(raw).map(([name, m]) => ({ ...m, name: m.name ?? name }));
}

const DONE_POST_RE = /^(@[A-Za-z0-9_-]+[\s,:–—-]*)*(?:\*\*|\*|`|_)?\[done\]/i;

export function isDonePost(msg: SwarmRawMessage | undefined): boolean {
  return Boolean(msg && DONE_POST_RE.test(msg.text));
}

function classifyMemberState(
  m: SwarmRawMember,
  lastPost: SwarmRawMessage | undefined,
  swarmClosed: boolean,
): SwarmMemberVisualState {
  if (m.error || m.stuck) return "error";
  if (m.killed || m.phase === "KILLED" || m.state === "killed" || m.status === "killed") {
    return "done";
  }
  const s = (m.state ?? m.status ?? "").toLowerCase();
  if (s === "working" || s === "running" || m.wake_mode === "working") {
    return "working";
  }
  if (lastPost && (swarmClosed || isDonePost(lastPost))) {
    return "done";
  }
  return "waiting";
}

function formatMessagePreview(text: string): string {
  const firstLine = text
    .split(/\r?\n/)
    .map((line) => line.trim())
    .find((line) => line.length > 0);
  if (!firstLine) return "";
  return firstLine.length > 120 ? `${firstLine.slice(0, 119)}…` : firstLine;
}

export function summarizeSwarmState(data: SwarmApiResponse | null): SwarmLiveSummary | null {
  if (!data) return null;
  const swarmId = data.swarm ?? data.id ?? null;
  if (!swarmId) return null;

  const messages = Array.isArray(data.messages) ? data.messages : [];
  const lastPostByAgent = new Map<string, SwarmRawMessage>();
  for (const msg of messages) {
    if (msg.agent) lastPostByAgent.set(msg.agent.toLowerCase(), msg);
  }

  const allMembers = normalizeMembers(data.members);
  const rawWorkers = allMembers.filter((m) => {
    const role = (m.role ?? "").toLowerCase();
    const name = (m.name ?? "").toLowerCase();
    if (role === "coordinator" || name === "coordinator") return false;
    if (role === "narrator" || role === "monitor") return false;
    return Boolean(m.name);
  });

  const anyStillWorking = rawWorkers.some((m) => {
    if (m.killed) return false;
    const s = (m.state ?? m.status ?? "").toLowerCase();
    return s === "working" || s === "running";
  });
  const coordinatorLastPost = lastPostByAgent.get("coordinator");
  const swarmClosed = !anyStillWorking && isDonePost(coordinatorLastPost);

  const workers: SwarmMemberSummary[] = rawWorkers.map((m) => {
    const name = m.name ?? "worker";
    const lastPost = lastPostByAgent.get(name.toLowerCase());
    return {
      name,
      role: m.role ?? "worker",
      model: m.model ?? "",
      state: classifyMemberState(m, lastPost, swarmClosed),
      activity: m.activity?.trim() || null,
      unread: typeof m.unread === "number" ? m.unread : 0,
      t3ThreadId: m.t3_thread_id?.trim() || null,
    };
  });

  const workingCount = workers.filter((w) => w.state === "working").length;
  const waitingCount = workers.filter((w) => w.state === "waiting").length;
  const errorCount = workers.filter((w) => w.state === "error").length;

  // Align doneCount/totalWorkers with official hive.js: prefer narrator workstreams if present,
  // otherwise use worker states (where parked workers whose last post is [done] count as done).
  const narratorWorkstreams = Array.isArray(data.view?.json?.workstreams)
    ? data.view.json.workstreams.filter((w) => Boolean(w?.title))
    : [];
  const totalWorkers =
    narratorWorkstreams.length > 0 ? narratorWorkstreams.length : workers.length;
  const doneCount =
    narratorWorkstreams.length > 0
      ? narratorWorkstreams.filter((w) => w.state === "done").length
      : workers.filter((w) => w.state === "done").length;

  const last = messages.length > 0 ? messages[messages.length - 1] : null;
  const latestMessage = last
    ? {
        seq: last.seq,
        agent: last.agent,
        preview: formatMessagePreview(last.text),
        time: last.time ?? null,
        isDone: isDonePost(last),
      }
    : null;

  return {
    swarmId,
    title: data.title?.trim() || data.plan?.goal?.title?.trim() || "Swarm",
    source: data.source ?? null,
    goalLine: data.plan?.goal?.line?.trim() || null,
    workers,
    totalWorkers,
    workingCount,
    waitingCount,
    doneCount,
    errorCount,
    isActive: workingCount > 0 || errorCount > 0 || (doneCount < totalWorkers && waitingCount > 0),
    messageCount: messages.length,
    latestMessage,
  };
}

/**
 * Resolves ordered, deduplicated candidate swarm IDs for dual-source lookup:
 * AGY native swarms are keyed by `nativeId`, while bridgeSwarm sessions are keyed by T3 `threadId`.
 */
export function resolveSwarmLookupIds(input: string | null | undefined | SwarmLookupIds): string[] {
  const rawList: Array<string | null | undefined> =
    typeof input === "string" || input == null
      ? [input]
      : [input.nativeId, input.threadId, input.conversationId];

  const seen = new Set<string>();
  const out: string[] = [];
  for (const raw of rawList) {
    const trimmed = raw?.trim();
    if (trimmed && !seen.has(trimmed)) {
      seen.add(trimmed);
      out.push(trimmed);
    }
  }
  return out;
}

export function buildSwarmBoardIframeUrl(
  conversationId: string | null,
  theme: "dark" | "light",
  baseUrl: string = SWARM_BOARD_BASE_URL,
): string {
  const cleanBase = baseUrl.replace(/\/+$/, "");
  const params = new URLSearchParams();
  if (conversationId) {
    params.set("conversationId", conversationId);
  }
  params.set("theme", theme);
  return `${cleanBase}/?${params.toString()}`;
}

export function isOpenThreadMessage(data: unknown): data is BridgeSwarmOpenThreadMessage {
  if (!data || typeof data !== "object") return false;
  const candidate = data as Record<string, unknown>;
  return (
    candidate.type === BRIDGE_SWARM_OPEN_THREAD_EVENT &&
    typeof candidate.threadId === "string" &&
    candidate.threadId.trim().length > 0
  );
}
