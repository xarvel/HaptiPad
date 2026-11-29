// Talks to HaptiPad on the Mac (protocol v2, ../../PROTOCOL.md): finds it (Bonjour/NSD or a typed
// address), pairs once with the PIN the Mac shows, starts a sealed session on every connection,
// streams the pad state, hands rumble back, and in keyboard mode delivers what is typed, every
// event once and in order. No React Native imports: transport, discovery, randomness and the key
// store are injected, so tests drive it with Node's dgram against the real bridge.
import { Channel, PhonePairing, deriveSession, sameBytes, sessionKeyPair } from "./crypto.ts";
import type { Random, SessionKeys } from "./crypto.ts";
import { fitsInOnePacket, splitKeyText } from "./keyboard.ts";
import {
  BRIDGE_PORT,
  NEUTRAL,
  REJECT_CLOSED,
  REJECT_NO_SESSION,
  REJECT_NOT_PAIRED,
  REJECT_TOO_MANY,
  bytesToHex,
  clientIdToHex,
  decodeInner,
  decodePlain,
  encodePairConfirm,
  encodePairStart,
  encodeSessionInit,
  innerBye,
  innerHello,
  innerKeys,
  innerState,
  refOf,
  samePad,
} from "./protocol.ts";
import type { ClientId, Inner, PadState, Plain } from "./protocol.ts";

export type FoundService = { name: string; host: string; port: number };

export interface Transport {
  open(): void;
  setTarget(host: string, port: number): Promise<boolean>;
  send(data: Uint8Array): boolean;
  close(): void;
  onMessage(listener: (bytes: ArrayLike<number>) => void): () => void;
}

export interface Discovery {
  start(): void;
  stop(): void;
  onServices(listener: (services: FoundService[]) => void): () => void;
}

/** Pairing keys by Mac id (hex). put is called once the PIN matched, before the Mac confirmed. */
export interface PairingStore {
  get(macId: string): Uint8Array | null;
  put(macId: string, key: Uint8Array): void;
}

/** Why the phone wants a PIN: never paired, the last one was wrong, pairing is closed on the Mac,
 *  too many tries there, the Mac did not answer the attempt, or the Mac knows this phone with a
 *  key the phone does not have. */
export type PinReason = "new" | "wrong" | "closed" | "tooMany" | "noAnswer" | "stale";

export type Status =
  | { kind: "idle" }
  | { kind: "searching" }
  | { kind: "connecting"; server: string }
  | {
      kind: "connected";
      server: string;
      player: number;
      games: number;
      rttMs: number | null;
      keyboard: boolean;
      /** Games see this player's controller with shapes (✕○□△); false: letters (A B X Y). */
      shapes: boolean;
      /** The Mac can show games a controller with shapes when the phone asks. */
      canShapes: boolean;
    }
  | { kind: "needsPin"; server: string; why: PinReason }
  | { kind: "pairing"; server: string }
  | { kind: "full"; server: string };

export type ClientOptions = {
  clientId: ClientId;
  playerName: string;
  /** The buttons the phone asks for (protocol Buttons.*): the Mac picks the controller games see. */
  buttons?: number;
  transport: Transport;
  discovery: Discovery;
  pairings: PairingStore;
  random: Random;
  manualHost?: string | null;
  preferredServer?: string | null;
  now?: () => number;
};

type Listener<T extends unknown[]> = (...args: T) => void;

/** No STATUS for this long: show "connecting" and start a new handshake (the Mac drops a silent phone after 5 s). */
export const LOST_AFTER_MS = 5000;
/** Nothing from the Mac for this long, in any state: resolve it again (its address may have changed). */
export const RESOLVE_AFTER_MS = 8000;
/** Handshake and pairing packets repeat this often until answered. */
export const RETRY_MS = 500;
/** While the phone waits for the user (a PIN on screen), it still asks now and then. */
export const WAITING_RETRY_MS = 2000;
/** A pairing attempt the Mac does not answer is over after this long. */
export const PAIR_TIMEOUT_MS = 10000;
/** PAIR_CONFIRM repeats this long, then a plain handshake takes over (it tries the old key too). */
export const CONFIRM_TIMEOUT_MS = 5000;
/** "Not paired" from the Mac is shown only if no SESSION_ACCEPT comes within this long. */
export const NOT_PAIRED_AFTER_MS = 2500;
/** Keyboard mode: resend the oldest event this often until the Mac acknowledges it. */
export const KEY_RESEND_MS = 120;
/** Keyboard events still waiting after this long are dropped rather than typed late. */
export const KEY_STALE_MS = 10000;
/** At most this many SESSION_ACCEPT checks a second (X25519 in JS is not free). */
const ACCEPT_CHECKS_PER_SECOND = 5;
/** The same PIN sent again this soon is the same attempt (a double tap, Enter after the sixth digit). */
const SAME_PIN_MS = 3000;

type KeyItem = { seq: number; key: number; mods: number; text: string; queuedAt: number; sentAt: number };
type KeyPair = { secret: Uint8Array; pub: Uint8Array };
type Handshake = { pair: KeyPair; ref: string; sentAt: number; startedAt: number; rejectedAt: number; unverified: number };

/** a <= b for sequence numbers that wrap around */
const seqUpTo = (a: number, b: number) => ((b - a) >>> 0) < 0x80000000;

function u32(random: Random): number {
  const b = random(4);
  return (b[0] | (b[1] << 8) | (b[2] << 16) | (b[3] << 24)) >>> 0;
}

export class BridgeClient {
  status: Status = { kind: "idle" };
  services: FoundService[] = [];

  private opts: ClientOptions;
  private now: () => number;
  private clientHex: string;
  private running = false;
  private timer: ReturnType<typeof setInterval> | null = null;
  private unsubscribe: Array<() => void> = [];
  private target: { key: string; host: string; port: number } | null = null;
  private targetGen = 0; // setTarget calls: only the latest one goes on after its await
  private lastKey: string | null = null; // the last Mac (Bonjour name or address) this client talked to
  private manualHost: string | null;
  private preferred: string | null;
  private targetSetAt = 0;
  private lastHeardAt = 0;

  // where the connection stands; one of these is set at a time (none while the target resolves)
  private hs: Handshake | null = null; // handshaking
  private attempt: { pp: PhonePairing; ref: string; startedAt: number; sentAt: number; hint: PinReason | null } | null = null;
  private confirm: { macId: Uint8Array; k: Uint8Array; cA: Uint8Array; pair: KeyPair; ref: string; startedAt: number; sentAt: number } | null = null;
  private ch: Channel | null = null; // in a session
  private acceptChecks: number[] = [];
  private failedAccepts = new Set<string>(); // SESSION_ACCEPTs that did not check, not checked again
  private fallbackK: { mac: string; k: Uint8Array | null } | null = null; // the key a new pairing replaced
  private waitingForPin = false; // asked the user; the handshake goes on slowly meanwhile
  private lastPin = "";
  private lastPinAt = 0;

  private welcomed = false;
  private lastOpenAt = 0;
  private lastStatusAt = 0;
  private sessionAt = 0;
  private sessionMac: string | null = null; // Mac id of the latest session
  private pad: PadState = NEUTRAL;
  private lastSent: PadState = NEUTRAL;
  private seq = 0;
  private lastHelloAt = 0;
  private lastStateAt = 0;
  private keyStream: number;
  private keySeq = 0;
  private keyQueue: KeyItem[] = [];
  private keysMac: string | null = null; // the Mac the queued text was typed for
  private keysAckedHere = false; // the Mac acknowledged this stream in the current session

  private statusListeners = new Set<Listener<[Status]>>();
  private rumbleListeners = new Set<Listener<[number, number]>>();
  private pinListeners = new Set<Listener<[string, PinReason]>>();
  private servicesListeners = new Set<Listener<[FoundService[]]>>();
  private rememberListeners = new Set<Listener<[string | null, string | null]>>();

  constructor(opts: ClientOptions) {
    this.opts = opts;
    this.now = opts.now ?? (() => Date.now());
    this.manualHost = opts.manualHost ?? null;
    this.preferred = opts.preferredServer ?? null;
    this.clientHex = clientIdToHex(opts.clientId);
    this.keyStream = 0; // set from the random generator at start(): nothing random is needed before
  }

  // ---- events ---------------------------------------------------------------------------
  onStatus(l: Listener<[Status]>): () => void {
    this.statusListeners.add(l);
    return () => this.statusListeners.delete(l);
  }
  onRumble(l: Listener<[number, number]>): () => void {
    this.rumbleListeners.add(l);
    return () => this.rumbleListeners.delete(l);
  }
  /** The phone needs the PIN from the Mac (once per reason shown). */
  onNeedsPin(l: Listener<[string, PinReason]>): () => void {
    this.pinListeners.add(l);
    return () => this.pinListeners.delete(l);
  }
  onServices(l: Listener<[FoundService[]]>): () => void {
    this.servicesListeners.add(l);
    return () => this.servicesListeners.delete(l);
  }
  /** Persist these: (manual host, preferred Bonjour name). */
  onRemember(l: Listener<[string | null, string | null]>): () => void {
    this.rememberListeners.add(l);
    return () => this.rememberListeners.delete(l);
  }

  private setStatus(s: Status) {
    if (JSON.stringify(s) === JSON.stringify(this.status)) return;
    this.status = s;
    for (const l of this.statusListeners) l(s);
  }

  // ---- API ------------------------------------------------------------------------------
  get manualAddress(): string | null {
    return this.manualHost;
  }

  start() {
    if (this.running) return;
    this.running = true;
    if (this.keyStream === 0) {
      this.seq = u32(this.opts.random);
      this.keyStream = u32(this.opts.random) || 1;
    }
    const { transport, discovery } = this.opts;
    transport.open();
    this.unsubscribe.push(transport.onMessage((bytes) => this.onMessage(bytes)));
    this.unsubscribe.push(discovery.onServices((list) => this.onServicesFound(list)));
    discovery.start();
    this.timer = setInterval(() => this.tick(), 50);
    this.connectToBest();
  }

  stop() {
    if (!this.running) return;
    this.sayBye();
    this.running = false;
    if (this.timer) clearInterval(this.timer);
    this.timer = null;
    for (const u of this.unsubscribe) u();
    this.unsubscribe = [];
    this.opts.discovery.stop();
    this.target = null;
    this.targetGen++;
    this.endConnection();
    this.attempt = null;
    this.waitingForPin = false;
    this.services = [];
    this.resetKeys();
    this.setStatus({ kind: "idle" });
  }

  update(pad: PadState) {
    this.pad = pad;
    if (!samePad(pad, this.lastSent)) this.sendState();
  }

  /** The PIN the user typed: one pairing attempt with the current Mac. */
  submitPin(pin: string) {
    if (!this.target) return;
    const now = this.now();
    if ((this.attempt || this.confirm) && pin === this.lastPin && now - this.lastPinAt < SAME_PIN_MS) return;
    this.lastPin = pin;
    this.lastPinAt = now;
    const pp = new PhonePairing(pin, this.opts.clientId, this.opts.random);
    this.sayBye(); // a session this replaces ends cleanly
    this.endConnection();
    this.attempt = { pp, ref: refOf(pp.pA), startedAt: now, sentAt: 0, hint: null };
    this.waitingForPin = false;
    this.setStatus({ kind: "pairing", server: this.target.key });
    this.sendPairStart();
  }

  chooseServer(name: string) {
    this.manualHost = null;
    this.preferred = name;
    this.remember();
    const s = this.services.find((x) => x.name === name);
    if (s) void this.setTarget(s.name, s.host, s.port);
  }

  setManualHost(host: string | null) {
    const h = host?.trim() ?? "";
    this.manualHost = h === "" ? null : h;
    this.remember();
    this.dropTarget(true);
    this.connectToBest();
  }

  setPlayerName(name: string) {
    this.opts.playerName = name;
    this.sendHello();
  }

  /** The buttons the phone shows (Buttons.*): the Mac shows games the same controller where it can. */
  setButtons(buttons: number) {
    if (this.opts.buttons === buttons) return;
    this.opts.buttons = buttons;
    this.sendHello();
  }

  /** Keyboard mode: types text on the Mac. With ⌃/⌥/⌘ in mods one character is a shortcut. */
  typeText(text: string, mods = 0) {
    for (const piece of splitKeyText(text)) this.queueKey(0, mods, piece);
  }

  /** Keyboard mode: presses a key (Key.enter, Key.left…) with modifiers. */
  pressKey(key: number, mods = 0) {
    this.queueKey(key, mods, "");
  }

  /** Keyboard events not yet acknowledged by the Mac. */
  get pendingKeys(): number {
    return this.keyQueue.length;
  }

  // ---- target ---------------------------------------------------------------------------
  private remember() {
    for (const l of this.rememberListeners) l(this.manualHost, this.preferred);
  }

  private onServicesFound(list: FoundService[]) {
    this.services = [...list].sort((a, b) => a.name.localeCompare(b.name));
    for (const l of this.servicesListeners) l(this.services);
    const t = this.target;
    if (t && !this.manualHost) {
      const same = this.services.find((s) => s.name === t.key);
      if (same && (same.host !== t.host || same.port !== t.port)) void this.setTarget(same.name, same.host, same.port);
    }
    if (!this.target) this.connectToBest();
  }

  private connectToBest() {
    if (!this.running || this.target) return;
    if (this.manualHost) {
      const [host, port] = splitHostPort(this.manualHost);
      void this.setTarget(this.manualHost, host, port);
      return;
    }
    if (this.services.length === 0) {
      this.setStatus({ kind: "searching" });
      return;
    }
    const s = this.services.find((x) => x.name === this.preferred) ?? this.services[0];
    void this.setTarget(s.name, s.host, s.port);
  }

  private dropTarget(sayBye: boolean) {
    if (sayBye) this.sayBye();
    this.target = null;
    this.targetGen++;
    this.endConnection();
  }

  private async setTarget(key: string, host: string, port: number) {
    const t = this.target;
    if (t && t.key === key && t.host === host && t.port === port) return;
    const gen = ++this.targetGen;
    let keepConfirm = this.confirm; // the same Mac at a new address: the confirmation goes on there
    if (this.lastKey !== null && this.lastKey !== key) {
      // another Mac: a PIN typed for the old one is not tried here, its text is not typed here
      this.sayBye();
      this.attempt = null;
      this.waitingForPin = false;
      this.fallbackK = null;
      this.resetKeys();
      keepConfirm = null;
    }
    this.lastKey = key;
    if (!keepConfirm) this.endConnection(); // (wipes a dropped confirmation's secret too)
    this.confirm = null;
    this.endConnection();
    this.confirm = keepConfirm;
    this.target = { key, host, port };
    this.lastHeardAt = 0;
    this.targetSetAt = this.now();
    if (!this.attempt && !this.confirm && this.status.kind !== "needsPin") this.setStatus({ kind: "connecting", server: key });
    let ok = false;
    try {
      ok = await this.opts.transport.setTarget(host, port);
    } catch {
      ok = false;
    }
    if (gen !== this.targetGen || !ok || !this.target) return; // a newer target won
    if (this.attempt) this.sendPairStart();
    else if (this.confirm) this.sendConfirm();
    else this.beginHandshake();
  }

  // ---- handshake and pairing -------------------------------------------------------------
  private endConnection() {
    if (this.hs) this.hs.pair.secret.fill(0);
    if (this.confirm) this.confirm.pair.secret.fill(0);
    this.ch?.wipe();
    this.hs = null;
    this.confirm = null;
    this.ch = null;
    this.welcomed = false;
    this.lastStatusAt = 0;
  }

  private beginHandshake() {
    this.endConnection();
    const pair = sessionKeyPair(this.opts.random);
    const now = this.now();
    this.hs = { pair, ref: refOf(pair.pub), sentAt: 0, startedAt: now, rejectedAt: 0, unverified: 0 };
    this.failedAccepts.clear();
    this.sendInit();
  }

  private sendInit() {
    if (!this.hs || !this.target) return;
    this.hs.sentAt = this.now();
    this.opts.transport.send(encodeSessionInit(this.opts.clientId, this.hs.pair.pub));
  }

  private sendPairStart() {
    if (!this.attempt || !this.target) return;
    this.attempt.sentAt = this.now();
    this.opts.transport.send(encodePairStart(this.opts.clientId, this.attempt.pp.pA, this.opts.playerName));
  }

  private sendConfirm() {
    if (!this.confirm || !this.target) return;
    this.confirm.sentAt = this.now();
    this.opts.transport.send(encodePairConfirm(this.opts.clientId, this.confirm.cA, this.confirm.pair.pub));
  }

  /** Shows why a PIN is needed and tells the listeners, unless the same reason is on screen already. */
  private askPin(why: PinReason) {
    const server = this.target?.key ?? "";
    this.waitingForPin = true;
    if (this.status.kind === "needsPin" && (this.status.why === why || why === "new")) return; // keep "wrong PIN" and the like
    this.setStatus({ kind: "needsPin", server, why });
    for (const l of this.pinListeners) l(server, why);
  }

  /** The attempt is over (wrong PIN, closed, no answer): wait for the user, keep asking slowly. */
  private endAttempt(why: PinReason) {
    this.attempt = null;
    this.askPin(why);
    this.beginHandshake();
  }

  /** At most five SESSION_ACCEPT checks a second. */
  private mayCheckAccept(now: number): boolean {
    this.acceptChecks = this.acceptChecks.filter((at) => now - at < 1000);
    if (this.acceptChecks.length >= ACCEPT_CHECKS_PER_SECOND) return false;
    this.acceptChecks.push(now);
    return true;
  }

  /** A SESSION_ACCEPT for our handshake that none of our keys opens: after a few, ask for a PIN. */
  private noteUnverified(hs: Handshake, now: number) {
    hs.unverified++;
    if (hs.unverified >= 3 && now - hs.startedAt > 2000) this.askPin("stale");
  }

  private onMessage(bytes: ArrayLike<number>) {
    if (!this.target) return;
    const msg = decodePlain(bytes);
    if (msg) this.handle(msg, bytes);
  }

  private handle(msg: Plain, bytes: ArrayLike<number>) {
    const now = this.now();
    if (msg.kind !== "sealed" && msg.kind !== "reject" && msg.client !== this.clientHex) return;
    switch (msg.kind) {
      case "sessionAccept":
        this.onAccept(msg, now);
        break;
      case "pairReply": {
        const a = this.attempt;
        if (!a || msg.ref !== a.ref) return;
        // the first reply decides: checking more would let a fake Mac test PINs against this pA
        this.attempt = null;
        this.lastHeardAt = now;
        const r = a.pp.finish(msg.macId, msg.pB, msg.cB);
        if (!r) {
          this.endAttempt("wrong");
          return;
        }
        const mac = bytesToHex(msg.macId);
        this.fallbackK = { mac, k: this.opts.pairings.get(mac) }; // until a session shows which key the Mac kept
        this.opts.pairings.put(mac, r.k);
        const pair = sessionKeyPair(this.opts.random);
        this.confirm = { macId: msg.macId, k: r.k, cA: r.cA, pair, ref: refOf(pair.pub), startedAt: now, sentAt: 0 };
        this.sendConfirm();
        break;
      }
      case "reject": {
        // not authenticated: a hint for the request it names, nothing more
        if (msg.reason === REJECT_NO_SESSION) {
          if (this.ch && msg.sid === this.ch.sid && now - this.lastOpenAt > 1000) this.beginHandshake();
          return;
        }
        if (msg.client !== this.clientHex) return;
        if (msg.reason === REJECT_NOT_PAIRED && this.hs && msg.ref === this.hs.ref) {
          this.lastHeardAt = now;
          if (this.hs.rejectedAt === 0) this.hs.rejectedAt = now; // shown later, unless an ACCEPT beats it
        } else if (this.attempt && msg.ref === this.attempt.ref) {
          this.lastHeardAt = now;
          if ((msg.reason === REJECT_CLOSED || msg.reason === REJECT_TOO_MANY) && !this.attempt.hint) {
            // shown at once; the attempt still waits for a PAIR_REPLY until it times out
            this.attempt.hint = msg.reason === REJECT_TOO_MANY ? "tooMany" : "closed";
            this.askPin(this.attempt.hint);
          }
        }
        break;
      }
      case "sealed": {
        if (!this.ch || msg.sid !== this.ch.sid) return;
        const inner = this.ch.open(bytes);
        if (!inner) return;
        this.lastOpenAt = now;
        this.lastHeardAt = now;
        const m = decodeInner(inner);
        if (m) this.handleInner(m, now);
        break;
      }
    }
  }

  private onAccept(msg: Extract<Plain, { kind: "sessionAccept" }>, now: number) {
    // only while handshaking (or confirming a pairing), only for the current eP: one set of keys
    const hs = this.hs;
    const c = this.confirm;
    const mac = bytesToHex(msg.macId);
    let pair: KeyPair;
    let candidates: Uint8Array[];
    if (hs && msg.ref === hs.ref) {
      pair = hs.pair;
      candidates = [this.opts.pairings.get(mac), this.fallbackK?.mac === mac ? this.fallbackK.k : null].filter(
        (k): k is Uint8Array => k !== null,
      );
    } else if (c && msg.ref === c.ref && sameBytes(msg.macId, c.macId)) {
      pair = c.pair;
      candidates = [c.k];
    } else {
      return;
    }
    const print = `${msg.sid}:${bytesToHex(msg.tag)}:${bytesToHex(msg.eM)}`;
    if (this.failedAccepts.has(print)) {
      if (hs && msg.ref === hs.ref) this.noteUnverified(hs, now); // the Mac repeats it: it means it
      return;
    }
    let keys: SessionKeys | null = null;
    let used: Uint8Array | null = null;
    for (const k of candidates) {
      if (!this.mayCheckAccept(now)) return;
      const kk = deriveSession(k, pair.secret, msg.eM, this.opts.clientId, msg.macId, pair.pub, msg.eM, msg.sid);
      if (kk && sameBytes(kk.tag, msg.tag)) {
        keys = kk;
        used = k;
        break;
      }
    }
    if (!keys || !used) {
      if (this.failedAccepts.size < 64) this.failedAccepts.add(print);
      if (hs && msg.ref === hs.ref) this.noteUnverified(hs, now);
      return;
    }
    if (this.fallbackK && this.fallbackK.mac === mac) {
      if (!sameBytes(used, this.opts.pairings.get(mac) ?? new Uint8Array(0))) this.opts.pairings.put(mac, used); // the Mac kept the old key
      this.fallbackK = null;
    }
    if (this.keysMac !== null && this.keysMac !== mac) this.resetKeys(); // typed for another Mac: never here
    this.sessionMac = mac;
    this.endConnection(); // wipes the X25519 secret; a later SESSION_ACCEPT finds nothing to match
    this.ch = new Channel(msg.sid, keys.pm, keys.mp);
    keys.pm.fill(0); // the channel keeps its own copies
    keys.mp.fill(0);
    this.keysAckedHere = false;
    if (this.keyQueue.length === 0) this.resetKeys(); // nothing in flight: a fresh stream, nothing typed twice
    this.sessionAt = now;
    this.lastOpenAt = now;
    this.lastHeardAt = now;
    this.waitingForPin = false;
    this.sendHello();
  }

  private handleInner(msg: Inner, now: number) {
    const key = this.target?.key ?? "";
    switch (msg.kind) {
      case "status": {
        this.lastStatusAt = now;
        if (!this.welcomed) {
          this.welcomed = true;
          if (!this.manualHost && this.preferred !== key) {
            this.preferred = key;
            this.remember();
          }
          this.sendState();
          this.sendKeys();
        }
        const rtt = ((now >>> 0) - msg.echoMs) >>> 0;
        this.setStatus({
          kind: "connected",
          server: msg.serverName, // the name the Mac sent sealed, not the Bonjour one
          player: msg.slot + 1,
          games: msg.games,
          rttMs: rtt < 2000 ? rtt : null,
          keyboard: msg.keyboard,
          shapes: msg.shapes,
          canShapes: msg.canShapes,
        });
        break;
      }
      case "full":
        this.welcomed = false;
        this.lastStatusAt = now; // the Mac is there, just busy: no new handshake for that
        this.setStatus({ kind: "full", server: key });
        break;
      case "keysAck": {
        if (msg.stream !== this.keyStream) break;
        const head = this.keyQueue[0];
        if (msg.seq !== 0) {
          this.keysAckedHere = true;
        } else if (head && head.seq !== 1 && !this.keysAckedHere) {
          // the Mac does not know this stream (it restarted, or forgot it): number the queue from 1 again
          this.keyQueue.forEach((k, i) => (k.seq = i + 1));
          this.keySeq = this.keyQueue.length;
          this.sendKeys();
          break;
        }
        let acked = false;
        while (this.keyQueue.length > 0 && seqUpTo(this.keyQueue[0].seq, msg.seq)) {
          this.keyQueue.shift();
          acked = true;
        }
        if (this.keyQueue.length === 0) this.keysMac = null;
        if (acked) this.sendKeys();
        break;
      }
      case "rumble":
        for (const l of this.rumbleListeners) l(msg.left, msg.right);
        break;
    }
  }

  // ---- timers ---------------------------------------------------------------------------
  private tick() {
    if (!this.running || !this.target) return;
    const now = this.now();
    this.dropStaleKeys(now);
    if (this.attempt) {
      const a = this.attempt;
      if (now - a.startedAt > PAIR_TIMEOUT_MS) this.endAttempt(a.hint ?? "noAnswer");
      else if (now - a.sentAt >= (a.hint ? WAITING_RETRY_MS : RETRY_MS)) this.sendPairStart();
    } else if (this.confirm) {
      if (now - this.confirm.startedAt > CONFIRM_TIMEOUT_MS) this.beginHandshake(); // tries the new key and the old one
      else if (now - this.confirm.sentAt >= RETRY_MS) this.sendConfirm();
    } else if (this.hs) {
      const hs = this.hs;
      if (hs.rejectedAt !== 0 && now - hs.rejectedAt > NOT_PAIRED_AFTER_MS && !this.waitingForPin) this.askPin("new");
      if (now - hs.sentAt >= (this.waitingForPin ? WAITING_RETRY_MS : RETRY_MS)) this.sendInit();
    } else if (this.ch) {
      // HELLO twice a second: on a lossy Wi-Fi one reply in ten is enough to stay connected
      if (now - this.lastHelloAt >= 500) this.sendHello();
      if (this.welcomed && now - this.lastStateAt >= 100) this.sendState();
      const head = this.keyQueue[0];
      if (head && this.welcomed && now - head.sentAt >= KEY_RESEND_MS) this.sendKeys();
      const statusSince = this.lastStatusAt !== 0 ? this.lastStatusAt : this.sessionAt;
      if (now - statusSince > LOST_AFTER_MS) {
        this.setStatus({ kind: "connecting", server: this.target.key });
        this.beginHandshake(); // the Mac has dropped this session by now
      }
    }
    const quietSince = this.lastHeardAt !== 0 ? this.lastHeardAt : this.targetSetAt;
    if (now - quietSince > RESOLVE_AFTER_MS) {
      // nothing heard: the Mac may have a new address, resolve it again (an attempt goes on there)
      const attempt = this.attempt;
      this.dropTarget(false);
      this.attempt = attempt;
      this.lastHeardAt = 0;
      this.connectToBest();
    }
  }

  // ---- sending in a session -------------------------------------------------------------
  private sayBye() {
    if (this.ch && this.target) this.opts.transport.send(this.ch.seal(innerBye()));
  }

  private sendHello() {
    if (!this.ch || !this.target) return;
    this.lastHelloAt = this.now();
    this.opts.transport.send(this.ch.seal(innerHello(this.lastHelloAt >>> 0, this.opts.playerName, this.opts.buttons ?? 0)));
  }

  private queueKey(key: number, mods: number, text: string) {
    if (this.keyQueue.length === 0) this.keysMac = this.sessionMac;
    const last = this.keyQueue[this.keyQueue.length - 1];
    // typing fast: plain text joins the newest event if that one has not left yet
    if (key === 0 && mods === 0 && last && last.sentAt === 0 && last.key === 0 && last.mods === 0 && fitsInOnePacket(last.text, text)) {
      last.text += text;
      return;
    }
    this.keySeq = (this.keySeq + 1) >>> 0;
    this.keyQueue.push({ seq: this.keySeq, key, mods, text, queuedAt: this.now(), sentAt: 0 });
    if (this.keyQueue.length === 1) this.sendKeys();
  }

  /** Sends the oldest unacknowledged event, sealed anew each time; the next goes once this one is acknowledged. */
  private sendKeys() {
    this.dropStaleKeys(this.now());
    const head = this.keyQueue[0];
    if (!head || !this.ch || !this.target || !this.welcomed) return;
    head.sentAt = this.now();
    this.opts.transport.send(this.ch.seal(innerKeys(this.keyStream, head.seq, head.key, head.mods, head.text)));
  }

  /** Events older than 10 s are dropped, never typed late. They are the front of the queue; the
   *  rest has never left the phone and goes on as a new stream, numbered from 1. */
  private dropStaleKeys(now: number) {
    let n = 0;
    while (n < this.keyQueue.length && now - this.keyQueue[n].queuedAt > KEY_STALE_MS) n++;
    if (n === 0) return;
    const rest = this.keyQueue.slice(n);
    const mac = this.keysMac;
    this.resetKeys();
    for (const k of rest) {
      this.keySeq = (this.keySeq + 1) >>> 0;
      this.keyQueue.push({ ...k, seq: this.keySeq, sentAt: 0 });
    }
    this.keysMac = rest.length > 0 ? mac : null;
  }

  /** A new stream: the Mac starts counting again when it sees it, and never goes back to the old one. */
  private resetKeys() {
    this.keyQueue = [];
    this.keyStream = this.running ? u32(this.opts.random) || 1 : 0; // stopped: start() picks one
    this.keySeq = 0;
    this.keysMac = null;
    this.keysAckedHere = false;
  }

  private sendState() {
    if (!this.ch || !this.target || !this.welcomed) return;
    this.seq = (this.seq + 1) >>> 0;
    this.opts.transport.send(this.ch.seal(innerState(this.seq, this.pad)));
    this.lastSent = this.pad;
    this.lastStateAt = this.now();
  }
}

/** "192.168.1.5", "192.168.1.5:47800", "mac.local:1234", "[fe80::1]:47800" or a bare IPv6 address. */
export function splitHostPort(value: string): [string, number] {
  const v = value.trim();
  const port = (s: string | undefined) => {
    const n = Number(s);
    return Number.isInteger(n) && n > 0 && n < 65536 ? n : BRIDGE_PORT;
  };
  const bracket = /^\[([^\]]+)\](?::(\d{1,5}))?$/.exec(v);
  if (bracket) return [bracket[1], port(bracket[2])];
  const parts = v.split(":");
  if (parts.length === 2) return [parts[0], port(parts[1])];
  return [v, BRIDGE_PORT];  // a name, an IPv4 address, or a bare IPv6 address
}
