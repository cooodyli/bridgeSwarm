import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { describe, it } from "node:test";
import {
  BRIDGE_SWARM_OPEN_THREAD_EVENT,
  buildSwarmBoardIframeUrl,
  isOpenThreadMessage,
  resolveSwarmLookupIds,
  summarizeSwarmState,
} from "./swarmBoard.logic.ts";
import { resolveSwarmGlyphClassName } from "./utils.ts";

describe("swarmBoard.logic", () => {
  it("returns null when response has no swarm id", () => {
    assert.equal(summarizeSwarmState(null), null);
    assert.equal(summarizeSwarmState({ swarm: null }), null);
  });

  it("summarizes active and completed workers accurately", () => {
    const summary = summarizeSwarmState({
      swarm: "swarm-123",
      title: "Fix P1s",
      source: "bridgeswarm",
      members: [
        { name: "coordinator", role: "coordinator", state: "waiting" },
        {
          name: "dom-fixer",
          role: "worker",
          state: "working",
          activity: "Editing pointer.rs",
          t3_thread_id: "thread-dom-1",
        },
        { name: "qa-verifier", role: "worker", killed: true, phase: "KILLED" },
        { name: "narrator", role: "narrator", state: "waiting" },
      ],
      messages: [
        { seq: 1, agent: "coordinator", text: "@dom-fixer start", time: "17:55:18" },
        {
          seq: 2,
          agent: "qa-verifier",
          text: "@coordinator [done] all passed\nextra line",
          time: "18:01:00",
        },
      ],
    });

    assert.ok(summary !== null);
    assert.equal(summary.source, "bridgeswarm");
    assert.equal(summary.totalWorkers, 2);
    assert.equal(summary.workingCount, 1);
    assert.equal(summary.doneCount, 1);
    assert.equal(summary.isActive, true);
    assert.equal(summary.workers[0]?.activity, "Editing pointer.rs");
    assert.equal(summary.workers[0]?.t3ThreadId, "thread-dom-1");
    assert.equal(summary.latestMessage?.isDone, true);
    assert.equal(summary.latestMessage?.preview, "@coordinator [done] all passed");
  });

  it("counts parked workers whose last board post starts with [done] as completed", () => {
    const summary = summarizeSwarmState({
      swarm: "swarm-live",
      title: "BambuGate",
      members: [
        { name: "coordinator", role: "coordinator", status: "waiting" },
        { name: "frontend-gateway", role: "worker", status: "waiting", killed: false },
        { name: "frontend-workbench", role: "worker", status: "waiting", killed: false },
        { name: "models-polish", role: "worker", status: "killed", killed: true },
        { name: "frontend-materials", role: "worker", status: "waiting", killed: false },
        { name: "qa-verifier", role: "worker", status: "waiting", killed: false },
      ],
      messages: [
        { seq: 8, agent: "frontend-gateway", text: "@coordinator [done] gateway ready" },
        { seq: 11, agent: "frontend-workbench", text: "@coordinator **[done]** workbench done" },
        { seq: 13, agent: "models-polish", text: "@coordinator [done] polish done" },
      ],
    });
    assert.equal(summary?.totalWorkers, 5);
    assert.equal(summary?.doneCount, 3);
  });

  it("builds iframe url with conversationId, theme, and optional custom baseUrl", () => {
    assert.equal(
      buildSwarmBoardIframeUrl("abc-123", "dark"),
      "http://127.0.0.1:19388/?conversationId=abc-123&theme=dark",
    );
    assert.equal(
      buildSwarmBoardIframeUrl(null, "light"),
      "http://127.0.0.1:19388/?theme=light",
    );
    assert.equal(
      buildSwarmBoardIframeUrl("t-99", "dark", "http://127.0.0.1:19399/"),
      "http://127.0.0.1:19399/?conversationId=t-99&theme=dark",
    );
  });

  it("resolves dual-source lookup IDs in priority order without duplicates", () => {
    assert.deepEqual(
      resolveSwarmLookupIds({ nativeId: "agy-conv-1", threadId: "t3-thread-9" }),
      ["agy-conv-1", "t3-thread-9"],
    );
    assert.deepEqual(
      resolveSwarmLookupIds({ nativeId: null, threadId: "t3-thread-9" }),
      ["t3-thread-9"],
    );
    assert.deepEqual(
      resolveSwarmLookupIds({ nativeId: "same-id", threadId: "same-id", conversationId: " " }),
      ["same-id"],
    );
    assert.deepEqual(resolveSwarmLookupIds("direct-id"), ["direct-id"]);
    assert.deepEqual(resolveSwarmLookupIds(null), []);
  });

  it("validates bridgeswarm:open-thread postMessage payloads", () => {
    assert.equal(
      isOpenThreadMessage({ type: BRIDGE_SWARM_OPEN_THREAD_EVENT, threadId: "thread-42" }),
      true,
    );
    assert.equal(
      isOpenThreadMessage({ type: "bridgeswarm:open-thread", threadId: "   " }),
      false,
    );
    assert.equal(
      isOpenThreadMessage({ type: "other:event", threadId: "thread-42" }),
      false,
    );
    assert.equal(isOpenThreadMessage(null), false);
    assert.equal(isOpenThreadMessage("bridgeswarm:open-thread"), false);
  });

  it("defaults SwarmGlyph outer span to size-4 and allows custom size overrides", () => {
    const defaultClasses = resolveSwarmGlyphClassName();
    assert.ok(defaultClasses.split(/\s+/).includes("size-4"));

    const nonSizeOverride = resolveSwarmGlyphClassName("opacity-70");
    assert.ok(nonSizeOverride.split(/\s+/).includes("size-4"));
    assert.ok(nonSizeOverride.split(/\s+/).includes("opacity-70"));

    const sizeOverride = resolveSwarmGlyphClassName("size-8 opacity-70");
    assert.equal(sizeOverride.split(/\s+/).includes("size-4"), false);
    assert.ok(sizeOverride.split(/\s+/).includes("size-8"));
    assert.ok(sizeOverride.split(/\s+/).includes("opacity-70"));

    const whOverride = resolveSwarmGlyphClassName("w-5 h-5");
    assert.equal(whOverride.split(/\s+/).includes("size-4"), false);
    assert.ok(whOverride.split(/\s+/).includes("w-5"));
    assert.ok(whOverride.split(/\s+/).includes("h-5"));

    const glyphSource = readFileSync(new URL("./SwarmGlyph.tsx", import.meta.url), "utf8");
    assert.ok(glyphSource.includes('viewBox="0 0 22 18"'));
    assert.ok(glyphSource.includes('className="h-full w-full overflow-visible"'));
    assert.equal(glyphSource.includes("size-full"), false);
    assert.equal(/hive\.js/i.test(glyphSource), false);
  });

  it("aligns tasks with explicit plan.tasks and sorts by working -> error -> waiting -> done", () => {
    const summary = summarizeSwarmState({
      swarm: "swarm-tasks-order",
      plan: {
        tasks: {
          alpha: "Finished API task",
          beta: "Queued follow-up task",
          gamma: "Active engine task",
        },
      },
      members: [
        { name: "coordinator", role: "coordinator", status: "waiting" },
        { name: "alpha", role: "worker", status: "waiting", wake_mode: "working" },
        { name: "beta", role: "worker", status: "waiting" },
        { name: "gamma", role: "worker", status: "working", t3_thread_id: "thr-gamma" },
        { name: "extra-bench", role: "worker", status: "waiting" },
      ],
      messages: [
        { seq: 1, agent: "alpha", text: "@coordinator [done] alpha complete" },
      ],
    });
    assert.ok(summary);
    assert.equal(summary.totalWorkers, 3);
    assert.equal(summary.doneCount, 1);
    assert.equal(summary.workingCount, 1);
    assert.deepEqual(
      summary.tasks.map((t) => [t.worker, t.state, t.title]),
      [
        ["gamma", "working", "Active engine task"],
        ["beta", "waiting", "Queued follow-up task"],
        ["alpha", "done", "Finished API task"],
      ],
    );
    assert.equal(summary.tasks[0]?.t3ThreadId, "thr-gamma");
  });
});
