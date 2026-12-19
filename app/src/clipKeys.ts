// Clip-on keys: the triggers and buttons that clip onto a phone and touch the screen for you
// (the "PUBG trigger" kind: a lever on the phone's edge with a conductive pad on the glass).
// Such a key always touches the same spot. HaptiPad learns that spot once: you press the key, and
// from then on a touch there is the control you chose for it, whatever is drawn underneath.
// Pure TypeScript, tested in tests/clipKeys.test.ts.
import type { FaceStyle } from "./buttons.ts";

/** The controls a clip-on key can be. */
export type KeyControl =
  | "l1" | "l2" | "r1" | "r2" | "l3" | "r3"
  | "cross" | "circle" | "square" | "triangle"
  | "up" | "down" | "left" | "right"
  | "create" | "options";

export const KEY_CONTROLS: KeyControl[] = [
  "l1", "l2", "r1", "r2", "l3", "r3",
  "cross", "circle", "square", "triangle",
  "up", "down", "left", "right",
  "create", "options",
];

/** Where each learned key touches the screen, as fractions of its width and height: the same
 *  spot on the glass after the layout changes. One key per control. */
export type ClipKeys = Partial<Record<KeyControl, { x: number; y: number }>>;

/** A learned key in layout points: a touch that lands within r of the spot is the key. */
export type KeySpot = { id: KeyControl; x: number; y: number; r: number };

/** A key's pad lands within a millimetre or two of its spot; this leaves room for a clip that
 *  has shifted a little, and two keys side by side still stay apart. In layout units, about 5 mm. */
const SPOT_R = 32;

function fraction(v: unknown): v is number {
  return typeof v === "number" && v >= 0 && v <= 1;
}

/** The learned keys for a screen of this size; entries that make no sense are left out. */
export function keySpots(keys: ClipKeys | undefined, width: number, height: number, u: number): KeySpot[] {
  const spots: KeySpot[] = [];
  if (!keys) return spots;
  for (const id of KEY_CONTROLS) {
    const k = keys[id];
    if (!k || !fraction(k.x) || !fraction(k.y)) continue;
    spots.push({ id, x: k.x * width, y: k.y * height, r: SPOT_R * u });
  }
  return spots;
}

/** The key a touch at x, y belongs to: the nearest one whose spot it lands on. */
export function keyAt(spots: KeySpot[], x: number, y: number): KeySpot | null {
  let best: KeySpot | null = null;
  let bestD = Infinity;
  for (const s of spots) {
    const d = Math.hypot(x - s.x, y - s.y);
    if (d <= s.r && d < bestD) {
      best = s;
      bestD = d;
    }
  }
  return best;
}

/** Learns (or learns again) the key for a control from a touch at x, y in points. */
export function withKey(keys: ClipKeys | undefined, id: KeyControl, x: number, y: number, width: number, height: number): ClipKeys {
  const clamp = (v: number) => Math.max(0, Math.min(1, v));
  return { ...keys, [id]: { x: clamp(x / width), y: clamp(y / height) } };
}

export function withoutKey(keys: ClipKeys | undefined, id: KeyControl): ClipKeys {
  const next = { ...keys };
  delete next[id];
  return next;
}

const SHAPES: Record<KeyControl, string> = {
  l1: "L1", l2: "L2", r1: "R1", r2: "R2", l3: "L3", r3: "R3",
  cross: "✕", circle: "○", square: "□", triangle: "△",
  up: "↑", down: "↓", left: "←", right: "→",
  create: "Create", options: "Options",
};
const LETTERS: Record<KeyControl, string> = {
  ...SHAPES,
  l1: "LB", l2: "LT", r1: "RB", r2: "RT", l3: "LS", r3: "RS",
  cross: "A", circle: "B", square: "X", triangle: "Y",
  create: "View", options: "Menu",
};

/** What the control is called on the controller the phone draws. */
export function keyLabel(id: KeyControl, face: FaceStyle): string {
  return (face === "letters" ? LETTERS : SHAPES)[id];
}
