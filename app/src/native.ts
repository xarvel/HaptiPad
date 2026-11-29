// Adapters from the native module to the platform-free pieces (BridgeClient, InputEngine haptics).
import { HaptipadNative } from "../modules/haptipad-native";
import type { Discovery, FoundService, Transport } from "./bridgeClient";
import type { Haptic } from "./input";
import { SERVICE_TYPE } from "./protocol";

export const nativeAvailable = HaptipadNative !== null;

/** n bytes from the system random generator. Throws when there is none: no fallback. */
export function systemRandom(n: number): Uint8Array {
  if (!HaptipadNative) throw new Error("no native module");
  const out = HaptipadNative.randomBytes(n);
  const bytes = out instanceof Uint8Array ? out : Uint8Array.from(out as ArrayLike<number>);
  if (bytes.length !== n) throw new Error("short random read");
  return bytes;
}

/** A start-up check that the generator answers and does not repeat itself. */
export function randomWorks(): boolean {
  try {
    const a = systemRandom(32);
    const b = systemRandom(32);
    return a.some((x) => x !== 0) && a.some((x, i) => x !== b[i]);
  } catch {
    return false;
  }
}

export class NativeTransport implements Transport {
  open() {
    HaptipadNative?.udpOpen();
  }
  async setTarget(host: string, port: number) {
    return (await HaptipadNative?.udpSetTarget(host, port)) ?? false;
  }
  send(data: Uint8Array) {
    return HaptipadNative?.udpSend(data) ?? false;
  }
  close() {
    HaptipadNative?.udpClose();
  }
  onMessage(listener: (bytes: ArrayLike<number>) => void) {
    const sub = HaptipadNative?.addListener("onMessage", (e) => listener(e.bytes));
    return () => sub?.remove();
  }
}

export class NativeDiscovery implements Discovery {
  start() {
    HaptipadNative?.startDiscovery(SERVICE_TYPE);
  }
  stop() {
    HaptipadNative?.stopDiscovery();
  }
  onServices(listener: (services: FoundService[]) => void) {
    const sub = HaptipadNative?.addListener("onServices", (e) => listener(e.services));
    return () => sub?.remove();
  }
}

/** Plays the engine's haptics; ticks are rate-limited so a fast swipe does not turn into a buzz. */
export class HapticPlayer {
  scale = 1;
  rumbleOn = true;
  private lastTick = 0;

  play(list: Haptic[]) {
    if (!HaptipadNative || this.scale <= 0) return;
    const now = Date.now();
    for (const h of list) {
      if (h.kind === "trigger") {
        HaptipadNative.hapticTrigger(h.level, this.scale);
      } else if (h.kind === "tick" || h.kind === "edge") {
        if (now - this.lastTick < 28) continue;
        this.lastTick = now;
        HaptipadNative.hapticPlay(h.kind, this.scale);
      } else {
        HaptipadNative.hapticPlay(h.kind, this.scale);
      }
    }
  }

  event(kind: "success" | "warning" | "error") {
    if (this.scale > 0) HaptipadNative?.hapticPlay(kind, this.scale);
  }

  rumble(left: number, right: number) {
    if (!this.rumbleOn) return;
    HaptipadNative?.hapticRumble(left, right);
  }

  stop() {
    HaptipadNative?.hapticStop();
  }
}
