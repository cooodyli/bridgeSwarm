import { resolveSwarmGlyphClassName } from "./utils.ts";

export interface SwarmGlyphProps {
  readonly className?: string;
  /**
   * When true: awake 22x18 chibi pixel bee in a lively tilted airborne posture with 2-frame double-wing flapping and a calm green dot.
   * When false: resting 22x18 chibi pixel bee with gentle breathing float, closed eye, and a softly drifting pixel "z".
   */
  readonly active?: boolean;
  /**
   * Optional worker roster name. When set, renders a crownless worker chibi-bee tinted
   * deterministically with the exact same palette as Hive Board (`bees.js`).
   */
  readonly workerName?: string | undefined;
}

type Pixel = readonly [number, number, string];

const WORKER_PALETTE = [
  "#3b82f6", // cobalt
  "#10b981", // emerald
  "#8b5cf6", // violet
  "#ec4899", // rose
  "#06b6d4", // cyan
  "#f97316", // tangerine
  "#6366f1", // indigo
  "#14b8a6", // teal
  "#a855f7", // orchid
  "#0ea5e9", // sky
];

function hashWorkerName(name: string): number {
  let h = 2166136261;
  for (let i = 0; i < name.length; i += 1) {
    h ^= name.charCodeAt(i);
    h = Math.imul(h, 16777619);
  }
  return h >>> 0;
}

function mixHex(hexA: string, hexB: string, t: number): string {
  const parse = (hex: string): [number, number, number] => {
    const clean = hex.replace("#", "");
    const n = parseInt(clean, 16);
    return [(n >> 16) & 255, (n >> 8) & 255, n & 255];
  };
  const [r1, g1, b1] = parse(hexA);
  const [r2, g2, b2] = parse(hexB);
  const r = Math.round(r1 + (r2 - r1) * t);
  const g = Math.round(g1 + (g2 - g1) * t);
  const b = Math.round(b1 + (b2 - b1) * t);
  return `rgb(${r},${g},${b})`;
}

const O = "#3d2422"; // warm dark-chocolate outline
const H = "#fff2b2"; // bright cream-tinted specular highlight
const Y = "#f7c948"; // warm golden-amber mid-tone
const D = "#dd9a2c"; // soft amber belly shadow
const S = "#523228"; // warm dark-brown bee stripe
const B = "#ff9fb2"; // rosy pink cheek

const CROWN_PIXELS: ReadonlyArray<Pixel> = [
  [6, 3, "#ffe88a"], [8, 3, "#ffe88a"], [10, 3, "#ffe88a"],
  [6, 4, "#e6a62c"], [7, 4, "#f7c948"], [8, 4, "#e5536a"], [9, 4, "#f7c948"], [10, 4, "#e6a62c"],
];

const WO = "#5b9be0"; // crisp sky-blue wing outline
const WM = "#b7dcff"; // translucent mid sky-blue wing fill
const WH = "#f0f8ff"; // bright ice-white inner wing highlight
const WB = "#93c5fd"; // slightly deeper tint for back wing layer

// Original 22x18 plump chibi bee body silhouette (eye slot x=5..6, y=9..10 swapped by active state).
const BODY_PIXELS: ReadonlyArray<Pixel> = [
  // Delicate curved forehead antennae
  [3, 5, O], [2, 4, O], [1, 4, O],
  [4, 4, O], [4, 3, O], [3, 3, O],

  // Top outline (y=5)
  [5, 5, O], [6, 5, O], [7, 5, O], [8, 5, O], [9, 5, O], [10, 5, O], [11, 5, O], [12, 5, O], [13, 5, O], [14, 5, O], [15, 5, O],

  // Upper curve (y=6)
  [4, 6, O], [5, 6, H], [6, 6, H], [7, 6, H], [8, 6, H], [9, 6, H], [10, 6, Y], [11, 6, S], [12, 6, S], [13, 6, Y], [14, 6, Y], [15, 6, Y], [16, 6, O],

  // Upper body (y=7)
  [3, 7, O], [4, 7, H], [5, 7, H], [6, 7, H], [7, 7, Y], [8, 7, Y], [9, 7, Y], [10, 7, Y], [11, 7, S], [12, 7, S], [13, 7, Y], [14, 7, Y], [15, 7, S], [16, 7, S], [17, 7, O],

  // Chubby mid-upper body (y=8)
  [2, 8, O], [3, 8, H], [4, 8, H], [5, 8, Y], [6, 8, Y], [7, 8, Y], [8, 8, Y], [9, 8, Y], [10, 8, Y], [11, 8, S], [12, 8, S], [13, 8, Y], [14, 8, Y], [15, 8, S], [16, 8, S], [17, 8, Y], [18, 8, O],

  // Mid body row 1 (y=9, eye at x=5..6)
  [2, 9, O], [3, 9, Y], [4, 9, Y], [7, 9, Y], [8, 9, Y], [9, 9, Y], [10, 9, Y], [11, 9, S], [12, 9, S], [13, 9, Y], [14, 9, Y], [15, 9, S], [16, 9, S], [17, 9, Y], [18, 9, O],

  // Mid body row 2 + cute stinger nub (y=10, eye at x=5..6)
  [2, 10, O], [3, 10, Y], [4, 10, Y], [7, 10, Y], [8, 10, Y], [9, 10, Y], [10, 10, Y], [11, 10, S], [12, 10, S], [13, 10, Y], [14, 10, Y], [15, 10, S], [16, 10, S], [17, 10, Y], [18, 10, O], [19, 10, O], [20, 10, O],

  // Rosy cheek + mid-lower body (y=11)
  [2, 11, O], [3, 11, B], [4, 11, B], [5, 11, Y], [6, 11, Y], [7, 11, Y], [8, 11, Y], [9, 11, Y], [10, 11, Y], [11, 11, S], [12, 11, S], [13, 11, Y], [14, 11, Y], [15, 11, S], [16, 11, S], [17, 11, Y], [18, 11, O],

  // Plump lower body (y=12)
  [2, 12, O], [3, 12, Y], [4, 12, Y], [5, 12, Y], [6, 12, Y], [7, 12, Y], [8, 12, Y], [9, 12, Y], [10, 12, Y], [11, 12, S], [12, 12, S], [13, 12, Y], [14, 12, Y], [15, 12, S], [16, 12, S], [17, 12, D], [18, 12, O],

  // Shaded belly curve (y=13)
  [3, 13, O], [4, 13, D], [5, 13, D], [6, 13, D], [7, 13, D], [8, 13, D], [9, 13, D], [10, 13, D], [11, 13, S], [12, 13, S], [13, 13, D], [14, 13, D], [15, 13, S], [16, 13, S], [17, 13, O],

  // Bottom belly shadow (y=14)
  [4, 14, O], [5, 14, D], [6, 14, D], [7, 14, D], [8, 14, D], [9, 14, D], [10, 14, D], [11, 14, S], [12, 14, S], [13, 14, D], [14, 14, D], [15, 14, D], [16, 14, O],

  // Bottom outline (y=15)
  [5, 15, O], [6, 15, O], [7, 15, O], [8, 15, O], [9, 15, O], [10, 15, O], [11, 15, O], [12, 15, O], [13, 15, O], [14, 15, O], [15, 15, O],
];

// Expressive 2x2 awake eye with 1px white sparkle
const EYE_OPEN: ReadonlyArray<Pixel> = [
  [5, 9, "#ffffff"],
  [6, 9, "#261514"],
  [5, 10, "#261514"],
  [6, 10, "#261514"],
];

// Calm closed resting eye
const EYE_SLEEP: ReadonlyArray<Pixel> = [
  [5, 9, Y],
  [6, 9, Y],
  [5, 10, O],
  [6, 10, O],
];

// Soft slate pixel "z" floating top-left when resting
const SLEEP_Z: ReadonlyArray<Pixel> = [
  [0, 0, "#8b95a5"],
  [1, 0, "#8b95a5"],
  [2, 0, "#8b95a5"],
  [1, 1, "#8b95a5"],
  [0, 2, "#8b95a5"],
  [1, 2, "#8b95a5"],
  [2, 2, "#8b95a5"],
];

// Wing frame A: fuller double-layered translucent wings resting gracefully above the back
const WING_REST: ReadonlyArray<Pixel> = [
  // Back wing (offset upper-right)
  [15, 2, WO], [16, 2, WO], [17, 2, WO],
  [14, 3, WO], [15, 3, WM], [16, 3, WB], [17, 3, WB], [18, 3, WO],
  [17, 4, WB], [18, 4, WB], [19, 4, WO],
  [18, 5, WO],
  // Front wing (rounded, bright ice-white core)
  [12, 3, WO], [13, 3, WO], [14, 3, WO],
  [11, 4, WO], [12, 4, WH], [13, 4, WH], [14, 4, WM], [15, 4, WM], [16, 4, WO],
  [11, 5, WO], [12, 5, WH], [13, 5, WM], [14, 5, WM], [15, 5, WM], [16, 5, WM], [17, 5, WO],
  [12, 6, WO], [13, 6, WM], [14, 6, WM], [15, 6, WM], [16, 6, WO],
];

// Wing frame B: high-arching double-layered sky-blue wings raised during flap
const WING_UP: ReadonlyArray<Pixel> = [
  // Tall front wing arching high
  [12, 0, WO], [13, 0, WO], [14, 0, WO],
  [11, 1, WO], [12, 1, WH], [13, 1, WH], [14, 1, WM], [15, 1, WO],
  [11, 2, WO], [12, 2, WH], [13, 2, WH], [14, 2, WM], [15, 2, WM], [16, 2, WO],
  [11, 3, WO], [12, 3, WH], [13, 3, WM], [14, 3, WM], [15, 3, WM], [16, 3, WO],
  [12, 4, WO], [13, 4, WM], [14, 4, WM], [15, 4, WO],
  [13, 5, WO], [14, 5, WO],
  // Offset back wing flaring behind
  [17, 1, WO], [18, 1, WO],
  [16, 2, WO], [17, 2, WM], [18, 2, WB], [19, 2, WO],
  [16, 3, WO], [17, 3, WB], [18, 3, WB], [19, 3, WO],
  [16, 4, WO], [17, 4, WB], [18, 4, WO],
  [15, 5, WO], [16, 5, WO],
];

export function SwarmGlyph({ className, active = false, workerName }: SwarmGlyphProps) {
  const isWorker = Boolean(workerName && workerName.trim() !== "" && workerName !== "coordinator");
  const baseHex = isWorker
    ? WORKER_PALETTE[hashWorkerName(workerName!.trim()) % WORKER_PALETTE.length]!
    : Y;
  const hiColor = isWorker ? mixHex(baseHex, "#ffffff", 0.52) : H;
  const midColor = isWorker ? mixHex(baseHex, "#ffffff", 0.14) : Y;
  const darkColor = isWorker ? mixHex(baseHex, "#1e1b4b", 0.24) : D;

  const mapFill = (fill: string) => {
    if (!isWorker) return fill;
    if (fill === H) return hiColor;
    if (fill === Y) return midColor;
    if (fill === D) return darkColor;
    return fill;
  };

  const eyePixels = active ? EYE_OPEN : EYE_SLEEP;

  return (
    <span className={resolveSwarmGlyphClassName(className)}>
      <svg
        xmlns="http://www.w3.org/2000/svg"
        viewBox="0 0 22 18"
        shapeRendering="crispEdges"
        aria-hidden
        className="h-full w-full overflow-visible"
      >
        <style>{`
          @keyframes sw-flap-a { 0%, 49% { opacity: 1; } 50%, 100% { opacity: 0; } }
          @keyframes sw-flap-b { 0%, 49% { opacity: 0; } 50%, 100% { opacity: 1; } }
          @keyframes sw-hover {
            0%, 100% { transform: translateY(0px) rotate(-7deg); }
            50% { transform: translateY(-1.4px) rotate(-10deg); }
          }
          @keyframes sw-breathe {
            0%, 100% { transform: translateY(0px) rotate(-4deg); }
            50% { transform: translateY(-0.6px) rotate(-3deg); }
          }
          @keyframes sw-z-float {
            0%, 100% { transform: translate(0px, 0px); opacity: 0.45; }
            50% { transform: translate(0.7px, -1.2px); opacity: 0.95; }
          }
          @media (prefers-reduced-motion: reduce) {
            .sw-wing-a { animation: none !important; opacity: 1 !important; }
            .sw-wing-b { animation: none !important; opacity: 0 !important; }
            .sw-bee-active { animation: none !important; transform: rotate(-7deg) !important; }
            .sw-bee-idle { animation: none !important; transform: rotate(-4deg) !important; }
            .sw-sleep-z { animation: none !important; opacity: 0.75 !important; }
          }
        `}</style>
        <g
          className={active ? "sw-bee-active" : "sw-bee-idle"}
          style={{
            transformOrigin: "11px 10px",
            transform: active ? "rotate(-7deg)" : "rotate(-4deg)",
            animation: active
              ? "sw-hover 1.3s ease-in-out infinite"
              : "sw-breathe 2.8s ease-in-out infinite",
          }}
        >
          <g>
            {!isWorker
              ? CROWN_PIXELS.map(([x, y, fill], idx) => (
                  <rect key={`c-${idx}`} x={x} y={y} width="1" height="1" fill={fill} />
                ))
              : null}
            {BODY_PIXELS.map(([x, y, fill], idx) => (
              <rect key={idx} x={x} y={y} width="1" height="1" fill={mapFill(fill)} />
            ))}
            {eyePixels.map(([x, y, fill], idx) => (
              <rect key={`e-${idx}`} x={x} y={y} width="1" height="1" fill={mapFill(fill)} />
            ))}
          </g>
          <g
            className="sw-wing-a"
            style={active ? { animation: "sw-flap-a 0.20s steps(1, end) infinite" } : undefined}
          >
            {WING_REST.map(([x, y, fill], idx) => (
              <rect key={idx} x={x} y={y} width="1" height="1" fill={fill} />
            ))}
          </g>
          {active ? (
            <g
              className="sw-wing-b"
              style={{ opacity: 0, animation: "sw-flap-b 0.20s steps(1, end) infinite" }}
            >
              {WING_UP.map(([x, y, fill], idx) => (
                <rect key={idx} x={x} y={y} width="1" height="1" fill={fill} />
              ))}
            </g>
          ) : null}
        </g>
        {!active ? (
          <g
            className="sw-sleep-z"
            style={{ animation: "sw-z-float 2.2s ease-in-out infinite" }}
          >
            {SLEEP_Z.map(([x, y, fill], idx) => (
              <rect key={`z-${idx}`} x={x} y={y} width="1" height="1" fill={fill} />
            ))}
          </g>
        ) : null}
      </svg>
      {active ? (
        <span
          aria-hidden
          className="absolute -top-0.5 -left-1 size-1.5 rounded-full bg-[#63984f] ring-1 ring-background dark:bg-[#7aae66]"
        />
      ) : null}
    </span>
  );
}
