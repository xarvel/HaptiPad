import fs from "node:fs";
import path from "node:path";
import React from "react";
import { Group } from "@shopify/react-native-skia";
import { drawOffscreen, makeOffscreenSurface } from "@shopify/react-native-skia/lib/module/headless";
import { Scene, makePaths } from "APP/src/ui/scene";
import { computeLayout } from "APP/src/layout";
import { InputEngine } from "APP/src/input";
import { lookFor, toVis } from "APP/src/ui/visual";

declare const APP_DIR: string;
declare const OUT_DIR: string;

async function main() {
  const ckDir = path.join(APP_DIR, "node_modules/canvaskit-wasm/bin/full");
  // eslint-disable-next-line @typescript-eslint/no-require-imports
  const CanvasKitInit = require(path.join(ckDir, "canvaskit.js"));
  (globalThis as any).CanvasKit = await CanvasKitInit({ locateFile: (f: string) => path.join(ckDir, f) });

  const W = Number(process.env.W ?? 852), H = Number(process.env.H ?? 393), S = Number(process.env.S ?? 2);
  const insets = JSON.parse(process.env.INSETS ?? '{"top":0,"right":59,"bottom":21,"left":59}');
  const L = computeLayout(W, H, insets);
  const face = process.env.FACE === "letters" ? "letters" : "shapes"; // FACE=letters: A B X Y
  const paths = makePaths(L, face);
  const c = (r: { x: number; y: number; w: number; h: number }) => [r.x + r.w / 2, r.y + r.h / 2];

  const scenes: Record<string, { status: any; rumble?: number; touches?: (e: InputEngine) => void; analog?: boolean; press?: boolean }> = {
    searching: { status: { kind: "searching" } },
    pin: { status: { kind: "needsPin", server: "MacBook", why: "new" } },
    playing: {
      status: { kind: "connected", server: "MacBook", player: 1, games: 1, rttMs: 7 },
      rumble: 0.4,
      touches: (e) => {
        e.touchStart(1, L.leftStick.x - 10, L.leftStick.y + 10, 0);
        e.touchMove(1, L.leftStick.x + 25, L.leftStick.y - 30, 5);
        e.touchStart(2, L.faceButtons.cross.x, L.faceButtons.cross.y, 6);
        const [rx, ry] = c(L.r2);
        e.touchStart(3, rx, ry, 7);
        const [lx, ly] = c(L.dpadKeys.left);
        e.touchStart(4, lx, ly, 8);
      },
    },
    player2: {
      status: { kind: "connected", server: "MacBook", player: 2, games: 1, rttMs: 9 },
      analog: true,
      touches: (e) => {
        e.touchStart(1, L.rightStick.x, L.rightStick.y, 0);
        e.touchEnd(1, 50);
        e.touchStart(2, L.rightStick.x, L.rightStick.y, 200);
        e.touchMove(2, L.rightStick.x - 70, L.rightStick.y - 20, 250);
        const [lx, ly] = c(L.l2);
        e.touchStart(3, lx, ly, 260);
        e.touchMove(3, lx, ly + 8, 270);
        e.touchStart(5, L.touchpad.x + L.touchpad.w * 0.7, L.touchpad.y + L.touchpad.h * 0.4, 280);
        e.touchStart(6, L.faceButtons.triangle.x, L.faceButtons.triangle.y, 290);
        e.touchStart(7, L.ps.x, L.ps.y, 300);
      },
    },
    // for the store screenshots: a hit in the game (strong rumble) and the fourth player
    rumble: {
      status: { kind: "connected", server: "MacBook", player: 1, games: 1, rttMs: 6 },
      rumble: 1,
      touches: (e) => {
        e.touchStart(1, L.leftStick.x + 5, L.leftStick.y - 5, 0);
        e.touchMove(1, L.leftStick.x + 45, L.leftStick.y - 10, 5);
        const [rx, ry] = c(L.r2);
        e.touchStart(2, rx, ry, 6);
        e.touchStart(3, L.faceButtons.circle.x, L.faceButtons.circle.y, 7);
      },
    },
    // pressing the sticks harder: the glow grows under the left thumb, the right stick is clicked
    press: {
      status: { kind: "connected", server: "MacBook", player: 1, games: 1, rttMs: 7 },
      press: true,
      touches: (e) => {
        const ls = L.leftStick;
        const rs = L.rightStick;
        e.touchStart(1, ls.x, ls.y, 0, 20);
        e.touchMove(1, ls.x + 10, ls.y - 30, 100, 20);
        e.touchMove(1, ls.x + 12, ls.y - 32, 300, 24);
        e.touchStart(2, rs.x, rs.y, 0, 20);
        e.touchMove(2, rs.x - 20, rs.y - 5, 100, 20);
        e.touchMove(2, rs.x - 22, rs.y - 6, 300, 27);
        e.touchMove(2, rs.x - 24, rs.y - 7, 316, 27);
      },
    },
    coop: {
      status: { kind: "connected", server: "MacBook", player: 4, games: 1, rttMs: 8 },
      touches: (e) => {
        e.touchStart(1, L.leftStick.x, L.leftStick.y, 0);
        e.touchMove(1, L.leftStick.x - 35, L.leftStick.y + 25, 5);
        e.touchStart(2, L.faceButtons.square.x, L.faceButtons.square.y, 6);
        const [ux, uy] = c(L.dpadKeys.up);
        e.touchStart(3, ux, uy, 7);
      },
    },
  };
  // where React Native draws its text on top of the scene (labels and the status line), for tools/store
  fs.writeFileSync(path.join(OUT_DIR, "layout.json"), JSON.stringify({ W, H, S, u: L.u, face, l1: L.l1, l2: L.l2, r1: L.r1, r2: L.r2, touchpad: L.touchpad }));
  const only = process.argv[2];
  for (const [name, sc] of Object.entries(scenes)) {
    if (only && only !== name) continue;
    const engine = new InputEngine(L, { analogTriggers: !!sc.analog, stickPress: sc.press ? "medium" : "off" });
    sc.touches?.(engine);
    const vis = toVis(engine.frame, L, lookFor(sc.status, sc.rumble ?? 0));
    const val = (k: string) => (vis as any)[k];
    const surface = makeOffscreenSurface(W * S, H * S);
    const image = await drawOffscreen(
      surface,
      <Group transform={[{ scale: S }]}>
        <Scene L={L} paths={paths} face={face} val={val as any} lightOpacity={vis.lightOn ? Math.min(1, 0.85 + 0.5 * vis.rumble) : 0.6} lightGlow={0.55 + 0.45 * vis.rumble} fingerTransform={[{ translateX: vis.tpX }, { translateY: vis.tpY }]} />
      </Group>,
    );
    const file = path.join(OUT_DIR, `${name}.png`);
    fs.writeFileSync(file, image.encodeToBytes());
    console.log("wrote", file);
  }
}
main().catch((e) => {
  console.error(e);
  process.exit(1);
});
