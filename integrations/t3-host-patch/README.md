# T3 Code Host Integration (`@bridgeswarm/t3-frontend`)

This directory contains a thin reference patch (`mount-bridgeswarm.patch`) for mounting the standalone `@bridgeswarm/t3-frontend` React package inside a T3 Code custom frontend (such as `t3code-powertools`) **without** copying UI source files into T3 or overwriting built `dist/` artifacts.

## Prerequisites

1. `bswarm board` is running locally on `http://127.0.0.1:19388` (via `bswarm install` or `bswarm board`).
2. You have a T3 Code web workspace (`apps/web`) or a `t3code-powertools` checkout.

## Step 1: Add `@bridgeswarm/t3-frontend` to the T3 Web App

Link the standalone package from this repository (using `pnpm`, `bun`, or `npm`):

```bash
# Inside your T3 apps/web directory:
pnpm add @bridgeswarm/t3-frontend@file:/path/to/bridge-swarm/packages/t3-frontend
```

`@bridgeswarm/t3-frontend` has zero runtime dependencies (only `react` and `react-dom` peerDependencies) and uses inline SVGs + Tailwind utility classes matching T3's design tokens.

## Step 2: Mount the UI Components

Apply the reference patch or mirror its ~25 lines across the four host mount points:

```bash
# Preview the patch against your T3 checkout first:
git apply --check /path/to/bridge-swarm/integrations/t3-host-patch/mount-bridgeswarm.patch

# Apply if context lines match your T3 version:
git apply /path/to/bridge-swarm/integrations/t3-host-patch/mount-bridgeswarm.patch
```

> **Note:** Because T3 Code's `ChatView.tsx` and `RightPanelSurfaceContent.tsx` evolve across releases, treat `mount-bridgeswarm.patch` as a thin reference diff if line numbers differ in your version.

### What the mount wires up

1. **Dual-source live state (`ChatView.tsx`)**:
   ```tsx
   const { summary: swarmLiveSummary } = useSwarmLiveState({
     nativeId: activeAntigravityConversationId, // matches AGY native /swarm
     threadId: activeThread?.id ?? null,        // matches bridgeSwarm /bswarm
   });
   ```
2. **Composer pulse strip (`ChatView.tsx`)**:
   ```tsx
   <SwarmLiveStrip summary={swarmLiveSummary} onOpenPanel={addSwarmSurfaceStable} />
   ```
3. **Right panel Hive Board + side-thread opening (`RightPanelSurfaceContent.tsx`)**:
   ```tsx
   <SwarmPanel
     nativeId={props.swarmConversationId ?? null}
     threadId={threadRef.threadId}
     theme={resolvedTheme === "dark" ? "dark" : "light"}
     onOpenThread={(threadId) =>
       useRightPanelStore.getState().openThread(threadRef, threadId)
     }
   />
   ```
   When you click a worker node in the embedded Hive Board, `/preload.js` posts `{ type: "bridgeswarm:open-thread", threadId }` to `window.parent`. `SwarmPanel` validates the origin and payload, then invokes `onOpenThread(threadId)` — keeping `@bridgeswarm/t3-frontend` completely decoupled from T3's internal stores.
4. **Details card progress entry (`ThreadDetailsPanel.tsx`) & Tab icon (`RightPanelTabs.tsx`)**:
   - Renders `<SwarmDetailsSection summary={props.swarmSummary ?? null} onOpenSwarmPanel={props.onOpenSwarmPanel} />`
   - Renders `<SwarmGlyph className="size-4 shrink-0" active={swarmActive === true} />` for the `"swarm"` right-panel tab (make sure `"swarm"` is registered as a singleton `RightPanelSurface` kind in `rightPanelStore.ts`).

## Step 3: Verify

1. Start `bswarm board` (or verify `curl http://127.0.0.1:19388/health`).
2. Start or rebuild your T3 web frontend.
3. Open a thread running either `/swarm` (AGY) or `/bswarm` (bridgeSwarm):
   - Confirm `SwarmLiveStrip` appears above the composer with live progress and active workers.
   - Open the Swarm right-panel tab and confirm the Hive Board loads in the matching dark/light theme.
   - Click a worker with a linked T3 thread and confirm it opens in T3's right panel via `onOpenThread`.

## Clean Revert

To completely remove the integration from T3 without leaving any stale files:

```bash
# 1. Revert the host mount patch
git apply -R /path/to/bridge-swarm/integrations/t3-host-patch/mount-bridgeswarm.patch
# (or `git checkout -- apps/web/src/components/ChatView.tsx apps/web/src/components/chat/RightPanelSurfaceContent.tsx apps/web/src/components/chat/ThreadDetailsPanel.tsx apps/web/src/components/RightPanelTabs.tsx`)

# 2. Remove the package dependency
pnpm remove @bridgeswarm/t3-frontend
```
