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
  hasAnyDonePost: boolean,
  swarmClosed: boolean,
): SwarmMemberVisualState {
  if (m.error || m.stuck) return "error";
  if (m.killed || m.phase === "KILLED" || m.state === "killed" || m.status === "killed") {
    return "done";
  }
  const s = (m.state ?? m.status ?? m.wake_mode ?? "").toLowerCase();
  if (s === "working" || s === "running") {
    return "working";
  }
  if (hasAnyDonePost || (lastPost && (swarmClosed || isDonePost(lastPost)))) {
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
  const doneAgents = new Set<string>();
  for (const msg of messages) {
    if (!msg.agent) continue;
    const key = msg.agent.toLowerCase();
    lastPostByAgent.set(key, msg);
    if (isDonePost(msg)) doneAgents.add(key);
  }

  const allMembers = normalizeMembers(data.members);
  const roleByName = new Map<string, string>();
  for (const m of allMembers) {
    if (m.name) roleByName.set(m.name.toLowerCase(), (m.role ?? "").toLowerCase());
  }
  const isHiddenRole = (name: string, role?: string) => {
    const n = name.toLowerCase();
    const r = (role ?? roleByName.get(n) ?? "").toLowerCase();
    return r === "coordinator" || n === "coordinator" || r === "narrator" || r === "monitor";
  };

  const rawWorkers = allMembers.filter((m) => Boolean(m.name) && !isHiddenRole(m.name!, m.role));

  const anyStillWorking = rawWorkers.some((m) => {
    if (m.killed) return false;
    const s = (m.state ?? m.status ?? m.wake_mode ?? "").toLowerCase();
    return s === "working" || s === "running";
  });
  const coordinatorLastPost = lastPostByAgent.get("coordinator");
  const swarmClosed = !anyStillWorking && isDonePost(coordinatorLastPost);

  const workers: SwarmMemberSummary[] = rawWorkers.map((m) => {
    const name = m.name ?? "worker";
    const key = name.toLowerCase();
    const lastPost = lastPostByAgent.get(key);
    return {
      name,
      role: m.role ?? "worker",
      model: m.model ?? "",
      state: classifyMemberState(m, lastPost, doneAgents.has(key), swarmClosed),
      activity: m.activity?.trim() || null,
      unread: typeof m.unread === "number" ? m.unread : 0,
      t3ThreadId: m.t3_thread_id?.trim() || null,
    };
  });

  const workingCount = workers.filter((w) => w.state === "working").length;
  const waitingCount = workers.filter((w) => w.state === "waiting").length;
  const errorCount = workers.filter((w) => w.state === "error").length;

  // Align progress semantics 1:1 with Hive Board Tasks (computeTasksData in app.js):
  // prefer narrator workstreams if present; else use explicit plan.threads/plan.tasks;
  // only fall back to scanning roster workers when plan.json defines no explicit tasks.
  const narratorWorkstreams = Array.isArray(data.view?.json?.workstreams)
    ? data.view.json.workstreams.filter((w) => Boolean(w?.title))
    : [];

  let totalWorkers: number;
  let doneCount: number;
  if (narratorWorkstreams.length > 0) {
    totalWorkers = narratorWorkstreams.length;
    doneCount = narratorWorkstreams.filter((w) => w.state === "done").length;
  } else {
    const workerStateByName = new Map(workers.map((w) => [w.name.toLowerCase(), w.state]));
    const taskKeys = new Set<string>();
    const addTaskKey = (k: unknown) => {
      if (typeof k !== "string" || !k) return;
      if (isHiddenRole(k)) return;
      const lower = k.toLowerCase();
      if (!workerStateByName.has(lower) && !data.plan?.tasks?.[k]) return;
      taskKeys.add(lower);
    };
    const planThreads = Array.isArray(data.plan?.threads) ? data.plan.threads : [];
    for (const th of planThreads) {
      if (Array.isArray(th?.tasks)) th.tasks.forEach(addTaskKey);
    }
    const planTasks = data.plan?.tasks;
    if (planTasks && typeof planTasks === "object") {
      Object.keys(planTasks).forEach(addTaskKey);
    }
    // Only fall back to scanning roster workers when plan.json defines no explicit tasks.
    if (taskKeys.size === 0) {
      for (const w of workers) {
        taskKeys.add(w.name.toLowerCase());
      }
    }
    totalWorkers = taskKeys.size;
    doneCount = 0;
    for (const key of taskKeys) {
      const st = workerStateByName.get(key);
      if (st === "done" || (st === undefined && doneAgents.has(key))) {
        doneCount += 1;
      }
    }
  }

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
