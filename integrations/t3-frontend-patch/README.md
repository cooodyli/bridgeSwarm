# T3 Code Integration Guide (`bswarm` CLI vs Custom Frontend)

This guide explains **what `bswarm` CLI already handles out of the box** (zero T3 frontend changes required), **when and how to use a custom T3 Code frontend**, and **how to mount the `@bridgeswarm/t3-frontend` React components** cleanly.

---

## 1. Boundary: What `bswarm` CLI Does vs What T3 Custom Frontend Adds

| Capability | `bswarm` CLI / MCP (Standard T3 Code, Zero UI Patch) | T3 Custom Frontend (`@bridgeswarm/t3-frontend`) |
| :--- | :---: | :---: |
| Install single binary, `:19388` Hive Board daemon (`launchd`/`systemd`), skills & MCP config (`bswarm install` / `uninstall`) | **Built-in** | Not needed |
| Run cross-model swarms via `/bswarm` (Codex / Claude / Antigravity / CLI) | **Built-in** | Not needed |
| Manage lifecycle, `depends_on` auto-unlock, `pre_verify_cmd`, 4KB warm `context_files`, `owned_paths` soft guard, loop escalation | **Built-in** | Not needed |
| Zero-token Go stall monitoring (`bswarm board --stall-interval`, `GET /api/swarm/stall`) & terminal TUI (`bswarm watch`) | **Built-in** | Not needed |
| Full Hive Board web UI (`http://127.0.0.1:19388` in T3 Preview tab or browser) | **Built-in** | Embedded natively inside T3's right-panel `swarm` tab |
| Composer pulse strip above input (`SwarmLiveStrip`: pixel bee + `done/total` ring + latest post) | — | **Custom Frontend** |
| Right-hand Thread Details progress entry (`SwarmDetailsSection`) | — | **Custom Frontend** |
| Right-panel `swarm` tab glyph (`SwarmGlyph`, 22×18 chibi pixel queen-bee) | — | **Custom Frontend** |
| Click worker node in Hive Board to open its T3 child thread (`bridgeswarm:open-thread`) | — | **Custom Frontend** |

> **Summary**: 95% of `bridgeSwarm` works with stock T3 Code via `bswarm install` + MCP. You only need a custom T3 frontend if you want the native chrome widgets (`SwarmLiveStrip`, `SwarmDetailsSection`, `SwarmPanel`, `SwarmGlyph`) embedded directly into T3's React shell.

---

## 2. How to Use a Custom Frontend in T3 Code

T3 Code supports loading a locally built `apps/web` `dist/` bundle without modifying the installed desktop app's `app.asar`:

1. **Ensure `bswarm board` is running locally** on `http://127.0.0.1:19388`:
   ```bash
   bswarm install
   curl -sf http://127.0.0.1:19388/health
   ```
2. **Prepare a T3 Code web frontend checkout** (containing `apps/web/src/components/`).
3. **Add or sync the `@bridgeswarm/t3-frontend` components** (Step 3 below).
4. **Build the web frontend** into `dist/`:
   ```bash
   cd /path/to/your-t3-frontend/apps/web
   # Node 22+ with Vite+ (vp):
   NODE_OPTIONS="--experimental-strip-types" ../../node_modules/.bin/vp build
   # (or `pnpm build` depending on your workspace toolchain)
   ```
5. **Point T3 Code to your built `dist/`** (or sync `apps/web/dist/` to your configured custom frontend `dist/` directory), then press **`Cmd+R`** (or restart T3 Code) to reload the new UI.

---

## 3. How to Add & Mount the 4 Swarm Components

`@bridgeswarm/t3-frontend` has zero runtime dependencies (only `react` and `react-dom` peer dependencies) and uses inline SVGs + Tailwind utility classes matching T3's design tokens.

### Option A: Install as a Workspace/File Package (Recommended)

```bash
# Inside your T3 apps/web directory:
pnpm add @bridgeswarm/t3-frontend@file:/path/to/bridge-swarm/packages/t3-frontend
```

### Option B: Direct Source Copy (No `package.json` Change)

Copy the 8 self-contained files from `packages/t3-frontend/src/` directly into `apps/web/src/components/chat/`:

```bash
cp /path/to/bridge-swarm/packages/t3-frontend/src/{SwarmGlyph,SwarmLiveStrip,SwarmDetailsSection,SwarmPanel}.tsx \
   /path/to/bridge-swarm/packages/t3-frontend/src/{swarmBoard.logic,swarmBoard.logic.test,useSwarmLiveState,utils}.ts \
   /path/to/your-t3-frontend/apps/web/src/components/chat/
```

### Mount the 4 Host Integration Points

Apply [`mount-bridgeswarm.patch`](./mount-bridgeswarm.patch) (`git apply --check ...`) or wire the ~25 lines manually across these 4 files:

1. **Dual-source live state + Composer pulse strip (`ChatView.tsx`)**:
   ```tsx
   const { summary: swarmLiveSummary } = useSwarmLiveState({
     nativeId: activeAntigravityConversationId, // matches Antigravity native /swarm
     threadId: routeThreadDetailRef?.threadId ?? threadId ?? null, // matches bridgeSwarm /bswarm
   });

   // Above the composer input:
   <SwarmLiveStrip summary={swarmLiveSummary} onOpenPanel={addSwarmSurfaceStable} />
   ```
2. **Embedded Hive Board right-panel surface (`RightPanelSurfaceContent.tsx`)**:
   ```tsx
   case "swarm":
     return (
       <SwarmPanel
         nativeId={props.swarmConversationId ?? null}
         threadId={threadRef.threadId}
         theme={resolvedTheme === "dark" ? "dark" : "light"}
         onOpenThread={(childThreadId) =>
           useRightPanelStore.getState().openThread(threadRef, childThreadId)
         }
       />
     );
   ```
   When a user clicks a worker node inside the Hive Board iframe, `/preload.js` posts `{ type: "bridgeswarm:open-thread", threadId }` via `window.parent.postMessage`. `SwarmPanel` validates the origin and delegates to `onOpenThread`, keeping `@bridgeswarm/t3-frontend` completely decoupled from T3's internal stores.
3. **Thread Details progress row (`ThreadDetailsPanel.tsx`)**:
   ```tsx
   <SwarmDetailsSection
     summary={props.swarmSummary ?? null}
     onOpenSwarmPanel={props.onOpenSwarmPanel}
   />
   ```
4. **Right-panel tab glyph (`RightPanelTabs.tsx`)**:
   ```tsx
   <SwarmGlyph className="size-4 shrink-0" active={swarmActive === true} />
   ```
   *(Ensure `"swarm"` is registered as a singleton `RightPanelSurface` kind in `rightPanelStore.ts`.)*

---

## 4. Optional: 0-Hop Direct T3 Wake (`BSWARM_T3_WAKE_URL`)

By default, the `t3` driver returns a `t3_thread_send` tool instruction on `@mention` wakes so the coordinator can relay the message. If your T3 Code host exposes a local HTTP wake endpoint that forwards messages directly into a thread, you can eliminate coordinator relay hops:

```bash
export BSWARM_T3_WAKE_URL="http://127.0.0.1:<port>/api/bswarm/wake"
export BSWARM_T3_WAKE_TOKEN="<optional-bearer-token>" # optional
```

### Request Contract

When `BSWARM_T3_WAKE_URL` is set, `t3.Driver.Wake` sends an HTTP `POST` (`Content-Type: application/json`, 5s default timeout, plus `Authorization: Bearer <BSWARM_T3_WAKE_TOKEN>` if configured) with:

```json
{
  "swarm_id": "swarm-123",
  "name": "worker-a",
  "thread_id": "t3-thread-id",
  "message": "[bswarm] You were mentioned on swarm ...",
  "seq": 12,
  "sender": "author"
}
```

### Automatic Silent Fallback

- On any `2xx` HTTP response, `Wake` returns `Delivered: true` with no `Instruction` (true 0-hop wake).
- If `BSWARM_T3_WAKE_URL` is unset, or if the endpoint returns a non-`2xx` status, times out, or is unreachable, `Wake` **silently falls back** to returning the standard `t3_thread_send` tool instruction — never blocking or failing the wake.

---

## 5. Clean Revert

To completely remove the custom frontend integration from T3 without leaving stale files:

```bash
# 1. Revert the host mount patch
git apply -R /path/to/bridge-swarm/integrations/t3-frontend-patch/mount-bridgeswarm.patch
# (or `git checkout -- apps/web/src/components/ChatView.tsx apps/web/src/components/chat/RightPanelSurfaceContent.tsx apps/web/src/components/chat/ThreadDetailsPanel.tsx apps/web/src/components/RightPanelTabs.tsx`)

# 2. Remove the package dependency (if installed via Option A)
pnpm remove @bridgeswarm/t3-frontend
```
