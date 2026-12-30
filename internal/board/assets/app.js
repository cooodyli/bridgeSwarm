/*
 * Native Swarm Board frontend. Shows only the swarm of the conversation this
 * pane belongs to: polls /api/swarm, which re-resolves that conversation on
 * every call, and renders overview/board/members/graph/raw, or an empty state
 * when the conversation has no swarm.
 *
 * The Overview tab shows the narrator's view (view.json + view.html, written
 * by the swarm's narrator member) inside trusted chrome. The narrator's HTML
 * is untrusted: it runs only in a sandboxed srcdoc frame (scripts, no same
 * origin, no network via CSP), talks to this page only through a small
 * validated postMessage protocol, and can always be replaced by the plain
 * view, which renders the same (validated) view.json here.
 */
(() => {
  const POLL_MS = 1500;          // live refresh while a swarm is shown
  const REMOTE_POLL_MS = 5000;   // refresh cadence over remote loopback bridge
  const IDLE_POLL_MS = 3000;     // re-resolve cadence while there is no swarm
  const HIDDEN_POLL_MS = 60000;  // keep remote board watch (<3m idle) alive while hidden
  const FEED_PAGE_SIZE = 200;    // tail window of Board posts mounted at once
  const $ = (id) => document.getElementById(id);
  // Per-swarm indexes, render caches, and paging state (reset on swarm switch).
  const freshCaches = () => ({
    // Roster lookup indexes, rebuilt when rosterKey changes.
    rosterKey: '',  // board epoch + roster/channel digest
    memberByName: new Map(),
    memberByLower: new Map(),
    memberLowerGroups: new Map(),  // lowercase '<prefix>' -> '<prefix>-<n>' shards
    // Incremental indexes over currently loaded snap.messages.
    msgBySeq: new Map(),
    posters: new Set(),
    channelCounts: new Map(),
    msgIndexMeta: { count: 0, firstSeq: 0, firstText: '', lastSeq: 0, lastText: '' },
    msgRewriteRev: 0,  // bumped on in-place message rewrites
    // Render memoization and Board feed windowing.
    filtersSig: '',
    agentsSig: '',
    lastFeedStatusSig: '',
    lastTasksKey: '',
    lastMembersKey: '',
    lastMembersStructureKey: '',
    feedLimit: FEED_PAGE_SIZE,
    feedState: null,
    clampsDirty: false,  // deferred "Show more" overflow check while hidden
    graphCache: null,
    graphHasPulse: false,
    // Lazy Raw tab payload fetched from /api/swarm/raw under omitRaw=1.
    loadedRaw: null,
    loadedRawKey: '',
    rawInFlight: null,
    // Server summary of the older [0, messagesOffset) prefix omitted by ?tail=N;
    // cleared once full history is loaded (messagesOffset === 0).
    messagesOffset: 0,
    viewKey: '',         // narrator attention-refs key so delta polls refresh pins on change
    nonControlCount: 0,  // full-board count for the live Graph replay bar
    firstPostTs: null,
    serverFirstUnreadSeq: 0,
    pinnedMessages: null,  // omitted briefs/wakeups/last posts for Overview & Members
    extraPosters: [],      // off-roster authors from the omitted prefix
    serverChannelCounts: null,
    // On-demand older-message loader (/api/swarm/messages) and deferred actions.
    historyInFlight: null,
    historyQueued: null,  // coalesced follow-up request to run next
    historyWaiters: [],   // resolvers awaiting chained/retried history completion
    historyError: false,
    pendingJumpSeq: 0,
    pendingReplay: null,  // { play: true } | { idx }, resumed at offset 0
  });
  const state = {
    conv: null,       // conversation the shown data was resolved for
    swarm: null,      // coordinator conversation id of the shown swarm
    view: 'loading',  // loading | board | empty
    etag: '',
    snap: null,
    me: null,  // roster name of the current conversation
    seenSeqs: new Set(),
    firstLoad: true,
    hiddenAgents: new Set(),
    // The channel the feed narrows to: '' for every channel, 'main', or a
    // channel name. Only offered once the swarm has a non-main channel.
    channel: '',
    // Killed members are hidden from the Members tab unless the user asks.
    // The Overview is the default tab; without a narrator (or before it has
    // published) the pane falls back to the Board until the user picks a tab.
    tab: 'feed',
    tabChosen: false,
    tasksMode: 'status',
    tasksFilter: 'all',
    graphView: 'flow',
    flowCompletedExpanded: false,
    autoPlayedSwarm: null,
    selectedMember: null,
    hoveredMember: null,
    newEdgeKeys: new Set(),
    lastOk: 0,
    expanded: new Set(),
    rawKind: 'members',
    // Whether the board feed is pinned to its newest post. Starts true so the
    // board opens on the latest posts; the user scrolling away clears it and
    // scrolling back to the bottom sets it again.
    stick: true,
    ...freshCaches(),
  };
  // The page itself decides where the feed starts (at the newest post).
  if ('scrollRestoration' in history) history.scrollRestoration = 'manual';

  const rawSearch =
    (typeof window.__ANTIGRAVITY_SIDECAR_SEARCH__ === 'string' &&
      window.__ANTIGRAVITY_SIDECAR_SEARCH__) ||
    location.search;
  const params = new URLSearchParams(rawSearch);
  const isRemoteHost = () =>
    window.__ANTIGRAVITY_SIDECAR_CONFIG__?.remoteHost === true;
  const normalizeTab = (t) => (t === 'team' || t === 'graph' ? 'members' : t);
  const initialTab = normalizeTab(params.get('tab'));
  const urlTabChosen = !!(initialTab && document.querySelector(`.tab[data-tab="${CSS.escape(initialTab)}"]`));
  const currentConv = () => window.sidecar?.conversationId || params.get('conversationId') || '';

  // GET routes bypass token auth, so plain fetch works both in the iframe and standalone.
  async function getJson(path, { backgroundPoll = false } = {}) {
    const f = window.sidecar?.fetch ? window.sidecar.fetch.bind(window.sidecar) : fetch;
    const init = backgroundPoll
      ? { method: 'GET', headers: { 'X-Sidecar-Background-Poll': '1' } }
      : { method: 'GET' };
    const res = await f(path, init);
    if (!res.ok) throw new Error(`${path}: ${res.status}`);
    return res.json();
  }

  // ---------- theme ----------
  // preload.js writes the host's tokens onto :root. Mark the root light/dark
  // from --background's luminance so native controls and status hues follow.
  function syncScheme() {
    const probe = document.createElement('span');
    probe.style.cssText = 'position:absolute;visibility:hidden;color:var(--background, #f7f7f8)';
    document.documentElement.appendChild(probe);
    const c = getComputedStyle(probe).color;
    probe.remove();
    const nums = (c.match(/[\d.]+/g) || []).map(Number);
    if (nums.length < 3) return;
    // "rgb(r, g, b)" is 0-255; "color(srgb r g b)" is 0-1.
    const scale = c.startsWith('color(') ? 1 : 255;
    const [r, g, b] = nums.slice(0, 3).map((v) => v / scale);
    const lum = 0.2126 * r + 0.7152 * g + 0.0722 * b;
    const theme = lum < 0.5 ? 'dark' : 'light';
    if (document.documentElement.dataset.theme !== theme) document.documentElement.dataset.theme = theme;
  }
  syncScheme();
  // Theme changes are forwarded to the narrator frame too (postTheme is
  // defined below; the observer only fires after startup).
  new MutationObserver(() => {
    syncScheme();
    postTheme();
  }).observe(document.documentElement, { attributes: true, attributeFilter: ['style'] });

  // ---------- helpers ----------
  const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
  // "working" means mid-turn (thinking, running a tool, or waiting on the model) or waiting on its own background command, so show it as "active".
  const STATUS_LABEL = { working: 'Active', waiting: 'Waiting', killed: 'Killed' };
  const statusLabel = (st) => STATUS_LABEL[st] || st || '';
  const members = () => state.snap?.members || [];
  const memberOf = (name) => state.memberByName.get(name);
  const memberByLower = (lower) => state.memberByLower.get(lower);
  // Board times are "YYYY-MM-DD HH:MM:SS" in the LS host's local time, which
  // can differ from this browser's zone (e.g. a UTC remote host viewed from a
  // laptop). The server resolves them to epoch ms (m.ts) on the LS host; the raw
  // string is only parsed here as a fallback.
  const parseTime = (t) => (t ? Date.parse(t.replace(' ', 'T')) : NaN);
  const msgMs = (m) => (Number.isFinite(m?.ts) ? m.ts : parseTime(m?.time));
  const isoTime = (ms) => (Number.isFinite(ms) ? new Date(ms).toISOString() : '');
  const sameDay = (a, b) =>
    a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate();
  // Build the date formatters once. toLocaleString builds a new formatter on
  // every call, and the feed formats three times per post.
  const clockFormat = new Intl.DateTimeFormat(undefined, { hour: 'numeric', minute: '2-digit' });
  const dayClockFormat = new Intl.DateTimeFormat(undefined, { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' });
  const fullFormat = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'medium' });
  // Wall-clock time in the viewer's zone, e.g. "4:32 PM"; earlier days get the
  // date too, e.g. "Oct 3, 4:32 PM".
  function fmtClock(ms) {
    if (!Number.isFinite(ms)) return '';
    const d = new Date(ms);
    return (sameDay(d, new Date()) ? clockFormat : dayClockFormat).format(d);
  }
  // Full date and time for tooltips.
  const fmtFull = (ms) => (Number.isFinite(ms) ? fullFormat.format(ms) : '');
  function fmtDur(ms) {
    const s = Math.max(0, Math.round((ms || 0) / 1000));
    if (s < 60) return `${s}s`;
    if (s < 3600)
      return `${Math.floor(s / 60)}m ${String(s % 60).padStart(2, '0')}s`;
    return `${Math.floor(s / 3600)}h ${String(Math.floor((s % 3600) / 60)).padStart(2, '0')}m`;
  }
  const plural = (n, one, many = `${one}s`) => `${n} ${n === 1 ? one : many}`;

  // Inline icons (16px grid, stroke = currentColor).
  const ICON = {
    play: '<svg class="icon" width="16" height="16" viewBox="0 0 16 16" aria-hidden="true"><path class="fill" d="M5 3.6v8.8a.5.5 0 0 0 .76.43l7-4.4a.5.5 0 0 0 0-.86l-7-4.4A.5.5 0 0 0 5 3.6z"/></svg>',
    pause: '<svg class="icon" width="16" height="16" viewBox="0 0 16 16" aria-hidden="true"><rect class="fill" x="4" y="3.5" width="2.75" height="9" rx=".75"/><rect class="fill" x="9.25" y="3.5" width="2.75" height="9" rx=".75"/></svg>',
    arrow: '<svg class="icon arrow" width="12" height="12" viewBox="0 0 16 16" aria-hidden="true"><path d="M3 8h9.5M9 4.5 12.5 8 9 11.5"/></svg>',
    open: '<svg class="icon" width="16" height="16" viewBox="0 0 16 16" aria-hidden="true"><path d="M7 3.5H4.5a1 1 0 0 0-1 1v7a1 1 0 0 0 1 1h7a1 1 0 0 0 1-1V9"/><path d="M9.5 3.5h3v3M12.5 3.5 7.5 8.5"/></svg>',
    search: '<svg class="icon" width="16" height="16" viewBox="0 0 16 16" aria-hidden="true"><circle cx="7" cy="7" r="4.25"/><path d="m10.25 10.25 3.25 3.25"/></svg>',
    inbox: '<svg class="icon" width="16" height="16" viewBox="0 0 16 16" aria-hidden="true"><path d="M2.5 9.5 4 4a1 1 0 0 1 1-.75h6a1 1 0 0 1 1 .75l1.5 5.5v2.5a1 1 0 0 1-1 1h-9a1 1 0 0 1-1-1z"/><path d="M2.5 9.5h3l1 1.5h3l1-1.5h3"/></svg>',
  };

  // Collapse complete numbered groups (e.g. researcher-1..N when all N are
  // mentioned) into their shared prefix ("researcher") for the row header.
  function collapseRecipientGroups(names, roster = members()) {
    if (!names.length) return names;
    const set = new Set(names);
    const groups = new Map();
    for (const mem of roster) {
      const match = mem.name.match(/^(.+)-\d+$/);
      if (!match) continue;
      const prefix = match[1];
      if (!groups.has(prefix)) groups.set(prefix, []);
      groups.get(prefix).push(mem.name);
    }
    const collapsed = new Set();
    const out = [];
    for (const n of names) {
      const match = n.match(/^(.+)-\d+$/);
      const prefix = match?.[1];
      const group = prefix ? groups.get(prefix) : null;
      if (group && group.length >= 2 && group.every((g) => set.has(g))) {
        if (!collapsed.has(prefix)) {
          collapsed.add(prefix);
          out.push(prefix);
        }
      } else {
        out.push(n);
      }
    }
    return out;
  }

  // Recipients of a post, as quiet "@name" text for the row header.
  function recipientsHtml(m) {
    const names = collapseRecipientGroups((m.mentions || []).filter((n) => n !== m.agent));
    const parts = names.map((n) => `<span>@${esc(n)}</span>`);
    for (const c of m.channel_mentions || []) parts.push(`<span>@#${esc(c)}</span>`);
    if (m.all) parts.push('<span>@all</span>');
    return parts.length ? `<span class="msg-to">${ICON.arrow}${parts.join('')}</span>` : '';
  }

  // Highlight @name the way board/mentions.go matches it: "@" at a word start,
  // followed by a roster name or numbered group prefix (case-insensitive) and
  // then a non-name rune. Runs on already-escaped HTML; escaping never produces
  // name runes directly before "@".
  const MENTION_RE = /(^|[^\p{L}\p{N}_-])@([\p{L}\p{N}_-]+)/gu;
  // "@#channel": highlighted when it names one of the swarm's channels (the
  // server decides whom it calls on: m.via_channel).
  const CHANNEL_MENTION_RE = /(^|[^\p{L}\p{N}_-])@#([a-z][a-z0-9-]{0,23})(?![\p{L}\p{N}_-])/giu;
  function highlightChannelMentions(html) {
    if (!hasChannels()) return html;
    return html.replace(CHANNEL_MENTION_RE, (all, pre, name) => {
      const c = swarmChannels().find((x) => x.name === name.toLowerCase());
      if (!c) return all;
      const tip = c.archived ? `#${c.name} is archived: this addresses nobody` : `Everyone in #${c.name}`;
      return `${pre}<span class="mention channel${c.archived ? ' archived' : ''}" title="${esc(tip)}">@#${name}</span>`;
    });
  }
  // Authentic T3 Code Provider Icons & Calm Model Pendant
  // (used in Board chat headers, Swarm Ops unit nodes, and Team member cards).
  const OPENAI_LOGO_PATH = 'M252.794 108.802C289.191 99.0484 326.265 110.305 351.148 135.135C385.113 126.072 422.85 134.862 449.492 161.505C476.136 188.149 484.925 225.888 475.862 259.85V259.854C500.696 284.735 511.95 321.81 502.198 358.207C492.447 394.602 464.161 421.084 430.215 430.217C421.083 464.162 394.603 492.448 358.206 502.199C321.812 511.951 284.734 500.693 259.852 475.864C225.887 484.927 188.15 476.137 161.507 449.495C134.864 422.851 126.073 385.111 135.136 351.149C110.304 326.266 99.0496 289.192 108.801 252.795C118.552 216.4 146.84 189.918 180.784 180.785C189.917 146.841 216.396 118.553 252.794 108.802ZM374.292 407.145C374.292 411.271 372.092 415.086 368.517 417.148L283.723 466.102C302.487 480.585 327.555 486.459 352.217 479.852C386.997 470.532 410.068 439.312 410.555 405.006V317.717C410.555 315.08 409.125 312.621 406.843 311.303L374.292 292.509V407.145ZM251.868 415.897C248.296 417.959 243.893 417.959 240.317 415.897L155.526 366.942C152.366 390.436 159.811 415.08 177.866 433.136H177.863C203.325 458.594 241.896 462.962 271.85 446.232L347.449 402.586C349.735 401.268 351.148 398.8 351.148 396.163V358.579L251.868 415.897ZM368.602 220.628C366.319 219.309 363.474 219.318 361.191 220.637L328.641 239.431L427.921 296.749C431.496 298.811 433.697 302.627 433.697 306.752V404.661C455.622 395.654 473.244 376.881 479.851 352.218C489.169 317.442 473.668 281.85 444.201 264.274L368.602 220.628ZM177.303 206.34C155.377 215.348 137.756 234.122 131.148 258.783C121.832 293.561 137.331 329.153 166.799 346.727L242.398 390.373C244.68 391.692 247.525 391.684 249.807 390.366L282.357 371.572L183.078 314.253C179.504 312.189 177.303 308.375 177.303 304.251V206.34ZM259.849 279.145V331.858L305.5 358.213L351.15 331.858V279.145L305.5 252.789L259.849 279.145ZM327.276 144.9C308.512 130.418 283.445 124.543 258.782 131.15C224.002 140.471 200.931 171.691 200.445 205.995V293.286C200.445 295.923 201.875 298.381 204.158 299.7L236.707 318.493V203.856C236.707 199.731 238.909 195.916 242.483 193.853L327.276 144.9ZM433.137 177.867C407.675 152.407 369.103 148.038 339.149 164.769L263.55 208.415C261.265 209.734 259.852 212.202 259.852 214.838V252.423L359.132 195.105C362.703 193.041 367.108 193.041 370.682 195.105L455.473 244.06C458.635 220.567 451.189 195.922 433.135 177.867H433.137Z';
  const CLAUDE_LOGO_PATH = 'm50.228 170.321 50.357-28.257.843-2.463-.843-1.361h-2.462l-8.426-.518-28.775-.778-24.952-1.037-24.175-1.296-6.092-1.297L0 125.796l.583-3.759 5.12-3.434 7.324.648 16.202 1.101 24.304 1.685 17.629 1.037 26.118 2.722h4.148l.583-1.685-1.426-1.037-1.101-1.037-25.147-17.045-27.22-18.017-14.258-10.37-7.713-5.25-3.888-4.925-1.685-10.758 7-7.713 9.397.649 2.398.648 9.527 7.323 20.35 15.75L94.817 91.9l3.889 3.24 1.555-1.102.195-.777-1.75-2.917-14.453-26.118-15.425-26.572-6.87-11.018-1.814-6.61c-.648-2.723-1.102-4.991-1.102-7.778l7.972-10.823L71.42 0 82.05 1.426l4.472 3.888 6.61 15.101 10.694 23.786 16.591 32.34 4.861 9.592 2.592 8.879.973 2.722h1.685v-1.556l1.36-18.211 2.528-22.36 2.463-28.776.843-8.1 4.018-9.722 7.971-5.25 6.222 2.981 5.12 7.324-.713 4.73-3.046 19.768-5.962 30.98-3.889 20.739h2.268l2.593-2.593 10.499-13.934 17.628-22.036 7.778-8.749 9.073-9.657 5.833-4.601h11.018l8.1 12.055-3.628 12.443-11.342 14.388-9.398 12.184-13.48 18.147-8.426 14.518.778 1.166 2.01-.194 30.46-6.481 16.462-2.982 19.637-3.37 8.88 4.148.971 4.213-3.5 8.62-20.998 5.184-24.628 4.926-36.682 8.685-.454.324.519.648 16.526 1.555 7.065.389h17.304l32.21 2.398 8.426 5.574 5.055 6.805-.843 5.184-12.962 6.611-17.498-4.148-40.83-9.721-14-3.5h-1.944v1.167l11.666 11.406 21.387 19.314 26.767 24.887 1.36 6.157-3.434 4.86-3.63-.518-23.526-17.693-9.073-7.972-20.545-17.304h-1.36v1.814l4.73 6.935 25.017 37.59 1.296 11.536-1.814 3.76-6.481 2.268-7.13-1.297-14.647-20.544-15.1-23.138-12.185-20.739-1.49.843-7.194 77.448-3.37 3.953-7.778 2.981-6.48-4.925-3.436-7.972 3.435-15.749 4.148-20.544 3.37-16.333 3.046-20.285 1.815-6.74-.13-.454-1.49.194-15.295 20.999-23.267 31.433-18.406 19.702-4.407 1.75-7.648-3.954.713-7.064 4.277-6.286 25.47-32.405 15.36-20.092 9.917-11.6-.065-1.686h-.583L44.07 198.125l-12.055 1.555-5.185-4.86.648-7.972 2.463-2.593 20.35-13.999-.064.065Z';

  // Crisp vector Antigravity rainbow-gradient arch "A" mark (matching T3 Code's AntigravityIcon).
  let agyGradSeq = 0;
  function providerIconSvg(kind, size = 13) {
    if (kind === 'codex') {
      return `<svg class="mp-svg mp-svg-codex" viewBox="100 100 411 411" width="${size}" height="${size}" aria-hidden="true"><path fill="currentColor" fill-rule="evenodd" clip-rule="evenodd" d="${OPENAI_LOGO_PATH}"/></svg>`;
    }
    if (kind === 'claude') {
      return `<svg class="mp-svg mp-svg-claude" viewBox="0 0 256 257" width="${size}" height="${size}" aria-hidden="true"><path fill="#d97757" d="${CLAUDE_LOGO_PATH}"/></svg>`;
    }
    if (kind === 'agy') {
      const gid = `agy-g-${++agyGradSeq}`;
      return `<svg class="mp-svg mp-svg-agy" viewBox="0 0 24 24" width="${size}" height="${size}" fill="none" aria-hidden="true">` +
        `<defs><linearGradient id="${gid}" x1="3" y1="20" x2="21" y2="4" gradientUnits="userSpaceOnUse">` +
        `<stop offset="0%" stop-color="#34a853"/><stop offset="32%" stop-color="#4285f4"/><stop offset="68%" stop-color="#fbbc05"/><stop offset="100%" stop-color="#ea4335"/>` +
        `</linearGradient></defs>` +
        `<path d="M4.2 19.6C6.4 13.8 9.2 4.6 12 4.6c2.8 0 5.6 9.2 7.8 15 .45 1.15-.65 2.15-1.75 1.55-2.15-1.15-4.1-2.55-6.05-2.55s-3.9 1.4-6.05 2.55c-1.1.6-2.2-.4-1.75-1.55z" fill="url(#${gid})"/>` +
        `</svg>`;
    }
    return `<svg class="mp-svg mp-svg-cli" viewBox="0 0 16 16" width="${size}" height="${size}" aria-hidden="true"><path fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" d="M3 4.5 6.5 8 3 11.5M8.5 11.5h4.5"/></svg>`;
  }

  function formatModelLabel(model) {
    let s = String(model || '').trim();
    if (!s) return '';
    // Strip redundant provider/vendor prefixes since the authentic icon already identifies the provider.
    s = s
      .replace(/^(?:codex|openai|antigravity|agy|anthropic|claude|google|models)\//i, '')
      .replace(/-preview$/i, '');
    if (/^gpt-/i.test(s)) {
      return 'GPT-' + s.slice(4).split('-').map((p) => (p ? p.charAt(0).toUpperCase() + p.slice(1) : '')).join('-');
    }
    if (/^o[134](?:-|$)/i.test(s)) {
      return s.toLowerCase();
    }
    if (/^gemini-/i.test(s)) {
      return s.split('-').map((p) => (p ? p.charAt(0).toUpperCase() + p.slice(1) : '')).join(' ');
    }
    if (/^claude-/i.test(s)) {
      return s.slice(7).split('-').map((p) => (p ? p.charAt(0).toUpperCase() + p.slice(1) : '')).join(' ');
    }
    return s.split('-').map((p) => (p ? p.charAt(0).toUpperCase() + p.slice(1) : '')).join(' ');
  }

  function classifyProvider(model, driver) {
    const raw = `${model || ''} ${driver || ''}`.toLowerCase();
    if (/(?:codex|openai|\bgpt[\w.-]*|\bo[134](?:-[\w.-]+)?)/.test(raw)) {
      return { cls: 'codex', provider: 'OpenAI' };
    }
    if (/(?:antigravity|\bagy\b|gemini)/.test(raw)) {
      return { cls: 'agy', provider: 'Antigravity' };
    }
    if (/(?:claude|anthropic|sonnet|opus|haiku)/.test(raw)) {
      return { cls: 'claude', provider: 'Claude' };
    }
    return { cls: 'cli', provider: '' };
  }

  function renderModelPendant(model, driver, { omitIcon = false } = {}) {
    const label = formatModelLabel(model);
    if (!label) return '';
    const info = classifyProvider(model, driver);
    const title = [info.provider, model].filter(Boolean).join(' · ');
    const icon = omitIcon ? '' : providerIconSvg(info.cls, 13);
    return `<span class="model-pendant" title="${esc(title)}" data-provider="${info.cls}">${icon}<span class="mp-label">${esc(label)}</span></span>`;
  }
  window.SwarmUI = { renderModelPendant, providerIconSvg };

  function memberColor(name) {
    const m = memberOf(name);
    const key = (m?.role === 'coordinator' || name === 'coordinator') ? 'coordinator' : String(name || '?');
    return window.SwarmHive?.colorOf ? window.SwarmHive.colorOf(key) : '#6366f1';
  }

  function renderBeeAvatar(name, status, { small = false, large = false, showProvider = false } = {}) {
    const m = memberOf(name);
    const isCoord = m?.role === 'coordinator' || name === 'coordinator';
    const beeKey = isCoord ? 'coordinator' : String(name || '?');
    const color = memberColor(name);
    const st = m?.killed ? 'killed' : (status || m?.status || 'waiting');
    const isWorking = st === 'working';
    const isKilled = st === 'killed';
    const spriteState = isWorking ? 'working' : (isKilled ? 'landed' : 'parked');
    const w = large ? 28 : (small ? 19 : 21);
    const h = large ? 23 : (small ? 15 : 17);
    let spriteHtml = '';
    if (window.SwarmHive?.beeFrameSrc) {
      const f0 = window.SwarmHive.beeFrameSrc(beeKey, spriteState, 0);
      if (isWorking) {
        const f1 = window.SwarmHive.beeFrameSrc(beeKey, 'working', 1);
        spriteHtml = `<span class="pixel-bee-stack">` +
          `<img class="pixel-bee f0" src="${f0}" alt="" width="${w}" height="${h}">` +
          `<img class="pixel-bee f1" src="${f1}" alt="" width="${w}" height="${h}">` +
          `</span>`;
      } else {
        spriteHtml = `<img class="pixel-bee" src="${f0}" alt="" width="${w}" height="${h}">`;
      }
    } else {
      spriteHtml = esc((name || '?').charAt(0).toUpperCase());
    }
    const dot = st ? `<span class="chat-av-dot ${esc(st)}${isWorking ? ' is-live' : ''}" title="${esc(statusLabel(st))}"></span>` : '';
    let provBadge = '';
    if (showProvider && (m?.model || m?.driver)) {
      const prov = classifyProvider(m?.model, m?.driver);
      provBadge = `<span class="chat-av-prov" title="${esc(prov.provider || m?.model || '')}">${providerIconSvg(prov.cls, large ? 11 : 10)}</span>`;
    }
    const cls = ['chat-av', 'bee-av', isCoord ? 'is-coord' : '', large ? 'lg' : (small ? 'sm' : ''), isWorking ? 'is-working' : '', isKilled ? 'is-killed' : ''].filter(Boolean).join(' ');
    const statusKey = `${st}|${m?.model || ''}`;
    return `<span class="${cls}" style="--av:${esc(color)}" data-member="${esc(name)}" data-bee-key="${esc(statusKey)}" aria-hidden="true">${spriteHtml}${dot}${provBadge}</span>`;
  }

  function syncFeedAvatars() {
    const feedEl = $('feed');
    if (!feedEl || !state.snap) return;
    const list = members();
    const sig = list.map((m) => `${m.name}:${m.killed ? 'killed' : (m.status || 'waiting')}:${m.model || ''}`).join(',');
    if (sig === state.lastFeedStatusSig) return;
    state.lastFeedStatusSig = sig;
    const byName = new Map(list.map((m) => [m.name, m]));
    feedEl.querySelectorAll('.chat-av.bee-av[data-member]').forEach((el) => {
      const name = el.dataset.member;
      const m = byName.get(name);
      const st = m ? (m.killed ? 'killed' : (m.status || 'waiting')) : 'waiting';
      const nextKey = `${st}|${m?.model || ''}`;
      if (el.dataset.beeKey === nextKey) return;
      el.outerHTML = renderBeeAvatar(name, st, { showProvider: true });
    });
  }

  function highlightMentions(html) {
    html = highlightChannelMentions(html);
    return html.replace(MENTION_RE, (all, pre, name) => {
      const lower = name.toLowerCase();
      if (lower === 'all') return `${pre}<span class="mention all" title="Broadcast to all members">@${name}</span>`;
      const m = memberByLower(lower);
      if (m) {
        const mc = memberColor(m.name);
        return `${pre}<button type="button" class="mention mention-pill" style="--mc:${esc(mc)}" data-mention-filter="${esc(m.name)}" title="Filter by ${esc(m.name)} (${esc(statusLabel(m.status))})">@${name}</button>`;
      }
      const group = state.memberLowerGroups.get(lower);
      if (group?.length) {
        const mc = memberColor(group[0].name);
        const tip = group.map((mem) => mem.name).join(', ');
        return `${pre}<button type="button" class="mention mention-pill" style="--mc:${esc(mc)}" data-mention-filter="${esc(group[0].name)}" title="${esc(tip)}">@${name}</button>`;
      }
      return all;
    });
  }

  // Render #<digits> sequence references in post bodies as clickable citation
  // pills that jump to and highlight message #<seq> in the Board tab. Runs on
  // already-escaped HTML; excludes "&#39;" entities and URL/word fragments.
  const CITATION_RE = /(^|[^\p{L}\p{N}_&#/-])#([1-9]\d{0,8})(?![\p{L}\p{N}_-])/gu;
  function highlightCitations(html) {
    return html
      .replace(CITATION_RE, (all, pre, digits) => {
        const seq = Number(digits);
        if (!Number.isInteger(seq) || seq <= 0) return all;
        const target = state.msgBySeq.get(seq);
        const tip = target ? `Go to #${seq} (${target.agent})` : `Go to #${seq}`;
        return `${pre}<button type="button" class="ref seq-ref" data-seq-ref="${seq}" data-ov-seq="${seq}" data-testid="swarm-seq-ref" title="${esc(tip)}">#${seq}</button>`;
      })
      .replace(/<code>(<button\b[^>]*\bseq-ref\b[^>]*>#[0-9]+<\/button>)<\/code>/g, '<code class="seq-ref-only">$1</code>');
  }

  function highlightStatusTags(html) {
    return html
      .replace(/(^|[\s(>])\[done\](?=$|[\s.,;:!?<)])/gi, '$1<span class="msg-tag msg-tag-done">✓ Done</span>')
      .replace(/(^|[\s(>])\[stall\](?=$|[\s.,;:!?<)])/gi, '$1<span class="msg-tag msg-tag-stall">Stall</span>');
  }

  function applySearchHighlight(html, query) {
    const q = String(query || '').trim();
    if (!q) return html;
    const escaped = q.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
    const re = new RegExp(`(${escaped})`, 'gi');
    // Only highlight text outside HTML tags so markup is never corrupted.
    return html.replace(/(<[^>]+>)|([^<]+)/g, (m, tag, text) =>
      tag ? tag : text.replace(re, '<mark class="search-hl">$1</mark>'));
  }

  // Zero-dependency escape-first Markdown renderer:
  // fenced code blocks (with language header + copy button), inline code,
  // bold, italic, links (https/http only), ul/ol lists, blockquotes, tables,
  // @mentions, #seq citations, [done]/[stall] badges, and search highlighting.
  function md(src, searchQuery = '') {
    const lines = String(src || '').replace(/\r\n?/g, '\n').split('\n');
    let out = '';
    let i = 0;

    const inline = (raw) => {
      const codeSpans = [];
      const quotedSpans = [];
      // Escape HTML first for strict XSS safety, then protect inline code spans.
      let s = esc(raw).replace(/`([^`\n]+)`/g, (_, c) => {
        const idx = codeSpans.push(`<code>${c}</code>`) - 1;
        return `\u0000CODE${idx}\u0000`;
      });
      // Safe [text](https://...) links only (reject javascript:, data:, etc.).
      s = s.replace(/\[([^\]]+)\]\((https?:\/\/[^\s)]+)\)/g, (_, label, url) =>
        `<a href="${url}" target="_blank" rel="noopener noreferrer">${label}</a>`);
      s = s.replace(/\*\*([^*\n]+)\*\*/g, '<strong>$1</strong>');
      s = s.replace(/(^|[^\w*])\*([^*\n]+)\*(?=[^\w*]|$)/g, '$1<em>$2</em>');
      // Protect single/double-quoted literal strings from @mention pillification.
      s = s.replace(/(&#39;[^<\n]*?&#39;|&quot;[^<\n]*?&quot;)/g, (q) => {
        const idx = quotedSpans.push(q) - 1;
        return `\u0000QUOTE${idx}\u0000`;
      });
      s = highlightMentions(s);
      s = s.replace(/\u0000QUOTE(\d+)\u0000/g, (_, idx) => quotedSpans[Number(idx)] || '');
      s = highlightCitations(s);
      s = s.replace(/\u0000CODE(\d+)\u0000/g, (_, idx) => codeSpans[Number(idx)] || '');
      return searchQuery ? applySearchHighlight(s, searchQuery) : s;
    };

    const renderCodeBlock = (lang, codeLines) => {
      const cleanLang = String(lang || '').trim().replace(/[^\w.+#-]/g, '').slice(0, 24);
      const body = esc(codeLines.join('\n'));
      return `<div class="md-code-block">` +
        `<div class="md-code-head"><span class="md-code-lang">${esc(cleanLang || 'code')}</span>` +
        `<button type="button" class="md-code-copy" data-copy-code title="Copy code">Copy</button></div>` +
        `<pre><code>${body}</code></pre></div>`;
    };

    const splitTableRow = (line) => {
      let s = line.trim();
      if (s.startsWith('|')) s = s.slice(1);
      if (s.endsWith('|')) s = s.slice(0, -1);
      return s.split('|').map((c) => c.trim());
    };
    const isTableSep = (line) => /^\s*\|?\s*:?-{3,}:?\s*(\|\s*:?-{3,}:?\s*)+\|?\s*$/.test(line);

    while (i < lines.length) {
      const line = lines[i];
      const trimmed = line.trim();

      // Fenced code block
      const fence = trimmed.match(/^```(.*)$/);
      if (fence) {
        const lang = fence[1];
        const codeLines = [];
        i++;
        while (i < lines.length && !lines[i].trim().startsWith('```')) {
          codeLines.push(lines[i]);
          i++;
        }
        if (i < lines.length) i++;
        out += renderCodeBlock(lang, codeLines);
        continue;
      }

      // Blank line
      if (!trimmed) {
        i++;
        continue;
      }

      // Markdown table
      if (line.includes('|') && i + 1 < lines.length && isTableSep(lines[i + 1])) {
        const headers = splitTableRow(line);
        i += 2;
        let tbl = '<div class="md-table-wrap"><table class="md-table"><thead><tr>';
        for (const h of headers) tbl += `<th>${inline(h)}</th>`;
        tbl += '</tr></thead><tbody>';
        while (i < lines.length && lines[i].includes('|') && lines[i].trim()) {
          const cells = splitTableRow(lines[i]);
          tbl += '<tr>';
          for (let c = 0; c < headers.length; c++) tbl += `<td>${inline(cells[c] || '')}</td>`;
          tbl += '</tr>';
          i++;
        }
        tbl += '</tbody></table></div>';
        out += tbl;
        continue;
      }

      // Blockquote
      if (/^\s*>\s?/.test(line)) {
        const qLines = [];
        while (i < lines.length && /^\s*>\s?/.test(lines[i])) {
          qLines.push(lines[i].replace(/^\s*>\s?/, ''));
          i++;
        }
        out += `<blockquote>${qLines.map((ql) => (ql.trim() ? `<p>${inline(ql)}</p>` : '')).join('')}</blockquote>`;
        continue;
      }

      // Heading
      const h = line.match(/^(#{1,4})\s+(.*)$/);
      if (h) {
        out += `<h${h[1].length}>${inline(h[2])}</h${h[1].length}>`;
        i++;
        continue;
      }

      // Unordered list
      if (/^\s*[-*]\s+/.test(line)) {
        out += '<ul>';
        while (i < lines.length && /^\s*[-*]\s+/.test(lines[i])) {
          out += `<li>${inline(lines[i].replace(/^\s*[-*]\s+/, ''))}</li>`;
          i++;
        }
        out += '</ul>';
        continue;
      }

      // Ordered list
      if (/^\s*\d+\.\s+/.test(line)) {
        out += '<ol>';
        while (i < lines.length && /^\s*\d+\.\s+/.test(lines[i])) {
          out += `<li>${inline(lines[i].replace(/^\s*\d+\.\s+/, ''))}</li>`;
          i++;
        }
        out += '</ol>';
        continue;
      }

      // Paragraph (join consecutive plain lines until blank or block start)
      const pLines = [];
      while (
        i < lines.length &&
        lines[i].trim() &&
        !lines[i].trim().startsWith('```') &&
        !/^(#{1,4})\s+/.test(lines[i]) &&
        !/^\s*[-*]\s+/.test(lines[i]) &&
        !/^\s*\d+\.\s+/.test(lines[i]) &&
        !/^\s*>\s?/.test(lines[i]) &&
        !(lines[i].includes('|') && i + 1 < lines.length && isTableSep(lines[i + 1]))
      ) {
        pLines.push(lines[i]);
        i++;
      }
      if (pLines.length) out += `<p>${pLines.map((pl) => inline(pl)).join('<br>')}</p>`;
    }

    return out;
  }

  const canOpenConversation = () => !!window.sidecar?.ui?.toggleConversation;
  window.addEventListener('bridgeswarm:toast', (ev) => {
    const msg = ev?.detail?.message;
    if (msg) toast(String(msg));
  });
  function openConversation(convId) {
    if (!convId) return;
    // A member on another machine's LS has no conversation here: every open
    // path (rows, graph, Overview actions, alerts) says where it runs instead.
    const remote = members().find((m) => m.conversation_id === convId && m.local === false);
    if (remote) {
      toast(`${remote.name} runs on ${remote.owner?.label || 'another machine'}; open it there.`);
      return;
    }
    if (window.sidecar?.ui?.toggleConversation)
      window.sidecar.ui.toggleConversation(convId);
  }

  // Who a post calls on: explicit roster mentions, plus (optionally) everyone
  // but the poster and role workers for @all.
  function targetsOf(m, expandAll, roster = members()) {
    if (isRoleWorker(m.agent, roster)) return { direct: new Set(), viaAll: new Set() };
    const direct = new Set([...(m.mentions || []), ...(m.via_channel || [])].filter((n) => n !== m.agent && !isRoleWorker(n, roster)));
    const viaAll = new Set();
    if (m.all && expandAll) {
      for (const mem of roster)
        if (mem.name !== m.agent && !direct.has(mem.name) && !isRoleWorker(mem, roster)) viaAll.add(mem.name);
    }
    return { direct, viaAll };
  }

  // ---------- data loading ----------
  // Closed or pre-warmed sidecar iframes are hidden with 0x0 bounds while
  // document.hidden stays false unless the browser tab itself is hidden.
  const isHidden = () =>
    document.hidden || window.innerWidth === 0 || window.innerHeight === 0;
  let wasHidden = isHidden();
  let pollTimer = 0;
  let pollInFlight = false;

  // Forget everything about the shown swarm (the swarm or "you" changed).
  function resetSwarm(id) {
    state.swarm = id;
    state.etag = '';
    state.snap = null;
    state.seenSeqs.clear();
    state.hiddenAgents.clear();
    state.channel = '';
    state.expanded.clear();
    state.firstLoad = true;
    state.stick = true;
    state.autoPlayedSwarm = null;
    state.selectedMember = null;
    state.hoveredMember = null;
    state.flowCompletedExpanded = false;
    ovFlowReset();
    flushHistoryWaiters();
    Object.assign(state, freshCaches());
    $('f-agent').value = '';
    $('f-mention').value = '';
    replayStop();
    closeGifModal();
    frameTeardown();
    frame.failed = null;
    state.tabChosen = urlTabChosen;
  }

  function flushFeedLayout() {
    if (isHidden()) {
      state.clampsDirty = true;
      return;
    }
    if (state.clampsDirty) measureClamps();
    keepPinned();
  }

  function showView(view) {
    if (view === state.view) return;
    state.view = view;
    $('loading').classList.toggle('hidden', view !== 'loading');
    $('board').classList.toggle('hidden', view !== 'board');
    $('empty').classList.toggle('hidden', view !== 'empty');
    // The Overview graph lays out against its rendered width, so redo it once visible.
    if (view === 'board' && state.snap && state.tab === 'members') renderMembers();
    if (view === 'board' && state.snap && state.tab === 'tasks') renderTasks();
    if (view === 'board' && state.snap && state.tab === 'overview') renderOverview();
    if (view !== 'board') frameTeardown();
    syncWatchdog();
    if (view === 'board' && state.snap && state.tab === 'feed') {
      flushFeedLayout();
      updateJump();
    }
  }

  function showEmpty(conv) {
    $('empty-body').innerHTML = conv ?
        'Swarms started in this conversation appear here automatically, with their board, ' +
            'members and @mention graph. Start one with <code>/swarm</code>.' :
        'Open this pane from a conversation to see its swarm. Swarms started there ' +
            'appear here automatically; start one with <code>/swarm</code>.';
    showView('empty');
  }

  function setLive(ok) {
    const live = $('live');
    const stale = !ok;
    live.classList.toggle('stale', stale);
    const label = stale ? 'Reconnecting' : 'Live';
    if ($('live-label').textContent !== label) $('live-label').textContent = label;
    live.title = stale ? 'Lost contact with the swarm sidecar; retrying' : 'Updates automatically';
  }

  async function poll() {
    clearTimeout(pollTimer);
    pollTimer = 0;
    if (isHidden() && (!state.swarm || isRemoteHost())) {
      wasHidden = true;
      return;
    }
    if (pollInFlight) return;
    pollInFlight = true;
    const pollMs = isRemoteHost() ? REMOTE_POLL_MS : POLL_MS;
    let delay = pollMs;
    try {
      const conv = currentConv();
      if (conv !== state.conv) {
        state.conv = conv;
        resetSwarm(null);
      }
      const q = new URLSearchParams({ etag: state.etag, omitRaw: '1' });
      if (conv) q.set('conversationId', conv);
      const hasLoaded = state.snap && state.swarm && state.snap.id === state.swarm && Array.isArray(state.snap.messages);
      if (!hasLoaded) {
        q.set('tail', String(FEED_PAGE_SIZE));
      } else {
        if (state.messagesOffset > 0) {
          q.set('tail', String(Math.max(FEED_PAGE_SIZE, state.snap.messages.length)));
          if (state.viewKey) q.set('viewKey', state.viewKey);
        }
        q.set('since', String(state.snap.head || 0));
        q.set('known', String(state.messagesOffset + state.snap.messages.length));
        if (state.rosterKey) q.set('rosterKey', state.rosterKey);
      }
      const r = await getJson(`/api/swarm?${q}`, { backgroundPoll: true });
      state.lastOk = Date.now();
      if (!r.swarm) {
        if (!isHidden()) wasHidden = false;
        if (state.swarm) resetSwarm(null);
        state.me = null;
        showEmpty(r.conversationId || conv);
        delay = Math.max(IDLE_POLL_MS, pollMs);
        return;
      }
      if (isHidden()) {
        wasHidden = true;
        if (state.historyWaiters.length) settleParkedHistory(false);
        return;
      }
      const woke = wasHidden;
      wasHidden = false;
      if (r.swarm !== state.swarm) resetSwarm(r.swarm);
      state.me = r.member || null;
      if (!r.unchanged) {
        state.etag = r.etag;
        ingest(r);
      } else {
        settleParkedHistory(true);
        if (woke && state.snap && state.tab === 'members') {
          renderMembers();
        } else if (woke && state.snap && rawOn() && state.tab === 'raw') {
          renderRaw();
        }
      }
      if (woke && state.snap) {
        if (feedShown()) {
          measureClamps();
          keepPinned();
        } else {
          state.clampsDirty = true;
        }
      }
      showView('board');
    } catch (e) {
      console.warn(e);
      settleParkedHistory(false);
    } finally {
      pollInFlight = false;
      if (isHidden()) {
        wasHidden = true;
        if (state.swarm && !isRemoteHost()) pollTimer = setTimeout(poll, HIDDEN_POLL_MS);
      } else {
        setLive(Date.now() - state.lastOk <= pollMs * 4);
        pollTimer = setTimeout(poll, delay);
      }
    }
  }

  function rebuildMemberIndex(memList) {
    state.memberByName.clear();
    state.memberByLower.clear();
    state.memberLowerGroups.clear();
    for (const m of memList) {
      state.memberByName.set(m.name, m);
      const lower = m.name.toLowerCase();
      state.memberByLower.set(lower, m);
      const match = m.name.match(/^(.+)-\d+$/);
      if (match) {
        const lPrefix = match[1].toLowerCase();
        if (!state.memberLowerGroups.has(lPrefix)) state.memberLowerGroups.set(lPrefix, []);
        state.memberLowerGroups.get(lPrefix).push(m);
      }
    }
  }

  function indexOneMessage(m) {
    state.msgBySeq.set(m.seq, m);
    if (m.agent) state.posters.add(m.agent);
    const ch = chanOf(m);
    state.channelCounts.set(ch, (state.channelCounts.get(ch) || 0) + 1);
  }

  function updateMsgIndexMeta(msgs) {
    state.msgIndexMeta = {
      count: msgs.length,
      firstSeq: msgs.length ? msgs[0].seq : 0,
      firstText: msgs.length ? msgs[0].text : '',
      lastSeq: msgs.length ? msgs[msgs.length - 1].seq : 0,
      lastText: msgs.length ? msgs[msgs.length - 1].text : '',
    };
  }

  function syncMessageIndex(msgs, forceRebuild = false) {
    const meta = state.msgIndexMeta;
    const canAppend = !forceRebuild && msgs.length >= meta.count && (
      meta.count === 0 || (
        msgs[0]?.seq === meta.firstSeq &&
        msgs[0]?.text === meta.firstText &&
        msgs[meta.count - 1]?.seq === meta.lastSeq &&
        msgs[meta.count - 1]?.text === meta.lastText
      )
    );
    let start = meta.count;
    if (!canAppend) {
      state.msgBySeq.clear();
      state.posters.clear();
      state.channelCounts.clear();
      state.msgRewriteRev++;
      start = 0;
    }
    for (let i = start; i < msgs.length; i++) indexOneMessage(msgs[i]);
    updateMsgIndexMeta(msgs);
  }

  // Normalizes a history-load request and coalesces two overlapping requests into one.
  function mergeHistoryReq(cur, next) {
    const a = cur || {};
    const b = next || {};
    return {
      full: Boolean(a.full || b.full),
      limit: Math.max(a.limit || 0, b.limit || 0),
      growLimit: Math.max(a.growLimit || 0, b.growLimit || 0),
      fromSeq: a.fromSeq && b.fromSeq ? Math.min(a.fromSeq, b.fromSeq) : (a.fromSeq || b.fromSeq || 0),
      anchorScroll: Boolean(a.anchorScroll || b.anchorScroll),
      userAction: Boolean(a.userAction || b.userAction),
      staleRetried: Boolean(a.staleRetried || b.staleRetried),
    };
  }

  function flushHistoryWaiters() {
    if (!state.historyWaiters.length) return;
    for (const resolve of state.historyWaiters.splice(0)) resolve();
  }

  function failHistoryRequest(req) {
    state.historyError = true;
    if (req?.userAction) toast('Could not load earlier posts');
    if (req?.full || (req?.fromSeq && state.pendingJumpSeq >= req.fromSeq)) {
      state.pendingJumpSeq = 0;
    }
    if (req?.full) state.pendingReplay = null;
  }

  function settleParkedHistory(refreshed) {
    if (state.historyInFlight || !state.historyQueued) return;
    const queued = state.historyQueued;
    state.historyQueued = null;
    if (state.messagesOffset <= 0) {
      flushHistoryWaiters();
      return;
    }
    if (refreshed) {
      void requestEarlierMessages(queued);
      if (!state.historyInFlight && !state.historyQueued) flushHistoryWaiters();
      return;
    }
    failHistoryRequest(queued);
    if (state.snap) renderFeed(new Set(), { keepLimit: true });
    flushHistoryWaiters();
  }

  // True if a `/api/swarm/messages` response still joins contiguously onto `snap.messages[0]`.
  function isAnchoredSlice(r, anchor) {
    return !r?.stale &&
        state.rosterKey === anchor.rosterKey &&
        state.messagesOffset === anchor.before &&
        state.snap?.messages?.[0]?.seq === anchor.beforeSeq &&
        Array.isArray(r?.messages) &&
        Number.isInteger(r.offset) && r.offset >= 0 && r.offset < anchor.before &&
        r.messages.length === anchor.before - r.offset;
  }

  // Schedules at most one retry after a stale or shifted anchor; fails closed once exhausted.
  function scheduleStaleRetry(r, anchor, tracker) {
    if (state.messagesOffset <= 0) return { followUp: null, waitForPoll: false };
    const combined = mergeHistoryReq(state.historyQueued, tracker);
    if (!tracker.staleRetried) {
      const retry = { ...combined, staleRetried: true };
      const clientShifted = state.rosterKey !== anchor.rosterKey ||
          state.messagesOffset !== anchor.before || state.snap?.messages?.[0]?.seq !== anchor.beforeSeq;
      if (clientShifted) {
        state.historyQueued = null;
        return { followUp: retry, waitForPoll: false };
      }
      if (r?.stale) {
        if (!isHidden()) {
          state.historyQueued = retry;
          void poll();
          return { followUp: null, waitForPoll: true };
        }
        if (!state.historyWaiters.length) {
          state.historyQueued = retry;
          return { followUp: null, waitForPoll: true };
        }
      }
    }
    state.historyQueued = null;
    failHistoryRequest(combined);
    return { followUp: null, waitForPoll: false };
  }

  const clearTailSummary = () => Object.assign(state, {
    messagesOffset: 0, viewKey: '', nonControlCount: 0, firstPostTs: null,
    pinnedMessages: null, extraPosters: [], serverChannelCounts: null,
  });

  // Prepends a validated `[offset, messagesOffset)` slice into `state` and re-renders.
  function applyEarlierSlice(prepended, offset, { anchorScroll = false, growLimit = 0 } = {}) {
    const prevBottom = anchorScroll && feedShown()
      ? document.documentElement.scrollHeight - window.scrollY : null;
    if (!filtersActive() && growLimit > state.feedLimit) state.feedLimit = growLimit;
    for (const m of prepended) {
      indexOneMessage(m);
      state.seenSeqs.add(m.seq);
    }
    const merged = prepended.concat(state.snap.messages);
    updateMsgIndexMeta(merged);
    if (offset === 0) {
      clearTailSummary();
    } else {
      state.messagesOffset = offset;
      if (state.pinnedMessages) {
        const nextPins = state.pinnedMessages.filter((m) => !state.msgBySeq.has(m.seq));
        state.pinnedMessages = nextPins.length ? nextPins : null;
      }
    }
    state.snap = { ...state.snap, messages: merged, messagesOffset: offset, pinnedMessages: state.pinnedMessages };
    renderFilters();
    renderChannels();
    renderFeed(new Set(), { forceFull: true, keepLimit: true });
    if (prevBottom !== null) {
      window.scrollTo({ top: Math.max(0, document.documentElement.scrollHeight - prevBottom) });
      updateJump();
    }
    if (state.tab === 'overview') renderOverview();
    if (state.tab === 'tasks') renderTasks();
    if (state.tab === 'members') renderMembers();
  }

  // Completes any `#seq` jump or Graph replay action waiting on newly loaded history.
  function runPendingHistoryActions() {
    const jumpSeq = state.pendingJumpSeq;
    if (jumpSeq && (state.msgBySeq.has(jumpSeq) || state.messagesOffset === 0)) {
      state.pendingJumpSeq = 0;
      if (state.msgBySeq.has(jumpSeq)) goToPost(jumpSeq);
      else toast(`Post #${jumpSeq} was not found`);
    }
    if (state.messagesOffset === 0 && state.pendingReplay) {
      const pending = state.pendingReplay;
      state.pendingReplay = null;
      if (state.tab === 'team') {
        if (pending.play) replayToggle();
        else if (Number.isInteger(pending.idx)) replaySeek(pending.idx);
      }
    }
  }

  // Fetches omitted older messages from `/api/swarm/messages` on demand, single-flight
  // with coalesced follow-ups and a one-shot retry if the join anchor shifts mid-flight.
  function requestEarlierMessages(opts = {}) {
    const s = state.snap;
    if (!s || state.messagesOffset <= 0 || !state.rosterKey || !s.messages?.length) {
      return Promise.resolve(false);
    }
    const req = mergeHistoryReq(null, opts);
    const inf = state.historyInFlight;
    if (inf) {
      const covered = inf.full ||
          (!req.full && !req.fromSeq && !inf.fromSeq && inf.limit >= req.limit) ||
          (!req.full && req.fromSeq > 0 && inf.fromSeq > 0 && inf.fromSeq <= req.fromSeq);
      if (!covered) state.historyQueued = mergeHistoryReq(state.historyQueued, req);
      else Object.assign(inf, {
        growLimit: Math.max(inf.growLimit || 0, req.growLimit || 0),
        anchorScroll: inf.anchorScroll || req.anchorScroll,
        userAction: inf.userAction || req.userAction,
      });
      return inf.promise;
    }
    if (state.historyQueued) {
      state.historyQueued = mergeHistoryReq(state.historyQueued, req);
      return Promise.resolve(false);
    }
    const anchor = {
      swarm: state.swarm, rosterKey: state.rosterKey,
      before: state.messagesOffset, beforeSeq: s.messages[0].seq,
    };
    const q = new URLSearchParams({
      before: String(anchor.before), beforeSeq: String(anchor.beforeSeq), rosterKey: anchor.rosterKey,
    });
    if (state.conv) q.set('conversationId', state.conv);
    if (!req.full && req.fromSeq > 0) q.set('fromSeq', String(req.fromSeq));
    if (!req.full && req.limit > 0) q.set('limit', String(req.limit));

    const tracker = { ...req, promise: null };
    state.historyInFlight = tracker;
    state.historyError = false;
    let followUp = null;
    let waitForPoll = false;
    tracker.promise = (async () => {
      try {
        const r = await getJson(`/api/swarm/messages?${q}`);
        if (state.swarm !== anchor.swarm || !state.snap) return false;
        if (r?.notFound) {
          if (req.fromSeq && state.pendingJumpSeq === req.fromSeq) {
            state.pendingJumpSeq = 0;
            toast(`Post #${req.fromSeq} was not found`);
          }
          return false;
        }
        if (!isAnchoredSlice(r, anchor)) {
          ({ followUp, waitForPoll } = scheduleStaleRetry(r, anchor, tracker));
          return false;
        }
        state.historyError = false;
        state.historyInFlight = null;
        applyEarlierSlice(r.messages, r.offset, tracker);
        runPendingHistoryActions();
        return true;
      } catch (e) {
        console.warn(e);
        if (state.swarm === anchor.swarm) failHistoryRequest(tracker);
        return false;
      } finally {
        const wasActive = state.historyInFlight === tracker;
        if (wasActive) state.historyInFlight = null;
        if (state.swarm === anchor.swarm) {
          if (!followUp && !waitForPoll && state.historyQueued && state.messagesOffset > 0) {
            followUp = state.historyQueued;
            state.historyQueued = null;
          } else if (state.messagesOffset === 0) {
            state.historyQueued = null;
          }
          if (followUp) void requestEarlierMessages(followUp);
          if ((wasActive || state.historyInFlight) && state.snap) {
            renderFeed(new Set(), { keepLimit: true });
          }
          if (!waitForPoll && !state.historyInFlight && !state.historyQueued) flushHistoryWaiters();
        }
      }
    })();
    return tracker.promise;
  }

  const ensureFullHistory = (opts = {}) => requestEarlierMessages({ ...opts, full: true });

  async function awaitFullHistory(opts = {}) {
    const reqSwarm = state.swarm;
    void ensureFullHistory(opts);
    while (state.swarm === reqSwarm && state.messagesOffset > 0 &&
           (state.historyInFlight || state.historyQueued)) {
      await new Promise((resolve) => state.historyWaiters.push(resolve));
    }
    return state.swarm === reqSwarm && Boolean(state.snap) && state.messagesOffset === 0;
  }

  function ingest(rawSnap) {
    const hasInlineRaw = Boolean(rawSnap.raw && typeof rawSnap.raw === 'object');
    if (hasInlineRaw) {
      state.loadedRaw = null;
      state.loadedRawKey = '';
    }
    const isDelta = rawSnap.delta === true && state.snap && Array.isArray(state.snap.messages);
    const incomingMsgs = Array.isArray(rawSnap.messages) ? rawSnap.messages : [];
    const prevHead = state.snap?.head || 0;
    const prevOffset = state.messagesOffset;
    const prevFirstSeq = state.snap?.messages?.[0]?.seq || 0;
    const snap = { ...rawSnap };
    if (isDelta) {
      snap.messages = incomingMsgs.length ? state.snap.messages.concat(incomingMsgs) : state.snap.messages;
      if (state.messagesOffset > 0) {
        state.viewKey = typeof rawSnap.viewKey === 'string' ? rawSnap.viewKey : '';
        for (const m of incomingMsgs) {
          if (!isControl(m) && state.nonControlCount > 0) state.nonControlCount++;
          if (state.serverChannelCounts) {
            const ch = chanOf(m);
            state.serverChannelCounts[ch] = (state.serverChannelCounts[ch] || 0) + 1;
          }
        }
      }
    } else if (Number.isInteger(rawSnap.messagesOffset) && rawSnap.messagesOffset > 0) {
      state.messagesOffset = rawSnap.messagesOffset;
      state.viewKey = typeof rawSnap.viewKey === 'string' ? rawSnap.viewKey : '';
      state.nonControlCount = Number(rawSnap.nonControlCount) || 0;
      state.firstPostTs = Number.isFinite(rawSnap.firstPostTs) ? rawSnap.firstPostTs : null;
      state.pinnedMessages = Array.isArray(rawSnap.pinnedMessages) ? rawSnap.pinnedMessages : null;
      state.extraPosters = Array.isArray(rawSnap.extraPosters) ? rawSnap.extraPosters : [];
      state.serverChannelCounts = rawSnap.channelCounts && typeof rawSnap.channelCounts === 'object'
        ? { ...rawSnap.channelCounts } : null;
    } else {
      clearTailSummary();
    }
    if (!hasInlineRaw && state.loadedRaw) snap.raw = state.loadedRaw;
    const prevRosterKey = state.rosterKey;
    if (typeof rawSnap.rosterKey === 'string') state.rosterKey = rawSnap.rosterKey;
    const rosterChanged = !isDelta && Boolean(prevRosterKey) && prevRosterKey !== state.rosterKey;
    state.serverFirstUnreadSeq = state.me ? (Number(rawSnap.firstUnreadSeq) || 0) : 0;
    if (!isDelta && (!state.snap || rosterChanged || state.messagesOffset !== prevOffset)) {
      state.historyError = false;
    }
    snap.messagesOffset = state.messagesOffset;
    snap.pinnedMessages = state.pinnedMessages;
    if (!isDelta && state.snap && (snap.head || 0) < prevHead) {
      for (const seq of state.seenSeqs) {
        if (seq > (snap.head || 0)) state.seenSeqs.delete(seq);
      }
    }

    const scanForNew = isDelta ? incomingMsgs : snap.messages;
    const omitOlderFlash = !isDelta && prevOffset > 0 && prevFirstSeq > 0;
    const newMsgs = [];
    const newSeqs = [];
    for (const m of scanForNew) {
      if (!state.seenSeqs.has(m.seq)) {
        state.seenSeqs.add(m.seq);
        if (omitOlderFlash && m.seq < prevFirstSeq) continue;
        newSeqs.push(m.seq);
        newMsgs.push(m);
      }
    }
    state.snap = snap;
    rebuildMemberIndex(snap.members || []);
    syncMessageIndex(snap.messages || [], rosterChanged);
    if (isDelta && state.messagesOffset > 0 && Array.isArray(rawSnap.pinnedMessages)) {
      const nextPins = rawSnap.pinnedMessages.filter((m) => !state.msgBySeq.has(m.seq));
      state.pinnedMessages = nextPins.length ? nextPins : null;
      snap.pinnedMessages = state.pinnedMessages;
    }
    // Seqs this conversation's member does not see (channels only).
    state.unseen = Array.isArray(snap.unseen) ? new Set(snap.unseen) : null;
    const newSet = state.firstLoad ? new Set() : new Set(newSeqs);
    state.newEdgeKeys = new Set();
    if (!state.firstLoad && newMsgs.length) {
      for (const m of newMsgs) {
        const { direct, viaAll } = targetsOf(m, true);
        for (const t of [...direct, ...viaAll])
          state.newEdgeKeys.add(`${m.agent}>${t}`);
      }
    }
    ov.model = overviewOn() && snap.view?.json ? sanitizeView(snap.view.json, snap) : null;
    renderMeta();
    autoSelectTab();
    renderAgents();
    renderFilters();
    renderChannels();
    renderFeed(newSet);
    syncFeedAvatars();
    if (state.tab === 'overview') renderOverview();
    else renderOverviewChrome();
    if (state.tab === 'tasks') renderTasks();
    if (state.tab === 'members') renderMembers();
    if (rawOn() && state.tab === 'raw') renderRaw();
    settleParkedHistory(true);
    if (newSet.size) {
      const live = $('live');
      live.classList.add('flash');
      setTimeout(() => live.classList.remove('flash'), 600);
    }
    state.firstLoad = false;
  }

  // ---------- rendering ----------
  // hive.js draws the Overview (plan, running, blocked, planned, the team).
  {
    window.SwarmHive.hooks = {
      members: () => selectTab('members', false, true),
      member: (name) => {
        const target = name === 'coordinator' ? (window.SwarmHive?.leadName || 'coordinator') : name;
        const m = (state.snap?.members || []).find((x) => x.name === target);
        if (m?.conversation_id && canOpenConversation()) {
          openConversation(m.conversation_id);
        } else if (m) {
          $('f-agent').value = m.name;
          $('f-agent').classList.add('set');
          selectTab('feed', false, true);
          renderFeed();
        }
      },
    };
  }

  function renderMeta() {
    const s = state.snap;
    // Role workers (narrator, monitor, ...) are observers, not part of the
    // task-worker team: they are left out of the counts (and the graph).
    const team = s.members.filter((m) => !isRoleWorker(m));
    const visibleTeam = team.filter((m) => !m.killed);
    $('swarm-title').textContent = s.title || 'Untitled swarm';
    $('swarm-title').title = `${s.title || 'Untitled swarm'}\nswarm ${s.id}\n${s.dir || ''}`;
    if ($('swarm-meta').innerHTML !== '') $('swarm-meta').innerHTML = '';
    $('tab-count-feed').textContent = s.head ? String(s.head) : '';
    $('tab-count-members').textContent = visibleTeam.length ? String(visibleTeam.length) : '';
    const tasksSummary = computeTasksData(s);
    const tcEl = $('tab-count-tasks');
    if (tcEl) {
      tcEl.textContent = tasksSummary.total > 0 ? `${tasksSummary.done}/${tasksSummary.total}` : '';
    }
  }

  function renderAgents() {
    const list = members();
    const sig = `${state.me || ''}|${list.map((m) => `${m.name}:${roleOf(m)}:${m.model || ''}:${m.status}:${m.posts}:${m.killed}:${state.hiddenAgents.has(m.name)}`).join(',')}`;
    if (sig === state.agentsSig) return;
    state.agentsSig = sig;
    $('agents').innerHTML = list.map((m) => {
      const hidden = state.hiddenAgents.has(m.name);
      const role = roleOf(m);
      const mc = memberColor(m.name);
      const tip = `${m.name}${m.name === state.me ? ' (you)' : ''} · ${role}${m.model ? ' · ' + m.model : ''} · ${statusLabel(m.status)} · ${plural(m.posts, 'post')}` +
          `\n${hidden ? 'Hidden from the board; click to show' : 'Click to hide from the board'}`;
      return `<button type="button" class="chip ${hidden ? 'dim' : ''} ${m.killed ? 'killed' : ''}" style="--mc:${esc(mc)}" data-agent="${esc(m.name)}" data-testid="swarm-member-chip" ` +
          `aria-pressed="${hidden ? 'false' : 'true'}" title="${esc(tip)}">` +
          `<span class="chip-dot" aria-hidden="true"></span>` +
          `<span class="chip-name">${esc(m.name)}</span>` +
          `<span class="chip-count">${m.posts}</span></button>`;
    }).join('');
  }

  // Custom refined popover dropdowns for From / To / Channel filters.
  const cselectOptions = new Map(); // id -> [{value, label, color}]

  function syncCustomSelect(id) {
    const wrap = document.querySelector(`.cselect[data-cselect="${CSS.escape(id)}"]`);
    const input = $(id);
    if (!wrap || !input) return;
    const val = input.value || '';
    const prefix = wrap.dataset.prefix || '';
    const opts = cselectOptions.get(id) || [];
    const cur = opts.find((o) => o.value === val) || opts[0];
    const btn = wrap.querySelector('.cselect-btn');
    const lbl = wrap.querySelector('.cselect-label');
    if (btn) btn.classList.toggle('set', !!val);
    if (lbl) {
      const dot = cur?.color ? `<span class="cselect-dot" style="--mc:${esc(cur.color)}"></span>` : '';
      const display = val ? (cur?.label || val) : (id === 'f-channel' ? 'All' : 'Anyone');
      lbl.innerHTML = `<span class="cselect-prefix">${esc(prefix)}:</span>${dot}<span class="cselect-val">${esc(display)}</span>`;
    }
    const menu = wrap.querySelector('.cselect-menu');
    if (menu) {
      menu.innerHTML = opts.map((o) => {
        const sel = o.value === val;
        const dot = o.color
          ? `<span class="cselect-dot" style="--mc:${esc(o.color)}"></span>`
          : '<span class="cselect-dot neutral"></span>';
        return `<button type="button" role="option" class="cselect-opt${sel ? ' selected' : ''}" data-cselect-id="${esc(id)}" data-value="${esc(o.value)}" aria-selected="${sel}">` +
          `${dot}<span class="cselect-opt-label">${esc(o.label)}</span>` +
          `${sel ? '<span class="cselect-check" aria-hidden="true">✓</span>' : ''}` +
          `</button>`;
      }).join('');
    }
  }

  function closeAllCustomSelects(exceptWrap = null) {
    document.querySelectorAll('.cselect.open').forEach((w) => {
      if (w === exceptWrap) return;
      w.classList.remove('open');
      w.querySelector('.cselect-btn')?.setAttribute('aria-expanded', 'false');
      w.querySelector('.cselect-menu')?.classList.add('hidden');
    });
  }

  function renderFilters() {
    const names = members().map((m) => m.name);
    const posters = [...new Set([...names, ...state.posters, ...state.extraPosters])];
    const sig = `${posters.join('\0')}\x1e${names.join('\0')}`;
    if (sig === state.filtersSig) return;
    state.filtersSig = sig;

    const setOpts = (id, opts) => {
      cselectOptions.set(id, opts);
      const input = $(id);
      if (input && input.value && !opts.some((o) => o.value === input.value)) {
        input.value = '';
      }
      syncCustomSelect(id);
    };

    setOpts('f-agent', [
      { value: '', label: 'Anyone', color: '' },
      ...posters.map((n) => ({ value: n, label: n, color: memberColor(n) })),
    ]);
    setOpts('f-mention', [
      { value: '', label: 'Anyone', color: '' },
      { value: '@all', label: '@all', color: '' },
      { value: '@none', label: 'No one', color: '' },
      ...names.map((n) => ({ value: n, label: `@${n}`, color: memberColor(n) })),
    ]);
  }

  // ---------- channels ----------
  // A message's channel: '' / absent is main. Control messages (create,
  // archive, subscribe, unsubscribe) carry `control` and are shown as compact
  // system lines. Channel data is present only once a swarm has created a
  // channel, so a one-channel swarm renders exactly as before.
  const chanOf = (m) => (typeof m?.channel === 'string' && m.channel ? m.channel : 'main');
  const isControl = (m) => !!(m?.control && typeof m.control === 'object');
  const swarmChannels = () => (Array.isArray(state.snap?.channels) ? state.snap.channels : []);
  const hasChannels = () => swarmChannels().length > 0;

  // Whether the feed's "New" divider may count m for me: a post I see, judged
  // by my subscriptions as of that post (the server lists the ones I don't,
  // `unseen`, once the swarm has channels). Control lines never count, as in
  // the board's unread rule.
  function seesNow(m) {
    if (isControl(m)) return false;
    return !(state.unseen && state.unseen.has(m.seq));
  }

  // The channel tab strip (shown only when a non-main channel exists) and the
  // matching select in the filter panel; both set state.channel.
  function renderChannels() {
    const chans = swarmChannels();
    const strip = $('channel-tabs');
    const wrap = $('f-channel-wrap');
    const on = chans.length > 0;
    strip.classList.toggle('hidden', !on);
    wrap.classList.toggle('hidden', !on);
    if (!on) {
      state.channel = '';
      if (strip.innerHTML !== '') strip.innerHTML = '';
      return;
    }
    const names = ['main', ...chans.map((c) => c.name)];
    if (state.channel && !names.includes(state.channel)) state.channel = '';
    const counts = state.channelCounts;
    const serverCounts = state.messagesOffset > 0 ? state.serverChannelCounts : null;
    const tab = (value, label, tip, extra = '') => {
      const sel = state.channel === value;
      return `<button type="button" role="tab" class="channel-tab ${sel ? 'on' : ''} ${extra}" data-channel="${esc(value)}" ` +
          `aria-selected="${sel}" tabindex="${sel ? 0 : -1}" title="${esc(tip)}" data-testid="swarm-channel-tab">${label}</button>`;
    };
    const byName = new Map(chans.map((c) => [c.name, c]));
    const html = tab('', 'All', 'Posts in every channel') + names.map((n) => {
      const c = byName.get(n);
      const count = serverCounts ? (serverCounts[n] || 0) : (counts.get(n) || 0);
      const tip = n === 'main' ? 'main: the whole swarm reads it' :
        `${n}${c?.topic ? ` · ${c.topic}` : ''}${c?.created_by ? `\ncreated by ${c.created_by}` : ''}${c?.archived ? '\narchived' : ''}`;
      return tab(n, `#${esc(n)}${count ? `<span class="chip-count">${count}</span>` : ''}`, tip, c?.archived ? 'archived' : '');
    }).join('');
    if (strip.innerHTML !== html) strip.innerHTML = html;
    const sel = $('f-channel');
    cselectOptions.set('f-channel', [
      { value: '', label: 'All', color: '' },
      ...names.map((n) => ({ value: n, label: `#${n}${byName.get(n)?.archived ? ' (archived)' : ''}`, color: '' })),
    ]);
    sel.value = state.channel;
    syncCustomSelect('f-channel');
  }

  function setChannel(value) {
    state.channel = value || '';
    renderChannels();
    renderFeed();
  }

  // A post's channel chip (non-main posts only).
  function channelChipHtml(m) {
    const ch = chanOf(m);
    if (ch === 'main') return '';
    return `<button type="button" class="msg-channel" data-channel="${esc(ch)}" data-testid="swarm-message-channel" ` +
        `title="Posted in #${esc(ch)}; click to show only #${esc(ch)}">#${esc(ch)}</button>`;
  }

  function filtersActive() {
    return !!($('f-agent').value || $('f-mention').value || $('f-search').value.trim() || state.hiddenAgents.size || state.channel);
  }

  // The filter panel is collapsed by default; a dot on its toggle shows that
  // a filter inside it is narrowing the feed.
  function updateFilterToggle() {
    const activeCount =
      ($('f-agent').value ? 1 : 0) +
      ($('f-mention').value ? 1 : 0) +
      (state.channel ? 1 : 0) +
      state.hiddenAgents.size;
    const anyActive = filtersActive();
    const t = $('f-toggle');
    t.classList.toggle('active', activeCount > 0);
    t.title = activeCount > 0 ? `Filters (${activeCount} active)` : 'Filters';
    const badge = $('f-count');
    if (badge) {
      badge.textContent = activeCount > 0 ? String(activeCount) : '';
      badge.classList.toggle('hidden', activeCount === 0);
    }
    const clearBtn = $('f-clear');
    if (clearBtn) clearBtn.classList.toggle('hidden', !anyActive);
    syncCustomSelect('f-agent');
    syncCustomSelect('f-mention');
    if (hasChannels()) syncCustomSelect('f-channel');
  }
  function setFiltersOpen(open) {
    $('filters').classList.toggle('hidden', !open);
    $('f-toggle').setAttribute('aria-expanded', String(open));
  }

  function visibleMessages() {
    const s = state.snap;
    if (!filtersActive()) return s.messages;
    const from = $('f-agent').value;
    const to = $('f-mention').value;
    const q = $('f-search').value.trim().toLowerCase();
    const ch = state.channel;
    return s.messages.filter((m) => {
      if (ch && chanOf(m) !== ch) return false;
      if (state.hiddenAgents.has(m.agent)) return false;
      if (from && m.agent !== from) return false;
      if (to === '@none' && ((m.mentions || []).length || m.all || (m.channel_mentions || []).length)) return false;
      if (to === '@all' && !m.all) return false;
      if (to && to[0] !== '@' && !(m.all || (m.mentions || []).includes(to) || (m.via_channel || []).includes(to))) return false;
      if (q && !`${m.agent}\n${m.text}`.toLowerCase().includes(q)) return false;
      return true;
    });
  }

  const nearBottom = () => window.innerHeight + window.scrollY >= document.body.scrollHeight - 80;
  const feedShown = () => state.view === 'board' && state.tab === 'feed';
  function scrollToLatest(behavior = 'auto') {
    state.stick = true;
    window.scrollTo({ top: document.documentElement.scrollHeight, behavior });
  }
  // Re-pin to the newest post after the feed's height changes (late layout,
  // the pane going from hidden to visible, fonts or theme arriving), as long
  // as the user hasn't scrolled away from the bottom.
  function keepPinned() {
    if (!isHidden() && feedShown() && state.stick && $('f-autoscroll').checked) scrollToLatest();
  }

  // A channel change (create, archive, subscribe, unsubscribe) as one quiet
  // system line: it never wakes anyone and is not part of the conversation.
  function controlHtml(m) {
    const t = msgMs(m);
    const text = String(m.text || '').replace(/^\[channel\]\s*/, '');
    return `<div class="msg msg-system" data-seq="${m.seq}" data-testid="swarm-control-message" role="note">` +
        `<span class="sys-text" title="${esc(`#${m.seq} · ${m.agent} · ${fmtFull(t)}`)}">${esc(text)}</span>` +
        `<time class="ts" datetime="${esc(isoTime(t))}">${esc(fmtClock(t))}</time></div>`;
  }

  // The row header already names the recipients, so a post's leading
  // "@a @b" is dropped from its preview.
  function stripLeadingMentions(text) {
    const t = String(text || '');
    const rest = t.replace(/^(\s*@[A-Za-z0-9_.-]+[,:]?)+\s*/, '');
    return rest || t;
  }

  const GROUP_WINDOW_MS = 3 * 60 * 1000;

  function canGroupMessages(prev, cur) {
    if (!prev || !cur || isControl(prev) || isControl(cur)) return false;
    if (prev.agent !== cur.agent) return false;
    if ((prev.channel || 'main') !== (cur.channel || 'main')) return false;
    const t0 = msgMs(prev), t1 = msgMs(cur);
    if (!Number.isFinite(t0) || !Number.isFinite(t1)) return false;
    return Math.abs(t1 - t0) <= GROUP_WINDOW_MS;
  }

  function messageHtml(m, { unreadByMe = false, grouped = false, searchQuery = '' } = {}) {
    if (isControl(m)) return controlHtml(m);
    const targets = [...(m.mentions || [])].filter((n) => n !== m.agent);
    const open = state.expanded.has(m.seq);
    const mem = memberOf(m.agent);
    const onRoster = !!mem;
    const role = mem?.role || (m.agent === 'coordinator' ? 'coordinator' : '');
    const isCoord = role === 'coordinator';
    const status = mem?.status || '';
    const t = msgMs(m);
    const tsTitle = esc(`#${m.seq} · ${fmtFull(t)}`);
    const dt = esc(isoTime(t));
    const cls = [
      'msg',
      'chat-msg',
      unreadByMe ? 'unread-by-me' : '',
      isCoord ? 'is-coordinator' : '',
      grouped ? 'msg-grouped' : '',
    ].filter(Boolean).join(' ');
    const avatarCol = grouped
      ? '<div class="chat-av-col" aria-hidden="true"></div>'
      : `<div class="chat-av-col">${renderBeeAvatar(m.agent, status, { showProvider: true })}</div>`;
    const pendant = mem ? renderModelPendant(mem.model, mem.driver) : '';
    // Only show subtle Monitor/Narrator tag; omit redundant "Lead" / "worker" badges.
    const roleTag = (role === 'monitor' || role === 'narrator')
      ? `<span class="chat-role-tag">${esc(role)}</span>`
      : '';
    const head = grouped ? '' : `<header class="msg-head chat-head">
            <span class="msg-who chat-who">
              <button type="button" class="msg-author chat-author${isCoord ? ' coord-name' : ''}" data-mention-filter="${esc(m.agent)}" ${onRoster ? `title="Filter by ${esc(m.agent)}"` : 'title="Not on the roster"'}>${esc(m.agent)}</button>
              ${roleTag}
              ${pendant}
              ${channelChipHtml(m)}
              ${!onRoster ? '<span class="msg-note">not on roster</span>' : ''}
            </span>
            <span class="chat-meta-right">
              <button type="button" class="chat-seq-chip" data-seq-ref="${m.seq}" title="${tsTitle}">#${m.seq}</button>
              <time class="ts" datetime="${dt}" title="${tsTitle}">${esc(fmtClock(t))}</time>
            </span>
          </header>`;
    // Dedicated, unmistakable member-color-matched @recipient addressing pills.
    const toPills = [];
    for (const target of targets) {
      const mc = memberColor(target);
      toPills.push(`<button type="button" class="to-pill" style="--mc:${esc(mc)}" data-mention-filter="${esc(target)}" title="Addressed to ${esc(target)} · click to filter">@${esc(target)}</button>`);
    }
    if (m.all) {
      toPills.push('<span class="to-pill is-all" title="Broadcast to all members">@all</span>');
    }
    let bodyText = targets.length || m.all ? stripLeadingMentions(m.text) : m.text;
    // Only render [done] / [stall] as a semantic badge when it is the leading status prefix.
    const leadTag = String(bodyText || '').match(/^\s*(?:\*\*|\*|`|_)?\[(done|stall)\](?:\*\*|\*|`|_)?(?:\s*[:–—-]?\s*|$)/i);
    if (leadTag) {
      const kind = leadTag[1].toLowerCase();
      toPills.push(kind === 'done'
        ? '<span class="msg-tag msg-tag-done">✓ Done</span>'
        : '<span class="msg-tag msg-tag-stall">Stall</span>');
      bodyText = bodyText.slice(leadTag[0].length);
    }
    const shortClock = Number.isFinite(t) ? clockFormat.format(new Date(t)) : '';
    const groupedMeta = grouped
      ? `<span class="chat-grouped-meta${toPills.length ? '' : ' is-float'}"><button type="button" class="chat-seq-chip" data-seq-ref="${m.seq}" title="${tsTitle}">#${m.seq}</button>${shortClock ? `<time class="ts" datetime="${dt}" title="${tsTitle}">${esc(shortClock)}</time>` : ''}</span>`
      : '';
    const toRow = toPills.length
      ? `<div class="chat-to-row" aria-label="Addressed to"><span class="chat-to-pills">${toPills.join('')}</span>${groupedMeta}</div>`
      : '';
    const floatingMeta = grouped && !toPills.length ? groupedMeta : '';
    return `<article class="${cls}" data-seq="${m.seq}" data-agent="${esc(m.agent)}" data-testid="swarm-message"` +
        ` aria-label="${esc(`${m.agent}${targets.length || m.all ? ' to ' + [...targets, ...(m.all ? ['all'] : [])].join(', ') : ''}, ${fmtClock(t)}`)}">
          ${avatarCol}
          <div class="chat-col">
            ${head}
            <div class="msg-bubble ${isCoord ? 'is-coordinator' : ''}">
              ${toRow}
              ${floatingMeta}
              <div class="msg-body md ${open ? 'open' : ''}">${md(bodyText, searchQuery)}</div>
              <button type="button" class="msg-more hidden" data-testid="swarm-message-more" aria-expanded="${open}">${open ? 'Show less' : 'Show more'}</button>
            </div>
          </div>
      </article>`;
  }

  // Long posts collapse to a few lines with a "Show more" toggle; only posts
  // that actually overflow get one.
  // Write all classes first, then read all heights. Reading a height after a
  // write forces a new layout. Doing that per post lays out the feed once per
  // post.
  function measureClamps(targets) {
    const bodies = [...(targets || $('feed').querySelectorAll('.msg-body'))];
    const open = bodies.map((body) => body.classList.contains('open'));
    for (const body of bodies) {
      body.classList.add('clamped');
      body.classList.remove('open');
    }
    const overflows = bodies.map((body) => body.scrollHeight > body.clientHeight + 4);
    bodies.forEach((body, i) => {
      body.classList.toggle('open', open[i]);
      body.classList.toggle('clamped', overflows[i]);
      body.nextElementSibling?.classList.toggle('hidden', !overflows[i]);
    });
    if (!targets && feedShown() && !isHidden()) state.clampsDirty = false;
  }

  function earlierBannerLabel(hiddenCount, { loading = false, error = false } = {}) {
    if (loading) return `Loading earlier posts… (${hiddenCount} older)`;
    if (error) return `Retry loading ${plural(hiddenCount, 'earlier post')}`;
    return `Show ${plural(Math.min(FEED_PAGE_SIZE, hiddenCount), 'earlier post')} (${hiddenCount} older)`;
  }

  function earlierBannerHtml(hiddenCount, opts = {}) {
    if (hiddenCount <= 0) return '';
    return `<div class="feed-earlier"><button type="button" class="ghost-btn" data-load-earlier data-testid="swarm-load-earlier"${opts.loading ? ' disabled' : ''}>` +
        `${earlierBannerLabel(hiddenCount, opts)}</button></div>`;
  }

  function renderFeed(newSet = new Set(), { forceFull = false, keepLimit = false } = {}) {
    const feed = $('feed');
    const wasNearBottom = nearBottom();
    const myCursor = state.me ? memberOf(state.me)?.last_read_seq ?? null : null;
    const filterKey = `${$('f-agent').value}\0${$('f-mention').value}\0${$('f-search').value.trim().toLowerCase()}\0${state.channel}\0${[...state.hiddenAgents].sort().join(',')}`;
    const prev = state.feedState;
    if (!keepLimit && prev && prev.filterKey !== filterKey) {
      state.feedLimit = FEED_PAGE_SIZE;
    }
    const activeFilters = filtersActive();
    if (activeFilters && state.messagesOffset > 0 &&
        !state.historyInFlight && !state.historyQueued && !state.historyError) {
      void ensureFullHistory();
    }
    const loadingHistory = Boolean(state.historyInFlight || state.historyQueued) && state.messagesOffset > 0;
    const filterHistoryError = activeFilters && state.messagesOffset > 0 && !loadingHistory && state.historyError;
    const msgs = visibleMessages();
    const hasAny = state.messagesOffset > 0 || Boolean(state.snap.messages?.length);
    const unseen = state.snap.unseen;
    const unseenPrefix = (cap) => {
      if (!Array.isArray(unseen) || !unseen.length || cap <= 0) return '0';
      if (!state.rosterKey) return unseen.filter((q) => q <= cap).join(',') || '0';
      let lo = 0, hi = unseen.length - 1;
      while (lo <= hi) {
        const mid = (lo + hi) >> 1;
        if (unseen[mid] <= cap) lo = mid + 1;
        else hi = mid - 1;
      }
      return hi < 0 ? '0' : `${hi + 1}:${unseen[0]}:${unseen[hi]}`;
    };
    const totalCount = msgs.length;
    const allFirstSeq = totalCount ? msgs[0].seq : 0;
    const firstText = totalCount ? msgs[0].text : '';
    const lastMsg = totalCount ? msgs[totalCount - 1] : null;
    const lastSeq = lastMsg ? lastMsg.seq : 0;
    const lastText = lastMsg ? lastMsg.text : '';
    const meObj = state.me ? memberOf(state.me) : null;
    const meSig = meObj
      ? `${meObj.name}\x1f${meObj.role || ''}\x1f${Array.isArray(meObj.channels) ? '[' + meObj.channels.join(',') + ']' : ''}`
      : (state.me || '');
    const rosterSig = members().map((m) => m.name).join('\0');
    const channelsSig = swarmChannels().map((c) => `${c.name}:${c.archived ? 1 : 0}`).join(',');
    const limit = Math.max(FEED_PAGE_SIZE, state.feedLimit);

    updateFilterToggle();

    const startIdx = Math.max(0, totalCount - limit);
    const hiddenCount = activeFilters
      ? (startIdx || (loadingHistory || filterHistoryError ? state.messagesOffset : 0))
      : state.messagesOffset + startIdx;
    const bannerOpts = {
      loading: loadingHistory && (!activeFilters || startIdx === 0),
      error: filterHistoryError && startIdx === 0,
    };
    const syncBanner = () => {
      const first = feed.firstElementChild;
      const existing = first?.classList.contains('feed-earlier') ? first : null;
      if (hiddenCount > 0 && totalCount > 0) {
        if (existing) {
          const btn = existing.firstElementChild;
          const label = earlierBannerLabel(hiddenCount, bannerOpts);
          const disabled = Boolean(bannerOpts.loading);
          if (btn.textContent !== label) btn.textContent = label;
          if (btn.disabled !== disabled) btn.disabled = disabled;
        } else {
          feed.insertAdjacentHTML('afterbegin', earlierBannerHtml(hiddenCount, bannerOpts));
        }
      } else if (existing) {
        existing.remove();
      }
    };

    const baseKey = [
      filterKey, limit, meSig, state.rosterKey, rosterSig, channelsSig,
      state.msgRewriteRev, state.messagesOffset,
      activeFilters && totalCount === 0 ? (loadingHistory ? 'L' : (state.historyError ? 'E' : '')) : '',
    ].join('\x1e');
    const sameCursor = Boolean(prev) && (
      myCursor === prev.myCursor ||
      (myCursor !== null && prev.myCursor !== null && myCursor > prev.myCursor &&
        (prev.firstUnreadSeq === 0 || myCursor < prev.firstUnreadSeq))
    );
    const sameBase = !forceFull && prev && prev.baseKey === baseKey &&
        sameCursor && unseenPrefix(prev.lastSeq) === prev.unseenAtLast;

    // Fast-path 1: O(1) skip when nothing affecting rendered posts changed.
    if (sameBase && prev.hasAny === hasAny && prev.totalCount === totalCount &&
        prev.allFirstSeq === allFirstSeq && prev.firstText === firstText &&
        prev.lastSeq === lastSeq && prev.lastText === lastText) {
      prev.myCursor = myCursor;
      syncBanner();
      return;
    }

    const loadedFirstSeq = state.snap.messages?.[0]?.seq || 0;
    const earlierUnreadSeq = state.messagesOffset > 0 && myCursor !== null &&
        state.serverFirstUnreadSeq > 0 && state.serverFirstUnreadSeq < loadedFirstSeq
      ? state.serverFirstUnreadSeq : 0;
    let firstUnreadSeq = earlierUnreadSeq;
    const searchQuery = $('f-search').value.trim();
    const renderSlice = (slice, prevMsg = null) => {
      let lastRendered = prevMsg;
      return slice.map((m) => {
        const unreadByMe = myCursor !== null && m.seq > myCursor && m.agent !== state.me && seesNow(m);
        let pre = '';
        let brokeGroup = false;
        if (unreadByMe && !firstUnreadSeq) {
          firstUnreadSeq = m.seq;
          pre = `<div class="divider" role="separator" data-testid="swarm-unread-divider">New</div>`;
          brokeGroup = true;
        }
        const grouped = !brokeGroup && canGroupMessages(lastRendered, m);
        lastRendered = m;
        return pre + messageHtml(m, { unreadByMe, grouped, searchQuery });
      }).join('');
    };

    // Fast-path 2: O(delta) tail append when filters, roster, and prefix match.
    const canAppend = sameBase && prev.totalCount > 0 && totalCount > prev.totalCount &&
        totalCount - prev.totalCount < limit && allFirstSeq === prev.allFirstSeq &&
        firstText === prev.firstText && msgs[prev.totalCount - 1]?.seq === prev.lastSeq &&
        msgs[prev.totalCount - 1]?.text === prev.lastText;
    if (canAppend) {
      const dropCount = Math.max(0, startIdx - prev.startIdx);
      const anchorEl = dropCount > 0 && !wasNearBottom && state.tab === 'feed'
        ? feed.querySelectorAll('.msg')[dropCount] || null
        : null;
      const prevAnchorTop = anchorEl ? anchorEl.getBoundingClientRect().top : 0;
      for (let d = 0; d < dropCount; d++) {
        const firstMsg = feed.querySelector('.msg');
        if (!firstMsg) break;
        if (firstMsg.previousElementSibling?.classList.contains('divider')) {
          firstMsg.previousElementSibling.remove();
        }
        firstMsg.remove();
      }
      syncBanner();
      firstUnreadSeq = prev.firstUnreadSeq;
      const beforeCount = feed.children.length;
      const appendedHtml = renderSlice(msgs.slice(prev.totalCount), msgs[prev.totalCount - 1] || null);
      if (appendedHtml) feed.insertAdjacentHTML('beforeend', appendedHtml);
      if (feedShown() && !isHidden()) {
        const newBodies = [];
        for (let i = beforeCount; i < feed.children.length; i++) {
          const b = feed.children[i].querySelector?.('.msg-body');
          if (b) newBodies.push(b);
        }
        if (newBodies.length) measureClamps(newBodies);
        if (anchorEl?.isConnected) {
          const deltaTop = anchorEl.getBoundingClientRect().top - prevAnchorTop;
          if (deltaTop) window.scrollBy(0, deltaTop);
        }
      } else {
        state.clampsDirty = true;
      }
    } else {
      if (!firstUnreadSeq && startIdx > 0 && myCursor !== null) {
        for (let i = 0; i < startIdx; i++) {
          const m = msgs[i];
          if (m.seq > myCursor && m.agent !== state.me && seesNow(m)) {
            firstUnreadSeq = m.seq;
            break;
          }
        }
      }
      const html = renderSlice(startIdx > 0 ? msgs.slice(startIdx) : msgs);
      const markup = (html ? earlierBannerHtml(hiddenCount, bannerOpts) + html : '') || (activeFilters && loadingHistory ?
        `<div class="feed-empty" data-testid="swarm-feed-empty">${ICON.search}
          <div class="feed-empty-title">Searching earlier posts…</div>
          <div>Loading ${plural(state.messagesOffset, 'earlier post')}.</div></div>` :
        activeFilters && state.messagesOffset > 0 && state.historyError ?
        `<div class="feed-empty" data-testid="swarm-feed-empty">${ICON.search}
          <div class="feed-empty-title">No loaded posts match</div>
          <div>${plural(state.messagesOffset, 'earlier post')} could not be loaded.</div>
          <button type="button" class="ghost-btn" data-load-earlier data-testid="swarm-load-earlier">Retry loading earlier posts</button></div>` :
        hasAny ?
        `<div class="feed-empty" data-testid="swarm-feed-empty">${ICON.search}
          <div class="feed-empty-title">No posts match</div>
          <div>Try a different search or member filter.</div>
          <button type="button" class="ghost-btn" data-clear-filters data-testid="swarm-clear-filters">Clear filters</button></div>` :
        `<div class="feed-empty" data-testid="swarm-feed-empty">${ICON.inbox}
          <div class="feed-empty-title">No posts yet</div>
          <div>Posts to the swarm board will appear here as members talk.</div></div>`);
      feed.innerHTML = markup;
      if (feedShown() && !isHidden()) measureClamps();
      else state.clampsDirty = true;
    }

    state.feedState = {
      filterKey, baseKey, hasAny, myCursor, firstUnreadSeq,
      unseenAtLast: unseenPrefix(lastSeq),
      totalCount, startIdx, allFirstSeq, firstText, lastSeq, lastText,
    };
    for (const seq of newSet) feed.querySelector(`.msg[data-seq="${seq}"]`)?.classList.add('new');
    if (!isHidden() && $('f-autoscroll').checked && state.tab === 'feed' &&
        (state.firstLoad || state.stick || (newSet.size && wasNearBottom))) {
      scrollToLatest();
    }
    updateJump();
  }

  function updateJump() {
    const show = state.tab === 'feed' && state.view === 'board' && !nearBottom() && document.body.scrollHeight > window.innerHeight * 1.5;
    $('jump-latest').classList.toggle('hidden', !show);
  }

  function computeTasksData(s) {
    if (!s) return { items: [], groups: [], total: 0, done: 0, active: 0, waiting: 0 };
    const allMembers = members();
    const byName = new Map(allMembers.map((m) => [m.name, m]));
    const allMsgs = s.messages || [];
    const doneSet = workerDoneSet(allMsgs);
    const planTasks = (s.plan && typeof s.plan.tasks === 'object' && s.plan.tasks) ? s.plan.tasks : {};
    const planThreads = Array.isArray(s.plan?.threads) ? s.plan.threads : [];

    const cleanSnippet = (raw, maxLen) => {
      let txt = stripLeadingMentions(raw || '')
        .replace(/^\s*(?:\*\*|\*|`|_)?\[(done|stall)\](?:\*\*|\*|`|_)?(?:\s*[:–—-]?\s*|$)/i, '')
        .replace(/```[\s\S]*?```/g, '[code]')
        .replace(/[`*_#>-]+/g, ' ')
        .replace(/\s+/g, ' ')
        .trim();
      if (txt.length > maxLen) txt = txt.slice(0, maxLen - 1).trimEnd() + '…';
      return txt;
    };

    // Latest non-control post, latest [done] post, and first brief per agent.
    const latestByAgent = new Map();
    const donePostByAgent = new Map();
    const briefByAgent = new Map();
    for (let i = allMsgs.length - 1; i >= 0; i--) {
      const msg = allMsgs[i];
      if (!msg || isControl(msg)) continue;
      if (!latestByAgent.has(msg.agent)) {
        latestByAgent.set(msg.agent, { seq: msg.seq, text: cleanSnippet(msg.text, 220) });
      }
      if (!donePostByAgent.has(msg.agent) && /\[done\]/i.test(msg.text || '')) {
        donePostByAgent.set(msg.agent, { seq: msg.seq, text: cleanSnippet(msg.text, 240) });
      }
    }
    for (const msg of allMsgs) {
      if (!msg || isControl(msg)) continue;
      const m = (msg.text || '').match(/^@([a-z0-9][a-z0-9_-]*)\b([\s\S]*)/i);
      if (m && !briefByAgent.has(m[1])) {
        const firstLine = (m[2] || '').replace(/^[\s,:–—-]+/, '').split(/\n/)[0].trim();
        if (firstLine) briefByAgent.set(m[1], cleanSnippet(firstLine, 140));
      }
    }

    // Collect ordered unique task worker names from plan.threads -> plan.tasks -> roster workers.
    const orderedNames = [];
    const seen = new Set();
    const addName = (n) => {
      if (!n || typeof n !== 'string' || seen.has(n)) return;
      const mem = byName.get(n);
      if (mem && (mem.role === 'coordinator' || mem.name === 'coordinator' || isRoleWorker(mem))) return;
      if (!mem && !planTasks[n]) return;
      seen.add(n);
      orderedNames.push(n);
    };
    for (const th of planThreads) {
      if (Array.isArray(th?.tasks)) th.tasks.forEach(addName);
    }
    Object.keys(planTasks).forEach(addName);
    for (const m of allMembers) addName(m.name);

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
      const excerpt = (isWorking && m?.activity)
        ? m.activity
        : (isDone && donePost?.text ? donePost.text : (last?.text || ''));
      const lastSeq = (isDone && donePost?.seq) || Number(m?.lastPostSeq) || last?.seq || 0;
      const item = { name, title, status, member: m, isWorking, isDone, isKilled, excerpt, lastSeq };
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
        groups.push({
          id: th.id || th.title,
          title: th.title,
          goal: typeof th.goal === 'string' ? th.goal.trim() : '',
          items: gItems,
        });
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

    let done = 0;
    let active = 0;
    let waiting = 0;
    for (const it of items) {
      if (it.status === 'active') active++;
      else if (it.status === 'done') done++;
      else waiting++;
    }
    return { items, groups, total: items.length, done, active, waiting };
  }

  function renderTasks() {
    const container = $('tasks-view');
    const s = state.snap;
    if (!container || !s) return;
    const data = computeTasksData(s);
    if (!data.total) {
      if (state.lastTasksKey !== '__empty') {
        state.lastTasksKey = '__empty';
        container.innerHTML = '<div class="team-empty">No tasks yet.</div>';
      }
      return;
    }

    const mode = state.tasksMode || 'status';
    const filter = state.tasksFilter || 'all';
    const tasksKey = `${mode}|${filter}|${data.done}/${data.total}|` +
      data.items.map((it) => `${it.name}:${it.status}:${it.isWorking ? 1 : 0}:${it.isKilled ? 1 : 0}:${it.lastSeq}:${it.title}:${it.excerpt}:${it.groupTitle || ''}`).join('\n');
    if (tasksKey === state.lastTasksKey && container.children.length > 0) return;
    state.lastTasksKey = tasksKey;

    const pct = data.total > 0 ? Math.round((data.done / data.total) * 100) : 0;

    const ICON_OPEN_THREAD = '<svg width="13" height="13" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="2" y="2.5" width="12" height="11" rx="2"/><path d="M10 2.5v11M5 6.5h2.5M5 9.5h2.5"/></svg>';
    const ICON_VIEW_BOARD = '<svg width="13" height="13" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M2.5 3.5h11a1 1 0 0 1 1 1v6.5a1 1 0 0 1-1 1H6l-3 2v-2h-.5a1 1 0 0 1-1-1V4.5a1 1 0 0 1 1-1Z"/><path d="M5 6.8h6M5 9.2h4"/></svg>';
    const ICON_CHECK = '<svg width="13" height="13" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3.5 8.5 6.5 11.5 12.5 5"/></svg>';

    const filters = [
      { key: 'all', label: 'All', count: data.total },
      { key: 'active', label: 'Running', count: data.active },
      { key: 'waiting', label: 'Waiting', count: data.waiting },
      { key: 'done', label: 'Done', count: data.done },
    ];

    const headerHtml = `<div class="tk-head" data-testid="tasks-header">
      <div class="tk-head-top">
        <div class="tk-summary">
          <span class="tk-summary-title">${data.done} of ${data.total} tasks done</span>
          <div class="tk-prog-wrap">
            <div class="flow-prog-track"><div class="flow-prog-fill" style="width:${pct}%"></div></div>
            <span class="tk-prog-pct">${pct}%</span>
          </div>
        </div>
        <div class="tk-mode-seg" role="group" aria-label="Group tasks by" data-testid="tasks-mode-toggle">
          <button type="button" class="tk-mode-btn ${mode === 'status' ? 'active' : ''}" data-tasks-mode="status" aria-pressed="${mode === 'status'}">Status</button>
          <button type="button" class="tk-mode-btn ${mode === 'group' ? 'active' : ''}" data-tasks-mode="group" aria-pressed="${mode === 'group'}">Thread</button>
        </div>
      </div>
      <div class="tk-filters" role="group" aria-label="Filter tasks">
        ${filters.map((f) => `<button type="button" class="tk-filter-pill ${filter === f.key ? 'active' : ''}" data-tasks-filter="${f.key}" aria-pressed="${filter === f.key}">${f.label}<span class="tk-filter-n">${f.count}</span></button>`).join('')}
      </div>
    </div>`;

    const matchesFilter = (it) => filter === 'all' || it.status === filter;

    const renderRow = (it, { showWorkstream = false } = {}) => {
      const m = it.member;
      const beeStatus = it.isKilled ? 'killed' : (it.isWorking ? 'working' : 'waiting');
      const beeSrc = window.SwarmHive?.beeFrameSrc
        ? window.SwarmHive.beeFrameSrc(it.name, beeStatus, 0)
        : '';
      const assigneePill = `<span class="tk-assignee" title="@${esc(it.name)}">` +
        (beeSrc ? `<img class="tk-assignee-bee" src="${beeSrc}" width="16" height="16" alt="" aria-hidden="true">` : '') +
        `<span class="tk-assignee-name">${esc(it.name)}</span>` +
        `</span>`;

      const stIcon = it.status === 'active'
        ? '<span class="tk-st-ico is-active" title="Running" aria-label="Running"><span class="tk-spinner"></span></span>'
        : (it.status === 'done'
            ? `<span class="tk-st-ico is-done" title="Done" aria-label="Done">${ICON_CHECK}</span>`
            : '<span class="tk-st-ico is-waiting" title="Waiting" aria-label="Waiting"><span class="tk-dot"></span></span>');

      const canOpen = Boolean(m?.conversation_id && m.local !== false && canOpenConversation());
      const openBtn = canOpen
        ? `<button type="button" class="tk-icon-btn" data-open-thread="${esc(m.conversation_id)}" title="Open Thread" aria-label="Open Thread">${ICON_OPEN_THREAD}</button>`
        : '';
      const boardBtn = `<button type="button" class="tk-icon-btn" data-view-board="${esc(it.name)}" title="View in Board" aria-label="View in Board">${ICON_VIEW_BOARD}</button>`;
      const seqBtn = it.lastSeq > 0
        ? `<button type="button" class="tk-seq-btn" data-go-seq="${it.lastSeq}" title="Jump to #${it.lastSeq} on Board">#${it.lastSeq}</button>`
        : '';
      const wsTag = showWorkstream && it.groupTitle
        ? `<span class="tk-ws-tag" title="${esc(it.groupTitle)}">${esc(it.groupTitle)}</span>`
        : '';

      return `<div class="tk-row is-${it.status}" data-task-member="${esc(it.name)}" data-testid="task-row">
        ${stIcon}
        <div class="tk-row-main">
          <div class="tk-row-top">
            <span class="tk-title">${esc(it.title)}</span>
            ${assigneePill}
          </div>
          ${it.excerpt ? `<div class="tk-excerpt">${esc(it.excerpt)}</div>` : ''}
          <div class="tk-row-foot">
            <div class="tk-foot-left">${wsTag}</div>
            <div class="tk-row-actions">
              ${seqBtn}
              ${openBtn}
              ${boardBtn}
            </div>
          </div>
        </div>
      </div>`;
    };

    let bodyHtml = '';
    if (mode === 'status') {
      const sections = [
        {
          key: 'active',
          label: 'Running',
          badge: '<span class="tk-sec-dot is-active" aria-hidden="true"></span>',
          items: data.items.filter((it) => it.status === 'active' && matchesFilter(it)),
        },
        {
          key: 'waiting',
          label: 'Waiting',
          badge: '<span class="tk-sec-dot is-waiting" aria-hidden="true"></span>',
          items: data.items.filter((it) => it.status === 'waiting' && matchesFilter(it)),
        },
        {
          key: 'done',
          label: 'Done',
          badge: `<span class="tk-sec-check" aria-hidden="true">${ICON_CHECK}</span>`,
          items: data.items.filter((it) => it.status === 'done' && matchesFilter(it)),
        },
      ];
      bodyHtml = sections.filter((sec) => sec.items.length > 0).map((sec) => `<section class="tk-group tk-status-sec is-${sec.key}" data-testid="task-status-section">
        <div class="tk-sec-head">
          ${sec.badge}
          <span class="tk-sec-label">${sec.label}</span>
          <span class="tk-sec-dot-sep" aria-hidden="true">·</span>
          <span class="tk-sec-count">${sec.items.length}</span>
        </div>
        <div class="tk-list" role="list">
          ${sec.items.map((it) => renderRow(it, { showWorkstream: true })).join('')}
        </div>
      </section>`).join('');
    } else {
      bodyHtml = data.groups.map((g) => {
        const visible = g.items.filter(matchesFilter);
        if (!visible.length) return '';
        const gTotal = g.items.length;
        const gDone = g.items.filter((it) => it.status === 'done').length;
        const gPct = gTotal > 0 ? Math.round((gDone / gTotal) * 100) : 0;
        return `<section class="tk-group" data-testid="task-group">
          <div class="tk-group-head">
            <div class="tk-group-titles">
              <h3 class="tk-group-title">${esc(g.title)}</h3>
              ${g.goal ? `<p class="tk-group-goal">${esc(g.goal)}</p>` : ''}
            </div>
            <div class="tk-group-prog">
              <div class="flow-prog-track"><div class="flow-prog-fill" style="width:${gPct}%"></div></div>
              <span class="tk-group-count">${gDone}/${gTotal}</span>
            </div>
          </div>
          <div class="tk-list" role="list">
            ${visible.map((it) => renderRow(it, { showWorkstream: false })).join('')}
          </div>
        </section>`;
      }).filter(Boolean).join('');
    }

    container.innerHTML = headerHtml + (bodyHtml || `<div class="tk-empty">No ${esc(filter === 'active' ? 'running' : filter)} tasks.</div>`);
  }

  function renderMembers() {
    const container = $('members');
    const s = state.snap;
    if (!container || !s) return;
    const list = members();
    if (!list.length) {
      if (state.lastMembersKey !== '__empty') {
        state.lastMembersKey = '__empty';
        state.lastMembersStructureKey = '';
        container.innerHTML = '<div class="team-empty">No members yet.</div>';
      }
      return;
    }

    // Build latest non-control message excerpt per member.
    const latestExcerpt = new Map();
    const allMsgs = s.messages || [];
    for (let i = allMsgs.length - 1; i >= 0; i--) {
      const msg = allMsgs[i];
      if (!msg || isControl(msg) || latestExcerpt.has(msg.agent)) continue;
      let txt = stripLeadingMentions(msg.text || '')
        .replace(/^\s*(?:\*\*|\*|`|_)?\[(done|stall)\](?:\*\*|\*|`|_)?(?:\s*[:–—-]?\s*|$)/i, '')
        .replace(/```[\s\S]*?```/g, '[code]')
        .replace(/[`*_#>-]+/g, ' ')
        .replace(/\s+/g, ' ')
        .trim();
      if (txt.length > 130) txt = txt.slice(0, 129).trimEnd() + '…';
      latestExcerpt.set(msg.agent, { seq: msg.seq, text: txt });
    }

    const planTasks = (s.plan && typeof s.plan.tasks === 'object' && s.plan.tasks) ? s.plan.tasks : {};
    const doneSet = workerDoneSet(allMsgs);
    const coord = list.find((m) => m.role === 'coordinator' || m.name === 'coordinator') || null;
    const workers = list.filter((m) => m !== coord);

    const totalW = workers.filter((m) => !isRoleWorker(m)).length;
    const doneW = workers.filter((m) => !isRoleWorker(m) && (doneSet.has(m.name) || m.killed)).length;
    const pct = totalW > 0 ? Math.round((doneW / totalW) * 100) : 0;

    const activeWorkers = workers.filter((m) => !m.killed && m.status === 'working');
    const standingByWorkers = workers.filter((m) => m.killed || m.status !== 'working');

    const cardModelOf = (m, isRoot) => {
      const status = m.killed ? 'killed' : (m.status || 'waiting');
      const isWorking = status === 'working';
      const isDone = !isRoot && doneSet.has(m.name);
      const stateCls = isWorking ? 'is-working' : (m.killed ? 'killed' : (isDone ? 'is-done' : 'is-waiting'));
      const statusLabelText = isWorking ? 'Working' : (m.killed ? 'Stopped' : (isDone ? '✓ Done' : 'Waiting'));
      const statusLabelHtml = isWorking
        ? '<span class="ovf-work-spin" aria-hidden="true"></span><span>Working</span>'
        : statusLabelText;
      const statusPillCls = isWorking ? 'mt-st is-working' : (m.killed ? 'mt-st is-killed' : (isDone ? 'mt-st is-done' : 'mt-st is-waiting'));
      const taskDesc = typeof planTasks[m.name] === 'string' ? planTasks[m.name].trim() : '';
      const last = latestExcerpt.get(m.name);
      const lastSeq = Number(m.lastPostSeq) || last?.seq || 0;
      const excerptText = (isWorking && m.activity) ? m.activity : (last?.text || '');
      const unread = m.unread > 0 && !m.killed ? m.unread : 0;
      const beeKey = `${status}|${m.model || ''}`;
      return { m, isRoot, status, isWorking, isDone, stateCls, statusLabelText, statusLabelHtml, statusPillCls, taskDesc, lastSeq, excerptText, unread, beeKey };
    };

    const allCardModels = [];
    if (coord) allCardModels.push(cardModelOf(coord, true));
    for (const m of activeWorkers) allCardModels.push(cardModelOf(m, false));
    for (const m of standingByWorkers) allCardModels.push(cardModelOf(m, false));

    const structureKey = `${coord ? coord.name : ''}|A:${activeWorkers.map((m) => m.name).join(',')}|S:${standingByWorkers.map((m) => m.name).join(',')}`;
    const membersKey = `${structureKey}|${doneW}/${totalW}|` +
      allCardModels.map((c) => `${c.m.name}:${c.stateCls}:${c.beeKey}:${c.unread}:${c.lastSeq}:${c.taskDesc}:${c.excerptText}`).join('\n');

    // Fast path 1: nothing changed at all — skip DOM work completely so :hover / tooltips never flicker.
    if (membersKey === state.lastMembersKey && container.children.length > 0) return;

    // Fast path 2: same ACTIVE / STANDING BY structure — patch cards in-place without touching innerHTML.
    if (structureKey === state.lastMembersStructureKey && container.children.length > 0) {
      let allPresent = true;
      const cardEls = new Map();
      for (const c of allCardModels) {
        const el = container.querySelector(`.mt-card[data-member="${CSS.escape(c.m.name)}"]`);
        if (!el) { allPresent = false; break; }
        cardEls.set(c.m.name, el);
      }
      if (allPresent) {
        for (const c of allCardModels) {
          const el = cardEls.get(c.m.name);
          const nextCls = `tm-card mt-card ${c.isRoot ? 'mt-root-card mt-coord' : ''} ${c.stateCls}`;
          if (el.className !== nextCls) el.className = nextCls;
          const nameEl = el.querySelector('.tm-name');
          const nextNameCls = `tm-name state-name ${c.stateCls}${c.isRoot ? ' coord-name' : ''}`;
          if (nameEl && nameEl.className !== nextNameCls) nameEl.className = nextNameCls;
          const stEl = el.querySelector('.mt-st');
          if (stEl) {
            if (stEl.className !== c.statusPillCls) stEl.className = c.statusPillCls;
            if (stEl.innerHTML !== c.statusLabelHtml) stEl.innerHTML = c.statusLabelHtml;
          }
          if (c.isRoot && totalW > 0) {
            const fillEl = el.querySelector('.flow-prog-fill');
            if (fillEl) fillEl.style.width = `${pct}%`;
            const lblEl = el.querySelector('.flow-prog-label');
            const progText = `${doneW}/${totalW} done`;
            if (lblEl && lblEl.textContent !== progText) lblEl.textContent = progText;
          }
          const bodyEl = el.querySelector('.mt-body');
          let row3El = el.querySelector('.mt-row-3');
          if (c.excerptText) {
            if (!row3El && bodyEl) {
              row3El = document.createElement('div');
              row3El.className = 'mt-row-3';
              row3El.innerHTML = '<span class="mt-excerpt-line"></span>';
              const footEl = bodyEl.querySelector('.mt-footer');
              if (footEl) bodyEl.insertBefore(row3El, footEl);
              else bodyEl.appendChild(row3El);
            }
            const exEl = row3El?.querySelector('.mt-excerpt-line');
            if (exEl) {
              if (exEl.textContent !== c.excerptText) exEl.textContent = c.excerptText;
              if (exEl.title !== c.excerptText) exEl.title = c.excerptText;
            }
          } else if (row3El) {
            row3El.remove();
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
            if (oldAv) oldAv.outerHTML = renderBeeAvatar(c.m.name, c.status, { large: true, showProvider: true });
          }
        }
        state.lastMembersKey = membersKey;
        return;
      }
    }

    const ICON_OPEN_THREAD = '<svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="2" y="2.5" width="12" height="11" rx="2"/><path d="M10 2.5v11M5 6.5h2.5M5 9.5h2.5"/></svg>';
    const ICON_VIEW_BOARD = '<svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M2.5 3.5h11a1 1 0 0 1 1 1v6.5a1 1 0 0 1-1 1H6l-3 2v-2h-.5a1 1 0 0 1-1-1V4.5a1 1 0 0 1 1-1Z"/><path d="M5 6.8h6M5 9.2h4"/></svg>';

    const renderMemberCard = (m, { isRoot = false } = {}) => {
      const c = cardModelOf(m, isRoot);
      const mc = memberColor(m.name);
      const pendant = renderModelPendant(m.model, m.driver);
      const roleTag = (m.role === 'monitor' || m.role === 'narrator')
        ? `<span class="chat-role-tag">${esc(m.role)}</span>`
        : '';
      const statusPill = `<span class="${c.statusPillCls}">${c.statusLabelHtml}</span>`;

      const canOpen = Boolean(m.conversation_id && m.local !== false && canOpenConversation());
      const openBtn = canOpen
        ? `<button type="button" class="mt-icon-btn" data-open-thread="${esc(m.conversation_id)}" title="Open Thread" aria-label="Open Thread">${ICON_OPEN_THREAD}</button>`
        : '';
      const boardBtn = `<button type="button" class="mt-icon-btn" data-view-board="${esc(m.name)}" title="View in Board" aria-label="View in Board">${ICON_VIEW_BOARD}</button>`;

      // Line 2: Coordinator progress bar OR Worker 1-line task description.
      const line2Html = isRoot && totalW > 0
        ? `<div class="mt-row-2"><div class="mt-root-prog"><div class="flow-prog-track"><div class="flow-prog-fill" style="width:${pct}%"></div></div><span class="flow-prog-label">${doneW}/${totalW} done</span></div></div>`
        : (c.taskDesc ? `<div class="mt-row-2"><span class="mt-task-line" title="${esc(c.taskDesc)}">${esc(c.taskDesc)}</span></div>` : '');

      // Line 3: Latest 1-line excerpt.
      const line3Html = c.excerptText
        ? `<div class="mt-row-3"><span class="mt-excerpt-line" title="${esc(c.excerptText)}">${esc(c.excerptText)}</span></div>`
        : '';

      // Footer row: Model pill with authentic Provider SVG icon (left) + quiet unread & #last_seq (right).
      const seqHtml = c.lastSeq > 0 ? `<span class="mt-meta-seq">#${c.lastSeq}</span>` : '';
      const unreadHtml = c.unread > 0
        ? `<span class="mt-meta-unread">${c.unread} unread</span>`
        : '';
      const footerHtml = (pendant || seqHtml || unreadHtml)
        ? `<div class="mt-footer"><div class="mt-footer-model">${pendant}</div><span class="mt-row-3-meta">${unreadHtml}${seqHtml}</span></div>`
        : '';

      return `<div class="tm-card mt-card ${isRoot ? 'mt-root-card mt-coord' : ''} ${c.stateCls}" style="--mc:${esc(mc)}" role="listitem" data-member="${esc(m.name)}" data-bee-key="${esc(c.beeKey)}" data-testid="team-member-card">
        ${renderBeeAvatar(m.name, c.status, { large: true, showProvider: true })}
        <div class="mt-body">
          <div class="mt-row-1">
            <div class="mt-id-group">
              <span class="tm-name state-name ${c.stateCls}${isRoot ? ' coord-name' : ''}">@${esc(m.name)}</span>
              ${roleTag}
              ${statusPill}
            </div>
            <div class="mt-icon-actions">${openBtn}${boardBtn}</div>
          </div>
          ${line2Html}
          ${line3Html}
          ${footerHtml}
        </div>
      </div>`;
    };

    // FLIP snapshot (First): record current vertical positions & active state before re-render.
    const reducedMotion = Boolean(window.matchMedia?.('(prefers-reduced-motion: reduce)').matches);
    const firstState = new Map();
    if (!reducedMotion && container.offsetParent !== null) {
      container.querySelectorAll('[data-member-row]').forEach((el) => {
        firstState.set(el.dataset.memberRow, {
          top: el.getBoundingClientRect().top,
          wasActive: el.dataset.active === '1',
        });
      });
    }

    let html = '';
    if (coord) {
      html += `<div class="mt-root-wrap">${renderMemberCard(coord, { isRoot: true })}</div>`;
    }
    if (workers.length) {
      html += '<div class="mt-branches">';
      if (activeWorkers.length) {
        html += `<div class="mt-group-label">ACTIVE · ${activeWorkers.length}</div>`;
        html += activeWorkers.map((m) => `<div class="mt-branch-item" data-member-row="${esc(m.name)}" data-active="1">${renderMemberCard(m)}</div>`).join('');
      }
      if (standingByWorkers.length) {
        html += `<div class="mt-group-label">STANDING BY · ${standingByWorkers.length}</div>`;
        html += standingByWorkers.map((m) => `<div class="mt-branch-item" data-member-row="${esc(m.name)}" data-active="0">${renderMemberCard(m)}</div>`).join('');
      }
      html += '</div>';
    }
    container.innerHTML = html;
    state.lastMembersStructureKey = structureKey;
    state.lastMembersKey = membersKey;

    // FLIP (Last -> Invert -> Play): smoothly glide cards that moved between STANDING BY <-> ACTIVE.
    if (firstState.size) {
      const animated = [];
      container.querySelectorAll('[data-member-row]').forEach((el) => {
        const prev = firstState.get(el.dataset.memberRow);
        if (!prev) return;
        const deltaY = prev.top - el.getBoundingClientRect().top;
        if (Math.abs(deltaY) <= 2) return;
        el.style.transition = 'none';
        el.style.transform = `translateY(${deltaY.toFixed(1)}px)`;
        const promoted = !prev.wasActive && el.dataset.active === '1';
        if (promoted) el.classList.add('is-promoting');
        animated.push(el);
      });
      if (animated.length) {
        // Force a single layout reflow before playing the transform transition.
        void container.getBoundingClientRect();
        for (const el of animated) {
          let cleaned = false;
          const cleanup = () => {
            if (cleaned) return;
            cleaned = true;
            el.style.transition = '';
            el.style.transform = '';
            el.classList.remove('is-promoting');
          };
          el.style.transition = 'transform 380ms cubic-bezier(0.22, 1, 0.36, 1)';
          el.style.transform = 'translateY(0)';
          el.addEventListener('transitionend', (ev) => {
            if (ev.target === el && ev.propertyName === 'transform') cleanup();
          }, { once: true });
          setTimeout(cleanup, 450);
        }
      }
    }
  }

  function selectTeamMember(name, { scrollMember = false, focusGraph = false } = {}) {
    state.selectedMember = state.selectedMember === name ? null : name;
    applyGraphHighlight(state.hoveredMember || state.selectedMember);
    document.querySelectorAll('#members .tm-card').forEach((el) => {
      el.classList.toggle('selected', el.dataset.member === state.selectedMember);
    });
    if (scrollMember && state.selectedMember) {
      const card = $('members')?.querySelector(`.tm-card[data-member="${CSS.escape(state.selectedMember)}"]`);
      card?.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
    }
    if (focusGraph && state.selectedMember) {
      if (state.graphView === 'hive') {
        state.graphView = 'flow';
        renderGraph();
      } else {
        applyGraphHighlight(state.selectedMember);
      }
      const node = ($('flow-canvas')?.querySelector(`.flow-card[data-member="${CSS.escape(state.selectedMember)}"]`)) ||
        $('graph')?.querySelector(`.node[data-member="${CSS.escape(state.selectedMember)}"]`);
      if (node) {
        node.classList.add('focus-pulse');
        setTimeout(() => node.classList.remove('focus-pulse'), 800);
      }
    }
  }

  function applyGraphHighlight(activeName) {
    // Sync highlight/dim on both Flow bridge graph and Mentions SVG.
    const flowStage = $('flow-canvas')?.querySelector('.flow-stage');
    if (flowStage) {
      if (!activeName) {
        flowStage.classList.remove('has-focus');
        flowStage.querySelectorAll('.flow-card, .flow-ribbon-group').forEach((el) => {
          el.classList.remove('hl', 'dimmed', 'selected');
        });
        if (state.selectedMember) {
          flowStage.querySelector(`.flow-card[data-member="${CSS.escape(state.selectedMember)}"]`)?.classList.add('selected');
        }
      } else {
        const connected = new Set([activeName]);
        flowStage.classList.add('has-focus');
        flowStage.querySelectorAll('.flow-ribbon-group').forEach((el) => {
          const match = el.dataset.from === activeName || el.dataset.to === activeName;
          el.classList.toggle('hl', match);
          el.classList.toggle('dimmed', !match);
          if (match) {
            connected.add(el.dataset.from);
            connected.add(el.dataset.to);
          }
        });
        flowStage.querySelectorAll('.flow-card').forEach((el) => {
          const name = el.dataset.member;
          el.classList.toggle('selected', name === state.selectedMember);
          el.classList.toggle('hl', connected.has(name));
          el.classList.toggle('dimmed', !connected.has(name));
        });
      }
    }

    const svg = $('graph');
    if (!svg) return;
    if (!activeName) {
      svg.classList.remove('has-focus');
      svg.querySelectorAll('.node, .edge').forEach((el) => {
        el.classList.remove('hl', 'dimmed', 'selected');
      });
      if (state.selectedMember) {
        svg.querySelector(`.node[data-member="${CSS.escape(state.selectedMember)}"]`)?.classList.add('selected');
      }
      return;
    }
    const connected = new Set([activeName]);
    svg.classList.add('has-focus');
    svg.querySelectorAll('.edge').forEach((el) => {
      const match = el.dataset.from === activeName || el.dataset.to === activeName;
      el.classList.toggle('hl', match);
      el.classList.toggle('dimmed', !match);
      if (match) {
        connected.add(el.dataset.from);
        connected.add(el.dataset.to);
      }
    });
    svg.querySelectorAll('.node').forEach((el) => {
      const name = el.dataset.member;
      el.classList.toggle('selected', name === state.selectedMember);
      el.classList.toggle('hl', connected.has(name));
      el.classList.toggle('dimmed', !connected.has(name));
    });
  }

  // Flexible viewport (zoom + pan + fit) for Team graph canvas.
  const viewport = { scale: 1, tx: 0, ty: 0, userTransformed: false, autoFit: null, dragging: false, moved: false, startX: 0, startY: 0, origTx: 0, origTy: 0 };
  function applyViewport() {
    const vp = $('team-viewport');
    if (!vp) return;
    vp.style.transform = `translate(${viewport.tx.toFixed(1)}px, ${viewport.ty.toFixed(1)}px) scale(${viewport.scale.toFixed(3)})`;
  }
  function zoomViewport(factor, clientX, clientY) {
    const wrap = $('team-canvas-wrap');
    if (!wrap) return;
    const prev = viewport.scale;
    const next = Math.max(0.45, Math.min(2.5, prev * factor));
    if (next === prev) return;
    viewport.userTransformed = true;
    if (Number.isFinite(clientX) && Number.isFinite(clientY)) {
      const rect = wrap.getBoundingClientRect();
      const ox = clientX - rect.left;
      const oy = clientY - rect.top;
      viewport.tx = ox - ((ox - viewport.tx) * next) / prev;
      viewport.ty = oy - ((oy - viewport.ty) * next) / prev;
    }
    viewport.scale = next;
    applyViewport();
  }
  function applyAutoFit() {
    if (viewport.autoFit) {
      viewport.scale = viewport.autoFit.scale;
      viewport.tx = viewport.autoFit.tx;
      viewport.ty = viewport.autoFit.ty;
    } else {
      viewport.scale = 1;
      viewport.tx = 0;
      viewport.ty = 0;
    }
    applyViewport();
  }
  function fitViewport() {
    viewport.userTransformed = false;
    applyAutoFit();
  }

  // Pill width that fits status dot + label (12px medium is ~6.8px a character).
  // A node holds the member's bee (28px with its gap) and its name.
  // The coordinator's name is never shortened, however narrow the pane.
  const pillWidth = (id, maxW) => {
    const full = Math.max(72, 54 + Math.ceil(String(id).length * 6.8));
    return id === 'coordinator' ? full : Math.min(maxW, full);
  };

  function layout(nodes, width) {
    // Up to ~16 nodes: an ellipse with the coordinator at the top, so worker-to-worker
    // edges are chords rather than running through neighbours. Bigger swarms wrap in rows.
    const nodeH = 28;
    if (nodes.length <= 16) {
      const pos = new Map();
      const n = nodes.length;
      const w = Math.min(162, Math.max(116, width / Math.max(4, Math.ceil(n / 2) + 1) - 10));
      const rx = Math.max(60, width / 2 - w / 2 - 14);
      const ry = n <= 2 ? 60 : Math.min(220, Math.max(110, n * 20));
      const cx = width / 2, cy = ry + nodeH / 2 + 20;
      nodes.forEach((node, i) => {
        const a = -Math.PI / 2 + (2 * Math.PI * i) / n;
        pos.set(node.id, { x: cx + rx * Math.cos(a), y: cy + ry * Math.sin(a), w: pillWidth(node.id, w), h: nodeH });
      });
      return { pos, height: cy + ry + nodeH / 2 + 20 };
    }
    // Coordinator row on top, workers below (wrapping), outsiders last.
    const rows = new Map();
    for (const n of nodes) {
      if (!rows.has(n.row)) rows.set(n.row, []);
      rows.get(n.row).push(n);
    }
    const pos = new Map();
    const minNodeW = 114, lineH = 64, rowGap = 40;
    const perLine = Math.max(1, Math.floor(width / (minNodeW + 12)));
    let y = 32;
    for (const [, list] of [...rows.entries()].sort((a, b) => a[0] - b[0])) {
      for (let i = 0; i < list.length; i += perLine) {
        const line = list.slice(i, i + perLine);
        const gap = width / (line.length + 1);
        const w = Math.min(158, Math.max(minNodeW, gap - 12));
        // Stagger alternate nodes on wide lines so edges between neighbours stay visible.
        line.forEach((n, j) => pos.set(n.id, { x: gap * (j + 1), y: y + (line.length > 3 && j % 2 ? 14 : 0), w: pillWidth(n.id, Math.min(w, gap - 8)), h: nodeH }));
        y += lineH;
      }
      y += rowGap;
    }
    return { pos, height: y - rowGap + 14 };
  }

  // ---------- graph + replay ----------
  // Channel control lines are bookkeeping, not posts: the graph skips them.
  const graphMsgs = () => (state.snap?.messages || []).filter((m) => !isControl(m));
  const totalGraphCount = () =>
    state.messagesOffset > 0 && state.nonControlCount > 0 ? state.nonControlCount : graphMsgs().length;
  // idx null = live (show everything). animatedSeq: the replay message whose
  // travelling dot has already been started (see renderGraph).
  const replay = { idx: null, playing: false, autoPlaying: false, timer: null, animatedSeq: null };

  function cancelAutoPlay() {
    replay.autoPlaying = false;
  }

  function maybeAutoPlayTeam() {
    if (!state.snap || !state.swarm) return;
    if (state.autoPlayedSwarm === state.swarm) return;
    if (params.get('replay')) {
      state.autoPlayedSwarm = state.swarm;
      return;
    }
    const all = graphMsgs();
    if (!all.length) return;
    state.autoPlayedSwarm = state.swarm;
    if (replay.idx !== null || replay.playing) return;
    if (state.messagesOffset > 0) return;
    replay.idx = 0;
    replay.playing = true;
    replay.autoPlaying = true;
    clearTimeout(replay.timer);
    replay.timer = setTimeout(replayTick, 250);
  }

  function edgeGeom(a, b) {
    const dx = b.x - a.x, dy = b.y - a.y, len = Math.hypot(dx, dy) || 1;
    const nx = -dy / len, ny = dx / len, bend = 24;
    const mx = (a.x + b.x) / 2 + nx * bend, my = (a.y + b.y) / 2 + ny * bend;
    // Trim ends at the box border (plus a small gap) so arrowheads stay visible.
    const trim = (p, q) => {
      const tx = q.x - p.x, ty = q.y - p.y, l = Math.hypot(tx, ty) || 1;
      const ux = tx / l, uy = ty / l;
      const toBorder = Math.min(ux ? p.w / 2 / Math.abs(ux) : Infinity, uy ? p.h / 2 / Math.abs(uy) : Infinity);
      const t = Math.min(0.45 * l, toBorder + 4);
      return { x: p.x + ux * t, y: p.y + uy * t };
    };
    const s1 = trim(a, { x: mx, y: my }), e1 = trim(b, { x: mx, y: my });
    return { d: `M${s1.x},${s1.y} Q${mx},${my} ${e1.x},${e1.y}`, start: s1, mx, my, end: e1 };
  }

  // Incrementally accumulates graph edges and activity across prefixes of `all`
  // messages in O(N) total time. Shared between live SVG rendering and streaming
  // GIF export so both stay in sync.
  function createGraphAccumulator(s, all, { expandAll, hideInactive, width }) {
    const roster = s.members || [];
    const memberNames = new Set(roster.map((m) => m.name));
    const outsiders = [...new Set(all.map((m) => m.agent))].filter((n) => !memberNames.has(n) && !isRoleWorker(n, roster));
    // Role-worker nodes are left out, which also drops every edge to or from
    // them (edges need both ends placed).
    const allNodes = [
      ...roster.filter((m) => !isRoleWorker(m, roster)).map((m) => ({ id: m.name, row: m.role === 'coordinator' ? 0 : 1, m })),
      ...outsiders.map((n) => ({ id: n, row: 2, m: null })),
    ];
    const isKilled = (n) => Boolean(n.m?.killed || n.m?.status === 'killed');

    // While replaying, members light up the first time they post or are called on.
    const active = new Set(['coordinator']);
    const edges = new Map();        // "from>to" -> {direct, viaAll}
    const unaddressed = new Map();  // poster -> posts calling on nobody
    const broadcasts = new Map();   // poster -> @all posts (badged when not expanded)
    const bump = (k, field) => { const e = edges.get(k) || { direct: 0, viaAll: 0 }; e[field]++; edges.set(k, e); };
    let cursor = 0;

    // Cache layout by visible node key so consecutive steps with the same node
    // set skip recomputing node positions.
    let cachedLayoutKey = null;
    let cachedLayout = null;
    const layoutFor = (nodes) => {
      const key = hideInactive ? nodes.map((n) => n.id).join('\0') : '*';
      if (key !== cachedLayoutKey) {
        cachedLayoutKey = key;
        cachedLayout = layout(nodes, width);
      }
      return cachedLayout;
    };

    const advanceTo = (upto) => {
      const target = Math.max(cursor, Math.min(upto, all.length));
      for (; cursor < target; cursor++) {
        const m = all[cursor];
        if (isRoleWorker(m.agent, roster)) continue;
        active.add(m.agent);
        const { direct, viaAll } = targetsOf(m, expandAll, roster);
        if (m.all) broadcasts.set(m.agent, (broadcasts.get(m.agent) || 0) + 1);
        if (!direct.size && !viaAll.size && !m.all && !(m.mentions || []).some((n) => n !== m.agent))
          unaddressed.set(m.agent, (unaddressed.get(m.agent) || 0) + 1);
        for (const t of direct) {
          active.add(t);
          bump(`${m.agent}>${t}`, 'direct');
        }
        for (const t of viaAll) {
          if (!hideInactive) active.add(t);
          bump(`${m.agent}>${t}`, 'viaAll');
        }
      }
    };

    const snapshot = ({ replaying }) => {
      const current = replaying && cursor > 0 ? all[cursor - 1] : null;
      const currentDirect = current && !isRoleWorker(current.agent, roster)
        ? new Set([current.agent, ...targetsOf(current, false, roster).direct])
        : new Set();
      const nodes = hideInactive
        ? allNodes.filter((n) => currentDirect.has(n.id) || (active.has(n.id) && !isKilled(n)))
        : allNodes;
      const { pos, height } = layoutFor(nodes);

      const isActive = (id) => !replaying || active.has(id);
      let curTargets = new Set();
      if (current) {
        const { direct, viaAll } = targetsOf(current, expandAll, roster);
        curTargets = new Set([...direct, ...viaAll]);
      }
      const isCur = (from, to) => !!current && from === current.agent && curTargets.has(to);

      let max = 1;
      for (const [k, e] of edges) {
        const [from, to] = k.split('>');
        if (pos.has(from) && pos.has(to)) {
          const total = e.direct + e.viaAll;
          if (total > max) max = total;
        }
      }

      return {
        nodes, pos, height, edges, unaddressed, broadcasts,
        current, curTargets, max, isActive, isCur, replaying, upto: cursor,
      };
    };

    return { advanceTo, snapshot };
  }

  // Computes the graph's nodes, edges, layout and replay highlight state for a
  // prefix of `all` messages.
  function buildGraphState(s, all, { replaying, upto, expandAll, hideInactive, width }) {
    const msgs = s.messages || [];
    const roleSig = s.members.map((m) => `${m.name}:${m.role || ''}:${isRoleWorker(m) ? 1 : 0}:${m.killed || m.status === 'killed' ? 1 : 0}`).join(',');
    const msgMetaKey = `${s.id}\0${s.head}\0${msgs.length}\0${msgs[0]?.seq || 0}\0${msgs[msgs.length - 1]?.seq || 0}\0${state.rosterKey}\0${state.msgRewriteRev}\0${roleSig}`;
    const accKey = `${msgMetaKey}\0${expandAll ? 1 : 0}\0${hideInactive ? 1 : 0}\0${width}`;
    let acc = state.graphCache?.accKey === accKey && upto >= state.graphCache.upto ? state.graphCache.acc : null;
    if (!acc) {
      acc = createGraphAccumulator(s, all, { expandAll, hideInactive, width });
    }
    acc.advanceTo(upto);
    state.graphCache = { accKey, acc, upto };
    return acc.snapshot({ replaying });
  }

  function flowSCurve(x1, y1, x2, y2, dyOffset = 0) {
    const dx = Math.abs(x2 - x1);
    const cp = Math.max(48, dx * 0.48);
    const c1x = x1 + (x2 >= x1 ? cp : -cp);
    const c2x = x2 - (x2 >= x1 ? cp : -cp);
    const c1y = y1 + dyOffset;
    const c2y = y2 + dyOffset;
    return `M${x1.toFixed(1)},${y1.toFixed(1)} C${c1x.toFixed(1)},${c1y.toFixed(1)} ${c2x.toFixed(1)},${c2y.toFixed(1)} ${x2.toFixed(1)},${y2.toFixed(1)}`;
  }

  function flowPeerCurve(x, y1, y2, bulge = 46, offset = 0) {
    const bx = x + bulge + offset;
    const my = (y1 + y2) / 2;
    return `M${x.toFixed(1)},${y1.toFixed(1)} C${bx.toFixed(1)},${(y1 + (my - y1) * 0.35).toFixed(1)} ${bx.toFixed(1)},${(y2 - (y2 - my) * 0.35).toFixed(1)} ${x.toFixed(1)},${y2.toFixed(1)}`;
  }

  function workerDoneSet(msgs) {
    const done = new Set();
    const re = /^(?:@[A-Za-z0-9_-]+[\s,:–—-]*)*(?:\*\*|\*|`|_)?\[done\]/i;
    for (const m of msgs) {
      if (m && !isControl(m) && re.test(String(m.text || ''))) done.add(m.agent);
    }
    return done;
  }

  function renderFlow(s, all, { replaying, upto, expandAll, hideInactive }) {
    const container = $('flow-canvas');
    const maneuverEl = $('flow-maneuver');
    if (!container) return;

    const wrap = $('team-canvas-wrap');
    const availW = Math.max((wrap?.clientWidth || 0) - 2, 320);
    const g = buildGraphState(s, all, { replaying, upto, expandAll, hideInactive, width: availW });
    const { nodes, edges, current, curTargets, isCur } = g;

    const coordNode = nodes.find((n) => n.m?.role === 'coordinator' || n.id === 'coordinator') || nodes[0] || null;
    const workerNodes = nodes.filter((n) => n !== coordNode);
    const shownMsgs = replaying ? all.slice(0, upto) : all;
    const doneWorkers = workerDoneSet(shownMsgs);

    // Count posts per member within the shown slice.
    const msgCounts = new Map();
    for (const m of shownMsgs) {
      msgCounts.set(m.agent, (msgCounts.get(m.agent) || 0) + 1);
    }

    // Collapsible completed stack for larger swarms (> 4 workers and >= 2 completed idle workers).
    let visibleWorkers = workerNodes;
    let collapsedWorkers = [];
    if (workerNodes.length > 4 && !state.flowCompletedExpanded) {
      const doneIdle = workerNodes.filter((n) => {
        const m = memberOf(n.id) || n.m;
        const isDone = doneWorkers.has(n.id) || m?.killed;
        const isWorking = m?.status === 'working' && !m?.killed;
        const isHot = current && (n.id === current.agent || curTargets.has(n.id));
        const isSel = state.selectedMember === n.id;
        return isDone && !isWorking && !isHot && !isSel;
      });
      if (doneIdle.length >= 2) {
        const collapsedSet = new Set(doneIdle.map((n) => n.id));
        collapsedWorkers = doneIdle;
        visibleWorkers = workerNodes.filter((n) => !collapsedSet.has(n.id));
      }
    }

    const totalSlots = visibleWorkers.length + (collapsedWorkers.length ? 1 : 0);
    const coordW = 216;
    const coordH = 78;
    const workerW = 236;
    const workerH = 62;
    const stackH = 44;
    const rowGap = 14;
    const padX = 28;
    const padY = 28;

    const rightStackH = visibleWorkers.length * workerH +
      (collapsedWorkers.length ? stackH : 0) +
      Math.max(0, totalSlots - 1) * rowGap;
    const stageH = Math.max(276, rightStackH + padY * 2 + 28);
    const hasPeerEdges = [...edges.keys()].some((k) => {
      const [a, b] = k.split('>');
      return coordNode && a !== coordNode.id && b !== coordNode.id;
    });
    const peerMargin = hasPeerEdges ? 58 : 8;
    const gapX = Math.max(76, Math.min(148, availW - coordW - workerW - peerMargin - padX * 2));
    const contentW = coordW + gapX + workerW + peerMargin;
    const stageW = contentW + padX * 2;
    const startX = padX;

    // Auto-fit the entire Flow stage cleanly inside availW with generous padding (zero right-edge clipping).
    const fitScale = Math.max(0.55, Math.min(1, (availW - 8) / stageW));
    const fitTx = Math.max(4, Math.round((availW - stageW * fitScale) / 2));
    viewport.autoFit = { scale: fitScale, tx: fitTx, ty: 0 };
    if (!viewport.userTransformed) applyAutoFit();

    const coordX = startX;
    const coordY = Math.round((stageH - coordH) / 2);
    const coordPortX = coordX + coordW;
    const coordPortY = coordY + coordH / 2;

    const workerX = coordX + coordW + gapX;
    const workerTop = Math.round((stageH - rightStackH) / 2);

    const workerPorts = new Map();
    visibleWorkers.forEach((n, idx) => {
      const y = workerTop + idx * (workerH + rowGap);
      workerPorts.set(n.id, {
        x: workerX,
        y,
        inX: workerX,
        inY: y + workerH / 2,
        outX: workerX + workerW,
        outY: y + workerH / 2,
      });
    });

    const stackY = workerTop + visibleWorkers.length * (workerH + rowGap);
    const stackInX = workerX;
    const stackInY = stackY + stackH / 2;

    // Overall mission progress for Coordinator card bar.
    const allWorkers = (s.members || []).filter((m) => m.role !== 'coordinator' && !isRoleWorker(m.name));
    const totalW = allWorkers.length;
    const doneW = allWorkers.filter((m) => doneWorkers.has(m.name) || m.killed).length;
    const pct = totalW > 0 ? Math.round((doneW / totalW) * 100) : 0;

    const animateCur = !!current && current.seq !== replay.animatedSeq;
    replay.animatedSeq = current ? current.seq : null;
    const newEdgeKeys = state.newEdgeKeys;
    state.newEdgeKeys = new Set();

    // Build Magpie-inspired multi-strand S-curve flow ribbons + drifting micro-packets.
    let ribbonsSvg = '';
    let packetsSvg = '';
    let pIdx = 0;

    const addPackets = (pathId, isActive) => {
      if (!isActive) return;
      const count = 2;
      for (let i = 0; i < count; i++) {
        const begin = i === 0 ? 'indefinite' : `${(i * 0.24).toFixed(2)}s`;
        const shape = i % 2 === 0
          ? `<rect class="flow-packet" x="-2" y="-2" width="4" height="4" rx="1">`
          : `<circle class="flow-packet" r="2.2">`;
        const closeTag = i % 2 === 0 ? '</rect>' : '</circle>';
        packetsSvg += `${shape}<animateMotion class="dot-anim" dur="0.95s" begin="${begin}" fill="freeze"><mpath href="#${pathId}"/></animateMotion>${closeTag}`;
      }
    };

    // 1. Coordinator <-> Worker S-curve ribbons.
    if (coordNode) {
      for (const n of visibleWorkers) {
        const wp = workerPorts.get(n.id);
        if (!wp) continue;
        const fwdKey = `${coordNode.id}>${n.id}`;
        const revKey = `${n.id}>${coordNode.id}`;
        const fwdCur = isCur(coordNode.id, n.id);
        const revCur = isCur(n.id, coordNode.id);
        const activeCur = fwdCur || revCur;
        const hasTraffic = edges.has(fwdKey) || edges.has(revKey);
        const pulse = replaying ? activeCur && animateCur : (newEdgeKeys.has(fwdKey) || newEdgeKeys.has(revKey));
        const m = memberOf(n.id) || n.m;
        const isWorking = m?.status === 'working' && !m?.killed;
        const cls = [
          'flow-ribbon-group',
          hasTraffic ? 'has-traffic' : '',
          isWorking ? 'is-live' : '',
          activeCur ? 'is-cur' : '',
        ].filter(Boolean).join(' ');

        // 3 ultra-fine parallel strands per channel (center + ±2.4px offset).
        const offsets = [-2.4, 0, 2.4];
        let strands = '';
        let activePathId = '';
        offsets.forEach((off, oi) => {
          const isMain = oi === 1;
          const x1 = revCur ? wp.inX : coordPortX;
          const y1 = revCur ? wp.inY : coordPortY;
          const x2 = revCur ? coordPortX : wp.inX;
          const y2 = revCur ? coordPortY : wp.inY;
          const d = flowSCurve(x1, y1, x2, y2, off * 1.4);
          const pid = isMain && activeCur ? `flow-act-${++pIdx}` : '';
          if (pid) activePathId = pid;
          strands += `<path ${pid ? `id="${pid}"` : ''} class="flow-strand ${isMain ? 'main' : 'sub'}" d="${d}"/>`;
        });
        ribbonsSvg += `<g class="${cls}" data-from="${esc(coordNode.id)}" data-to="${esc(n.id)}">${strands}</g>`;
        if (activePathId && pulse) addPackets(activePathId, true);
      }

      // Ribbon to collapsed completed stack if present.
      if (collapsedWorkers.length) {
        const dMain = flowSCurve(coordPortX, coordPortY, stackInX, stackInY, 0);
        const dSub = flowSCurve(coordPortX, coordPortY, stackInX, stackInY, 3);
        ribbonsSvg += `<g class="flow-ribbon-group collapsed-ribbon" data-from="${esc(coordNode.id)}" data-to="__completed__">` +
          `<path class="flow-strand main" d="${dMain}"/><path class="flow-strand sub" d="${dSub}"/></g>`;
      }
    }

    // 2. Peer-to-peer Worker <-> Worker right-margin curved ribbons.
    const peerSeen = new Set();
    let peerSlot = 0;
    for (const [k] of edges) {
      const [from, to] = k.split('>');
      if (coordNode && (from === coordNode.id || to === coordNode.id)) continue;
      const a = workerPorts.get(from);
      const b = workerPorts.get(to);
      if (!a || !b) continue;
      const pairKey = from < to ? `${from}|${to}` : `${to}|${from}`;
      if (peerSeen.has(pairKey)) continue;
      peerSeen.add(pairKey);

      const fwdCur = isCur(from, to);
      const revCur = isCur(to, from);
      const activeCur = fwdCur || revCur;
      const pulse = replaying ? activeCur && animateCur : (newEdgeKeys.has(`${from}>${to}`) || newEdgeKeys.has(`${to}>${from}`));
      const bulge = 38 + (peerSlot++ % 3) * 14;
      const yStart = revCur ? b.outY : a.outY;
      const yEnd = revCur ? a.outY : b.outY;
      const pid = activeCur ? `flow-peer-${++pIdx}` : '';
      const d1 = flowPeerCurve(a.outX, yStart, yEnd, bulge, 0);
      const d2 = flowPeerCurve(a.outX, yStart, yEnd, bulge, 3.2);
      const cls = ['flow-ribbon-group', 'is-peer', 'has-traffic', activeCur ? 'is-cur' : ''].filter(Boolean).join(' ');
      ribbonsSvg += `<g class="${cls}" data-from="${esc(from)}" data-to="${esc(to)}">` +
        `<path ${pid ? `id="${pid}"` : ''} class="flow-strand main" d="${d1}"/>` +
        `<path class="flow-strand sub" d="${d2}"/></g>`;
      if (pid && pulse) addPackets(pid, true);
    }

    // Helper for card status glyph (micro-spinner if working, checkmark if done, subtle dot otherwise).
    const statusGlyph = (status, isDone) => {
      if (status === 'working') return '<span class="flow-spinner" title="Working" aria-label="Working"></span>';
      if (isDone) return '<span class="flow-check" title="Done" aria-label="Done">✓</span>';
      return `<span class="flow-dot ${esc(status)}" title="${esc(statusLabel(status))}"></span>`;
    };

    // Build Coordinator Hub Card HTML (with original AGY pixel-art Queen Bee + Provider icon on subtitle).
    let cardsHtml = '';
    if (coordNode) {
      const cm = memberOf(coordNode.id) || coordNode.m;
      const cStatus = cm?.killed ? 'killed' : (cm?.status || 'waiting');
      const cProv = classifyProvider(cm?.model, cm?.driver);
      const cModel = formatModelLabel(cm?.model) || 'Coordinator';
      const cHot = current && (coordNode.id === current.agent || curTargets.has(coordNode.id));
      const cSel = state.selectedMember === coordNode.id;
      const cCls = ['flow-card', 'is-coord', cStatus === 'working' ? 'is-working' : '', cHot ? 'hot' : '', cSel ? 'selected' : ''].filter(Boolean).join(' ');
      const cPosts = msgCounts.get(coordNode.id) || 0;
      const cBee = renderBeeAvatar(coordNode.id, cStatus, { small: true });
      cardsHtml += `<div class="${cCls}" data-member="${esc(coordNode.id)}" data-conv="${esc(cm?.conversation_id || '')}" style="left:${coordX}px;top:${coordY}px;width:${coordW}px;height:${coordH}px">` +
        `<div class="flow-card-body">` +
        `${cBee}` +
        `<div class="flow-card-info">` +
        `<div class="flow-card-top">` +
        `<span class="flow-name">${esc(coordNode.id)}</span>` +
        `${statusGlyph(cStatus, false)}` +
        `<span class="flow-count">${plural(cPosts, 'msg')}</span>` +
        `</div>` +
        `<div class="flow-sub"><span class="flow-prov-icon">${providerIconSvg(cProv.cls, 12)}</span><span class="flow-sub-text">${esc(cModel)}</span></div>` +
        `<div class="flow-prog-row">` +
        `<div class="flow-prog-track"><div class="flow-prog-fill" style="width:${pct}%"></div></div>` +
        `<span class="flow-prog-label">${doneW}/${totalW}</span>` +
        `</div>` +
        `</div>` +
        `</div>` +
        `<span class="flow-port out" aria-hidden="true"></span>` +
        `</div>`;
    }

    // Build Worker Cards HTML (with original AGY pixel-art Bee + Provider icon on subtitle).
    for (const n of visibleWorkers) {
      const wp = workerPorts.get(n.id);
      if (!wp) continue;
      const m = memberOf(n.id) || n.m;
      const status = m?.killed ? 'killed' : (m?.status || 'waiting');
      const isDone = doneWorkers.has(n.id);
      const prov = classifyProvider(m?.model, m?.driver);
      const subText = (m?.activity && status === 'working') ? m.activity : formatModelLabel(m?.model);
      const hot = current && (n.id === current.agent || curTargets.has(n.id));
      const sel = state.selectedMember === n.id;
      const posts = msgCounts.get(n.id) || 0;
      const hasPeer = hasPeerEdges && [...edges.keys()].some((k) => {
        const [a, b] = k.split('>');
        return coordNode && a !== coordNode.id && b !== coordNode.id && (a === n.id || b === n.id);
      });
      const cls = [
        'flow-card',
        'is-worker',
        status === 'working' ? 'is-working' : '',
        isDone ? 'is-done' : '',
        status === 'killed' ? 'is-killed' : '',
        hot ? 'hot' : '',
        sel ? 'selected' : '',
      ].filter(Boolean).join(' ');
      const wBee = renderBeeAvatar(n.id, status, { small: true });
      cardsHtml += `<div class="${cls}" data-member="${esc(n.id)}" data-conv="${esc(m?.conversation_id || '')}" style="left:${wp.x}px;top:${wp.y}px;width:${workerW}px;height:${workerH}px">` +
        `<span class="flow-port in" aria-hidden="true"></span>` +
        `<div class="flow-card-body">` +
        `${wBee}` +
        `<div class="flow-card-info">` +
        `<div class="flow-card-top">` +
        `<span class="flow-name">${esc(n.id)}</span>` +
        `${statusGlyph(status, isDone)}` +
        `<span class="flow-count">${plural(posts, 'msg')}</span>` +
        `</div>` +
        (subText ? `<div class="flow-sub" title="${esc(subText)}"><span class="flow-prov-icon">${providerIconSvg(prov.cls, 12)}</span><span class="flow-sub-text">${esc(subText)}</span></div>` : '') +
        `</div>` +
        `</div>` +
        (hasPeer ? '<span class="flow-port peer" aria-hidden="true"></span>' : '') +
        `</div>`;
    }

    // Collapsible Completed Stack card (T3-style stacked card pill).
    if (collapsedWorkers.length) {
      cardsHtml += `<button type="button" class="flow-stack-card" data-flow-expand-completed style="left:${workerX}px;top:${stackY}px;width:${workerW}px;height:${stackH}px" title="Expand ${collapsedWorkers.length} completed workers">` +
        `<span class="flow-port in" aria-hidden="true"></span>` +
        `<span class="flow-check">✓</span>` +
        `<span class="flow-stack-label">${collapsedWorkers.length} completed</span>` +
        `<span class="flow-stack-chevron">▾</span>` +
        `</button>`;
    } else if (workerNodes.length > 4 && state.flowCompletedExpanded) {
      cardsHtml += `<button type="button" class="flow-collapse-btn" data-flow-expand-completed style="left:${workerX}px;top:${stackY + 4}px">Collapse completed ▴</button>`;
    }

    container.innerHTML = `<div class="flow-stage" style="width:${stageW}px;height:${stageH}px">` +
      `<svg class="flow-svg" width="${stageW}" height="${stageH}" viewBox="0 0 ${stageW} ${stageH}" aria-hidden="true"><g class="flow-ribbons">${ribbonsSvg}</g><g class="flow-packets">${packetsSvg}</g></svg>` +
      `${cardsHtml}` +
      `</div>`;

    container.querySelectorAll('.dot-anim').forEach((a) => a.beginElement?.());
    applyGraphHighlight(state.hoveredMember || state.selectedMember);

    // Quiet minimal maneuver caption.
    const capMsg = current || (all.length ? all[all.length - 1] : null);
    if (maneuverEl) {
      if (capMsg) {
        const tgts = [...(capMsg.mentions || [])].filter((x) => x !== capMsg.agent);
        const toLabel = tgts.length ? tgts.map((x) => `@${x}`).join(', ') : (capMsg.all ? '@all' : '');
        const isDoneMsg = /^(?:@[A-Za-z0-9_-]+[\s,:–—-]*)*(?:\*\*|\*|`|_)?\[done\]/i.test(String(capMsg.text || ''));
        maneuverEl.classList.remove('hidden');
        maneuverEl.innerHTML = `<button type="button" class="ops-maneuver-btn" data-seq-ref="${capMsg.seq}" title="Jump to #${capMsg.seq} in Board">` +
          `<span class="ops-mv-seq">#${capMsg.seq}</span>` +
          `<span class="ops-mv-from">${esc(capMsg.agent)}</span>` +
          (toLabel ? `<span class="ops-mv-arrow">→</span><span class="ops-mv-to">${esc(toLabel)}</span>` : '') +
          (isDoneMsg ? '<span class="msg-tag msg-tag-done">✓ Done</span>' : '') +
          `</button>`;
      } else {
        maneuverEl.classList.add('hidden');
        maneuverEl.innerHTML = '';
      }
    }

    renderReplayBar(all, upto, current);
  }

  function renderGraph() {
    const s = state.snap;
    if (!s) return;
    const view = state.graphView || 'flow';
    const flowOn = view === 'flow';
    const hiveOn = view === 'hive' && !!window.SwarmHive?.map;
    const mentionsOn = !flowOn && !hiveOn;

    $('tab-team').classList.toggle('flow-on', flowOn);
    $('tab-team').classList.toggle('hive-on', hiveOn);
    $('tab-team').classList.toggle('mentions-on', mentionsOn);
    if ($('flow-canvas')) $('flow-canvas').hidden = !flowOn;
    if ($('flow-maneuver') && !flowOn) $('flow-maneuver').classList.add('hidden');
    $('hive').hidden = !hiveOn;
    $('graph').style.display = mentionsOn ? '' : 'none';

    document.querySelectorAll('.gview-btn').forEach((b) => {
      const on = b.dataset.gview === (flowOn ? 'flow' : hiveOn ? 'hive' : 'mentions');
      b.classList.toggle('on', on);
      b.setAttribute('aria-pressed', String(on));
    });
    const all = graphMsgs();
    const replaying = replay.idx !== null;
    if (replaying && state.messagesOffset === 0 && replay.idx > all.length) replay.idx = all.length;
    const upto = replaying ? Math.min(replay.idx, all.length) : all.length;
    if (state.tab === 'team' && (!hiveOn || replaying) &&
        state.messagesOffset > 0 && !state.historyInFlight && !state.historyQueued && !state.historyError) {
      void ensureFullHistory();
    }
    if (flowOn) {
      const expandAll = $('g-all')?.checked || false;
      const hideInactive = $('g-hide-inactive')?.checked || false;
      renderFlow(s, all, { replaying, upto, expandAll, hideInactive });
      return;
    }
    if (hiveOn) {
      const cur = replaying && upto > 0 ? all[upto - 1] : null;
      window.SwarmHive.map(s, $('hive'), { seq: replaying ? (cur ? cur.seq : 0) : null });
      renderReplayBar(all, upto, cur);
      return;
    }
    const svg = $('graph');
    const width = Math.max(svg.clientWidth || 0, 320);
    const expandAll = $('g-all').checked;
    const hideInactive = $('g-hide-inactive')?.checked || false;
    const g = buildGraphState(s, all, { replaying, upto, expandAll, hideInactive, width });
    const { nodes, pos, height, edges, unaddressed, broadcasts, current, curTargets, max, isActive, isCur } = g;

    svg.setAttribute('viewBox', `0 0 ${width} ${height}`);
    svg.style.height = `${height}px`;

    // renderGraph rebuilds the SVG on every snapshot change (member
    // transcripts change it every poll while members work), on resize and on
    // tab switches, so an animation emitted on every render replays over and
    // over. Each one plays once, for the message that caused it: the current
    // replay message's dot and pulse only the first time that message is
    // shown (stepping away and back plays them again), and live pulses for
    // new posts only in the first render after they arrive.
    const animateCur = !!current && current.seq !== replay.animatedSeq;
    replay.animatedSeq = current ? current.seq : null;
    const newEdgeKeys = state.newEdgeKeys;
    state.newEdgeKeys = new Set();

    let edgesSvg = '', countsSvg = '', dots = '', curIdx = 0;
    let hadPulse = false;
    for (const [k, e] of edges) {
      const [from, to] = k.split('>');
      const a = pos.get(from), b = pos.get(to);
      if (!a || !b) continue;
      const n = e.direct + e.viaAll;
      const { d, mx, my, end } = edgeGeom(a, b);
      const w = 1 + (3 * n) / max;
      const cur = isCur(from, to);
      const pulse = replaying ? cur && animateCur : newEdgeKeys.has(k);
      if (pulse) hadPulse = true;
      const id = cur ? `cur-edge-${curIdx++}` : '';
      edgesSvg += `<path ${id ? `id="${id}"` : ''} class="edge ${e.direct ? '' : 'via-all'} ${pulse ? 'pulse' : ''} ${cur ? 'cur' : ''} ${replaying && !cur ? 'past' : ''}" data-from="${esc(from)}" data-to="${esc(to)}" d="${d}" ` +
        `stroke-width="${w.toFixed(2)}" marker-end="url(#arrow)"><title>${esc(from)} → ${esc(to)}: ${e.direct} direct` +
        `${e.viaAll ? `, ${e.viaAll} via @all` : ''}</title></path>`;
      if (n > 1) countsSvg += `<text class="count" x="${mx}" y="${my + 3}" text-anchor="middle">${n}</text>`;
      if (id && animateCur) {
        dots += `<circle class="msg-dot" r="4.5"><animateMotion class="dot-anim" dur="0.9s" begin="indefinite" fill="freeze"><mpath href="#${id}"/></animateMotion></circle>`;
      } else if (id) {
        // Already played: rest where the animation froze, at the arrowhead.
        dots += `<circle class="msg-dot" r="4.5" cx="${end.x}" cy="${end.y}"/>`;
      }
    }
    state.graphHasPulse = hadPulse;
    const defs = '<marker id="arrow" viewBox="0 0 10 10" refX="8.5" refY="5" markerUnits="userSpaceOnUse" markerWidth="8" markerHeight="8" orient="auto-start-reverse">' +
        '<path class="arrowhead" d="M1,1.2 L9,5 L1,8.8 Q2.6,5 1,1.2 z"/></marker>';
    let nodesSvg = '';
    for (const n of nodes) {
      const p = pos.get(n.id);
      if (n.m) n.m = memberOf(n.id) || n.m;
      const status = n.m?.status || '';
      // Each member is its bee (hive.js), with the status dot at the bee's shoulder.
      const beeSrc = window.SwarmHive?.beeSrc ? window.SwarmHive.beeSrc(n.id) : '';
      const beeX = p.x - p.w / 2 + 8;
      const dotX = beeSrc ? beeX + 22 : p.x - p.w / 2 + 14;  // status dot centre x
      const dotY = beeSrc ? p.y - 7 : p.y;
      const labelX = beeSrc ? beeX + 28 : status ? dotX + 9 : p.x - p.w / 2 + 12;
      const maxChars = Math.max(4, Math.floor((p.x + p.w / 2 - 10 - labelX) / 6.8));
      const label = n.id.length > maxChars ? n.id.slice(0, maxChars - 1) + '…' : n.id;
      const hot = current && (n.id === current.agent || curTargets.has(n.id));
      const ring = unaddressed.get(n.id);
      const bcast = expandAll ? 0 : broadcasts.get(n.id) || 0;
      const bw = 30 + 6 * String(bcast).length;  // "@all N" pill at 9px semibold
      const tip = n.m
        ? `${n.id} · ${n.m.role}${n.m.model ? ' · ' + n.m.model : ''} · ${statusLabel(status)} · ${n.m.steps || 0} steps · ${n.m.posts} posts · ${n.m.unread} unread${ring ? ` · ${ring} unaddressed` : ''}${broadcasts.get(n.id) ? ` · ${broadcasts.get(n.id)} @all` : ''}${n.m.activity && status === 'working' ? `\n${n.m.activity}` : ''}${n.m.owner ? `\non ${n.m.owner.label}` : ''}${n.m.conversation_id && n.m.local !== false && canOpenConversation() ? '\nClick to open conversation' : ''}`
        : `${n.id} (not on the roster)`;
      const cls = ['node', isActive(n.id) ? '' : 'inactive', hot ? 'hot' : '', status === 'killed' ? 'killed' : '', n.m ? '' : 'outsider', state.selectedMember === n.id ? 'selected' : ''].filter(Boolean).join(' ');
      nodesSvg += `<g class="${cls}" data-member="${esc(n.id)}" data-conv="${esc(n.m?.conversation_id || '')}">` +
        `<title>${esc(tip)}</title>` +
        (ring ? `<rect class="ring" x="${p.x - p.w / 2 - 4}" y="${p.y - p.h / 2 - 4}" width="${p.w + 8}" height="${p.h + 8}" rx="${p.h / 2 + 4}"/>` : '') +
        `<rect class="node-box" x="${p.x - p.w / 2}" y="${p.y - p.h / 2}" width="${p.w}" height="${p.h}" rx="${p.h / 2}"/>` +
        (beeSrc ? `<image class="node-bee" href="${beeSrc}" x="${beeX}" y="${p.y - 9}" width="22" height="18"/>` : '') +
        (status ? `<circle class="status-dot ${esc(status)}" cx="${dotX}" cy="${dotY}" r="${beeSrc ? 3 : 3.25}"/>` : '') +
        `<text class="node-label" x="${labelX}" y="${p.y + 4}">${esc(label)}</text>` +
        (bcast ? `<g class="bcast"><rect x="${p.x + p.w / 2 - bw + 6}" y="${p.y - p.h / 2 - 7}" width="${bw}" height="14" rx="7"/>` +
          `<text x="${p.x + p.w / 2 - bw / 2 + 6}" y="${p.y - p.h / 2 + 3}" text-anchor="middle">@all ${bcast}</text></g>` : '') +
        `</g>`;
    }
    svg.innerHTML = `<defs>${defs}</defs>${edgesSvg}${nodesSvg}${countsSvg}${dots}`;
    // SVG animations inserted via innerHTML start on the document clock (long past),
    // so trigger the travelling dots explicitly.
    svg.querySelectorAll('.dot-anim').forEach((a) => a.beginElement?.());
    applyGraphHighlight(state.hoveredMember || state.selectedMember);
    renderReplayBar(all, upto, current);
  }

  function renderReplayBar(all, upto, current) {
    const total = replay.idx === null ? totalGraphCount() : all.length;
    const shownUpto = replay.idx === null ? total : upto;
    const slider = $('replay-slider');
    slider.max = String(total);
    slider.value = String(shownUpto);
    slider.style.setProperty('--pct', `${total ? (100 * shownUpto) / total : 100}%`);
    const play = $('replay-play');
    const playIcon = replay.playing ? 'pause' : 'play';
    if (play.dataset.icon !== playIcon) {
      play.innerHTML = ICON[playIcon];
      play.dataset.icon = playIcon;
      play.setAttribute('aria-label', replay.playing ? 'Pause replay' : 'Play replay');
    }
    const liveBtn = $('replay-live');
    liveBtn.classList.toggle('on', replay.idx === null);
    liveBtn.setAttribute('aria-pressed', String(replay.idx === null));
    $('replay-start').disabled = replay.idx === 0;
    $('replay-back').disabled = shownUpto <= 0;
    $('replay-fwd').disabled = replay.idx === null || shownUpto >= total;
    const t0 = replay.idx === null && state.messagesOffset > 0 && Number.isFinite(state.firstPostTs)
      ? state.firstPostTs
      : (all.length ? msgMs(all[0]) : 0);
    const label = $('replay-label');
    if (replay.idx === null) {
      label.innerHTML = `<b>${plural(total, 'post')}</b>` + (total > 1 && all.length ? ` over ${esc(fmtDur(msgMs(all[all.length - 1]) - t0))}` : '');
    } else {
      label.innerHTML = `<b>${upto}</b> of ${all.length}` + (current ? ` · #${current.seq} at ${esc(fmtClock(msgMs(current)))} (+${esc(fmtDur(msgMs(current) - t0))})` : '');
    }
    const cap = $('replay-caption');
    if (!current) {
      cap.classList.add('hidden');
      cap.innerHTML = '';
      replay.lastCaptionSeq = null;
      return;
    }
    cap.classList.remove('hidden');
    const changed = replay.lastCaptionSeq !== current.seq;
    replay.lastCaptionSeq = current.seq;
    const curMem = memberOf(current.agent);
    const curBee = renderBeeAvatar(current.agent, curMem?.status, { small: true });
    const curTargets = [...(current.mentions || [])].filter((n) => n !== current.agent);
    const curPills = curTargets.map((t) => {
      const mc = memberColor(t);
      return `<button type="button" class="to-pill" style="--mc:${esc(mc)}" data-mention-filter="${esc(t)}">@${esc(t)}</button>`;
    });
    if (current.all) curPills.push('<span class="to-pill is-all">@all</span>');
    let capBody = curTargets.length || current.all ? stripLeadingMentions(current.text) : current.text;
    const leadTag = String(capBody || '').match(/^\s*(?:\*\*|\*|`|_)?\[(done|stall)\](?:\*\*|\*|`|_)?(?:\s*[:–—-]?\s*|$)/i);
    if (leadTag) {
      curPills.push(leadTag[1].toLowerCase() === 'done'
        ? '<span class="msg-tag msg-tag-done">✓ Done</span>'
        : '<span class="msg-tag msg-tag-stall">Stall</span>');
      capBody = capBody.slice(leadTag[0].length);
    }
    const pillsHtml = curPills.length ? `<span class="replay-cap-pills">${curPills.join('')}</span>` : '';
    cap.innerHTML = `<div class="replay-cap-inner${changed ? ' is-enter' : ''}">` +
      `<div class="replay-cap-head">` +
      `${curBee}` +
      `<span class="replay-cap-who"><span class="msg-author">${esc(current.agent)}</span>${pillsHtml}</span>` +
      `<span class="replay-cap-right"><button type="button" class="chat-seq-chip" data-seq-ref="${current.seq}">#${current.seq}</button><span class="ts" title="${esc(`#${current.seq} · ${fmtFull(msgMs(current))}`)}">${esc(fmtClock(msgMs(current)))}</span></span>` +
      `</div>` +
      `<div class="msg-body md open">${md(capBody)}</div>` +
      `</div>`;
    sizeReplayCaption();
  }

  // Lets the replay caption's body grow to the bottom of the pane (less the
  // caption's and .main's bottom padding) before it scrolls. Measured from the
  // top of the document, so the room does not depend on the scroll position.
  function sizeReplayCaption() {
    const cap = $('replay-caption');
    const body = cap.querySelector('.msg-body');
    if (!body) return;
    const capPad = parseFloat(getComputedStyle(cap).paddingBottom) || 0;
    const mainPad = parseFloat(getComputedStyle(document.querySelector('.main')).paddingBottom) || 0;
    const top = body.getBoundingClientRect().top + window.scrollY;
    cap.style.setProperty('--caption-room', `${Math.floor(window.innerHeight - top - capPad - mainPad)}px`);
  }

  function replayDelay(all, idx) {
    const speed = parseFloat($('replay-speed').value) || 1;
    if ($('replay-timing').value === 'even' || idx <= 0 || idx >= all.length)
      return 1400 / speed;
    // Real-time, compressed: 1 minute of wall time = 1 second at 1x, clamped.
    const gap = msgMs(all[idx]) - msgMs(all[idx - 1]);
    return Math.min(4000, Math.max(250, (gap || 0) / 60 / speed));
  }

  function replayStop() {
    replay.playing = false;
    replay.autoPlaying = false;
    clearTimeout(replay.timer);
    replay.timer = null;
  }

  function replayTick() {
    const all = graphMsgs();
    if (replay.idx === null || replay.idx >= all.length) {
      const wasAuto = replay.autoPlaying;
      replayStop();
      if (wasAuto) replay.idx = null;
      renderGraph();
      return;
    }
    replay.idx += 1;
    renderGraph();
    if (replay.idx >= all.length) {
      const wasAuto = replay.autoPlaying;
      replay.playing = false;
      clearTimeout(replay.timer);
      replay.timer = null;
      if (wasAuto) {
        replay.timer = setTimeout(() => {
          if (!replay.autoPlaying) return;
          replay.autoPlaying = false;
          replay.idx = null;
          renderGraph();
        }, 900);
      } else {
        renderGraph();
      }
      return;
    }
    const baseDelay = replayDelay(all, replay.idx);
    const delay = replay.autoPlaying ? Math.min(baseDelay, 650) : baseDelay;
    replay.timer = setTimeout(replayTick, delay);
  }

  function replaySeek(idx) {
    cancelAutoPlay();
    replayStop();
    if (state.messagesOffset > 0) {
      state.pendingReplay = { idx: Math.max(0, idx) };
      void ensureFullHistory({ userAction: true });
      return;
    }
    state.pendingReplay = null;
    replay.idx = Math.max(0, Math.min(idx, graphMsgs().length));
    renderGraph();
  }

  function replayToggle() {
    cancelAutoPlay();
    if (replay.playing) {
      replayStop();
      renderGraph();
      return;
    }
    if (state.messagesOffset > 0) {
      state.pendingReplay = { play: true };
      void ensureFullHistory({ userAction: true });
      return;
    }
    state.pendingReplay = null;
    const n = graphMsgs().length;
    if (!n) return;
    if (replay.idx === null || replay.idx >= n) replay.idx = 0;
    replay.playing = true;
    replay.timer = setTimeout(replayTick, 300);
    renderGraph();
  }

  function replayLive() {
    cancelAutoPlay();
    replayStop();
    state.pendingReplay = null;
    replay.idx = null;
    renderGraph();
  }

  // ---------- graph GIF export ----------
  let exportingGif = false;
  let activeGifModalUrl = null;

  function isDownloadSandboxed() {
    if (window.self === window.top) return false;
    // Walk accessible same-origin ancestor frames; any cross-origin boundary or
    // sandboxed frame omitting allow-downloads blocks programmatic <a download>.
    let cur = window;
    while (cur !== cur.parent) {
      try {
        const fe = cur.frameElement;
        if (!fe) return true;
        if (fe.hasAttribute('sandbox') && !fe.sandbox?.contains('allow-downloads')) {
          return true;
        }
        cur = cur.parent;
      } catch {
        return true;
      }
    }
    return false;
  }

  function closeGifModal() {
    const modal = $('gif-modal');
    if (modal) modal.classList.add('hidden');
    const img = $('gif-modal-img');
    if (img) img.removeAttribute('src');
    const open = $('gif-modal-open');
    if (open) open.removeAttribute('href');
    if (activeGifModalUrl) {
      try { URL.revokeObjectURL(activeGifModalUrl); } catch {}
      activeGifModalUrl = null;
    }
  }

  function showGifModal(blob, filename, title, metaText) {
    closeGifModal();
    const url = URL.createObjectURL(blob);
    activeGifModalUrl = url;
    const modal = $('gif-modal');
    if (!modal) {
      URL.revokeObjectURL(url);
      activeGifModalUrl = null;
      return false;
    }
    const titleEl = $('gif-modal-title');
    if (titleEl) titleEl.textContent = filename;
    const metaEl = $('gif-modal-meta');
    if (metaEl) metaEl.textContent = metaText;
    const img = $('gif-modal-img');
    if (img) {
      img.src = url;
      img.alt = `${title} graph replay`;
    }
    const open = $('gif-modal-open');
    if (open) open.href = url;
    modal.classList.remove('hidden');
    $('gif-modal-close')?.focus();
    return true;
  }

  function resolveGraphTheme() {
    const probe = document.createElement('span');
    probe.style.cssText = 'position:absolute;visibility:hidden;pointer-events:none';
    document.documentElement.appendChild(probe);
    const read = (expr, fallback) => {
      probe.style.color = '';
      probe.style.color = expr;
      return getComputedStyle(probe).color || fallback;
    };
    const fallbackFont = 'system-ui, -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif';
    probe.style.fontFamily = `var(--sw-font, ${fallbackFont})`;
    const computedFont = getComputedStyle(probe).fontFamily;
    const font = computedFont && !computedFont.includes('var(') ? computedFont : fallbackFont;
    const theme = {
      bg: read('var(--sw-bg, #f7f7f8)', '#f7f7f8'),
      fg: read('var(--sw-fg, #1d1f21)', '#1d1f21'),
      fg2: read('var(--sw-fg-2, #3d4348)', '#3d4348'),
      muted: read('var(--sw-fg-muted, #5d676f)', '#5d676f'),
      faint: read('var(--sw-fg-faint, #9da5ab)', '#9da5ab'),
      fill: read('var(--sw-fill, rgba(29,31,33,0.06))', 'rgba(29,31,33,0.06)'),
      line: read('var(--sw-line, rgba(29,31,33,0.08))', 'rgba(29,31,33,0.08)'),
      track: read('color-mix(in srgb, var(--sw-fg, #1d1f21) 12%, transparent)', 'rgba(29,31,33,0.12)'),
      success: read('var(--sw-success, #63984f)', '#63984f'),
      nodeBorder: read('color-mix(in srgb, var(--sw-fg, #1d1f21) 22%, transparent)', 'rgba(29,31,33,0.22)'),
      ringStroke: read('color-mix(in srgb, var(--sw-fg, #1d1f21) 30%, transparent)', 'rgba(29,31,33,0.30)'),
      bcastBorder: read('color-mix(in srgb, var(--sw-fg, #1d1f21) 18%, transparent)', 'rgba(29,31,33,0.18)'),
      arrow: read('color-mix(in srgb, var(--sw-fg, #1d1f21) 45%, transparent)', 'rgba(29,31,33,0.45)'),
      font,
    };
    probe.remove();
    return theme;
  }

  function roundRectPath(ctx, x, y, w, h, r) {
    const rad = Math.min(r, w / 2, h / 2);
    ctx.beginPath();
    ctx.moveTo(x + rad, y);
    ctx.arcTo(x + w, y, x + w, y + h, rad);
    ctx.arcTo(x + w, y + h, x, y + h, rad);
    ctx.arcTo(x, y + h, x, y, rad);
    ctx.arcTo(x, y, x + w, y, rad);
    ctx.closePath();
  }

  function fitCanvasText(ctx, text, maxW) {
    const s = String(text || '');
    if (maxW <= 0) return '';
    if (ctx.measureText(s).width <= maxW) return s;
    const ell = '…';
    const ellW = ctx.measureText(ell).width;
    let lo = 0, hi = s.length;
    while (lo < hi) {
      const mid = (lo + hi + 1) >>> 1;
      if (ctx.measureText(s.slice(0, mid)).width + ellW <= maxW) lo = mid;
      else hi = mid - 1;
    }
    return lo > 0 ? s.slice(0, lo) + ell : '';
  }

  function formatGifRecipients(m, roster = members()) {
    const names = collapseRecipientGroups((m.mentions || []).filter((n) => n !== m.agent), roster);
    const parts = names.map((n) => `@${n}`);
    for (const c of m.channel_mentions || []) parts.push(`@#${c}`);
    if (m.all) parts.push('@all');
    return parts.join(' ');
  }

  function snippetOfPost(m) {
    const hasTargets = ((m.mentions || []).some((n) => n !== m.agent)) || m.all;
    const raw = hasTargets ? stripLeadingMentions(m.text) : String(m.text || '');
    return raw.replace(/\s+/g, ' ').trim();
  }

  function drawGraphFrame(ctx, {
    width, height, headerH, footerH, graphOffsetY, scale,
    theme, title, g, roster, expandAll, totalPosts, memberCount, totalDurMs,
    dotT, stepLabel, isOverview,
  }) {
    ctx.save();
    ctx.scale(scale, scale);

    // Solid themed background.
    ctx.fillStyle = theme.bg;
    ctx.fillRect(0, 0, width, height);

    // Header bar: swarm title + step counter.
    const padX = 16;
    ctx.font = `500 11px ${theme.font}`;
    ctx.textBaseline = 'middle';
    ctx.textAlign = 'right';
    ctx.fillStyle = theme.muted;
    const stepW = ctx.measureText(stepLabel).width;
    ctx.fillText(stepLabel, width - padX, headerH / 2);

    ctx.font = `600 13px ${theme.font}`;
    ctx.textAlign = 'left';
    ctx.fillStyle = theme.fg;
    const maxTitleW = Math.max(40, width - padX * 2 - stepW - 14);
    ctx.fillText(fitCanvasText(ctx, title, maxTitleW), padX, headerH / 2);

    ctx.strokeStyle = theme.line;
    ctx.lineWidth = 1;
    ctx.beginPath();
    ctx.moveTo(0, headerH - 0.5);
    ctx.lineTo(width, headerH - 0.5);
    ctx.stroke();

    // Graph area.
    ctx.save();
    ctx.translate(0, graphOffsetY);
    const { nodes, pos, edges, unaddressed, broadcasts, current, curTargets, max, isActive, isCur, replaying } = g;

    // 1. Edges + arrowheads (and collect edge counts & travelling dots).
    const countLabels = [];
    const movingDots = [];
    for (const [k, e] of edges) {
      const [from, to] = k.split('>');
      const a = pos.get(from), b = pos.get(to);
      if (!a || !b) continue;
      const n = e.direct + e.viaAll;
      const geom = edgeGeom(a, b);
      const w = 1 + (3 * n) / max;
      const cur = isCur(from, to);

      ctx.save();
      ctx.beginPath();
      ctx.moveTo(geom.start.x, geom.start.y);
      ctx.quadraticCurveTo(geom.mx, geom.my, geom.end.x, geom.end.y);
      ctx.strokeStyle = theme.fg;
      ctx.lineWidth = w;
      ctx.lineCap = 'round';
      if (!e.direct) ctx.setLineDash([4, 4]);
      ctx.globalAlpha = cur ? 0.85 : (replaying ? 0.12 : (e.direct ? 0.28 : 0.18));
      ctx.stroke();
      ctx.restore();

      // Arrowhead matching <marker id="arrow">.
      const ang = Math.atan2(geom.end.y - geom.my, geom.end.x - geom.mx);
      ctx.save();
      ctx.translate(geom.end.x, geom.end.y);
      ctx.rotate(ang);
      ctx.beginPath();
      ctx.moveTo(-6, -3.04);
      ctx.lineTo(0.4, 0);
      ctx.lineTo(-6, 3.04);
      ctx.quadraticCurveTo(-4.72, 0, -6, -3.04);
      ctx.closePath();
      if (cur) {
        ctx.fillStyle = theme.fg;
        ctx.globalAlpha = 0.85;
      } else {
        ctx.fillStyle = theme.arrow;
        ctx.globalAlpha = replaying ? 0.4 : 1;
      }
      ctx.fill();
      ctx.restore();

      if (n > 1) countLabels.push({ x: geom.mx, y: geom.my, text: String(n) });
      if (cur && dotT !== null) movingDots.push(geom);
    }

    // 2. Nodes.
    for (const n of nodes) {
      const p = pos.get(n.id);
      const status = n.m?.status || '';
      const dotX = p.x - p.w / 2 + 14;
      const labelX = status ? dotX + 9 : p.x - p.w / 2 + 12;
      const maxChars = Math.max(4, Math.floor((p.x + p.w / 2 - 10 - labelX) / 6.8));
      const label = n.id.length > maxChars ? n.id.slice(0, maxChars - 1) + '…' : n.id;
      const hot = !!current && (n.id === current.agent || curTargets.has(n.id));
      const ring = unaddressed.get(n.id);
      const bcast = expandAll ? 0 : broadcasts.get(n.id) || 0;
      const killed = status === 'killed';
      const outsider = !n.m;

      ctx.save();
      if (!isActive(n.id)) ctx.globalAlpha = 0.2;

      if (ring) {
        ctx.save();
        roundRectPath(ctx, p.x - p.w / 2 - 4, p.y - p.h / 2 - 4, p.w + 8, p.h + 8, p.h / 2 + 4);
        ctx.strokeStyle = theme.ringStroke;
        ctx.lineWidth = 1;
        ctx.setLineDash([2, 2.5]);
        ctx.stroke();
        ctx.restore();
      }

      roundRectPath(ctx, p.x - p.w / 2, p.y - p.h / 2, p.w, p.h, p.h / 2);
      ctx.fillStyle = theme.bg;
      ctx.fill();
      if (hot) {
        ctx.fillStyle = theme.fill;
        ctx.fill();
      }
      ctx.save();
      ctx.strokeStyle = hot ? theme.fg : theme.nodeBorder;
      ctx.lineWidth = hot ? 1.5 : 1;
      if (outsider) ctx.setLineDash([3, 2]);
      else if (killed) ctx.setLineDash([2, 2]);
      ctx.stroke();
      ctx.restore();

      if (status) {
        ctx.beginPath();
        ctx.arc(dotX, p.y, 3.25, 0, Math.PI * 2);
        if (status === 'working') {
          ctx.fillStyle = theme.success;
          ctx.fill();
        } else if (status === 'waiting') {
          ctx.strokeStyle = theme.faint;
          ctx.lineWidth = 1.5;
          ctx.stroke();
        } else if (status === 'killed') {
          ctx.fillStyle = theme.faint;
          ctx.fill();
        }
      }

      ctx.font = `500 12px ${theme.font}`;
      ctx.textAlign = 'left';
      ctx.textBaseline = 'middle';
      ctx.fillStyle = killed ? theme.muted : theme.fg;
      ctx.fillText(label, labelX, p.y + 0.5);
      if (killed) {
        const tw = ctx.measureText(label).width;
        ctx.strokeStyle = theme.muted;
        ctx.lineWidth = 1;
        ctx.beginPath();
        ctx.moveTo(labelX, p.y + 0.5);
        ctx.lineTo(labelX + tw, p.y + 0.5);
        ctx.stroke();
      }

      if (bcast) {
        const bw = 30 + 6 * String(bcast).length;
        const bx = p.x + p.w / 2 - bw + 6;
        const by = p.y - p.h / 2 - 7;
        roundRectPath(ctx, bx, by, bw, 14, 7);
        ctx.fillStyle = theme.bg;
        ctx.fill();
        ctx.strokeStyle = theme.bcastBorder;
        ctx.lineWidth = 1;
        ctx.stroke();
        ctx.font = `600 9px ${theme.font}`;
        ctx.textAlign = 'center';
        ctx.textBaseline = 'middle';
        ctx.fillStyle = theme.muted;
        ctx.fillText(`@all ${bcast}`, bx + bw / 2, by + 7.5);
      }

      ctx.restore();
    }

    // 3. Edge counts with background halo.
    if (countLabels.length) {
      ctx.font = `500 10px ${theme.font}`;
      ctx.textAlign = 'center';
      ctx.textBaseline = 'middle';
      ctx.lineWidth = 4;
      ctx.lineJoin = 'round';
      ctx.strokeStyle = theme.bg;
      ctx.fillStyle = theme.muted;
      for (const c of countLabels) {
        ctx.strokeText(c.text, c.x, c.y + 0.5);
        ctx.fillText(c.text, c.x, c.y + 0.5);
      }
    }

    // 4. Travelling message dots along current edges.
    for (const geom of movingDots) {
      const t = dotT;
      const u = 1 - t;
      const dx = u * u * geom.start.x + 2 * u * t * geom.mx + t * t * geom.end.x;
      const dy = u * u * geom.start.y + 2 * u * t * geom.my + t * t * geom.end.y;
      if (t < 1) {
        ctx.save();
        ctx.beginPath();
        ctx.arc(dx, dy, 7.5, 0, Math.PI * 2);
        ctx.fillStyle = theme.fg;
        ctx.globalAlpha = 0.16;
        ctx.fill();
        ctx.restore();
      }
      ctx.beginPath();
      ctx.arc(dx, dy, 4.5, 0, Math.PI * 2);
      ctx.fillStyle = theme.fg;
      ctx.fill();
      ctx.strokeStyle = theme.bg;
      ctx.lineWidth = 2;
      ctx.stroke();
    }
    ctx.restore();

    // Footer bar: progress strip + single-line post caption.
    const footY = height - footerH;
    const pct = totalPosts > 0 ? Math.min(1, g.upto / totalPosts) : (isOverview ? 1 : 0);
    ctx.fillStyle = theme.track;
    ctx.fillRect(0, footY, width, 2);
    if (pct > 0) {
      ctx.fillStyle = theme.fg2;
      ctx.fillRect(0, footY, Math.round(width * pct), 2);
    }

    const capY = footY + 2 + (footerH - 2) / 2;
    ctx.textBaseline = 'middle';
    ctx.textAlign = 'left';
    let x = padX;
    const maxRight = width - padX;
    if (current) {
      const sender = `@${current.agent}`;
      ctx.font = `600 11.5px ${theme.font}`;
      ctx.fillStyle = theme.fg;
      ctx.fillText(sender, x, capY);
      x += ctx.measureText(sender).width;

      const recips = formatGifRecipients(current, roster);
      const snippet = snippetOfPost(current);
      const rest = [recips ? ` → ${recips}` : '', snippet ? ` · ${snippet}` : ''].join('');
      if (rest && x < maxRight - 10) {
        ctx.font = `400 11.5px ${theme.font}`;
        ctx.fillStyle = theme.muted;
        ctx.fillText(fitCanvasText(ctx, rest, maxRight - x), x, capY);
      }
    } else if (isOverview) {
      ctx.font = `400 11.5px ${theme.font}`;
      ctx.fillStyle = theme.muted;
      const summary = `${plural(totalPosts, 'post')} · ${plural(memberCount, 'member')}` +
        (totalDurMs > 0 ? ` · ${fmtDur(totalDurMs)}` : '');
      ctx.fillText(fitCanvasText(ctx, summary, maxRight - x), x, capY);
    } else {
      ctx.font = `400 11.5px ${theme.font}`;
      ctx.fillStyle = theme.muted;
      ctx.fillText(fitCanvasText(ctx, `Swarm start · ${plural(memberCount, 'member')}`, maxRight - x), x, capY);
    }

    ctx.restore();
  }

  function gifFilename(title) {
    const slug = String(title || 'swarm')
      .toLowerCase()
      .replace(/[^a-z0-9]+/g, '-')
      .replace(/^-+|-+$/g, '')
      .slice(0, 48);
    return `${slug || 'swarm'}-graph.gif`;
  }

  async function exportGraphGif() {
    if (exportingGif) return;
    const s = state.snap;
    if (!s || !window.SwarmGif?.createEncoder) return;

    const btn = $('graph-export-gif');
    const lbl = $('graph-export-gif-label');
    exportingGif = true;
    if (btn) btn.disabled = true;
    if (lbl) lbl.textContent = 'Exporting…';

    let popup = null;
    try {
      if (state.messagesOffset > 0 && !(await awaitFullHistory({ userAction: true }))) {
        return;
      }
      const cur = state.snap;
      if (!cur || cur.id !== s.id || state.messagesOffset > 0) return;
      const expandAll = $('g-all').checked;
      const hideInactive = $('g-hide-inactive')?.checked || false;
      const speed = parseFloat($('replay-speed').value) || 1;
      // Pin roster and messages to the starting snapshot so poll() updates
      // during async encoding yields cannot mutate Pass 2 mid-animation.
      const roster = (cur.members || []).map((m) => ({ ...m }));
      const snap = { ...cur, members: roster };
      const all = (cur.messages || []).filter((m) => !isControl(m) && !isRoleWorker(m.agent, roster));
      const svgWidth = $('graph')?.clientWidth || 0;
      const logicalW = Math.min(720, Math.max(520, Math.round(svgWidth || 640)));
      const title = cur.title || 'Untitled swarm';
      const filename = gifFilename(title);
      const theme = resolveGraphTheme();
      const graphOpts = { expandAll, hideInactive, width: logicalW };

      // Cap sampled replay steps on huge swarms so the GIF stays watchable and
      // encodes quickly while preserving the full start-to-finish arc.
      const MAX_REPLAY_STEPS = 200;
      const stepKs = [];
      if (all.length <= MAX_REPLAY_STEPS) {
        for (let k = 1; k <= all.length; k++) stepKs.push(k);
      } else {
        for (let i = 0; i < MAX_REPLAY_STEPS; i++) {
          const k = Math.max(1, Math.min(all.length, Math.round(1 + (i * (all.length - 1)) / (MAX_REPLAY_STEPS - 1))));
          if (stepKs[stepKs.length - 1] !== k) stepKs.push(k);
        }
      }

      // Adaptive dot sub-frames keep small replays silky and large swarms fast.
      const dotTs = all.length <= 25 ? [0.08, 0.30, 0.56, 0.80, 1.0] :
                    all.length <= 60 ? [0.18, 0.58, 1.0] :
                    all.length <= 150 ? [0.45, 1.0] : [1.0];

      // Single O(N) planning pass: find max canvas height across steps (Hide
      // inactive can grow the node count) and build lightweight frame descriptors.
      const planAcc = createGraphAccumulator(snap, all, graphOpts);
      const plan = [];
      let maxGraphH = 0;
      const memberCount = roster.filter((m) => !isRoleWorker(m, roster)).length;

      if (all.length === 0) {
        const overview = planAcc.snapshot({ replaying: false });
        if (overview.nodes.length === 0) {
          toast('Nothing to export yet.');
          return;
        }
        maxGraphH = overview.height;
        plan.push({ k: 0, isOverview: true, dotT: null, stepLabel: 'Overview', delayMs: 1000 });
      } else {
        const startSnap = planAcc.snapshot({ replaying: true });
        maxGraphH = startSnap.height;
        plan.push({
          k: 0,
          isOverview: false,
          dotT: null,
          stepLabel: `0 / ${all.length}`,
          delayMs: Math.round(Math.min(800, Math.max(220, 600 / speed))),
        });

        for (let idx = 0; idx < stepKs.length; idx++) {
          const k = stepKs[idx];
          planAcc.advanceTo(k);
          const g = planAcc.snapshot({ replaying: true });
          if (g.height > maxGraphH) maxGraphH = g.height;
          const cur = g.current;
          const rawDelay = replayDelay(all, k);
          const postMs = Math.round(Math.min(2200, Math.max(240, rawDelay)));
          const stepLabel = `${k} / ${all.length} · #${cur.seq}`;
          let hasCurEdge = false;
          if (dotTs.length > 1) {
            for (const [key] of g.edges) {
              const [from, to] = key.split('>');
              if (g.isCur(from, to) && g.pos.has(from) && g.pos.has(to)) {
                hasCurEdge = true;
                break;
              }
            }
          }
          if (hasCurEdge) {
            const travelTotal = Math.min(Math.round(postMs * 0.58), 520);
            const subDelay = Math.max(60, Math.round(travelTotal / (dotTs.length - 1)));
            for (let i = 0; i < dotTs.length - 1; i++) {
              plan.push({ k, isOverview: false, dotT: dotTs[i], stepLabel, delayMs: subDelay });
            }
            const holdDelay = Math.max(140, postMs - subDelay * (dotTs.length - 1));
            plan.push({ k, isOverview: false, dotT: 1.0, stepLabel, delayMs: holdDelay });
          } else {
            plan.push({ k, isOverview: false, dotT: 1.0, stepLabel, delayMs: postMs });
          }
        }

        planAcc.advanceTo(all.length);
        const overview = planAcc.snapshot({ replaying: false });
        if (overview.height > maxGraphH) maxGraphH = overview.height;
        plan.push({
          k: all.length,
          isOverview: true,
          dotT: null,
          stepLabel: 'Overview',
          delayMs: Math.round(Math.min(2000, Math.max(900, 1800 / Math.min(speed, 2)))),
        });
      }

      // Host sidecar iframes omit allow-downloads but grant allow-popups +
      // allow-popups-to-escape-sandbox. Open an unsandboxed tab synchronously
      // inside this click handler before async yields consume user activation.
      const sandboxed = isDownloadSandboxed();
      if (sandboxed) {
        try {
          popup = window.open('', '_blank');
        } catch {
          popup = null;
        }
        if (popup) {
          try {
            const doc = popup.document;
            doc.title = `Exporting ${filename}…`;
            doc.body.style.cssText =
              `margin:0;min-height:100vh;display:grid;place-items:center;` +
              `background:${theme.bg};color:${theme.fg};font:13px/1.5 ${theme.font};`;
            doc.body.textContent = `Rendering ${filename}…`;
          } catch {
            try { popup.close(); } catch {}
            popup = null;
          }
        }
      }

      const headerH = 36;
      const footerH = 34;
      const padY = 8;
      const logicalH = Math.ceil(headerH + padY * 2 + maxGraphH + footerH);
      // Cap total canvas height for very large swarms so encoding stays fast.
      const scale = logicalH > 900 ? 900 / logicalH : 1;
      const canvasW = Math.max(1, Math.round(logicalW * scale));
      const canvasH = Math.max(1, Math.round(logicalH * scale));

      const canvas = document.createElement('canvas');
      canvas.width = canvasW;
      canvas.height = canvasH;
      const ctx = canvas.getContext('2d', { willReadFrequently: true });
      if (!ctx) throw new Error('Canvas 2D context unavailable');

      const totalDurMs = all.length > 1 ? Math.max(0, (msgMs(all[all.length - 1]) || 0) - (msgMs(all[0]) || 0)) : 0;

      const renderDescriptor = (f, g) => {
        drawGraphFrame(ctx, {
          width: logicalW,
          height: logicalH,
          headerH,
          footerH,
          graphOffsetY: headerH + padY + (maxGraphH - g.height) / 2,
          scale,
          theme,
          title,
          g,
          roster,
          expandAll,
          totalPosts: all.length,
          memberCount,
          totalDurMs,
          dotT: f.dotT,
          stepLabel: f.stepLabel,
          isOverview: f.isOverview,
        });
        return ctx.getImageData(0, 0, canvasW, canvasH).data;
      };

      // Pass 1: build the global palette from at most 10 evenly spaced sample
      // frames (always including start, an active travelling-dot frame if any,
      // and the final Overview), then drop the sample buffers before streaming.
      const sampleIdxSet = new Set([0, plan.length - 1]);
      const movingIdx = plan.findIndex((f) => f.dotT !== null && f.dotT < 1);
      if (movingIdx >= 0) sampleIdxSet.add(movingIdx);
      const sampleCap = Math.min(plan.length, 10);
      for (let i = 1; i < sampleCap - 1; i++) {
        sampleIdxSet.add(Math.round((i * (plan.length - 1)) / (sampleCap - 1)));
      }
      const sampleIndices = [...sampleIdxSet].sort((a, b) => a - b);
      const sampleAcc = createGraphAccumulator(snap, all, graphOpts);
      const sampleFrames = [];
      for (const idx of sampleIndices) {
        const f = plan[idx];
        sampleAcc.advanceTo(f.k);
        const g = sampleAcc.snapshot({ replaying: !f.isOverview });
        sampleFrames.push(new Uint8Array(renderDescriptor(f, g)));
      }

      const enc = window.SwarmGif.createEncoder({
        width: canvasW,
        height: canvasH,
        sampleFrames,
        repeat: 0,
        useDelta: plan.length > 1,
      });

      let bytes;
      if (plan.length === 1) {
        enc.addFrame(sampleFrames[0], plan[0].delayMs);
        sampleFrames.length = 0;
        bytes = enc.finish();
      } else {
        sampleFrames.length = 0;
        // Pass 2: stream render + LZW encode one frame at a time (O(1) RGBA RAM)
        // and yield to the event loop every ~16ms so the UI stays responsive.
        const streamAcc = createGraphAccumulator(snap, all, graphOpts);
        let curK = -1;
        let curOverview = null;
        let curG = null;
        let lastYield = performance.now();

        for (let i = 0; i < plan.length; i++) {
          const f = plan[i];
          if (f.k !== curK || f.isOverview !== curOverview) {
            streamAcc.advanceTo(f.k);
            curG = streamAcc.snapshot({ replaying: !f.isOverview });
            curK = f.k;
            curOverview = f.isOverview;
          }
          const rgba = renderDescriptor(f, curG);
          enc.addFrame(rgba, f.delayMs);

          if (i + 1 < plan.length && performance.now() - lastYield >= 16) {
            if (lbl) lbl.textContent = `Exporting ${Math.round(((i + 1) / plan.length) * 100)}%`;
            await new Promise((r) => setTimeout(r, 0));
            lastYield = performance.now();
          }
        }
        bytes = enc.finish();
      }

      const blob = new Blob([bytes], { type: 'image/gif' });
      const metaSummary = `${plural(plan.length, 'frame')}, ${fmtBytes(bytes.length)}`;
      if (!sandboxed) {
        const url = URL.createObjectURL(blob);
        const a = document.createElement('a');
        a.href = url;
        a.download = filename;
        document.body.appendChild(a);
        a.click();
        a.remove();
        setTimeout(() => URL.revokeObjectURL(url), 10000);
        toast(`Exported ${filename} (${metaSummary})`);
      } else {
        let deliveredInPopup = false;
        if (popup && !popup.closed) {
          try {
            const doc = popup.document;
            const urlApi = popup.URL || URL;
            const popupUrl = urlApi.createObjectURL(blob);
            doc.title = filename;
            doc.body.textContent = '';
            doc.body.style.cssText =
              `margin:0;min-height:100vh;display:flex;flex-direction:column;align-items:center;` +
              `justify-content:center;gap:12px;padding:20px;box-sizing:border-box;` +
              `background:${theme.bg};color:${theme.fg};font:13px/1.5 ${theme.font};`;

            const img = doc.createElement('img');
            img.src = popupUrl;
            img.alt = `${title} graph replay`;
            img.style.cssText =
              `max-width:100%;height:auto;border-radius:8px;border:1px solid ${theme.line};display:block;`;

            const bar = doc.createElement('div');
            bar.style.cssText = 'display:flex;align-items:center;gap:12px;flex-wrap:wrap;justify-content:center;';

            const link = doc.createElement('a');
            link.href = popupUrl;
            link.download = filename;
            link.textContent = `Download ${filename}`;
            link.style.cssText =
              `display:inline-flex;align-items:center;padding:6px 12px;border-radius:6px;` +
              `background:${theme.fg};color:${theme.bg};text-decoration:none;font-weight:500;font-size:12px;`;

            const meta = doc.createElement('span');
            meta.textContent = `${plural(plan.length, 'frame')} · ${fmtBytes(bytes.length)}`;
            meta.style.cssText = `color:${theme.muted};font-size:12px;`;

            bar.append(link, meta);
            doc.body.append(img, bar);
            popup.addEventListener('pagehide', () => {
              try { urlApi.revokeObjectURL(popupUrl); } catch {}
            }, { once: true });
            // Trigger from the unsandboxed popup window so Blink sees an
            // unsandboxed browsing context (rather than this iframe).
            if (typeof popup.setTimeout === 'function') {
              popup.setTimeout(() => link.click(), 0);
            } else {
              link.click();
            }
            deliveredInPopup = true;
            toast(`Exported ${filename} (${metaSummary})`);
          } catch {
            try { popup.close(); } catch {}
          }
        }
        if (!deliveredInPopup) {
          const metaText = `${plural(plan.length, 'frame')} · ${fmtBytes(bytes.length)}`;
          if (showGifModal(blob, filename, title, metaText)) {
            toast(`GIF ready (${metaSummary}) — right-click image to save.`);
          } else {
            toast('Could not download GIF from embedded pane.');
          }
        }
      }
    } catch (e) {
      if (popup && !popup.closed) {
        try { popup.close(); } catch {}
      }
      console.warn('[swarm_board] GIF export failed:', e);
      toast('Could not export GIF.');
    } finally {
      exportingGif = false;
      if (btn) btn.disabled = false;
      if (lbl) lbl.textContent = 'Export GIF';
    }
  }

  function fmtBytes(n) {
    if (n < 1024) return `${n} B`;
    if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
    return `${(n / 1024 / 1024).toFixed(1)} MB`;
  }

  function rawFilesKey(s) {
    const memSig = (s.members || []).map((m) => [
      m.name, m.conversation_id || '', m.role || '', m.model || '',
      m.wake_mode || '', m.wait_since || 0, m.last_read_seq || 0,
      m.last_nudged_seq || 0, m.last_park_blocked_seq || 0, m.killed ? 1 : 0,
      m.phase || '', Array.isArray(m.channels) ? `[${m.channels.join(',')}]` : '',
      m.workspace_mode || '', m.workspace || '',
    ].join('\x1f')).join('\x1e');
    const v = s.view || {};
    const viewJsonStr = v.json ? JSON.stringify(v.json) : '';
    const rk = s.rosterKey || state.rosterKey || '';
    const totalMsgs = (Number(s.messagesOffset) || 0) + (s.messages || []).length;
    return `${s.title || ''}|${rk}|${s.head || 0}|${totalMsgs}|${v.dir || ''}|${v.exists ? 1 : 0}|${v.jsonMtime || 0}|${v.jsonError || ''}|${viewJsonStr}|${memSig}`;
  }

  async function ensureRawLoaded() {
    const s = state.snap;
    if (!s || state.tab !== 'raw' || !rawOn() || (s.raw && s.raw !== state.loadedRaw) || state.rawInFlight) return;
    const targetKey = rawFilesKey(s);
    if (state.loadedRaw && state.loadedRawKey === targetKey) return;
    const flight = {};
    state.rawInFlight = flight;
    let shouldRefetch = false;
    try {
      const conv = currentConv();
      const res = await getJson(`/api/swarm/raw${conv ? `?conversationId=${encodeURIComponent(conv)}` : ''}`);
      if (state.rawInFlight !== flight || !state.snap ||
          (state.snap.raw && state.snap.raw !== state.loadedRaw) ||
          !res?.raw || typeof res.raw !== 'object' || Array.isArray(res.raw)) {
        return;
      }
      const curKey = rawFilesKey(state.snap);
      if (curKey === targetKey || !state.loadedRaw) {
        state.loadedRaw = res.raw;
        state.loadedRawKey = curKey === targetKey ? targetKey : '';
        state.snap = { ...state.snap, raw: res.raw };
        if (state.tab === 'raw') renderRaw({ skipFetch: true });
      }
      if (curKey !== targetKey && state.tab === 'raw') shouldRefetch = true;
    } catch (e) {
      console.warn(e);
    } finally {
      if (state.rawInFlight === flight) {
        state.rawInFlight = null;
        if (!state.loadedRaw && state.tab === 'raw') renderRaw({ skipFetch: true });
      }
    }
    if (shouldRefetch && state.tab === 'raw') ensureRawLoaded();
  }

  function renderRaw({ skipFetch = false } = {}) {
    const s = state.snap;
    if (!s) return;
    if (!skipFetch) ensureRawLoaded();
    const loading = !s.raw && Boolean(state.rawInFlight);
    const text = s.raw?.[state.rawKind] ?? '';
    const file = { members: 'members.json', board: 'board.jsonl', view: 'view.json' }[state.rawKind] || '';
    const lines = text ? text.split('\n').filter(Boolean).length : 0;
    const dir = state.rawKind === 'view' ? s.view?.dir || s.dir : s.dir;
    const path = dir ? `${dir}/${file}` : file;
    // The path ellipsizes from the left (dir=rtl) so the file name stays visible.
    $('raw-meta').innerHTML = `<span class="path" title="${esc(path)}"><span dir="ltr">${esc(path)}</span></span>` +
        `<span class="size">· ${esc(fmtBytes(text.length))}${state.rawKind === 'board' ? ` · ${plural(lines, 'line')}` : ''}</span>`;
    const shown = text || (loading ? 'Loading…' : '(empty)');
    // Avoid resetting the user's text selection when nothing changed.
    if ($('raw').textContent !== shown) $('raw').textContent = shown;
    document.querySelectorAll('.raw-btn').forEach((b) => {
      const on = b.dataset.raw === state.rawKind;
      b.classList.toggle('on', on);
      b.setAttribute('aria-pressed', String(on));
    });
  }

  // ---------- overview (narrator) ----------
  // Must match main.mjs ROLE_WORKER_RE: role workers are recognised
  // generically by m.role (anything other than 'worker' and 'coordinator'),
  // with a name regex fallback for older boards.
  const ROLE_WORKER_RE = /^(?:narrator|monitor)(?:-\d+)?$/;
  const roleOf = (m) => {
    if (!m || typeof m !== 'object') return '';
    if (m.role && m.role !== 'worker') return m.role;
    const match = String(m.name ?? '').match(/^(narrator|monitor)(?:-\d+)?$/);
    return match ? match[1] : m.role || '';
  };
  const isRoleWorker = (m, roster = null) => {
    if (typeof m === 'string') {
      const hit = (!Array.isArray(roster) || roster === state.snap?.members)
        ? state.memberByName.get(m)
        : roster.find((mem) => mem.name === m);
      m = hit || { name: m };
    }
    if (!m || typeof m !== 'object') return false;
    return Boolean(
      m.roleWorker ||
      (m.role && m.role !== 'worker' && m.role !== 'coordinator') ||
      ROLE_WORKER_RE.test(String(m.name ?? ''))
    );
  };
  const WATCHDOG_MS = 3000;          // READY / RENDERED deadline while visible
  const FRAME_MSG_MAX = 8 * 1024;    // largest message accepted from the frame
  const ITEM_ID_RE = /^[a-z0-9-]{1,40}$/;
  const STALE_LAG = 10;              // posts behind before the view is stale
  const STALE_IDLE_MS = 60 * 1000;   // ...or idle this long with unread posts
  const WS_STATES = ['active', 'blocked', 'review', 'queued', 'done', 'failed'];
  const ATT_KINDS = ['decision', 'failure', 'review', 'stuck', 'quota', 'error', 'fyi'];
  const SEVERITIES = ['high', 'med', 'low'];
  const FRAME_CSP = "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; " +
      "img-src data:; font-src data:; connect-src 'none'; frame-src 'none'; object-src 'none'; " +
      "form-action 'none'; base-uri 'none'";
  const FRAME_INBOUND = new Set(['READY', 'RENDERED', 'ERROR', 'NAVIGATE', 'FEEDBACK_INTENT']);
  // Host theme tokens handed to the frame, each with the local token that
  // carries its standalone fallback.
  const THEME_TOKENS = [
    ['--background', '--sw-bg'], ['--foreground', '--sw-fg'], ['--card', '--sw-card'],
    ['--card-foreground', '--sw-fg'], ['--card-border', '--sw-card-border'], ['--border', '--sw-border'],
    ['--primary', '--sw-primary'], ['--primary-foreground', '--sw-primary-fg'],
    ['--secondary', '--sw-secondary'], ['--secondary-foreground', '--sw-fg-2'],
    ['--muted', '--sw-muted'], ['--muted-foreground', '--sw-fg-muted'],
    ['--accent', '--sw-fill'], ['--accent-foreground', '--sw-fg'], ['--error', '--sw-error'],
    ['--placeholder', '--sw-fg-faint'], ['--code-foreground', '--sw-fg'], ['--ring', '--sw-ring'],
    ['--font-family', '--sw-font'], ['--editor-font-family', '--sw-mono'],
  ];
  const PLAIN_KEY = 'swarm_board.narrator_plain';
  function lsGet(k) {
    try {
      return localStorage.getItem(k);
    } catch {
      return null;
    }
  }
  function lsSet(k, v) {
    try {
      if (v == null) localStorage.removeItem(k); else localStorage.setItem(k, v);
    } catch {
      // Storage can be unavailable in the host's iframe; the toggle still works for this load.
    }
  }
  // The Overview drawn here is the default; the narrator's own page (view.html
  // in the sandboxed frame) is opt-in and remembered.
  const prefs = { plain: params.get('narrator') !== 'frame' && lsGet(PLAIN_KEY) !== '0' };

  // ----- view.json validation (the file is untrusted, whoever wrote it) -----
  const str = (v, max) => (typeof v === 'string' ? v : typeof v === 'number' ? String(v) : '').slice(0, max).trim();
  const list = (v, max) => (Array.isArray(v) ? v.slice(0, max).filter((x) => x && typeof x === 'object') : []);
  const posInt = (v) => (Number.isInteger(v) && v > 0 ? v : 0);

  // `url` actions open only https links on the hosts main.mjs lists in
  // snap.urlHosts (or their subdomains).
  function hostAllowed(host, snap) {
    const h = host.toLowerCase();
    return Array.isArray(snap.urlHosts) && snap.urlHosts.some((d) => h === d || h.endsWith(`.${d}`));
  }

  // A navigation action checked against the current snapshot, or null. Used
  // for actions listed in view.json and for NAVIGATE messages alike.
  function checkAction(a, snap) {
    if (!a || typeof a !== 'object' || !snap) return null;
    const label = str(a.label, 60);
    switch (a.type) {
      case 'open_conv': {
        const m = typeof a.target === 'string' ? snap.members.find((x) => x.name === a.target) : null;
        return m?.conversation_id ? { type: 'open_conv', target: m.name, label: label || `Open ${m.name}` } : null;
      }
      case 'board_post': {
        const seq = typeof a.target === 'string' && /^\d{1,9}$/.test(a.target) ? Number(a.target) : a.target;
        return posInt(seq) && seq <= snap.head ? { type: 'board_post', target: seq, label: label || `#${seq}` } : null;
      }
      case 'url': {
        if (typeof a.target !== 'string' || a.target.length > 2048) return null;
        let u;
        try {
          u = new URL(a.target);
        } catch {
          return null;
        }
        if (u.protocol !== 'https:' || u.username || u.password || !hostAllowed(u.hostname, snap)) return null;
        return { type: 'url', target: u.href, label: label || u.hostname };
      }
      case 'file': {
        // Only exact paths main.mjs canonicalized (under <appData>/brain/).
        const files = snap.allowedFiles || {};
        if (typeof a.target !== 'string' || !Object.hasOwn(files, a.target)) return null;
        return { type: 'file', target: a.target, label: label || a.target.split('/').pop() };
      }
      default:
        return null;
    }
  }

  function cleanRefs(refs, snap) {
    const out = [];
    for (const r of list(refs, 12)) {
      if (posInt(r.seq)) out.push({ seq: r.seq, unverified: r.seq > snap.head });
      else if (typeof r.member === 'string' && r.member) {
        const name = str(r.member, 60);
        out.push({ member: name, unverified: !snap.members.some((m) => m.name === name) });
      }
    }
    return out;
  }

  // The validated copy of view.json that both the plain view and the frame
  // get: closed enums, clamped strings and lists, actions that pass
  // checkAction, refs marked unverified (seq past the head, or not on the
  // roster) and items with no ref marked uncited. Returns {view, ids}.
  function sanitizeView(v, snap) {
    if (!v || typeof v !== 'object' || Array.isArray(v)) return null;
    const ids = new Set();
    const itemId = (x) => {
      const id = typeof x === 'string' && ITEM_ID_RE.test(x) ? x : '';
      if (id) ids.add(id);
      return id;
    };
    const actions = (as) => list(as, 6).map((a) => checkAction(a, snap)).filter(Boolean);
    const base = (it) => {
      const refs = cleanRefs(it.refs, snap);
      return { id: itemId(it.id), refs, uncited: refs.length === 0, actions: actions(it.actions) };
    };
    const rank = (arr, x) => (arr.includes(x) ? arr.indexOf(x) : arr.length);
    const attention = list(v.attention, 30).map((a) => ({
      ...base(a),
      kind: ATT_KINDS.includes(a.kind) ? a.kind : 'fyi',
      severity: SEVERITIES.includes(a.severity) ? a.severity : 'low',
      title: str(a.title, 200),
      why: str(a.why, 400),
    })).filter((a) => a.title);
    // Ranked decision > failure > review > stuck > quota/error > fyi, then by severity.
    attention.sort((a, b) => rank(ATT_KINDS, a.kind) - rank(ATT_KINDS, b.kind) ||
        rank(SEVERITIES, a.severity) - rank(SEVERITIES, b.severity));
    const workstreams = list(v.workstreams, 40).map((w) => ({
      ...base(w),
      title: str(w.title, 160),
      owners: (Array.isArray(w.owners) ? w.owners.slice(0, 8) : []).map((o) => str(o, 60)).filter(Boolean),
      state: WS_STATES.includes(w.state) ? w.state : 'queued',
      note: str(w.note, 300),
    })).filter((w) => w.title);
    const textItems = (arr) => list(arr, 30).map((m) => ({ ...base(m), text: str(m.text, 300) })).filter((m) => m.text);
    const phase = v.phase && typeof v.phase === 'object' ? {
      label: str(v.phase.label, 40),
      index: posInt(v.phase.index),
      total: posInt(v.phase.total),
    } : null;
    const ack = v.feedback_ack && typeof v.feedback_ack === 'object' ? {
      through_seq: posInt(v.feedback_ack.through_seq),
      text: str(v.feedback_ack.text, 300),
    } : null;
    return {
      ids,
      view: {
        version: posInt(v.version) || 1,
        as_of_seq: posInt(v.as_of_seq),
        updated_at: str(v.updated_at, 40),
        headline: str(v.headline, 300),
        phase: phase?.label ? phase : null,
        attention,
        workstreams,
        milestones: textItems(v.milestones),
        risks: textItems(v.risks),
        feedback_ack: ack?.text ? ack : null,
      },
    };
  }

  // ----- overview state -----
  const ov = {
    model: null,       // sanitizeView() of the current view.json
    bootstrap: null,   // narrator_bootstrap.js source, once fetched
  };
  const narratorOf = () => state.snap?.narrator || null;
  const liveNarrator = () => !!narratorOf() && !['absent', 'killed'].includes(state.snap.narratorState);
  // The pane opens on the Overview where the built-in Overview is on
  // (enable-swarm-overview), else once a live narrator has published a view.json.
  const hasOverview = () => !!state.snap?.builtinOverview || (liveNarrator() && !!ov.model);
  // The Overview tab exists where the built-in Overview is on, else once the
  // narrator has written a view.json or view.html; otherwise the pane is the plain Board.
  const viewExists = () => !!state.snap?.view?.exists;
  const overviewOn = () => !!(state.snap && (state.snap.builtinOverview || viewExists() || state.snap.members?.length || state.snap.messages?.length));
  // The Graph and Raw tabs exist only where their flags are on
  // (enable-swarm-graph-tab, enable-swarm-raw-tab).
  const graphOn = () => !!state.snap?.graphTab;
  const rawOn = () => !!state.snap?.rawTab;
  const coordinatorConv = () => {
    const s = state.snap;
    return s?.members.find((m) => m.role === 'coordinator')?.conversation_id || s?.id || '';
  };

  function autoSelectTab() {
    const on = overviewOn();
    $('tabbtn-overview').classList.toggle('hidden', !on);
    $('team-graph-pane')?.classList.toggle('hidden', !graphOn());
    $('team-splitter')?.classList.toggle('hidden', !graphOn());
    $('tabbtn-raw').classList.toggle('hidden', !rawOn());
    $('raw-btn-view').classList.toggle('hidden', !viewExists());
    if (!viewExists() && state.rawKind === 'view') {
      state.rawKind = 'members';
      if (state.tab === 'raw') renderRaw();
    }
    if ((!on && state.tab === 'overview') || (!rawOn() && state.tab === 'raw')) {
      selectTab('feed');
      return;
    }
    if (state.tabChosen) return;
    const want = hasOverview() ? 'overview' : 'feed';
    if (state.tab !== want) selectTab(want);
  }

  function noticeHtml() {
    const s = state.snap;
    const n = s?.narrator;
    if (!s) return '';
    if (s.narratorState === 'absent') return 'No narrator in this swarm. Ask the coordinator to add one.';
    if (s.narratorState === 'killed') {
      return `The narrator (<b>${esc(n.name)}</b>) was stopped. Ask the coordinator to add a new one ` +
          `(<code>${esc(nextNarratorName())}</code>).`;
    }
    if (!ov.model) {
      if (s.view?.jsonError === 'too_large') return 'The narrator\'s view.json is over 64 KB, so it isn\'t shown.';
      if (s.view?.jsonError === 'invalid') return 'The narrator\'s view.json isn\'t valid JSON yet.';
      return 'The narrator hasn\'t published an overview yet.';
    }
    return '';
  }

  function nextNarratorName() {
    let max = 0;
    for (const m of members()) {
      const g = m.name.match(/^narrator(?:-(\d+))?$/);
      if (g) max = Math.max(max, g[1] ? Number(g[1]) : 1);
    }
    return `narrator-${max + 1}`;
  }

  const ago = (ms) => (Number.isFinite(ms) && ms > 0 ? `${fmtDur(Date.now() - ms)} ago` : '');
  const STATE_BADGE = {
    working: ['updating', 'The narrator is updating the overview'],
    waiting: ['watching', 'The narrator is waiting for new board posts'],
    killed: ['stopped', 'The narrator was killed; the overview no longer updates'],
  };

  // The trusted chrome around the view: narrator status, freshness, system
  // items, notices, footer. Cheap; re-run on the ticker for the clocks.
  function renderOverviewChrome() {
    const s = state.snap;
    if (!s || !overviewOn()) return;
    const n = s.narrator;
    const v = ov.model?.view;
    // Status line.
    let status = '';
    if (n) {
      const [label, tip] = s.narratorState === 'paused'
        ? [`paused: ${n.reason === 'quota' ? 'quota' : 'error'}`, `The narrator's last step failed: ${n.detail}`]
        : STATE_BADGE[s.narratorState] || ['', ''];
      const read = Math.max(v?.as_of_seq || 0, n.last_read_seq || 0);
      const lag = Math.max(0, s.head - read);
      const idle = Date.now() - (n.transcriptMtime || 0);
      const stale = !!v && s.narratorState !== 'working' &&
          (lag >= STALE_LAG || (lag > 0 && idle > STALE_IDLE_MS));
      const updated = ago(s.view?.jsonMtime);
      status = `<span class="ov-who" title="${esc(`${n.name} · ${n.conversation_id}`)}">◉ ${esc(n.name)}</span>` +
          (label ? `<span class="badge ${esc(s.narratorState)}" data-testid="swarm-overview-badge" title="${esc(tip)}">${esc(label)}</span>` : '') +
          (stale ? `<span class="badge stale" data-testid="swarm-overview-stale" title="${esc(`${plural(lag, 'post')} since the view was updated`)}">stale</span>` : '') +
          '<span class="spacer"></span>' +
          `<span class="ov-fresh" data-testid="swarm-overview-freshness" title="${esc(`Narrator read up to #${read} of ${s.head}`)}">` +
          `read #${read}${updated ? ` · updated ${esc(updated)}` : ''}</span>`;
    }
    if ($('ov-status').innerHTML !== status) $('ov-status').innerHTML = status;
    $('ov-status').classList.toggle('hidden', !status);

    // System items, from rosters and transcripts (not from the narrator).
    const sys = s.systemAttention || [];
    const canOpen = canOpenConversation();
    const sysHtml = sys.map((it) => {
      const since = it.kind === 'stuck' && it.since ? ` for ${fmtDur(Date.now() - it.since)}` : '';
      return `<div class="ov-sys ${esc(it.kind)}" role="listitem" data-testid="swarm-overview-system-item" title="${esc(it.detail || '')}">` +
          `<span class="ov-sys-icon" aria-hidden="true">⚠</span>` +
          `<span class="ov-sys-text"><b>system:</b> ${esc(it.text)}${esc(since)}</span>` +
          (canOpen && it.conversation_id ? `<button type="button" class="ghost-btn sm" data-open="${esc(it.conversation_id)}">Open</button>` : '') +
          `</div>`;
    }).join('');
    if ($('ov-system').innerHTML !== sysHtml) $('ov-system').innerHTML = sysHtml;
    $('ov-system').classList.toggle('hidden', !sysHtml);

    const notice = noticeHtml();
    const lastGood = ov.model && s.view?.jsonError ?
      'Showing the last good view.json; the current file is ' + (s.view.jsonError === 'too_large' ? 'over 64 KB.' : 'not valid JSON.') : '';
    const noticeText = notice || lastGood;
    if ($('ov-notice').innerHTML !== noticeText) $('ov-notice').innerHTML = noticeText;
    $('ov-notice').classList.toggle('hidden', !noticeText);

    // Footer: how to change the view, and the narrator's last acknowledgement.
    $('ov-footer').classList.toggle('hidden', !n && !ov.model);
    $('ov-open-coord').classList.toggle('hidden', !canOpen || !coordinatorConv());
    const ack = v?.feedback_ack;
    const ackHtml = ack ? `Last change: “${esc(ack.text)}”${ack.through_seq ? ` <button type="button" class="ref" data-ov-seq="${ack.through_seq}">#${ack.through_seq}</button>` : ''}` : '';
    if ($('ov-ack').innerHTML !== ackHtml) $('ov-ack').innerHTML = ackHtml;
    $('ov-ack').classList.toggle('hidden', !ackHtml);

    // Tab badge: only the coordinator stopping for the user needs them: its turn
    // ended on a reply with no worker still at work, or it failed or ran out of
    // quota. Workers' asks go to the coordinator.
    const coord = (s.members || []).find((m) => m.role === 'coordinator' && !m.killed);
    const msgs = s.messages || [];
    const lastMsg = msgs[msgs.length - 1];
    const swarmDone = !!coord && lastMsg?.agent === coord.name && /^\[done\]/i.test(String(lastMsg.text || '').trim());
    const coordSys = coord ? sys.filter((it) => it.member === coord.name).length : 0;
    const want = swarmDone ? 0 : coordSys + (coord?.status === 'waiting' && coord.replied && coord.replyAsk ? 1 : 0);
    $('tab-badge-overview').textContent = want ? String(want) : '';
    $('tab-badge-overview').classList.toggle('hidden', !want);
  }

  // Why the plain view is shown instead of the frame ('' = frame is fine).
  function plainReason() {
    const view = state.snap?.view;
    if (!view?.html) return view?.htmlError === 'too_large' ? 'view.html is over 64 KB' : 'no view.html yet';
    if (frame.failed && frame.failed.htmlKey === view.htmlKey) return `the narrator's view failed (${frame.failed.reason})`;
    if (!ov.bootstrap) return 'loading the narrator view';
    return '';
  }

  // ----- Unified Bridge Flow Collaboration Graph (Overview) -----
  const ovFlow = {
    allLinks: false,
    selected: null,
    hovered: null,
    replayIdx: null,
    playing: false,
    timer: null,
    lastTickerSeq: null,
    animatedSeq: null,
    scale: 1,
    tx: 0,
    ty: 0,
    userTransformed: false,
    autoFit: null,
    dragging: false,
    moved: false,
    startX: 0,
    startY: 0,
    origTx: 0,
    origTy: 0,
  };

  function ovFlowStopReplay() {
    ovFlow.playing = false;
    clearTimeout(ovFlow.timer);
    ovFlow.timer = null;
  }

  function ovFlowReset() {
    ovFlowStopReplay();
    ovFlow.allLinks = false;
    ovFlow.selected = null;
    ovFlow.hovered = null;
    ovFlow.replayActive = false;
    ovFlow.replayIdx = null;
    ovFlow.lastTickerSeq = null;
    ovFlow.animatedSeq = null;
    ovFlow.userTransformed = false;
    ovFlow.userZoomed = false;
    ovFlow.autoFit = null;
    ovFlow.scale = 1;
    ovFlow.tx = 0;
    ovFlow.ty = 0;
  }

  function ovFlowApplyViewport() {
    const vp = $('ov-flow-viewport');
    if (!vp) return;
    vp.style.transform = `translate(${ovFlow.tx.toFixed(1)}px, ${ovFlow.ty.toFixed(1)}px) scale(${ovFlow.scale.toFixed(3)})`;
  }

  function ovFlowFit() {
    ovFlow.userTransformed = false;
    ovFlow.userZoomed = false;
    if (ovFlow.autoFit) {
      ovFlow.scale = ovFlow.autoFit.scale;
      ovFlow.tx = ovFlow.autoFit.tx;
      ovFlow.ty = ovFlow.autoFit.ty;
    } else {
      ovFlow.scale = 1;
      ovFlow.tx = 0;
      ovFlow.ty = 0;
    }
    ovFlowApplyViewport();
  }

  const OV_REPLAY_STEP_MS = 950;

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

  function ovFlowScheduleNext(delayMs = OV_REPLAY_STEP_MS) {
    if (ovFlow.timer) {
      clearTimeout(ovFlow.timer);
      ovFlow.timer = null;
    }
    ovFlow.timer = setTimeout(ovFlowTick, delayMs);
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
      // Hold briefly on final step N/N, then return cleanly to Live unless paused/stepped.
      ovFlow.timer = setTimeout(() => {
        ovFlow.timer = null;
        if (ovFlow.playing && ovFlow.replayActive) ovFlowExitReplay();
      }, 1200);
      return;
    }
    ovFlowScheduleNext(OV_REPLAY_STEP_MS);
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
      ovFlowScheduleNext(OV_REPLAY_STEP_MS);
    }
  }

  function ovFlowApplyFocus() {
    const stage = $('ov-flow-canvas')?.querySelector('.ovf-stage');
    if (!stage) return;
    const focus = ovFlow.hovered || ovFlow.selected;
    const showAll = ovFlow.allLinks;

    stage.classList.toggle('has-focus', Boolean(focus));
    stage.classList.toggle('show-all-links', showAll);

    if (!focus) {
      stage.querySelectorAll('.ovf-card, .ovf-link-group').forEach((el) => {
        el.classList.remove('hl', 'dimmed');
      });
      stage.querySelectorAll('.ovf-card').forEach((el) => {
        el.classList.toggle('selected', el.dataset.member === ovFlow.selected);
      });
      return;
    }

    const connected = new Set([focus]);
    stage.querySelectorAll('.ovf-link-group').forEach((el) => {
      const from = el.dataset.from;
      const to = el.dataset.to;
      const match = from === focus || to === focus;
      el.classList.toggle('hl', match);
      el.classList.toggle('dimmed', !match);
      if (match) {
        connected.add(from);
        connected.add(to);
      }
    });
    stage.querySelectorAll('.ovf-card').forEach((el) => {
      const name = el.dataset.member;
      el.classList.toggle('selected', name === ovFlow.selected);
      el.classList.toggle('hl', connected.has(name));
      el.classList.toggle('dimmed', !connected.has(name));
    });
  }

  function cardEdgePoint(c, w, h, toward, margin = 2) {
    const dx = toward.x - c.x;
    const dy = toward.y - c.y;
    if (Math.abs(dx) < 0.001 && Math.abs(dy) < 0.001) return { x: c.x, y: c.y };
    const hw = w / 2 + margin;
    const hh = h / 2 + margin;
    const t = Math.min(
      Math.abs(dx) > 0.001 ? hw / Math.abs(dx) : Infinity,
      Math.abs(dy) > 0.001 ? hh / Math.abs(dy) : Infinity,
    );
    return { x: c.x + dx * t, y: c.y + dy * t };
  }

  function ovfQuadArc(a, b, bend = 0.14, badgeT = 0.5) {
    const dx = b.x - a.x;
    const dy = b.y - a.y;
    const dist = Math.hypot(dx, dy) || 1;
    const curve = Math.min(44, Math.max(12, dist * bend));
    const mx = (a.x + b.x) / 2 - (dy / dist) * curve;
    const my = (a.y + b.y) / 2 + (dx / dist) * curve;
    // Point on quadratic bezier at t=badgeT for exact frequency badge placement.
    const u = 1 - badgeT;
    const bx = u * u * a.x + 2 * u * badgeT * mx + badgeT * badgeT * b.x;
    const by = u * u * a.y + 2 * u * badgeT * my + badgeT * badgeT * b.y;
    return {
      d: `M${a.x.toFixed(1)},${a.y.toFixed(1)} Q${mx.toFixed(1)},${my.toFixed(1)} ${b.x.toFixed(1)},${b.y.toFixed(1)}`,
      bx,
      by,
    };
  }

  // Persistent reference to #ov-flow-card so hive.js DOM rebuilds (e.g. toggling
  // expand/collapse on "tasks done") can never lose it.
  const ovFlowCardEl = $('ov-flow-card');

  function mountOverviewFlowBelowGoal() {
    const card = ovFlowCardEl || $('ov-flow-card');
    const tabOv = $('tab-overview');
    const plain = $('ov-plain');
    const status = $('ov-status');
    if (!card || !tabOv) return;
    const plainVisible = plain && !plain.classList.contains('hidden');
    const goalEl = plainVisible ? plain.querySelector('.o2-goal') : null;
    if (goalEl) {
      if (goalEl.nextElementSibling !== card) {
        goalEl.insertAdjacentElement('afterend', card);
      }
    } else if (plainVisible) {
      if (plain.firstElementChild !== card) {
        plain.insertAdjacentElement('afterbegin', card);
      }
    } else if (status && status.nextElementSibling !== card) {
      status.insertAdjacentElement('afterend', card);
    }
  }

  function renderOverviewFlow() {
    const card = ovFlowCardEl || $('ov-flow-card');
    const canvas = $('ov-flow-canvas');
    const pulseEl = $('ov-flow-pulse');
    const tickerEl = $('ov-flow-ticker');
    const s = state.snap;
    if (!card || !canvas || !s) return;

    const allMembers = members();
    if (!allMembers.length) {
      card.classList.add('hidden');
      return;
    }
    card.classList.remove('hidden');
    mountOverviewFlowBelowGoal();

    const all = graphMsgs();
    const replaying = Boolean(ovFlow.replayActive && ovFlow.replayIdx !== null);
    const upto = replaying ? Math.max(0, Math.min(ovFlow.replayIdx, all.length)) : all.length;
    const shownMsgs = replaying ? all.slice(0, upto) : all;
    const current = shownMsgs.length ? shownMsgs[shownMsgs.length - 1] : null;
    const doneSet = workerDoneSet(shownMsgs);

    // Controls sync: right side stays permanently fixed (All links / Replay-Pause / Fit);
    // left side shows compact [‹] 23 / 167 [›] ● Live group only while in replay mode.
    const ICON_PLAY = '<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect width="18" height="18" x="3" y="3" rx="2"/><path d="M9.5 8.5 15.5 12l-6 3.5V8.5Z"/></svg>';
    const ICON_PAUSE = '<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect width="18" height="18" x="3" y="3" rx="2"/><path d="M10 9v6M14 9v6"/></svg>';
    const allBtn = $('ov-flow-all');
    if (allBtn) {
      allBtn.classList.toggle('on', ovFlow.allLinks);
      allBtn.setAttribute('aria-pressed', String(ovFlow.allLinks));
      allBtn.dataset.tip = ovFlow.allLinks ? 'Hide all links' : 'All links';
    }
    const replayBar = $('ov-flow-replay-bar');
    if (replayBar) replayBar.classList.toggle('hidden', !replaying);
    if (pulseEl) pulseEl.classList.toggle('hidden', replaying);
    const prevBtn = $('ov-flow-prev');
    if (prevBtn) prevBtn.disabled = !replaying || upto <= 1;
    const stepLbl = $('ov-flow-step-label');
    if (stepLbl && replaying) {
      const dotCls = ovFlow.playing ? 'ov-pulse-dot working is-live' : 'ov-pulse-dot paused';
      const stepHtml = `<span class="${dotCls}"></span><span>${upto} / ${all.length}</span>`;
      if (stepLbl.innerHTML !== stepHtml) stepLbl.innerHTML = stepHtml;
    }
    const nextBtn = $('ov-flow-next');
    if (nextBtn) nextBtn.disabled = !replaying || upto >= all.length;

    const repBtn = $('ov-flow-replay');
    if (repBtn) {
      const isPlaying = Boolean(replaying && ovFlow.playing);
      const isPaused = Boolean(replaying && !ovFlow.playing);
      repBtn.classList.toggle('on', replaying);
      repBtn.classList.toggle('is-playing', isPlaying);
      repBtn.classList.toggle('is-paused', isPaused);
      repBtn.setAttribute('aria-pressed', String(isPlaying));
      const repMode = isPlaying ? 'pause' : 'play';
      if (repBtn.dataset.iconMode !== repMode) {
        repBtn.dataset.iconMode = repMode;
        repBtn.innerHTML = isPlaying ? ICON_PAUSE : ICON_PLAY;
      }
      const repTip = isPlaying ? 'Pause' : (isPaused ? 'Resume' : 'Replay');
      repBtn.dataset.tip = repTip;
      repBtn.setAttribute('aria-label', repTip);
      repBtn.disabled = !all.length;
    }

    // Separate coordinator (exact center) and workers (360° surrounding orbit).
    const coord = allMembers.find((m) => m.role === 'coordinator' || m.name === 'coordinator') || allMembers[0];
    const workers = allMembers.filter((m) => m !== coord && (!isRoleWorker(m) || (m.posts || 0) > 0));

    const workingW = workers.filter((m) => !m.killed && m.status === 'working').length;
    const coordWorking = !coord.killed && coord.status === 'working';
    const anyWorking = workingW > 0 || coordWorking;
    const waitingW = workers.filter((m) => !m.killed && m.status !== 'working').length;
    const doneW = workers.filter((m) => doneSet.has(m.name) || m.killed).length;
    const totalW = workers.length;
    const sysAlerts = Array.isArray(s.systemAttention) ? s.systemAttention.length : 0;

    // 1. Live Situation Header pulse (<2s health).
    if (pulseEl) {
      let pulseHtml = '';
      if (replaying && ovFlow.playing) {
        pulseHtml = `<span class="ov-pulse-dot working is-live"></span><span class="ov-pulse-main">Replaying ${upto} of ${all.length}</span>`;
      } else if (replaying) {
        pulseHtml = `<span class="ov-pulse-dot paused"></span><span class="ov-pulse-main">Paused ${upto} of ${all.length}</span>`;
      } else if (anyWorking) {
        const wCount = workingW + (coordWorking ? 1 : 0);
        pulseHtml = `<span class="ov-pulse-dot working is-live"></span><span class="ov-pulse-main">${wCount} working</span>` +
          (waitingW > 0 ? `<span class="ov-pulse-sep">·</span><span class="ov-pulse-muted">${waitingW} waiting</span>` : '') +
          (totalW > 0 ? `<span class="ov-pulse-sep">·</span><span class="ov-pulse-muted">${doneW}/${totalW} done</span>` : '');
      } else if (totalW > 0 && doneW >= totalW) {
        pulseHtml = `<span class="ov-pulse-check">✓</span><span class="ov-pulse-main">Mission complete</span>` +
          `<span class="ov-pulse-sep">·</span><span class="ov-pulse-muted">${doneW}/${totalW} done</span>`;
      } else {
        pulseHtml = `<span class="ov-pulse-dot waiting"></span><span class="ov-pulse-main">${waitingW} waiting</span>` +
          (totalW > 0 ? `<span class="ov-pulse-sep">·</span><span class="ov-pulse-muted">${doneW}/${totalW} done</span>` : '');
      }
      if (sysAlerts > 0) {
        pulseHtml += `<span class="ov-pulse-warn" title="${plural(sysAlerts, 'alert')}">! ${sysAlerts}</span>`;
      }
      pulseEl.innerHTML = pulseHtml;
    }

    // 2. Count per-member messages and omnidirectional directed @mention edges.
    const msgCounts = new Map();
    const pairTotals = new Map(); // "a|b" -> { a, b, ab, ba, total }
    for (const m of shownMsgs) {
      msgCounts.set(m.agent, (msgCounts.get(m.agent) || 0) + 1);
      const { direct } = targetsOf(m, false);
      for (const to of direct) {
        if (to === m.agent) continue;
        const a = m.agent < to ? m.agent : to;
        const b = m.agent < to ? to : m.agent;
        const pk = `${a}|${b}`;
        const rec = pairTotals.get(pk) || { a, b, ab: 0, ba: 0, total: 0 };
        if (m.agent === a) rec.ab++; else rec.ba++;
        rec.total++;
        pairTotals.set(pk, rec);
      }
    }

    const curTargets = new Set();
    if (current) {
      const { direct, viaAll } = targetsOf(current, false);
      for (const t of [...direct, ...viaAll]) curTargets.add(t);
    }
    const isCurEdge = (from, to) => Boolean(current && current.agent === from && curTargets.has(to));

    // 3. Order workers by plan.threads angular sectors so workstream peers sit adjacent on the 360° ring.
    const workerByName = new Map(workers.map((m) => [m.name, m]));
    const planThreads = Array.isArray(s.plan?.threads) ? s.plan.threads : [];
    const orderedWorkers = [];
    const sectors = [];
    const placed = new Set();
    for (const th of planThreads) {
      const startIdx = orderedWorkers.length;
      for (const taskName of th.tasks || []) {
        const wm = workerByName.get(taskName);
        if (wm && !placed.has(wm.name)) {
          placed.add(wm.name);
          orderedWorkers.push(wm);
        }
      }
      if (orderedWorkers.length > startIdx) {
        sectors.push({ title: th.title || th.id || '', start: startIdx, end: orderedWorkers.length - 1 });
      }
    }
    for (const wm of workers) {
      if (!placed.has(wm.name)) {
        placed.add(wm.name);
        orderedWorkers.push(wm);
      }
    }

    // 4. Compute dynamic 360° elliptical layout dead-centered at (W/2, H/2) at crisp 1.0x scale whenever space permits.
    const wrap = $('ov-flow-wrap');
    const W = wrap ? wrap.clientWidth : 0;
    if (W < 80) {
      // Tab is currently hidden (0px width); ResizeObserver will render as soon as it becomes visible.
      return;
    }
    const H = Math.max(420, Math.min(490, Math.round(W * 0.56)));
    if (wrap) wrap.style.height = `${H}px`;

    const nW = orderedWorkers.length;
    const coordW = 182;
    const coordH = 60;
    const workerW = 176;
    const workerH = 60;

    const rx = nW <= 2
      ? Math.max(155, Math.min(245, (W - workerW - 64) / 2))
      : Math.max(176, Math.min(315, (W - workerW - 64) / 2));
    const ry = nW <= 2
      ? Math.max(115, Math.min(155, (H - workerH - 56) / 2))
      : Math.max(138, Math.min(192, (H - workerH - 56) / 2));

    const stageW = Math.max(W, Math.ceil((rx + workerW / 2 + 44) * 2));
    const stageH = Math.max(H, Math.ceil((ry + workerH / 2 + 44) * 2));
    const cx = stageW / 2;
    const cy = stageH / 2;

    const nodeCenter = new Map();
    nodeCenter.set(coord.name, { x: cx, y: cy });
    orderedWorkers.forEach((wm, idx) => {
      const angle = nW === 2
        ? (idx === 0 ? -Math.PI : 0)
        : -Math.PI / 2 + (2 * Math.PI * idx) / Math.max(1, nW);
      nodeCenter.set(wm.name, {
        x: cx + rx * Math.cos(angle),
        y: cy + ry * Math.sin(angle),
      });
    });

    // Pairwise AABB anti-overlap separation pass (14 iterations) so 6-9+ workers never collide
    // and no worker collides with the center Coordinator or top floating model pills.
    const minGapX = 16;
    const minGapY = 24;
    for (let iter = 0; iter < 14; iter++) {
      // 1. Separate worker-worker pairs
      for (let i = 0; i < nW; i++) {
        const pi = nodeCenter.get(orderedWorkers[i].name);
        for (let j = i + 1; j < nW; j++) {
          const pj = nodeCenter.get(orderedWorkers[j].name);
          const dx = pj.x - pi.x;
          const dy = pj.y - pi.y;
          const overlapX = (workerW + minGapX) - Math.abs(dx);
          const overlapY = (workerH + minGapY) - Math.abs(dy);
          if (overlapX > 0 && overlapY > 0) {
            if (overlapX < overlapY) {
              const push = (overlapX / 2) * (dx >= 0 ? 1 : -1);
              pi.x -= push;
              pj.x += push;
            } else {
              const push = (overlapY / 2) * (dy >= 0 ? 1 : -1);
              pi.y -= push;
              pj.y += push;
            }
          }
        }
      }
      // 2. Keep every worker clear of the center Coordinator card
      for (let i = 0; i < nW; i++) {
        const pi = nodeCenter.get(orderedWorkers[i].name);
        const dx = pi.x - cx;
        const dy = pi.y - cy;
        const needX = (coordW + workerW) / 2 + minGapX;
        const needY = (coordH + workerH) / 2 + minGapY;
        const overlapX = needX - Math.abs(dx);
        const overlapY = needY - Math.abs(dy);
        if (overlapX > 0 && overlapY > 0) {
          if (overlapX < overlapY) {
            pi.x += overlapX * (dx >= 0 ? 1 : -1);
          } else {
            pi.y += overlapY * (dy >= 0 ? 1 : -1);
          }
        }
      }
    }

    // Exact bounding box of all placed cards (including -11px floating top model pill) + 24px padding.
    let minX = cx - coordW / 2;
    let maxX = cx + coordW / 2;
    let minY = cy - coordH / 2 - 16;
    let maxY = cy + coordH / 2;
    for (const wm of orderedWorkers) {
      const p = nodeCenter.get(wm.name);
      if (!p) continue;
      minX = Math.min(minX, p.x - workerW / 2);
      maxX = Math.max(maxX, p.x + workerW / 2);
      minY = Math.min(minY, p.y - workerH / 2 - 16);
      maxY = Math.max(maxY, p.y + workerH / 2);
    }
    const pad = 24;
    minX -= pad;
    maxX += pad;
    minY -= pad;
    maxY += pad;
    const boxW = Math.max(1, maxX - minX);
    const boxH = Math.max(1, maxY - minY);
    const fitScale = Math.min(1, W / boxW, H / boxH);
    const fitTx = (W - boxW * fitScale) / 2 - minX * fitScale;
    const fitTy = (H - boxH * fitScale) / 2 - minY * fitScale;
    ovFlow.autoFit = { scale: fitScale, tx: fitTx, ty: fitTy };
    if (!ovFlow.userTransformed) ovFlowFit();

    const maxEdgeCount = Math.max(1, ...[...pairTotals.values()].map((p) => p.total));
    const animateCur = Boolean(current && current.seq !== ovFlow.animatedSeq);
    ovFlow.animatedSeq = current ? current.seq : null;

    // 5. Build SVG hairline orbit guide, omnidirectional arcs, frequency badges & live/replay packets.
    const orbitSvg = `<ellipse class="ovf-orbit" cx="${cx.toFixed(1)}" cy="${cy.toFixed(1)}" rx="${rx.toFixed(1)}" ry="${ry.toFixed(1)}"/>`;
    const sectorLabelsHtml = '';

    let defsSvg = '';
    let linksSvg = '';
    let packetsSvg = '';
    let pidSeq = 0;

    const sizeOf = (name) => (name === coord.name ? { w: coordW, h: coordH } : { w: workerW, h: workerH });

    const addComet = (pathId, color, continuous = false) => {
      const dur = continuous ? '1.9s' : '0.92s';
      const motionAttr = continuous
        ? `dur="${dur}" repeatCount="indefinite"`
        : `dur="${dur}" begin="indefinite" fill="freeze"`;
      // Crisp core dot + subtle soft halo gliding cleanly from sender -> receiver (zero neon glow).
      packetsSvg += `<g class="ovf-comet${continuous ? ' is-live-pulse' : ''}">` +
        `<circle r="6" fill="${esc(color)}" opacity="0.18"><animateMotion class="dot-anim" ${motionAttr}><mpath href="#${pathId}"/></animateMotion></circle>` +
        `<circle r="2.8" fill="${esc(color)}" opacity="0.96"><animateMotion class="dot-anim" ${motionAttr}><mpath href="#${pathId}"/></animateMotion></circle>` +
        `</g>`;
    };

    // Radial Coordinator <-> Worker edge-anchored directional gradient streams.
    for (const wm of orderedWorkers) {
      const ca = nodeCenter.get(coord.name);
      const cb = nodeCenter.get(wm.name);
      if (!ca || !cb) continue;
      const pk = coord.name < wm.name ? `${coord.name}|${wm.name}` : `${wm.name}|${coord.name}`;
      const pair = pairTotals.get(pk);
      const count = pair ? pair.total : 0;
      const fwdCur = isCurEdge(coord.name, wm.name);
      const revCur = isCurEdge(wm.name, coord.name);
      const activeCur = fwdCur || revCur;
      const isLiveWorking = !replaying && !wm.killed && wm.status === 'working';
      const fromName = revCur ? wm.name : coord.name;
      const toName = revCur ? coord.name : wm.name;
      const cFrom = revCur ? cb : ca;
      const cTo = revCur ? ca : cb;
      const sFrom = sizeOf(fromName);
      const sTo = sizeOf(toName);
      const p1 = cardEdgePoint(cFrom, sFrom.w, sFrom.h, cTo, 2);
      const p2 = cardEdgePoint(cTo, sTo.w, sTo.h, cFrom, 2);

      const sw = count > 0 ? (1.35 + (1.4 * count) / maxEdgeCount).toFixed(2) : '1.25';
      const gidIdle = `ovf-gi-${++pidSeq}`;
      const gidDir = `ovf-gd-${pidSeq}`;
      const fromCol = memberColor(fromName);
      const toCol = memberColor(toName);
      defsSvg += `<linearGradient id="${gidIdle}" gradientUnits="userSpaceOnUse" x1="${p1.x.toFixed(1)}" y1="${p1.y.toFixed(1)}" x2="${p2.x.toFixed(1)}" y2="${p2.y.toFixed(1)}">` +
        `<stop offset="0%" stop-color="currentColor" stop-opacity="0.10"/>` +
        `<stop offset="50%" stop-color="currentColor" stop-opacity="0.42"/>` +
        `<stop offset="100%" stop-color="currentColor" stop-opacity="0.10"/></linearGradient>` +
        `<linearGradient id="${gidDir}" gradientUnits="userSpaceOnUse" x1="${p1.x.toFixed(1)}" y1="${p1.y.toFixed(1)}" x2="${p2.x.toFixed(1)}" y2="${p2.y.toFixed(1)}">` +
        `<stop offset="0%" stop-color="${esc(fromCol)}" stop-opacity="0.48"/>` +
        `<stop offset="100%" stop-color="${esc(toCol)}" stop-opacity="0.96"/></linearGradient>`;

      const pid = (activeCur || isLiveWorking) ? `ovf-rad-${pidSeq}` : '';
      // Shift backbone xN badge to t=0.64 from Coordinator -> Worker so it never collides with Coordinator's top model label.
      const arc = ovfQuadArc(p1, p2, 0.08, revCur ? 0.36 : 0.64);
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
      if (pid && activeCur && animateCur) addComet(pid, toCol, false);
      else if (pid && isLiveWorking) addComet(pid, toCol, true);
    }

    // Omnidirectional Worker <-> Worker edge-anchored directional gradient streams.
    const peerPairs = [...pairTotals.values()].filter((p) => p.a !== coord.name && p.b !== coord.name && nodeCenter.has(p.a) && nodeCenter.has(p.b));
    peerPairs.sort((a, b) => b.total - a.total);
    for (const p of peerPairs) {
      const ca = nodeCenter.get(p.a);
      const cb = nodeCenter.get(p.b);
      const fwdCur = isCurEdge(p.a, p.b);
      const revCur = isCurEdge(p.b, p.a);
      const activeCur = fwdCur || revCur;
      const fromName = revCur ? p.b : p.a;
      const toName = revCur ? p.a : p.b;
      const cFrom = revCur ? cb : ca;
      const cTo = revCur ? ca : cb;
      // Curve gently away from center so peer chords never cross directly over Coordinator.
      const midX = (cFrom.x + cTo.x) / 2;
      const midY = (cFrom.y + cTo.y) / 2;
      const vx = midX - cx;
      const vy = midY - cy;
      const vLen = Math.hypot(vx, vy) || 1;
      const ctrl = { x: midX + (vx / vLen) * 40, y: midY + (vy / vLen) * 40 };
      const p1 = cardEdgePoint(cFrom, workerW, workerH, ctrl, 2);
      const p2 = cardEdgePoint(cTo, workerW, workerH, ctrl, 2);

      const d = `M${p1.x.toFixed(1)},${p1.y.toFixed(1)} Q${ctrl.x.toFixed(1)},${ctrl.y.toFixed(1)} ${p2.x.toFixed(1)},${p2.y.toFixed(1)}`;
      const bx = 0.25 * p1.x + 0.5 * ctrl.x + 0.25 * p2.x;
      const by = 0.25 * p1.y + 0.5 * ctrl.y + 0.25 * p2.y;
      const sw = (1.4 + (1.5 * p.total) / maxEdgeCount).toFixed(2);
      const gidDir = `ovf-pg-${++pidSeq}`;
      const fromCol = memberColor(fromName);
      const toCol = memberColor(toName);
      defsSvg += `<linearGradient id="${gidDir}" gradientUnits="userSpaceOnUse" x1="${p1.x.toFixed(1)}" y1="${p1.y.toFixed(1)}" x2="${p2.x.toFixed(1)}" y2="${p2.y.toFixed(1)}">` +
        `<stop offset="0%" stop-color="${esc(fromCol)}" stop-opacity="0.48"/>` +
        `<stop offset="100%" stop-color="${esc(toCol)}" stop-opacity="0.96"/></linearGradient>`;

      const pid = activeCur ? `ovf-peer-${pidSeq}` : '';
      const badge = `<g class="ovf-freq"><rect x="${(bx - 15).toFixed(1)}" y="${(by - 9).toFixed(1)}" width="30" height="18" rx="9"/><text x="${bx.toFixed(1)}" y="${(by + 4).toFixed(1)}" text-anchor="middle">×${p.total}</text></g>`;
      const ports = `<circle class="ovf-end-dot" cx="${p1.x.toFixed(1)}" cy="${p1.y.toFixed(1)}" r="2.2" fill="${esc(fromCol)}"/>` +
        `<circle class="ovf-end-dot" cx="${p2.x.toFixed(1)}" cy="${p2.y.toFixed(1)}" r="2.2" fill="${esc(toCol)}"/>`;
      const cls = ['ovf-link-group', 'is-peer', activeCur ? 'is-cur' : ''].filter(Boolean).join(' ');
      linksSvg += `<g class="${cls}" data-from="${esc(p.a)}" data-to="${esc(p.b)}">` +
        `<path ${pid ? `id="${pid}"` : ''} class="ovf-strand dir-track" d="${d}" stroke="url(#${gidDir})" style="--sw:${sw}"/>` +
        `${ports}${badge}</g>`;
      if (pid && animateCur) addComet(pid, toCol, false);
    }

    // Inline quick actions when a card is locked/selected.
    const quickActionsHtml = (m) => {
      if (ovFlow.selected !== m.name) return '';
      const canOpen = Boolean(m.conversation_id && m.local !== false && canOpenConversation());
      const openBtn = canOpen
        ? `<button type="button" class="ovf-act-btn primary" data-ovf-open="${esc(m.conversation_id)}">Open Thread</button>`
        : '';
      return `<div class="ovf-card-actions">${openBtn}<button type="button" class="ovf-act-btn" data-ovf-board="${esc(m.name)}">Board</button></div>`;
    };

    // 6. Center Coordinator Hub Card + 360° Worker Cards (floating top model pill, corner provider badge, 2.5D depth).
    const cStatus = coord.killed ? 'killed' : (coord.status || 'waiting');
    const cModel = formatModelLabel(coord.model);
    const cPct = totalW > 0 ? Math.round((doneW / totalW) * 100) : 0;
    const cHot = Boolean(current && (coord.name === current.agent || curTargets.has(coord.name)));
    const cLiveWorking = !replaying && cStatus === 'working';
    const hasActiveFocal = Boolean((!replaying && anyWorking) || (replaying && current));
    const cFocal = replaying ? cHot : cLiveWorking;
    const cMc = memberColor(coord.name);
    const cStateCls = cLiveWorking ? 'is-working' : (coord.killed ? 'is-killed' : 'is-waiting');
    const cCls = ['ovf-card', 'is-coord', 'is-radial', cStateCls, cFocal ? 'is-focal' : '', cHot ? 'hot' : '', ovFlow.selected === coord.name ? 'selected' : ''].filter(Boolean).join(' ');
    const renderOvfModelLabel = (model, driver) => {
      const lbl = formatModelLabel(model);
      if (!lbl) return '';
      const info = classifyProvider(model, driver);
      const ico = providerIconSvg(info.cls, 11);
      return `<span class="ovf-model-pill" title="${esc(model || lbl)}">${ico}<span class="ovf-model-txt">${esc(lbl)}</span></span>`;
    };
    const cModelPill = renderOvfModelLabel(coord.model, coord.driver);
    const renderWorkingInline = (text) =>
      `<span class="ovf-live-working" title="${esc(text)}"><span class="ovf-work-spin" aria-hidden="true"></span><span class="ovf-work-txt">${esc(text)}</span></span>`;
    const cSubText = cLiveWorking ? (coord.activity || 'Working') : 'Coordinator';
    const cSubHtml = cLiveWorking ? renderWorkingInline(cSubText) : esc(cSubText);
    const cSubKey = `${cLiveWorking ? '1' : '0'}|${cSubText}`;

    const isDense = nW > 10;
    const layoutKey = `${stageW}|${stageH}|${coord.name}|${orderedWorkers.map((w) => w.name).join(',')}|${ovFlow.selected || ''}`;
    const existingStage = canvas.querySelector('.ovf-stage');
    const canPatch = Boolean(existingStage && existingStage.dataset.layoutKey === layoutKey);

    if (canPatch) {
      existingStage.classList.toggle('has-active-focal', hasActiveFocal);
      const defsEl = existingStage.querySelector('.ovf-defs');
      const linksG = existingStage.querySelector('.ovf-links');
      const packetsG = existingStage.querySelector('.ovf-packets');
      if (defsEl) defsEl.innerHTML = defsSvg;
      if (linksG) linksG.innerHTML = linksSvg;
      if (packetsG) {
        packetsG.innerHTML = packetsSvg;
        packetsG.querySelectorAll('.dot-anim').forEach((a) => a.beginElement?.());
      }

      // Patch Coordinator card in-place so CSS scale/opacity/shadow transitions animate smoothly.
      const coordEl = existingStage.querySelector(`.ovf-card[data-member="${CSS.escape(coord.name)}"]`);
      if (coordEl) {
        coordEl.className = cCls;
        const cntEl = coordEl.querySelector('.flow-count');
        const cCountStr = String(msgCounts.get(coord.name) || 0);
        if (cntEl && cntEl.textContent !== cCountStr) cntEl.textContent = cCountStr;
        const nameEl = coordEl.querySelector('.flow-name');
        if (nameEl) nameEl.className = `flow-name state-name ${cStateCls} coord-name`;
        const subEl = coordEl.querySelector('.flow-sub-text');
        if (subEl && subEl.dataset.subKey !== cSubKey) {
          subEl.dataset.subKey = cSubKey;
          subEl.innerHTML = cSubHtml;
        }
        const cBeeKey = `${cStatus}|${coord.model || ''}`;
        if (coordEl.dataset.beeKey !== cBeeKey) {
          coordEl.dataset.beeKey = cBeeKey;
          const oldAv = coordEl.querySelector('.chat-av');
          if (oldAv) oldAv.outerHTML = renderBeeAvatar(coord.name, cStatus, { small: true, showProvider: true });
        }
      }

      // Patch every Worker card in-place.
      for (const wm of orderedWorkers) {
        const cardEl = existingStage.querySelector(`.ovf-card[data-member="${CSS.escape(wm.name)}"]`);
        if (!cardEl) continue;
        const st = wm.killed ? 'killed' : (wm.status || 'waiting');
        const isDone = doneSet.has(wm.name);
        const isLiveWorking = !replaying && st === 'working';
        const statusText = isLiveWorking
          ? (wm.activity || 'Working')
          : (isDone ? '✓ Done' : statusLabel(st));
        const hot = Boolean(current && (wm.name === current.agent || curTargets.has(wm.name)));
        const wFocal = replaying ? hot : isLiveWorking;
        const wStateCls = isLiveWorking ? 'is-working' : (wm.killed ? 'is-killed' : (isDone ? 'is-done' : 'is-waiting'));
        cardEl.className = ['ovf-card', 'is-worker', 'is-radial', wStateCls, wFocal ? 'is-focal' : '', isDense && !wFocal ? 'is-dense-bg' : '', hot ? 'hot' : '', ovFlow.selected === wm.name ? 'selected' : ''].filter(Boolean).join(' ');
        const cntEl = cardEl.querySelector('.flow-count');
        const wCountStr = String(msgCounts.get(wm.name) || 0);
        if (cntEl && cntEl.textContent !== wCountStr) cntEl.textContent = wCountStr;
        const nameEl = cardEl.querySelector('.flow-name');
        if (nameEl) nameEl.className = `flow-name state-name ${wStateCls}`;
        const stEl = cardEl.querySelector('.ovf-st-pill');
        if (stEl) {
          const stKey = `${isLiveWorking ? '1' : '0'}|${statusText}`;
          stEl.className = `ovf-st-pill ${isLiveWorking ? 'working' : (isDone ? 'done' : st)}`;
          if (stEl.dataset.stKey !== stKey) {
            stEl.dataset.stKey = stKey;
            stEl.innerHTML = isLiveWorking ? renderWorkingInline(statusText) : esc(statusText);
          }
          if (stEl.title !== statusText) stEl.title = statusText;
        }
        const beeStatus = isLiveWorking ? 'working' : st;
        const wBeeKey = `${beeStatus}|${wm.model || ''}`;
        if (cardEl.dataset.beeKey !== wBeeKey) {
          cardEl.dataset.beeKey = wBeeKey;
          const oldAv = cardEl.querySelector('.chat-av');
          if (oldAv) oldAv.outerHTML = renderBeeAvatar(wm.name, beeStatus, { small: true, showProvider: true });
        }
      }
      ovFlowApplyFocus();
    } else {
      let cardsHtml = `<div class="${cCls}" style="left:${cx.toFixed(1)}px;top:${cy.toFixed(1)}px;width:${coordW}px;--mc:${esc(cMc)}" data-member="${esc(coord.name)}" data-bee-key="${esc(`${cStatus}|${coord.model || ''}`)}">` +
        `${cModelPill}` +
        `<div class="flow-card-body">` +
        `${renderBeeAvatar(coord.name, cStatus, { small: true, showProvider: true })}` +
        `<div class="flow-card-info">` +
        `<div class="flow-card-top"><span class="flow-name state-name ${cStateCls} coord-name">${esc(coord.name)}</span><span class="flow-count">${msgCounts.get(coord.name) || 0}</span></div>` +
        `<div class="flow-sub"><span class="flow-sub-text" data-sub-key="${esc(cSubKey)}">${cSubHtml}</span></div>` +
        `</div></div>` +
        `${quickActionsHtml(coord)}` +
        `</div>`;

      for (const wm of orderedWorkers) {
        const pos = nodeCenter.get(wm.name);
        if (!pos) continue;
        const st = wm.killed ? 'killed' : (wm.status || 'waiting');
        const isDone = doneSet.has(wm.name);
        const isLiveWorking = !replaying && st === 'working';
        const modelLbl = formatModelLabel(wm.model);
        const wMc = memberColor(wm.name);
        const statusText = isLiveWorking
          ? (wm.activity || 'Working')
          : (isDone ? '✓ Done' : statusLabel(st));
        const wStKey = `${isLiveWorking ? '1' : '0'}|${statusText}`;
        const wStHtml = isLiveWorking ? renderWorkingInline(statusText) : esc(statusText);
        const hot = Boolean(current && (wm.name === current.agent || curTargets.has(wm.name)));
        const wFocal = replaying ? hot : isLiveWorking;
        const wStateCls = isLiveWorking ? 'is-working' : (wm.killed ? 'is-killed' : (isDone ? 'is-done' : 'is-waiting'));
        const cls = ['ovf-card', 'is-worker', 'is-radial', wStateCls, wFocal ? 'is-focal' : '', isDense && !wFocal ? 'is-dense-bg' : '', hot ? 'hot' : '', ovFlow.selected === wm.name ? 'selected' : ''].filter(Boolean).join(' ');
        const modelPill = renderOvfModelLabel(wm.model, wm.driver);
        const beeStatus = isLiveWorking ? 'working' : st;
        cardsHtml += `<div class="${cls}" style="left:${pos.x.toFixed(1)}px;top:${pos.y.toFixed(1)}px;width:${workerW}px;--mc:${esc(wMc)}" data-member="${esc(wm.name)}" data-bee-key="${esc(`${beeStatus}|${wm.model || ''}`)}">` +
          `${modelPill}` +
          `<div class="flow-card-body">` +
          `${renderBeeAvatar(wm.name, beeStatus, { small: true, showProvider: true })}` +
          `<div class="flow-card-info">` +
          `<div class="flow-card-top"><span class="flow-name state-name ${wStateCls}">@${esc(wm.name)}</span><span class="flow-count">${msgCounts.get(wm.name) || 0}</span></div>` +
          `<div class="flow-sub"><span class="ovf-st-pill ${isLiveWorking ? 'working' : (isDone ? 'done' : esc(st))}" data-st-key="${esc(wStKey)}" title="${esc(statusText)}">${wStHtml}</span></div>` +
          `</div></div>` +
          `${quickActionsHtml(wm)}` +
          `</div>`;
      }

      canvas.innerHTML = `<div class="ovf-stage${hasActiveFocal ? ' has-active-focal' : ''}" data-layout-key="${esc(layoutKey)}" style="width:${stageW}px;height:${stageH}px">` +
        `<svg class="ovf-svg" width="${stageW}" height="${stageH}" viewBox="0 0 ${stageW} ${stageH}" aria-hidden="true"><defs class="ovf-defs">${defsSvg}</defs>${orbitSvg}<g class="ovf-links">${linksSvg}</g><g class="ovf-packets">${packetsSvg}</g></svg>` +
        `${sectorLabelsHtml}${cardsHtml}` +
        `</div>`;

      canvas.querySelectorAll('.dot-anim').forEach((a) => a.beginElement?.());
      ovFlowApplyFocus();
    }

    // 7. Live Handoff Ticker at bottom of card.
    if (tickerEl) {
      if (current) {
        const changed = ovFlow.lastTickerSeq !== current.seq;
        ovFlow.lastTickerSeq = current.seq;
        const tgts = [...(current.mentions || [])].filter((x) => x !== current.agent);
        const pills = tgts.map((t) => {
          const mc = memberColor(t);
          return `<span class="to-pill" style="--mc:${esc(mc)}">@${esc(t)}</span>`;
        });
        if (current.all) pills.push('<span class="to-pill is-all">@all</span>');
        const stripped = tgts.length || current.all ? stripLeadingMentions(current.text) : current.text;
        const isDoneLead = /^\s*(?:\*\*|\*|`|_)?\[done\]/i.test(stripped || '');
        const preview = String(stripped || '')
          .replace(/^\s*(?:\*\*|\*|`|_)?\[(done|stall)\](?:\*\*|\*|`|_)?(?:\s*[:–—-]?\s*|$)/i, '')
          .replace(/```[\s\S]*?```/g, '[code]')
          .replace(/[`*_#>-]+/g, ' ')
          .replace(/\s+/g, ' ')
          .trim()
          .slice(0, 260);
        const tsMs = msgMs(current);
        const clockStr = tsMs ? fmtClock(tsMs) : '';
        tickerEl.classList.remove('hidden');
        tickerEl.innerHTML = `<button type="button" class="ovf-ticker-btn${changed ? ' is-enter' : ''}" data-ov-seq="${current.seq}" title="Jump to #${current.seq} in Board">` +
          `<div class="ovf-ticker-head">` +
          `<span class="ovf-ticker-who">` +
          `<span class="ops-mv-seq">#${current.seq}</span>` +
          `<span class="ops-mv-from">${esc(current.agent)}</span>` +
          (pills.length ? `<span class="ops-mv-arrow">→</span>${pills.join('')}` : '') +
          (isDoneLead ? '<span class="msg-tag msg-tag-done">✓ Done</span>' : '') +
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

  function renderOverview() {
    const s = state.snap;
    if (!s) return;
    ov.model = overviewOn() && s.view?.json ? sanitizeView(s.view.json, s) : null;
    renderOverviewChrome();
    const label = $('ov-label');
    if (!ov.model) {
      frameTeardown();
      label.classList.add('hidden');
      $('ov-frame').classList.add('hidden');
      // Safely park #ov-flow-card outside #ov-plain before hive.js re-renders #ov-plain,
      // then mountOverviewFlowBelowGoal() places it cleanly right below .o2-goal.
      const flowCard = ovFlowCardEl || $('ov-flow-card');
      if (flowCard && $('ov-plain').contains(flowCard)) {
        $('ov-status').insertAdjacentElement('afterend', flowCard);
      }
      $('ov-plain').classList.remove('hidden');
      $('tab-overview').classList.add('clean');
      window.SwarmHive.update(s, $('ov-plain'), { view: 'overview' });
      renderOverviewFlow();
      return;
    }
    const reason = plainReason();
    const plain = prefs.plain || !!reason;
    label.classList.remove('hidden');
    const mode = $('ov-mode');
    // The toggle offers the frame back unless it can't be shown at all.
    const canFrame = !!s.view?.html;
    mode.textContent = plain ? (frame.failed && canFrame ? 'Retry narrator\'s page' : 'Narrator\'s page') : 'Overview';
    mode.setAttribute('aria-pressed', String(plain));
    // With the built-in Overview it is the only one offered; the toggle shows
    // only to get back from the narrator's page (?narrator=frame or an earlier
    // choice). Otherwise it offers the narrator's page whenever there is one.
    mode.classList.toggle('hidden', s.builtinOverview ? plain : plain && !canFrame);
    label.querySelector('.ov-label-text').textContent = plain ?
      `overview · from the narrator's notes${reason && !prefs.plain ? ` · ${reason}` : ''}` : 'narrator\'s page · AI-generated';
    $('ov-frame').classList.toggle('hidden', plain);
    $('ov-plain').classList.toggle('hidden', !plain);
    $('tab-overview').classList.toggle('clean', plain);
    if (plain) {
      frameTeardown();
      const flowCard = ovFlowCardEl || $('ov-flow-card');
      if (flowCard && $('ov-plain').contains(flowCard)) {
        $('ov-status').insertAdjacentElement('afterend', flowCard);
      }
      window.SwarmHive.update(s, $('ov-plain'), { view: 'overview' });
      renderOverviewFlow();
    } else {
      renderOverviewFlow();
      frameSync();
    }
  }

  // ----- actions (from the plain view, or validated NAVIGATE from the frame) -----
  function performAction(raw) {
    const a = checkAction(raw, state.snap);
    if (!a) {
      toast('That link isn\'t allowed here.');
      return;
    }
    if (a.type === 'open_conv') {
      const m = memberOf(a.target);
      if (m.local === false || canOpenConversation()) openConversation(m.conversation_id);
      else toast(`Opening ${a.target}'s conversation needs the app.`);
    } else if (a.type === 'board_post') {
      goToPost(a.target);
    } else if (a.type === 'url') {
      window.open(a.target, '_blank', 'noopener,noreferrer');
    } else if (a.type === 'file') {
      const uri = state.snap.allowedFiles[a.target];
      if (window.sidecar?.ui?.toggleAuxPane) window.sidecar.ui.toggleAuxPane({ tabType: 'fileView', uri });
      else toast('Opening files needs the app.');
    }
  }

  function clearFilters() {
    $('f-agent').value = '';
    $('f-mention').value = '';
    $('f-search').value = '';
    $('f-agent').classList.remove('set');
    $('f-mention').classList.remove('set');
    state.hiddenAgents.clear();
    state.channel = '';
    renderAgents();
    renderChannels();
    renderFeed();
  }

  function goToPost(seq) {
    const s = state.snap;
    if (!s || !posInt(seq)) return;
    if (!state.msgBySeq.has(seq)) {
      const firstLoaded = s.messages?.[0]?.seq || 0;
      if (state.messagesOffset > 0 && seq <= (s.head || 0) && (!firstLoaded || seq < firstLoaded)) {
        state.stick = false;
        state.pendingJumpSeq = seq;
        selectTab('feed', false, true);
        void requestEarlierMessages({ fromSeq: seq, userAction: true });
        renderFeed(new Set(), { keepLimit: true });
      }
      return;
    }
    state.pendingJumpSeq = 0;
    state.stick = false;
    selectTab('feed', false, true);
    const ensureSeqMounted = () => {
      let node = $('feed').querySelector(`[data-seq="${seq}"]`);
      if (node) return node;
      const msgs = visibleMessages();
      const idx = msgs.findIndex((m) => m.seq === seq);
      if (idx < 0) return null;
      const needed = msgs.length - idx;
      if (needed > state.feedLimit) {
        state.feedLimit = Math.ceil(needed / FEED_PAGE_SIZE) * FEED_PAGE_SIZE;
        renderFeed(new Set(), { forceFull: true, keepLimit: true });
        node = $('feed').querySelector(`[data-seq="${seq}"]`);
      }
      return node;
    };
    let el = ensureSeqMounted();
    if (!el && filtersActive()) {
      clearFilters();
      el = ensureSeqMounted();
    }
    if (!el) return;
    state.stick = false;
    el.scrollIntoView({ block: 'center' });
    el.classList.remove('target');
    void el.offsetWidth;
    el.classList.add('target');
    setTimeout(() => el.classList.remove('target'), 1800);
    updateJump();
  }

  // Feedback starts in the coordinator's chat (the coordinator relays it to
  // the narrator). Only the item id is copied; nothing from the narrator.
  async function feedbackIntent(id) {
    if (typeof id !== 'string' || !ITEM_ID_RE.test(id) || !ov.model?.ids.has(id)) return;
    const text = `user feedback on card ${id}: `;
    const copied = await copyText(text);
    const conv = coordinatorConv();
    // A coordinator on another machine can't be opened here: say where it
    // runs in this toast rather than replacing openConversation's.
    const remote = members().find((m) => m.conversation_id === conv && m.local === false);
    if (remote) {
      toast(`${copied ? `Copied “${text.trim()}”. Paste it` : `Tell it “${text.trim()} …”`} to the coordinator on ${remote.owner?.label || 'its machine'}.`);
      return;
    }
    if (canOpenConversation() && conv) openConversation(conv);
    toast(copied ? `Copied “${text.trim()}”. Paste it to the coordinator and say what you want changed.` :
      `Tell the coordinator: “${text.trim()} …”`);
  }

  async function copyText(text) {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch {
      // Fall through: the clipboard API may be blocked in the host's iframe.
    }
    try {
      const ta = document.createElement('textarea');
      ta.value = text;
      ta.style.cssText = 'position:fixed;top:0;left:0;opacity:0';
      document.body.appendChild(ta);
      ta.select();
      const ok = document.execCommand('copy');
      ta.remove();
      return ok;
    } catch {
      return false;
    }
  }

  let toastTimer = 0;
  function toast(msg) {
    const t = $('toast');
    t.textContent = msg;
    t.classList.remove('hidden');
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => t.classList.add('hidden'), 3500);
  }

  // ----- NarratorFrameHost: the sandboxed frame running view.html -----
  const frame = {
    el: null,        // the iframe
    htmlKey: '',     // the view.html it was built from
    loads: 0,        // load events; a second one means it navigated itself
    ready: false,    // READY received
    sent: '',        // JSON of the data the frame has (embedded or posted)
    awaiting: '',    // 'READY' | 'RENDERED' | ''
    timer: 0,        // watchdog for `awaiting`
    failed: null,    // {htmlKey, reason}: plain view until view.html changes
    spent: false,    // a gated action already used the current user activation
  };

  function themeTokens() {
    const cs = getComputedStyle(document.documentElement);
    const out = {};
    for (const [name, local] of THEME_TOKENS) {
      const v = (cs.getPropertyValue(name).trim() || cs.getPropertyValue(local).trim());
      // Tokens go into a <style> in the srcdoc: keep them to plain values.
      if (v && v.length <= 200 && !/[;{}<>\\]|url\(|expression/i.test(v)) out[name] = v;
    }
    return out;
  }
  const scheme = () => (document.documentElement.dataset.theme === 'dark' ? 'dark' : 'light');

  function framePayload() {
    const s = state.snap;
    return {
      view: ov.model.view,
      meta: {
        head: s.head,
        narrator: s.narrator?.name || '',
        members: s.members.filter((m) => !isRoleWorker(m)).map((m) => ({ name: m.name, role: roleOf(m), status: m.status })),
      },
    };
  }

  function buildSrcdoc(html, payload) {
    const tokens = themeTokens();
    const css = `:root{${Object.entries(tokens).map(([k, v]) => `${k}:${v}`).join(';')};color-scheme:${scheme()}}` +
        'html,body{margin:0;background:var(--background);color:var(--foreground);font-family:var(--font-family,system-ui,sans-serif)}';
    // JSON in a <script> block: no "</script", no line separators.
    const data = JSON.stringify(payload).replace(/</g, '\\u003c').replace(/\u2028/g, '\\u2028').replace(/\u2029/g, '\\u2029');
    const boot = ov.bootstrap.replace(/<\/(script)/gi, '<\\/$1');
    // The CSP meta comes first so it governs everything after it. view.html
    // follows our head content directly, so a full document's own <head>
    // children still land in the head.
    return `<!DOCTYPE html><html><head><meta charset="utf-8">` +
        `<meta http-equiv="Content-Security-Policy" content="${FRAME_CSP}">` +
        `<meta name="viewport" content="width=device-width, initial-scale=1">` +
        `<style>${css}</style>` +
        `<script type="application/json" id="narrator-data">${data}</script>` +
        `<script>${boot}</script>\n` + html;
  }

  // Builds the frame when view.html changed; otherwise sends changed data.
  function frameSync() {
    const view = state.snap.view;
    if (frame.el && frame.htmlKey === view.htmlKey) {
      postData();
      return;
    }
    frameTeardown();
    const payload = framePayload();
    const f = document.createElement('iframe');
    f.setAttribute('sandbox', 'allow-scripts');
    f.setAttribute('referrerpolicy', 'no-referrer');
    f.setAttribute('title', 'Narrator view (AI-generated)');
    f.setAttribute('data-testid', 'swarm-overview-iframe');
    f.className = 'ov-iframe';
    f.addEventListener('load', () => {
      if (frame.el !== f) return;
      frame.loads++;
      // The bootstrap posts READY on DOMContentLoaded, which usually beats
      // the load event; only wait for READY if it hasn't come yet.
      if (frame.loads === 1) {
        if (!frame.ready) arm('READY');
      } else {
        frameFail('it navigated away');
      }
    });
    f.srcdoc = buildSrcdoc(view.html, payload);
    frame.el = f;
    frame.htmlKey = view.htmlKey;
    frame.loads = 0;
    frame.ready = false;
    frame.sent = JSON.stringify(payload);
    $('ov-frame').replaceChildren(f);
  }

  function frameTeardown() {
    clearTimeout(frame.timer);
    frame.awaiting = '';
    if (frame.el) frame.el.remove();
    frame.el = null;
    frame.htmlKey = '';
    frame.ready = false;
    frame.sent = '';
  }

  function frameFail(reason) {
    if (!frame.el) return;
    frame.failed = { htmlKey: frame.htmlKey, reason };
    console.warn(`[swarm_board] narrator view failed: ${reason}`);
    frameTeardown();
    renderOverview();
  }

  function postToFrame(msg) {
    try {
      // The frame's origin is opaque ("null"), so '*' is the only target.
      frame.el?.contentWindow?.postMessage(msg, '*');
    } catch {
      // A torn-down frame; nothing to send to.
    }
  }

  function postData() {
    if (!frame.el || !frame.ready || !ov.model) return;
    const payload = framePayload();
    const json = JSON.stringify(payload);
    if (json === frame.sent) return;
    frame.sent = json;
    postToFrame({ type: 'DATA_UPDATE', ...payload });
    arm('RENDERED');
  }

  function postTheme() {
    if (frame.el && frame.ready) postToFrame({ type: 'THEME', tokens: themeTokens(), scheme: scheme() });
  }

  // Watchdogs run only while the frame is on screen: a hidden frame may be
  // throttled, and a slow frame nobody is looking at is no failure.
  const frameVisible = () => !!frame.el && state.view === 'board' && state.tab === 'overview' && !document.hidden;
  function arm(what) {
    frame.awaiting = what;
    syncWatchdog();
  }
  function syncWatchdog() {
    clearTimeout(frame.timer);
    if (!frame.awaiting || !frameVisible()) return;
    const what = frame.awaiting;
    frame.timer = setTimeout(() => frameFail(`no ${what} within ${WATCHDOG_MS / 1000}s`), WATCHDOG_MS);
  }
  function disarm(what) {
    if (frame.awaiting !== what) return;
    frame.awaiting = '';
    clearTimeout(frame.timer);
  }
  document.addEventListener('visibilitychange', syncWatchdog);

  // NAVIGATE and FEEDBACK_INTENT need a live user activation that came from
  // the frame, and get one action per activation: after one is taken, the
  // next must wait until that activation has expired. Activation is
  // page-wide (a click in the frame activates this page too, but so does a
  // click anywhere else here), and the frame can steal focus, so where the
  // input happened is decided by this page's own input events: input inside
  // the frame never reaches this document. If this page saw no input for
  // longer than an activation lasts (~5 s in Chrome) yet is activated, the
  // gesture was in the frame. The frame must also hold focus. Activation
  // turns on before this page's own input listeners run, so a frame posting
  // in a tight loop can see it first: the decision is therefore deferred by
  // GATE_SETTLE_MS and refused if this page saw input in the meantime. A frame
  // that posts gated messages faster than GATE_SPAM_MS apart is refused too
  // (one real click sends one message). The cost: a click in the frame within
  // ~5 s of a click in the chrome is refused once.
  const ACTIVATION_MS = 5500;
  const GATE_SETTLE_MS = 100;
  const GATE_SPAM_MS = 250;
  let parentInputAt = -Infinity;
  let lastGatedMsgAt = -Infinity;
  for (const type of ['pointerdown', 'mousedown', 'touchstart', 'keydown']) {
    document.addEventListener(type, () => { parentInputAt = performance.now(); }, { capture: true, passive: true });
  }
  // Calls onAllow() if the gated message just received may act, otherwise
  // onDeny(). Either callback runs asynchronously.
  function gate(onAllow, onDeny) {
    const receivedAt = performance.now();
    const spam = receivedAt - lastGatedMsgAt < GATE_SPAM_MS;
    lastGatedMsgAt = receivedAt;
    const ua = navigator.userActivation;
    const el = frame.el;
    if (spam || !ua?.isActive || frame.spent || !el || document.activeElement !== el ||
        receivedAt - parentInputAt <= ACTIVATION_MS) {
      setTimeout(onDeny, 0);
      return;
    }
    // Reserve this activation now so no other message can use it.
    frame.spent = true;
    const release = () => {
      if (navigator.userActivation.isActive) setTimeout(release, 200);
      else frame.spent = false;
    };
    setTimeout(() => {
      setTimeout(release, 200);
      const ok = parentInputAt < receivedAt && frame.el === el &&
          document.activeElement === el && navigator.userActivation.isActive;
      (ok ? onAllow : onDeny)();
    }, GATE_SETTLE_MS);
  }

  window.addEventListener('message', (e) => {
    if (!frame.el || e.source !== frame.el.contentWindow) return;
    const d = e.data;
    if (!d || typeof d !== 'object' || !FRAME_INBOUND.has(d.type)) return;
    let size = Infinity;
    try {
      size = JSON.stringify(d).length;
    } catch {
      return;
    }
    if (size > FRAME_MSG_MAX) return;
    switch (d.type) {
      case 'READY':
        if (frame.ready) return;
        frame.ready = true;
        disarm('READY');
        // RENDERED follows from the bootstrap's first render.
        arm('RENDERED');
        postTheme();
        postData();
        return;
      case 'RENDERED': {
        disarm('RENDERED');
        const h = Number(d.height);
        if (Number.isFinite(h) && h > 0) frame.el.style.height = `${Math.min(20000, Math.max(120, Math.ceil(h)))}px`;
        return;
      }
      case 'ERROR':
        frameFail(`error: ${str(d.message, 500).split('\n')[0].slice(0, 160) || 'unknown'}`);
        return;
      case 'NAVIGATE': {
        const action = d.action;
        gate(() => performAction(action), () => toast('Click a link in the view to open it.'));
        return;
      }
      case 'FEEDBACK_INTENT': {
        const target = d.target_id;
        gate(() => feedbackIntent(target), () => {});
        return;
      }
    }
  });

  let bootstrapTimer = 0, bootstrapInFlight = false, bootstrapRetrying = false;
  async function loadBootstrap() {
    clearTimeout(bootstrapTimer);
    bootstrapTimer = 0;
    if (ov.bootstrap !== null || bootstrapInFlight) return;
    if (isHidden() && isRemoteHost()) { wasHidden = true; return; }
    bootstrapInFlight = true;
    const init = bootstrapRetrying
      ? { method: 'GET', headers: { 'X-Sidecar-Background-Poll': '1' } }
      : { method: 'GET' };
    bootstrapRetrying = true;
    try {
      const f = window.sidecar?.fetch ? window.sidecar.fetch.bind(window.sidecar) : fetch;
      const res = await f('/narrator_bootstrap.js', init);
      if (!res.ok) throw new Error(`narrator_bootstrap.js: ${res.status}`);
      ov.bootstrap = await res.text();
      if (state.snap) renderOverview();
    } catch (e) {
      console.warn(e);
      if (isHidden() && isRemoteHost()) wasHidden = true;
      else bootstrapTimer = setTimeout(loadBootstrap, isRemoteHost() ? REMOTE_POLL_MS : IDLE_POLL_MS);
    } finally {
      bootstrapInFlight = false;
    }
  }
  loadBootstrap();

  // Chrome and plain-view clicks are direct user gestures in this page.
  $('tab-overview').addEventListener('click', (e) => {
    const open = e.target.closest('[data-open]');
    if (open) return openConversation(open.dataset.open);
    const seq = e.target.closest('[data-ov-seq]');
    if (seq) {
      if (seq.dataset.ovSeq) goToPost(Number(seq.dataset.ovSeq));
      return;
    }
  });
  $('ov-mode').addEventListener('click', () => {
    const toFrame = prefs.plain || !!frame.failed;
    prefs.plain = !toFrame;
    frame.failed = null;
    lsSet(PLAIN_KEY, prefs.plain ? null : '0');
    renderOverview();
  });
  $('ov-open-coord').addEventListener('click', () => openConversation(coordinatorConv()));

  // Unified Overview Flow controls & interactions.
  $('ov-flow-all')?.addEventListener('click', () => {
    ovFlow.allLinks = !ovFlow.allLinks;
    renderOverviewFlow();
  });
  $('ov-flow-prev')?.addEventListener('click', () => ovFlowStepReplay(-1));
  $('ov-flow-replay')?.addEventListener('click', () => ovFlowToggleReplay());
  $('ov-flow-next')?.addEventListener('click', () => ovFlowStepReplay(1));
  $('ov-flow-live')?.addEventListener('click', () => ovFlowExitReplay());
  $('ov-flow-fit')?.addEventListener('click', () => ovFlowFit());
  const ovFlowCanvas = $('ov-flow-canvas');
  if (ovFlowCanvas) {
    ovFlowCanvas.addEventListener('mouseover', (e) => {
      const card = e.target.closest('.ovf-card[data-member]');
      const name = card?.dataset.member || null;
      if (name !== ovFlow.hovered) {
        ovFlow.hovered = name;
        ovFlowApplyFocus();
      }
    });
    ovFlowCanvas.addEventListener('mouseleave', () => {
      if (ovFlow.hovered !== null) {
        ovFlow.hovered = null;
        ovFlowApplyFocus();
      }
    });
    ovFlowCanvas.addEventListener('click', (e) => {
      if (ovFlow.moved) return;
      const openBtn = e.target.closest('[data-ovf-open]');
      if (openBtn) {
        e.stopPropagation();
        openConversation(openBtn.dataset.ovfOpen);
        return;
      }
      const boardBtn = e.target.closest('[data-ovf-board]');
      if (boardBtn) {
        e.stopPropagation();
        const target = boardBtn.dataset.ovfBoard;
        if (target && $('f-agent')) {
          $('f-agent').value = target;
          syncCustomSelect('f-agent');
        }
        selectTab('feed', false, true);
        if (state.snap) renderFeed();
        return;
      }
      const card = e.target.closest('.ovf-card[data-member]');
      if (card) {
        const name = card.dataset.member;
        ovFlow.selected = ovFlow.selected === name ? null : name;
        renderOverviewFlow();
      } else if (ovFlow.selected) {
        ovFlow.selected = null;
        renderOverviewFlow();
      }
    });
  }
  const ovFlowWrap = $('ov-flow-wrap');
  if (ovFlowWrap) {
    ovFlowWrap.addEventListener('wheel', (e) => {
      const dy = e.deltaMode === 1 ? e.deltaY * 16 : e.deltaY;
      if (!dy) return;
      e.preventDefault();
      const prev = ovFlow.scale;
      const sensitivity = e.ctrlKey ? 0.0085 : 0.0018;
      const factor = Math.exp(-Math.max(-240, Math.min(240, dy)) * sensitivity);
      const next = Math.max(0.45, Math.min(2.4, prev * factor));
      if (Math.abs(next - prev) < 0.0005) return;
      ovFlow.userTransformed = true;
      ovFlow.userZoomed = true;
      const rect = ovFlowWrap.getBoundingClientRect();
      const mx = e.clientX - rect.left;
      const my = e.clientY - rect.top;
      ovFlow.tx = mx - ((mx - ovFlow.tx) * next) / prev;
      ovFlow.ty = my - ((my - ovFlow.ty) * next) / prev;
      ovFlow.scale = next;
      ovFlowApplyViewport();
    }, { passive: false });
    ovFlowWrap.addEventListener('pointerdown', (e) => {
      if (e.button !== 0 || e.target.closest('button, .ovf-card')) return;
      ovFlow.dragging = true;
      ovFlow.moved = false;
      ovFlow.startX = e.clientX;
      ovFlow.startY = e.clientY;
      ovFlow.origTx = ovFlow.tx;
      ovFlow.origTy = ovFlow.ty;
      ovFlowWrap.classList.add('panning');
    });
    window.addEventListener('pointermove', (e) => {
      if (!ovFlow.dragging) return;
      const dx = e.clientX - ovFlow.startX;
      const dy = e.clientY - ovFlow.startY;
      if (Math.abs(dx) > 4 || Math.abs(dy) > 4) ovFlow.moved = true;
      if (ovFlow.moved) {
        ovFlow.userTransformed = true;
        ovFlow.tx = ovFlow.origTx + dx;
        ovFlow.ty = ovFlow.origTy + dy;
        ovFlowApplyViewport();
      }
    });
    window.addEventListener('pointerup', () => {
      if (!ovFlow.dragging) return;
      ovFlow.dragging = false;
      ovFlowWrap.classList.remove('panning');
      setTimeout(() => { ovFlow.moved = false; }, 0);
    });
    // Re-center and re-fit whenever #ov-flow-wrap becomes visible or resizes meaningfully.
    // Ignore detach ticks and small <=18px scrollbar-width jitters so toggling tasks never rescales.
    let ovFlowResizeRaf = 0;
    let ovFlowLastW = 0;
    let ovFlowLastH = 0;
    new ResizeObserver(() => {
      if (!ovFlowCardEl?.isConnected) return;
      const rect = ovFlowWrap.getBoundingClientRect();
      const w = Math.round(rect.width);
      const h = Math.round(rect.height);
      if (w < 80) return;
      if (ovFlowLastW > 0 && Math.abs(w - ovFlowLastW) <= 18 && Math.abs(h - ovFlowLastH) <= 18) return;
      ovFlowLastW = w;
      ovFlowLastH = h;
      cancelAnimationFrame(ovFlowResizeRaf);
      ovFlowResizeRaf = requestAnimationFrame(() => {
        if (ovFlowCardEl?.isConnected && state.snap && state.tab === 'overview') renderOverviewFlow();
      });
    }).observe(ovFlowWrap);
  }
  // Keep #ov-flow-card persistently mounted below .o2-goal whenever hive.js
  // rebuilds #ov-plain or its inner .o2 wrapper (e.g. clicking expand/collapse
  // on "tasks done" or any Threads item).
  const ovPlainObserverTarget = $('ov-plain');
  if (ovPlainObserverTarget && ovFlowCardEl) {
    let ovFlowReattaching = false;
    let ovFlowReattachScheduled = false;
    new MutationObserver(() => {
      if (ovFlowReattaching || !ovFlowCardEl || ovPlainObserverTarget.classList.contains('hidden')) return;
      const goalEl = ovPlainObserverTarget.querySelector('.o2-goal');
      const misplaced = !ovFlowCardEl.isConnected ||
        (goalEl ? goalEl.nextElementSibling !== ovFlowCardEl : ovPlainObserverTarget.firstElementChild !== ovFlowCardEl);
      if (!misplaced || ovFlowReattachScheduled) return;
      ovFlowReattachScheduled = true;
      queueMicrotask(() => {
        ovFlowReattachScheduled = false;
        if (ovPlainObserverTarget.classList.contains('hidden') || !state.snap) return;
        ovFlowReattaching = true;
        try {
          ovFlowCardEl.classList.remove('hidden');
          mountOverviewFlowBelowGoal();
          // Preserve exact existing zoom/pan/scale: only render if canvas is empty.
          if (state.tab === 'overview' && !$('ov-flow-canvas')?.querySelector('.ovf-stage')) {
            renderOverviewFlow();
          }
        } finally {
          ovFlowReattaching = false;
        }
      });
    }).observe(ovPlainObserverTarget, { childList: true, subtree: true });
  }

  // ---------- events ----------
  const TABS = ['overview', 'tasks', 'feed', 'members', 'raw'];
  // byUser: an explicit choice, which stops the Overview/Board auto-pick.
  function selectTab(rawTab, focus = false, byUser = false) {
    const tab = normalizeTab(rawTab);
    if (byUser) state.tabChosen = true;
    document.querySelectorAll('.tab').forEach((x) => {
      const on = x.dataset.tab === tab;
      x.classList.toggle('active', on);
      x.setAttribute('aria-selected', String(on));
      x.tabIndex = on ? 0 : -1;
      if (on && focus) x.focus();
    });
    document.querySelectorAll('.tab-body').forEach((x) => x.classList.toggle('active', x.id === `tab-${tab}`));
    state.tab = tab;
    if (state.snap && tab === 'tasks') renderTasks();
    if (state.snap && tab === 'members') renderMembers();
    if (state.snap && tab === 'overview') renderOverview();
    if (state.snap && tab === 'raw') renderRaw();
    if (state.snap && tab === 'feed') flushFeedLayout();
    syncWatchdog();
    updateJump();
  }
  document.querySelectorAll('.tab').forEach((t) => t.addEventListener('click', () => selectTab(t.dataset.tab, false, true)));
  document.querySelector('.tabs').addEventListener('keydown', (e) => {
    const tabs = TABS.filter((t) => !$(`tabbtn-${t}`).classList.contains('hidden'));
    const i = tabs.indexOf(state.tab);
    let next = null;
    if (e.key === 'ArrowRight') next = tabs[(i + 1) % tabs.length];
    else if (e.key === 'ArrowLeft') next = tabs[(i - 1 + tabs.length) % tabs.length];
    else if (e.key === 'Home') next = tabs[0];
    else if (e.key === 'End') next = tabs[tabs.length - 1];
    if (!next) return;
    e.preventDefault();
    e.stopPropagation();
    selectTab(next, true, true);
  });
  $('f-search').addEventListener('input', () => {
    if (state.snap) renderFeed();
  });
  $('f-toggle').addEventListener('click', () => setFiltersOpen($('filters').classList.contains('hidden')));
  $('f-clear')?.addEventListener('click', () => {
    clearFilters();
    closeAllCustomSelects();
  });
  // Custom popover dropdowns (From / To / Channel): fixed-positioned so never clipped by .toolbar.
  function positionCustomMenu(btn, menu) {
    if (!btn || !menu) return;
    const r = btn.getBoundingClientRect();
    const menuH = Math.min(280, menu.scrollHeight || 220);
    const spaceBelow = window.innerHeight - r.bottom - 8;
    const openUp = spaceBelow < Math.min(180, menuH) && r.top > spaceBelow;
    menu.style.position = 'fixed';
    menu.style.left = `${Math.max(8, Math.min(r.left, window.innerWidth - 200))}px`;
    menu.style.top = openUp ? `${Math.max(8, r.top - menuH - 5)}px` : `${r.bottom + 5}px`;
    menu.style.zIndex = '9999';
  }
  document.querySelectorAll('.cselect').forEach((wrap) => {
    const btn = wrap.querySelector('.cselect-btn');
    const menu = wrap.querySelector('.cselect-menu');
    btn?.addEventListener('click', (e) => {
      e.stopPropagation();
      const willOpen = !wrap.classList.contains('open');
      closeAllCustomSelects(willOpen ? wrap : null);
      wrap.classList.toggle('open', willOpen);
      btn.setAttribute('aria-expanded', String(willOpen));
      menu?.classList.toggle('hidden', !willOpen);
      if (willOpen) positionCustomMenu(btn, menu);
    });
    menu?.addEventListener('click', (e) => {
      const opt = e.target.closest('.cselect-opt');
      if (!opt) return;
      const id = opt.dataset.cselectId;
      const val = opt.dataset.value ?? '';
      if (id === 'f-channel') {
        if (state.snap) setChannel(val);
      } else if ($(id)) {
        $(id).value = val;
        syncCustomSelect(id);
        if (state.snap) renderFeed();
      }
      closeAllCustomSelects();
    });
  });
  document.addEventListener('click', (e) => {
    if (!e.target.closest('.cselect')) closeAllCustomSelects();
  });
  window.addEventListener('scroll', () => closeAllCustomSelects(), { passive: true });
  window.addEventListener('resize', () => closeAllCustomSelects(), { passive: true });
  // Smooth mouse-wheel horizontal scroll for the member chips strip.
  $('agents')?.addEventListener('wheel', (e) => {
    if (Math.abs(e.deltaY) > Math.abs(e.deltaX) && $('agents').scrollWidth > $('agents').clientWidth) {
      e.preventDefault();
      $('agents').scrollLeft += e.deltaY;
    }
  }, { passive: false });
  $('channel-tabs').addEventListener('click', (e) => {
    const t = e.target.closest('[data-channel]');
    if (t && state.snap) setChannel(t.dataset.channel);
  });
  $('channel-tabs').addEventListener('keydown', (e) => {
    if (!state.snap || !['ArrowRight', 'ArrowLeft'].includes(e.key)) return;
    const tabs = [...$('channel-tabs').querySelectorAll('[data-channel]')];
    const i = tabs.findIndex((t) => t.dataset.channel === state.channel);
    const next = tabs[(i + (e.key === 'ArrowRight' ? 1 : tabs.length - 1)) % tabs.length];
    e.preventDefault();
    setChannel(next.dataset.channel);
    $('channel-tabs').querySelector(`[data-channel="${CSS.escape(next.dataset.channel)}"]`)?.focus();
  });
  $('agents').addEventListener('click', (e) => {
    const c = e.target.closest('[data-agent]');
    if (!c) return;
    const name = c.dataset.agent;
    if (state.hiddenAgents.has(name)) state.hiddenAgents.delete(name); else state.hiddenAgents.add(name);
    renderAgents();
    renderFeed();
    // Keep keyboard focus on the toggled chip after the re-render.
    $('agents').querySelector(`[data-agent="${CSS.escape(name)}"]`)?.focus();
  });
  $('feed').addEventListener('click', (e) => {
    if (e.target.closest('[data-load-earlier]')) {
      if (state.historyInFlight || state.historyQueued) return;
      state.pendingJumpSeq = 0;
      const activeFilters = filtersActive();
      if (activeFilters && state.messagesOffset > 0 && state.historyError &&
          visibleMessages().length <= Math.max(FEED_PAGE_SIZE, state.feedLimit)) {
        void ensureFullHistory({ userAction: true });
        renderFeed(new Set(), { keepLimit: true });
        return;
      }
      state.stick = false;
      const nextLimit = state.feedLimit + FEED_PAGE_SIZE;
      const loadedLen = state.snap?.messages?.length || 0;
      if (!activeFilters && state.messagesOffset > 0 && nextLimit > loadedLen) {
        void requestEarlierMessages({
          limit: nextLimit - loadedLen,
          growLimit: nextLimit,
          anchorScroll: true,
          userAction: true,
        });
        renderFeed(new Set(), { keepLimit: true });
        return;
      }
      const prevBottom = document.documentElement.scrollHeight - window.scrollY;
      state.feedLimit = nextLimit;
      renderFeed(new Set(), { forceFull: true, keepLimit: true });
      window.scrollTo({ top: Math.max(0, document.documentElement.scrollHeight - prevBottom) });
      updateJump();
      return;
    }
    if (e.target.closest('[data-clear-filters]')) {
      clearFilters();
      return;
    }
    const copyCodeBtn = e.target.closest('[data-copy-code]');
    if (copyCodeBtn) {
      const codeEl = copyCodeBtn.closest('.md-code-block')?.querySelector('pre code');
      if (codeEl) {
        navigator.clipboard?.writeText(codeEl.textContent || '').then(() => {
          copyCodeBtn.textContent = 'Copied';
          setTimeout(() => { copyCodeBtn.textContent = 'Copy'; }, 1200);
        }).catch(() => {
          copyCodeBtn.textContent = 'Failed';
          setTimeout(() => { copyCodeBtn.textContent = 'Copy'; }, 1200);
        });
      }
      return;
    }
    const mentionBtn = e.target.closest('[data-mention-filter]');
    if (mentionBtn && state.snap) {
      const target = mentionBtn.dataset.mentionFilter;
      const sel = $('f-agent');
      if (sel && target) {
        sel.value = sel.value === target ? '' : target;
        sel.classList.toggle('set', !!sel.value);
        renderFeed();
      }
      return;
    }
    const chip = e.target.closest('.msg-channel[data-channel]');
    if (chip) {
      setChannel(chip.dataset.channel);
      return;
    }
    const seqRef = e.target.closest('[data-seq-ref], [data-ov-seq]');
    if (seqRef) {
      const targetSeq = Number(seqRef.dataset.seqRef || seqRef.dataset.ovSeq);
      if (targetSeq) goToPost(targetSeq);
      return;
    }
    let more = e.target.closest('.msg-more');
    // A click anywhere on a clamped Board row expands it (not on links,
    // buttons, or while selecting text).
    if (!more) {
      const row = e.target.closest('.feed .msg');
      if (!row || e.target.closest('a, button, input, [data-seq-ref]')) return;
      if (String(window.getSelection?.() || '').length) return;
      const btn = row.querySelector('.msg-more');
      if (!btn || btn.classList.contains('hidden')) return;
      more = btn;
    }
    const body = more.previousElementSibling;
    const seq = Number(more.closest('.msg').dataset.seq);
    const open = body.classList.toggle('open');
    more.textContent = open ? 'Show less' : 'Show more';
    more.setAttribute('aria-expanded', String(open));
    if (open) state.expanded.add(seq); else state.expanded.delete(seq);
    // Expanding a post grows the feed below it; don't let re-pinning to the
    // bottom scroll the post the user is reading out of view.
    if (open) state.stick = false;
  });
  $('jump-latest').addEventListener('click', () => scrollToLatest('smooth'));
  $('f-autoscroll').addEventListener('input', () => {
    if ($('f-autoscroll').checked && feedShown()) scrollToLatest();
  });
  window.addEventListener('scroll', () => {
    // Other tabs share the window's scroll position; only the feed's scrolling
    // says whether the user is following the newest post.
    if (feedShown()) state.stick = nearBottom();
    $('tab-feed').querySelector('.toolbar').classList.toggle('stuck', window.scrollY > 0);
    updateJump();
  }, { passive: true });
  // Keep --header-h (the sticky toolbar's offset) in sync with the header,
  // whose meta line can wrap, and re-pin the feed when its height changes.
  new ResizeObserver(() => {
    $('board').style.setProperty('--header-h', `${document.querySelector('.header').offsetHeight}px`);
  }).observe(document.querySelector('.header'));
  new ResizeObserver(keepPinned).observe($('feed'));
  document.querySelectorAll('.gview-btn').forEach((b) => b.addEventListener('click', () => {
    cancelAutoPlay();
    state.graphView = b.dataset.gview;
    viewport.autoFit = null;
    viewport.userTransformed = false;
    fitViewport();
    renderGraph();
  }));
  $('graph')?.addEventListener('click', (e) => {
    if (viewport.moved) return;
    const g = e.target.closest('.node');
    if (!g) return;
    cancelAutoPlay();
    const memberName = g.dataset.member;
    if (memberName) {
      selectTeamMember(memberName, { scrollMember: true });
      return;
    }
    if (g.dataset.conv) openConversation(g.dataset.conv);
  });
  $('graph')?.addEventListener('mouseover', (e) => {
    const g = e.target.closest('.node');
    const name = g?.dataset.member || null;
    if (name !== state.hoveredMember) {
      state.hoveredMember = name;
      applyGraphHighlight(state.hoveredMember || state.selectedMember);
    }
  });
  $('graph')?.addEventListener('mouseleave', () => {
    if (state.hoveredMember !== null) {
      state.hoveredMember = null;
      applyGraphHighlight(state.selectedMember);
    }
  });
  $('tasks-view')?.addEventListener('click', (e) => {
    const modeBtn = e.target.closest('[data-tasks-mode]');
    if (modeBtn) {
      const nextMode = modeBtn.dataset.tasksMode === 'group' ? 'group' : 'status';
      if (state.tasksMode !== nextMode) {
        state.tasksMode = nextMode;
        if (state.snap) renderTasks();
      }
      return;
    }
    const filterBtn = e.target.closest('[data-tasks-filter]');
    if (filterBtn) {
      const next = filterBtn.dataset.tasksFilter || 'all';
      if (state.tasksFilter !== next) {
        state.tasksFilter = next;
        if (state.snap) renderTasks();
      }
      return;
    }
    const seqBtn = e.target.closest('[data-go-seq]');
    if (seqBtn) {
      e.stopPropagation();
      goToPost(Number(seqBtn.dataset.goSeq));
      return;
    }
    const openBtn = e.target.closest('[data-open-thread]');
    if (openBtn) {
      e.stopPropagation();
      openConversation(openBtn.dataset.openThread);
      return;
    }
    const boardBtn = e.target.closest('[data-view-board]');
    if (boardBtn) {
      e.stopPropagation();
      const target = boardBtn.dataset.viewBoard;
      const sel = $('f-agent');
      if (sel && target) {
        sel.value = target;
        syncCustomSelect('f-agent');
      }
      selectTab('feed', false, true);
      if (state.snap) renderFeed();
      return;
    }
  });
  $('members')?.addEventListener('click', (e) => {
    const openBtn = e.target.closest('[data-open-thread]');
    if (openBtn) {
      e.stopPropagation();
      openConversation(openBtn.dataset.openThread);
      return;
    }
    const boardBtn = e.target.closest('[data-view-board]');
    if (boardBtn) {
      e.stopPropagation();
      const target = boardBtn.dataset.viewBoard;
      const sel = $('f-agent');
      if (sel && target) {
        sel.value = target;
        syncCustomSelect('f-agent');
      }
      selectTab('feed', false, true);
      if (state.snap) renderFeed();
      return;
    }
  });
  // Zoom, pan, card interaction & fit controls on the Team graph canvas.
  $('graph-zoom-in')?.addEventListener('click', () => { cancelAutoPlay(); zoomViewport(1.2); });
  $('graph-zoom-out')?.addEventListener('click', () => { cancelAutoPlay(); zoomViewport(1 / 1.2); });
  $('graph-zoom-fit')?.addEventListener('click', () => { cancelAutoPlay(); fitViewport(); });
  $('flow-maneuver')?.addEventListener('click', (e) => {
    const btn = e.target.closest('[data-seq-ref]');
    if (btn) goToPost(Number(btn.dataset.seqRef));
  });
  const flowCanvas = $('flow-canvas');
  if (flowCanvas) {
    flowCanvas.addEventListener('mouseover', (e) => {
      const card = e.target.closest('.flow-card[data-member]');
      const name = card?.dataset.member || null;
      if (name !== state.hoveredMember) {
        state.hoveredMember = name;
        applyGraphHighlight(state.hoveredMember || state.selectedMember);
      }
    });
    flowCanvas.addEventListener('mouseleave', () => {
      if (state.hoveredMember !== null) {
        state.hoveredMember = null;
        applyGraphHighlight(state.selectedMember);
      }
    });
    flowCanvas.addEventListener('click', (e) => {
      if (viewport.moved) return;
      if (e.target.closest('[data-flow-expand-completed]')) {
        state.flowCompletedExpanded = !state.flowCompletedExpanded;
        if (state.snap) renderGraph();
        return;
      }
      const card = e.target.closest('.flow-card[data-member]');
      if (!card) return;
      cancelAutoPlay();
      selectTeamMember(card.dataset.member, { scrollMember: true });
    });
  }
  const canvasWrap = $('team-canvas-wrap');
  if (canvasWrap) {
    canvasWrap.addEventListener('wheel', (e) => {
      if (!e.ctrlKey && !e.metaKey && Math.abs(e.deltaY) < 2) return;
      e.preventDefault();
      cancelAutoPlay();
      const factor = e.deltaY < 0 ? 1.12 : 1 / 1.12;
      zoomViewport(factor, e.clientX, e.clientY);
    }, { passive: false });
    canvasWrap.addEventListener('pointerdown', (e) => {
      if (e.button !== 0 || e.target.closest('button, .graph-zoom-controls, .flow-card')) return;
      viewport.dragging = true;
      viewport.moved = false;
      viewport.startX = e.clientX;
      viewport.startY = e.clientY;
      viewport.origTx = viewport.tx;
      viewport.origTy = viewport.ty;
      canvasWrap.classList.add('panning');
    });
    window.addEventListener('pointermove', (e) => {
      if (!viewport.dragging) return;
      const dx = e.clientX - viewport.startX;
      const dy = e.clientY - viewport.startY;
      if (Math.abs(dx) > 4 || Math.abs(dy) > 4) {
        viewport.moved = true;
        cancelAutoPlay();
      }
      if (viewport.moved) {
        viewport.userTransformed = true;
        viewport.tx = viewport.origTx + dx;
        viewport.ty = viewport.origTy + dy;
        applyViewport();
      }
    });
    window.addEventListener('pointerup', () => {
      if (!viewport.dragging) return;
      viewport.dragging = false;
      canvasWrap.classList.remove('panning');
      setTimeout(() => { viewport.moved = false; }, 0);
    });
  }
  // Draggable horizontal splitter between Graph pane and Members pane.
  const splitter = $('team-splitter');
  const graphPane = $('team-graph-pane');
  if (splitter && graphPane) {
    let splitting = false;
    let startY = 0;
    let startH = 0;
    splitter.addEventListener('pointerdown', (e) => {
      e.preventDefault();
      splitting = true;
      startY = e.clientY;
      startH = graphPane.getBoundingClientRect().height;
      splitter.classList.add('dragging');
      document.body.style.userSelect = 'none';
    });
    window.addEventListener('pointermove', (e) => {
      if (!splitting) return;
      const minH = 180;
      const maxH = Math.max(260, Math.floor(window.innerHeight * 0.72));
      const nextH = Math.max(minH, Math.min(maxH, Math.round(startH + (e.clientY - startY))));
      graphPane.style.height = `${nextH}px`;
      graphPane.classList.add('resized');
    });
    window.addEventListener('pointerup', () => {
      if (!splitting) return;
      splitting = false;
      splitter.classList.remove('dragging');
      document.body.style.userSelect = '';
      if (state.snap && state.tab === 'team') renderGraph();
    });
  }
  $('replay-caption')?.addEventListener('click', (e) => {
    const seqRef = e.target.closest('[data-seq-ref], [data-ov-seq]');
    if (seqRef) {
      const targetSeq = Number(seqRef.dataset.seqRef || seqRef.dataset.ovSeq);
      if (targetSeq) goToPost(targetSeq);
    }
  });
  document.querySelectorAll('.raw-btn').forEach((b) => b.addEventListener('click', () => {
    state.rawKind = b.dataset.raw;
    if (state.snap) renderRaw();
  }));
  $('raw-copy').addEventListener('click', async () => {
    const label = $('raw-copy-label');
    try {
      await navigator.clipboard.writeText($('raw').textContent);
      label.textContent = 'Copied';
    } catch {
      label.textContent = 'Copy failed';
    }
    setTimeout(() => { label.textContent = 'Copy'; }, 1200);
  });
  $('g-all')?.addEventListener('input', () => state.snap && renderGraph());
  $('g-hide-inactive')?.addEventListener('input', () => state.snap && renderGraph());
  $('replay-play')?.addEventListener('click', () => state.snap && replayToggle());
  $('replay-start')?.addEventListener('click', () => state.snap && replaySeek(0));
  $('replay-back')?.addEventListener('click', () => state.snap && replaySeek((replay.idx ?? totalGraphCount()) - 1));
  $('replay-fwd')?.addEventListener('click', () => state.snap && replaySeek((replay.idx ?? totalGraphCount()) + 1));
  $('replay-live')?.addEventListener('click', () => state.snap && replayLive());
  $('replay-slider')?.addEventListener('input', (e) => state.snap && replaySeek(parseInt(e.target.value, 10)));
  $('graph-export-gif')?.addEventListener('click', () => state.snap && exportGraphGif());
  $('gif-modal-close')?.addEventListener('click', closeGifModal);
  $('gif-modal')?.addEventListener('click', (e) => {
    if (e.target === $('gif-modal')) closeGifModal();
  });
  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape') {
      if (document.querySelector('.cselect.open')) {
        e.preventDefault();
        closeAllCustomSelects();
        return;
      }
      if ($('gif-modal') && !$('gif-modal').classList.contains('hidden')) {
        e.preventDefault();
        closeGifModal();
        return;
      }
    }
  });
  const wakeIfVisible = () => {
    if (isHidden()) {
      wasHidden = true;
      if (isRemoteHost()) {
        clearTimeout(pollTimer); pollTimer = 0;
        clearTimeout(bootstrapTimer); bootstrapTimer = 0;
      }
      return false;
    }
    if (!wasHidden) return false;
    if (ov.bootstrap === null && !bootstrapTimer) loadBootstrap();
    poll();
    return true;
  };
  let resizeRaf = 0;
  document.addEventListener('visibilitychange', wakeIfVisible);
  window.addEventListener('resize', () => {
    cancelAnimationFrame(resizeRaf);
    if (wakeIfVisible() || isHidden()) return;
    resizeRaf = requestAnimationFrame(() => {
      if (isHidden() || !state.snap) return;
      if (state.tab === 'overview') renderOverviewFlow();
      if (state.tab === 'feed') {
        measureClamps();
        keepPinned();
      } else {
        state.clampsDirty = true;
      }
    });
  });

  // URL params: ?tab=overview|feed|members|team|graph|raw; ?replay=N;
  // ?narrator=plain; ?conversationId=X stands in for the pane's conversation
  // when the page is opened standalone.
  if (urlTabChosen) selectTab(initialTab, false, true);
  if (params.get('replay'))
    replay.idx = parseInt(params.get('replay'), 10) || 0;
  if ($('replay-play')) {
    $('replay-play').innerHTML = ICON.play;
    $('replay-play').dataset.icon = 'play';
  }
  poll();
  // Member state and the date shown on clock times change with the clock, so
  // refresh them on a ticker.
  setInterval(() => {
    if (isHidden() || !state.snap || state.view !== 'board') return;
    renderMeta();
    if (state.tab === 'tasks') renderTasks();
    if (state.tab === 'members') renderMembers();
    if (state.tab === 'overview') renderOverviewChrome();
  }, 5000);
})();
