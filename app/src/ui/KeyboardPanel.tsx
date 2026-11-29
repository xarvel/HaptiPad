// Keyboard mode: whatever is typed here is typed on the Mac right away, character by character,
// for logins, search fields and chat. A row of keys the phone keyboard lacks sits on top;
// ⇧ ⌃ ⌥ ⌘ apply to the next key or character (⌘ then q is ⌘Q).
import React, { useEffect, useRef, useState } from "react";
import { Modal, Pressable, StyleSheet, Text, TextInput, View } from "react-native";
import type { TextInputKeyPressEvent } from "react-native";
import { useSafeAreaInsets } from "react-native-safe-area-context";
import type { Status } from "../bridgeClient";
import { t } from "../i18n";
import { textDiff } from "../keyboard";
import { Key, Mod } from "../protocol";

type Props = {
  visible: boolean;
  status: Status;
  accent: string;
  onClose(): void;
  onText(text: string, mods: number): void;
  onKey(key: number, mods: number): void;
  onTap(): void;
};

const MODIFIERS: Array<[number, string]> = [[Mod.shift, "⇧"], [Mod.control, "⌃"], [Mod.option, "⌥"], [Mod.command, "⌘"]];
const LEFT_KEYS: Array<[number, string]> = [[Key.escape, "esc"], [Key.tab, "tab"]];
const RIGHT_KEYS: Array<[number, string]> = [
  [Key.left, "←"], [Key.up, "↑"], [Key.down, "↓"], [Key.right, "→"], [Key.backspace, "⌫"], [Key.enter, "⏎"],
];
const SHORTCUT = Mod.control | Mod.option | Mod.command;

export function KeyboardPanel(p: Props) {
  const insets = useSafeAreaInsets();
  const [value, setValue] = useState("");
  const valueRef = useRef("");
  const [mods, setMods] = useState(0);
  const modsRef = useRef(0);
  const input = useRef<React.ComponentRef<typeof TextInput>>(null);

  const setModifiers = (m: number) => {
    modsRef.current = m;
    setMods(m);
  };
  const setField = (v: string) => {
    valueRef.current = v;
    setValue(v);
  };

  useEffect(() => {
    if (!p.visible) return;
    setField("");
    setModifiers(0);
    const timer = setTimeout(() => input.current?.focus(), 300);
    return () => clearTimeout(timer);
  }, [p.visible]);

  const onChangeText = (next: string) => {
    const { removed, added } = textDiff(valueRef.current, next);
    const m = modsRef.current;
    for (let i = 0; i < removed; i++) p.onKey(Key.backspace, 0);
    if (added && (m & SHORTCUT) !== 0) {
      // a shortcut: the character goes with the modifiers and does not stay in the field
      p.onText(added, m);
      setModifiers(0);
      setField("");
      return;
    }
    if (added) p.onText(added, 0);
    if (added && m !== 0) setModifiers(0); // ⇧ alone: the phone keyboard already made the capital
    setField(next);
  };

  // Backspace in an empty field changes nothing, so onChangeText never sees it
  const onKeyPress = (e: TextInputKeyPressEvent) => {
    if (e.nativeEvent.key === "Backspace" && valueRef.current === "") {
      p.onKey(Key.backspace, modsRef.current);
      setModifiers(0);
    }
  };

  // Special keys move the Mac's cursor, so the field stops matching what is there: start over
  const press = (key: number) => {
    p.onTap();
    p.onKey(key, modsRef.current);
    setModifiers(0);
    setField("");
  };

  const toggle = (m: number) => {
    p.onTap();
    setModifiers(modsRef.current ^ m);
  };

  const s = p.status;
  const connected = s.kind === "connected";
  const title = connected ? t.keyboardTo(s.server) : t.keyboardOffline;
  const warning = !connected ? null : !s.keyboard ? t.keyboardNotAllowed : null;

  return (
    <Modal visible={p.visible} animationType="fade" supportedOrientations={["landscape"]} onRequestClose={p.onClose}>
      <View style={[styles.screen, { paddingLeft: Math.max(16, insets.left), paddingRight: Math.max(16, insets.right) }]}>
        <View style={styles.header}>
          <View style={[styles.dot, { backgroundColor: connected ? p.accent : "#ff8a1f" }]} />
          <Text style={styles.title} numberOfLines={1}>{title}</Text>
          <Pressable onPress={p.onClose} style={[styles.back, { backgroundColor: p.accent }]} hitSlop={8}>
            <Text style={styles.backText}>🎮 {t.gamepad}</Text>
          </Pressable>
        </View>

        <View style={styles.keys}>
          {LEFT_KEYS.map(([k, label]) => (
            <KeyButton key={k} label={label} onPress={() => press(k)} />
          ))}
          {MODIFIERS.map(([m, label]) => (
            <KeyButton key={label} label={label} on={(mods & m) !== 0} accent={p.accent} onPress={() => toggle(m)} />
          ))}
          <View style={styles.gap} />
          {RIGHT_KEYS.map(([k, label]) => (
            <KeyButton key={k} label={label} onPress={() => press(k)} wide={k === Key.enter} />
          ))}
        </View>

        <TextInput
          ref={input}
          value={value}
          onChangeText={onChangeText}
          onKeyPress={onKeyPress}
          onSubmitEditing={() => press(Key.enter)}
          submitBehavior="submit"
          placeholder={t.keyboardPlaceholder}
          placeholderTextColor="#596079"
          autoCapitalize="none"
          autoCorrect={false}
          spellCheck={false}
          autoComplete="off"
          textContentType="none"
          importantForAutofill="no"
          disableFullscreenUI
          keyboardAppearance="dark"
          returnKeyType="default"
          style={[styles.input, { borderColor: mods !== 0 ? p.accent : "#262c3d" }]}
        />
        <Text style={[styles.hint, warning ? styles.warning : null]} numberOfLines={1}>
          {warning ?? t.keyboardHint}
        </Text>
      </View>
    </Modal>
  );
}

function KeyButton({ label, onPress, on, accent, wide }: {
  label: string; onPress(): void; on?: boolean; accent?: string; wide?: boolean;
}) {
  return (
    <Pressable
      onPress={onPress}
      style={({ pressed }) => [
        styles.key,
        wide && styles.keyWide,
        on && accent ? { backgroundColor: accent, borderColor: accent } : null,
        pressed && styles.keyPressed,
      ]}
    >
      <Text style={[styles.keyText, on && styles.keyTextOn]}>{label}</Text>
    </Pressable>
  );
}

const styles = StyleSheet.create({
  screen: { flex: 1, backgroundColor: "#07080c", paddingTop: 10 },
  header: { flexDirection: "row", alignItems: "center", gap: 10, height: 38 },
  dot: { width: 9, height: 9, borderRadius: 5 },
  title: { flex: 1, color: "#eef1f8", fontSize: 16, fontWeight: "700" },
  back: { paddingHorizontal: 14, paddingVertical: 7, borderRadius: 16 },
  backText: { color: "#fff", fontWeight: "700", fontSize: 14 },
  keys: { flexDirection: "row", alignItems: "center", gap: 6, marginTop: 8 },
  gap: { flex: 1 },
  key: {
    minWidth: 42,
    height: 38,
    paddingHorizontal: 8,
    borderRadius: 10,
    borderWidth: 1,
    borderColor: "#262c3d",
    backgroundColor: "#171b28",
    alignItems: "center",
    justifyContent: "center",
  },
  keyWide: { minWidth: 58 },
  keyPressed: { backgroundColor: "#262c3d" },
  keyText: { color: "#d5dae6", fontSize: 16, fontWeight: "600" },
  keyTextOn: { color: "#fff" },
  input: {
    marginTop: 8,
    color: "#eef1f8",
    fontSize: 17,
    backgroundColor: "#0c0e15",
    borderRadius: 12,
    borderWidth: 1,
    paddingHorizontal: 14,
    paddingVertical: 9,
  },
  hint: { color: "#5f6884", fontSize: 12, marginTop: 6 },
  warning: { color: "#ff8a1f" },
});
