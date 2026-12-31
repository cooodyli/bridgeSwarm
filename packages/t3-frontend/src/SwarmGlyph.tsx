import { resolveSwarmGlyphClassName } from "./utils.ts";

export interface SwarmGlyphProps {
  readonly className?: string;
  /**
   * When true: awake 16x16 pixel queen-bee with bright open eye, 2-frame flapping wings, and a calm green status dot.
   * When false: resting 16x16 pixel queen-bee with closed eye and a tiny pixel "z".
   */
  readonly active?: boolean;
}

type Pixel = readonly [number, number, string];

const O = "#3b2314"; // deep espresso outline
const H = "#fff0a8"; // soft buttercream highlight
const Y = "#f5c842"; // warm honey gold
const D = "#d99626"; // rich amber belly shade
const S = "#4a2e1b"; // cocoa stripe
const B = "#f59aa8"; // soft rose cheek

// Original 16x16 pixel queen-bee body (eye slot x=4..5, y=9..10 swapped by active state).
const BODY_PIXELS: ReadonlyArray<Pixel> = [
  // 3-point crown
  [3, 4, "#ffe47a"], [5, 4, "#ffe47a"], [7, 4, "#ffe47a"],
  [3, 5, "#e8a825"], [4, 5, "#e8a825"], [5, 5, "#e04f5f"], [6, 5, "#e8a825"], [7, 5, "#e8a825"],

  // Top outline
  [4, 6, O], [5, 6, O], [6, 6, O], [7, 6, O], [8, 6, O], [9, 6, O], [10, 6, O], [11, 6, O],

  // Row 7: upper head + dorsal stripe
  [3, 7, O], [4, 7, H], [5, 7, H], [6, 7, H], [7, 7, H], [8, 7, S], [9, 7, S], [10, 7, Y], [11, 7, Y], [12, 7, O],

  // Row 8: upper body
  [2, 8, O], [3, 8, H], [4, 8, H], [5, 8, Y], [6, 8, Y], [7, 8, Y], [8, 8, S], [9, 8, S], [10, 8, Y], [11, 8, Y], [12, 8, S], [13, 8, O],

  // Row 9: mid body (eye at x=4..5)
  [2, 9, O], [3, 9, Y], [6, 9, Y], [7, 9, Y], [8, 9, S], [9, 9, S], [10, 9, Y], [11, 9, Y], [12, 9, S], [13, 9, O],

  // Row 10: mid body + stinger (eye at x=4..5)
  [2, 10, O], [3, 10, Y], [6, 10, Y], [7, 10, Y], [8, 10, S], [9, 10, S], [10, 10, Y], [11, 10, Y], [12, 10, S], [13, 10, O], [14, 10, O],

  // Row 11: cheek blush + lower body
  [2, 11, O], [3, 11, B], [4, 11, Y], [5, 11, Y], [6, 11, Y], [7, 11, Y], [8, 11, S], [9, 11, S], [10, 11, Y], [11, 11, Y], [12, 11, S], [13, 11, O],

  // Row 12: shaded belly
  [3, 12, O], [4, 12, D], [5, 12, D], [6, 12, D], [7, 12, D], [8, 12, S], [9, 12, S], [10, 12, D], [11, 12, D], [12, 12, O],

  // Bottom outline
  [4, 13, O], [5, 13, O], [6, 13, O], [7, 13, O], [8, 13, O], [9, 13, O], [10, 13, O], [11, 13, O],
];

// Awake eye (dark pupil with bright specular highlight)
const EYE_OPEN: ReadonlyArray<Pixel> = [
  [4, 9, "#ffffff"],
  [5, 9, "#1f1410"],
  [4, 10, "#1f1410"],
  [5, 10, "#1f1410"],
];

// Resting eye (closed lash line)
const EYE_SLEEP: ReadonlyArray<Pixel> = [
  [4, 9, Y],
  [5, 9, Y],
  [4, 10, O],
  [5, 10, O],
];

// Tiny pixel "z" floating above the head when resting
const SLEEP_Z: ReadonlyArray<Pixel> = [
  [0, 2, "#8a94a6"],
  [1, 2, "#8a94a6"],
  [2, 2, "#8a94a6"],
  [1, 3, "#8a94a6"],
  [0, 4, "#8a94a6"],
  [1, 4, "#8a94a6"],
  [2, 4, "#8a94a6"],
];

// Wing frame A: folded resting wing
const WING_REST: ReadonlyArray<Pixel> = [
  [9, 5, "#5b84c4"],
  [10, 5, "#5b84c4"],
  [11, 5, "#5b84c4"],
  [12, 5, "#5b84c4"],
  [10, 6, "#c7e0ff"],
  [11, 6, "#dbeafe"],
  [12, 6, "#c7e0ff"],
  [13, 6, "#5b84c4"],
];

// Wing frame B: raised ice-blue flapping wing
const WING_UP: ReadonlyArray<Pixel> = [
  [11, 2, "#3b82f6"],
  [12, 2, "#3b82f6"],
  [10, 3, "#3b82f6"],
  [11, 3, "#e0f2fe"],
  [12, 3, "#bae6fd"],
  [13, 3, "#3b82f6"],
  [9, 4, "#3b82f6"],
  [10, 4, "#e0f2fe"],
  [11, 4, "#f0f9ff"],
  [12, 4, "#bae6fd"],
  [13, 4, "#3b82f6"],
  [9, 5, "#3b82f6"],
  [10, 5, "#93c5fd"],
  [11, 5, "#93c5fd"],
  [12, 5, "#3b82f6"],
];

export function SwarmGlyph({ className, active = false }: SwarmGlyphProps) {
  const eyePixels = active ? EYE_OPEN : EYE_SLEEP;

  return (
    <span className={resolveSwarmGlyphClassName(className)}>
      <svg
        xmlns="http://www.w3.org/2000/svg"
        viewBox="0 0 16 16"
        shapeRendering="crispEdges"
        aria-hidden
        className="h-full w-full overflow-visible"
      >
        {active ? (
          <style>{`
            @keyframes sw-flap-a { 0%, 49% { opacity: 1; } 50%, 100% { opacity: 0; } }
            @keyframes sw-flap-b { 0%, 49% { opacity: 0; } 50%, 100% { opacity: 1; } }
            @media (prefers-reduced-motion: reduce) {
              .sw-wing-a { animation: none !important; opacity: 1 !important; }
              .sw-wing-b { animation: none !important; opacity: 0 !important; }
            }
          `}</style>
        ) : null}
        <g>
          {BODY_PIXELS.map(([x, y, fill], idx) => (
            <rect key={idx} x={x} y={y} width="1" height="1" fill={fill} />
          ))}
          {eyePixels.map(([x, y, fill], idx) => (
            <rect key={`e-${idx}`} x={x} y={y} width="1" height="1" fill={fill} />
          ))}
          {!active
            ? SLEEP_Z.map(([x, y, fill], idx) => (
                <rect key={`z-${idx}`} x={x} y={y} width="1" height="1" fill={fill} />
              ))
            : null}
        </g>
        <g
          className="sw-wing-a"
          style={active ? { animation: "sw-flap-a 0.24s steps(1, end) infinite" } : undefined}
        >
          {WING_REST.map(([x, y, fill], idx) => (
            <rect key={idx} x={x} y={y} width="1" height="1" fill={fill} />
          ))}
        </g>
        {active ? (
          <g
            className="sw-wing-b"
            style={{ opacity: 0, animation: "sw-flap-b 0.24s steps(1, end) infinite" }}
          >
            {WING_UP.map(([x, y, fill], idx) => (
              <rect key={idx} x={x} y={y} width="1" height="1" fill={fill} />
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
