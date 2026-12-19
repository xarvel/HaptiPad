// Persisted preferences (AsyncStorage). Read once at start, written on every change. The client
// id and the pairing keys are not here: they live in SecureStore (pairings.ts).
import AsyncStorage from "@react-native-async-storage/async-storage";
import type { ButtonsPref } from "./buttons";
import type { StickPress } from "./input";
import type { ClipKeys } from "./clipKeys";

export type { ButtonsPref } from "./buttons";
export type { StickPress } from "./input";
export type HapticLevel = "off" | "soft" | "strong";
export type GyroMode = "off" | "always" | "l2";

export type Settings = {
  /** Only in settings saved by HaptiPad 0.x; pairings.ts moves it to SecureStore. */
  clientId?: string;
  playerName: string;
  haptics: HapticLevel;
  rumble: boolean;
  analogTriggers: boolean;
  gyro: GyroMode;
  gyroSensitivity: number;
  gyroInvertY: boolean;
  manualHost: string | null;
  preferredServer: string | null;
  buttons: ButtonsPref;
  /** How much harder a thumb presses a stick to click it (L3/R3). */
  stickPress: StickPress;
  /** Clip-on triggers and buttons: where each learned key touches the screen. */
  clipKeys: ClipKeys;
};

const KEY = "haptipad.settings.v1";

export function defaults(): Settings {
  return {
    playerName: "",
    haptics: "strong",
    rumble: true,
    analogTriggers: false,
    gyro: "off",
    gyroSensitivity: 1,
    gyroInvertY: false,
    manualHost: null,
    preferredServer: null,
    buttons: "auto",
    stickPress: "medium",
    clipKeys: {},
  };
}

export async function loadSettings(): Promise<Settings> {
  const base = defaults();
  try {
    const raw = await AsyncStorage.getItem(KEY);
    if (raw) {
      return { ...base, ...(JSON.parse(raw) as Partial<Settings>) };
    }
  } catch {
    // a damaged entry falls back to defaults
  }
  await saveSettings(base);
  return base;
}

export async function saveSettings(s: Settings): Promise<void> {
  try {
    await AsyncStorage.setItem(KEY, JSON.stringify(s));
  } catch {
    // nothing to do: the next change tries again
  }
}

export function hapticScale(level: HapticLevel): number {
  return level === "off" ? 0 : level === "soft" ? 0.55 : 1;
}
