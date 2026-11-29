// Geometry of the on-screen DualSense, in layout points, for a landscape phone.
// Mirrors the real controller: shoulders in the top corners, touchpad on top in the middle with
// Create and Options beside it, the light bar around the touchpad, player LEDs and the PS and mute
// buttons below it, D-pad and face buttons high on the sides, both sticks low and inward.

export type Rect = { x: number; y: number; w: number; h: number; r: number };
export type Circle = { x: number; y: number; r: number };
/** An axis-aligned ellipse: centre and the two half-axes. */
export type Ellipse = { x: number; y: number; a: number; b: number };
export type Insets = { top: number; right: number; bottom: number; left: number };

export type Layout = {
  width: number;
  height: number;
  safe: { x: number; y: number; w: number; h: number };
  u: number;
  l1: Rect;
  l2: Rect;
  r1: Rect;
  r2: Rect;
  touchpad: Rect;
  lightLeft: Rect;
  lightRight: Rect;
  leds: Rect[];
  create: Rect;
  options: Rect;
  ps: Circle;
  mute: Rect;
  dpad: { x: number; y: number; arm: number; key: number };
  dpadKeys: { up: Rect; down: Rect; left: Rect; right: Rect };
  face: { x: number; y: number; spacing: number; r: number };
  faceButtons: { triangle: Circle; circle: Circle; cross: Circle; square: Circle };
  leftStick: Circle;
  rightStick: Circle;
  knobR: number;
  /** Touches above this line that hit nothing are ignored (no stick grabs under the shoulders). */
  stickTop: number;
  /** The bottom corners, where the hands holding the phone touch the screen: no stick starts here. */
  grip: Ellipse[];
};

const REF_W = 800;
const REF_H = 370;

export function computeLayout(width: number, height: number, insets: Insets): Layout {
  // keep a little air from the rounded screen corners even where the system reports no inset
  const left = Math.max(insets.left, 10);
  const right = Math.max(insets.right, 10);
  const top = Math.max(insets.top, 6);
  const bottom = Math.max(insets.bottom, 6);
  const sx = left;
  const sy = top;
  const sw = Math.max(1, width - left - right);
  const sh = Math.max(1, height - top - bottom);
  const u = Math.min(sw / REF_W, sh / REF_H);

  const shoulderW = 122 * u;
  const l2: Rect = { x: sx + 2 * u, y: sy + 2 * u, w: shoulderW, h: 52 * u, r: 20 * u };
  const l1: Rect = { x: sx + 2 * u, y: sy + 62 * u, w: shoulderW, h: 38 * u, r: 14 * u };
  const r2: Rect = { ...l2, x: sx + sw - 2 * u - shoulderW };
  const r1: Rect = { ...l1, x: sx + sw - 2 * u - shoulderW };

  const tpW = 300 * u;
  const tpH = 128 * u;
  const touchpad: Rect = { x: sx + (sw - tpW) / 2, y: sy + 4 * u, w: tpW, h: tpH, r: 24 * u };
  const lightLeft: Rect = { x: touchpad.x - 11 * u, y: touchpad.y + 22 * u, w: 5 * u, h: tpH - 44 * u, r: 2.5 * u };
  const lightRight: Rect = { ...lightLeft, x: touchpad.x + tpW + 6 * u };

  const ledW = 13 * u;
  const ledGap = 6 * u;
  const ledsW = 5 * ledW + 4 * ledGap;
  const ledY = touchpad.y + tpH + 10 * u;
  const leds: Rect[] = [];
  for (let i = 0; i < 5; i++) {
    leds.push({ x: sx + (sw - ledsW) / 2 + i * (ledW + ledGap), y: ledY, w: ledW, h: 4 * u, r: 2 * u });
  }

  const create: Rect = { x: touchpad.x - 38 * u, y: touchpad.y + 14 * u, w: 18 * u, h: 36 * u, r: 9 * u };
  const options: Rect = { ...create, x: touchpad.x + tpW + 20 * u };

  const cx = sx + sw / 2;
  const ps: Circle = { x: cx, y: ledY + 38 * u, r: 20 * u };
  const mute: Rect = { x: cx - 18 * u, y: ps.y + 30 * u, w: 36 * u, h: 12 * u, r: 6 * u };

  const midY = sy + sh * 0.53;
  const dx = sx + sw * 0.135;
  const arm = 64 * u;
  const key = 40 * u;
  const keyLen = arm - key * 0.32;
  const dpadKeys = {
    up: { x: dx - key / 2, y: midY - arm, w: key, h: keyLen, r: 9 * u },
    down: { x: dx - key / 2, y: midY + arm - keyLen, w: key, h: keyLen, r: 9 * u },
    left: { x: dx - arm, y: midY - key / 2, w: keyLen, h: key, r: 9 * u },
    right: { x: dx + arm - keyLen, y: midY - key / 2, w: keyLen, h: key, r: 9 * u },
  };

  const fx = sx + sw - sw * 0.135;
  const spacing = 54 * u;
  const fr = 26 * u;
  const faceButtons = {
    triangle: { x: fx, y: midY - spacing, r: fr },
    cross: { x: fx, y: midY + spacing, r: fr },
    square: { x: fx - spacing, y: midY, r: fr },
    circle: { x: fx + spacing, y: midY, r: fr },
  };

  const stickR = 56 * u;
  const stickY = sy + sh - stickR - 14 * u;
  const leftStick: Circle = { x: sx + sw * 0.315, y: stickY, r: stickR };
  const rightStick: Circle = { x: sx + sw - sw * 0.315, y: stickY, r: stickR };

  return {
    width,
    height,
    safe: { x: sx, y: sy, w: sw, h: sh },
    u,
    l1,
    l2,
    r1,
    r2,
    touchpad,
    lightLeft,
    lightRight,
    leds,
    create,
    options,
    ps,
    mute,
    dpad: { x: dx, y: midY, arm, key },
    dpadKeys,
    face: { x: fx, y: midY, spacing, r: fr },
    faceButtons,
    leftStick,
    rightStick,
    knobR: 31 * u,
    stickTop: l1.y + l1.h + 8 * u,
    // quarter ellipses from the screen corners: about 17 x 14 mm on a phone without side insets,
    // more where the system keeps the sides free anyway (iPhone in landscape: 59 points)
    grip: [
      { x: 0, y: height, a: sx + 92 * u, b: height - (sy + sh) + 78 * u },
      { x: width, y: height, a: width - (sx + sw) + 92 * u, b: height - (sy + sh) + 78 * u },
    ],
  };
}

export function inEllipse(e: Ellipse, x: number, y: number): boolean {
  const dx = (x - e.x) / e.a;
  const dy = (y - e.y) / e.b;
  return dx * dx + dy * dy <= 1;
}

export function inRect(r: Rect, x: number, y: number, slop = 0): boolean {
  return x >= r.x - slop && x <= r.x + r.w + slop && y >= r.y - slop && y <= r.y + r.h + slop;
}

export function dist(ax: number, ay: number, bx: number, by: number): number {
  const dx = ax - bx;
  const dy = ay - by;
  return Math.sqrt(dx * dx + dy * dy);
}

/** DualSense player LED patterns: which of the five LEDs are lit for player 1..4. */
export function ledPattern(player: number): boolean[] {
  switch (player) {
    case 1:
      return [false, false, true, false, false];
    case 2:
      return [false, true, false, true, false];
    case 3:
      return [true, false, true, false, true];
    case 4:
      return [true, true, false, true, true];
    default:
      return [false, false, false, false, false];
  }
}

/** DualSense light bar colours per player. */
export const PLAYER_COLORS = ["#3b6dff", "#ff3b4e", "#2ee88a", "#ff5fd2"];
