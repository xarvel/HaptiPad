// Protocol v2 cryptography (see ../../PROTOCOL.md): pairing with SPAKE2 (RFC 9382, edwards25519)
// and sessions (X25519 bound to the pairing key, ChaCha20-Poly1305 per packet, replay window).
// Pure TypeScript on @noble, no React Native imports: runs in the app and under `node --test`.
// Randomness is passed in, so the app can use the system generator and tests can be repeatable.
import { chacha20poly1305 } from "@noble/ciphers/chacha.js";
import { equalBytes } from "@noble/ciphers/utils.js";
import { ed25519, x25519 } from "@noble/curves/ed25519.js";
import { expand, extract, hkdf } from "@noble/hashes/hkdf.js";
import { hmac } from "@noble/hashes/hmac.js";
import { sha256, sha512 } from "@noble/hashes/sha2.js";
import { T_SEALED } from "./protocol.ts";

export type Random = (n: number) => Uint8Array;

const Point = ed25519.Point;
type EdPoint = InstanceType<typeof Point>;
const L = Point.Fn.ORDER;

function hexBytes(h: string): Uint8Array {
  const out = new Uint8Array(h.length / 2);
  for (let i = 0; i < out.length; i++) out[i] = parseInt(h.slice(i * 2, i * 2 + 2), 16);
  return out;
}

export function ascii(s: string): Uint8Array {
  const out = new Uint8Array(s.length);
  for (let i = 0; i < s.length; i++) out[i] = s.charCodeAt(i) & 0x7f;
  return out;
}

export function concat(...parts: Uint8Array[]): Uint8Array {
  let n = 0;
  for (const p of parts) n += p.length;
  const out = new Uint8Array(n);
  let o = 0;
  for (const p of parts) {
    out.set(p, o);
    o += p.length;
  }
  return out;
}

function le32(v: number): Uint8Array {
  return Uint8Array.of(v & 0xff, (v >>> 8) & 0xff, (v >>> 16) & 0xff, (v >>> 24) & 0xff);
}

function le64(v: number | bigint): Uint8Array {
  let n = BigInt(v);
  const out = new Uint8Array(8);
  for (let i = 0; i < 8; i++) {
    out[i] = Number(n & 0xffn);
    n >>= 8n;
  }
  return out;
}

/** M and N from RFC 9382 for edwards25519 (mac/pake_test.go recomputes them from their seeds). */
const M = Point.fromBytes(hexBytes("d048032c6ea0b6d697ddc2e86bda85a33adac920f1bf18e1b0c6d166a5cecdaf"));
const N = Point.fromBytes(hexBytes("d3bfb518f44f3430f29d0c92af503865a1ed3281dc69b35dd868ba85f886c4ab"));

function scalarLE(b: Uint8Array): bigint {
  let n = 0n;
  for (let i = b.length - 1; i >= 0; i--) n = (n << 8n) | BigInt(b[i]);
  return n % L;
}

function scalarBytes(s: bigint): Uint8Array {
  const out = new Uint8Array(32);
  let n = s;
  for (let i = 0; i < 32; i++) {
    out[i] = Number(n & 0xffn);
    n >>= 8n;
  }
  return out;
}

/** w: the PIN as a scalar, from its six ASCII digits (a --no-pin bridge uses 000000). */
export function pinScalar(pin: string): bigint {
  return scalarLE(sha512(concat(ascii("HaptiPad v2 SPAKE2 w"), Uint8Array.of(0), ascii(pin))));
}

/** w as its 32-byte little-endian encoding (vectors). */
export function pinScalarBytes(pin: string): Uint8Array {
  return scalarBytes(pinScalar(pin));
}

export function phoneIdentity(clientId: Uint8Array): Uint8Array {
  return concat(ascii("HaptiPad phone"), clientId);
}

export function macIdentity(macId: Uint8Array): Uint8Array {
  return concat(ascii("HaptiPad Mac"), macId);
}

/** The other side's share: a canonical point that is not of small order. Throws otherwise. */
function decodeShare(b: Uint8Array): EdPoint {
  if (b.length !== 32) throw new Error("bad share");
  const p = Point.fromBytes(b); // strict RFC 8032 decoding
  if (!equalBytes(p.toBytes(), b) || p.isSmallOrder()) throw new Error("bad share");
  return p;
}

function transcript(...parts: Uint8Array[]): Uint8Array {
  const out: Uint8Array[] = [];
  for (const p of parts) out.push(le64(p.length), p);
  return concat(...out);
}

export type PairResult = { k: Uint8Array; cA: Uint8Array; cB: Uint8Array };

function finish(x: bigint, w: bigint, peerShare: Uint8Array, peerBlind: EdPoint, idA: Uint8Array, idB: Uint8Array, pA: Uint8Array, pB: Uint8Array): PairResult {
  const peer = decodeShare(peerShare);
  const z = peer.subtract(peerBlind.multiply(w)).multiply(x).clearCofactor();
  if (z.is0()) throw new Error("bad share");
  const tt = transcript(idA, idB, pA, pB, z.toBytes(), scalarBytes(w));
  const sum = sha256(tt);
  const ke = sum.subarray(0, 16);
  const ka = sum.subarray(16, 32);
  const kc = hkdf(sha256, ka, undefined, ascii("ConfirmationKeysHaptiPad v2"), 32);
  return {
    k: hkdf(sha256, ke, undefined, ascii("HaptiPad v2 pairing key"), 32),
    cA: hmac(sha256, kc.subarray(0, 16), tt),
    cB: hmac(sha256, kc.subarray(16, 32), tt),
  };
}

function randomScalar(random: Random): bigint {
  for (;;) {
    const s = scalarLE(random(64));
    if (s !== 0n) return s;
  }
}

/** The phone's half of one pairing attempt. A new PIN entry is a new PhonePairing. */
export class PhonePairing {
  readonly pA: Uint8Array;
  private x: bigint;
  private w: bigint;
  private clientId: Uint8Array;

  constructor(pin: string, clientId: Uint8Array, random: Random) {
    this.x = randomScalar(random);
    this.w = pinScalar(pin);
    this.clientId = clientId;
    this.pA = Point.BASE.multiply(this.x).add(M.multiply(this.w)).toBytes();
  }

  /** The pairing key, or null: the PIN was wrong (cB does not match) or the reply is malformed. */
  finish(macId: Uint8Array, pB: Uint8Array, cB: Uint8Array): PairResult | null {
    try {
      const r = finish(this.x, this.w, pB, N, phoneIdentity(this.clientId), macIdentity(macId), this.pA, pB);
      return equalBytes(r.cB, cB) ? r : null;
    } catch {
      return null;
    }
  }
}

/** The Mac's half, for tests and vectors only (the Mac is Go). */
export function macPairing(pin: string, clientId: Uint8Array, macId: Uint8Array, pA: Uint8Array, random: Random): { pB: Uint8Array; result: PairResult } {
  const w = pinScalar(pin);
  const y = randomScalar(random);
  const pB = Point.BASE.multiply(y).add(N.multiply(w)).toBytes();
  return { pB, result: finish(y, w, pA, M, phoneIdentity(clientId), macIdentity(macId), pA, pB) };
}

/** PAIR_OK: proof that the Mac stored K for this phone. */
export function pairedProof(k: Uint8Array, clientId: Uint8Array, macId: Uint8Array): Uint8Array {
  return hmac(sha256, k, concat(ascii("HaptiPad v2 paired"), clientId, macId)).subarray(0, 16);
}

// ---- sessions ---------------------------------------------------------------------------

export type SessionKeys = { pm: Uint8Array; mp: Uint8Array; tag: Uint8Array };

/** An X25519 key pair for one session. */
export function sessionKeyPair(random: Random): { secret: Uint8Array; pub: Uint8Array } {
  const secret = random(32);
  return { secret, pub: x25519.getPublicKey(secret) };
}

/** The session keys from K and one X25519 exchange; null if the exchange is degenerate. */
export function deriveSession(k: Uint8Array, secret: Uint8Array, peerPub: Uint8Array, clientId: Uint8Array, macId: Uint8Array, eP: Uint8Array, eM: Uint8Array, sid: number): SessionKeys | null {
  let ss: Uint8Array;
  try {
    ss = x25519.getSharedSecret(secret, peerPub);
  } catch {
    return null;
  }
  if (ss.every((b) => b === 0)) return null;
  const ikm = concat(k, ss);
  const prk = extract(sha256, ikm, ascii("HaptiPad v2 session"));
  const keys = expand(sha256, prk, concat(clientId, macId, eP, eM, le32(sid)), 96);
  const out = {
    pm: keys.slice(0, 32),
    mp: keys.slice(32, 64),
    tag: hmac(sha256, keys.subarray(64, 96), ascii("HaptiPad v2 accept")).slice(0, 16),
  };
  for (const b of [ss, ikm, prk, keys]) b.fill(0); // what is left of the exchange
  return out;
}

export const sameBytes = equalBytes;

/** Takes each counter once: above the highest so far, or one of the 64 below it not seen yet. */
export class ReplayWindow {
  private top = 0n; // highest counter taken + 1
  private bits = 0n; // bit i: counter top-1-i taken

  fresh(c: bigint): boolean {
    if (c >= this.top) return c < 0xffffffffffffffffn;
    const d = this.top - 1n - c;
    return d < 64n && ((this.bits >> d) & 1n) === 0n;
  }

  take(c: bigint) {
    if (c >= this.top) {
      const shift = c + 1n - this.top;
      this.bits = shift >= 64n ? 0n : (this.bits << shift) & 0xffffffffffffffffn;
      this.bits |= 1n;
      this.top = c + 1n;
      return;
    }
    this.bits |= 1n << (this.top - 1n - c);
  }
}

const HEAD = 20; // header, sid, counter: the associated data
const TAG = 16;

/** Both directions of one session: seals what the phone sends, opens what the Mac sends. */
export class Channel {
  readonly sid: number;
  private sendKey: Uint8Array;
  private recvKey: Uint8Array;
  private next = 0n;
  private window = new ReplayWindow();

  constructor(sid: number, sendKey: Uint8Array, recvKey: Uint8Array) {
    this.sid = sid >>> 0;
    this.sendKey = Uint8Array.from(sendKey); // own copies: the caller may wipe its buffers
    this.recvKey = Uint8Array.from(recvKey);
  }

  /** Zeroes the keys; the channel opens and seals nothing after this. */
  wipe() {
    this.sendKey.fill(0);
    this.recvKey.fill(0);
  }

  /** One inner message (type byte + body) as a SEALED packet. */
  seal(inner: Uint8Array): Uint8Array {
    if (this.next >= 0xffffffffffffffffn) throw new Error("counter exhausted: a new handshake is needed");
    const head = concat(Uint8Array.of(0x43, 0x50, 0x41, 0x44, 2, T_SEALED, 0, 0), le32(this.sid), le64(this.next));
    const nonce = concat(new Uint8Array(4), le64(this.next));
    this.next += 1n;
    return concat(head, chacha20poly1305(this.sendKey, nonce, head).encrypt(inner));
  }

  /** The inner message of a SEALED packet of this session, or null (forged, replayed, other session). */
  open(d: ArrayLike<number>): Uint8Array | null {
    if (d.length < HEAD + 1 + TAG) return null;
    const b = d instanceof Uint8Array ? d : Uint8Array.from(d);
    if (sealedSid(b) !== this.sid) return null;
    let ctr = 0n;
    for (let i = 19; i >= 12; i--) ctr = (ctr << 8n) | BigInt(b[i]);
    if (!this.window.fresh(ctr)) return null;
    const head = b.subarray(0, HEAD);
    try {
      const inner = chacha20poly1305(this.recvKey, concat(new Uint8Array(4), b.subarray(12, 20)), head).decrypt(b.subarray(HEAD));
      if (inner.length === 0) return null;
      this.window.take(ctr);
      return inner;
    } catch {
      return null;
    }
  }
}

/** The session id of a SEALED packet, without opening it. */
export function sealedSid(b: ArrayLike<number>): number {
  return (b[8] | (b[9] << 8) | (b[10] << 16) | (b[11] << 24)) >>> 0;
}
