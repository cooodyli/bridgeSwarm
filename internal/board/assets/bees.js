/*
 * BridgeSwarm — Clean-Room 22x18 Chibi Pixel-Bee Engine & Authentic Provider Icons
 * MIT Licensed — 100% original pixel art.
 */
(() => {
  'use strict';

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
  const COORD_COLOR = '#f59e0b';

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

  function hexToRgb(hex) {
    const clean = String(hex || '#3b82f6').replace('#', '');
    const n = parseInt(clean.length === 3 ? clean.replace(/(.)/g, '$1$1') : clean, 16);
    if (Number.isNaN(n)) return [59, 130, 246];
    return [(n >> 16) & 255, (n >> 8) & 255, n & 255];
  }

  function mixHex(hexA, hexB, t) {
    const [r1, g1, b1] = hexToRgb(hexA);
    const [r2, g2, b2] = hexToRgb(hexB);
    const r = Math.round(r1 + (r2 - r1) * t);
    const g = Math.round(g1 + (g2 - g1) * t);
    const b = Math.round(b1 + (b2 - b1) * t);
    return `rgb(${r},${g},${b})`;
  }

  // Brand-new original 22x18 plump chibi pixel-art bee (NO stick legs, NO antennae).
  // Shifted cleanly so fuller double-layered wings arch gracefully above the back.
  const CHIBI_GRID = [
    '......................', // 0
    '......................', // 1
    '......C..C..C.........', // 2
    '......CCCGCCC.........', // 3
    '.......OOOOO..........', // 4
    '.....OOOOOOOOO........', // 5
    '....OOHHHHBBBBOO......', // 6
    '...OHHHHBBBBSSBBBO....', // 7
    '..OOHHHBBBBSSBBBSSBO..', // 8
    '..OOBBBBBBBSSBBBSSBO..', // 9
    '..OOBBBBBBBSSBBBSSBOT.', // 10
    '..OOBKBBBBBSSBBBSSBO..', // 11
    '...OODDDDDDSSDDSSDO...', // 12
    '....OODDDDDDDDDDDO....', // 13
    '.....OOOOOOOOOOOO.....', // 14
    '......................', // 15
    '......................', // 16
    '......................', // 17
  ];

  // Expressive double-layered translucent sky-blue pixel wings
  // (front wing + offset back wing with #5b9be0 outline, #b7dcff fill, #f0f8ff highlight).
  const WING_UP = {
    outline: [
      // back wing (higher, slightly right)
      [14, 0], [15, 0], [16, 0], [13, 1], [17, 1], [17, 2], [17, 3], [16, 4],
      // front wing (fuller rounded arch)
      [10, 1], [11, 1], [12, 1], [9, 2], [13, 2], [9, 3], [14, 3], [9, 4], [14, 4], [10, 5], [11, 5], [12, 5], [13, 5],
    ],
    fill: [
      [14, 1], [15, 1], [16, 1], [14, 2], [15, 2], [16, 2], [15, 3], [16, 3], [15, 4],
      [10, 2], [11, 2], [12, 2], [10, 3], [11, 3], [12, 3], [13, 3], [10, 4], [11, 4], [12, 4], [13, 4],
    ],
    hi: [
      [14, 1], [15, 1], [11, 2], [12, 2], [11, 3],
    ],
  };

  const WING_DOWN = {
    outline: [
      // back wing swept lower
      [15, 3], [16, 3], [17, 3], [18, 4], [18, 5], [17, 6], [16, 6],
      // front wing swept down-back
      [11, 4], [12, 4], [13, 4], [14, 4], [10, 5], [15, 5], [10, 6], [15, 6], [11, 7], [12, 7], [13, 7], [14, 7],
    ],
    fill: [
      [15, 4], [16, 4], [17, 4], [16, 5], [17, 5],
      [11, 5], [12, 5], [13, 5], [14, 5], [11, 6], [12, 6], [13, 6], [14, 6],
    ],
    hi: [
      [12, 5], [13, 5], [16, 4],
    ],
  };

  const WING_REST = {
    outline: [
      // back wing tucked
      [14, 2], [15, 2], [16, 2], [17, 3], [17, 4], [16, 5],
      // front wing gently arched
      [11, 3], [12, 3], [13, 3], [10, 4], [14, 4], [10, 5], [15, 5], [11, 6], [12, 6], [13, 6], [14, 6],
    ],
    fill: [
      [14, 3], [15, 3], [16, 3], [15, 4], [16, 4],
      [11, 4], [12, 4], [13, 4], [11, 5], [12, 5], [13, 5], [14, 5],
    ],
    hi: [
      [12, 4], [13, 4], [15, 3],
    ],
  };

  // Delicate curved pixel antennae (forehead curving up-left, zero collision with crown).
  const WORKER_ANTENNAE = [
    [5, 4], [4, 3], [3, 3],
    [8, 4], [7, 3], [6, 2],
  ];
  const COORD_ANTENNAE = [
    [4, 5], [3, 4], [2, 4],
    [5, 4], [4, 3], [3, 2],
  ];

  // Subtle soft-slate pixel 'z' floating top-left for standalone sprites.
  const SLEEP_Z = [
    [1, 1], [2, 1], [3, 1],
    [2, 2],
    [1, 3], [2, 3], [3, 3],
  ];

  const spriteCache = new Map();

  function beeSrc(name, status = 'waiting', frame = 0, isCoord = false, { includeZ = true } = {}) {
    const coord = Boolean(isCoord || name === 'coordinator');
    const isNeeds = status === 'needs_you';
    const st = (status === 'working' || isNeeds) ? 'working' : (status === 'killed' ? 'killed' : 'waiting');
    const fr = st === 'working' ? (frame ? 1 : 0) : 0;
    const baseHex = st === 'killed' ? '#94a3b8' : memberColor(name, coord);
    const zFlag = includeZ && st === 'waiting' ? 'Z' : 'N';
    const cacheKey = `${coord ? 'C' : 'W'}|${baseHex}|${st}|${fr}|${zFlag}`;
    if (spriteCache.has(cacheKey)) return spriteCache.get(cacheKey);

    const canvas = document.createElement('canvas');
    canvas.width = 22;
    canvas.height = 18;
    const ctx = canvas.getContext('2d');
    if (!ctx) return '';

    const palette = {
      O: st === 'killed' ? '#475569' : '#3d2422',
      H: st === 'killed' ? '#cbd5e1' : mixHex(baseHex, '#fffbeb', 0.54),
      B: baseHex,
      D: st === 'killed' ? '#64748b' : mixHex(baseHex, '#3d2422', 0.24),
      S: st === 'killed' ? '#475569' : '#4a2c26',
      K: st === 'killed' ? '#cbd5e1' : '#ff9fb2',
      C: '#facc15',
      G: '#ef4444',
      T: st === 'killed' ? '#475569' : '#4a2c26',
    };

    // 1. Draw body pixels (with coordinator crown only when coord === true)
    for (let y = 0; y < 18; y++) {
      const row = CHIBI_GRID[y];
      for (let x = 0; x < 22; x++) {
        const ch = row[x];
        if (ch === '.') continue;
        if ((ch === 'C' || ch === 'G') && !coord) continue;
        if (y === 4 && !coord && (x >= 7 && x <= 11)) continue;
        ctx.fillStyle = palette[ch] || palette.B;
        ctx.fillRect(x, y, 1, 1);
      }
    }

    // 1b. Draw delicate curved antennae on forehead (positioned clear of coordinator's golden crown)
    ctx.fillStyle = palette.O;
    const antennae = coord ? COORD_ANTENNAE : WORKER_ANTENNAE;
    for (const [ax, ay] of antennae) ctx.fillRect(ax, ay, 1, 1);

    // 2. Draw expressive eye (2x2 with 1px white sparkle when working; calm closed lash when resting)
    if (st === 'working') {
      ctx.fillStyle = '#261412';
      ctx.fillRect(5, 9, 2, 2);
      ctx.fillStyle = '#ffffff';
      ctx.fillRect(5, 9, 1, 1);
    } else {
      ctx.fillStyle = palette.O;
      ctx.fillRect(5, 10, 2, 1);
    }

    // 3. Draw fuller double-layered translucent sky-blue wings
    const wing = st === 'working' ? (fr === 0 ? WING_UP : WING_DOWN) : WING_REST;
    ctx.fillStyle = st === 'killed' ? 'rgba(100,116,139,0.55)' : 'rgba(91,155,224,0.92)';
    for (const [wx, wy] of wing.outline) ctx.fillRect(wx, wy, 1, 1);
    ctx.fillStyle = st === 'killed' ? 'rgba(203,213,225,0.55)' : 'rgba(183,220,255,0.88)';
    for (const [wx, wy] of wing.fill) ctx.fillRect(wx, wy, 1, 1);
    ctx.fillStyle = st === 'killed' ? 'rgba(241,245,249,0.65)' : 'rgba(240,248,255,0.96)';
    for (const [wx, wy] of wing.hi) ctx.fillRect(wx, wy, 1, 1);

    // 4. Subtle soft-slate 'z' top-left for standalone <img> uses
    if (includeZ && st === 'waiting') {
      ctx.fillStyle = 'rgba(148,163,184,0.92)';
      for (const [zx, zy] of SLEEP_Z) ctx.fillRect(zx, zy, 1, 1);
    }

    const url = canvas.toDataURL('image/png');
    spriteCache.set(cacheKey, url);
    return url;
  }

  // ---------- Authentic Provider SVG Marks (Ported from T3 Code) ----------

  const OPENAI_LOGO_PATH =
    'M252.794 108.802C289.191 99.0484 326.265 110.305 351.148 135.135C385.113 126.072 422.85 134.862 449.492 161.505C476.136 188.149 484.925 225.888 475.862 259.85V259.854C500.696 284.735 511.95 321.81 502.198 358.207C492.447 394.602 464.161 421.084 430.215 430.217C421.083 464.162 394.603 492.448 358.206 502.199C321.812 511.951 284.734 500.693 259.852 475.864C225.887 484.927 188.15 476.137 161.507 449.495C134.864 422.851 126.073 385.111 135.136 351.149C110.304 326.266 99.0496 289.192 108.801 252.795C118.552 216.4 146.84 189.918 180.784 180.785C189.917 146.841 216.396 118.553 252.794 108.802ZM374.292 407.145C374.292 411.271 372.092 415.086 368.517 417.148L283.723 466.102C302.487 480.585 327.555 486.459 352.217 479.852C386.997 470.532 410.068 439.312 410.555 405.006V317.717C410.555 315.08 409.125 312.621 406.843 311.303L374.292 292.509V407.145ZM251.868 415.897C248.296 417.959 243.893 417.959 240.317 415.897L155.526 366.942C152.366 390.436 159.811 415.08 177.866 433.136H177.863C203.325 458.594 241.896 462.962 271.85 446.232L347.449 402.586C349.735 401.268 351.148 398.8 351.148 396.163V358.579L251.868 415.897ZM368.602 220.628C366.319 219.309 363.474 219.318 361.191 220.637L328.641 239.431L427.921 296.749C431.496 298.811 433.697 302.627 433.697 306.752V404.661C455.622 395.654 473.244 376.881 479.851 352.218C489.169 317.442 473.668 281.85 444.201 264.274L368.602 220.628ZM177.303 206.34C155.377 215.348 137.756 234.122 131.148 258.783C121.832 293.561 137.331 329.153 166.799 346.727L242.398 390.373C244.68 391.692 247.525 391.684 249.807 390.366L282.357 371.572L183.078 314.253C179.504 312.189 177.303 308.375 177.303 304.251V206.34ZM259.849 279.145V331.858L305.5 358.213L351.15 331.858V279.145L305.5 252.789L259.849 279.145ZM327.276 144.9C308.512 130.418 283.445 124.543 258.782 131.15C224.002 140.471 200.931 171.691 200.445 205.995V293.286C200.445 295.923 201.875 298.381 204.158 299.7L236.707 318.493V203.856C236.707 199.731 238.909 195.916 242.483 193.853L327.276 144.9ZM433.137 177.867C407.675 152.407 369.103 148.038 339.149 164.769L263.55 208.415C261.265 209.734 259.852 212.202 259.852 214.838V252.423L359.132 195.105C362.703 193.041 367.108 193.041 370.682 195.105L455.473 244.06C458.635 220.567 451.189 195.922 433.135 177.867H433.137Z';

  const CLAUDE_LOGO_PATH =
    'm50.228 170.321 50.357-28.257.843-2.463-.843-1.361h-2.462l-8.426-.518-28.775-.778-24.952-1.037-24.175-1.296-6.092-1.297L0 125.796l.583-3.759 5.12-3.434 7.324.648 16.202 1.101 24.304 1.685 17.629 1.037 26.118 2.722h4.148l.583-1.685-1.426-1.037-1.101-1.037-25.147-17.045-27.22-18.017-14.258-10.37-7.713-5.25-3.888-4.925-1.685-10.758 7-7.713 9.397.649 2.398.648 9.527 7.323 20.35 15.75L94.817 91.9l3.889 3.24 1.555-1.102.195-.777-1.75-2.917-14.453-26.118-15.425-26.572-6.87-11.018-1.814-6.61c-.648-2.723-1.102-4.991-1.102-7.778l7.972-10.823L71.42 0 82.05 1.426l4.472 3.888 6.61 15.101 10.694 23.786 16.591 32.34 4.861 9.592 2.592 8.879.973 2.722h1.685v-1.556l1.36-18.211 2.528-22.36 2.463-28.776.843-8.1 4.018-9.722 7.971-5.25 6.222 2.981 5.12 7.324-.713 4.73-3.046 19.768-5.962 30.98-3.889 20.739h2.268l2.593-2.593 10.499-13.934 17.628-22.036 7.778-8.749 9.073-9.657 5.833-4.601h11.018l8.1 12.055-3.628 12.443-11.342 14.388-9.398 12.184-13.48 18.147-8.426 14.518.778 1.166 2.01-.194 30.46-6.481 16.462-2.982 19.637-3.37 8.88 4.148.971 4.213-3.5 8.62-20.998 5.184-24.628 4.926-36.682 8.685-.454.324.519.648 16.526 1.555 7.065.389h17.304l32.21 2.398 8.426 5.574 5.055 6.805-.843 5.184-12.962 6.611-17.498-4.148-40.83-9.721-14-3.5h-1.944v1.167l11.666 11.406 21.387 19.314 26.767 24.887 1.36 6.157-3.434 4.86-3.63-.518-23.526-17.693-9.073-7.972-20.545-17.304h-1.36v1.814l4.73 6.935 25.017 37.59 1.296 11.536-1.814 3.76-6.481 2.268-7.13-1.297-14.647-20.544-15.1-23.138-12.185-20.739-1.49.843-7.194 77.448-3.37 3.953-7.778 2.981-6.48-4.925-3.436-7.972 3.435-15.749 4.148-20.544 3.37-16.333 3.046-20.285 1.815-6.74-.13-.454-1.49.194-15.295 20.999-23.267 31.433-18.406 19.702-4.407 1.75-7.648-3.954.713-7.064 4.277-6.286 25.47-32.405 15.36-20.092 9.917-11.6-.065-1.686h-.583L44.07 198.125l-12.055 1.555-5.185-4.86.648-7.972 2.463-2.593 20.35-13.999-.064.065Z';

  const CURSOR_LOGO_PATH =
    'M457.43,125.94L244.42,2.96c-6.84-3.95-15.28-3.95-22.12,0L9.3,125.94c-5.75,3.32-9.3,9.46-9.3,16.11v247.99c0,6.65,3.55,12.79,9.3,16.11l213.01,122.98c6.84,3.95,15.28,3.95,22.12,0l213.01-122.98c5.75-3.32,9.3-9.46,9.3-16.11v-247.99c0-6.65-3.55-12.79-9.3-16.11h-.01ZM444.05,151.99l-205.63,356.16c-1.39,2.4-5.06,1.42-5.06-1.36v-233.21c0-4.66-2.49-8.97-6.53-11.31L24.87,145.67c-2.4-1.39-1.42-5.06,1.36-5.06h411.26c5.84,0,9.49,6.33,6.57,11.39h-.01Z';

  const COPILOT_LOGO_PATH =
    'M23.922 16.992c-.861 1.495-5.859 5.023-11.922 5.023-6.063 0-11.061-3.528-11.922-5.023A.641.641 0 0 1 0 16.736v-2.869a.841.841 0 0 1 .053-.22c.372-.935 1.347-2.292 2.605-2.656.167-.429.414-1.055.644-1.517a10.195 10.195 0 0 1-.052-1.086c0-1.331.282-2.499 1.132-3.368.397-.406.89-.717 1.474-.952 1.399-1.136 3.392-2.093 6.122-2.093 2.731 0 4.767.957 6.166 2.093.584.235 1.077.546 1.474.952.85.869 1.132 2.037 1.132 3.368 0 .368-.014.733-.052 1.086.246.49.493 1.117.644 1.517 1.258.364 2.233 1.721 2.605 2.656a.832.832 0 0 1 .053.22v2.869a.641.641 0 0 1-.078.256ZM12.172 11h-.344a4.323 4.323 0 0 1-.355.508C10.703 12.455 9.555 13 7.965 13c-1.725 0-2.989-.359-3.782-1.259a2.005 2.005 0 0 1-.085-.104L4 11.741v6.585c1.435.779 4.514 2.179 8 2.179 3.486 0 6.565-1.4 8-2.179v-6.585l-.098-.104s-.033.045-.085.104c-.793.9-2.057 1.259-3.782 1.259-1.59 0-2.738-.545-3.508-1.492a4.323 4.323 0 0 1-.355-.508ZM9 14.5a1 1 0 0 1 1 1v2a1 1 0 0 1-2 0v-2a1 1 0 0 1 1-1Zm6 0a1 1 0 0 1 1 1v2a1 1 0 0 1-2 0v-2a1 1 0 0 1 1-1Z';

  function classifyProvider(model, driver, source) {
    const m = String(model || '').toLowerCase();
    const d = `${driver || ''} ${source || ''}`.toLowerCase();
    const raw = `${m} ${d}`;
    // Antigravity models & drivers take priority over generic Gemini.
    if (/(?:antigravity|\bagy\b)/.test(d) || /(?:gemini-4-(?:neon|carbon|helium|hydrogen)|orchestrator|antigravity|\bagy\b)/.test(m)) {
      return { cls: 'antigravity', label: 'Antigravity' };
    }
    if (/(?:codex|openai|\bgpt[\w.-]*|\bo[134](?:-[\w.-]+)?)/.test(raw)) {
      return { cls: 'openai', label: 'OpenAI' };
    }
    if (/(?:claude|anthropic|sonnet|opus|haiku)/.test(raw)) {
      return { cls: 'anthropic', label: 'Claude' };
    }
    if (/cursor/.test(raw)) {
      return { cls: 'cursor', label: 'Cursor' };
    }
    if (/copilot/.test(raw)) {
      return { cls: 'copilot', label: 'GitHub Copilot' };
    }
    if (/opencode/.test(raw)) {
      return { cls: 'opencode', label: 'OpenCode' };
    }
    if (/kiro/.test(raw)) {
      return { cls: 'kiro', label: 'Kiro' };
    }
    if (/gemini/.test(raw)) {
      return { cls: 'gemini', label: 'Gemini' };
    }
    return { cls: 'cli', label: 'CLI' };
  }

  let gradUid = 0;
  function providerIconSvg(kind, size = 12) {
    const s = Number(size) || 12;
    if (kind === 'antigravity') {
      const uid = `bsag${++gradUid}`;
      const p = 'M144.248 149.062C151.748 154.688 162.998 150.938 152.685 140.625C121.748 110.625 128.31 28.125 89.8727 28.125C51.4352 28.125 57.9977 110.625 27.0602 140.625C15.8102 151.875 27.9977 154.688 35.4977 149.062C64.5602 129.375 62.6852 94.6875 89.8727 94.6875C117.06 94.6875 115.185 129.375 144.248 149.062Z';
      return `<svg class="prov-svg prov-antigravity" viewBox="16 22 148 138" width="${s}" height="${s}" fill="none" shape-rendering="geometricPrecision" aria-hidden="true">` +
        `<defs>` +
        `<clipPath id="${uid}_c"><path d="${p}"/></clipPath>` +
        `<radialGradient id="${uid}_g" cx="46" cy="74" r="62" gradientUnits="userSpaceOnUse"><stop offset="0%" stop-color="#00B95C"/><stop offset="48%" stop-color="#00B95C" stop-opacity="0.88"/><stop offset="100%" stop-color="#00B95C" stop-opacity="0"/></radialGradient>` +
        `<radialGradient id="${uid}_y" cx="84" cy="34" r="56" gradientUnits="userSpaceOnUse"><stop offset="0%" stop-color="#FFE432"/><stop offset="45%" stop-color="#FBBC04" stop-opacity="0.9"/><stop offset="100%" stop-color="#FBBC04" stop-opacity="0"/></radialGradient>` +
        `<radialGradient id="${uid}_r" cx="128" cy="52" r="58" gradientUnits="userSpaceOnUse"><stop offset="0%" stop-color="#FC413D"/><stop offset="45%" stop-color="#FC413D" stop-opacity="0.88"/><stop offset="100%" stop-color="#FC413D" stop-opacity="0"/></radialGradient>` +
        `<radialGradient id="${uid}_b" cx="128" cy="142" r="82" gradientUnits="userSpaceOnUse"><stop offset="0%" stop-color="#3186FF"/><stop offset="50%" stop-color="#3186FF" stop-opacity="0.85"/><stop offset="100%" stop-color="#3186FF" stop-opacity="0"/></radialGradient>` +
        `</defs>` +
        `<g clip-path="url(#${uid}_c)">` +
        `<rect x="16" y="22" width="148" height="138" fill="#3186FF"/>` +
        `<rect x="16" y="22" width="148" height="138" fill="url(#${uid}_g)"/>` +
        `<rect x="16" y="22" width="148" height="138" fill="url(#${uid}_y)"/>` +
        `<rect x="16" y="22" width="148" height="138" fill="url(#${uid}_r)"/>` +
        `<rect x="16" y="22" width="148" height="138" fill="url(#${uid}_b)"/>` +
        `</g></svg>`;
    }
    if (kind === 'openai') {
      return `<svg class="prov-svg prov-openai" viewBox="100 100 411 411" width="${s}" height="${s}" aria-hidden="true">` +
        `<path fill="currentColor" fill-rule="evenodd" clip-rule="evenodd" d="${OPENAI_LOGO_PATH}"/></svg>`;
    }
    if (kind === 'anthropic') {
      return `<svg class="prov-svg prov-anthropic" viewBox="0 0 256 257" width="${s}" height="${s}" aria-hidden="true">` +
        `<path fill="#d97757" d="${CLAUDE_LOGO_PATH}"/></svg>`;
    }
    if (kind === 'gemini') {
      const id = `bs-gm-${++gradUid}`;
      return `<svg class="prov-svg prov-gemini" viewBox="0 0 24 24" width="${s}" height="${s}" fill="none" aria-hidden="true">` +
        `<defs><linearGradient id="${id}" x1="4" y1="4" x2="20" y2="20" gradientUnits="userSpaceOnUse">` +
        `<stop offset="0%" stop-color="#4285f4"/><stop offset="100%" stop-color="#9b72cb"/>` +
        `</linearGradient></defs>` +
        `<path d="M12 2.5C13.2 8.2 15.8 10.8 21.5 12c-5.7 1.2-8.3 3.8-9.5 9.5-1.2-5.7-3.8-8.3-9.5-9.5 5.7-1.2 8.3-3.8 9.5-9.5Z" fill="url(#${id})"/></svg>`;
    }
    if (kind === 'cursor') {
      return `<svg class="prov-svg prov-cursor" viewBox="0 0 466.73 532.09" width="${s}" height="${s}" aria-hidden="true">` +
        `<path fill="currentColor" d="${CURSOR_LOGO_PATH}"/></svg>`;
    }
    if (kind === 'copilot') {
      return `<svg class="prov-svg prov-copilot" viewBox="0 0 24 24" width="${s}" height="${s}" aria-hidden="true">` +
        `<path fill="currentColor" d="${COPILOT_LOGO_PATH}"/></svg>`;
    }
    if (kind === 'opencode') {
      return `<svg class="prov-svg prov-opencode" viewBox="0 0 24 24" width="${s}" height="${s}" fill="none" aria-hidden="true">` +
        `<rect x="3" y="3" width="18" height="18" rx="4" stroke="currentColor" stroke-width="2.2"/>` +
        `<rect x="8" y="8" width="8" height="8" rx="1.5" fill="currentColor"/></svg>`;
    }
    if (kind === 'kiro') {
      return `<svg class="prov-svg prov-kiro" viewBox="0 0 1200 1200" width="${s}" height="${s}" fill="none" aria-hidden="true">` +
        `<rect width="1200" height="1200" rx="260" fill="#9046FF"/>` +
        `<path d="M398.554 818.914C316.315 1001.03 491.477 1046.74 620.672 940.156C658.687 1059.66 801.052 970.473 852.234 877.795C964.787 673.567 919.318 465.357 907.64 422.374C827.637 129.443 427.623 128.946 358.8 423.865C342.651 475.544 342.402 534.18 333.458 595.051C328.986 625.86 325.507 645.488 313.83 677.785C306.873 696.424 297.68 712.819 282.773 740.645C259.915 783.881 269.604 867.113 387.87 823.883L399.051 818.914H398.554Z" fill="#fff"/>` +
        `<circle cx="636" cy="486" r="42" fill="#000"/><circle cx="771" cy="486" r="42" fill="#000"/></svg>`;
    }
    return `<svg class="prov-svg prov-cli" viewBox="0 0 16 16" width="${s}" height="${s}" fill="none" aria-hidden="true">` +
      `<path stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" d="M3 4.5 6.5 8 3 11.5M8.5 11.5h4.5"/></svg>`;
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

  const PIXEL_Z_SVG = '<svg class="bee-z" viewBox="0 0 5 5" width="7" height="7" aria-hidden="true"><path fill="currentColor" d="M0 0h4v1H3v1H2v1h2v1H0V3h1V2h1V1H0z"/></svg>';

  function renderAvatar(member, { size = 42, showProvider = true, showStatusDot = true, source = '' } = {}) {
    const name = typeof member === 'string' ? member : (member?.name || '?');
    const isCoord = Boolean(member?.role === 'coordinator' || name === 'coordinator');
    const status = member?.killed ? 'killed' : (member?.status || 'waiting');
    const isWorking = status === 'working';
    const isNeedsYou = status === 'needs_you';
    const isFlapping = isWorking || isNeedsYou;
    const isSleeping = !isFlapping && status !== 'killed';
    const isKilled = status === 'killed';
    const color = memberColor(name, isCoord);
    const imgW = Math.round(size * 0.78);
    const imgH = Math.round(imgW * (18 / 22));
    const f0 = beeSrc(name, status, 0, isCoord, { includeZ: false });
    const spriteHtml = isFlapping
      ? `<span class="bee-stack"><img class="bee-px f0" src="${f0}" width="${imgW}" height="${imgH}" alt=""><img class="bee-px f1" src="${beeSrc(name, 'working', 1, isCoord, { includeZ: false })}" width="${imgW}" height="${imgH}" alt=""></span>`
      : `<span class="bee-rest-wrap"><img class="bee-px" src="${f0}" width="${imgW}" height="${imgH}" alt=""></span>`;

    const zHtml = isSleeping ? PIXEL_Z_SVG : '';

    const dotHtml = showStatusDot
      ? `<span class="chat-av-dot ${escHtml(status)}${isWorking ? ' is-live' : ''}" title="${escHtml(status)}"></span>`
      : '';

    let provHtml = '';
    if (showProvider && member && (member.model || member.driver || source)) {
      const prov = classifyProvider(member.model, member.driver, source);
      const iconSize = size >= 40 ? 11 : 10;
      provHtml = `<span class="chat-av-prov" title="${escHtml(prov.label + (member.model ? ' · ' + member.model : ''))}">${providerIconSvg(prov.cls, iconSize)}</span>`;
    }

    const cls = [
      'chat-av',
      'bee-av',
      isCoord ? 'is-coord' : '',
      isWorking ? 'is-working' : '',
      isNeedsYou ? 'is-needs-you' : '',
      isSleeping ? 'is-sleeping' : '',
      isKilled ? 'is-killed' : '',
      size <= 36 ? 'sm' : 'lg',
    ].filter(Boolean).join(' ');

    const beeKey = `${status}|${member?.model || ''}|${member?.driver || ''}|${source || ''}`;
    return `<span class="${cls}" style="--av:${escHtml(color)};width:${size}px;height:${size}px" data-member="${escHtml(name)}" data-bee-key="${escHtml(beeKey)}" aria-hidden="true">${spriteHtml}${zHtml}${dotHtml}${provHtml}</span>`;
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
