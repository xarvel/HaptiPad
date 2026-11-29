// Gyro aim, as on a DualSense in Steam: turning and tilting the phone moves the right stick.
// Rates come in device axes (X right and Y up in portrait, right-hand rule, rad/s on both platforms);
// in landscape the yaw is the X axis and the pitch the Y axis, with signs that flip between the two
// landscape sides.
import { Gyroscope } from "expo-sensors";
import * as ScreenOrientation from "expo-screen-orientation";

export class GyroAim {
  /** Right-stick contribution, -1..1, Y up. */
  x = 0;
  y = 0;
  sensitivity = 1;
  invertY = false;
  onChange: (() => void) | null = null;

  private sub: { remove(): void } | null = null;
  private orientationSub: { remove(): void } | null = null;
  private sign = 1;

  start() {
    if (this.sub) return;
    Gyroscope.setUpdateInterval(10);
    this.sub = Gyroscope.addListener(({ x, y }) => this.sample(x, y));
    void ScreenOrientation.getOrientationAsync().then((o) => this.setOrientation(o));
    this.orientationSub = ScreenOrientation.addOrientationChangeListener((e) =>
      this.setOrientation(e.orientationInfo.orientation),
    );
  }

  stop() {
    this.sub?.remove();
    this.sub = null;
    this.orientationSub?.remove();
    this.orientationSub = null;
    this.x = 0;
    this.y = 0;
  }

  private setOrientation(o: ScreenOrientation.Orientation) {
    this.sign = o === ScreenOrientation.Orientation.LANDSCAPE_RIGHT ? -1 : 1;
  }

  private sample(rateX: number, rateY: number) {
    const dead = 0.03;
    const gain = 0.35 * this.sensitivity;
    const yaw = Math.abs(rateX) < dead ? 0 : -rateX * this.sign;
    const pitch = Math.abs(rateY) < dead ? 0 : rateY * this.sign * (this.invertY ? -1 : 1);
    const nx = clamp(yaw * gain);
    const ny = clamp(pitch * gain);
    // light smoothing against sensor noise
    this.x = this.x * 0.4 + nx * 0.6;
    this.y = this.y * 0.4 + ny * 0.6;
    if (Math.abs(this.x) < 0.002) this.x = 0;
    if (Math.abs(this.y) < 0.002) this.y = 0;
    this.onChange?.();
  }
}

function clamp(v: number) {
  return Math.max(-1, Math.min(1, v));
}
