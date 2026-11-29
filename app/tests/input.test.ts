import assert from "node:assert/strict";
import { test } from "node:test";
import { InputEngine } from "../src/input.ts";
import { computeLayout, ledPattern } from "../src/layout.ts";
import { Btn } from "../src/protocol.ts";

// iPhone 15 Pro in landscape: 852 x 393 points, notch side 59, home indicator 21
const L = computeLayout(852, 393, { top: 0, right: 59, bottom: 21, left: 59 });
const center = (r: { x: number; y: number; w: number; h: number }) => [r.x + r.w / 2, r.y + r.h / 2] as const;

function engine(analog = false) {
  return new InputEngine(L, { analogTriggers: analog });
}

test("layout keeps every control on screen and apart", () => {
  const rects = [L.l1, L.l2, L.r1, L.r2, L.touchpad, L.create, L.options, L.mute, ...Object.values(L.dpadKeys)];
  for (const r of rects) {
    assert.ok(r.x >= 0 && r.y >= 0 && r.x + r.w <= L.width && r.y + r.h <= L.height, JSON.stringify(r));
  }
  for (const c of [L.ps, L.leftStick, L.rightStick, ...Object.values(L.faceButtons)]) {
    assert.ok(c.x - c.r >= 0 && c.x + c.r <= L.width && c.y - c.r >= 0 && c.y + c.r <= L.height, JSON.stringify(c));
  }
  // sticks do not overlap the D-pad or the face buttons
  assert.ok(L.leftStick.x - L.leftStick.r > L.dpad.x + L.dpad.arm);
  assert.ok(L.rightStick.x + L.rightStick.r < L.faceButtons.square.x - L.faceButtons.square.r);
  assert.deepEqual(ledPattern(1), [false, false, true, false, false]);
});

test("face buttons, with sliding between them", () => {
  const e = engine();
  const c = L.faceButtons.cross;
  let f = e.touchStart(1, c.x, c.y, 0);
  assert.equal(f.pad.buttons, Btn.a);
  assert.ok(f.visual.pressed.cross);
  assert.deepEqual(f.haptics, [{ kind: "press" }]);
  const o = L.faceButtons.circle;
  f = e.touchMove(1, o.x, o.y, 10);
  assert.equal(f.pad.buttons, Btn.b);
  assert.deepEqual(f.haptics.map((h) => h.kind).sort(), ["press", "release"]);
  f = e.touchEnd(1, 20);
  assert.equal(f.pad.buttons, 0);
  const s = L.faceButtons.square;
  const t = L.faceButtons.triangle;
  e.touchStart(2, s.x, s.y, 30);
  f = e.touchStart(3, t.x, t.y, 31);
  assert.equal(f.pad.buttons, Btn.x | Btn.y);
});

test("D-pad: eight directions with a detent between them", () => {
  const e = engine();
  const up = center(L.dpadKeys.up);
  let f = e.touchStart(1, up[0], up[1], 0);
  assert.equal(f.pad.buttons, Btn.dpadUp);
  assert.ok(f.visual.pressed.up);
  f = e.touchMove(1, L.dpad.x + 40 * L.u, L.dpad.y - 40 * L.u, 5);
  assert.equal(f.pad.buttons, Btn.dpadUp | Btn.dpadRight);
  assert.deepEqual(f.haptics, [{ kind: "tick" }]);
  const right = center(L.dpadKeys.right);
  f = e.touchMove(1, right[0], right[1], 9);
  assert.equal(f.pad.buttons, Btn.dpadRight);
  f = e.touchEnd(1, 12);
  assert.equal(f.pad.buttons, 0);
  assert.deepEqual(f.haptics, [{ kind: "release" }]);
});

test("left stick floats, reaches full tilt and buzzes at the rim", () => {
  const e = engine();
  const x0 = L.leftStick.x - 20;
  const y0 = L.leftStick.y + 5;
  let f = e.touchStart(1, x0, y0, 0);
  assert.equal(f.pad.lx, 0);
  assert.equal(f.visual.left.ox, x0);  // the base appears under the thumb
  f = e.touchMove(1, x0 + L.leftStick.r, y0, 10);
  assert.equal(f.pad.lx, 32767);
  assert.equal(f.pad.ly, 0);
  assert.deepEqual(f.haptics, [{ kind: "edge" }]);
  f = e.touchMove(1, x0, y0 - L.leftStick.r / 2, 20);
  assert.ok(f.pad.ly > 12000 && Math.abs(f.pad.lx) < 2000, JSON.stringify(f.pad));
  f = e.touchMove(1, x0 + 3 * L.leftStick.r, y0, 30);  // far past the rim: the base follows
  assert.equal(f.pad.lx, 32767);
  assert.ok(f.visual.left.ox > x0 + L.leftStick.r);
  f = e.touchEnd(1, 40);
  assert.equal(f.pad.lx, 0);
  assert.equal(f.visual.left.active, false);
});

test("tap then hold a stick = L3; right stick on the right half", () => {
  const e = engine();
  const rs = L.rightStick;
  e.touchStart(1, rs.x, rs.y, 0);
  e.touchEnd(1, 100);
  let f = e.touchStart(2, rs.x + 5, rs.y + 5, 250);
  assert.equal(f.pad.buttons, Btn.rightThumb);
  assert.deepEqual(f.haptics, [{ kind: "press" }]);
  f = e.touchMove(2, rs.x + 5, rs.y + 5 - rs.r, 300);
  assert.equal(f.pad.ry, 32767);
  assert.equal(f.pad.buttons, Btn.rightThumb);
  e.touchEnd(2, 400);
  f = e.touchStart(3, rs.x, rs.y, 1200);  // too late for a double tap
  assert.equal(f.pad.buttons, 0);
});

test("triggers: full pull with a break click, or analog by sliding", () => {
  let e = engine(false);
  const l2 = center(L.l2);
  let f = e.touchStart(1, l2[0], l2[1], 0);
  assert.equal(f.pad.lt, 255);
  assert.deepEqual(f.haptics, [{ kind: "trigger", level: 1 }]);
  f = e.touchEnd(1, 50);
  assert.equal(f.pad.lt, 0);

  e = engine(true);
  const r2 = center(L.r2);
  f = e.touchStart(1, r2[0], r2[1], 0);
  assert.equal(f.pad.rt, 128);
  f = e.touchMove(1, r2[0], r2[1] + 40 * L.u, 10);
  assert.equal(f.pad.rt, 255);
  assert.ok(f.haptics.some((h) => h.kind === "trigger"));
  assert.equal(f.visual.r2, 1);
  f = e.touchMove(1, r2[0], r2[1] - 40 * L.u, 20);
  assert.equal(f.pad.rt, 0);
});

test("system buttons map like Steam does for XInput", () => {
  const e = engine();
  const cases: Array<[readonly [number, number], number]> = [
    [center(L.create), Btn.back],
    [center(L.options), Btn.start],
    [[L.ps.x, L.ps.y], Btn.guide],
    [center(L.touchpad), Btn.back],
    [center(L.l1), Btn.leftShoulder],
    [center(L.r1), Btn.rightShoulder],
  ];
  let id = 1;
  for (const [[x, y], bit] of cases) {
    const f = e.touchStart(id, x, y, id * 100);
    assert.equal(f.pad.buttons, bit, `${x},${y}`);
    e.touchEnd(id, id * 100 + 10);
    id++;
  }
  const ps = e.touchStart(50, L.ps.x, L.ps.y, 5000);
  assert.deepEqual(ps.haptics, [{ kind: "heavy" }]);
});

test("mute opens the menu and sends nothing to the game", () => {
  const e = engine();
  const m = center(L.mute);
  let f = e.touchStart(1, m[0], m[1], 0);
  assert.equal(f.pad.buttons, 0);
  assert.ok(f.visual.pressed.mute);
  f = e.touchEnd(1, 50);
  assert.equal(f.openMenu, true);
});

test("touchpad: a tick for every bit of travel", () => {
  const e = engine();
  const tp = L.touchpad;
  e.touchStart(1, tp.x + 20, tp.y + 20, 0);
  let ticks = 0;
  for (let i = 1; i <= 10; i++) {
    const f = e.touchMove(1, tp.x + 20 + i * 10 * L.u, tp.y + 20, i);
    ticks += f.haptics.filter((h) => h.kind === "tick").length;
    assert.ok(f.visual.touch.active);
  }
  assert.ok(ticks >= 3 && ticks <= 5, String(ticks));
});

test("everything at once; an empty spot under the shoulders does nothing", () => {
  const e = engine();
  e.touchStart(1, L.leftStick.x, L.leftStick.y, 0);
  e.touchMove(1, L.leftStick.x, L.leftStick.y - L.leftStick.r, 1);
  const c = L.faceButtons.cross;
  e.touchStart(2, c.x, c.y, 2);
  const r2 = center(L.r2);
  let f = e.touchStart(3, r2[0], r2[1], 3);
  assert.equal(f.pad.ly, 32767);
  assert.equal(f.pad.buttons, Btn.a);
  assert.equal(f.pad.rt, 255);
  f = e.touchStart(4, L.width / 2 - 200, L.stickTop - 5, 4);
  assert.equal(f.pad.buttons, Btn.a);
  f = e.cancelAll();
  assert.deepEqual(f.pad, { buttons: 0, lt: 0, rt: 0, lx: 0, ly: 0, rx: 0, ry: 0 });
});

test("the hands holding the phone do not grab a stick: bottom corners and the side strips", () => {
  const e = engine();
  // the bottom corners and the strips beside the safe area
  for (const [x, y] of [[25, L.height - 8], [L.width - 25, L.height - 8], [70, L.height - 30], [40, 250], [L.width - 40, 250]]) {
    const f = e.touchStart(9, x, y, 0);
    assert.equal(f.visual.left.active || f.visual.right.active, false, `${x},${y}`);
    e.touchMove(9, x + 30, y - 30, 5);
    assert.deepEqual(e.frame.pad, { buttons: 0, lt: 0, rt: 0, lx: 0, ly: 0, rx: 0, ry: 0 });
  }
  // with the hand still resting there, the thumb gets the stick as usual
  const ls = L.leftStick;
  let f = e.touchStart(1, ls.x, ls.y, 10);
  assert.equal(f.visual.left.active, true);
  f = e.touchMove(1, ls.x, ls.y - ls.r, 20);
  assert.equal(f.pad.ly, 32767);
  // a phone without side insets: the corners are still out, the stick around its place is not
  const P = computeLayout(915, 412, { top: 0, right: 0, bottom: 0, left: 0 });
  const p = new InputEngine(P, { analogTriggers: false });
  assert.equal(p.touchStart(1, 8, P.height - 5, 0).visual.left.active, false);
  assert.equal(p.touchStart(2, P.width - 8, P.height - 5, 0).visual.right.active, false);
  for (const [dx, dy] of [[-1, 0.5], [-1.2, 0], [0, 0.9], [-0.7, 0.7]]) {
    const q = new InputEngine(P, { analogTriggers: false });
    const x = P.leftStick.x + dx * P.leftStick.r;
    const y = Math.min(P.height - 1, P.leftStick.y + dy * P.leftStick.r);
    assert.equal(q.touchStart(1, x, y, 0).visual.left.active, true, `${dx},${dy}`);
  }
});

test("a thumb landing at the stick takes it from a touch that started far from it", () => {
  const e = engine();
  const ls = L.leftStick;
  // the edge of the hand, low and left of the stick but outside the corner
  const hx = ls.x - 2.6 * ls.r;
  const hy = L.height - 4;
  let f = e.touchStart(1, hx, hy, 0);
  assert.equal(f.visual.left.active, true);  // it does hold the stick: this is what drifted
  f = e.touchMove(1, hx + 20, hy - 10, 10);
  assert.ok(f.pad.lx > 0);
  // the thumb lands by the stick: the stick is the thumb's now, centred under it
  f = e.touchStart(2, ls.x + 5, ls.y - 5, 20);
  assert.equal(f.pad.lx, 0);
  assert.equal(f.visual.left.ox, ls.x + 5);
  f = e.touchMove(1, hx + 60, hy - 40, 30);  // the hand moves: nothing happens
  assert.equal(f.pad.lx, 0);
  f = e.touchMove(2, ls.x + 5, ls.y - 5 - ls.r, 40);
  assert.equal(f.pad.ly, 32767);
  f = e.touchEnd(1, 50);  // the hand lifts: the thumb keeps the stick
  assert.equal(f.pad.ly, 32767);
  // but a touch far from the stick never takes it from the thumb
  f = e.touchStart(3, ls.x - 2.4 * ls.r, L.height - 4, 60);
  f = e.touchMove(3, ls.x - 2 * ls.r, L.height - 30, 70);
  assert.equal(f.pad.ly, 32767);
  assert.equal(f.pad.lx, 0);
});

/** A thumb on the left stick: lands, settles at size 20, then follows the given sizes every 16 ms. */
function pressSequence(e: InputEngine, sizes: number[], t0 = 0) {
  const ls = L.leftStick;
  e.touchStart(1, ls.x, ls.y, t0, 14);
  e.touchMove(1, ls.x, ls.y - 2, t0 + 40, 18);
  e.touchMove(1, ls.x, ls.y - 4, t0 + 80, 20);
  for (let i = 0; i < 12; i++) e.touchMove(1, ls.x, ls.y - 6 - i, t0 + 100 + i * 16, 20);
  const frames = [];
  let t = t0 + 300;
  for (const s of sizes) {
    frames.push(e.touchMove(1, ls.x + 1, ls.y - 20, t, s));
    t += 16;
  }
  return { frames, t };
}

test("pressing a stick harder clicks it; slowly resting flatter does not", () => {
  const e = new InputEngine(L, { analogTriggers: false, stickPress: "medium" });
  const { frames, t } = pressSequence(e, [20, 24, 27, 27, 28, 27, 25, 22, 21]);
  assert.equal(frames[1].pad.buttons, 0);
  assert.ok(frames[1].visual.left.press > 0 && frames[1].visual.left.press < 1);
  assert.equal(frames[2].pad.buttons, 0);  // one reading over the line is not a press yet
  assert.equal(frames[3].pad.buttons, Btn.leftThumb);
  assert.deepEqual(frames[3].haptics, [{ kind: "press" }]);
  assert.ok(frames[3].visual.left.click);
  assert.ok(frames[3].pad.ly > 0);  // the stick keeps working while it is clicked
  assert.equal(frames[5].pad.buttons, Btn.leftThumb);
  assert.equal(frames[7].pad.buttons, 0);  // back near the resting size: released
  e.touchEnd(1, t);
  const st = e.pressStats;
  assert.ok(st && st.sizes && st.presses === 1 && st.peak >= 1.35 && Math.abs(st.base - 20) < 1, JSON.stringify(st));

  // one reading far over the line is enough: a thumb pressed and then held still may send no more
  const far = pressSequence(new InputEngine(L, { analogTriggers: false, stickPress: "medium" }), [20, 31]).frames;
  assert.equal(far[1].pad.buttons, Btn.leftThumb);

  // the same growth spread over two seconds is the thumb resting flatter, not a press
  const slow: number[] = [];
  for (let i = 0; i <= 125; i++) slow.push(20 + (10 * i) / 125);
  const s = pressSequence(new InputEngine(L, { analogTriggers: false, stickPress: "medium" }), slow);
  assert.ok(s.frames.every((f) => f.pad.buttons === 0));

  // off: never by pressing; a phone without touch sizes: never either
  const off = pressSequence(new InputEngine(L, { analogTriggers: false, stickPress: "off" }), [20, 25, 29, 29, 30]);
  assert.ok(off.frames.every((f) => f.pad.buttons === 0 && f.visual.left.press === 0));
  const none = new InputEngine(L, { analogTriggers: false, stickPress: "soft" });
  none.touchStart(1, L.leftStick.x, L.leftStick.y, 0);
  for (let i = 1; i < 40; i++) assert.equal(none.touchMove(1, L.leftStick.x, L.leftStick.y - i, i * 16).pad.buttons, 0);
  none.touchEnd(1, 700);
  assert.equal(none.pressStats?.sizes, false);
});

test("a press held for long becomes the new resting size; firm needs more than soft", () => {
  const held: number[] = [20, 26, 30, 30];
  for (let i = 0; i < 280; i++) held.push(30);  // 4.5 s pressed flat
  held.push(31, 40, 45, 45);  // and a real press from there
  const { frames } = pressSequence(new InputEngine(L, { analogTriggers: false, stickPress: "medium" }), held);
  assert.equal(frames[3].pad.buttons, Btn.leftThumb);
  assert.equal(frames[283].pad.buttons, 0);  // let go after 4 s
  assert.equal(frames[frames.length - 1].pad.buttons, Btn.leftThumb);
  const soft = pressSequence(new InputEngine(L, { analogTriggers: false, stickPress: "soft" }), [20, 23, 26, 26, 26]).frames;
  const firm = pressSequence(new InputEngine(L, { analogTriggers: false, stickPress: "firm" }), [20, 23, 26, 26, 26]).frames;
  assert.equal(soft[4].pad.buttons, Btn.leftThumb);
  assert.equal(firm[4].pad.buttons, 0);
});

test("a touch the system cancels is neither a tap nor a press of mute", () => {
  const e = engine();
  const rs = L.rightStick;
  e.touchStart(1, rs.x, rs.y, 0);
  e.touchCancel(1, 80);
  let f = e.touchStart(2, rs.x, rs.y, 150);
  assert.equal(f.pad.buttons, 0);  // no tap-then-hold click after a cancelled touch
  e.touchEnd(2, 160);
  f = e.touchStart(3, L.mute.x + L.mute.w / 2, L.mute.y + L.mute.h / 2, 200);
  f = e.touchCancel(3, 220);
  assert.equal(f.openMenu, false);
});
