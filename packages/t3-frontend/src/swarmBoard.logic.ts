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

export interface SwarmTaskSummary {
  readonly id: string;
  readonly worker: string;
  readonly model: string;
  readonly title: string;
  readonly state: SwarmMemberVisualState;
  readonly t3ThreadId: string | null;
}

export interface SwarmLiveSummary {
  readonly swarmId: string;
  readonly title: string;
  readonly source: SwarmSource | string | null;
  readonly goalLine: string | null;
  readonly workers: readonly SwarmMemberSummary[];
  readonly tasks: readonly SwarmTaskSummary[];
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
  const briefByAgent = new Map<string, string>();
  for (const msg of messages) {
    if (msg.agent) {
      const key = msg.agent.toLowerCase();
      lastPostByAgent.set(key, msg);
      if (isDonePost(msg)) doneAgents.add(key);
    }
    const briefMatch = (msg.text ?? "").match(/^@([a-z0-9][a-z0-9_-]*)\b([\s\S]*)/i);
    if (briefMatch && briefMatch[1]) {
      const targetKey = briefMatch[1].toLowerCase();
      if (!briefByAgent.has(targetKey)) {
        const firstLine = (briefMatch[2] ?? "")
          .replace(/^[\s,:–—-]+/, "")
          .split(/\r?\n/)[0]
          ?.trim();
        if (firstLine) {
          briefByAgent.set(
            targetKey,
            firstLine.length > 100 ? `${firstLine.slice(0, 99)}…` : firstLine,
          );
        }
      }
    }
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

  // Align progress & task ordering 1:1 with Hive Board Tasks (computeTasksData in app.js):
  // prefer narrator workstreams if present; else use explicit plan.threads/plan.tasks;
  // only fall back to scanning roster workers when plan.json defines no explicit tasks.
  const narratorWorkstreams = Array.isArray(data.view?.json?.workstreams)
    ? data.view.json.workstreams.filter((w) => Boolean(w?.title))
    : [];

  const statusRank: Record<SwarmMemberVisualState, number> = {
    working: 0,
    error: 1,
    waiting: 2,
    done: 3,
  };

  let totalWorkers: number;
  let doneCount: number;
  let tasks: SwarmTaskSummary[];
  if (narratorWorkstreams.length > 0) {
    totalWorkers = narratorWorkstreams.length;
    doneCount = narratorWorkstreams.filter((w) => w.state === "done").length;
    tasks = narratorWorkstreams.map((w, idx) => {
      const rawState = (w.state ?? "").toLowerCase();
      const st: SwarmMemberVisualState =
        rawState === "done"
          ? "done"
          : rawState === "active" || rawState === "working"
            ? "working"
            : rawState === "error"
              ? "error"
              : "waiting";
      return {
        id: w.id || `ws-${idx}`,
        worker: w.id || `task-${idx + 1}`,
        model: "",
        title: w.title ?? "",
        state: st,
        t3ThreadId: null,
      };
    });
  } else {
    const workerByKey = new Map(workers.map((w) => [w.name.toLowerCase(), w]));
    const orderedKeys: string[] = [];
    const seenKeys = new Set<string>();
    const rawKeyByLower = new Map<string, string>();
    const stripQuotes = (s: string) => s.trim().replace(/^["']+|["']+$/g, "").trim();
    const rawPlanTasks = data.plan?.tasks;
    const planTasks: Record<string, string> = {};
    if (rawPlanTasks && typeof rawPlanTasks === "object") {
      for (const [k, v] of Object.entries(rawPlanTasks)) {
        const cleanK = stripQuotes(k);
        if (cleanK && typeof v === "string" && !planTasks[cleanK]) {
          planTasks[cleanK] = v;
        }
      }
    }
    const addTaskKey = (k: unknown) => {
      if (typeof k !== "string") return;
      const clean = stripQuotes(k);
      if (!clean || isHiddenRole(clean)) return;
      const lower = clean.toLowerCase();
      if (seenKeys.has(lower)) return;
      if (!workerByKey.has(lower) && !planTasks[clean]) return;
      seenKeys.add(lower);
      orderedKeys.push(lower);
      rawKeyByLower.set(lower, clean);
    };
    const planThreads = Array.isArray(data.plan?.threads) ? data.plan.threads : [];
    for (const th of planThreads) {
      if (Array.isArray(th?.tasks)) th.tasks.forEach(addTaskKey);
    }
    Object.keys(planTasks).forEach(addTaskKey);
    // Only fall back to scanning roster workers when plan.json defines no explicit tasks.
    if (orderedKeys.length === 0) {
      for (const w of workers) {
        addTaskKey(w.name);
      }
    }
    tasks = orderedKeys.map((key) => {
      const worker = workerByKey.get(key);
      const rawName = rawKeyByLower.get(key) ?? worker?.name ?? key;
      const planTitle =
        planTasks && typeof planTasks[rawName] === "string" ? planTasks[rawName].trim() : "";
      const title = planTitle || briefByAgent.get(key) || `Assigned to @${rawName}`;
      const st: SwarmMemberVisualState = worker
        ? worker.state
        : doneAgents.has(key)
          ? "done"
          : "waiting";
      return {
        id: key,
        worker: worker?.name ?? rawName,
        model: worker?.model ?? "",
        title,
        state: st,
        t3ThreadId: worker?.t3ThreadId ?? null,
      };
    });
    totalWorkers = tasks.length;
    doneCount = tasks.filter((t) => t.state === "done").length;
  }

  // Sort tasks by status priority (working -> error -> waiting -> done), preserving plan order within each group.
  tasks = tasks
    .map((task, index) => ({ task, index }))
    .sort((a, b) => statusRank[a.task.state] - statusRank[b.task.state] || a.index - b.index)
    .map(({ task }) => task);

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
    tasks,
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
