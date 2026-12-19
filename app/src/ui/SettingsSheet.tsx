// Settings: which Mac, the PIN, how it feels. Two columns, made for landscape.
import React, { useEffect, useState } from "react";
import { Linking, Modal, Platform, Pressable, ScrollView, Share, StyleSheet, Text, TextInput, View } from "react-native";
import type { FoundService, Status } from "../bridgeClient";
import { PIN_DIGITS } from "../protocol";
import { t } from "../i18n";
import { shapesNotShown } from "../buttons";
import type { ButtonsPref, FaceStyle } from "../buttons";
import { KEY_CONTROLS, keyLabel, withoutKey } from "../clipKeys";
import type { KeyControl } from "../clipKeys";
import type { GyroMode, HapticLevel, Settings, StickPress } from "../settings";
import { PRESS_GROWTH } from "../input";
import type { PressStats } from "../input";

/** Where people get HaptiPad for Mac: the support page, with the download and the setup steps. */
export const MAC_APP_URL = "https://xarvel.github.io/apps/haptipad/support";

/** The share sheet with the page's link: AirDrop or a message to the Mac is the quickest way there. */
function shareMacLink() {
  const content = Platform.OS === "ios" ? { url: MAC_APP_URL } : { message: MAC_APP_URL };
  Share.share(content).catch(() => undefined);
}

type Props = {
  visible: boolean;
  settings: Settings;
  status: Status;
  services: FoundService[];
  accent: string;
  onClose(): void;
  onChange(patch: Partial<Settings>): void;
  onChooseServer(name: string): void;
  onManualHost(host: string | null): void;
  onSubmitPin(pin: string): void;
  onTestHaptics(): void;
  onKeyboard(): void;
  /** The controller the phone draws, for the names of the controls. */
  face: FaceStyle;
  /** Closes the sheet and waits for a press of the clip-on key that will be this control. */
  onLearnKey(id: KeyControl): void;
  /** What the last stick touch measured: how hard it got pressed. */
  pressStats: PressStats | null;
};

export function SettingsSheet(p: Props) {
  const [address, setAddress] = useState(p.settings.manualHost ?? "");
  const [pin, setPin] = useState("");
  const [name, setName] = useState(p.settings.playerName);

  useEffect(() => {
    if (p.visible) {
      setAddress(p.settings.manualHost ?? "");
      setName(p.settings.playerName);
      setPin("");
    }
  }, [p.visible]);  // eslint-disable-line react-hooks/exhaustive-deps

  const connectedTo = p.status.kind === "connected" ? p.status.server : null;
  const target =
    p.status.kind === "connecting" || p.status.kind === "needsPin" || p.status.kind === "pairing" || p.status.kind === "full"
      ? p.status.server
      : null;
  const pinReady = pin.length === PIN_DIGITS;

  return (
    <Modal visible={p.visible} transparent animationType="fade" supportedOrientations={["landscape"]} onRequestClose={p.onClose}>
      <View style={styles.backdrop}>
        <View style={[styles.card, { borderColor: p.accent + "55" }]}>
          <View style={styles.header}>
            <Text style={styles.title}>{t.settings}</Text>
            <View style={styles.headerButtons}>
              <Pressable onPress={p.onKeyboard} style={[styles.keyboardBtn, { borderColor: p.accent }]}>
                <Text style={[styles.link, { color: p.accent }]}>⌨️ {t.keyboard}</Text>
              </Pressable>
              <Pressable onPress={p.onClose} style={[styles.doneBtn, { backgroundColor: p.accent }]}>
                <Text style={styles.doneText}>{t.done}</Text>
              </Pressable>
            </View>
          </View>
          <View style={styles.columns}>
            <ScrollView style={styles.column} contentContainerStyle={styles.columnContent}>
              <Text style={styles.section}>{t.macs}</Text>
              {p.services.length === 0 ? <Text style={styles.muted}>{t.noMacs}</Text> : null}
              {p.services.map((s) => {
                const active = !p.settings.manualHost && (connectedTo === s.name || target === s.name || p.settings.preferredServer === s.name);
                return (
                  <Pressable key={s.name} onPress={() => p.onChooseServer(s.name)} style={[styles.server, active && { borderColor: p.accent }]}>
                    <View style={[styles.dot, { backgroundColor: active ? p.accent : "#3a4155" }]} />
                    <View style={{ flex: 1 }}>
                      <Text style={styles.serverName} numberOfLines={1}>{s.name}</Text>
                      <Text style={styles.muted}>{s.host}:{s.port}</Text>
                    </View>
                  </Pressable>
                );
              })}

              <Text style={styles.section}>{t.macApp}</Text>
              <Text style={styles.hint}>{t.macAppHint}</Text>
              <Text selectable style={styles.url}>{MAC_APP_URL.replace(/^https:\/\//, "")}</Text>
              <View style={styles.macRow}>
                <Pressable onPress={shareMacLink} style={[styles.shareBtn, { borderColor: p.accent }]}>
                  <Text style={[styles.link, { color: p.accent }]}>{t.macAppShare}</Text>
                </Pressable>
                <Pressable onPress={() => Linking.openURL(MAC_APP_URL).catch(() => undefined)} hitSlop={8}>
                  <Text style={[styles.link, { color: p.accent }]}>{t.macAppOpen}</Text>
                </Pressable>
              </View>

              <Text style={styles.section}>{t.address}</Text>
              <View style={styles.inputRow}>
                <TextInput
                  value={address}
                  onChangeText={setAddress}
                  placeholder="192.168.1.20"
                  placeholderTextColor="#596079"
                  autoCapitalize="none"
                  autoCorrect={false}
                  keyboardType="numbers-and-punctuation"
                  style={styles.input}
                  onSubmitEditing={() => p.onManualHost(address)}
                />
                <Pressable onPress={() => p.onManualHost(address)} style={styles.smallBtn}>
                  <Text style={styles.smallBtnText}>OK</Text>
                </Pressable>
              </View>
              <Text style={styles.hint}>{t.addressHint}</Text>
              {p.settings.manualHost ? (
                <Pressable onPress={() => p.onManualHost(null)} style={styles.linkBtn}>
                  <Text style={[styles.link, { color: p.accent }]}>{t.auto}</Text>
                </Pressable>
              ) : null}

              <Text style={styles.section}>{t.pin}</Text>
              <View style={styles.inputRow}>
                <TextInput
                  value={pin}
                  onChangeText={(v) => {
                    const digits = v.replace(/\D/g, "").slice(0, PIN_DIGITS);
                    setPin(digits);
                    if (digits.length === PIN_DIGITS && digits !== pin) p.onSubmitPin(digits); // the sixth digit sends it
                  }}
                  autoFocus={p.status.kind === "needsPin"}
                  placeholder="000000"
                  placeholderTextColor="#596079"
                  keyboardType="number-pad"
                  style={[styles.input, p.status.kind === "needsPin" && { borderColor: "#ff8a1f" }]}
                  onSubmitEditing={() => pinReady && p.onSubmitPin(pin)}
                />
                <Pressable onPress={() => pinReady && p.onSubmitPin(pin)} style={[styles.smallBtn, !pinReady && { opacity: 0.5 }]}>
                  <Text style={styles.smallBtnText}>{t.send}</Text>
                </Pressable>
              </View>
              <Text style={styles.hint}>{p.status.kind === "needsPin" ? t.pinWhy[p.status.why] : t.pinHint}</Text>

              <Text style={styles.section}>{t.player}</Text>
              <TextInput
                value={name}
                onChangeText={setName}
                onEndEditing={() => p.onChange({ playerName: name.trim() })}
                placeholder="iPhone"
                placeholderTextColor="#596079"
                style={styles.input}
              />
            </ScrollView>

            <ScrollView style={styles.column} contentContainerStyle={styles.columnContent}>
              <Text style={styles.section}>{t.buttons}</Text>
              <Segmented<ButtonsPref>
                value={p.settings.buttons}
                accent={p.accent}
                options={[["auto", t.buttonsAuto], ["shapes", t.buttonsShapes], ["letters", t.buttonsLetters]]}
                onChange={(v) => p.onChange({ buttons: v })}
              />
              <Text style={styles.hint}>
                {shapesNotShown(p.settings.buttons, p.status.kind === "connected", p.status.kind === "connected" && p.status.shapes)
                  ? t.shapesNotShown
                  : t.buttonsHint}
              </Text>

              <Text style={styles.section}>{t.sticks}</Text>
              <Segmented<StickPress>
                value={p.settings.stickPress}
                accent={p.accent}
                options={[["off", t.off], ["soft", t.pressSoft], ["medium", t.pressMedium], ["firm", t.pressFirm]]}
                onChange={(v) => p.onChange({ stickPress: v })}
              />
              <Text style={styles.hint}>{pressHint(p.pressStats, p.settings.stickPress)}</Text>

              <Text style={styles.section}>{t.clipKeys}</Text>
              <View style={styles.chips}>
                {KEY_CONTROLS.map((id) => {
                  const on = p.settings.clipKeys?.[id] !== undefined;
                  return (
                    <Pressable
                      key={id}
                      onPress={() => (on ? p.onChange({ clipKeys: withoutKey(p.settings.clipKeys, id) }) : p.onLearnKey(id))}
                      style={[styles.chip, on && { backgroundColor: p.accent, borderColor: p.accent }]}
                    >
                      <Text style={[styles.chipText, on && styles.segmentTextOn]}>{keyLabel(id, p.face)}</Text>
                    </Pressable>
                  );
                })}
              </View>
              <Text style={styles.hint}>{t.clipKeysHint}</Text>

              <Text style={styles.section}>{t.haptics}</Text>
              <Segmented<HapticLevel>
                value={p.settings.haptics}
                accent={p.accent}
                options={[["off", t.off], ["soft", t.soft], ["strong", t.strong]]}
                onChange={(v) => p.onChange({ haptics: v })}
              />
              <Toggle label={t.rumble} value={p.settings.rumble} accent={p.accent} onChange={(v) => p.onChange({ rumble: v })} />
              <Toggle label={t.analog} value={p.settings.analogTriggers} accent={p.accent} onChange={(v) => p.onChange({ analogTriggers: v })} />
              <Pressable onPress={p.onTestHaptics} style={[styles.testBtn, { borderColor: p.accent }]}>
                <Text style={[styles.link, { color: p.accent }]}>{t.test}</Text>
              </Pressable>

              <Text style={styles.section}>{t.gyro}</Text>
              <Segmented<GyroMode>
                value={p.settings.gyro}
                accent={p.accent}
                options={[["off", t.off], ["always", t.gyroAlways], ["l2", t.gyroL2]]}
                onChange={(v) => p.onChange({ gyro: v })}
              />
              <View style={styles.row}>
                <Text style={styles.rowLabel}>{t.sensitivity}</Text>
                <Pressable onPress={() => p.onChange({ gyroSensitivity: Math.max(0.25, round(p.settings.gyroSensitivity - 0.25)) })} style={styles.stepBtn}>
                  <Text style={styles.stepText}>−</Text>
                </Pressable>
                <Text style={styles.stepValue}>{p.settings.gyroSensitivity.toFixed(2)}</Text>
                <Pressable onPress={() => p.onChange({ gyroSensitivity: Math.min(4, round(p.settings.gyroSensitivity + 0.25)) })} style={styles.stepBtn}>
                  <Text style={styles.stepText}>+</Text>
                </Pressable>
              </View>
              <Toggle label={t.invert} value={p.settings.gyroInvertY} accent={p.accent} onChange={(v) => p.onChange({ gyroInvertY: v })} />
              <Text style={[styles.hint, { marginTop: 14 }]}>{t.hint}</Text>
            </ScrollView>
          </View>
        </View>
      </View>
    </Modal>
  );
}

function pressHint(stats: PressStats | null, level: StickPress): string {
  if (!stats) return t.stickPressHint;
  if (!stats.sizes) return t.stickPressNoSize;
  const need = Math.round(PRESS_GROWTH[level === "off" ? "medium" : level] * 100);
  return t.stickPressLast(Math.round((stats.peak - 1) * 100), need, level === "off" ? 0 : stats.presses);
}

function round(v: number) {
  return Math.round(v * 100) / 100;
}

function Segmented<T extends string>({ value, options, onChange, accent }: {
  value: T; options: Array<[T, string]>; onChange(v: T): void; accent: string;
}) {
  return (
    <View style={styles.segmented}>
      {options.map(([v, label]) => {
        const on = v === value;
        return (
          <Pressable key={v} onPress={() => onChange(v)} style={[styles.segment, on && { backgroundColor: accent }]}>
            <Text style={[styles.segmentText, on && styles.segmentTextOn]}>{label}</Text>
          </Pressable>
        );
      })}
    </View>
  );
}

function Toggle({ label, value, onChange, accent }: { label: string; value: boolean; onChange(v: boolean): void; accent: string }) {
  return (
    <Pressable onPress={() => onChange(!value)} style={styles.row}>
      <Text style={styles.rowLabel}>{label}</Text>
      <View style={[styles.switch, value && { backgroundColor: accent }]}>
        <View style={[styles.knob, value && styles.knobOn]} />
      </View>
    </Pressable>
  );
}

const styles = StyleSheet.create({
  backdrop: {
    flex: 1,
    backgroundColor: "rgba(4,5,8,0.72)",
    alignItems: "center",
    justifyContent: "center",
  },
  card: {
    width: "86%",
    height: "88%",
    backgroundColor: "#121520",
    borderRadius: 26,
    borderWidth: 1,
    paddingHorizontal: 22,
    paddingTop: 16,
  },
  header: { flexDirection: "row", alignItems: "center", justifyContent: "space-between", marginBottom: 6 },
  title: { color: "#eef1f8", fontSize: 20, fontWeight: "700" },
  headerButtons: { flexDirection: "row", alignItems: "center", gap: 10 },
  keyboardBtn: { paddingHorizontal: 16, paddingVertical: 7, borderRadius: 18, borderWidth: 1 },
  doneBtn: { paddingHorizontal: 18, paddingVertical: 8, borderRadius: 18 },
  doneText: { color: "#fff", fontWeight: "700", fontSize: 15 },
  columns: { flex: 1, flexDirection: "row", gap: 22 },
  column: { flex: 1 },
  columnContent: { paddingBottom: 24 },
  section: {
    color: "#8a93ad",
    fontSize: 12,
    fontWeight: "700",
    letterSpacing: 1.2,
    textTransform: "uppercase",
    marginTop: 14,
    marginBottom: 8,
  },
  muted: { color: "#6c7590", fontSize: 13 },
  hint: { color: "#5f6884", fontSize: 12, marginTop: 6, lineHeight: 16 },
  server: {
    flexDirection: "row",
    alignItems: "center",
    gap: 12,
    padding: 12,
    borderRadius: 14,
    borderWidth: 1,
    borderColor: "#262c3d",
    backgroundColor: "#171b28",
    marginBottom: 8,
  },
  dot: { width: 10, height: 10, borderRadius: 5 },
  serverName: { color: "#e8ecf5", fontSize: 15, fontWeight: "600" },
  inputRow: { flexDirection: "row", gap: 8 },
  input: {
    flex: 1,
    color: "#eef1f8",
    fontSize: 16,
    backgroundColor: "#0c0e15",
    borderRadius: 12,
    borderWidth: 1,
    borderColor: "#262c3d",
    paddingHorizontal: 14,
    paddingVertical: 10,
  },
  smallBtn: { backgroundColor: "#262c3d", borderRadius: 12, paddingHorizontal: 16, justifyContent: "center" },
  smallBtnText: { color: "#e8ecf5", fontWeight: "700" },
  linkBtn: { marginTop: 8 },
  url: { color: "#8a93ad", fontSize: 13, marginTop: 6 },
  macRow: { flexDirection: "row", alignItems: "center", gap: 18, marginTop: 10 },
  shareBtn: { borderWidth: 1, borderRadius: 14, paddingVertical: 9, paddingHorizontal: 14 },
  link: { fontWeight: "700", fontSize: 14 },
  testBtn: { marginTop: 12, borderWidth: 1, borderRadius: 14, paddingVertical: 10, alignItems: "center" },
  segmented: { flexDirection: "row", backgroundColor: "#0c0e15", borderRadius: 14, padding: 3, borderWidth: 1, borderColor: "#262c3d" },
  segment: { flex: 1, paddingVertical: 9, borderRadius: 11, alignItems: "center" },
  segmentText: { color: "#8a93ad", fontWeight: "600", fontSize: 14 },
  segmentTextOn: { color: "#fff" },
  chips: { flexDirection: "row", flexWrap: "wrap", gap: 6 },
  chip: {
    minWidth: 44,
    paddingVertical: 8,
    paddingHorizontal: 10,
    borderRadius: 11,
    borderWidth: 1,
    borderColor: "#262c3d",
    backgroundColor: "#0c0e15",
    alignItems: "center",
  },
  chipText: { color: "#8a93ad", fontWeight: "600", fontSize: 14 },
  row: { flexDirection: "row", alignItems: "center", marginTop: 12, gap: 10 },
  rowLabel: { flex: 1, color: "#d5dae6", fontSize: 15 },
  switch: { width: 48, height: 28, borderRadius: 14, backgroundColor: "#2a3042", padding: 3 },
  knob: { width: 22, height: 22, borderRadius: 11, backgroundColor: "#cfd5e3" },
  knobOn: { marginLeft: 20, backgroundColor: "#fff" },
  stepBtn: { width: 38, height: 34, borderRadius: 10, backgroundColor: "#262c3d", alignItems: "center", justifyContent: "center" },
  stepText: { color: "#fff", fontSize: 20, fontWeight: "700", marginTop: -2 },
  stepValue: { color: "#e8ecf5", fontSize: 15, width: 44, textAlign: "center", fontVariant: ["tabular-nums"] },
});
