// The on-screen DualSense: the Skia scene (scene.tsx) plus crisp React Native text on top.
// Everything that moves reads one grouped shared value through Skia's `select`, so touches never
// re-render React.
import { Canvas, select } from "@shopify/react-native-skia";
import React, { useMemo } from "react";
import { StyleSheet, Text, View } from "react-native";
import type { SharedValue } from "react-native-reanimated";
import { useDerivedValue } from "react-native-reanimated";
import type { FaceStyle } from "../buttons";
import type { Layout } from "../layout";
import { LABEL, Scene, makePaths } from "./scene";
import type { Val, VisState } from "./scene";

export type { VisState } from "./scene";

type Props = {
  layout: Layout;
  vis: SharedValue<VisState>;
  pulse: SharedValue<number>;
  status: { title: string; detail?: string; dim: boolean };
  /** Shapes (✕○□△, L1/L2) or letters (A B X Y, LB/LT). */
  face: FaceStyle;
};

export function Controller({ layout: L, vis, pulse, status, face }: Props) {
  const u = L.u;
  const paths = useMemo(() => makePaths(L, face), [L, face]);
  const [l1, l2, r1, r2] = face === "letters" ? ["LB", "LT", "RB", "RT"] : ["L1", "L2", "R1", "R2"];
  const lightOpacity = useDerivedValue(() => {
    const v = vis.value;
    const base = v.lightOn > 0.5 ? 1 : 0.25 + 0.75 * pulse.value;
    return Math.min(1, base * (0.85 + 0.5 * v.rumble));
  });
  const lightGlow = useDerivedValue(() => 0.55 + 0.45 * vis.value.rumble);
  const fingerTransform = useDerivedValue(() => [{ translateX: vis.value.tpX }, { translateY: vis.value.tpY }]);
  const val = useMemo<Val>(() => (key) => select(vis, key), [vis]);

  return (
    <View style={StyleSheet.absoluteFill} pointerEvents="none">
      <Canvas style={StyleSheet.absoluteFill}>
        <Scene L={L} paths={paths} face={face} val={val} lightOpacity={lightOpacity} lightGlow={lightGlow} fingerTransform={fingerTransform} />
      </Canvas>
      {/* labels and the status line live in plain React Native text: crisp and simple */}
      <Text style={[styles.label, { left: L.l2.x, top: L.l2.y, width: L.l2.w, height: L.l2.h, lineHeight: L.l2.h, fontSize: 15 * u }]}>{l2}</Text>
      <Text style={[styles.label, { left: L.l1.x, top: L.l1.y, width: L.l1.w, height: L.l1.h, lineHeight: L.l1.h, fontSize: 14 * u }]}>{l1}</Text>
      <Text style={[styles.label, { left: L.r2.x, top: L.r2.y, width: L.r2.w, height: L.r2.h, lineHeight: L.r2.h, fontSize: 15 * u }]}>{r2}</Text>
      <Text style={[styles.label, { left: L.r1.x, top: L.r1.y, width: L.r1.w, height: L.r1.h, lineHeight: L.r1.h, fontSize: 14 * u }]}>{r1}</Text>
      <View style={[styles.statusBox, { left: L.touchpad.x + 12 * u, top: L.touchpad.y, width: L.touchpad.w - 24 * u, height: L.touchpad.h }]}>
        <Text numberOfLines={1} style={[styles.statusTitle, { fontSize: 14 * u, opacity: status.dim ? 0.38 : 0.92 }]}>{status.title}</Text>
        {status.detail ? (
          <Text numberOfLines={2} style={[styles.statusDetail, { fontSize: 11.5 * u }]}>{status.detail}</Text>
        ) : null}
      </View>
    </View>
  );
}

const styles = StyleSheet.create({
  label: {
    position: "absolute",
    textAlign: "center",
    color: LABEL,
    fontWeight: "700",
    letterSpacing: 1,
  },
  statusBox: {
    position: "absolute",
    justifyContent: "flex-end",
    alignItems: "center",
    paddingBottom: 10,
  },
  statusTitle: {
    color: "#e8ecf5",
    fontWeight: "600",
    textAlign: "center",
  },
  statusDetail: {
    color: "rgba(232,236,245,0.55)",
    textAlign: "center",
    marginTop: 2,
  },
});

