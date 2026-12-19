import assert from "node:assert/strict";
import { test } from "node:test";
import { KEY_CONTROLS, keyAt, keyLabel, keySpots, withKey, withoutKey } from "../src/clipKeys.ts";
import type { ClipKeys } from "../src/clipKeys.ts";
import { InputEngine } from "../src/input.ts";
import { computeLayout } from "../src/layout.ts";
import { Btn } from "../src/protocol.ts";

// iPhone 15 Pro in landscape, as in input.test.ts
const W = 852;
const H = 393;
const L = computeLayout(W, H, { top: 0, right: 59, bottom: 21, left: 59 });

function engine(keys: ClipKeys, analog = false) {
  return new InputEngine(L, { analogTriggers: analog, keys: keySpots(keys, W, H, L.u) });
}

test("a learned spot is kept as fractions of the screen and found again in points", () => {
  let keys = withKey(undefined, "r2", 700, 40, W, H);
  keys = withKey(keys, "l2", 150, 40, W, H);
  const spots = keySpots(keys, W, H, L.u);
  assert.deepEqual(spots.map((s) => s.id), ["l2", "r2"]);
  const r2 = spots[1];
  assert.ok(Math.abs(r2.x - 700) < 1e-9 && Math.abs(r2.y - 40) < 1e-9);
  assert.equal(keyAt(spots, 702, 43)?.id, "r2");
  assert.equal(keyAt(spots, 700, 40 + r2.r + 1), null);
  // the same spot on the glass on a screen of another size
  assert.ok(Math.abs(keySpots(keys, W * 2, H * 2, L.u)[1].x - 1400) < 1e-9);
  assert.deepEqual(Object.keys(withoutKey(keys, "r2")), ["l2"]);
  assert.deepEqual(keys.r2 !== undefined, true, "withoutKey leaves its argument alone");
});

test("a touch outside the screen is learned at its edge, and damaged entries are ignored", () => {
  const keys = withKey({}, "l1", -5, H + 9, W, H);
  assert.deepEqual(keys.l1, { x: 0, y: 1 });
  const bad = { l1: { x: 2, y: 0.5 }, r1: { x: "a", y: 0.5 }, l2: null, r2: { x: 0.5, y: 0.5 } } as unknown as ClipKeys;
  assert.deepEqual(keySpots(bad, W, H, L.u).map((s) => s.id), ["r2"]);
});

test("of two keys side by side the nearer one takes the touch", () => {
  const spots = keySpots({ l1: { x: 0.2, y: 0.1 }, l2: { x: 0.23, y: 0.1 } }, W, H, L.u);
  assert.equal(keyAt(spots, 0.205 * W, 0.1 * H)?.id, "l1");
  assert.equal(keyAt(spots, 0.228 * W, 0.1 * H)?.id, "l2");
});

test("a key wins over the control drawn under it", () => {
  // the clip's pad lands on the D-pad, and the key is R1
  const e = engine(withKey({}, "r1", L.dpad.x, L.dpad.y - L.dpad.arm * 0.7, W, H));
  let f = e.touchStart(1, L.dpad.x + 2, L.dpad.y - L.dpad.arm * 0.7, 0);
  assert.equal(f.pad.buttons, Btn.rightShoulder);
  assert.ok(f.visual.pressed.r1 && !f.visual.pressed.up);
  assert.deepEqual(f.haptics, [{ kind: "press" }]);
  // the pad wobbles under the lever: still the key, not a slide across the D-pad
  f = e.touchMove(1, L.dpad.x + L.dpad.arm, L.dpad.y, 10);
  assert.equal(f.pad.buttons, Btn.rightShoulder);
  f = e.touchEnd(1, 20);
  assert.equal(f.pad.buttons, 0);
  assert.deepEqual(f.haptics, [{ kind: "release" }]);
  // away from the spot the D-pad is itself again
  f = e.touchStart(2, L.dpad.x - L.dpad.arm * 0.8, L.dpad.y, 30);
  assert.equal(f.pad.buttons, Btn.dpadLeft);
});

test("a key on L2 or R2 pulls the trigger all the way, analog triggers or not", () => {
  for (const analog of [false, true]) {
    const e = engine(withKey(withKey({}, "l2", 200, 30, W, H), "r2", 650, 30, W, H), analog);
    let f = e.touchStart(1, 200, 30, 0);
    assert.equal(f.pad.lt, 255);
    assert.equal(f.visual.l2, 1);
    assert.ok(f.visual.pressed.l2);
    assert.deepEqual(f.haptics, [{ kind: "trigger", level: 1 }]);
    f = e.touchMove(1, 203, 60, 5);
    assert.equal(f.pad.lt, 255, "a key does not slide");
    f = e.touchStart(2, 650, 30, 10);
    assert.deepEqual([f.pad.lt, f.pad.rt], [255, 255]);
    f = e.touchEnd(1, 20);
    assert.deepEqual([f.pad.lt, f.pad.rt], [0, 255]);
    assert.deepEqual(f.haptics, [{ kind: "release" }]);
  }
});

test("every control a key can be reaches the pad", () => {
  const want: Record<string, number> = {
    l1: Btn.leftShoulder, r1: Btn.rightShoulder, l3: Btn.leftThumb, r3: Btn.rightThumb,
    cross: Btn.a, circle: Btn.b, square: Btn.x, triangle: Btn.y,
    up: Btn.dpadUp, down: Btn.dpadDown, left: Btn.dpadLeft, right: Btn.dpadRight,
    create: Btn.back, options: Btn.start,
  };
  for (const id of KEY_CONTROLS) {
    const e = engine(withKey({}, id, 400, 300, W, H));
    const f = e.touchStart(1, 400, 300, 0);
    if (id === "l2" || id === "r2") {
      assert.equal(id === "l2" ? f.pad.lt : f.pad.rt, 255, id);
      assert.equal(f.pad.buttons, 0, id);
    } else {
      assert.equal(f.pad.buttons, want[id], id);
    }
    assert.ok(f.visual.pressed[id], id);
    assert.ok(f.haptics.length > 0, `${id} is felt`);
    assert.equal(e.touchEnd(1, 50).pad.buttons, 0, id);
  }
});

test("keys work together with thumbs on the screen", () => {
  const e = engine(withKey({}, "r2", 650, 30, W, H));
  e.touchStart(1, L.leftStick.x, L.leftStick.y, 0);
  e.touchMove(1, L.leftStick.x + L.leftStick.r, L.leftStick.y, 10);
  const c = L.faceButtons.cross;
  e.touchStart(2, c.x, c.y, 20);
  const f = e.touchStart(3, 650, 30, 30);
  assert.equal(f.pad.rt, 255);
  assert.equal(f.pad.buttons, Btn.a);
  assert.ok(f.pad.lx > 30000);
});

test("without learned keys nothing changes", () => {
  const e = new InputEngine(L, { analogTriggers: false, keys: [] });
  const f = e.touchStart(1, L.l2.x + L.l2.w / 2, L.l2.y + L.l2.h / 2, 0);
  assert.equal(f.pad.lt, 255);
});

test("labels follow the controller the phone draws", () => {
  assert.equal(keyLabel("l2", "shapes"), "L2");
  assert.equal(keyLabel("l2", "letters"), "LT");
  assert.equal(keyLabel("cross", "shapes"), "✕");
  assert.equal(keyLabel("cross", "letters"), "A");
  assert.equal(keyLabel("up", "letters"), "↑");
});
