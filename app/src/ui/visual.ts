// Input frame + connection look -> the visual state the Skia scene reads. Pure TypeScript
// (no React Native), shared by the app and the headless preview renderer.
import type { Status } from "../bridgeClient";
import type { Frame } from "../input";
import { PLAYER_COLORS, ledPattern } from "../layout";
import type { Layout } from "../layout";
import type { VisState } from "./scene";

export type Look = { color: string; lightOn: number; leds: boolean[]; muteLed: number; rumble: number };

export function lookFor(status: Status, rumble: number): Look {
  if (status.kind === "connected") {
    return {
      color: PLAYER_COLORS[(status.player - 1) % PLAYER_COLORS.length],
      lightOn: 1,
      leds: ledPattern(status.player),
      muteLed: 0,
      rumble,
    };
  }
  return {
    color: status.kind === "idle" ? "#59607a" : PLAYER_COLORS[0],
    lightOn: 0,
    leds: [false, false, false, false, false],
    muteLed: status.kind === "needsPin" || status.kind === "full" ? 1 : 0,
    rumble: 0,
  };
}

export function toVis(f: Frame, L: Layout, look: Look): VisState {
  const v = f.visual;
  const P = v.pressed;
  const b = (x: boolean) => (x ? 1 : 0);
  const tr = (x: number, y: number) => [{ translateX: x }, { translateY: y }];
  const l2h = L.l2.h * v.l2;
  const r2h = L.r2.h * v.r2;
  return {
    cross: b(P.cross),
    circle: b(P.circle),
    square: b(P.square),
    triangle: b(P.triangle),
    up: b(P.up),
    down: b(P.down),
    left: b(P.left),
    right: b(P.right),
    l1: b(P.l1),
    r1: b(P.r1),
    l2: b(P.l2),
    r2: b(P.r2),
    create: b(P.create),
    options: b(P.options),
    ps: b(P.ps),
    mute: b(P.mute),
    touchpad: b(P.touchpad),
    l2Fill: l2h,
    l2FillY: L.l2.y + L.l2.h - l2h,
    r2Fill: r2h,
    r2FillY: L.r2.y + L.r2.h - r2h,
    lBase: tr(v.left.ox, v.left.oy),
    lKnob: tr(v.left.kx, v.left.ky),
    rBase: tr(v.right.ox, v.right.oy),
    rKnob: tr(v.right.kx, v.right.ky),
    lActive: b(v.left.active),
    rActive: b(v.right.active),
    // the glow under the knob grows as the thumb presses harder and lights fully on the click
    l3: v.left.click ? 1 : 0.45 * v.left.press,
    r3: v.right.click ? 1 : 0.45 * v.right.press,
    tpX: v.touch.x,
    tpY: v.touch.y,
    light: look.color,
    lightOn: look.lightOn,
    led0: b(look.leds[0]),
    led1: b(look.leds[1]),
    led2: b(look.leds[2]),
    led3: b(look.leds[3]),
    led4: b(look.leds[4]),
    muteLed: look.muteLed,
    rumble: look.rumble,
  };
}
