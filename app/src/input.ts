// Touches -> DualSense controls -> XInput pad state, plus what to draw and which haptic to play.
// Every touch is bound to one control when it lands; the state is rebuilt from all live touches
// after each event, so any number of controls work at once. Pure TypeScript, tested under Node.
import { Btn, NEUTRAL } from "./protocol.ts";
import type { PadState } from "./protocol.ts";
import { dist, inEllipse, inRect } from "./layout.ts";
import type { Layout } from "./layout.ts";
import { keyAt } from "./clipKeys.ts";
import type { KeyControl, KeySpot } from "./clipKeys.ts";

export type ControlId =
  | "cross" | "circle" | "square" | "triangle"
  | "up" | "down" | "left" | "right"
  | "l1" | "r1" | "l2" | "r2" | "l3" | "r3"
  | "create" | "options" | "ps" | "touchpad" | "mute";

export const CONTROL_IDS: ControlId[] = [
  "cross", "circle", "square", "triangle", "up", "down", "left", "right",
  "l1", "r1", "l2", "r2", "l3", "r3", "create", "options", "ps", "touchpad", "mute",
];

export type Haptic =
  | { kind: "press" | "release" | "tick" | "edge" | "heavy" }
  | { kind: "trigger"; level: number };

/** press: how close the thumb is to clicking the stick by pressing harder, 0..1 (1 = clicked). */
export type StickVisual = { active: boolean; ox: number; oy: number; kx: number; ky: number; click: boolean; press: number };

export type Visual = {
  pressed: Record<ControlId, boolean>;
  l2: number;
  r2: number;
  left: StickVisual;
  right: StickVisual;
  touch: { active: boolean; x: number; y: number };
};

export type Frame = { pad: PadState; visual: Visual; haptics: Haptic[]; openMenu: boolean };

export type InputOptions = {
  /** Triggers follow the finger (slide down = deeper) instead of a full press on touch. */
  analogTriggers: boolean;
  /** How much harder the thumb presses a stick to click it (L3/R3). Off (the default): only a tap
   *  and then touching again and holding clicks it. */
  stickPress?: StickPress;
  /** Learned clip-on keys: a touch on a key's spot is that key's control, whatever is drawn there. */
  keys?: KeySpot[];
};

/** How much harder the thumb presses a stick to click it (L3/R3). */
export type StickPress = "off" | "soft" | "medium" | "firm";

// A harder press is read from the size of the touch: a thumb pressed harder flattens and covers
// more glass (iOS: majorRadius, Android: the touch's major axis; neither of the phones this is made
// for has a force sensor). The threshold is growth over the thumb's own resting size, so large and
// small thumbs, and phones that measure touches differently, all work the same. iOS reports the
// radius in coarse steps (about 5 points on a 20-30 point thumb), so the thresholds sit between
// steps: soft is one step up, medium two, firm three.
export const PRESS_GROWTH: Record<Exclude<StickPress, "off">, number> = { soft: 0.15, medium: 0.3, firm: 0.55 };
const SETTLE_MS = 90;      // a touch grows while the thumb lands; its resting size is taken after this
const RISE_MS = 400;       // a press is a quick rise: from half-way to the threshold within this
const HELD_MAX_MS = 4000;  // pressed longer than this: the thumb simply rests flatter now
const MIN_RISE = 2;        // points; a single step of iOS's coarse radius never clicks on its own

/** Watches one thumb's touch size and says when it presses harder. */
export class Squeeze {
  /** The thumb's resting size (radius, points); 0 until the touch reports one. */
  base = 0;
  /** The latest size. */
  size = 0;
  /** The highest growth seen, size / resting size. */
  peak = 1;
  presses = 0;
  pressed = false;
  private readonly t0: number;
  private lastT: number;
  private lowAt: number;     // the last time the size was well under the threshold
  private high = 0;          // samples in a row over the threshold
  private pressedAt = 0;

  constructor(t: number) {
    this.t0 = t;
    this.lastT = t;
    this.lowAt = t;
  }

  feed(size: number, t: number, growth: number): void {
    const dt = Math.max(0, t - this.lastT);
    this.lastT = t;
    if (!(size > 0)) return;  // a phone that reports no size: only tap-then-hold clicks the stick
    this.size = size;
    if (this.base === 0 || t - this.t0 < SETTLE_MS) {
      this.base = Math.max(this.base, size);
      this.lowAt = t;
      return;
    }
    this.peak = Math.max(this.peak, size / this.base);
    const on = this.base * (1 + growth);
    const off = this.base * (1 + growth / 2);
    if (this.pressed) {
      if (size <= off) {
        this.pressed = false;
        this.lowAt = t;
      } else if (t - this.pressedAt > HELD_MAX_MS) {
        this.pressed = false;  // let the click go and take this as the new resting size
        this.base = size;
        this.lowAt = t;
      }
      return;
    }
    const high = size >= on && size - this.base >= MIN_RISE;
    if (high && (this.high > 0 || t - this.lowAt <= RISE_MS)) {
      this.high++;
      // two samples in a row, or one far over the line: one stray reading is not a press, but a
      // thumb pressed and then held still may not send a second one soon
      if (this.high >= 2 || size >= this.base * (1 + growth * 1.5)) {
        this.pressed = true;
        this.pressedAt = t;
        this.presses++;
        this.high = 0;
      }
      return;  // the resting size waits while a press may be starting
    }
    this.high = 0;
    if (size <= off) this.lowAt = t;
    // the resting size follows the thumb: down fairly fast, up slowly, faster once a slow growth
    // has already passed the threshold, so only a quick press stands out
    const tau = size < this.base ? 250 : high ? 500 : 2000;
    this.base += (size - this.base) * Math.min(1, dt / tau);
  }

  /** 0..1 on the way to the threshold, 1 while pressed. */
  progress(growth: number): number {
    if (this.pressed) return 1;
    if (this.base <= 0 || this.size <= 0) return 0;
    return Math.max(0, Math.min(1, (this.size / this.base - 1) / growth));
  }
}

/** What the last stick touch measured, for the settings: is the press reachable, and how hard. */
export type PressStats = { sizes: boolean; base: number; peak: number; presses: number };

type Side = "left" | "right";
type Binding =
  | { type: "stick"; side: Side; ox: number; oy: number; click: boolean; edge: boolean; sq: Squeeze }
  | { type: "none" }  // a touch whose stick a thumb took over: ignored until it lifts
  | { type: "dpad"; dir: number }
  | { type: "face"; button: ControlId | null }
  | { type: "trigger"; which: "l2" | "r2"; y0: number; level: number; step: number }
  | { type: "spot"; id: ControlId }
  | { type: "key"; id: KeyControl }  // a clip-on key: down while its pad touches the glass
  | { type: "touchpad"; travel: number; lx: number; ly: number };

type Tracked = { binding: Binding; x: number; y: number; t0: number; sx: number; sy: number; moved: number };

const FACE_BITS: Record<string, number> = { cross: Btn.a, circle: Btn.b, square: Btn.x, triangle: Btn.y };
const SPOT_BITS: Partial<Record<ControlId, number>> = {
  l1: Btn.leftShoulder,
  r1: Btn.rightShoulder,
  create: Btn.back,
  options: Btn.start,
  ps: Btn.guide,
};
// eight D-pad directions, clockwise from up; bits as XInput wants them
const DPAD_DIRS = [
  Btn.dpadUp,
  Btn.dpadUp | Btn.dpadRight,
  Btn.dpadRight,
  Btn.dpadRight | Btn.dpadDown,
  Btn.dpadDown,
  Btn.dpadDown | Btn.dpadLeft,
  Btn.dpadLeft,
  Btn.dpadLeft | Btn.dpadUp,
];
// what a clip-on key presses; L2 and R2 are not here: a key pulls its trigger all the way
const KEY_BITS: Record<Exclude<KeyControl, "l2" | "r2">, number> = {
  l1: Btn.leftShoulder,
  r1: Btn.rightShoulder,
  l3: Btn.leftThumb,
  r3: Btn.rightThumb,
  cross: Btn.a,
  circle: Btn.b,
  square: Btn.x,
  triangle: Btn.y,
  up: Btn.dpadUp,
  down: Btn.dpadDown,
  left: Btn.dpadLeft,
  right: Btn.dpadRight,
  create: Btn.back,
  options: Btn.start,
};
const STICK_DEAD = 0.08;
const TRIGGER_STEPS = 8;
const DOUBLE_TAP_MS = 300;
// a new touch takes a stick over from the touch holding it when it lands this near the stick (in
// stick radii) and at least this much nearer than where the holding touch started: that one was
// the hand resting on the screen, not the thumb
const TAKEOVER_NEAR = 1.6;
const TAKEOVER_GAIN = 1;

function emptyPressed(): Record<ControlId, boolean> {
  const p = {} as Record<ControlId, boolean>;
  for (const id of CONTROL_IDS) p[id] = false;
  return p;
}

export function axis(v: number): number {
  return Math.max(-32768, Math.min(32767, Math.round(v * 32767)));
}

export class InputEngine {
  private layout: Layout;
  private opts: InputOptions;
  private touches = new Map<number, Tracked>();
  private lastTap: Partial<Record<Side, { t: number; x: number; y: number }>> = {};
  private prevPressed = emptyPressed();
  private prevDir = -1;
  private last: Frame;
  private stats: PressStats | null = null;

  constructor(layout: Layout, opts: InputOptions) {
    this.layout = layout;
    this.opts = opts;
    this.last = this.compute([]);
  }

  setLayout(layout: Layout) {
    this.layout = layout;
  }

  setOptions(opts: InputOptions) {
    this.opts = opts;
  }

  get frame(): Frame {
    return this.last;
  }

  /** The last stick touch that lasted: its resting size and how much harder it got pressed. */
  get pressStats(): PressStats | null {
    return this.stats;
  }

  private get growth(): number {
    const p = this.opts.stickPress ?? "off";
    return PRESS_GROWTH[p === "off" ? "medium" : p];  // measured even when off, for the settings
  }

  /** size: the touch's radius in points as the phone reports it, 0 if it does not. */
  touchStart(id: number, x: number, y: number, t: number, size = 0): Frame {
    const haptics: Haptic[] = [];
    const binding = this.bind(x, y, t, haptics);
    if (binding) {
      if (binding.type === "stick") binding.sq.feed(size, t, this.growth);
      this.touches.set(id, { binding, x, y, t0: t, sx: x, sy: y, moved: 0 });
    }
    return this.update(haptics);
  }

  touchMove(id: number, x: number, y: number, t: number, size = 0): Frame {
    const tr = this.touches.get(id);
    if (!tr) return this.last;
    const haptics: Haptic[] = [];
    tr.x = x;
    tr.y = y;
    tr.moved = Math.max(tr.moved, dist(x, y, tr.sx, tr.sy));
    const b = tr.binding;
    const L = this.layout;
    if (b.type === "stick") {
      b.sq.feed(size, t, this.growth);
      // the base follows the thumb past the rim, so the stick never feels stuck at the edge
      const d = dist(x, y, b.ox, b.oy);
      const r = (b.side === "left" ? L.leftStick : L.rightStick).r;
      if (d > r) {
        const k = (d - r) / d;
        b.ox += (x - b.ox) * k;
        b.oy += (y - b.oy) * k;
      }
      const atEdge = d >= r * 0.97;
      if (atEdge && !b.edge) haptics.push({ kind: "edge" });
      b.edge = atEdge ? true : d < r * 0.85 ? false : b.edge;
    } else if (b.type === "trigger" && this.opts.analogTriggers) {
      const level = Math.max(0, Math.min(1, 0.5 + (y - b.y0) / (64 * L.u)));
      const step = Math.round(level * TRIGGER_STEPS);
      if (step !== b.step) {
        haptics.push({ kind: "trigger", level: step / TRIGGER_STEPS });
        b.step = step;
      }
      b.level = level;
    } else if (b.type === "touchpad") {
      b.travel += dist(x, y, b.lx, b.ly);
      b.lx = x;
      b.ly = y;
      if (b.travel >= 22 * L.u) {
        b.travel = 0;
        haptics.push({ kind: "tick" });  // the touchpad's texture under the finger
      }
    }
    return this.update(haptics);
  }

  touchEnd(id: number, t: number): Frame {
    const tr = this.touches.get(id);
    if (!tr) return this.last;
    this.touches.delete(id);
    let openMenu = false;
    const b = tr.binding;
    if (b.type === "stick") this.keepStats(b.sq, t - tr.t0);
    if (b.type === "stick" && t - tr.t0 < 250 && tr.moved < 20 * this.layout.u) {
      this.lastTap[b.side] = { t, x: tr.x, y: tr.y };  // a short tap: the next touch may click the stick
    }
    if (b.type === "spot" && b.id === "mute") openMenu = true;
    const f = this.update([]);
    if (openMenu) {
      f.openMenu = true;
    }
    return f;
  }

  /** The system took the touch back (a palm, a system gesture): it releases its control, and is
   *  neither a tap nor a press of the mute button. */
  touchCancel(id: number, t: number): Frame {
    const tr = this.touches.get(id);
    if (!tr) return this.last;
    this.touches.delete(id);
    if (tr.binding.type === "stick") this.keepStats(tr.binding.sq, t - tr.t0);
    return this.update([]);
  }

  cancelAll(): Frame {
    this.touches.clear();
    return this.update([]);
  }

  private keepStats(sq: Squeeze, held: number) {
    if (held < SETTLE_MS * 2) return;  // taps say nothing about pressing
    this.stats = { sizes: sq.base > 0, base: sq.base, peak: sq.peak, presses: sq.presses };
  }

  // ---- binding ---------------------------------------------------------------------------
  private bind(x: number, y: number, t: number, haptics: Haptic[]): Binding | null {
    const L = this.layout;
    // a learned clip-on key comes first: its pad lands wherever the clip sits, often on a control
    const key = this.opts.keys && this.opts.keys.length > 0 ? keyAt(this.opts.keys, x, y) : null;
    if (key) {
      if (key.id === "l2" || key.id === "r2") haptics.push({ kind: "trigger", level: 1 });
      else if (key.id === "up" || key.id === "down" || key.id === "left" || key.id === "right") haptics.push({ kind: "press" });
      return { type: "key", id: key.id };
    }
    const slop = 8 * L.u;
    if (inRect(L.l2, x, y, slop)) return this.triggerBinding("l2", y, haptics);
    if (inRect(L.r2, x, y, slop)) return this.triggerBinding("r2", y, haptics);
    if (inRect(L.l1, x, y, slop)) return { type: "spot", id: "l1" };
    if (inRect(L.r1, x, y, slop)) return { type: "spot", id: "r1" };
    if (inRect(L.create, x, y, 10 * L.u)) return { type: "spot", id: "create" };
    if (inRect(L.options, x, y, 10 * L.u)) return { type: "spot", id: "options" };
    if (dist(x, y, L.ps.x, L.ps.y) <= L.ps.r + 10 * L.u) return { type: "spot", id: "ps" };
    if (inRect(L.mute, x, y, 10 * L.u)) return { type: "spot", id: "mute" };
    if (inRect(L.touchpad, x, y)) return { type: "touchpad", travel: 0, lx: x, ly: y };
    if (dist(x, y, L.dpad.x, L.dpad.y) <= L.dpad.arm * 1.25) return { type: "dpad", dir: -1 };
    if (dist(x, y, L.face.x, L.face.y) <= L.face.spacing + L.face.r * 1.7) return { type: "face", button: null };
    if (y < L.stickTop) return null;
    // the hands holding the phone: the side strips the system keeps free and the bottom corners
    if (x < L.safe.x || x > L.safe.x + L.safe.w) return null;
    if (L.grip.some((e) => inEllipse(e, x, y))) return null;
    const side: Side = x < L.width / 2 ? "left" : "right";
    const home = side === "left" ? L.leftStick : L.rightStick;
    for (const tr of this.touches.values()) {
      const held = tr.binding;
      if (held.type !== "stick" || held.side !== side) continue;
      // one thumb per stick: a second touch is the hand, unless it lands right at the stick and
      // much nearer than where the holding touch started; then the holding one was the hand
      const near = dist(x, y, home.x, home.y);
      if (near <= TAKEOVER_NEAR * home.r && dist(tr.sx, tr.sy, home.x, home.y) - near >= TAKEOVER_GAIN * home.r) {
        tr.binding = { type: "none" };
        break;
      }
      return null;
    }
    let click = false;
    const tap = this.lastTap[side];
    if (tap && t - tap.t < DOUBLE_TAP_MS && dist(x, y, tap.x, tap.y) < 70 * L.u) {
      click = true;
      delete this.lastTap[side];
    }
    return { type: "stick", side, ox: x, oy: y, click, edge: false, sq: new Squeeze(t) };
  }

  private triggerBinding(which: "l2" | "r2", y: number, haptics: Haptic[]): Binding {
    if (this.opts.analogTriggers) {
      haptics.push({ kind: "trigger", level: 0.5 });
      return { type: "trigger", which, y0: y, level: 0.5, step: TRIGGER_STEPS / 2 };
    }
    haptics.push({ kind: "trigger", level: 1 });  // the "break" of a fully pulled trigger
    return { type: "trigger", which, y0: y, level: 1, step: TRIGGER_STEPS };
  }

  // ---- state -----------------------------------------------------------------------------
  private stickVector(ox: number, oy: number, x: number, y: number, r: number): [number, number] {
    const dx = (x - ox) / r;
    const dy = (oy - y) / r;  // screen Y grows down, XInput Y grows up
    const len = Math.sqrt(dx * dx + dy * dy);
    if (len < STICK_DEAD) return [0, 0];
    const scaled = Math.min(1, (len - STICK_DEAD) / (1 - STICK_DEAD));
    return [(dx / len) * scaled, (dy / len) * scaled];
  }

  private dpadDir(x: number, y: number): number {
    const L = this.layout;
    const dx = x - L.dpad.x;
    const dy = L.dpad.y - y;
    if (Math.sqrt(dx * dx + dy * dy) < L.dpad.key * 0.35) return -1;
    const angle = (Math.atan2(dx, dy) * 180) / Math.PI;  // 0 = up, clockwise
    return Math.round(((angle + 360) % 360) / 45) % 8;
  }

  private faceAt(x: number, y: number): ControlId | null {
    const L = this.layout;
    let best: ControlId | null = null;
    let bestD = Infinity;
    for (const [id, c] of Object.entries(L.faceButtons)) {
      const d = dist(x, y, c.x, c.y);
      if (d < bestD) {
        bestD = d;
        best = id as ControlId;
      }
    }
    return bestD <= L.face.spacing * 1.2 ? best : null;
  }

  private compute(haptics: Haptic[]): Frame {
    const L = this.layout;
    const pressed = emptyPressed();
    let buttons = 0;
    let lt = 0;
    let rt = 0;
    let lx = 0;
    let ly = 0;
    let rx = 0;
    let ry = 0;
    const visual: Visual = {
      pressed,
      l2: 0,
      r2: 0,
      left: { active: false, ox: L.leftStick.x, oy: L.leftStick.y, kx: L.leftStick.x, ky: L.leftStick.y, click: false, press: 0 },
      right: { active: false, ox: L.rightStick.x, oy: L.rightStick.y, kx: L.rightStick.x, ky: L.rightStick.y, click: false, press: 0 },
      touch: { active: false, x: 0, y: 0 },
    };
    const pressOn = (this.opts.stickPress ?? "off") !== "off";
    let dir = -1;
    for (const tr of this.touches.values()) {
      const b = tr.binding;
      switch (b.type) {
        case "stick": {
          const r = b.side === "left" ? L.leftStick.r : L.rightStick.r;
          const [vx, vy] = this.stickVector(b.ox, b.oy, tr.x, tr.y, r);
          const d = dist(tr.x, tr.y, b.ox, b.oy);
          const k = d > r ? r / d : 1;
          const click = b.click || (pressOn && b.sq.pressed);
          const sv: StickVisual = {
            active: true,
            ox: b.ox,
            oy: b.oy,
            kx: b.ox + (tr.x - b.ox) * k,
            ky: b.oy + (tr.y - b.oy) * k,
            click,
            press: click ? 1 : pressOn ? b.sq.progress(this.growth) : 0,
          };
          if (b.side === "left") {
            lx = axis(vx);
            ly = axis(vy);
            visual.left = sv;
            if (click) {
              buttons |= Btn.leftThumb;
              pressed.l3 = true;
            }
          } else {
            rx = axis(vx);
            ry = axis(vy);
            visual.right = sv;
            if (click) {
              buttons |= Btn.rightThumb;
              pressed.r3 = true;
            }
          }
          break;
        }
        case "none":
          break;
        case "dpad": {
          const d = this.dpadDir(tr.x, tr.y);
          if (d >= 0) {
            dir = d;
            buttons |= DPAD_DIRS[d];
          }
          break;
        }
        case "face": {
          const id = this.faceAt(tr.x, tr.y);
          if (id) {
            buttons |= FACE_BITS[id];
            pressed[id] = true;
          }
          break;
        }
        case "trigger": {
          const value = Math.round(b.level * 255);
          if (b.which === "l2") {
            lt = Math.max(lt, value);
            visual.l2 = Math.max(visual.l2, b.level);
          } else {
            rt = Math.max(rt, value);
            visual.r2 = Math.max(visual.r2, b.level);
          }
          if (value > 0) pressed[b.which] = true;
          break;
        }
        case "spot": {
          pressed[b.id] = true;
          buttons |= SPOT_BITS[b.id] ?? 0;
          break;
        }
        case "key": {
          if (b.id === "l2") {
            lt = 255;
            visual.l2 = 1;
            pressed.l2 = true;
          } else if (b.id === "r2") {
            rt = 255;
            visual.r2 = 1;
            pressed.r2 = true;
          } else {
            buttons |= KEY_BITS[b.id];
            // the D-pad lights up from the buttons below
            if (b.id !== "up" && b.id !== "down" && b.id !== "left" && b.id !== "right") pressed[b.id] = true;
          }
          break;
        }
        case "touchpad": {
          pressed.touchpad = true;
          buttons |= Btn.back;  // like Steam/DS4Windows: the touchpad click is View/Back for XInput
          visual.touch = { active: true, x: tr.x, y: tr.y };
          break;
        }
      }
    }
    if (buttons & Btn.dpadUp) pressed.up = true;
    if (buttons & Btn.dpadDown) pressed.down = true;
    if (buttons & Btn.dpadLeft) pressed.left = true;
    if (buttons & Btn.dpadRight) pressed.right = true;

    // haptics for buttons that changed
    for (const id of CONTROL_IDS) {
      if (id === "l2" || id === "r2" || id === "l3" || id === "r3") continue;  // triggers/sticks speak for themselves
      if (id === "up" || id === "down" || id === "left" || id === "right") continue;
      if (pressed[id] && !this.prevPressed[id]) haptics.push({ kind: id === "ps" ? "heavy" : "press" });
      else if (!pressed[id] && this.prevPressed[id] && id !== "touchpad") haptics.push({ kind: "release" });
    }
    if ((pressed.l3 && !this.prevPressed.l3) || (pressed.r3 && !this.prevPressed.r3)) haptics.push({ kind: "press" });
    if (dir !== this.prevDir) {
      if (dir >= 0 && this.prevDir < 0) haptics.push({ kind: "press" });
      else if (dir >= 0) haptics.push({ kind: "tick" });
      else haptics.push({ kind: "release" });
    }
    if ((this.prevPressed.l2 && !pressed.l2) || (this.prevPressed.r2 && !pressed.r2)) haptics.push({ kind: "release" });
    this.prevPressed = pressed;
    this.prevDir = dir;
    return { pad: { buttons, lt, rt, lx, ly, rx, ry }, visual, haptics, openMenu: false };
  }

  private update(haptics: Haptic[]): Frame {
    this.last = this.compute(haptics);
    return this.last;
  }
}

export { NEUTRAL };
