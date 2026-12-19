// Clip-on keys on the controller: a ring where each learned key touches the screen, and the card
// that asks for the key while one is being learned. Touches go through to the controller's
// surface everywhere except the card (App.tsx leaves that area out while learning).
import React from "react";
import { Pressable, StyleSheet, Text, View } from "react-native";
import type { FaceStyle } from "../buttons";
import { keyLabel } from "../clipKeys";
import type { KeyControl, KeySpot } from "../clipKeys";
import { t } from "../i18n";
import type { Layout, Rect } from "../layout";

/** Where the learning card sits: over the touchpad and the buttons under it, away from the edges
 *  and corners where clip-on keys touch the screen. */
export function learnCard(L: Layout): Rect {
  const w = Math.max(L.touchpad.w, 300);
  const top = L.touchpad.y + 6 * L.u;
  return { x: L.width / 2 - w / 2, y: top, w, h: Math.min(L.height - top - 12, 190), r: 22 };
}

type Props = {
  layout: Layout;
  spots: KeySpot[];
  face: FaceStyle;
  accent: string;
  /** The control whose key is being learned, if any. */
  learning: KeyControl | null;
  onCancel(): void;
};

export function ClipKeyOverlay({ layout: L, spots, face, accent, learning, onCancel }: Props) {
  if (spots.length === 0 && !learning) return null;
  const card = learnCard(L);
  const ring = 15 * L.u;
  return (
    <View style={StyleSheet.absoluteFill} pointerEvents="box-none">
      {spots.map((s) => (
        <View
          key={s.id}
          pointerEvents="none"
          style={[
            styles.ring,
            { left: s.x - ring, top: s.y - ring, width: ring * 2, height: ring * 2, borderRadius: ring, borderColor: accent, opacity: learning === s.id ? 0.25 : 0.8 },
          ]}
        >
          <Text numberOfLines={1} style={[styles.ringText, { fontSize: 10 * L.u }]}>{keyLabel(s.id, face)}</Text>
        </View>
      ))}
      {learning ? (
        <View style={[styles.card, { left: card.x, top: card.y, width: card.w, height: card.h, borderRadius: card.r, borderColor: accent }]}>
          <Text style={styles.title}>{t.clipLearn(keyLabel(learning, face))}</Text>
          <Text style={styles.hint}>{t.clipLearnHint}</Text>
          <Pressable onPress={onCancel} hitSlop={8} style={[styles.cancel, { borderColor: accent }]}>
            <Text style={[styles.cancelText, { color: accent }]}>{t.cancel}</Text>
          </Pressable>
        </View>
      ) : null}
    </View>
  );
}

const styles = StyleSheet.create({
  ring: {
    position: "absolute",
    borderWidth: 2,
    backgroundColor: "rgba(7,8,12,0.55)",
    alignItems: "center",
    justifyContent: "center",
  },
  ringText: { color: "#e8ecf5", fontWeight: "700" },
  card: {
    position: "absolute",
    backgroundColor: "#121520",
    borderWidth: 1,
    paddingHorizontal: 18,
    paddingVertical: 14,
    alignItems: "center",
    justifyContent: "space-between",
  },
  title: { color: "#eef1f8", fontSize: 17, fontWeight: "700", textAlign: "center" },
  hint: { color: "#8a93ad", fontSize: 12.5, lineHeight: 17, textAlign: "center" },
  cancel: { borderWidth: 1, borderRadius: 14, paddingVertical: 8, paddingHorizontal: 22 },
  cancelText: { fontWeight: "700", fontSize: 14 },
});
