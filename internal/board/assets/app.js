/*
 * BridgeSwarm Board — Clean-Room Frontend Application
 * MIT Licensed — 5-tab live swarm dashboard (Overview, Tasks, Board, Members, Raw).
 */
(() => {
  'use strict';

  const Bees = window.BridgeBees;
  const $ = (id) => document.getElementById(id);

  const POLL_LIVE_MS = 1600;
  const POLL_IDLE_MS = 3000;
  const POLL_HIDDEN_MS = 30000;
  const REPLAY_STEP_MS = 950;
  const TABS = ['overview', 'tasks', 'feed', 'members', 'raw'];

  const ICON_OPEN_THREAD = '<svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="2" y="2.5" width="12" height="11" rx="2"/><path d="M10 2.5v11M5 6.5h2.5M5 9.5h2.5"/></svg>';
  const ICON_VIEW_BOARD = '<svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M2.5 3.5h11a1 1 0 0 1 1 1v6.5a1 1 0 0 1-1 1H6l-3 2v-2h-.5a1 1 0 0 1-1-1V4.5a1 1 0 0 1 1-1Z"/><path d="M5 6.8h6M5 9.2h4"/></svg>';
  const ICON_CHECK = '<svg width="12" height="12" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3.5 8.5 6.5 11.5 12.5 5"/></svg>';
  const ICON_PLAY = '<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polygon points="6 4 20 12 6 20 6 4"/></svg>';
  const ICON_PAUSE = '<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="6" y="4" width="4" height="16" rx="1"/><rect x="14" y="4" width="4" height="16" rx="1"/></svg>';

  const params = new URLSearchParams(window.location.search || '');
  const pinnedSwarmId = Boolean((params.get('conversationId') || params.get('id') || '').trim());
  const initialTab = normalizeTab(params.get('tab'));

  const state = {
    view: 'loading', // loading | board | empty
    swarmId: window.sidecar?.conversationId || params.get('conversationId') || params.get('id') || '',
    swarms: [],
    etag: '',
    snap: null,
    tab: TABS.includes(initialTab) ? initialTab : 'overview',
    tasksMode: 'status',   // status | group
    tasksFilter: 'all',    // all | active | waiting | done
    rawKind: 'members',    // members | board | plan | swarm
    rawData: null,
    rawKey: '',
    expandedSeqs: new Set(),
    ovOpenAcc: new Set(),
    stickBottom: true,
    // Memoization keys for zero-flicker polling
    lastFeedSig: '',
    lastFeedStatusSig: '',
    lastTasksKey: '',
    lastMembersKey: '',
    lastMembersStructKey: '',
    lastSummaryKey: '',
    lastGoalKey: '',
    lastFilterOptionsSig: '',
  };

  // Overview 360° topology state
  const ovFlow = {
    allLinks: false,
    selected: null,
    hovered: null,
    replayActive: false,
    playing: false,
    replayIdx: null,
    timer: null,
    lastTickerSeq: null,
    scale: 1,
    tx: 0,
    ty: 0,
    autoFit: null,
    autoCameraKey: null,
    userZoomed: false,
    animRaf: 0,
    panning: false,
    panMoved: false,
    startX: 0,
    startY: 0,
    origTx: 0,
    origTy: 0,
    dragNode: null,
    dragStartX: 0,
    dragStartY: 0,
    dragOrigX: 0,
    dragOrigY: 0,
    dragMoved: false,
    nodeOffsets: new Map(), // memberName -> { dx, dy }
  };

  // ---------- Helpers ----------

  function normalizeTab(t) {
    if (!t) return '';
    const v = String(t).toLowerCase();
    if (v === 'board') return 'feed';
    if (v === 'team' || v === 'graph') return 'members';
    return v;
  }

  function esc(v) {
    return String(v ?? '')
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;');
  }

  function isControl(m) {
    return Boolean(m && m.control);
  }

  function isRoleWorker(m) {
    return Boolean(m && (m.roleWorker || m.role === 'monitor'));
  }

  function visibleMembers(snap = state.snap) {
    if (!snap || !Array.isArray(snap.members)) return [];
    return snap.members.filter((m) => !isRoleWorker(m));
  }

  function graphMsgs(snap = state.snap) {
    if (!snap || !Array.isArray(snap.messages)) return [];
    return snap.messages.filter((m) => !isControl(m));
  }

  function parsePlan(snap = state.snap) {
    if (!snap || !snap.plan) return null;
    if (typeof snap.plan === 'object') return snap.plan;
    try { return JSON.parse(snap.plan); } catch { return null; }
  }

  function stripLeadingMentions(text) {
    return String(text || '').replace(/^(?:\s*@[a-z0-9][a-z0-9_-]*[,:]?\s*)+/i, '');
  }

  function cleanSnippet(raw, maxLen = 200) {
    let txt = stripLeadingMentions(raw || '')
      .replace(/^\s*(?:\*\*|\*|`|_)?\[(done|stall)\](?:\*\*|\*|`|_)?(?:\s*[:–—-]?\s*|$)/i, '')
      .replace(/```[\s\S]*?```/g, '[code]')
      .replace(/[`*_#>-]+/g, ' ')
      .replace(/\s+/g, ' ')
      .trim();
    if (txt.length > maxLen) txt = txt.slice(0, maxLen - 1).trimEnd() + '…';
    return txt;
  }

  function workerDoneSet(msgs) {
    const done = new Set();
    for (const m of msgs || []) {
      if (!m || isControl(m)) continue;
      const stripped = stripLeadingMentions(m.text || '');
      if (/^\s*(?:\*\*|\*|`|_)?\[done\]/i.test(stripped)) {
        done.add(m.agent);
      }
    }
    return done;
  }

  function fmtClock(m) {
    if (!m) return '';
    if (m.ts) {
      const d = new Date(m.ts);
      if (!Number.isNaN(d.getTime())) {
        return d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false });
      }
    }
    const raw = String(m.time || '');
    const match = raw.match(/(\d{2}:\d{2})/);
    return match ? match[1] : '';
  }

  function renderModelPendant(model, driver) {
    const label = Bees.formatModelLabel(model);
    if (!label) return '';
    const prov = Bees.classifyProvider(model, driver, state.snap?.origin || '');
    return `<span class="model-pendant" title="${esc(prov.label + ' · ' + (model || label))}">` +
      `${Bees.providerIconSvg(prov.cls, 12)}` +
      `<span class="mp-label">${esc(label)}</span>` +
      `</span>`;
  }

  let toastTimer = 0;
  function toast(msg) {
    const el = $('toast');
    if (!el) return;
    el.textContent = String(msg || '');
    el.classList.remove('hidden');
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => el.classList.add('hidden'), 2800);
  }

  window.addEventListener('bridgeswarm:toast', (ev) => {
    if (ev?.detail?.message) toast(ev.detail.message);
  });

  function openThread(convId) {
    if (!convId) return;
    if (window.sidecar?.ui?.toggleConversation) {
      window.sidecar.ui.toggleConversation(convId);
      return;
    }
    if (navigator.clipboard?.writeText) {
      navigator.clipboard.writeText(String(convId)).then(
        () => toast(`Copied thread ID: ${String(convId).slice(0, 14)}…`),
        () => toast(`Thread ID: ${String(convId).slice(0, 14)}…`)
      );
    } else {
      toast(`Thread ID: ${String(convId).slice(0, 14)}…`);
    }
  }

  // Safe Markdown renderer (code fences, inline code, bold, italic, links, lists).
  function renderMarkdown(raw) {
    const src = String(raw || '').replace(/\r\n/g, '\n');
    const codeBlocks = [];
    const withPlaceholders = src.replace(/```([a-z0-9_-]*)\n([\s\S]*?)```/gi, (_, _lang, code) => {
      const idx = codeBlocks.length;
      codeBlocks.push(`<pre><code>${esc(code.replace(/\n$/, ''))}</code></pre>`);
      return `\x00CODE${idx}\x00`;
    });

    const inline = (line) => {
      let s = esc(line);
      s = s.replace(/`([^`]+)`/g, (_, c) => `<code>${c}</code>`);
      s = s.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>');
      s = s.replace(/\*([^*]+)\*/g, '<em>$1</em>');
      s = s.replace(/\[([^\]]+)\]\((https?:\/\/[^\s)]+)\)/g, '<a href="$2" target="_blank" rel="noopener noreferrer">$1</a>');
      s = s.replace(/(^|[\s(])@([a-z0-9][a-z0-9_-]*)/gi, (all, pre, name) => {
        const isAll = name.toLowerCase() === 'all';
        const col = isAll ? '#6366f1' : Bees.memberColor(name);
        return `${pre}<span class="to-pill${isAll ? ' is-all' : ''}" style="--mc:${esc(col)}" data-mention-filter="${esc(name)}">@${esc(name)}</span>`;
      });
      return s;
    };

    const lines = withPlaceholders.split('\n');
    let out = '';
    let inUl = false;
    let inOl = false;
    const closeLists = () => {
      if (inUl) { out += '</ul>'; inUl = false; }
      if (inOl) { out += '</ol>'; inOl = false; }
    };

    for (const line of lines) {
      const trimmed = line.trim();
      const cbMatch = trimmed.match(/^\x00CODE(\d+)\x00$/);
      if (cbMatch) {
        closeLists();
        out += codeBlocks[Number(cbMatch[1])];
        continue;
      }
      if (!trimmed) {
        closeLists();
        continue;
      }
      const ulMatch = line.match(/^\s*[-*]\s+(.+)$/);
      if (ulMatch) {
        if (inOl) { out += '</ol>'; inOl = false; }
        if (!inUl) { out += '<ul>'; inUl = true; }
        out += `<li>${inline(ulMatch[1])}</li>`;
        continue;
      }
      const olMatch = line.match(/^\s*\d+\.\s+(.+)$/);
      if (olMatch) {
        if (inUl) { out += '</ul>'; inUl = false; }
        if (!inOl) { out += '<ol>'; inOl = true; }
        out += `<li>${inline(olMatch[1])}</li>`;
        continue;
      }
      closeLists();
      out += `<p>${inline(line)}</p>`;
    }
    closeLists();
    return out;
  }

  // ---------- View & Tab Switching ----------

  function showView(view) {
    if (state.view === view) return;
    state.view = view;
    $('loading')?.classList.toggle('hidden', view !== 'loading');
    $('board')?.classList.toggle('hidden', view !== 'board');
    $('empty')?.classList.toggle('hidden', view !== 'empty');
    if (view === 'board' && state.snap) renderActiveTab();
  }

  function selectTab(rawTab, focus = false) {
    const tab = TABS.includes(normalizeTab(rawTab)) ? normalizeTab(rawTab) : 'overview';
    state.tab = tab;
    document.querySelectorAll('.tab').forEach((btn) => {
      const on = btn.dataset.tab === tab;
      btn.classList.toggle('active', on);
      btn.setAttribute('aria-selected', String(on));
      btn.tabIndex = on ? 0 : -1;
      if (on && focus) btn.focus();
    });
    document.querySelectorAll('.tab-body').forEach((sec) => {
      sec.classList.toggle('active', sec.id === `tab-${tab}`);
    });
    renderActiveTab();
    updateJumpButton();
  }

  function renderActiveTab() {
    if (!state.snap) return;
    if (state.tab === 'overview') renderOverview();
    else if (state.tab === 'tasks') renderTasks();
    else if (state.tab === 'feed') renderFeed();
    else if (state.tab === 'members') renderMembers();
    else if (state.tab === 'raw') renderRaw();
  }

  function goToPost(seq) {
    selectTab('feed');
    requestAnimationFrame(() => {
      const el = $('feed')?.querySelector(`[data-seq="${seq}"]`);
      if (el) {
        el.scrollIntoView({ behavior: 'smooth', block: 'center' });
        el.classList.add('is-highlight');
        setTimeout(() => el.classList.remove('is-highlight'), 1800);
      }
    });
  }

  // ---------- Data Polling & Swarm Switcher ----------

  async function fetchJson(url) {
    const res = await fetch(url, { cache: 'no-store' });
    if (!res.ok) throw new Error(`${url}: ${res.status}`);
    return res.json();
  }

  async function refreshSwarmsList() {
    try {
      const data = await fetchJson('/api/swarms');
      const list = Array.isArray(data?.swarms) ? data.swarms : [];
      state.swarms = list;
      renderSwarmSwitcher();
      if (!state.swarmId && list.length > 0) {
        state.swarmId = list[0].swarmId;
      }
    } catch {
      // Ignore transient discovery errors.
    }
  }

  function getCustomSelectMenu(wrap) {
    if (!wrap) return null;
    if (wrap._cselectMenu) return wrap._cselectMenu;
    const menu = wrap.querySelector('.cselect-menu');
    if (menu) {
      wrap._cselectMenu = menu;
      menu._cselectWrap = wrap;
    }
    return menu;
  }

  function renderSwarmSwitcher() {
    const wrap = $('swarm-switcher');
    if (!wrap) return;
    const btn = $('swarm-title-btn');
    const canSwitch = !pinnedSwarmId && state.swarms.length > 1;
    wrap.classList.toggle('can-switch', canSwitch);
    if (btn) {
      btn.disabled = !canSwitch;
      if (canSwitch) {
        btn.title = `Switch swarm (${state.swarms.length} available)`;
      } else {
        btn.removeAttribute('title');
      }
    }
    if (!canSwitch) {
      closeAllPopovers();
      return;
    }
    const menu = getCustomSelectMenu(wrap);
    if (menu) {
      menu.innerHTML = state.swarms.map((sw) => {
        const active = sw.swarmId === state.swarmId;
        const title = sw.title || sw.swarmId;
        return `<button type="button" class="cselect-opt${active ? ' active' : ''}" data-cselect-val="${esc(sw.swarmId)}">` +
          `<span>${esc(title)}</span>` +
          `<span class="mt-meta-seq">${sw.memberCount}m</span>` +
          `</button>`;
      }).join('');
    }
  }

  function switchSwarm(nextId) {
    if (!nextId || nextId === state.swarmId) return;
    state.swarmId = nextId;
    state.etag = '';
    state.snap = null;
    state.rawData = null;
    state.rawKey = '';
    state.lastFeedSig = '';
    state.lastFeedStatusSig = '';
    state.lastTasksKey = '';
    state.lastMembersKey = '';
    state.lastMembersStructKey = '';
    state.lastSummaryKey = '';
    state.lastGoalKey = '';
    ovFlowReset();
    pollNow();
  }

  let pollTimer = 0;
  async function pollNow() {
    clearTimeout(pollTimer);
    try {
      if (!state.swarmId || !state.swarms.length) {
        await refreshSwarmsList();
      }
      if (!state.swarmId) {
        showView('empty');
        schedulePoll(POLL_IDLE_MS);
        return;
      }
      const q = new URLSearchParams({
        conversationId: state.swarmId,
        omitRaw: '1',
      });
      if (state.etag) q.set('etag', state.etag);
      const data = await fetchJson(`/api/swarm?${q.toString()}`);
      if (!data || !data.swarm) {
        await refreshSwarmsList();
        if (!state.snap) showView('empty');
        schedulePoll(POLL_IDLE_MS);
        return;
      }
      if (!data.unchanged) {
        applySnapshot(data);
      }
      schedulePoll(document.hidden ? POLL_HIDDEN_MS : POLL_LIVE_MS);
    } catch {
      schedulePoll(POLL_IDLE_MS);
    }
  }

  function schedulePoll(ms) {
    clearTimeout(pollTimer);
    pollTimer = setTimeout(pollNow, ms);
  }

  function applySnapshot(snap) {
    const prevHead = state.snap?.head || 0;
    state.snap = snap;
    state.etag = snap.etag || '';
    showView('board');
    renderHeaderMeta();
    updateFilterOptions();
    renderActiveTab();
    if (state.tab === 'feed') syncFeedAvatars();
    if (snap.head > prevHead && prevHead > 0) {
      const liveEl = $('live');
      if (liveEl) {
        liveEl.classList.add('flash');
        setTimeout(() => liveEl.classList.remove('flash'), 600);
      }
    }
  }

  // ---------- Header Meta & Task Model ----------

  function computeTasksData(snap = state.snap) {
    if (!snap) return { items: [], groups: [], total: 0, done: 0, active: 0, waiting: 0 };
    const list = visibleMembers(snap);
    const byName = new Map(list.map((m) => [m.name, m]));
    const allByName = new Map((snap.members || []).map((m) => [m.name, m]));
    const msgs = graphMsgs(snap);
    const doneSet = workerDoneSet(msgs);
    const plan = parsePlan(snap) || {};
    const stripTaskQuotes = (v) => String(v || '').trim().replace(/^["']+|["']+$/g, '').trim();
    const rawPlanTasks = (plan.tasks && typeof plan.tasks === 'object') ? plan.tasks : {};
    const planTasks = {};
    for (const [k, v] of Object.entries(rawPlanTasks)) {
      const ck = stripTaskQuotes(k);
      if (ck && typeof v === 'string' && !planTasks[ck]) planTasks[ck] = v;
    }
    const planThreads = Array.isArray(plan.threads) ? plan.threads : [];

    const latestByAgent = new Map();
    const donePostByAgent = new Map();
    const briefByAgent = new Map();
    for (let i = msgs.length - 1; i >= 0; i--) {
      const msg = msgs[i];
      if (!latestByAgent.has(msg.agent)) {
        latestByAgent.set(msg.agent, { seq: msg.seq, text: cleanSnippet(msg.text, 220) });
      }
      if (!donePostByAgent.has(msg.agent) && /\[done\]/i.test(msg.text || '')) {
        donePostByAgent.set(msg.agent, { seq: msg.seq, text: cleanSnippet(msg.text, 240) });
      }
    }
    for (const msg of msgs) {
      const match = (msg.text || '').match(/^@([a-z0-9][a-z0-9_-]*)\b([\s\S]*)/i);
      if (match && !briefByAgent.has(match[1])) {
        const firstLine = (match[2] || '').replace(/^[\s,:–—-]+/, '').split('\n')[0].trim();
        if (firstLine) briefByAgent.set(match[1], cleanSnippet(firstLine, 140));
      }
    }

    const orderedNames = [];
    const seen = new Set();
    const addName = (n) => {
      if (!n || typeof n !== 'string' || seen.has(n)) return;
      const rawM = allByName.get(n);
      if (rawM && (rawM.role === 'coordinator' || rawM.name === 'coordinator' || isRoleWorker(rawM))) return;
      const m = byName.get(n);
      if (!m && !planTasks[n]) return;
      seen.add(n);
      orderedNames.push(n);
    };
    for (const th of planThreads) {
      if (Array.isArray(th?.tasks)) th.tasks.forEach(addName);
    }
    Object.keys(planTasks).forEach(addName);
    // Only fall back to scanning roster workers when plan.json defines no explicit tasks.
    if (!orderedNames.length) {
      list.forEach((m) => addName(m.name));
    }

    const itemsByName = new Map();
    const items = orderedNames.map((name) => {
      const m = byName.get(name) || null;
      const isKilled = Boolean(m?.killed);
      const isWorking = !isKilled && m?.status === 'working';
      const isDone = !isWorking && (doneSet.has(name) || isKilled);
      const status = isWorking ? 'active' : (isDone ? 'done' : 'waiting');
      const title = (typeof planTasks[name] === 'string' && planTasks[name].trim())
        ? planTasks[name].trim()
        : (briefByAgent.get(name) || `Assigned to @${name}`);
      const last = latestByAgent.get(name);
      const donePost = donePostByAgent.get(name);
      const liveActivity = (m?.activity || m?.status_text || '').trim();
      const excerpt = (isWorking && liveActivity)
        ? liveActivity
        : (isDone && donePost?.text ? donePost.text : (last?.text || ''));
      const lastSeq = (isDone && donePost?.seq) || Number(m?.lastPostSeq) || last?.seq || 0;
      const item = { name, title, status, member: m, isWorking, isDone, isKilled, excerpt, lastSeq, groupTitle: '' };
      itemsByName.set(name, item);
      return item;
    });

    const groups = [];
    const placed = new Set();
    for (const th of planThreads) {
      if (!th || !th.title || !Array.isArray(th.tasks)) continue;
      const gItems = [];
      for (const n of th.tasks) {
        const it = itemsByName.get(n);
        if (it && !placed.has(n)) {
          placed.add(n);
          it.groupTitle = th.title;
          gItems.push(it);
        }
      }
      if (gItems.length) {
        const desc = th.goal || th.summary || th.description || '';
        groups.push({ id: th.id || th.title, title: th.title, goal: String(desc).trim(), items: gItems });
      }
    }
    const leftovers = items.filter((it) => !placed.has(it.name));
    if (leftovers.length) {
      groups.push({
        id: '__other',
        title: groups.length ? 'Other tasks' : 'Swarm tasks',
        goal: '',
        items: leftovers,
      });
    }

    let done = 0, active = 0, waiting = 0;
    for (const it of items) {
      if (it.status === 'active') active++;
      else if (it.status === 'done') done++;
      else waiting++;
    }
    return { items, groups, total: items.length, done, active, waiting };
  }

  function renderHeaderMeta() {
    const s = state.snap;
    if (!s) return;
    const titleEl = $('swarm-title');
    if (titleEl) {
      const title = s.title || s.id || 'Untitled swarm';
      if (titleEl.textContent !== title) titleEl.textContent = title;
      titleEl.title = `${title} (${s.id || ''})`;
    }
    const team = visibleMembers(s).filter((m) => !m.killed);
    const tasks = computeTasksData(s);
    const tcEl = $('tab-count-tasks');
    if (tcEl) tcEl.textContent = tasks.total > 0 ? `${tasks.done}/${tasks.total}` : '';
    const fcEl = $('tab-count-feed');
    if (fcEl) fcEl.textContent = s.head ? String(s.head) : '';
    const mcEl = $('tab-count-members');
    if (mcEl) mcEl.textContent = team.length ? String(team.length) : '';
  }

  // =========================================================================
  // Tab 1: Overview — Goal + 360° Omnidirectional Topology + Collapsible List
  // =========================================================================

  function ovFlowReset() {
    ovFlowPauseReplay();
    ovFlow.replayActive = false;
    ovFlow.replayIdx = null;
    ovFlow.allLinks = false;
    ovFlow.selected = null;
    ovFlow.hovered = null;
    ovFlowCancelAnim();
    ovFlow.userZoomed = false;
    ovFlow.autoFit = null;
    ovFlow.autoCameraKey = null;
    ovFlow.scale = 1;
    ovFlow.tx = 0;
    ovFlow.ty = 0;
    ovFlow.nodeOffsets.clear();
  }

  function ovFlowApplyViewport() {
    const wrap = $('ov-flow-wrap');
    const stage = $('ov-flow-canvas')?.querySelector('.ovf-stage');
    if (!wrap || !stage) return;
    const s = Math.max(0.45, Math.min(2.4, ovFlow.scale || 1));
    const tx = ovFlow.tx || 0;
    const ty = ovFlow.ty || 0;
    const wrapW = Math.max(320, wrap.clientWidth || 720);
    const wrapH = Math.max(300, wrap.clientHeight || 440);

    // Crisp vector SVG scaling via viewBox (zero raster blur at any zoom level).
    const svg = stage.querySelector('.ovf-svg');
    if (svg) {
      svg.setAttribute('width', String(wrapW));
      svg.setAttribute('height', String(wrapH));
      const vbX = (-tx / s).toFixed(2);
      const vbY = (-ty / s).toFixed(2);
      const vbW = (wrapW / s).toFixed(2);
      const vbH = (wrapH / s).toFixed(2);
      svg.setAttribute('viewBox', `${vbX} ${vbY} ${vbW} ${vbH}`);
    }

    // Razor-sharp HTML node cards: position in screen space + CSS zoom (NO transform: scale).
    stage.querySelectorAll('.ovf-card[data-x]').forEach((card) => {
      const wx = Number(card.dataset.x) || 0;
      const wy = Number(card.dataset.y) || 0;
      card.style.zoom = s.toFixed(4);
      card.style.left = `${(wx + tx / s).toFixed(2)}px`;
      card.style.top = `${(wy + ty / s).toFixed(2)}px`;
    });
  }

  function ovFlowCancelAnim() {
    if (ovFlow.animRaf) {
      cancelAnimationFrame(ovFlow.animRaf);
      ovFlow.animRaf = 0;
    }
  }

  function ovFlowAnimateTo(targetScale, targetTx, targetTy, durMs = 340) {
    ovFlowCancelAnim();
    const s0 = ovFlow.scale || 1;
    const tx0 = ovFlow.tx || 0;
    const ty0 = ovFlow.ty || 0;
    const s1 = Math.max(0.45, Math.min(2.4, targetScale));
    if (durMs <= 0 || (Math.abs(s1 - s0) < 0.001 && Math.abs(targetTx - tx0) < 0.5 && Math.abs(targetTy - ty0) < 0.5)) {
      ovFlow.scale = s1;
      ovFlow.tx = targetTx;
      ovFlow.ty = targetTy;
      ovFlowApplyViewport();
      return;
    }
    const t0 = performance.now();
    const step = (now) => {
      const p = Math.min(1, (now - t0) / durMs);
      const ease = 1 - Math.pow(1 - p, 3);
      ovFlow.scale = s0 + (s1 - s0) * ease;
      ovFlow.tx = tx0 + (targetTx - tx0) * ease;
      ovFlow.ty = ty0 + (targetTy - ty0) * ease;
      ovFlowApplyViewport();
      if (p < 1) {
        ovFlow.animRaf = requestAnimationFrame(step);
      } else {
        ovFlow.animRaf = 0;
      }
    };
    ovFlow.animRaf = requestAnimationFrame(step);
  }

  function ovFlowFocusNode(name, durMs = 380) {
    const wrap = $('ov-flow-wrap');
    const stage = $('ov-flow-canvas')?.querySelector('.ovf-stage');
    if (!wrap || !stage || !name) return;
    const card = stage.querySelector(`.ovf-card[data-member="${CSS.escape(name)}"]`);
    if (!card) return;
    const wx = Number(card.dataset.x) || 0;
    const wy = Number(card.dataset.y) || 0;
    // Frame slightly toward the coordinator so the connecting arc stays in view.
    const coordCard = stage.querySelector('.ovf-card.is-coord');
    const cx = coordCard && coordCard !== card ? (wx * 0.72 + (Number(coordCard.dataset.x) || wx) * 0.28) : wx;
    const cy = coordCard && coordCard !== card ? (wy * 0.72 + (Number(coordCard.dataset.y) || wy) * 0.28) : wy;
    const baseScale = ovFlow.autoFit?.scale || 1;
    const nextScale = Math.min(1.42, Math.max(1.18, baseScale * 1.32));
    const wrapW = Math.max(320, wrap.clientWidth || 720);
    const wrapH = Math.max(300, wrap.clientHeight || 440);
    const nextTx = wrapW / 2 - cx * nextScale;
    const nextTy = wrapH / 2 - cy * nextScale;
    ovFlow.userZoomed = true;
    ovFlowAnimateTo(nextScale, nextTx, nextTy, durMs);
  }

  function ovFlowFit(animate = false) {
    ovFlow.userZoomed = false;
    const target = ovFlow.autoFit || { scale: 1, tx: 0, ty: 0 };
    if (animate) {
      ovFlowAnimateTo(target.scale, target.tx, target.ty, 360);
    } else {
      ovFlowCancelAnim();
      ovFlow.scale = target.scale;
      ovFlow.tx = target.tx;
      ovFlow.ty = target.ty;
      ovFlowApplyViewport();
    }
  }

  function ovFlowZoomBy(factor) {
    const wrap = $('ov-flow-wrap');
    if (!wrap) return;
    const prev = ovFlow.scale;
    const next = Math.max(0.45, Math.min(2.4, prev * factor));
    if (Math.abs(next - prev) < 0.0005) return;
    const cx = wrap.clientWidth / 2;
    const cy = wrap.clientHeight / 2;
    ovFlow.userZoomed = true;
    const nextTx = cx - ((cx - ovFlow.tx) * next) / prev;
    const nextTy = cy - ((cy - ovFlow.ty) * next) / prev;
    ovFlowAnimateTo(next, nextTx, nextTy, 220);
  }

  function ovFlowPauseReplay() {
    if (ovFlow.timer) {
      clearTimeout(ovFlow.timer);
      ovFlow.timer = null;
    }
    ovFlow.playing = false;
  }

  function ovFlowExitReplay() {
    ovFlowPauseReplay();
    ovFlow.replayActive = false;
    ovFlow.replayIdx = null;
    renderOverviewFlow();
  }

  function ovFlowStepReplay(delta) {
    const all = graphMsgs();
    if (!all.length) return;
    ovFlowPauseReplay();
    ovFlow.replayActive = true;
    const base = ovFlow.replayIdx === null ? all.length : ovFlow.replayIdx;
    ovFlow.replayIdx = Math.max(1, Math.min(all.length, base + delta));
    renderOverviewFlow();
  }

  function ovFlowScheduleNext(delay = REPLAY_STEP_MS) {
    if (ovFlow.timer) clearTimeout(ovFlow.timer);
    ovFlow.timer = setTimeout(ovFlowTick, delay);
  }

  function ovFlowTick() {
    ovFlow.timer = null;
    const all = graphMsgs();
    if (!ovFlow.playing || !ovFlow.replayActive || ovFlow.replayIdx === null) return;
    if (ovFlow.replayIdx >= all.length) {
      ovFlowExitReplay();
      return;
    }
    ovFlow.replayIdx += 1;
    renderOverviewFlow();
    if (ovFlow.replayIdx >= all.length) {
      ovFlow.timer = setTimeout(() => {
        ovFlow.timer = null;
        if (ovFlow.playing && ovFlow.replayActive) ovFlowExitReplay();
      }, 1200);
      return;
    }
    ovFlowScheduleNext(REPLAY_STEP_MS);
  }

  function ovFlowToggleReplay() {
    if (ovFlow.playing) {
      ovFlowPauseReplay();
      renderOverviewFlow();
      return;
    }
    const all = graphMsgs();
    if (!all.length) return;
    if (!ovFlow.replayActive || ovFlow.replayIdx === null || ovFlow.replayIdx >= all.length) {
      ovFlow.replayIdx = 1;
    }
    ovFlow.replayActive = true;
    ovFlow.playing = true;
    renderOverviewFlow();
    if (all.length <= 1) {
      ovFlow.timer = setTimeout(() => {
        ovFlow.timer = null;
        if (ovFlow.playing && ovFlow.replayActive) ovFlowExitReplay();
      }, 1200);
    } else {
      ovFlowScheduleNext(REPLAY_STEP_MS);
    }
  }

  function cardEdgePoint(center, w, h, target, inset = 2) {
    const dx = target.x - center.x;
    const dy = target.y - center.y;
    if (!dx && !dy) return { x: center.x, y: center.y };
    const hw = Math.max(10, w / 2 - inset);
    const hh = Math.max(10, h / 2 - inset);
    const scale = 1 / Math.max(Math.abs(dx) / hw, Math.abs(dy) / hh);
    return { x: center.x + dx * scale, y: center.y + dy * scale };
  }

  function quadArc(a, b, bend = 0.08, badgeT = 0.5) {
    const dx = b.x - a.x;
    const dy = b.y - a.y;
    const dist = Math.hypot(dx, dy) || 1;
    const curve = Math.min(40, Math.max(10, dist * bend));
    const mx = (a.x + b.x) / 2 - (dy / dist) * curve;
    const my = (a.y + b.y) / 2 + (dx / dist) * curve;
    const u = 1 - badgeT;
    return {
      d: `M${a.x.toFixed(1)},${a.y.toFixed(1)} Q${mx.toFixed(1)},${my.toFixed(1)} ${b.x.toFixed(1)},${b.y.toFixed(1)}`,
      bx: u * u * a.x + 2 * u * badgeT * mx + badgeT * badgeT * b.x,
      by: u * u * a.y + 2 * u * badgeT * my + badgeT * badgeT * b.y,
    };
  }

  function ovFlowApplyFocus() {
    const stage = $('ov-flow-canvas')?.querySelector('.ovf-stage');
    if (!stage) return;
    const focus = ovFlow.hovered || ovFlow.selected;
    stage.classList.toggle('has-focus', Boolean(focus));
    stage.classList.toggle('show-all-links', ovFlow.allLinks);
    if (!focus) {
      stage.querySelectorAll('.ovf-card, .ovf-link-group').forEach((el) => {
        el.classList.remove('hl', 'dimmed');
      });
      return;
    }
    const connected = new Set([focus]);
    stage.querySelectorAll('.ovf-link-group').forEach((g) => {
      const hit = g.dataset.from === focus || g.dataset.to === focus;
      g.classList.toggle('hl', hit);
      g.classList.toggle('dimmed', !hit);
      if (hit) {
        connected.add(g.dataset.from);
        connected.add(g.dataset.to);
      }
    });
    stage.querySelectorAll('.ovf-card').forEach((c) => {
      c.classList.toggle('dimmed', !connected.has(c.dataset.member));
    });
  }

  function renderOverviewGoal() {
    const goalEl = $('ov-goal');
    const s = state.snap;
    if (!goalEl || !s) return;
    const plan = parsePlan(s) || {};
    const tasks = computeTasksData(s);
    const title = (typeof plan.goal === 'string' && plan.goal.trim())
      ? plan.goal.trim()
      : (s.title || 'Swarm coordination');
    const pct = tasks.total > 0 ? Math.round((tasks.done / tasks.total) * 100) : 0;
    const key = `${title}|${tasks.done}/${tasks.total}`;
    if (key === state.lastGoalKey && !goalEl.classList.contains('hidden')) return;
    state.lastGoalKey = key;
    goalEl.classList.remove('hidden');
    goalEl.innerHTML = `<div class="ov-goal-top">` +
      `<span class="ov-goal-kicker">Goal</span>` +
      (tasks.total > 0
        ? `<div class="ov-goal-prog"><div class="prog-track"><div class="prog-fill" style="width:${pct}%"></div></div><span class="ov-goal-pct">${tasks.done}/${tasks.total} done</span></div>`
        : '') +
      `</div>` +
      `<p class="ov-goal-title">${esc(title)}</p>`;
  }

  function renderOverviewFlow() {
    const card = $('ov-flow-card');
    const canvas = $('ov-flow-canvas');
    const wrap = $('ov-flow-wrap');
    const tickerEl = $('ov-flow-ticker');
    const s = state.snap;
    if (!card || !canvas || !s) return;

    const list = visibleMembers(s);
    if (!list.length) {
      card.classList.add('hidden');
      return;
    }
    card.classList.remove('hidden');

    const all = graphMsgs(s);
    const replaying = Boolean(ovFlow.replayActive && ovFlow.replayIdx !== null);
    const upto = replaying ? Math.max(0, Math.min(ovFlow.replayIdx, all.length)) : all.length;
    const shownMsgs = replaying ? all.slice(0, upto) : all;
    const current = shownMsgs.length ? shownMsgs[shownMsgs.length - 1] : null;
    const doneSet = workerDoneSet(shownMsgs);

    // Sync top bar controls
    const prevBtn = $('ov-flow-prev');
    const nextBtn = $('ov-flow-next');
    const repBtn = $('ov-flow-replay');
    const stepLbl = $('ov-flow-step-label');
    const liveBtn = $('ov-flow-live');
    const allBtn = $('ov-flow-all');

    if (prevBtn) prevBtn.disabled = !all.length || (replaying && upto <= 1);
    if (nextBtn) nextBtn.disabled = !all.length || (replaying && upto >= all.length);
    if (repBtn) {
      const isPlaying = Boolean(replaying && ovFlow.playing);
      const isPaused = Boolean(replaying && !ovFlow.playing);
      repBtn.classList.toggle('is-playing', isPlaying);
      repBtn.classList.toggle('is-paused', isPaused);
      repBtn.setAttribute('aria-pressed', String(isPlaying));
      const mode = isPlaying ? 'pause' : 'play';
      if (repBtn.dataset.iconMode !== mode) {
        repBtn.dataset.iconMode = mode;
        repBtn.innerHTML = isPlaying ? ICON_PAUSE : ICON_PLAY;
      }
      const tip = isPlaying ? 'Pause' : (isPaused ? 'Resume' : 'Replay');
      repBtn.dataset.tip = tip;
      repBtn.setAttribute('aria-label', tip);
      repBtn.disabled = !all.length;
    }
    if (stepLbl) {
      const stepText = `#${upto} / ${all.length}`;
      if (stepLbl.textContent !== stepText) stepLbl.textContent = stepText;
    }
    if (liveBtn) {
      liveBtn.classList.toggle('is-live', !replaying);
      liveBtn.setAttribute('aria-pressed', String(!replaying));
      const liveTip = replaying ? 'Live — jump to latest' : 'Live (latest)';
      liveBtn.dataset.tip = liveTip;
      liveBtn.title = liveTip;
    }
    if (allBtn) {
      allBtn.classList.toggle('on', ovFlow.allLinks);
      allBtn.setAttribute('aria-pressed', String(ovFlow.allLinks));
      allBtn.dataset.tip = ovFlow.allLinks ? 'Hide all links' : 'All links';
    }

    const coord = list.find((m) => m.role === 'coordinator' || m.name === 'coordinator') || list[0];
    const workers = list.filter((m) => m !== coord);

    // Count messages & pairwise edges
    const msgCounts = new Map();
    const pairTotals = new Map();
    for (const m of shownMsgs) {
      msgCounts.set(m.agent, (msgCounts.get(m.agent) || 0) + 1);
      for (const t of (m.mentions || [])) {
        if (!t || t === m.agent) continue;
        const a = m.agent < t ? m.agent : t;
        const b = m.agent < t ? t : m.agent;
        const key = `${a}|${b}`;
        let entry = pairTotals.get(key);
        if (!entry) {
          entry = { a, b, total: 0 };
          pairTotals.set(key, entry);
        }
        entry.total += 1;
      }
    }
    const maxEdgeCount = Math.max(1, ...[...pairTotals.values()].map((p) => p.total));
    const curTargets = new Set(current ? (current.mentions || []).filter((t) => t !== current.agent) : []);
    const isCurEdge = (from, to) => Boolean(current && current.agent === from && (curTargets.has(to) || current.all));

    // Radial 360° layout with anti-overlap spacing + per-node drag offsets
    const availW = Math.max(360, wrap?.clientWidth || 720);
    const H = Math.max(410, Math.min(480, Math.round(availW * 0.56)));
    if (wrap) wrap.style.height = `${H}px`;

    const coordW = 196;
    const coordH = 66;
    const workerW = 188;
    const workerH = 66;
    const nW = workers.length;
    const rx = nW <= 2 ? 220 : Math.max(210, Math.min(300, 170 + nW * 16));
    const ry = nW <= 2 ? 120 : Math.max(155, Math.min(210, 130 + nW * 9));

    const baseCenter = new Map();
    baseCenter.set(coord.name, { x: 0, y: 0 });
    for (let i = 0; i < nW; i++) {
      const ang = -Math.PI / 2 + (2 * Math.PI * i) / Math.max(1, nW);
      baseCenter.set(workers[i].name, { x: Math.cos(ang) * rx, y: Math.sin(ang) * ry });
    }

    // Apply per-node drag offsets
    const nodeCenter = new Map();
    for (const m of list) {
      const b = baseCenter.get(m.name) || { x: 0, y: 0 };
      const off = ovFlow.nodeOffsets.get(m.name) || { dx: 0, dy: 0 };
      nodeCenter.set(m.name, { x: b.x + off.dx, y: b.y + off.dy });
    }

    // Compute bounding box & normalize to positive stage coordinates
    let minX = Infinity, maxX = -Infinity, minY = Infinity, maxY = -Infinity;
    for (const m of list) {
      const p = nodeCenter.get(m.name);
      const w = m === coord ? coordW : workerW;
      const h = m === coord ? coordH : workerH;
      minX = Math.min(minX, p.x - w / 2);
      maxX = Math.max(maxX, p.x + w / 2);
      minY = Math.min(minY, p.y - h / 2 - 22);
      maxY = Math.max(maxY, p.y + h / 2);
    }
    const pad = 34;
    const stageW = Math.max(520, Math.round(maxX - minX + pad * 2));
    const stageH = Math.max(360, Math.round(maxY - minY + pad * 2));
    const shiftX = -minX + pad;
    const shiftY = -minY + pad;
    for (const p of nodeCenter.values()) {
      p.x += shiftX;
      p.y += shiftY;
    }
    const cc = nodeCenter.get(coord.name);

    const fitScale = Math.min(1, (availW - 20) / stageW, (H - 20) / stageH);
    const fitTx = Math.round((availW - stageW * fitScale) / 2);
    const fitTy = Math.round((H - stageH * fitScale) / 2);
    ovFlow.autoFit = { scale: fitScale, tx: fitTx, ty: fitTy };
    const isInitialStage = !canvas.querySelector('.ovf-stage');
    if (isInitialStage && !ovFlow.userZoomed) {
      ovFlow.scale = fitScale;
      ovFlow.tx = fitTx;
      ovFlow.ty = fitTy;
    }

    // Build SVG links + soft comet packets
    let defsSvg = '';
    let linksSvg = '';
    let packetsSvg = '';
    let pidSeq = 0;

    const addComet = (pathId, col, continuous) => {
      const dur = continuous ? '1.9s' : '0.92s';
      const rep = continuous ? 'repeatCount="indefinite"' : 'repeatCount="1" fill="freeze"';
      packetsSvg += `<g class="ovf-comet">` +
        `<circle r="5" fill="${esc(col)}" opacity="0.22"><animateMotion class="dot-anim" dur="${dur}" ${rep}><mpath href="#${pathId}"/></animateMotion></circle>` +
        `<circle r="2.6" fill="${esc(col)}" opacity="0.96"><animateMotion class="dot-anim" dur="${dur}" ${rep}><mpath href="#${pathId}"/></animateMotion></circle>` +
        `</g>`;
    };

    // Backbone Coordinator <-> Worker links (solid soft directional gradients)
    for (const wm of workers) {
      const wb = nodeCenter.get(wm.name);
      const a = coord.name < wm.name ? coord.name : wm.name;
      const b = coord.name < wm.name ? wm.name : coord.name;
      const count = pairTotals.get(`${a}|${b}`)?.total || 0;
      const fwdCur = isCurEdge(coord.name, wm.name);
      const revCur = isCurEdge(wm.name, coord.name);
      const activeCur = fwdCur || revCur;
      const isLiveWorking = !replaying && !wm.killed && wm.status === 'working';

      const fromName = revCur ? wm.name : coord.name;
      const toName = revCur ? coord.name : wm.name;
      const cFrom = revCur ? wb : cc;
      const cTo = revCur ? cc : wb;
      const p1 = cardEdgePoint(cFrom, revCur ? workerW : coordW, revCur ? workerH : coordH, cTo, 2);
      const p2 = cardEdgePoint(cTo, revCur ? coordW : workerW, revCur ? coordH : workerH, cFrom, 2);

      const fromCol = Bees.memberColor(fromName, fromName === coord.name);
      const toCol = Bees.memberColor(toName, toName === coord.name);
      const gidIdle = `ovf-gi-${++pidSeq}`;
      const gidDir = `ovf-gd-${pidSeq}`;
      const sw = count > 0 ? (1.35 + (1.35 * count) / maxEdgeCount).toFixed(2) : '1.25';

      defsSvg += `<linearGradient id="${gidIdle}" gradientUnits="userSpaceOnUse" x1="${p1.x.toFixed(1)}" y1="${p1.y.toFixed(1)}" x2="${p2.x.toFixed(1)}" y2="${p2.y.toFixed(1)}">` +
        `<stop offset="0%" stop-color="currentColor" stop-opacity="0.12"/>` +
        `<stop offset="50%" stop-color="currentColor" stop-opacity="0.45"/>` +
        `<stop offset="100%" stop-color="currentColor" stop-opacity="0.12"/></linearGradient>` +
        `<linearGradient id="${gidDir}" gradientUnits="userSpaceOnUse" x1="${p1.x.toFixed(1)}" y1="${p1.y.toFixed(1)}" x2="${p2.x.toFixed(1)}" y2="${p2.y.toFixed(1)}">` +
        `<stop offset="0%" stop-color="${esc(fromCol)}" stop-opacity="0.48"/>` +
        `<stop offset="100%" stop-color="${esc(toCol)}" stop-opacity="0.96"/></linearGradient>`;

      const pid = (activeCur || isLiveWorking) ? `ovf-rad-${pidSeq}` : '';
      const arc = quadArc(p1, p2, 0.08, revCur ? 0.36 : 0.64);
      const badge = count > 0
        ? `<g class="ovf-freq"><rect x="${(arc.bx - 15).toFixed(1)}" y="${(arc.by - 9).toFixed(1)}" width="30" height="18" rx="9"/><text x="${arc.bx.toFixed(1)}" y="${(arc.by + 4).toFixed(1)}" text-anchor="middle">×${count}</text></g>`
        : '';
      const ports = `<circle class="ovf-end-dot" cx="${p1.x.toFixed(1)}" cy="${p1.y.toFixed(1)}" r="2.2" fill="${esc(fromCol)}"/>` +
        `<circle class="ovf-end-dot" cx="${p2.x.toFixed(1)}" cy="${p2.y.toFixed(1)}" r="2.2" fill="${esc(toCol)}"/>`;
      const cls = ['ovf-link-group', 'is-backbone', count > 0 ? 'has-traffic' : '', isLiveWorking ? 'is-live-working' : '', activeCur ? 'is-cur' : ''].filter(Boolean).join(' ');

      linksSvg += `<g class="${cls}" data-from="${esc(coord.name)}" data-to="${esc(wm.name)}">` +
        `<path class="ovf-strand idle-track" d="${arc.d}" stroke="url(#${gidIdle})"/>` +
        `<path ${pid ? `id="${pid}"` : ''} class="ovf-strand dir-track" d="${arc.d}" stroke="url(#${gidDir})" style="--sw:${sw}"/>` +
        `${ports}${badge}</g>`;
      if (pid && activeCur) addComet(pid, toCol, false);
      else if (pid && isLiveWorking) addComet(pid, toCol, true);
    }

    // Peer-to-peer Worker <-> Worker links (subtle dashed curves)
    for (const p of pairTotals.values()) {
      if (p.a === coord.name || p.b === coord.name) continue;
      const ca = nodeCenter.get(p.a);
      const cb = nodeCenter.get(p.b);
      if (!ca || !cb) continue;
      const fwdCur = isCurEdge(p.a, p.b);
      const revCur = isCurEdge(p.b, p.a);
      const activeCur = fwdCur || revCur;
      const fromName = revCur ? p.b : p.a;
      const toName = revCur ? p.a : p.b;
      const cFrom = revCur ? cb : ca;
      const cTo = revCur ? ca : cb;
      const midX = (cFrom.x + cTo.x) / 2;
      const midY = (cFrom.y + cTo.y) / 2;
      const vx = midX - cc.x;
      const vy = midY - cc.y;
      const vLen = Math.hypot(vx, vy) || 1;
      const ctrl = { x: midX + (vx / vLen) * 38, y: midY + (vy / vLen) * 38 };
      const p1 = cardEdgePoint(cFrom, workerW, workerH, ctrl, 2);
      const p2 = cardEdgePoint(cTo, workerW, workerH, ctrl, 2);
      const d = `M${p1.x.toFixed(1)},${p1.y.toFixed(1)} Q${ctrl.x.toFixed(1)},${ctrl.y.toFixed(1)} ${p2.x.toFixed(1)},${p2.y.toFixed(1)}`;
      const bx = 0.25 * p1.x + 0.5 * ctrl.x + 0.25 * p2.x;
      const by = 0.25 * p1.y + 0.5 * ctrl.y + 0.25 * p2.y;
      const fromCol = Bees.memberColor(fromName, false);
      const toCol = Bees.memberColor(toName, false);
      const gidDir = `ovf-pg-${++pidSeq}`;
      defsSvg += `<linearGradient id="${gidDir}" gradientUnits="userSpaceOnUse" x1="${p1.x.toFixed(1)}" y1="${p1.y.toFixed(1)}" x2="${p2.x.toFixed(1)}" y2="${p2.y.toFixed(1)}">` +
        `<stop offset="0%" stop-color="${esc(fromCol)}" stop-opacity="0.48"/>` +
        `<stop offset="100%" stop-color="${esc(toCol)}" stop-opacity="0.96"/></linearGradient>`;
      const pid = activeCur ? `ovf-peer-${pidSeq}` : '';
      const badge = `<g class="ovf-freq"><rect x="${(bx - 15).toFixed(1)}" y="${(by - 9).toFixed(1)}" width="30" height="18" rx="9"/><text x="${bx.toFixed(1)}" y="${(by + 4).toFixed(1)}" text-anchor="middle">×${p.total}</text></g>`;
      const ports = `<circle class="ovf-end-dot" cx="${p1.x.toFixed(1)}" cy="${p1.y.toFixed(1)}" r="2.1" fill="${esc(fromCol)}"/>` +
        `<circle class="ovf-end-dot" cx="${p2.x.toFixed(1)}" cy="${p2.y.toFixed(1)}" r="2.1" fill="${esc(toCol)}"/>`;
      const cls = ['ovf-link-group', 'is-peer', activeCur ? 'is-cur' : ''].filter(Boolean).join(' ');
      linksSvg += `<g class="${cls}" data-from="${esc(p.a)}" data-to="${esc(p.b)}">` +
        `<path ${pid ? `id="${pid}"` : ''} class="ovf-strand dir-track" d="${d}" stroke="url(#${gidDir})"/>` +
        `${ports}${badge}</g>`;
      if (pid) addComet(pid, toCol, false);
    }

    const orbitSvg = nW > 1
      ? `<ellipse class="ovf-orbit" cx="${cc.x.toFixed(1)}" cy="${cc.y.toFixed(1)}" rx="${rx.toFixed(1)}" ry="${ry.toFixed(1)}"/>`
      : '';

    const renderFloatingModel = (m) => {
      const lbl = Bees.formatModelLabel(m.model);
      if (!lbl) return '';
      const prov = Bees.classifyProvider(m.model, m.driver, s.origin || '');
      return `<span class="ovf-model-pill" title="${esc(m.model || lbl)}">${Bees.providerIconSvg(prov.cls, 11)}<span class="ovf-model-txt">${esc(lbl)}</span></span>`;
    };

    const cardDataOf = (m, isCoord) => {
      const st = m.killed ? 'killed' : (m.status || 'waiting');
      const isWorking = !replaying && st === 'working';
      const isDone = !isCoord && !isWorking && (doneSet.has(m.name) || m.killed);
      const hot = Boolean(current && (m.name === current.agent || curTargets.has(m.name)));
      const cls = ['ovf-card', isCoord ? 'is-coord' : 'is-worker', isWorking ? 'is-working' : '', hot ? 'hot' : '', ovFlow.selected === m.name ? 'selected' : ''].filter(Boolean).join(' ');
      const statusText = isWorking ? (m.activity || 'Working') : (isDone ? '✓ Done' : (m.killed ? 'Stopped' : 'Waiting'));
      const statusCls = isWorking ? 'is-working' : (isDone ? 'is-done' : '');
      const statusHtml = isWorking
        ? `<span class="work-spin" aria-hidden="true"></span><span class="ovf-status-txt">${esc(statusText)}</span>`
        : `<span class="ovf-status-txt">${esc(statusText)}</span>`;
      const count = String(msgCounts.get(m.name) || 0);
      const beeKey = `${isWorking ? 'working' : st}|${m.model || ''}|${m.driver || ''}`;
      return { m, isCoord, st, isWorking, cls, statusText, statusCls, statusHtml, count, beeKey };
    };

    // In-place DOM patching when layout topology roster is unchanged
    const layoutKey = `${coord.name}|${workers.map((w) => w.name).join(',')}`;
    const existingStage = canvas.querySelector('.ovf-stage');
    if (existingStage && existingStage.dataset.layoutKey === layoutKey) {
      const defsEl = existingStage.querySelector('.ovf-defs');
      const linksG = existingStage.querySelector('.ovf-links');
      const packetsG = existingStage.querySelector('.ovf-packets');
      if (defsEl) defsEl.innerHTML = defsSvg;
      if (linksG) linksG.innerHTML = linksSvg;
      if (packetsG) {
        packetsG.innerHTML = packetsSvg;
        packetsG.querySelectorAll('.dot-anim').forEach((a) => a.beginElement?.());
      }
      for (const m of list) {
        const cd = cardDataOf(m, m === coord);
        const pos = nodeCenter.get(m.name);
        const el = existingStage.querySelector(`.ovf-card[data-member="${CSS.escape(m.name)}"]`);
        if (!el) continue;
        el.className = cd.cls;
        el.dataset.x = pos.x.toFixed(2);
        el.dataset.y = pos.y.toFixed(2);
        const cntEl = el.querySelector('.ovf-count');
        if (cntEl && cntEl.textContent !== cd.count) cntEl.textContent = cd.count;
        const stEl = el.querySelector('.ovf-status');
        if (stEl) {
          stEl.className = `ovf-status ${cd.statusCls}`;
          stEl.title = cd.statusText;
          if (stEl.innerHTML !== cd.statusHtml) stEl.innerHTML = cd.statusHtml;
        }
        if (el.dataset.beeKey !== cd.beeKey) {
          el.dataset.beeKey = cd.beeKey;
          const oldAv = el.querySelector('.chat-av');
          if (oldAv) oldAv.outerHTML = Bees.renderAvatar({ ...m, status: cd.isWorking ? 'working' : cd.st }, { size: 42, source: s.origin || '' });
        }
      }
      ovFlowApplyViewport();
      ovFlowApplyFocus();
    } else {
      let cardsHtml = '';
      for (const m of list) {
        const isCoord = m === coord;
        const cd = cardDataOf(m, isCoord);
        const pos = nodeCenter.get(m.name);
        const w = isCoord ? coordW : workerW;
        const nameDisplay = isCoord ? m.name : `@${m.name}`;
        cardsHtml += `<div class="${cd.cls}" style="width:${w}px" data-x="${pos.x.toFixed(2)}" data-y="${pos.y.toFixed(2)}" data-member="${esc(m.name)}" data-bee-key="${esc(cd.beeKey)}">` +
          `${renderFloatingModel(m)}` +
          `<div class="ovf-card-body">` +
          `${Bees.renderAvatar({ ...m, status: cd.isWorking ? 'working' : cd.st }, { size: 42, source: s.origin || '' })}` +
          `<div class="ovf-card-info">` +
          `<div class="ovf-card-top"><span class="ovf-name${isCoord ? ' coord-name' : ''}">${esc(nameDisplay)}</span><span class="ovf-count">${cd.count}</span></div>` +
          `<div class="ovf-status ${cd.statusCls}" title="${esc(cd.statusText)}">${cd.statusHtml}</div>` +
          `</div></div></div>`;
      }
      canvas.innerHTML = `<div class="ovf-stage" data-layout-key="${esc(layoutKey)}">` +
        `<svg class="ovf-svg" width="${availW}" height="${H}" viewBox="0 0 ${availW} ${H}" aria-hidden="true">` +
        `<defs class="ovf-defs">${defsSvg}</defs>${orbitSvg}<g class="ovf-links">${linksSvg}</g><g class="ovf-packets">${packetsSvg}</g>` +
        `</svg>${cardsHtml}</div>`;
      canvas.querySelectorAll('.dot-anim').forEach((a) => a.beginElement?.());
      ovFlowApplyViewport();
      ovFlowApplyFocus();
    }

    // Live auto-follow camera: when a large swarm has an active subset of working
    // nodes, smoothly zoom & pan to frame them; zoom back out to panoramic fit when done.
    if (!ovFlow.userZoomed && !ovFlow.selected && !ovFlow.panning && !ovFlow.dragNode) {
      const workingWorkers = !replaying
        ? workers.filter((m) => !m.killed && m.status === 'working')
        : [];
      const shouldFocusActive = !replaying && list.length >= 6 &&
        workingWorkers.length >= 1 &&
        workingWorkers.length <= Math.max(2, Math.floor(workers.length * 0.55));
      if (shouldFocusActive) {
        const focusGroup = [coord, ...workingWorkers];
        let bMinX = Infinity, bMaxX = -Infinity, bMinY = Infinity, bMaxY = -Infinity;
        for (const m of focusGroup) {
          const p = nodeCenter.get(m.name);
          if (!p) continue;
          const w = m === coord ? coordW : workerW;
          const h = m === coord ? coordH : workerH;
          bMinX = Math.min(bMinX, p.x - w / 2);
          bMaxX = Math.max(bMaxX, p.x + w / 2);
          bMinY = Math.min(bMinY, p.y - h / 2 - 24);
          bMaxY = Math.max(bMaxY, p.y + h / 2);
        }
        const padX = 56;
        const padY = 48;
        const boxW = Math.max(260, (bMaxX - bMinX) + padX * 2);
        const boxH = Math.max(180, (bMaxY - bMinY) + padY * 2);
        const targetScale = Math.min(1.26, Math.max(fitScale * 1.15, Math.min((availW - 24) / boxW, (H - 24) / boxH)));
        const midX = (bMinX + bMaxX) / 2;
        const midY = (bMinY + bMaxY) / 2;
        const targetTx = Math.round(availW / 2 - midX * targetScale);
        const targetTy = Math.round(H / 2 - midY * targetScale);
        const camKey = `live:${focusGroup.map((m) => m.name).sort().join(',')}@${availW}x${H}`;
        if (ovFlow.autoCameraKey !== camKey) {
          ovFlow.autoCameraKey = camKey;
          ovFlowAnimateTo(targetScale, targetTx, targetTy, isInitialStage ? 0 : 540);
        }
      } else {
        const camKey = `fit@${availW}x${H}`;
        if (ovFlow.autoCameraKey !== camKey) {
          ovFlow.autoCameraKey = camKey;
          ovFlowAnimateTo(fitScale, fitTx, fitTy, isInitialStage ? 0 : 540);
        }
      }
    }

    // 2-line structured animated message ticker
    if (tickerEl) {
      if (current) {
        const changed = ovFlow.lastTickerSeq !== current.seq;
        ovFlow.lastTickerSeq = current.seq;
        const memberByName = new Map(list.map((m) => [m.name, m]));
        const renderTickerPill = (name, extraCls = '') => {
          const mem = memberByName.get(name);
          const st = mem?.killed ? 'killed' : (mem?.status || 'waiting');
          const beeSrc = Bees.beeSrc(name, st === 'working' ? 'working' : (st === 'killed' ? 'killed' : 'waiting'), 0, false);
          const ico = `<img class="to-pill-bee" src="${beeSrc}" width="16" height="14" alt="" aria-hidden="true">`;
          const cls = ['to-pill', 'has-prov', extraCls].filter(Boolean).join(' ');
          return `<span class="${cls}" style="--mc:${esc(Bees.memberColor(name))}">${ico}<span class="to-pill-txt">@${esc(name)}</span></span>`;
        };
        const tgts = (current.mentions || []).filter((t) => t !== current.agent);
        const pills = tgts.map((t) => renderTickerPill(t));
        if (current.all) pills.push('<span class="to-pill is-all"><span class="to-pill-txt">@all</span></span>');
        const stripped = tgts.length || current.all ? stripLeadingMentions(current.text) : current.text;
        const isDoneLead = /^\s*(?:\*\*|\*|`|_)?\[done\]/i.test(stripped || '');
        const preview = cleanSnippet(stripped, 240);
        const clockStr = fmtClock(current);
        tickerEl.classList.remove('hidden');
        tickerEl.innerHTML = `<button type="button" class="ovf-ticker-btn${changed ? ' is-enter' : ''}" data-go-seq="${current.seq}" title="Jump to #${current.seq} in Board">` +
          `<div class="ovf-ticker-head">` +
          `<span class="ovf-ticker-who">` +
          `<span class="ovf-ticker-seq">#${current.seq}</span>` +
          renderTickerPill(current.agent, 'ovf-ticker-from') +
          (pills.length ? `<span class="ovf-ticker-arrow">→</span>${pills.join('')}` : '') +
          (isDoneLead ? '<span class="msg-tag-done">✓ Done</span>' : '') +
          `</span>` +
          (clockStr ? `<span class="ovf-ticker-ts">${esc(clockStr)}</span>` : '') +
          `</div>` +
          (preview ? `<div class="ovf-ticker-preview">${esc(preview)}</div>` : '') +
          `</button>`;
      } else {
        tickerEl.classList.add('hidden');
        tickerEl.innerHTML = '';
      }
    }
  }

  function renderAssigneePill(it, source = '') {
    const m = it.member;
    const beeSrc = Bees.beeSrc(it.name, it.isWorking ? 'working' : (it.isKilled ? 'killed' : 'waiting'), 0, false);
    const hasProv = Boolean(m && (m.model || m.driver || source));
    const prov = hasProv ? Bees.classifyProvider(m.model, m.driver, source) : null;
    const provBadge = prov
      ? `<span class="tk-assignee-prov" title="${esc(prov.label + (m.model ? ' · ' + m.model : ''))}">${Bees.providerIconSvg(prov.cls, 9)}</span>`
      : '';
    return `<span class="tk-assignee" title="@${esc(it.name)}">` +
      `<img class="tk-assignee-bee" src="${beeSrc}" width="18" height="15" alt="">` +
      `<span class="tk-assignee-name">${esc(it.name)}</span>` +
      `${provBadge}` +
      `</span>`;
  }

  function renderOverviewSummary() {
    const el = $('ov-summary');
    const s = state.snap;
    if (!el || !s) return;
    const data = computeTasksData(s);
    if (!data.total) {
      el.innerHTML = '';
      return;
    }
    const openKey = [...state.ovOpenAcc].sort().join(',');
    const key = `${openKey}|${data.done}/${data.total}|${data.active}|${data.items.map((i) => `${i.name}:${i.status}:${i.title}:${i.isWorking ? i.excerpt : ''}`).join(',')}`;
    if (key === state.lastSummaryKey && el.children.length > 0) return;
    state.lastSummaryKey = key;

    const chevronDown = '<svg class="ov-acc-chev" width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 6l4 4 4-4"/></svg>';
    const chevronRight = '<svg class="ov-th-chev" width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M6 4l4 4-4 4"/></svg>';
    const src = s.origin || '';

    const renderAccItem = (it) => {
      const stIco = it.status === 'active'
        ? '<span class="tk-st-ico is-active"><span class="work-spin"></span></span>'
        : (it.status === 'done'
            ? `<span class="tk-st-ico is-done">${ICON_CHECK}</span>`
            : '<span class="tk-st-ico is-waiting"><span class="tk-dot"></span></span>');
      return `<div class="ov-acc-row">` +
        `<span class="ov-acc-row-left">${stIco}<span class="ov-acc-title">${esc(it.title)}</span></span>` +
        `${renderAssigneePill(it, src)}` +
        `</div>`;
    };

    let html = '';

    // Surfaced Running tasks spotlight card (shown only when runningTasks.length > 0)
    const runningItems = data.items.filter((it) => it.status === 'active');
    if (runningItems.length > 0) {
      html += `<section class="ov-running-card" data-testid="ov-running-card">` +
        `<div class="ov-running-head">` +
        `<span class="ov-running-pulse-dot" aria-hidden="true"></span>` +
        `<strong>Running</strong>` +
        `<span class="ov-running-count">${runningItems.length}</span>` +
        `</div>` +
        `<div class="ov-running-list">` +
        runningItems.map((it) => {
          const act = (it.member?.activity || it.member?.status_text || it.excerpt || '').trim();
          return `<div class="ov-running-row">` +
            `<div class="ov-running-row-left">` +
            `<span class="tk-st-ico is-active ov-running-spin"><span class="work-spin"></span></span>` +
            `<div class="ov-running-row-text">` +
            `<div class="ov-running-title">${esc(it.title)}</div>` +
            (act ? `<div class="ov-running-act">${esc(act)}</div>` : '') +
            `</div>` +
            `</div>` +
            `${renderAssigneePill(it, src)}` +
            `</div>`;
        }).join('') +
        `</div>` +
        `</section>`;
    }

    const allDone = data.total > 0 && data.done >= data.total;
    const summaryIco = allDone
      ? `<span class="ov-tasks-ico is-done" aria-hidden="true">${ICON_CHECK}</span>`
      : (data.active > 0
          ? '<span class="ov-tasks-ico is-active" aria-hidden="true"><span class="work-spin"></span></span>'
          : '<span class="ov-tasks-ico is-waiting" aria-hidden="true"><span class="tk-dot"></span></span>');

    const allOpen = state.ovOpenAcc.has('__all_tasks');
    html += `<section class="ov-acc ov-tasks-bar${allOpen ? ' open' : ''}" data-acc-id="__all_tasks">` +
      `<button type="button" class="ov-acc-btn" data-toggle-acc="__all_tasks" aria-expanded="${allOpen}">` +
      `<span class="ov-tasks-left">${summaryIco}<span class="ov-tasks-text"><strong>${data.done} of ${data.total}</strong> <span>tasks done</span></span></span>` +
      `<span class="ov-acc-meta">${chevronDown}</span>` +
      `</button>` +
      (allOpen ? `<div class="ov-acc-body">${data.items.map(renderAccItem).join('')}</div>` : '') +
      `</section>`;

    const realThreads = data.groups.filter((g) => g.id !== '__other');
    const threadList = realThreads.length > 0 ? data.groups : [];
    if (threadList.length > 0) {
      html += `<div class="ov-threads-wrap"><div class="ov-sec-heading">Threads</div>`;
      for (const g of threadList) {
        const gid = `th:${g.id}`;
        const isOpen = state.ovOpenAcc.has(gid);
        const gDone = g.items.filter((x) => x.status === 'done').length;
        const gActive = g.items.filter((x) => x.status === 'active').length;
        const gPct = g.items.length > 0 ? Math.round((gDone / g.items.length) * 100) : 0;
        const thState = gActive > 0 ? 'running' : (gDone >= g.items.length ? 'done' : 'waiting');
        const thStateLabel = thState === 'running' ? 'Running' : (thState === 'done' ? 'Done' : 'Waiting');
        html += `<section class="ov-acc ov-th-card${isOpen ? ' open' : ''}" data-acc-id="${esc(gid)}">` +
          `<button type="button" class="ov-th-btn" data-toggle-acc="${esc(gid)}" aria-expanded="${isOpen}">` +
          `<div class="ov-th-left">` +
          `<div class="ov-th-row1"><span class="ov-th-dot is-${thState}" aria-hidden="true"></span><span class="ov-th-title">${esc(g.title)}</span><span class="ov-th-state">${thStateLabel}</span></div>` +
          (g.goal ? `<div class="ov-th-desc">${esc(g.goal)}</div>` : '') +
          `</div>` +
          `<div class="ov-th-right">` +
          `<span class="ov-th-prog"><span class="ov-th-prog-fill is-${thState}" style="width:${gPct}%"></span></span>` +
          `<span class="ov-th-ratio">${gDone}/${g.items.length}</span>` +
          `${chevronRight}` +
          `</div>` +
          `</button>` +
          (isOpen ? `<div class="ov-acc-body">${g.items.map(renderAccItem).join('')}</div>` : '') +
          `</section>`;
      }
      html += `</div>`;
    }
    el.innerHTML = html;
  }

  function renderOverview() {
    renderOverviewGoal();
    renderOverviewFlow();
    renderOverviewSummary();
  }

  // =========================================================================
  // Tab 2: Tasks
  // =========================================================================

  function renderTasks() {
    const container = $('tasks-view');
    const s = state.snap;
    if (!container || !s) return;
    const data = computeTasksData(s);
    if (!data.total) {
      if (state.lastTasksKey !== '__empty') {
        state.lastTasksKey = '__empty';
        container.innerHTML = '<div class="tk-empty">No tasks yet.</div>';
      }
      return;
    }

    const mode = state.tasksMode || 'status';
    const filter = state.tasksFilter || 'all';
    const tasksKey = `${mode}|${filter}|${data.done}/${data.total}|` +
      data.items.map((it) => `${it.name}:${it.status}:${it.isWorking ? 1 : 0}:${it.lastSeq}:${it.title}:${it.excerpt}:${it.groupTitle}`).join('\n');
    if (tasksKey === state.lastTasksKey && container.children.length > 0) return;
    state.lastTasksKey = tasksKey;

    const pct = Math.round((data.done / data.total) * 100);
    const filters = [
      { key: 'all', label: 'All', count: data.total },
      { key: 'active', label: 'Running', count: data.active },
      { key: 'waiting', label: 'Waiting', count: data.waiting },
      { key: 'done', label: 'Done', count: data.done },
    ];

    const headerHtml = `<div class="tk-head">` +
      `<div class="tk-head-top">` +
      `<div class="tk-summary"><span class="tk-summary-title">${data.done} of ${data.total} tasks done</span>` +
      `<div class="tk-prog-wrap"><div class="prog-track"><div class="prog-fill" style="width:${pct}%"></div></div><span class="tk-prog-pct">${pct}%</span></div></div>` +
      `<div class="tk-mode-seg" role="group" aria-label="Group tasks by">` +
      `<button type="button" class="tk-mode-btn${mode === 'status' ? ' active' : ''}" data-tasks-mode="status" aria-pressed="${mode === 'status'}">Status</button>` +
      `<button type="button" class="tk-mode-btn${mode === 'group' ? ' active' : ''}" data-tasks-mode="group" aria-pressed="${mode === 'group'}">Thread</button>` +
      `</div></div>` +
      `<div class="tk-filters" role="group" aria-label="Filter tasks">` +
      filters.map((f) => `<button type="button" class="tk-filter-pill${filter === f.key ? ' active' : ''}" data-tasks-filter="${f.key}" aria-pressed="${filter === f.key}">${f.label}<span class="tk-filter-n">${f.count}</span></button>`).join('') +
      `</div></div>`;

    const matchesFilter = (it) => filter === 'all' || it.status === filter;

    const renderRow = (it, showWs) => {
      const m = it.member;
      const beeSrc = Bees.beeSrc(it.name, it.isWorking ? 'working' : (it.isKilled ? 'killed' : 'waiting'), 0, false);
      const stIcon = it.status === 'active'
        ? '<span class="tk-st-ico is-active" title="Running"><span class="work-spin"></span></span>'
        : (it.status === 'done'
            ? `<span class="tk-st-ico is-done" title="Done">${ICON_CHECK}</span>`
            : '<span class="tk-st-ico is-waiting" title="Waiting"><span class="tk-dot"></span></span>');
      const openBtn = m?.conversation_id
        ? `<button type="button" class="mt-icon-btn" data-open-thread="${esc(m.conversation_id)}" title="Open Thread" aria-label="Open Thread">${ICON_OPEN_THREAD}</button>`
        : '';
      const boardBtn = `<button type="button" class="mt-icon-btn" data-view-board="${esc(it.name)}" title="View in Board" aria-label="View in Board">${ICON_VIEW_BOARD}</button>`;
      const seqBtn = it.lastSeq > 0
        ? `<button type="button" class="tk-seq-btn" data-go-seq="${it.lastSeq}" title="Jump to #${it.lastSeq}">#${it.lastSeq}</button>`
        : '';
      const wsTag = showWs && it.groupTitle ? `<span class="tk-ws-tag">${esc(it.groupTitle)}</span>` : '';

      return `<div class="tk-row is-${it.status}" data-task-member="${esc(it.name)}">` +
        `${stIcon}` +
        `<div class="tk-row-main">` +
        `<div class="tk-row-top"><span class="tk-title">${esc(it.title)}</span>` +
        `${renderAssigneePill(it, s.origin || '')}</div>` +
        (it.excerpt ? `<div class="tk-excerpt">${esc(it.excerpt)}</div>` : '') +
        `<div class="tk-row-foot"><div>${wsTag}</div><div class="tk-row-actions">${seqBtn}${openBtn}${boardBtn}</div></div>` +
        `</div></div>`;
    };

    let bodyHtml = '';
    if (mode === 'status') {
      const sections = [
        { key: 'active', label: 'Running', badge: '<span class="tk-sec-dot is-active"></span>', items: data.items.filter((i) => i.status === 'active' && matchesFilter(i)) },
        { key: 'waiting', label: 'Waiting', badge: '<span class="tk-sec-dot is-waiting"></span>', items: data.items.filter((i) => i.status === 'waiting' && matchesFilter(i)) },
        { key: 'done', label: 'Done', badge: `<span class="tk-sec-check">${ICON_CHECK}</span>`, items: data.items.filter((i) => i.status === 'done' && matchesFilter(i)) },
      ];
      bodyHtml = sections.filter((sec) => sec.items.length > 0).map((sec) => `<section class="tk-group">` +
        `<div class="tk-sec-head"><span class="tk-sec-left">${sec.badge}<span>${sec.label}</span><span class="tk-sec-count">· ${sec.items.length}</span></span></div>` +
        `<div>${sec.items.map((it) => renderRow(it, true)).join('')}</div>` +
        `</section>`).join('');
    } else {
      bodyHtml = data.groups.map((g) => {
        const visible = g.items.filter(matchesFilter);
        if (!visible.length) return '';
        const gDone = g.items.filter((i) => i.status === 'done').length;
        const gPct = Math.round((gDone / g.items.length) * 100);
        return `<section class="tk-group">` +
          `<div class="tk-group-head"><div><h3 class="tk-group-title">${esc(g.title)}</h3>${g.goal ? `<p class="tk-group-goal">${esc(g.goal)}</p>` : ''}</div>` +
          `<div class="tk-group-prog"><div class="prog-track"><div class="prog-fill" style="width:${gPct}%"></div></div><span class="tk-group-count">${gDone}/${g.items.length}</span></div></div>` +
          `<div>${visible.map((it) => renderRow(it, false)).join('')}</div>` +
          `</section>`;
      }).filter(Boolean).join('');
    }

    container.innerHTML = headerHtml + (bodyHtml || `<div class="tk-empty">No matching tasks.</div>`);
  }

  // =========================================================================
  // Tab 3: Board — Sticky Frosted Toolbar + Spaced Chat Bubbles
  // =========================================================================

  function updateFilterOptions() {
    const s = state.snap;
    if (!s) return;
    const names = visibleMembers(s).map((m) => m.name);
    const sig = names.join(',');
    if (sig === state.lastFilterOptionsSig) return;
    state.lastFilterOptionsSig = sig;

    const fillMenu = (inputId, includeAll) => {
      const wrap = document.querySelector(`.cselect[data-cselect="${inputId}"]`);
      if (!wrap) return;
      const menu = getCustomSelectMenu(wrap);
      if (!menu) return;
      const cur = $(inputId)?.value || '';
      const opts = [{ val: '', label: 'Anyone' }];
      if (includeAll) opts.push({ val: 'all', label: '@all' });
      for (const n of names) opts.push({ val: n, label: `@${n}` });
      menu.innerHTML = opts.map((o) => `<button type="button" class="cselect-opt${cur === o.val ? ' active' : ''}" data-cselect-val="${esc(o.val)}">${esc(o.label)}</button>`).join('');
    };
    fillMenu('f-agent', false);
    fillMenu('f-mention', true);
  }

  function syncCustomSelectLabel(inputId) {
    const wrap = document.querySelector(`.cselect[data-cselect="${inputId}"]`);
    const val = $(inputId)?.value || '';
    if (!wrap) return;
    const prefix = wrap.dataset.prefix || '';
    const lbl = wrap.querySelector('.cselect-label');
    if (lbl) lbl.textContent = `${prefix}: ${val ? (val === 'all' ? '@all' : '@' + val) : 'Anyone'}`;
    const menu = getCustomSelectMenu(wrap);
    menu?.querySelectorAll('.cselect-opt').forEach((opt) => {
      opt.classList.toggle('active', opt.dataset.cselectVal === val);
    });
  }

  function syncFilterBadges(shownCount, totalCount) {
    const q = ($('f-search')?.value || '').trim();
    const from = $('f-agent')?.value || '';
    const to = $('f-mention')?.value || '';
    const activeCount = (from ? 1 : 0) + (to ? 1 : 0);
    const toggle = $('f-toggle');
    const badge = $('f-count');
    if (toggle) toggle.classList.toggle('active', activeCount > 0);
    if (badge) {
      badge.textContent = activeCount > 0 ? String(activeCount) : '';
      badge.classList.toggle('hidden', activeCount === 0);
    }
    $('f-clear')?.classList.toggle('hidden', !q && activeCount === 0);
    const mc = $('f-match-count');
    if (mc) mc.textContent = (q || activeCount > 0) ? `${shownCount} / ${totalCount} posts` : '';
  }

  function renderFeed() {
    const feedEl = $('feed');
    const s = state.snap;
    if (!feedEl || !s) return;

    const all = graphMsgs(s);
    const q = ($('f-search')?.value || '').trim().toLowerCase();
    const from = $('f-agent')?.value || '';
    const to = $('f-mention')?.value || '';

    const filtered = all.filter((m) => {
      if (from && m.agent !== from) return false;
      if (to) {
        if (to === 'all') { if (!m.all) return false; }
        else if (!(m.mentions || []).includes(to)) return false;
      }
      if (q) {
        const hay = `${m.agent} ${(m.mentions || []).join(' ')} ${m.text || ''}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });

    syncFilterBadges(filtered.length, all.length);

    const feedSig = `${q}|${from}|${to}|${filtered.length}|${filtered[filtered.length - 1]?.seq || 0}|${[...state.expandedSeqs].join(',')}`;
    if (feedSig === state.lastFeedSig && feedEl.children.length > 0) {
      syncFeedAvatars();
      return;
    }
    state.lastFeedSig = feedSig;

    const byName = new Map(visibleMembers(s).map((m) => [m.name, m]));
    const coord = visibleMembers(s).find((m) => m.role === 'coordinator' || m.name === 'coordinator');

    if (!filtered.length) {
      feedEl.innerHTML = '<div class="tk-empty">No matching messages.</div>';
      return;
    }

    const html = filtered.map((m) => {
      const mem = byName.get(m.agent) || { name: m.agent, status: 'waiting' };
      const isCoord = Boolean(coord && m.agent === coord.name);
      const targets = (m.mentions || []).filter((t) => t !== m.agent);
      const toPills = targets.map((t) => {
        const tm = byName.get(t);
        const st = tm?.killed ? 'killed' : (tm?.status || 'waiting');
        const beeSrc = Bees.beeSrc(t, st === 'working' ? 'working' : (st === 'killed' ? 'killed' : 'waiting'), 0, false);
        const ico = `<img class="to-pill-bee" src="${beeSrc}" width="16" height="14" alt="" aria-hidden="true">`;
        return `<button type="button" class="to-pill has-prov" style="--mc:${esc(Bees.memberColor(t))}" data-mention-filter="${esc(t)}">${ico}<span class="to-pill-txt">@${esc(t)}</span></button>`;
      });
      if (m.all) toPills.push('<span class="to-pill is-all"><span class="to-pill-txt">@all</span></span>');

      const stripped = targets.length || m.all ? stripLeadingMentions(m.text) : (m.text || '');
      const isDoneLead = /^\s*(?:\*\*|\*|`|_)?\[done\]/i.test(stripped);
      const bodyRaw = stripped.replace(/^\s*(?:\*\*|\*|`|_)?\[done\](?:\*\*|\*|`|_)?(?:\s*[:–—-]?\s*|$)/i, '');
      const needsClamp = bodyRaw.length > 420 || bodyRaw.split('\n').length > 7;
      const expanded = state.expandedSeqs.has(m.seq);
      const pendant = renderModelPendant(mem.model, mem.driver);

      return `<article class="chat-msg${isCoord ? ' is-coordinator' : ''}" data-seq="${m.seq}">` +
        `<div class="chat-av-col">${Bees.renderAvatar(mem, { size: 42, source: s.origin || '' })}</div>` +
        `<div class="chat-col">` +
        `<header class="chat-head">` +
        `<span class="chat-who"><button type="button" class="chat-author${isCoord ? ' coord-name' : ''}" data-from-filter="${esc(m.agent)}">${esc(m.agent)}</button>${pendant}</span>` +
        `<span class="chat-meta-right"><button type="button" class="chat-seq-chip" data-go-seq="${m.seq}">#${m.seq}</button><span class="chat-ts">${esc(fmtClock(m))}</span></span>` +
        `</header>` +
        `<div class="chat-bubble">` +
        ((toPills.length || isDoneLead) ? `<div class="chat-to-row">${toPills.join('')}${isDoneLead ? '<span class="msg-tag-done">✓ Done</span>' : ''}</div>` : '') +
        `<div class="chat-body${needsClamp && !expanded ? ' clamped' : ''}">${renderMarkdown(bodyRaw)}</div>` +
        (needsClamp ? `<button type="button" class="msg-more" data-toggle-expand="${m.seq}" aria-expanded="${expanded}">${expanded ? 'Show less' : 'Show more'}</button>` : '') +
        `</div></div></article>`;
    }).join('');

    feedEl.innerHTML = html;
    if (state.stickBottom) {
      window.scrollTo({ top: document.documentElement.scrollHeight });
    }
    updateJumpButton();
  }

  function syncFeedAvatars() {
    const feedEl = $('feed');
    const s = state.snap;
    if (!feedEl || !s) return;
    const list = visibleMembers(s);
    const sig = list.map((m) => `${m.name}:${m.killed ? 'killed' : (m.status || 'waiting')}:${m.model || ''}:${m.driver || ''}`).join(',');
    if (sig === state.lastFeedStatusSig) return;
    state.lastFeedStatusSig = sig;
    const byName = new Map(list.map((m) => [m.name, m]));
    feedEl.querySelectorAll('.chat-av.bee-av[data-member]').forEach((el) => {
      const name = el.dataset.member;
      const m = byName.get(name) || { name, status: 'waiting' };
      const st = m.killed ? 'killed' : (m.status || 'waiting');
      const nextKey = `${st}|${m.model || ''}|${m.driver || ''}|${s.origin || ''}`;
      if (el.dataset.beeKey === nextKey) return;
      el.outerHTML = Bees.renderAvatar(m, { size: 42, source: s.origin || '' });
    });
  }

  function updateJumpButton() {
    const btn = $('jump-latest');
    if (!btn) return;
    const nearBottom = window.innerHeight + window.scrollY >= document.documentElement.scrollHeight - 140;
    btn.classList.toggle('hidden', state.tab !== 'feed' || nearBottom);
  }

  // =========================================================================
  // Tab 4: Members — Vertical Static Tree + FLIP Glide + Anti-Flicker Patch
  // =========================================================================

  function renderMembers() {
    const container = $('members');
    const s = state.snap;
    if (!container || !s) return;
    const list = visibleMembers(s);
    if (!list.length) {
      if (state.lastMembersKey !== '__empty') {
        state.lastMembersKey = '__empty';
        state.lastMembersStructKey = '';
        container.innerHTML = '<div class="tk-empty">No members yet.</div>';
      }
      return;
    }

    const msgs = graphMsgs(s);
    const latestExcerpt = new Map();
    for (let i = msgs.length - 1; i >= 0; i--) {
      const msg = msgs[i];
      if (!latestExcerpt.has(msg.agent)) {
        latestExcerpt.set(msg.agent, { seq: msg.seq, text: cleanSnippet(msg.text, 130) });
      }
    }

    const plan = parsePlan(s) || {};
    const planTasks = (plan.tasks && typeof plan.tasks === 'object') ? plan.tasks : {};
    const doneSet = workerDoneSet(msgs);
    const coord = list.find((m) => m.role === 'coordinator' || m.name === 'coordinator') || null;
    const workers = list.filter((m) => m !== coord);
    const totalW = workers.length;
    const doneW = workers.filter((m) => doneSet.has(m.name) || m.killed).length;
    const pct = totalW > 0 ? Math.round((doneW / totalW) * 100) : 0;

    const activeWorkers = workers.filter((m) => !m.killed && m.status === 'working');
    const standingByWorkers = workers.filter((m) => m.killed || m.status !== 'working');

    const modelOf = (m, isRoot) => {
      const status = m.killed ? 'killed' : (m.status || 'waiting');
      const isWorking = status === 'working';
      const isDone = !isRoot && !isWorking && doneSet.has(m.name);
      const statusCls = isWorking ? 'mt-st is-working' : (m.killed ? 'mt-st is-killed' : (isDone ? 'mt-st is-done' : 'mt-st is-waiting'));
      const statusHtml = isWorking
        ? '<span class="work-spin" aria-hidden="true"></span><span>Working</span>'
        : (m.killed ? 'Stopped' : (isDone ? '✓ Done' : 'Waiting'));
      const taskDesc = typeof planTasks[m.name] === 'string' ? planTasks[m.name].trim() : '';
      const last = latestExcerpt.get(m.name);
      const lastSeq = Number(m.lastPostSeq) || last?.seq || 0;
      const excerpt = (isWorking && m.activity) ? m.activity : (last?.text || '');
      const unread = m.unread > 0 && !m.killed ? m.unread : 0;
      const beeKey = `${status}|${m.model || ''}|${m.driver || ''}`;
      return { m, isRoot, status, isWorking, isDone, statusCls, statusHtml, taskDesc, lastSeq, excerpt, unread, beeKey };
    };

    const allModels = [];
    if (coord) allModels.push(modelOf(coord, true));
    activeWorkers.forEach((m) => allModels.push(modelOf(m, false)));
    standingByWorkers.forEach((m) => allModels.push(modelOf(m, false)));

    const structKey = `${coord ? coord.name : ''}|A:${activeWorkers.map((m) => m.name).join(',')}|S:${standingByWorkers.map((m) => m.name).join(',')}`;
    const fullKey = `${structKey}|${doneW}/${totalW}|` +
      allModels.map((c) => `${c.m.name}:${c.statusCls}:${c.beeKey}:${c.unread}:${c.lastSeq}:${c.taskDesc}:${c.excerpt}`).join('\n');

    // Fast path 1: zero changes
    if (fullKey === state.lastMembersKey && container.children.length > 0) return;

    // Fast path 2: same structure -> patch in-place (zero hover flicker)
    if (structKey === state.lastMembersStructKey && container.children.length > 0) {
      let ok = true;
      const els = new Map();
      for (const c of allModels) {
        const el = container.querySelector(`.mt-card[data-member="${CSS.escape(c.m.name)}"]`);
        if (!el) { ok = false; break; }
        els.set(c.m.name, el);
      }
      if (ok) {
        for (const c of allModels) {
          const el = els.get(c.m.name);
          const stEl = el.querySelector('.mt-st');
          if (stEl) {
            if (stEl.className !== c.statusCls) stEl.className = c.statusCls;
            if (stEl.innerHTML !== c.statusHtml) stEl.innerHTML = c.statusHtml;
          }
          if (c.isRoot && totalW > 0) {
            const fillEl = el.querySelector('.prog-fill');
            if (fillEl) fillEl.style.width = `${pct}%`;
            const lblEl = el.querySelector('.mt-prog-label');
            const pText = `${doneW}/${totalW} done`;
            if (lblEl && lblEl.textContent !== pText) lblEl.textContent = pText;
          }
          const bodyEl = el.querySelector('.mt-body');
          let row3 = el.querySelector('.mt-row-3');
          if (c.excerpt) {
            if (!row3 && bodyEl) {
              row3 = document.createElement('div');
              row3.className = 'mt-row-3';
              row3.innerHTML = '<span class="mt-excerpt-line"></span>';
              const foot = bodyEl.querySelector('.mt-footer');
              if (foot) bodyEl.insertBefore(row3, foot);
              else bodyEl.appendChild(row3);
            }
            const ex = row3?.querySelector('.mt-excerpt-line');
            if (ex) {
              if (ex.textContent !== c.excerpt) ex.textContent = c.excerpt;
              if (ex.title !== c.excerpt) ex.title = c.excerpt;
            }
          } else if (row3) {
            row3.remove();
          }
          const metaEl = el.querySelector('.mt-row-3-meta');
          if (metaEl) {
            const metaHtml = (c.unread > 0 ? `<span class="mt-meta-unread">${c.unread} unread</span>` : '') +
              (c.lastSeq > 0 ? `<span class="mt-meta-seq">#${c.lastSeq}</span>` : '');
            if (metaEl.innerHTML !== metaHtml) metaEl.innerHTML = metaHtml;
          }
          if (el.dataset.beeKey !== c.beeKey) {
            el.dataset.beeKey = c.beeKey;
            const oldAv = el.querySelector('.chat-av');
            if (oldAv) oldAv.outerHTML = Bees.renderAvatar(c.m, { size: 42, source: s.origin || '' });
          }
        }
        state.lastMembersKey = fullKey;
        return;
      }
    }

    // FLIP First snapshot
    const reduced = Boolean(window.matchMedia?.('(prefers-reduced-motion: reduce)').matches);
    const firstPos = new Map();
    if (!reduced && container.offsetParent !== null) {
      container.querySelectorAll('[data-member-row]').forEach((el) => {
        firstPos.set(el.dataset.memberRow, { top: el.getBoundingClientRect().top, wasActive: el.dataset.active === '1' });
      });
    }

    const renderCard = (c) => {
      const m = c.m;
      const pendant = renderModelPendant(m.model, m.driver);
      const openBtn = m.conversation_id
        ? `<button type="button" class="mt-icon-btn" data-open-thread="${esc(m.conversation_id)}" title="Open Thread / Copy ID" aria-label="Open Thread">${ICON_OPEN_THREAD}</button>`
        : '';
      const boardBtn = `<button type="button" class="mt-icon-btn" data-view-board="${esc(m.name)}" title="Filter in Board" aria-label="Filter in Board">${ICON_VIEW_BOARD}</button>`;
      const line2 = c.isRoot && totalW > 0
        ? `<div class="mt-row-2"><div class="mt-root-prog"><div class="prog-track"><div class="prog-fill" style="width:${pct}%"></div></div><span class="mt-prog-label">${doneW}/${totalW} done</span></div></div>`
        : (c.taskDesc ? `<div class="mt-row-2"><span class="mt-task-line" title="${esc(c.taskDesc)}">${esc(c.taskDesc)}</span></div>` : '');
      const line3 = c.excerpt ? `<div class="mt-row-3"><span class="mt-excerpt-line" title="${esc(c.excerpt)}">${esc(c.excerpt)}</span></div>` : '';
      const metaHtml = (c.unread > 0 ? `<span class="mt-meta-unread">${c.unread} unread</span>` : '') +
        (c.lastSeq > 0 ? `<span class="mt-meta-seq">#${c.lastSeq}</span>` : '');
      const footer = (pendant || metaHtml)
        ? `<div class="mt-footer"><div class="mt-footer-model">${pendant}</div><span class="mt-row-3-meta">${metaHtml}</span></div>`
        : '';

      return `<div class="mt-card${c.isRoot ? ' mt-root-card' : ''}" role="listitem" data-member="${esc(m.name)}" data-bee-key="${esc(c.beeKey)}">` +
        `${Bees.renderAvatar(m, { size: 42, source: s.origin || '' })}` +
        `<div class="mt-body">` +
        `<div class="mt-row-1"><div class="mt-id-group"><span class="tm-name${c.isRoot ? ' coord-name' : ''}">@${esc(m.name)}</span><span class="${c.statusCls}">${c.statusHtml}</span></div>` +
        `<div class="mt-icon-actions">${openBtn}${boardBtn}</div></div>` +
        `${line2}${line3}${footer}` +
        `</div></div>`;
    };

    let html = '';
    if (coord) html += `<div>${renderCard(modelOf(coord, true))}</div>`;
    if (workers.length) {
      html += '<div class="mt-branches">';
      if (activeWorkers.length) {
        html += `<div class="mt-group-label">ACTIVE · ${activeWorkers.length}</div>`;
        html += activeWorkers.map((m) => `<div class="mt-branch-item" data-member-row="${esc(m.name)}" data-active="1">${renderCard(modelOf(m, false))}</div>`).join('');
      }
      if (standingByWorkers.length) {
        html += `<div class="mt-group-label">STANDING BY · ${standingByWorkers.length}</div>`;
        html += standingByWorkers.map((m) => `<div class="mt-branch-item" data-member-row="${esc(m.name)}" data-active="0">${renderCard(modelOf(m, false))}</div>`).join('');
      }
      html += '</div>';
    }
    container.innerHTML = html;
    state.lastMembersStructKey = structKey;
    state.lastMembersKey = fullKey;

    // FLIP Play
    if (firstPos.size) {
      const moved = [];
      container.querySelectorAll('[data-member-row]').forEach((el) => {
        const prev = firstPos.get(el.dataset.memberRow);
        if (!prev) return;
        const dy = prev.top - el.getBoundingClientRect().top;
        if (Math.abs(dy) <= 2) return;
        el.style.transition = 'none';
        el.style.transform = `translateY(${dy.toFixed(1)}px)`;
        if (!prev.wasActive && el.dataset.active === '1') el.classList.add('is-promoting');
        moved.push(el);
      });
      if (moved.length) {
        void container.getBoundingClientRect();
        for (const el of moved) {
          let done = false;
          const finish = () => {
            if (done) return;
            done = true;
            el.style.transition = '';
            el.style.transform = '';
            el.classList.remove('is-promoting');
          };
          el.style.transition = 'transform 360ms cubic-bezier(0.22, 1, 0.36, 1)';
          el.style.transform = 'translateY(0)';
          el.addEventListener('transitionend', finish, { once: true });
          setTimeout(finish, 420);
        }
      }
    }
  }

  // =========================================================================
  // Tab 5: Raw — Unified Segmented Selector + Pretty JSON Viewer
  // =========================================================================

  async function renderRaw() {
    const pre = $('raw');
    const meta = $('raw-meta');
    const s = state.snap;
    if (!pre || !s) return;

    document.querySelectorAll('.raw-btn').forEach((btn) => {
      const on = btn.dataset.raw === state.rawKind;
      btn.classList.toggle('on', on);
      btn.setAttribute('aria-pressed', String(on));
    });

    const key = `${state.swarmId}|${s.etag || s.head}`;
    if (state.rawKey !== key) {
      try {
        const res = await fetchJson(`/api/swarm/raw?conversationId=${encodeURIComponent(state.swarmId)}`);
        state.rawData = res?.raw || {};
        state.rawKey = key;
      } catch {
        state.rawData = state.rawData || {};
      }
    }

    let text = '';
    const r = state.rawData || {};
    if (state.rawKind === 'members') {
      text = r.members || JSON.stringify(s.members || [], null, 2);
    } else if (state.rawKind === 'board') {
      text = r.board || (s.messages || []).map((m) => JSON.stringify(m)).join('\n');
    } else if (state.rawKind === 'plan') {
      text = r.plan || (s.plan ? JSON.stringify(parsePlan(s), null, 2) : '{}');
    } else if (state.rawKind === 'swarm') {
      text = r.swarm || JSON.stringify({ id: s.id, title: s.title, head: s.head, origin: s.origin, memberCount: (s.members || []).length }, null, 2);
    }

    if (state.rawKind !== 'board' && text) {
      try { text = JSON.stringify(JSON.parse(text), null, 2); } catch {}
    }

    if (meta) {
      const bytes = new Blob([text]).size;
      const lines = text ? text.split('\n').length : 0;
      meta.textContent = `${state.rawKind}.${state.rawKind === 'board' ? 'jsonl' : 'json'} · ${lines} lines · ${bytes < 1024 ? bytes + ' B' : (bytes / 1024).toFixed(1) + ' KB'}`;
    }
    if (pre.textContent !== text) pre.textContent = text;
  }

  // =========================================================================
  // Event Wiring
  // =========================================================================

  function closeAllPopovers() {
    document.querySelectorAll('.cselect.open').forEach((w) => {
      w.classList.remove('open');
      w.querySelector('.cselect-btn')?.setAttribute('aria-expanded', 'false');
      const menu = getCustomSelectMenu(w);
      if (menu) {
        menu.classList.add('hidden');
        if (menu.parentElement !== w) w.appendChild(menu);
      }
    });
  }

  function positionPopover(btn, menu) {
    const r = btn.getBoundingClientRect();
    const mw = menu.offsetWidth || 200;
    const mh = menu.offsetHeight || 180;
    const pad = 8;
    const left = Math.max(pad, Math.min(window.innerWidth - mw - pad, r.left));
    let top = r.bottom + 6;
    if (top + mh > window.innerHeight - pad && r.top - 6 - mh >= pad) {
      top = r.top - 6 - mh;
    } else {
      top = Math.max(pad, Math.min(window.innerHeight - mh - pad, top));
    }
    menu.style.left = `${Math.round(left)}px`;
    menu.style.top = `${Math.round(top)}px`;
  }

  // Tabs
  document.querySelectorAll('.tab').forEach((btn) => {
    btn.addEventListener('click', () => selectTab(btn.dataset.tab));
  });
  document.querySelector('.tabs')?.addEventListener('keydown', (e) => {
    const i = TABS.indexOf(state.tab);
    if (e.key === 'ArrowRight') { e.preventDefault(); selectTab(TABS[(i + 1) % TABS.length], true); }
    else if (e.key === 'ArrowLeft') { e.preventDefault(); selectTab(TABS[(i - 1 + TABS.length) % TABS.length], true); }
  });

  // Popover selects (Swarm Switcher, From, To) — portaled to document.body to escape sticky stacking contexts
  document.addEventListener('click', (e) => {
    const btn = e.target.closest('.cselect-btn');
    if (btn) {
      if (btn.disabled) return;
      e.stopPropagation();
      const wrap = btn.closest('.cselect');
      const menu = getCustomSelectMenu(wrap);
      const wasOpen = wrap?.classList.contains('open');
      closeAllPopovers();
      if (!wasOpen && wrap && menu) {
        wrap.classList.add('open');
        btn.setAttribute('aria-expanded', 'true');
        if (menu.parentElement !== document.body) document.body.appendChild(menu);
        menu.classList.remove('hidden');
        positionPopover(btn, menu);
      }
      return;
    }
    const opt = e.target.closest('.cselect-opt');
    if (opt) {
      e.stopPropagation();
      const menu = opt.closest('.cselect-menu');
      const wrap = menu?._cselectWrap || opt.closest('.cselect');
      const id = wrap?.dataset.cselect;
      const val = opt.dataset.cselectVal ?? '';
      closeAllPopovers();
      if (id === 'f-swarm') {
        switchSwarm(val);
      } else if (id && $(id)) {
        $(id).value = val;
        syncCustomSelectLabel(id);
        renderFeed();
      }
      return;
    }
    if (!e.target.closest('.cselect-menu')) closeAllPopovers();
  });

  window.addEventListener('scroll', (e) => {
    if (e.target && e.target.closest && e.target.closest('.cselect-menu')) return;
    closeAllPopovers();
  }, true);
  window.addEventListener('resize', () => closeAllPopovers());

  // Overview topology controls & interactions
  $('ov-flow-prev')?.addEventListener('click', () => ovFlowStepReplay(-1));
  $('ov-flow-replay')?.addEventListener('click', () => ovFlowToggleReplay());
  $('ov-flow-next')?.addEventListener('click', () => ovFlowStepReplay(1));
  $('ov-flow-live')?.addEventListener('click', () => ovFlowExitReplay());
  $('ov-flow-all')?.addEventListener('click', () => {
    ovFlow.allLinks = !ovFlow.allLinks;
    renderOverviewFlow();
  });
  $('ov-flow-zoom-in')?.addEventListener('click', () => ovFlowZoomBy(1.18));
  $('ov-flow-zoom-out')?.addEventListener('click', () => ovFlowZoomBy(1 / 1.18));
  $('ov-flow-fit')?.addEventListener('click', () => {
    ovFlow.selected = null;
    ovFlow.autoCameraKey = 'manual-fit';
    ovFlow.nodeOffsets.clear();
    renderOverviewFlow();
    ovFlowFit(true);
  });

  const ovCanvas = $('ov-flow-canvas');
  if (ovCanvas) {
    ovCanvas.addEventListener('mouseover', (e) => {
      const card = e.target.closest('.ovf-card[data-member]');
      const name = card?.dataset.member || null;
      if (name !== ovFlow.hovered) {
        ovFlow.hovered = name;
        ovFlowApplyFocus();
      }
    });
    ovCanvas.addEventListener('mouseleave', () => {
      if (ovFlow.hovered !== null) {
        ovFlow.hovered = null;
        ovFlowApplyFocus();
      }
    });
    ovCanvas.addEventListener('pointerdown', (e) => {
      const card = e.target.closest('.ovf-card[data-member]');
      if (!card || e.button !== 0) return;
      e.stopPropagation();
      ovFlowCancelAnim();
      const name = card.dataset.member;
      const cur = ovFlow.nodeOffsets.get(name) || { dx: 0, dy: 0 };
      ovFlow.dragNode = name;
      ovFlow.dragMoved = false;
      ovFlow.dragStartX = e.clientX;
      ovFlow.dragStartY = e.clientY;
      ovFlow.dragOrigX = cur.dx;
      ovFlow.dragOrigY = cur.dy;
    });
    ovCanvas.addEventListener('click', (e) => {
      if (ovFlow.panMoved || ovFlow.dragMoved) return;
      const card = e.target.closest('.ovf-card[data-member]');
      if (card) {
        const name = card.dataset.member;
        const nextSel = ovFlow.selected === name ? null : name;
        ovFlow.selected = nextSel;
        renderOverviewFlow();
        if (nextSel) ovFlowFocusNode(nextSel, 380);
        else ovFlowFit(true);
      } else if (ovFlow.selected) {
        ovFlow.selected = null;
        renderOverviewFlow();
        ovFlowFit(true);
      }
    });
  }

  const ovWrap = $('ov-flow-wrap');
  if (ovWrap) {
    ovWrap.addEventListener('wheel', (e) => {
      const dy = e.deltaMode === 1 ? e.deltaY * 16 : e.deltaY;
      if (!dy) return;
      e.preventDefault();
      ovFlowCancelAnim();
      const prev = ovFlow.scale;
      const sens = e.ctrlKey ? 0.0085 : 0.0018;
      const factor = Math.exp(-Math.max(-240, Math.min(240, dy)) * sens);
      const next = Math.max(0.45, Math.min(2.4, prev * factor));
      if (Math.abs(next - prev) < 0.0005) return;
      ovFlow.userZoomed = true;
      const rect = ovWrap.getBoundingClientRect();
      const mx = e.clientX - rect.left;
      const my = e.clientY - rect.top;
      ovFlow.tx = mx - ((mx - ovFlow.tx) * next) / prev;
      ovFlow.ty = my - ((my - ovFlow.ty) * next) / prev;
      ovFlow.scale = next;
      ovFlowApplyViewport();
    }, { passive: false });

    ovWrap.addEventListener('pointerdown', (e) => {
      if (e.button !== 0 || e.target.closest('button, .ovf-card')) return;
      ovFlowCancelAnim();
      ovFlow.panning = true;
      ovFlow.panMoved = false;
      ovFlow.startX = e.clientX;
      ovFlow.startY = e.clientY;
      ovFlow.origTx = ovFlow.tx;
      ovFlow.origTy = ovFlow.ty;
      ovWrap.classList.add('panning');
    });

    let lastWrapW = 0;
    let resizeRaf = 0;
    new ResizeObserver(() => {
      const w = Math.round(ovWrap.getBoundingClientRect().width);
      if (w < 80 || (lastWrapW > 0 && Math.abs(w - lastWrapW) <= 18)) return;
      lastWrapW = w;
      cancelAnimationFrame(resizeRaf);
      resizeRaf = requestAnimationFrame(() => {
        if (state.snap && state.tab === 'overview') renderOverviewFlow();
      });
    }).observe(ovWrap);
  }

  window.addEventListener('pointermove', (e) => {
    if (ovFlow.dragNode) {
      const dx = (e.clientX - ovFlow.dragStartX) / Math.max(0.2, ovFlow.scale);
      const dy = (e.clientY - ovFlow.dragStartY) / Math.max(0.2, ovFlow.scale);
      if (Math.abs(dx) > 3 || Math.abs(dy) > 3) ovFlow.dragMoved = true;
      if (ovFlow.dragMoved) {
        ovFlow.nodeOffsets.set(ovFlow.dragNode, { dx: ovFlow.dragOrigX + dx, dy: ovFlow.dragOrigY + dy });
        renderOverviewFlow();
      }
      return;
    }
    if (!ovFlow.panning) return;
    const dx = e.clientX - ovFlow.startX;
    const dy = e.clientY - ovFlow.startY;
    if (Math.abs(dx) > 4 || Math.abs(dy) > 4) ovFlow.panMoved = true;
    if (ovFlow.panMoved) {
      ovFlow.userZoomed = true;
      ovFlow.tx = ovFlow.origTx + dx;
      ovFlow.ty = ovFlow.origTy + dy;
      ovFlowApplyViewport();
    }
  });

  window.addEventListener('pointerup', () => {
    if (ovFlow.dragNode) {
      ovFlow.dragNode = null;
      setTimeout(() => { ovFlow.dragMoved = false; }, 0);
    }
    if (ovFlow.panning) {
      ovFlow.panning = false;
      ovWrap?.classList.remove('panning');
      setTimeout(() => { ovFlow.panMoved = false; }, 0);
    }
  });

  // Overview ticker & collapsible summary
  $('ov-flow-ticker')?.addEventListener('click', (e) => {
    const btn = e.target.closest('[data-go-seq]');
    if (btn) goToPost(Number(btn.dataset.goSeq));
  });
  $('ov-summary')?.addEventListener('click', (e) => {
    const btn = e.target.closest('[data-toggle-acc]');
    if (!btn) return;
    const id = btn.dataset.toggleAcc;
    if (state.ovOpenAcc.has(id)) state.ovOpenAcc.delete(id);
    else state.ovOpenAcc.add(id);
    renderOverviewSummary();
  });

  // Tasks & Members delegated actions
  const handleSharedAction = (e) => {
    const seqBtn = e.target.closest('[data-go-seq]');
    if (seqBtn) { e.stopPropagation(); goToPost(Number(seqBtn.dataset.goSeq)); return true; }
    const openBtn = e.target.closest('[data-open-thread]');
    if (openBtn) { e.stopPropagation(); openThread(openBtn.dataset.openThread); return true; }
    const boardBtn = e.target.closest('[data-view-board]');
    if (boardBtn) {
      e.stopPropagation();
      const target = boardBtn.dataset.viewBoard;
      if ($('f-agent') && target) {
        $('f-agent').value = target;
        syncCustomSelectLabel('f-agent');
      }
      selectTab('feed');
      renderFeed();
      return true;
    }
    return false;
  };

  $('tasks-view')?.addEventListener('click', (e) => {
    const modeBtn = e.target.closest('[data-tasks-mode]');
    if (modeBtn) {
      state.tasksMode = modeBtn.dataset.tasksMode === 'group' ? 'group' : 'status';
      renderTasks();
      return;
    }
    const filterBtn = e.target.closest('[data-tasks-filter]');
    if (filterBtn) {
      state.tasksFilter = filterBtn.dataset.tasksFilter || 'all';
      renderTasks();
      return;
    }
    handleSharedAction(e);
  });

  $('members')?.addEventListener('click', (e) => { handleSharedAction(e); });

  // Board toolbar & feed interactions
  $('f-search')?.addEventListener('input', () => renderFeed());
  $('f-toggle')?.addEventListener('click', () => {
    const f = $('filters');
    if (!f) return;
    const open = f.classList.toggle('hidden') === false;
    $('f-toggle')?.setAttribute('aria-expanded', String(open));
  });
  $('f-clear')?.addEventListener('click', () => {
    if ($('f-search')) $('f-search').value = '';
    if ($('f-agent')) $('f-agent').value = '';
    if ($('f-mention')) $('f-mention').value = '';
    syncCustomSelectLabel('f-agent');
    syncCustomSelectLabel('f-mention');
    renderFeed();
  });
  $('feed')?.addEventListener('click', (e) => {
    const exp = e.target.closest('[data-toggle-expand]');
    if (exp) {
      const seq = Number(exp.dataset.toggleExpand);
      if (state.expandedSeqs.has(seq)) state.expandedSeqs.delete(seq);
      else state.expandedSeqs.add(seq);
      renderFeed();
      return;
    }
    const fromBtn = e.target.closest('[data-from-filter]');
    if (fromBtn) {
      if ($('f-agent')) $('f-agent').value = fromBtn.dataset.fromFilter;
      syncCustomSelectLabel('f-agent');
      renderFeed();
      return;
    }
    const mBtn = e.target.closest('[data-mention-filter]');
    if (mBtn) {
      if ($('f-mention')) $('f-mention').value = mBtn.dataset.mentionFilter;
      syncCustomSelectLabel('f-mention');
      renderFeed();
      return;
    }
    const seqBtn = e.target.closest('[data-go-seq]');
    if (seqBtn) goToPost(Number(seqBtn.dataset.goSeq));
  });

  $('jump-latest')?.addEventListener('click', () => {
    state.stickBottom = true;
    window.scrollTo({ top: document.documentElement.scrollHeight, behavior: 'smooth' });
  });
  window.addEventListener('scroll', () => {
    if (state.tab !== 'feed') return;
    state.stickBottom = window.innerHeight + window.scrollY >= document.documentElement.scrollHeight - 100;
    updateJumpButton();
  }, { passive: true });

  // Raw controls
  document.querySelectorAll('.raw-btn').forEach((btn) => {
    btn.addEventListener('click', () => {
      state.rawKind = btn.dataset.raw || 'members';
      renderRaw();
    });
  });
  $('raw-copy')?.addEventListener('click', async () => {
    const lbl = $('raw-copy-label');
    try {
      await navigator.clipboard.writeText($('raw')?.textContent || '');
      if (lbl) lbl.textContent = 'Copied';
    } catch {
      if (lbl) lbl.textContent = 'Copy failed';
    }
    setTimeout(() => { if (lbl) lbl.textContent = 'Copy'; }, 1200);
  });

  // Sync sticky header offset & keyboard Escape
  const headerEl = document.querySelector('.header');
  if (headerEl) {
    new ResizeObserver(() => {
      document.documentElement.style.setProperty('--header-h', `${headerEl.offsetHeight}px`);
    }).observe(headerEl);
  }
  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape') closeAllPopovers();
  });
  document.addEventListener('visibilitychange', () => {
    if (!document.hidden) pollNow();
  });

  // Boot
  selectTab(state.tab);
  pollNow();
})();
