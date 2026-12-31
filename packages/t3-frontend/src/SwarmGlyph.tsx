import { resolveSwarmGlyphClassName } from "./utils.ts";

export interface SwarmGlyphProps {
  readonly className?: string;
  /**
   * When true: awake 22x18 chibi pixel queen-bee with bright open eye, 2-frame flapping ice-blue wings, and a calm green dot.
   * When false: resting 22x18 chibi pixel queen-bee with calm closed eye and a soft pixel "z".
   */
  readonly active?: boolean;
}

type Pixel = readonly [number, number, string];

const O = "#3d2422"; // warm dark-chocolate outline
const H = "#fff2b2"; // bright cream-tinted specular highlight
const Y = "#f7c948"; // warm golden-amber mid-tone
const D = "#dd9a2c"; // soft amber belly shadow
const S = "#523228"; // warm dark-brown bee stripe
const B = "#ff9fb2"; // rosy pink cheek

// Original 22x18 plump chibi queen-bee silhouette (eye slot x=5..6, y=9..10 swapped by active state).
const BODY_PIXELS: ReadonlyArray<Pixel> = [
  // Neat 3-point golden crown with tiny ruby gem
  [5, 3, "#ffe88a"], [7, 3, "#ffe88a"], [9, 3, "#ffe88a"],
  [5, 4, "#e6a62c"], [6, 4, "#f7c948"], [7, 4, "#e5536a"], [8, 4, "#f7c948"], [9, 4, "#e6a62c"],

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
  [1, 2, "#8b95a5"],
  [2, 2, "#8b95a5"],
  [3, 2, "#8b95a5"],
  [2, 3, "#8b95a5"],
  [1, 4, "#8b95a5"],
  [2, 4, "#8b95a5"],
  [3, 4, "#8b95a5"],
];

// Wing frame A: fluffy folded ice-blue wing resting along the upper-right back
const WING_REST: ReadonlyArray<Pixel> = [
  [13, 4, "#6b93c9"], [14, 4, "#6b93c9"], [15, 4, "#6b93c9"], [16, 4, "#6b93c9"], [17, 4, "#6b93c9"],
  [12, 5, "#6b93c9"], [13, 5, "#eef7ff"], [14, 5, "#d9ecff"], [15, 5, "#eef7ff"], [16, 5, "#d9ecff"], [17, 5, "#c4e0ff"], [18, 5, "#6b93c9"],
  [13, 6, "#6b93c9"], [14, 6, "#c4e0ff"], [15, 6, "#d9ecff"], [16, 6, "#c4e0ff"], [17, 6, "#6b93c9"], [18, 6, "#6b93c9"],
];

// Wing frame B: fluffy raised translucent sky-blue flapping wing
const WING_UP: ReadonlyArray<Pixel> = [
  [14, 1, "#4f8ef7"], [15, 1, "#4f8ef7"], [16, 1, "#4f8ef7"],
  [13, 2, "#4f8ef7"], [14, 2, "#f0f9ff"], [15, 2, "#e0f2fe"], [16, 2, "#bae6fd"], [17, 2, "#4f8ef7"],
  [12, 3, "#4f8ef7"], [13, 3, "#f0f9ff"], [14, 3, "#ffffff"], [15, 3, "#e0f2fe"], [16, 3, "#bae6fd"], [17, 3, "#93c5fd"], [18, 3, "#4f8ef7"],
  [12, 4, "#4f8ef7"], [13, 4, "#e0f2fe"], [14, 4, "#dbeafe"], [15, 4, "#bae6fd"], [16, 4, "#93c5fd"], [17, 4, "#4f8ef7"],
  [13, 5, "#4f8ef7"], [14, 5, "#93c5fd"], [15, 5, "#93c5fd"], [16, 5, "#4f8ef7"],
];

export function SwarmGlyph({ className, active = false }: SwarmGlyphProps) {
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
