import { cn } from "./utils.ts";

export interface SwarmGlyphProps {
  readonly className?: string;
  /**
   * When true: awake pixel queen-bee with bright open eye, 2-frame flapping wings, and a calm green dot on the left.
   * When false: sleeping pixel queen-bee with closed eye and a tiny pixel "Z" (matching official hive.js parked state).
   */
  readonly active?: boolean;
}

// Body pixels without the eye area (x=8..9, y=13..14) so awake/sleeping eyes swap cleanly.
const BODY_PIXELS: ReadonlyArray<readonly [number, number, string]> = [
  [9, 10, "#f8e081"], [10, 10, "#f8e081"], [11, 10, "#f8e081"], [12, 10, "#5c4a3d"], [13, 10, "#5c4a3d"], [14, 10, "#e9c349"],
  [7, 11, "#f8e081"], [8, 11, "#f8e081"], [9, 11, "#fef5cd"], [10, 11, "#fef5cd"], [11, 11, "#fef5cd"], [12, 11, "#5c4a3d"], [13, 11, "#5c4a3d"], [14, 11, "#f8e081"], [15, 11, "#e9c349"], [16, 11, "#392423"], [17, 11, "#392423"], [18, 11, "#b1502f"],
  [6, 12, "#e9c349"], [7, 12, "#f8e081"], [8, 12, "#f8e081"], [9, 12, "#fef5cd"], [10, 12, "#f8e081"], [11, 12, "#f8e081"], [12, 12, "#5c4a3d"], [13, 12, "#5c4a3d"], [14, 12, "#e9c349"], [15, 12, "#e9c349"], [16, 12, "#392423"], [17, 12, "#392423"], [18, 12, "#e9c349"], [19, 12, "#b1502f"],
  [6, 13, "#e9c349"], [7, 13, "#f8e081"], [10, 13, "#f8e081"], [11, 13, "#f8e081"], [12, 13, "#f8e081"], [13, 13, "#392423"], [14, 13, "#e9c349"], [15, 13, "#e9c349"], [16, 13, "#392423"], [17, 13, "#392423"], [18, 13, "#b1502f"], [19, 13, "#b1502f"],
  [6, 14, "#e9c349"], [7, 14, "#e9c349"], [10, 14, "#e9c349"], [11, 14, "#e9c349"], [12, 14, "#e9c349"], [13, 14, "#392423"], [14, 14, "#e9c349"], [15, 14, "#e9c349"], [16, 14, "#392423"], [17, 14, "#221116"], [18, 14, "#b1502f"], [19, 14, "#b1502f"],
  [6, 15, "rgba(255,128,150,0.4)"], [7, 15, "rgba(255,128,150,0.6)"], [8, 15, "#e9c349"], [9, 15, "#e9c349"], [10, 15, "#e9c349"], [11, 15, "#e9c349"], [12, 15, "#e9c349"], [13, 15, "#392423"], [14, 15, "#e9c349"], [15, 15, "#e9c349"], [16, 15, "#221116"], [17, 15, "#221116"], [18, 15, "#b1502f"], [19, 15, "#b1502f"],
  [6, 16, "#b1502f"], [7, 16, "#e9c349"], [8, 16, "#e9c349"], [9, 16, "#e9c349"], [10, 16, "#e9c349"], [11, 16, "#e9c349"], [12, 16, "#392423"], [13, 16, "#392423"], [14, 16, "#b1502f"], [15, 16, "#b1502f"], [16, 16, "#221116"], [17, 16, "#221116"], [18, 16, "#b1502f"], [19, 16, "#b1502f"],
  [7, 17, "#b1502f"], [8, 17, "#b1502f"], [9, 17, "#b1502f"], [10, 17, "#b1502f"], [11, 17, "#b1502f"], [12, 17, "#221116"], [13, 17, "#221116"], [14, 17, "#b1502f"], [15, 17, "#b1502f"], [16, 17, "#221116"], [17, 17, "#221116"], [18, 17, "#b1502f"],
  [9, 18, "#b1502f"], [10, 18, "#b1502f"], [11, 18, "#b1502f"], [12, 18, "#221116"], [13, 18, "#221116"], [14, 18, "#b1502f"], [15, 18, "#b1502f"], [16, 18, "#221116"],
  // Crown & outline
  [9, 9, "#E4566A"], [10, 9, "#F7CE5B"], [11, 9, "#C98A2B"], [12, 9, "#451c1e"], [13, 9, "#451c1e"], [14, 9, "#b1502f"], [15, 9, "#451c1e"],
  [7, 10, "#b1502f"], [8, 10, "#b1502f"],
  [6, 11, "#b1502f"], [19, 11, "#451c1e"],
  [5, 12, "#b1502f"], [20, 12, "#451c1e"],
  [5, 13, "#b1502f"], [20, 13, "#451c1e"],
  [5, 14, "#451c1e"], [20, 14, "#451c1e"],
  [5, 15, "#451c1e"], [20, 15, "#451c1e"],
  [5, 16, "#451c1e"], [20, 16, "#451c1e"],
  [6, 17, "#451c1e"], [19, 17, "#451c1e"],
  [7, 18, "#451c1e"], [8, 18, "#451c1e"], [17, 18, "#451c1e"], [18, 18, "#451c1e"],
  [9, 19, "#451c1e"], [10, 19, "#451c1e"], [11, 19, "#451c1e"], [12, 19, "#451c1e"], [13, 19, "#451c1e"], [14, 19, "#451c1e"], [15, 19, "#451c1e"], [16, 19, "#451c1e"],
  [21, 14, "#451c1e"], [22, 14, "#451c1e"],
  [7, 9, "#C98A2B"], [8, 9, "#F7CE5B"],
  [7, 8, "#FFE9A6"], [9, 8, "#FFE9A6"], [11, 8, "#FFE9A6"], [9, 7, "#FFE9A6"],
];

// Awake eye (open with white highlight)
const EYE_OPEN: ReadonlyArray<readonly [number, number, string]> = [
  [8, 13, "#FFFFFF"],
  [9, 13, "#221116"],
  [8, 14, "#221116"],
  [9, 14, "#221116"],
];

// Sleeping eye (closed horizontal line, matching official hive.js parked bee)
const EYE_SLEEP: ReadonlyArray<readonly [number, number, string]> = [
  [8, 13, "#f8e081"],
  [9, 13, "#f8e081"],
  [8, 14, "#392423"],
  [9, 14, "#392423"],
];

// Pixel "Z" above the head when sleeping/idle
const SLEEP_Z: ReadonlyArray<readonly [number, number, string]> = [
  [4, 6, "#7c8594"],
  [5, 6, "#7c8594"],
  [6, 6, "#7c8594"],
  [5, 7, "#7c8594"],
  [4, 8, "#7c8594"],
  [5, 8, "#7c8594"],
  [6, 8, "#7c8594"],
];

// Frame A: resting / flat wings
const WING_REST: ReadonlyArray<readonly [number, number, string]> = [
  [15, 10, "#6482b4"],
  [16, 10, "#6482b4"],
  [16, 9, "#6482b4"],
  [17, 10, "#b8d0f5"],
  [18, 10, "#b8d0f5"],
  [17, 9, "#6482b4"],
  [18, 9, "#6482b4"],
  [19, 9, "#6482b4"],
  [19, 10, "#6482b4"],
  [20, 10, "#6482b4"],
];

// Frame B: raised wings (bright ice-blue + crisp outline for clear flapping)
const WING_UP: ReadonlyArray<readonly [number, number, string]> = [
  [14, 9, "#3b82f6"],
  [15, 8, "#3b82f6"],
  [15, 7, "#3b82f6"],
  [16, 6, "#3b82f6"],
  [17, 6, "#3b82f6"],
  [18, 6, "#3b82f6"],
  [19, 7, "#3b82f6"],
  [19, 8, "#3b82f6"],
  [18, 9, "#3b82f6"],
  [16, 7, "#dbeafe"],
  [17, 7, "#eff6ff"],
  [18, 7, "#dbeafe"],
  [16, 8, "#bfdbfe"],
  [17, 8, "#dbeafe"],
  [18, 8, "#bfdbfe"],
  [15, 9, "#93c5fd"],
  [16, 9, "#3b82f6"],
  [17, 9, "#3b82f6"],
];

export function SwarmGlyph({ className, active = false }: SwarmGlyphProps) {
  const eyePixels = active ? EYE_OPEN : EYE_SLEEP;

  return (
    <span className={cn("relative inline-flex shrink-0 items-center justify-center", className)}>
      <svg
        xmlns="http://www.w3.org/2000/svg"
        viewBox="3.5 5 19.5 15"
        shapeRendering="crispEdges"
        aria-hidden
        className="size-full overflow-visible"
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
