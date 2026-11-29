// HaptiPad wire protocol v2, phone side (see ../../PROTOCOL.md). Pure TypeScript, no React Native
// imports, so it runs under `node --test` as well as in the app. Cryptography is in crypto.ts.

export const BRIDGE_PORT = 47800;
export const SERVICE_TYPE = "_haptipad._udp";
export const PIN_DIGITS = 6;

export const T_PAIR_START = 0x30;
export const T_PAIR_REPLY = 0x31;
export const T_PAIR_CONFIRM = 0x32;
export const T_SESSION_INIT = 0x34;
export const T_SESSION_ACCEPT = 0x35;
export const T_SEALED = 0x40;
export const T_REJECT = 0x82;

const I_HELLO = 0x01;
const I_STATE = 0x02;
const I_BYE = 0x03;
const I_KEYS = 0x04;
const I_STATUS = 0x81;
const I_FULL = 0x82;
const I_RUMBLE = 0x83;
const I_KEYS_ACK = 0x84;

export const REJECT_NOT_PAIRED = 1;
export const REJECT_CLOSED = 3;
export const REJECT_TOO_MANY = 5;
export const REJECT_NO_SESSION = 6;

const PAIR_START_SIZE = 112;
const PAIR_REPLY_SIZE = 104;
const PAIR_CONFIRM_SIZE = 96;
const SESSION_INIT_SIZE = 96;
const SESSION_ACCEPT_SIZE = 92;
const REJECT_SIZE = 29;
const KEYS_SIZE = 212;

/** STATUS flag: the Mac types what the phone sends in keyboard mode. */
export const STATUS_KEYBOARD = 0x0001;
/** STATUS flag: games see this player's controller with shapes (✕○□△) on its buttons. */
export const STATUS_SHAPES = 0x0002;
/** STATUS flag: the Mac can show games a controller with shapes when the phone asks. */
export const STATUS_CAN_SHAPES = 0x0004;

/** The buttons the phone asks for, in the byte after its name in HELLO. */
export const Buttons = { auto: 0, shapes: 1, letters: 2 } as const;
/** Most UTF-8 bytes of text one KEYS event carries. */
export const MAX_KEY_TEXT = 200;

/** Keys of the keyboard mode. Letters, digits and everything else travel as text. */
export const Key = {
  enter: 1,
  escape: 2,
  backspace: 3,
  tab: 4,
  space: 5,
  delete: 6,
  left: 7,
  right: 8,
  up: 9,
  down: 10,
  home: 11,
  end: 12,
  pageUp: 13,
  pageDown: 14,
  f1: 21, // F1..F12 are 21..32
} as const;

/** Modifiers for keys and shortcuts: ⌘ with «q» is ⌘Q on the Mac. */
export const Mod = { shift: 1, control: 2, option: 4, command: 8 } as const;

/** XInput button bits. The DualSense layout maps onto them in src/input.ts. */
export const Btn = {
  dpadUp: 0x0001,
  dpadDown: 0x0002,
  dpadLeft: 0x0004,
  dpadRight: 0x0008,
  start: 0x0010,
  back: 0x0020,
  leftThumb: 0x0040,
  rightThumb: 0x0080,
  leftShoulder: 0x0100,
  rightShoulder: 0x0200,
  guide: 0x0400,
  a: 0x1000,
  b: 0x2000,
  x: 0x4000,
  y: 0x8000,
} as const;

/** One complete gamepad state. Triggers 0..255, sticks -32768..32767 with Y up. */
export type PadState = {
  buttons: number;
  lt: number;
  rt: number;
  lx: number;
  ly: number;
  rx: number;
  ry: number;
};

export const NEUTRAL: PadState = { buttons: 0, lt: 0, rt: 0, lx: 0, ly: 0, rx: 0, ry: 0 };

export function samePad(a: PadState, b: PadState): boolean {
  return (
    a.buttons === b.buttons && a.lt === b.lt && a.rt === b.rt && a.lx === b.lx && a.ly === b.ly &&
    a.rx === b.rx && a.ry === b.ry
  );
}

/** 8 random bytes identify this install to the Mac. */
export type ClientId = Uint8Array;

export function clientIdFromHex(hex: string): ClientId | null {
  if (!/^[0-9a-f]{16}$/i.test(hex)) return null;
  return hexToBytes(hex);
}

export function clientIdToHex(id: ClientId): string {
  return bytesToHex(id);
}

/** A client id from the system random generator. */
export function newClientId(random: (n: number) => Uint8Array): ClientId {
  const out = random(8);
  if (out.every((b) => b === 0)) out[0] = 1;
  return out;
}

export function hexToBytes(hex: string): Uint8Array {
  const out = new Uint8Array(hex.length >> 1);
  for (let i = 0; i < out.length; i++) out[i] = parseInt(hex.slice(i * 2, i * 2 + 2), 16);
  return out;
}

export function bytesToHex(b: ArrayLike<number>): string {
  let s = "";
  for (let i = 0; i < b.length; i++) s += b[i].toString(16).padStart(2, "0");
  return s;
}

// ---- UTF-8 without TextEncoder/TextDecoder (not guaranteed in every JS engine) ------------

export function utf8Encode(s: string): number[] {
  const out: number[] = [];
  for (const ch of s) {
    const c = ch.codePointAt(0) ?? 0;
    if (c < 0x80) out.push(c);
    else if (c < 0x800) out.push(0xc0 | (c >> 6), 0x80 | (c & 63));
    else if (c < 0x10000) out.push(0xe0 | (c >> 12), 0x80 | ((c >> 6) & 63), 0x80 | (c & 63));
    else out.push(0xf0 | (c >> 18), 0x80 | ((c >> 12) & 63), 0x80 | ((c >> 6) & 63), 0x80 | (c & 63));
  }
  return out;
}

export function utf8Decode(bytes: ArrayLike<number>, start = 0, end = bytes.length): string {
  let s = "";
  let i = start;
  while (i < end) {
    const b = bytes[i];
    let c = 0xfffd;
    let n = 1;
    if (b < 0x80) c = b;
    else if (b >= 0xc0 && b < 0xe0 && i + 1 < end) {
      c = ((b & 31) << 6) | (bytes[i + 1] & 63);
      n = 2;
    } else if (b >= 0xe0 && b < 0xf0 && i + 2 < end) {
      c = ((b & 15) << 12) | ((bytes[i + 1] & 63) << 6) | (bytes[i + 2] & 63);
      n = 3;
    } else if (b >= 0xf0 && i + 3 < end) {
      c = ((b & 7) << 18) | ((bytes[i + 1] & 63) << 12) | ((bytes[i + 2] & 63) << 6) | (bytes[i + 3] & 63);
      n = 4;
    }
    s += String.fromCodePoint(c);
    i += n;
  }
  return s;
}

/** UTF-8 bytes of `s`, at most `max`, never cutting a character in half. */
export function utf8Prefix(s: string, max: number): number[] {
  const out: number[] = [];
  for (const ch of s) {
    const bytes = utf8Encode(ch);
    if (out.length + bytes.length > max) break;
    out.push(...bytes);
  }
  return out;
}

// ---- writing --------------------------------------------------------------------------

class Writer {
  bytes: number[] = [];
  constructor(type?: number) {
    if (type !== undefined) this.bytes.push(0x43, 0x50, 0x41, 0x44, 2, type, 0, 0);
  }
  u8(v: number) {
    this.bytes.push(v & 0xff);
  }
  u16(v: number) {
    this.bytes.push(v & 0xff, (v >>> 8) & 0xff);
  }
  i16(v: number) {
    this.u16(v < 0 ? v + 0x10000 : v);
  }
  u32(v: number) {
    this.bytes.push(v & 0xff, (v >>> 8) & 0xff, (v >>> 16) & 0xff, (v >>> 24) & 0xff);
  }
  raw(b: ArrayLike<number>) {
    for (let i = 0; i < b.length; i++) this.bytes.push(b[i]);
  }
  str(s: string, max: number) {
    const b = utf8Prefix(s, max);
    this.u8(b.length);
    this.raw(b);
  }
  done(size = 0): Uint8Array {
    while (this.bytes.length < size) this.bytes.push(0);
    return Uint8Array.from(this.bytes);
  }
}

// plain packets, phone -> Mac; requests are padded so the Mac never answers with more bytes

export function encodePairStart(client: ClientId, pA: Uint8Array, name: string): Uint8Array {
  const w = new Writer(T_PAIR_START);
  w.raw(client);
  w.raw(pA);
  w.str(name, 60);
  return w.done(PAIR_START_SIZE);
}

export function encodePairConfirm(client: ClientId, cA: Uint8Array, eP: Uint8Array): Uint8Array {
  const w = new Writer(T_PAIR_CONFIRM);
  w.raw(client);
  w.raw(cA);
  w.raw(eP);
  return w.done(PAIR_CONFIRM_SIZE);
}

export function encodeSessionInit(client: ClientId, eP: Uint8Array): Uint8Array {
  const w = new Writer(T_SESSION_INIT);
  w.raw(client);
  w.raw(eP);
  return w.done(SESSION_INIT_SIZE);
}

// inner messages, phone -> Mac (sealed by crypto.Channel)

/** HELLO; `buttons` (Buttons.*) goes after the name, where a Mac before 1.1 does not look. */
export function innerHello(echoMs: number, name: string, buttons?: number): Uint8Array {
  const w = new Writer();
  w.u8(I_HELLO);
  w.u32(echoMs >>> 0);
  w.str(name, 60);
  if (buttons !== undefined) w.u8(buttons);
  return w.done();
}

export function innerState(seq: number, pad: PadState): Uint8Array {
  const w = new Writer();
  w.u8(I_STATE);
  w.u32(seq >>> 0);
  w.u16(pad.buttons);
  w.u8(pad.lt);
  w.u8(pad.rt);
  w.i16(pad.lx);
  w.i16(pad.ly);
  w.i16(pad.rx);
  w.i16(pad.ry);
  return w.done();
}

export function innerBye(): Uint8Array {
  return Uint8Array.of(I_BYE);
}

/** One keyboard event: a key, text, or both, with modifiers; always 212 bytes, so its size tells nothing. */
export function innerKeys(stream: number, seq: number, key: number, mods: number, text: string): Uint8Array {
  const w = new Writer();
  w.u8(I_KEYS);
  w.u32(stream >>> 0);
  w.u32(seq >>> 0);
  w.u8(key);
  w.u8(mods);
  w.str(text, MAX_KEY_TEXT);
  return w.done(KEYS_SIZE);
}

// ---- reading --------------------------------------------------------------------------

function rd16(b: ArrayLike<number>, o: number): number {
  return b[o] | (b[o + 1] << 8);
}

function rd32(b: ArrayLike<number>, o: number): number {
  return (b[o] | (b[o + 1] << 8) | (b[o + 2] << 16) | (b[o + 3] << 24)) >>> 0;
}

function slice(b: ArrayLike<number>, start: number, end: number): Uint8Array {
  const out = new Uint8Array(end - start);
  for (let i = start; i < end; i++) out[i - start] = b[i];
  return out;
}

/** 8 bytes as hex, the way refs and ids are compared. */
function hex8(b: ArrayLike<number>, o: number): string {
  return bytesToHex(slice(b, o, o + 8));
}

/** How an answer names its request: the first 8 bytes of its pA or eP. */
export function refOf(b: Uint8Array): string {
  return bytesToHex(b.subarray(0, 8));
}

export type Plain =
  | { kind: "pairReply"; client: string; ref: string; macId: Uint8Array; pB: Uint8Array; cB: Uint8Array }
  | { kind: "sessionAccept"; client: string; ref: string; macId: Uint8Array; eM: Uint8Array; sid: number; tag: Uint8Array }
  | { kind: "reject"; client: string; ref: string; reason: number; sid: number }
  | { kind: "sealed"; sid: number };

/** The type of a packet from the Mac, without opening anything; null if it is not one of ours. */
export function decodePlain(b: ArrayLike<number>): Plain | null {
  if (b.length < 8 || b[0] !== 0x43 || b[1] !== 0x50 || b[2] !== 0x41 || b[3] !== 0x44 || b[4] !== 2) return null;
  switch (b[5]) {
    case T_PAIR_REPLY:
      if (b.length < PAIR_REPLY_SIZE) return null;
      return { kind: "pairReply", client: hex8(b, 8), ref: hex8(b, 16), macId: slice(b, 24, 40), pB: slice(b, 40, 72), cB: slice(b, 72, 104) };
    case T_SESSION_ACCEPT:
      if (b.length < SESSION_ACCEPT_SIZE) return null;
      return { kind: "sessionAccept", client: hex8(b, 8), ref: hex8(b, 16), macId: slice(b, 24, 40), eM: slice(b, 40, 72), sid: rd32(b, 72), tag: slice(b, 76, 92) };
    case T_REJECT:
      if (b.length < REJECT_SIZE) return null;
      return { kind: "reject", client: hex8(b, 8), ref: hex8(b, 16), reason: b[24], sid: rd32(b, 25) };
    case T_SEALED:
      if (b.length < 20 + 1 + 16) return null;
      return { kind: "sealed", sid: rd32(b, 8) };
    default:
      return null;
  }
}

export type Inner =
  | {
      kind: "status";
      slot: number;
      games: number;
      echoMs: number;
      serverName: string;
      keyboard: boolean;
      shapes: boolean;
      canShapes: boolean;
    }
  | { kind: "full" }
  | { kind: "rumble"; slot: number; left: number; right: number }
  | { kind: "keysAck"; stream: number; seq: number };

/** An inner message from the Mac (what a SEALED packet opened to). */
export function decodeInner(b: ArrayLike<number>): Inner | null {
  if (b.length < 1) return null;
  switch (b[0]) {
    case I_STATUS: {
      if (b.length < 10) return null;
      const n = b[9];
      if (b.length < 10 + n) return null;
      return {
        kind: "status",
        slot: b[3],
        games: b[4],
        echoMs: rd32(b, 5),
        serverName: utf8Decode(b, 10, 10 + n),
        keyboard: (rd16(b, 1) & STATUS_KEYBOARD) !== 0,
        shapes: (rd16(b, 1) & STATUS_SHAPES) !== 0,
        canShapes: (rd16(b, 1) & STATUS_CAN_SHAPES) !== 0,
      };
    }
    case I_FULL:
      return { kind: "full" };
    case I_RUMBLE:
      if (b.length < 7) return null;
      return { kind: "rumble", slot: b[1], left: rd16(b, 3), right: rd16(b, 5) };
    case I_KEYS_ACK:
      if (b.length < 9) return null;
      return { kind: "keysAck", stream: rd32(b, 1), seq: rd32(b, 5) };
    default:
      return null;
  }
}
