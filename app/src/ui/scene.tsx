// The Skia half of the on-screen DualSense. Pure Skia, no React Native: the app feeds it
// animated values (Skia `select` on one shared value), tools/preview.mjs feeds it plain values and
// renders it headless with CanvasKit to a PNG.
import {
  BlurMask,
  Circle,
  Group,
  LinearGradient,
  Path,
  Points,
  RadialGradient,
  Rect,
  RoundedRect,
  Shadow,
  Skia,
  vec,
} from "@shopify/react-native-skia";
import type { SkPath } from "@shopify/react-native-skia";
import React, { useMemo } from "react";
import type { FaceStyle } from "../buttons";
import type { Layout, Rect as LRect } from "../layout";

/** Everything that changes on screen. Numbers are 0..1 unless stated. */
export type VisState = {
  cross: number;
  circle: number;
  square: number;
  triangle: number;
  up: number;
  down: number;
  left: number;
  right: number;
  l1: number;
  r1: number;
  l2: number;
  r2: number;
  create: number;
  options: number;
  ps: number;
  mute: number;
  touchpad: number;
  l2Fill: number;  // trigger travel shown as a fill: its height and top, in points
  l2FillY: number;
  r2Fill: number;
  r2FillY: number;
  lBase: Array<{ translateX: number } | { translateY: number }>;
  lKnob: Array<{ translateX: number } | { translateY: number }>;
  rBase: Array<{ translateX: number } | { translateY: number }>;
  rKnob: Array<{ translateX: number } | { translateY: number }>;
  lActive: number;
  rActive: number;
  l3: number;
  r3: number;
  tpX: number;
  tpY: number;
  light: string;      // light bar colour
  lightOn: number;    // 1 steady, 0 = pulsing (searching)
  led0: number;
  led1: number;
  led2: number;
  led3: number;
  led4: number;
  muteLed: number;    // orange: the app needs attention (PIN)
  rumble: number;     // current rumble strength, makes the light bar flare
};

export const SYMBOL = {
  triangle: "#36e2b4",
  circle: "#ff5470",
  cross: "#6aa8ff",
  square: "#ff73d7",
};

/** The letters on the same four buttons (A B X Y style), in the colours such pads print them. */
export const LETTER = {
  triangle: "#f6c431", // Y
  circle: "#ff5a5f", // B
  cross: "#57d36b", // A
  square: "#4d90ff", // X
};

export function faceColors(face: FaceStyle) {
  return face === "letters" ? LETTER : SYMBOL;
}

const KEY_TOP = "#262c3d";
const KEY_BOTTOM = "#141823";
const KEY_EDGE = "rgba(255,255,255,0.10)";
export const LABEL = "rgba(255,255,255,0.55)";

/** Reads one key of the visual state: an animated selector in the app, a plain value in the preview. */
export type Val = <K extends keyof VisState>(key: K) => unknown;

export type SceneProps = {
  L: Layout;
  paths: Paths;
  /** Shapes (✕○□△) or letters (A B X Y) on the face buttons; paths must be made for the same. */
  face?: FaceStyle;
  val: Val;
  lightOpacity: unknown;
  lightGlow: unknown;
  fingerTransform: unknown;
};

export function Scene({ L, paths, face = "shapes", val, lightOpacity, lightGlow, fingerTransform }: SceneProps) {
  const u = L.u;
  const FACE = faceColors(face);
  return (
    <Group>
        {/* backdrop */}
        <Rect x={0} y={0} width={L.width} height={L.height}>
          <RadialGradient c={vec(L.width / 2, L.touchpad.y + L.touchpad.h)} r={L.width * 0.75} colors={["#171b28", "#07080c"]} />
        </Rect>

        {/* shell: the two grips and the body, like a DualSense lying under the screen */}
        <Path path={paths.shell}>
          <LinearGradient start={vec(0, L.safe.y)} end={vec(0, L.height)} colors={["#1a1e2b", "#0e1017"]} />
        </Path>
        <Path path={paths.shell} style="stroke" strokeWidth={1.2} color="rgba(255,255,255,0.06)" />
        <Path path={paths.centerPanel}>
          <LinearGradient start={vec(0, L.touchpad.y)} end={vec(0, L.height)} colors={["#0c0e14", "#090a0f"]} />
        </Path>

        {/* light bar around the touchpad */}
        <Group opacity={lightOpacity as never}>
          {[L.lightLeft, L.lightRight].map((r, i) => (
            <Group key={i}>
              <RoundedRect x={r.x - 3 * u} y={r.y} width={r.w + 6 * u} height={r.h} r={r.r * 2} color={val("light") as never} opacity={lightGlow as never}>
                <BlurMask blur={10 * u} style="normal" />
              </RoundedRect>
              <RoundedRect x={r.x} y={r.y} width={r.w} height={r.h} r={r.r} color={val("light") as never} />
            </Group>
          ))}
        </Group>

        {/* touchpad */}
        <RoundedRect x={L.touchpad.x} y={L.touchpad.y} width={L.touchpad.w} height={L.touchpad.h} r={L.touchpad.r}>
          <LinearGradient start={vec(0, L.touchpad.y)} end={vec(0, L.touchpad.y + L.touchpad.h)} colors={["#1f2534", "#131722"]} />
          <Shadow dx={0} dy={2 * u} blur={6 * u} color="rgba(0,0,0,0.6)" inner />
        </RoundedRect>
        <Points points={paths.texture} mode="points" color="rgba(255,255,255,0.045)" strokeWidth={1.6 * u} strokeCap="round" />
        <RoundedRect x={L.touchpad.x} y={L.touchpad.y} width={L.touchpad.w} height={L.touchpad.h} r={L.touchpad.r} style="stroke" strokeWidth={1} color={KEY_EDGE} />
        <Group opacity={val("touchpad") as never}>
          <RoundedRect x={L.touchpad.x} y={L.touchpad.y} width={L.touchpad.w} height={L.touchpad.h} r={L.touchpad.r} color="rgba(255,255,255,0.05)" />
          <Group transform={fingerTransform as never}>
            <Circle cx={0} cy={0} r={34 * u}>
              <RadialGradient c={vec(0, 0)} r={34 * u} colors={["rgba(255,255,255,0.35)", "rgba(255,255,255,0)"]} />
            </Circle>
          </Group>
        </Group>

        {/* player LEDs */}
        {L.leds.map((r, i) => (
          <Group key={i} opacity={val(`led${i}` as "led0") as never}>
            <RoundedRect x={r.x - 2 * u} y={r.y - 2 * u} width={r.w + 4 * u} height={r.h + 4 * u} r={r.r * 2} color="#ffffff">
              <BlurMask blur={4 * u} style="normal" />
            </RoundedRect>
            <RoundedRect x={r.x} y={r.y} width={r.w} height={r.h} r={r.r} color="#ffffff" />
          </Group>
        ))}
        {L.leds.map((r, i) => (
          <RoundedRect key={`o${i}`} x={r.x} y={r.y} width={r.w} height={r.h} r={r.r} style="stroke" strokeWidth={0.8} color="rgba(255,255,255,0.14)" />
        ))}

        {/* Create / Options */}
        <Key rect={L.create} u={u} pressed={val("create") as never} />
        <Path path={paths.createGlyph} style="stroke" strokeWidth={1.6 * u} strokeCap="round" color={LABEL} />
        <Key rect={L.options} u={u} pressed={val("options") as never} />
        <Path path={paths.optionsGlyph} style="stroke" strokeWidth={1.6 * u} strokeCap="round" color={LABEL} />

        {/* PS and mute */}
        <Group opacity={val("ps") as never}>
          <Circle cx={L.ps.x} cy={L.ps.y} r={L.ps.r + 6 * u} color={val("light") as never}>
            <BlurMask blur={9 * u} style="normal" />
          </Circle>
        </Group>
        <Circle cx={L.ps.x} cy={L.ps.y} r={L.ps.r}>
          <RadialGradient c={vec(L.ps.x - 5 * u, L.ps.y - 6 * u)} r={L.ps.r * 1.4} colors={["#30374b", "#141824"]} />
          <Shadow dx={0} dy={2 * u} blur={4 * u} color="rgba(0,0,0,0.7)" />
        </Circle>
        <Circle cx={L.ps.x} cy={L.ps.y} r={L.ps.r} style="stroke" strokeWidth={1} color={KEY_EDGE} />
        <Path path={paths.homeGlyph} style="stroke" strokeWidth={1.8 * u} strokeJoin="round" strokeCap="round" color="rgba(255,255,255,0.75)" />
        <Group opacity={val("muteLed") as never}>
          <RoundedRect x={L.mute.x - 3 * u} y={L.mute.y - 3 * u} width={L.mute.w + 6 * u} height={L.mute.h + 6 * u} r={L.mute.r + 3 * u} color="#ff8a1f">
            <BlurMask blur={8 * u} style="normal" />
          </RoundedRect>
        </Group>
        <Key rect={L.mute} u={u} pressed={val("mute") as never} />
        <Path path={paths.dotsGlyph} style="stroke" strokeWidth={2.4 * u} strokeCap="round" color={LABEL} />

        {/* shoulders */}
        <Shoulder rect={L.l2} u={u} pressed={val("l2") as never} fill={val("l2Fill") as never} fillY={val("l2FillY") as never} color={val("light") as never} />
        <Shoulder rect={L.r2} u={u} pressed={val("r2") as never} fill={val("r2Fill") as never} fillY={val("r2FillY") as never} color={val("light") as never} />
        <Key rect={L.l1} u={u} pressed={val("l1") as never} />
        <Key rect={L.r1} u={u} pressed={val("r1") as never} />

        {/* D-pad */}
        {(["up", "down", "left", "right"] as const).map((k) => (
          <Group key={k}>
            <PathKey path={paths.dpadKeys[k]} bounds={L.dpadKeys[k]} u={u} pressed={val(k)} />
            <Path path={paths.arrows[k]} color="rgba(255,255,255,0.6)" />
          </Group>
        ))}

        {/* face buttons */}
        {(["triangle", "circle", "cross", "square"] as const).map((k) => {
          const c = L.faceButtons[k];
          return (
            <Group key={k}>
              <Group opacity={val(k) as never}>
                <Circle cx={c.x} cy={c.y} r={c.r + 7 * u} color={FACE[k]}>
                  <BlurMask blur={12 * u} style="normal" />
                </Circle>
              </Group>
              <Circle cx={c.x} cy={c.y} r={c.r}>
                <RadialGradient c={vec(c.x - c.r * 0.35, c.y - c.r * 0.45)} r={c.r * 1.5} colors={["#2c3346", "#12151f"]} />
                <Shadow dx={0} dy={3 * u} blur={5 * u} color="rgba(0,0,0,0.75)" />
              </Circle>
              <Group opacity={val(k) as never}>
                <Circle cx={c.x} cy={c.y} r={c.r} color={FACE[k]} opacity={0.28} />
              </Group>
              <Circle cx={c.x} cy={c.y} r={c.r} style="stroke" strokeWidth={1} color={KEY_EDGE} />
              <Path path={paths.symbols[k]} style="stroke" strokeWidth={2.6 * u} strokeCap="round" strokeJoin="round" color={FACE[k]} />
            </Group>
          );
        })}

        {/* sticks */}
        <Stick L={L} u={u} base={val("lBase") as never} knob={val("lKnob") as never} active={val("lActive") as never} click={val("l3") as never} light={val("light") as never} />
        <Stick L={L} u={u} base={val("rBase") as never} knob={val("rKnob") as never} active={val("rActive") as never} click={val("r3") as never} light={val("light") as never} />
    </Group>
  );
}

function Key({ rect: r, u, pressed }: { rect: LRect; u: number; pressed: unknown }) {
  return (
    <Group>
      <RoundedRect x={r.x} y={r.y} width={r.w} height={r.h} r={r.r}>
        <LinearGradient start={vec(0, r.y)} end={vec(0, r.y + r.h)} colors={[KEY_TOP, KEY_BOTTOM]} />
        <Shadow dx={0} dy={2 * u} blur={4 * u} color="rgba(0,0,0,0.7)" />
      </RoundedRect>
      <Group opacity={pressed as never}>
        <RoundedRect x={r.x} y={r.y} width={r.w} height={r.h} r={r.r} color="rgba(255,255,255,0.22)" />
      </Group>
      <RoundedRect x={r.x + 0.5} y={r.y + 0.5} width={r.w - 1} height={r.h - 1} r={r.r} style="stroke" strokeWidth={1} color={KEY_EDGE} />
    </Group>
  );
}

function PathKey({ path, bounds: r, u, pressed }: { path: SkPath; bounds: LRect; u: number; pressed: unknown }) {
  return (
    <Group>
      <Path path={path}>
        <LinearGradient start={vec(0, r.y)} end={vec(0, r.y + r.h)} colors={[KEY_TOP, KEY_BOTTOM]} />
        <Shadow dx={0} dy={2 * u} blur={4 * u} color="rgba(0,0,0,0.7)" />
      </Path>
      <Group opacity={pressed as never}>
        <Path path={path} color="rgba(255,255,255,0.22)" />
      </Group>
      <Path path={path} style="stroke" strokeWidth={1} color={KEY_EDGE} />
    </Group>
  );
}

function Shoulder({ rect: r, u, pressed, fill, fillY, color }: {
  rect: LRect; u: number; pressed: unknown; fill: unknown; fillY: unknown; color: unknown;
}) {
  const clip = useMemo(() => Skia.RRectXY(Skia.XYWHRect(r.x, r.y, r.w, r.h), r.r, r.r), [r]);
  return (
    <Group>
      <RoundedRect x={r.x} y={r.y} width={r.w} height={r.h} r={r.r}>
        <LinearGradient start={vec(0, r.y)} end={vec(0, r.y + r.h)} colors={["#2a3143", KEY_BOTTOM]} />
        <Shadow dx={0} dy={2 * u} blur={4 * u} color="rgba(0,0,0,0.7)" />
      </RoundedRect>
      <Group clip={clip}>
        {/* trigger travel: fills from the bottom with the light bar colour */}
        <Group opacity={0.55}>
          <Rect x={r.x} y={fillY as never} width={r.w} height={fill as never} color={color as never} />
        </Group>
      </Group>
      <Group opacity={pressed as never}>
        <RoundedRect x={r.x} y={r.y} width={r.w} height={r.h} r={r.r} color="rgba(255,255,255,0.12)" />
      </Group>
      <RoundedRect x={r.x + 0.5} y={r.y + 0.5} width={r.w - 1} height={r.h - 1} r={r.r} style="stroke" strokeWidth={1} color={KEY_EDGE} />
    </Group>
  );
}

function Stick({ L, u, base, knob, active, click, light }: {
  L: Layout; u: number; base: unknown; knob: unknown; active: unknown; click: unknown; light: unknown;
}) {
  const R = L.leftStick.r;
  const k = L.knobR;
  return (
    <Group>
      <Group transform={base as never}>
        <Circle cx={0} cy={0} r={R}>
          <RadialGradient c={vec(0, 0)} r={R} colors={["#07080c", "#11141c", "#1a1f2b"]} positions={[0, 0.7, 1]} />
          <Shadow dx={0} dy={-1 * u} blur={4 * u} color="rgba(0,0,0,0.9)" inner />
        </Circle>
        <Circle cx={0} cy={0} r={R} style="stroke" strokeWidth={1.2} color="rgba(255,255,255,0.09)" />
        <Group opacity={active as never}>
          <Circle cx={0} cy={0} r={R} style="stroke" strokeWidth={1.5} color={light as never} opacity={0.5} />
        </Group>
      </Group>
      <Group transform={knob as never}>
        <Group opacity={click as never}>
          <Circle cx={0} cy={0} r={k + 8 * u} color={light as never}>
            <BlurMask blur={10 * u} style="normal" />
          </Circle>
        </Group>
        <Circle cx={0} cy={0} r={k}>
          <RadialGradient c={vec(-k * 0.3, -k * 0.4)} r={k * 1.5} colors={["#3a4258", "#191d29"]} />
          <Shadow dx={0} dy={5 * u} blur={8 * u} color="rgba(0,0,0,0.85)" />
        </Circle>
        <Circle cx={0} cy={0} r={k * 0.72} style="stroke" strokeWidth={1.4 * u} color="rgba(255,255,255,0.07)" />
        <Circle cx={0} cy={0} r={k * 0.48}>
          <RadialGradient c={vec(0, k * 0.1)} r={k * 0.5} colors={["#141822", "#202636"]} />
        </Circle>
        <Circle cx={0} cy={0} r={k} style="stroke" strokeWidth={1} color="rgba(255,255,255,0.12)" />
      </Group>
    </Group>
  );
}

// ---- static paths -----------------------------------------------------------------------

export type Paths = {
  shell: SkPath;
  centerPanel: SkPath;
  texture: Array<{ x: number; y: number }>;
  symbols: Record<"triangle" | "circle" | "cross" | "square", SkPath>;
  arrows: Record<"up" | "down" | "left" | "right", SkPath>;
  dpadKeys: Record<"up" | "down" | "left" | "right", SkPath>;
  createGlyph: SkPath;
  optionsGlyph: SkPath;
  homeGlyph: SkPath;
  dotsGlyph: SkPath;
};

export function makePaths(L: Layout, face: FaceStyle = "shapes"): Paths {
  const u = L.u;
  const shell = Skia.PathBuilder.Make();
  const top = L.safe.y + 16 * u;
  const w = L.width;
  const h = L.height;
  // body from wing to wing, grips sweeping down to the bottom corners
  shell.moveTo(L.safe.x + 30 * u, top);
  shell.lineTo(w - L.safe.x - 30 * u, top);
  shell.cubicTo(w - L.safe.x + 4 * u, top, w - 2 * u, top + 40 * u, w - 2 * u, h * 0.55);
  shell.cubicTo(w - 2 * u, h * 0.85, w - 30 * u, h + 10 * u, w - 140 * u, h + 10 * u);
  shell.lineTo(w * 0.62, h + 10 * u);
  shell.cubicTo(w * 0.58, h * 0.86, w * 0.42, h * 0.86, w * 0.38, h + 10 * u);
  shell.lineTo(140 * u, h + 10 * u);
  shell.cubicTo(30 * u, h + 10 * u, 2 * u, h * 0.85, 2 * u, h * 0.55);
  shell.cubicTo(2 * u, top + 40 * u, L.safe.x - 4 * u, top, L.safe.x + 30 * u, top);
  shell.close();

  const centerPanel = Skia.PathBuilder.Make();
  const tp = L.touchpad;
  centerPanel.addRRect(Skia.RRectXY(Skia.XYWHRect(tp.x - 26 * u, tp.y - 2 * u, tp.w + 52 * u, (L.mute.y + L.mute.h + 14 * u) - tp.y), 30 * u, 30 * u));

  const texture: Array<{ x: number; y: number }> = [];
  const step = 9 * u;
  for (let y = tp.y + step; y < tp.y + tp.h - step / 2; y += step) {
    for (let x = tp.x + step; x < tp.x + tp.w - step / 2; x += step) texture.push({ x, y });
  }

  const sym = (k: "triangle" | "circle" | "cross" | "square") => {
    const c = L.faceButtons[k];
    const p = Skia.PathBuilder.Make();
    const s = c.r * 0.42;
    if (k === "cross") {
      p.moveTo(c.x - s, c.y - s);
      p.lineTo(c.x + s, c.y + s);
      p.moveTo(c.x + s, c.y - s);
      p.lineTo(c.x - s, c.y + s);
    } else if (k === "circle") {
      p.addCircle(c.x, c.y, s * 1.05);
    } else if (k === "square") {
      p.addRect(Skia.XYWHRect(c.x - s * 0.9, c.y - s * 0.9, s * 1.8, s * 1.8));
    } else {
      const r = s * 1.15;
      p.moveTo(c.x, c.y - r);
      p.lineTo(c.x + r * 0.95, c.y + r * 0.62);
      p.lineTo(c.x - r * 0.95, c.y + r * 0.62);
      p.close();
    }
    return p.build();
  };

  // A B X Y in strokes, so they need no font: A where ✕ is, B for ○, X for □, Y for △
  const letter = (k: "triangle" | "circle" | "cross" | "square") => {
    const c = L.faceButtons[k];
    const p = Skia.PathBuilder.Make();
    const h = c.r * 0.44;
    const w = h * 0.78;
    const { x, y } = c;
    if (k === "cross") {
      p.moveTo(x - w, y + h);
      p.lineTo(x, y - h);
      p.lineTo(x + w, y + h);
      p.moveTo(x - w * 0.5, y + h * 0.3);
      p.lineTo(x + w * 0.5, y + h * 0.3);
    } else if (k === "circle") {
      const l = x - w * 0.7;
      const m = y - h * 0.04;
      p.moveTo(l, y + h);
      p.lineTo(l, y - h);
      p.lineTo(x + w * 0.05, y - h);
      p.cubicTo(x + w * 0.85, y - h, x + w * 0.85, m, x + w * 0.05, m);
      p.lineTo(l, m);
      p.moveTo(x + w * 0.05, m);
      p.cubicTo(x + w * 1.02, m, x + w * 1.02, y + h, x + w * 0.1, y + h);
      p.lineTo(l, y + h);
    } else if (k === "square") {
      p.moveTo(x - w, y - h);
      p.lineTo(x + w, y + h);
      p.moveTo(x + w, y - h);
      p.lineTo(x - w, y + h);
    } else {
      p.moveTo(x - w, y - h);
      p.lineTo(x, y + h * 0.05);
      p.lineTo(x + w, y - h);
      p.moveTo(x, y + h * 0.05);
      p.lineTo(x, y + h);
    }
    return p.build();
  };
  const face4 = face === "letters" ? letter : sym;

  const arrow = (k: "up" | "down" | "left" | "right") => {
    const r = L.dpadKeys[k];
    const cx = r.x + r.w / 2;
    const cy = r.y + r.h / 2;
    const s = 6 * u;
    const p = Skia.PathBuilder.Make();
    if (k === "up") {
      p.moveTo(cx, cy - s);
      p.lineTo(cx + s, cy + s * 0.6);
      p.lineTo(cx - s, cy + s * 0.6);
    } else if (k === "down") {
      p.moveTo(cx, cy + s);
      p.lineTo(cx + s, cy - s * 0.6);
      p.lineTo(cx - s, cy - s * 0.6);
    } else if (k === "left") {
      p.moveTo(cx - s, cy);
      p.lineTo(cx + s * 0.6, cy - s);
      p.lineTo(cx + s * 0.6, cy + s);
    } else {
      p.moveTo(cx + s, cy);
      p.lineTo(cx - s * 0.6, cy - s);
      p.lineTo(cx - s * 0.6, cy + s);
    }
    p.close();
    return p.build();
  };


  // D-pad keys: separate keys that point at the centre, like the DualSense's
  const dpadKey = (angleDeg: number) => {
    const { x: cx, y: cy, arm, key: w } = L.dpad;
    const a = (angleDeg * Math.PI) / 180;
    const rot = (dx: number, dy: number): [number, number] => [
      cx + dx * Math.cos(a) - dy * Math.sin(a),
      cy + dx * Math.sin(a) + dy * Math.cos(a),
    ];
    const r = 9 * u;
    const pts: Array<[number, number]> = [];
    const b = Skia.PathBuilder.Make();
    const outer = -arm;
    const shoulder = -w * 0.6;
    const tip = -w * 0.2;
    const move = (dx: number, dy: number) => b.moveTo(...rot(dx, dy));
    const line = (dx: number, dy: number) => b.lineTo(...rot(dx, dy));
    const quad = (cx1: number, cy1: number, dx: number, dy: number) => {
      const [x1, y1] = rot(cx1, cy1);
      const [x2, y2] = rot(dx, dy);
      b.quadTo(x1, y1, x2, y2);
    };
    void pts;
    move(-w / 2, outer + r);
    quad(-w / 2, outer, -w / 2 + r, outer);
    line(w / 2 - r, outer);
    quad(w / 2, outer, w / 2, outer + r);
    line(w / 2, shoulder);
    line(0, tip);
    line(-w / 2, shoulder);
    b.close();
    return b.build();
  };

  const createGlyph = Skia.PathBuilder.Make();
  {
    const r = L.create;
    const cx = r.x + r.w / 2;
    const cy = r.y + r.h / 2;
    if (face === "letters") {
      // two overlapping squares, the "view" mark of letter-style pads
      const s = 5 * u;
      createGlyph.addRect(Skia.XYWHRect(cx - 3.5 * u, cy - 8 * u, s, s));
      createGlyph.addRect(Skia.XYWHRect(cx - 1.5 * u, cy - 6 * u, s, s));
    } else {
      // three short rays, the "share" mark
      createGlyph.moveTo(cx - 3.5 * u, cy - 6 * u);
      createGlyph.lineTo(cx - 3.5 * u, cy - 1 * u);
      createGlyph.moveTo(cx, cy - 7 * u);
      createGlyph.lineTo(cx, cy - 2 * u);
      createGlyph.moveTo(cx + 3.5 * u, cy - 6 * u);
      createGlyph.lineTo(cx + 3.5 * u, cy - 1 * u);
    }
  }
  const optionsGlyph = Skia.PathBuilder.Make();
  {
    const r = L.options;
    const cx = r.x + r.w / 2;
    const cy = r.y + r.h / 2;
    for (const dy of [-5, -1, 3]) {
      optionsGlyph.moveTo(cx - 4 * u, cy + dy * u);
      optionsGlyph.lineTo(cx + 4 * u, cy + dy * u);
    }
  }
  const homeGlyph = Skia.PathBuilder.Make();
  {
    const { x, y } = L.ps;
    const s = 7 * u;
    homeGlyph.moveTo(x - s, y - s * 0.05);
    homeGlyph.lineTo(x, y - s * 0.95);
    homeGlyph.lineTo(x + s, y - s * 0.05);
    homeGlyph.moveTo(x - s * 0.72, y - s * 0.3);
    homeGlyph.lineTo(x - s * 0.72, y + s * 0.85);
    homeGlyph.lineTo(x + s * 0.72, y + s * 0.85);
    homeGlyph.lineTo(x + s * 0.72, y - s * 0.3);
  }
  const dotsGlyph = Skia.PathBuilder.Make();
  {
    const r = L.mute;
    const cx = r.x + r.w / 2;
    const cy = r.y + r.h / 2;
    for (const dx of [-7, 0, 7]) {
      dotsGlyph.moveTo(cx + dx * u, cy);
      dotsGlyph.lineTo(cx + dx * u + 0.01, cy);
    }
  }

  return {
    shell: shell.build(),
    centerPanel: centerPanel.build(),
    texture,
    symbols: { triangle: face4("triangle"), circle: face4("circle"), cross: face4("cross"), square: face4("square") },
    arrows: { up: arrow("up"), down: arrow("down"), left: arrow("left"), right: arrow("right") },
    dpadKeys: { up: dpadKey(0), right: dpadKey(90), down: dpadKey(180), left: dpadKey(270) },
    createGlyph: createGlyph.build(),
    optionsGlyph: optionsGlyph.build(),
    homeGlyph: homeGlyph.build(),
    dotsGlyph: dotsGlyph.build(),
  };
}

