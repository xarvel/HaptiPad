// Native side of HaptiPad: one UDP socket to the bridge, Bonjour/NSD discovery of the bridge,
// and the haptics engine (Core Haptics on iOS, VibrationEffect primitives on Android).
// The protocol itself lives in TypeScript (src/protocol.ts); this module only moves bytes and buzzes.
import type { ComponentType } from "react";
import type { ViewProps } from "react-native";
import { requireNativeView, requireOptionalNativeModule } from "expo";

export type HapticKind =
  | "press"      // a button goes down
  | "release"    // a button comes up
  | "tick"       // a detent: D-pad direction, stick crossing a notch, touchpad texture
  | "edge"       // a stick reaches its rim
  | "heavy"      // trigger fully pulled, PS button
  | "success"    // connected to the Mac
  | "warning"    // PIN needed, slot full
  | "error";     // connection lost

export type FoundService = { name: string; host: string; port: number };

export type HapticsInfo = {
  /** Haptics hardware present and usable. */
  supported: boolean;
  /** Android: amplitude control (always true on iOS with Core Haptics). */
  amplitude: boolean;
  /** Android: VibrationEffect composition primitives; iOS: transient events. */
  primitives: boolean;
};

type NativeHaptipad = {
  /** Opens the UDP socket (idempotent); returns the local port. */
  udpOpen(): number;
  /** Sets where udpSend goes. Resolves names off the JS thread. */
  udpSetTarget(host: string, port: number): Promise<boolean>;
  /** Sends one datagram to the target; false when there is no target yet. */
  udpSend(data: Uint8Array): boolean;
  udpClose(): void;

  /** n bytes from the system random generator (SecRandomCopyBytes, SecureRandom); throws if it fails. */
  randomBytes(n: number): Uint8Array;

  startDiscovery(type: string): void;
  stopDiscovery(): void;

  hapticsInfo(): HapticsInfo;
  /** One short effect. intensity 0..1 scales it. */
  hapticPlay(kind: HapticKind, intensity: number): void;
  /** Trigger travel 0..1: a resistance ramp, stronger near the end. */
  hapticTrigger(level: number, intensity: number): void;
  /** Game rumble, XInput motor speeds 0..65535: left = heavy low motor, right = light high motor.
   *  Keeps going until the next call; stops by itself after 1.5 s without a call. */
  hapticRumble(left: number, right: number): void;
  hapticStop(): void;

  addListener(event: "onMessage", listener: (e: { bytes: number[] }) => void): { remove(): void };
  addListener(event: "onServices", listener: (e: { services: FoundService[] }) => void): { remove(): void };
  addListener(event: "onDiscoveryError", listener: (e: { message: string }) => void): { remove(): void };
};

/** null in Expo Go or on the web: the app then shows that it needs the development build. */
export const HaptipadNative = requireOptionalNativeModule<NativeHaptipad>("HaptipadNative");

/** One touch on the controller's surface: position in points, size = the touch's radius in points
 *  as the phone measures it (0 if it does not). */
export type NativeTouch = { id: number; x: number; y: number; size: number };
export type NativeTouches = { phase: "start" | "move" | "end" | "cancel"; touches: NativeTouch[] };
export type TouchSurfaceProps = ViewProps & { onTouches(e: { nativeEvent: NativeTouches }): void };

/** The controller's touch surface: the touches with their size, which React Native's own touch
 *  events leave out (a harder press on a stick clicks it). null without the native module. */
export const HaptipadTouchSurface: ComponentType<TouchSurfaceProps> | null = HaptipadNative
  ? requireNativeView<TouchSurfaceProps>("HaptipadNative")
  : null;
