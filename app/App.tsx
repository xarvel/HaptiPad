import { useKeepAwake } from "expo-keep-awake";
import * as NavigationBar from "expo-navigation-bar";
import * as ScreenOrientation from "expo-screen-orientation";
import { StatusBar } from "expo-status-bar";
import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { AppState, Platform, StyleSheet, View, useWindowDimensions } from "react-native";
import type { GestureResponderEvent } from "react-native";
import { Easing, useSharedValue, withRepeat, withTiming } from "react-native-reanimated";
import { SafeAreaProvider, useSafeAreaInsets } from "react-native-safe-area-context";
import { HaptipadNative, HaptipadTouchSurface } from "./modules/haptipad-native";
import type { NativeTouches } from "./modules/haptipad-native";
import { BridgeClient } from "./src/bridgeClient";
import type { FoundService, Status } from "./src/bridgeClient";
import { GyroAim } from "./src/gyro";
import { t } from "./src/i18n";
import { InputEngine, axis } from "./src/input";
import type { Frame } from "./src/input";
import { computeLayout, inRect } from "./src/layout";
import { keySpots, withKey } from "./src/clipKeys";
import type { KeyControl } from "./src/clipKeys";
import type { Random } from "./src/crypto";
import { HapticPlayer, NativeDiscovery, NativeTransport, nativeAvailable, randomWorks, systemRandom } from "./src/native";
import { SecurePairings, loadClientId } from "./src/pairings";
import type { ClientId, PadState } from "./src/protocol";
import { hapticScale, loadSettings, saveSettings } from "./src/settings";
import type { Settings } from "./src/settings";
import { Controller } from "./src/ui/Controller";
import type { VisState } from "./src/ui/Controller";
import { KeyboardPanel } from "./src/ui/KeyboardPanel";
import { lookFor, toVis } from "./src/ui/visual";
import { buttonsByte, faceStyle } from "./src/buttons";
import { SettingsSheet } from "./src/ui/SettingsSheet";
import { ClipKeyOverlay, learnCard } from "./src/ui/ClipKeyOverlay";

export default function App() {
  return (
    <SafeAreaProvider>
      <StatusBar hidden />
      <Root />
    </SafeAreaProvider>
  );
}

/** Who this phone is to the Mac; null without the native module or a working random generator. */
type Identity = { clientId: ClientId; pairings: SecurePairings; random: Random } | null;

async function loadIdentity(s: Settings): Promise<Identity> {
  if (!nativeAvailable || !randomWorks()) return null;
  const pairings = new SecurePairings();
  await pairings.load();
  const clientId = await loadClientId(systemRandom);
  return { clientId, pairings, random: systemRandom };
}

function Root() {
  const [state, setState] = useState<{ settings: Settings; identity: Identity } | null>(null);
  useEffect(() => {
    void (async () => {
      const settings = await loadSettings();
      const identity = await loadIdentity(settings);
      if (settings.clientId !== undefined) {
        delete settings.clientId; // HaptiPad 0.x kept a non-secret id here; 1.0 pairs anew
        void saveSettings(settings);
      }
      setState({ settings, identity });
    })();
    void ScreenOrientation.lockAsync(ScreenOrientation.OrientationLock.LANDSCAPE).catch(() => undefined);
  }, []);
  if (!state) return <View style={styles.fill} />;
  return <Pad initial={state.settings} identity={state.identity} />;
}

const defaultName = () => (Platform.OS === "ios" ? "iPhone" : "Android");

function statusLine(status: Status, identity: Identity): { title: string; detail?: string; dim: boolean } {
  if (!nativeAvailable) return { title: t.noModule, dim: false };
  if (!identity) return { title: t.noRandom, dim: false };
  switch (status.kind) {
    case "idle":
      return { title: t.idle, dim: true };
    case "searching":
      return { title: t.searching, detail: t.searchingHint, dim: false };
    case "connecting":
      return { title: t.connecting(status.server), dim: false };
    case "connected":
      return {
        title: t.connected(status.server, status.player, status.rttMs),
        detail: status.games === 0 ? t.noGame : undefined,
        dim: status.games > 0,
      };
    case "needsPin":
      return { title: t.pinLine[status.why], dim: false };
    case "pairing":
      return { title: t.pairing, dim: false };
    case "full":
      return { title: t.full(status.server), dim: false };
  }
}

function Pad({ initial, identity }: { initial: Settings; identity: Identity }) {
  useKeepAwake();
  const { width, height } = useWindowDimensions();
  const insets = useSafeAreaInsets();
  const layout = useMemo(
    () => computeLayout(width, height, insets),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [width, height, insets.top, insets.right, insets.bottom, insets.left],
  );

  const [settings, setSettings] = useState(initial);
  const settingsRef = useRef(settings);
  settingsRef.current = settings;
  const [status, setStatus] = useState<Status>({ kind: "idle" });
  const statusRef = useRef(status);
  const [services, setServices] = useState<FoundService[]>([]);
  const [menu, setMenu] = useState(false);
  const [keyboard, setKeyboard] = useState(false);
  // a clip-on key being learned: the next touch on the controller is where that key lands
  const [learning, setLearning] = useState<KeyControl | null>(null);
  const learningRef = useRef<KeyControl | null>(null);
  const spots = useMemo(() => keySpots(settings.clipKeys, width, height, layout.u), [settings.clipKeys, width, height, layout.u]);

  const engineRef = useRef<InputEngine | null>(null);
  if (!engineRef.current) engineRef.current = new InputEngine(layout, { analogTriggers: initial.analogTriggers, stickPress: initial.stickPress });
  const engine = engineRef.current;

  const hapticsRef = useRef<HapticPlayer | null>(null);
  if (!hapticsRef.current) hapticsRef.current = new HapticPlayer();
  const haptics = hapticsRef.current;
  haptics.scale = hapticScale(settings.haptics);
  haptics.rumbleOn = settings.rumble;

  const gyroRef = useRef<GyroAim | null>(null);
  if (!gyroRef.current) gyroRef.current = new GyroAim();
  const gyro = gyroRef.current;

  const clientRef = useRef<BridgeClient | null>(null);
  if (!clientRef.current) {
    clientRef.current = new BridgeClient({
      // without an identity the client is never started (statusLine says why)
      clientId: identity?.clientId ?? new Uint8Array(8),
      pairings: identity?.pairings ?? new SecurePairings(),
      random: identity?.random ?? (() => {
        throw new Error("no secure random generator");
      }),
      playerName: initial.playerName || defaultName(),
      buttons: buttonsByte(initial.buttons ?? "auto"),
      transport: new NativeTransport(),
      discovery: new NativeDiscovery(),
      manualHost: initial.manualHost,
      preferredServer: initial.preferredServer,
    });
  }
  const client = clientRef.current;

  const vis = useSharedValue<VisState>(toVis(engine.frame, layout, lookFor(status, 0)));
  const pulse = useSharedValue(0);
  const rumbleRef = useRef(0);
  const reconnecting = useRef(false);
  const layoutRef = useRef(layout);
  layoutRef.current = layout;

  const paint = useCallback(() => {
    vis.value = toVis(engine.frame, layoutRef.current, lookFor(statusRef.current, rumbleRef.current));
  }, [engine, vis]);

  const sendPad = useCallback(() => {
    const f = engine.frame;
    const s = settingsRef.current;
    const pad: PadState = { ...f.pad };
    const gyroOn = s.gyro === "always" || (s.gyro === "l2" && f.pad.lt > 30);
    if (gyroOn && (gyro.x !== 0 || gyro.y !== 0)) {
      pad.rx = axis(pad.rx / 32767 + gyro.x);
      pad.ry = axis(pad.ry / 32767 + gyro.y);
    }
    client.update(pad);
  }, [client, engine, gyro]);

  useEffect(() => {
    pulse.value = withRepeat(withTiming(1, { duration: 1100, easing: Easing.inOut(Easing.quad) }), -1, true);
  }, [pulse]);

  useEffect(() => {
    engine.setLayout(layout);
    paint();
  }, [engine, layout, paint]);

  useEffect(() => {
    engine.setOptions({ analogTriggers: settings.analogTriggers, stickPress: settings.stickPress, keys: spots });
  }, [engine, settings.analogTriggers, settings.stickPress, spots]);

  // gyro on/off
  useEffect(() => {
    gyro.sensitivity = settings.gyroSensitivity;
    gyro.invertY = settings.gyroInvertY;
    gyro.onChange = sendPad;
    if (settings.gyro === "off") gyro.stop();
    else gyro.start();
    return () => gyro.stop();
  }, [gyro, sendPad, settings.gyro, settings.gyroSensitivity, settings.gyroInvertY]);

  // the bridge client: events, lifecycle
  useEffect(() => {
    const offs = [
      client.onStatus((s) => {
        const prev = statusRef.current;
        statusRef.current = s;
        setStatus(s);
        // a short Wi-Fi hiccup stays quiet; only a first connection or a real loss is felt
        if (s.kind === "connected" && prev.kind !== "connected" && !reconnecting.current) haptics.event("success");
        if (s.kind === "needsPin" && prev.kind !== "needsPin") haptics.event("warning");
        if (prev.kind === "connected" && s.kind === "connecting") reconnecting.current = true;
        if (s.kind === "connected") reconnecting.current = false;
        if (reconnecting.current && (s.kind === "searching" || s.kind === "idle")) {
          reconnecting.current = false;
          if (s.kind === "searching") haptics.event("error");
        }
        if (s.kind !== "connected") rumbleRef.current = 0;
        paint();
      }),
      client.onServices(setServices),
      client.onNeedsPin(() => {
        learningRef.current = null;
        setLearning(null);
        engine.cancelAll(); // nothing stays pressed in the game while the sheet is up
        sendPad();
        setKeyboard(false);
        setMenu(true);
      }),
      client.onRumble((left, right) => {
        haptics.rumble(left, right);
        rumbleRef.current = Math.max(left, right) / 65535;
        paint();
      }),
      client.onRemember((manualHost, preferredServer) => {
        const next = { ...settingsRef.current, manualHost, preferredServer };
        settingsRef.current = next;
        setSettings(next);
        void saveSettings(next);
      }),
    ];
    const hideNav = () => {
      if (Platform.OS === "android") void NavigationBar.setVisibilityAsync("hidden").catch(() => undefined);
    };
    const resume = () => {
      hideNav();
      if (identity) client.start();
    };
    const pause = () => {
      learningRef.current = null;
      setLearning(null);
      engine.cancelAll();
      sendPad();
      haptics.stop();
      client.stop();
      paint();
    };
    if (AppState.currentState === "active") resume();
    const sub = AppState.addEventListener("change", (state) => (state === "active" ? resume() : pause()));
    return () => {
      sub.remove();
      pause();
      for (const off of offs) off();
    };
  }, [client, engine, haptics, identity, paint, sendPad]);

  const change = useCallback(
    (patch: Partial<Settings>) => {
      const next = { ...settingsRef.current, ...patch };
      settingsRef.current = next;
      setSettings(next);
      void saveSettings(next);
      if (patch.playerName !== undefined) client.setPlayerName(patch.playerName || defaultName());
      if (patch.buttons !== undefined) client.setButtons(buttonsByte(patch.buttons));
    },
    [client],
  );

  const learn = useCallback((id: KeyControl | null) => {
    learningRef.current = id;
    setLearning(id);
  }, []);

  const apply = useCallback(
    (phase: NativeTouches["phase"], touches: Iterable<{ id: number; x: number; y: number; size: number }>) => {
      const now = Date.now();
      const learningKey = learningRef.current;
      if (learningKey) {
        // nothing reaches the game while a key is learned: the first touch outside the card is the key
        if (phase !== "start") return;
        const L = layoutRef.current;
        for (const touch of touches) {
          if (inRect(learnCard(L), touch.x, touch.y, 12)) continue;
          change({ clipKeys: withKey(settingsRef.current.clipKeys, learningKey, touch.x, touch.y, L.width, L.height) });
          learn(null);
          haptics.event("success");
          setMenu(true);
          break;
        }
        return;
      }
      let frame: Frame | null = null;
      for (const touch of touches) {
        frame =
          phase === "start"
            ? engine.touchStart(touch.id, touch.x, touch.y, now, touch.size)
            : phase === "move"
              ? engine.touchMove(touch.id, touch.x, touch.y, now, touch.size)
              : phase === "end"
                ? engine.touchEnd(touch.id, now)
                : engine.touchCancel(touch.id, now);
        haptics.play(frame.haptics);
        if (frame.openMenu) {
          engine.cancelAll();
          setMenu(true);
        }
      }
      if (frame) {
        sendPad();
        paint();
      }
    },
    [change, engine, haptics, learn, paint, sendPad],
  );

  // the native touch surface: touches with their size, so a harder press can click a stick
  const onNativeTouches = useCallback(
    (e: { nativeEvent: NativeTouches }) => apply(e.nativeEvent.phase, e.nativeEvent.touches),
    [apply],
  );

  // React Native's touch events: only without the native surface (no touch sizes there)
  const handle = useCallback(
    (phase: NativeTouches["phase"]) => (e: GestureResponderEvent) =>
      apply(
        phase,
        Array.from(e.nativeEvent.changedTouches, (touch) => ({ id: Number(touch.identifier), x: touch.pageX, y: touch.pageY, size: 0 })),
      ),
    [apply],
  );

  const testHaptics = useCallback(() => {
    if (!HaptipadNative) return;
    const scale = hapticScale(settingsRef.current.haptics) || 1;
    const steps: Array<[number, () => void]> = [
      [0, () => HaptipadNative?.hapticPlay("press", scale)],
      [180, () => HaptipadNative?.hapticPlay("release", scale)],
      [380, () => HaptipadNative?.hapticPlay("tick", scale)],
      [460, () => HaptipadNative?.hapticPlay("tick", scale)],
      [540, () => HaptipadNative?.hapticPlay("tick", scale)],
      [760, () => HaptipadNative?.hapticTrigger(0.25, scale)],
      [860, () => HaptipadNative?.hapticTrigger(0.5, scale)],
      [960, () => HaptipadNative?.hapticTrigger(0.75, scale)],
      [1060, () => HaptipadNative?.hapticTrigger(1, scale)],
      [1400, () => HaptipadNative?.hapticRumble(60000, 0)],
      [1900, () => HaptipadNative?.hapticRumble(0, 50000)],
      [2400, () => HaptipadNative?.hapticRumble(0, 0)],
      [2600, () => HaptipadNative?.hapticPlay("heavy", scale)],
    ];
    for (const [delay, fn] of steps) setTimeout(fn, delay);
  }, []);

  const accent = lookFor(status, 0).color;
  const face = faceStyle(settings.buttons, status.kind === "connected", status.kind === "connected" && status.shapes);

  const learnKey = useCallback(
    (id: KeyControl) => {
      setMenu(false);
      engine.cancelAll(); // nothing stays pressed in the game while the key is learned
      sendPad();
      paint();
      learn(id);
    },
    [engine, learn, paint, sendPad],
  );

  const openKeyboard = useCallback(() => {
    setMenu(false);
    engine.cancelAll(); // nothing stays pressed in the game while typing
    sendPad();
    paint();
    setKeyboard(true);
  }, [engine, paint, sendPad]);

  return (
    <View
      style={styles.fill}
      {...(HaptipadTouchSurface
        ? {}
        : { onTouchStart: handle("start"), onTouchMove: handle("move"), onTouchEnd: handle("end"), onTouchCancel: handle("cancel") })}
    >
      {HaptipadTouchSurface ? <HaptipadTouchSurface style={StyleSheet.absoluteFill} onTouches={onNativeTouches} /> : null}
      <Controller
        layout={layout}
        vis={vis}
        pulse={pulse}
        status={statusLine(status, identity)}
        face={face}
      />
      <ClipKeyOverlay
        layout={layout}
        spots={spots}
        face={face}
        accent={accent}
        learning={learning}
        onCancel={() => {
          learn(null);
          setMenu(true);
        }}
      />
      <SettingsSheet
        visible={menu}
        settings={settings}
        status={status}
        services={services}
        accent={accent}
        onClose={() => setMenu(false)}
        onChange={change}
        onChooseServer={(name) => client.chooseServer(name)}
        onManualHost={(host) => client.setManualHost(host)}
        onSubmitPin={(pin) => {
          client.submitPin(pin);
          setMenu(false);
        }}
        onTestHaptics={testHaptics}
        onKeyboard={openKeyboard}
        face={face}
        onLearnKey={learnKey}
        pressStats={menu ? engine.pressStats : null}
      />
      <KeyboardPanel
        visible={keyboard}
        status={status}
        accent={accent}
        onClose={() => setKeyboard(false)}
        onText={(text, mods) => client.typeText(text, mods)}
        onKey={(key, mods) => client.pressKey(key, mods)}
        onTap={() => haptics.play([{ kind: "tick" }])}
      />
    </View>
  );
}

const styles = StyleSheet.create({
  fill: { flex: 1, backgroundColor: "#07080c" },
});
