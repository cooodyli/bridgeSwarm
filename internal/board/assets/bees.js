/*
 * BridgeSwarm — Clean-Room 16x16 Pixel-Bee Sprite Engine & Provider Icons
 * MIT Licensed — 100% original pixel art and inline SVG marks.
 */
(() => {
  'use strict';

  // Curated, high-contrast deterministic palette for worker members.
  const WORKER_PALETTE = [
    '#3b82f6', // cobalt
    '#10b981', // emerald
    '#8b5cf6', // violet
    '#ec4899', // rose
    '#06b6d4', // cyan
    '#f97316', // tangerine
    '#6366f1', // indigo
    '#14b8a6', // teal
    '#a855f7', // orchid
    '#0ea5e9', // sky
  ];
  const COORD_COLOR = '#d97706';

  function hashName(name) {
    const s = String(name || '');
    let h = 2166136261;
    for (let i = 0; i < s.length; i++) {
      h ^= s.charCodeAt(i);
      h = Math.imul(h, 16777619);
    }
    return h >>> 0;
  }

  function memberColor(name, isCoord = false) {
    if (isCoord || name === 'coordinator') return COORD_COLOR;
    return WORKER_PALETTE[hashName(name) % WORKER_PALETTE.length];
  }

  // Lighten/darken hex helper for crisp pixel-art shading.
  function shadeHex(hex, factor) {
    const clean = String(hex || '#3b82f6').replace('#', '');
    const n = parseInt(clean.length === 3 ? clean.replace(/(.)/g, '$1$1') : clean, 16);
    if (Number.isNaN(n)) return '#3b82f6';
    const r = Math.max(0, Math.min(255, Math.round(((n >> 16) & 255) * factor)));
    const g = Math.max(0, Math.min(255, Math.round(((n >> 8) & 255) * factor)));
    const b = Math.max(0, Math.min(255, Math.round((n & 255) * factor)));
    return `rgb(${r},${g},${b})`;
  }

  // Original 16x16 chunky pixel-art bee template:
  //   '.' transparent
  //   'O' dark charcoal outline (#1e1e24)
  //   'B' main role-colored body stripe
  //   'H' bright highlight on top of body
  //   'S' dark charcoal bee stripe
  //   'F' warm face tone
  //   'E' eye pixel (open vs closed handled dynamically)
  //   'C' coordinator 3-point golden crown (only rendered when isCoord)
  //   'T' stinger tip
  const BASE_GRID = [
    '................',
    '....C.C.C.......',
    '....CCCCC.......',
    '.....O...O......',
    '......O.O.......',
    '....OOOOOOO.....',
    '...OOHHHBBBO....',
    '..OOFBBSSBBBO...',
    '..OFEBBSSBBBOT..',
    '..OOFBBSSBBBO...',
    '...OOBBBBBBO....',
    '....OOOOOOO.....',
    '.....O...O......',
    '................',
    '................',
    '................',
  ];

  // 2-frame translucent ice-blue wings (original 16x16 coordinates).
  const WING_UP = [
    [6, 3], [7, 3], [8, 3],
    [6, 4], [7, 4], [8, 4], [9, 4],
    [7, 5], [8, 5], [9, 5],
  ];
  const WING_DOWN = [
    [7, 5], [8, 5], [9, 5], [10, 5],
    [8, 6], [9, 6], [10, 6],
  ];
  const WING_REST = [
    [7, 4], [8, 4], [9, 4],
    [8, 5], [9, 5],
  ];

  // Tiny pixel 'z' in upper-right when waiting/parked.
  const SLEEP_Z = [
    [12, 2], [13, 2], [14, 2],
    [13, 3],
    [12, 4], [13, 4], [14, 4],
  ];

  const spriteCache = new Map();

  function beeSrc(name, status = 'waiting', frame = 0, isCoord = false) {
    const coord = Boolean(isCoord || name === 'coordinator');
    const st = status === 'working' ? 'working' : (status === 'killed' ? 'killed' : 'waiting');
    const fr = st === 'working' ? (frame ? 1 : 0) : 0;
    const baseHex = st === 'killed' ? '#71717a' : memberColor(name, coord);
    const cacheKey = `${coord ? 'C' : 'W'}|${baseHex}|${st}|${fr}`;
    if (spriteCache.has(cacheKey)) return spriteCache.get(cacheKey);

    const canvas = document.createElement('canvas');
    canvas.width = 16;
    canvas.height = 16;
    const ctx = canvas.getContext('2d');
    if (!ctx) return '';

    const colors = {
      O: st === 'killed' ? '#3f3f46' : '#18181b',
      B: baseHex,
      H: shadeHex(baseHex, 1.24),
      S: st === 'killed' ? '#52525b' : '#27272a',
      F: st === 'killed' ? '#d4d4d8' : '#fef3c7',
      E: st === 'killed' ? '#52525b' : '#09090b',
      C: '#facc15',
      T: st === 'killed' ? '#52525b' : '#3f3f46',
    };

    const yShift = st === 'working' && fr === 1 ? -1 : 0;

    // Draw wings behind/top of torso.
    const wings = st === 'working' ? (fr === 0 ? WING_UP : WING_DOWN) : WING_REST;
    ctx.fillStyle = st === 'killed' ? 'rgba(161,161,170,0.45)' : 'rgba(186,230,253,0.88)';
    for (const [wx, wy] of wings) {
      ctx.fillRect(wx, wy + yShift, 1, 1);
    }

    // Draw body pixels.
    for (let y = 0; y < 16; y++) {
      const row = BASE_GRID[y];
      for (let x = 0; x < 16; x++) {
        const ch = row[x];
        if (ch === '.') continue;
        if (ch === 'C' && !coord) continue;
        if (ch === 'E') {
          if (st === 'waiting' || st === 'killed') {
            // Calm closed eye (horizontal pixel dash).
            ctx.fillStyle = colors.O;
            ctx.fillRect(x, y + yShift, 1, 1);
          } else {
            ctx.fillStyle = colors.E;
            ctx.fillRect(x, y + yShift, 1, 1);
          }
          continue;
        }
        ctx.fillStyle = colors[ch] || colors.B;
        ctx.fillRect(x, y + yShift, 1, 1);
      }
    }

    // Tiny pixel 'z' when resting.
    if (st === 'waiting') {
      ctx.fillStyle = 'rgba(148,163,184,0.95)';
      for (const [zx, zy] of SLEEP_Z) {
        ctx.fillRect(zx, zy, 1, 1);
      }
    }

    const url = canvas.toDataURL('image/png');
    spriteCache.set(cacheKey, url);
    return url;
  }

  // ---------- Provider classification & original crisp inline SVG marks ----------

  function classifyProvider(model, driver) {
    const raw = `${model || ''} ${driver || ''}`.toLowerCase();
    if (/(?:codex|openai|\bgpt[\w.-]*|\bo[134](?:-[\w.-]+)?)/.test(raw)) {
      return { cls: 'openai', label: 'OpenAI' };
    }
    if (/(?:claude|anthropic|sonnet|opus|haiku)/.test(raw)) {
      return { cls: 'anthropic', label: 'Anthropic' };
    }
    if (/(?:antigravity|\bagy\b)/.test(raw)) {
      return { cls: 'antigravity', label: 'Antigravity' };
    }
    if (/gemini/.test(raw)) {
      return { cls: 'gemini', label: 'Gemini' };
    }
    return { cls: 'cli', label: 'CLI' };
  }

  let gradUid = 0;
  function providerIconSvg(kind, size = 12) {
    const s = Number(size) || 12;
    if (kind === 'openai') {
      // Clean geometric 6-petal rosette mark.
      return `<svg class="prov-svg prov-openai" width="${s}" height="${s}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">` +
        `<circle cx="12" cy="12" r="3.2"/>` +
        `<path d="M12 3.2v5.2M12 15.6v5.2M4.4 7.6l4.5 2.6M15.1 13.8l4.5 2.6M19.6 7.6l-4.5 2.6M8.9 13.8l-4.5 2.6"/>` +
        `</svg>`;
    }
    if (kind === 'anthropic') {
      // Warm coral starburst mark.
      return `<svg class="prov-svg prov-anthropic" width="${s}" height="${s}" viewBox="0 0 24 24" fill="none" stroke="#d97757" stroke-width="2.2" stroke-linecap="round" aria-hidden="true">` +
        `<path d="M12 3v18M4.5 7.5l15 9M19.5 7.5l-15 9"/>` +
        `</svg>`;
    }
    if (kind === 'antigravity') {
      const id = `bs-ag-${++gradUid}`;
      // Original rainbow-arch "A" mark.
      return `<svg class="prov-svg prov-antigravity" width="${s}" height="${s}" viewBox="0 0 24 24" fill="none" aria-hidden="true">` +
        `<defs><linearGradient id="${id}" x1="3" y1="20" x2="21" y2="4" gradientUnits="userSpaceOnUse">` +
        `<stop offset="0%" stop-color="#3b82f6"/><stop offset="50%" stop-color="#8b5cf6"/><stop offset="100%" stop-color="#10b981"/>` +
        `</linearGradient></defs>` +
        `<path d="M5 19L12 4l7 15" stroke="url(#${id})" stroke-width="2.6" stroke-linecap="round" stroke-linejoin="round"/>` +
        `<path d="M8.5 14.5h7" stroke="url(#${id})" stroke-width="2.2" stroke-linecap="round"/>` +
        `</svg>`;
    }
    if (kind === 'gemini') {
      const id = `bs-gm-${++gradUid}`;
      // Original 4-point sparkle star.
      return `<svg class="prov-svg prov-gemini" width="${s}" height="${s}" viewBox="0 0 24 24" fill="none" aria-hidden="true">` +
        `<defs><linearGradient id="${id}" x1="4" y1="4" x2="20" y2="20" gradientUnits="userSpaceOnUse">` +
        `<stop offset="0%" stop-color="#60a5fa"/><stop offset="100%" stop-color="#a855f7"/>` +
        `</linearGradient></defs>` +
        `<path d="M12 2.5C13.2 8.2 15.8 10.8 21.5 12c-5.7 1.2-8.3 3.8-9.5 9.5-1.2-5.7-3.8-8.3-9.5-9.5 5.7-1.2 8.3-3.8 9.5-9.5Z" fill="url(#${id})"/>` +
        `</svg>`;
    }
    // Clean terminal prompt mark for generic CLI drivers.
    return `<svg class="prov-svg prov-cli" width="${s}" height="${s}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">` +
      `<path d="m6 8 4 4-4 4M12 16h6"/>` +
      `</svg>`;
  }

  function formatModelLabel(model) {
    let s = String(model || '').trim();
    if (!s) return '';
    s = s
      .replace(/^(?:codex|openai|antigravity|agy|anthropic|claude|google|models)\//i, '')
      .replace(/-preview$/i, '');
    if (/^gpt-/i.test(s)) {
      return 'GPT-' + s.slice(4).split('-').map((p) => (p ? p[0].toUpperCase() + p.slice(1) : '')).join('-');
    }
    if (/^o[134](?:-|$)/i.test(s)) return s.toLowerCase();
    return s.split('-').map((p) => (p ? p[0].toUpperCase() + p.slice(1) : '')).join(' ');
  }

  function escHtml(v) {
    return String(v ?? '')
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;');
  }

  function renderAvatar(member, { size = 42, showProvider = true, showStatusDot = true } = {}) {
    const name = typeof member === 'string' ? member : (member?.name || '?');
    const isCoord = Boolean(member?.role === 'coordinator' || name === 'coordinator');
    const status = member?.killed ? 'killed' : (member?.status || 'waiting');
    const isWorking = status === 'working';
    const isKilled = status === 'killed';
    const color = memberColor(name, isCoord);
    const imgSize = Math.round(size * 0.68);
    const f0 = beeSrc(name, status, 0, isCoord);
    const spriteHtml = isWorking
      ? `<span class="bee-stack"><img class="bee-px f0" src="${f0}" width="${imgSize}" height="${imgSize}" alt=""><img class="bee-px f1" src="${beeSrc(name, 'working', 1, isCoord)}" width="${imgSize}" height="${imgSize}" alt=""></span>`
      : `<img class="bee-px" src="${f0}" width="${imgSize}" height="${imgSize}" alt="">`;

    const dotHtml = showStatusDot
      ? `<span class="chat-av-dot ${escHtml(status)}${isWorking ? ' is-live' : ''}" title="${escHtml(status)}"></span>`
      : '';

    let provHtml = '';
    if (showProvider && member && (member.model || member.driver)) {
      const prov = classifyProvider(member.model, member.driver);
      const iconSize = size >= 40 ? 11 : 10;
      provHtml = `<span class="chat-av-prov" title="${escHtml(prov.label + (member.model ? ' · ' + member.model : ''))}">${providerIconSvg(prov.cls, iconSize)}</span>`;
    }

    const cls = [
      'chat-av',
      'bee-av',
      isCoord ? 'is-coord' : '',
      isWorking ? 'is-working' : '',
      isKilled ? 'is-killed' : '',
      size <= 36 ? 'sm' : 'lg',
    ].filter(Boolean).join(' ');

    const beeKey = `${status}|${member?.model || ''}|${member?.driver || ''}`;
    return `<span class="${cls}" style="--av:${escHtml(color)};width:${size}px;height:${size}px" data-member="${escHtml(name)}" data-bee-key="${escHtml(beeKey)}" aria-hidden="true">${spriteHtml}${dotHtml}${provHtml}</span>`;
  }

  window.BridgeBees = {
    beeSrc,
    memberColor,
    classifyProvider,
    providerIconSvg,
    formatModelLabel,
    renderAvatar,
  };
})();
