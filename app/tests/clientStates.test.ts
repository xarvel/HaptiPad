// The phone's state machine against a scripted Mac (no network, a clock the test moves): what it
// takes from whom and when. The real bridge is in bridgeClient.test.ts; this one forges packets.
import assert from "node:assert/strict";
import { randomBytes } from "node:crypto";
import { test } from "node:test";
import { BridgeClient } from "../src/bridgeClient.ts";
import type { Discovery, FoundService, PairingStore, Status, Transport } from "../src/bridgeClient.ts";
import * as c from "../src/crypto.ts";
import { bytesToHex, clientIdFromHex } from "../src/protocol.ts";

const random: c.Random = (n) => Uint8Array.from(randomBytes(n));
const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));
const CLIENT = clientIdFromHex("0102030405060708")!;
const PIN = "246810";

function header(type: number): number[] {
  return [0x43, 0x50, 0x41, 0x44, 2, type, 0, 0];
}
const u32 = (v: number) => [v & 0xff, (v >>> 8) & 0xff, (v >>> 16) & 0xff, (v >>> 24) & 0xff];
const bytes = (...parts: Array<ArrayLike<number> | number[]>) => {
  const out: number[] = [];
  for (const p of parts) for (let i = 0; i < p.length; i++) out.push(p[i]);
  return Uint8Array.from(out);
};

/** A Mac that speaks protocol v2 from a script, one session at a time. */
class FakeMac implements Transport, Discovery {
  macId = random(16);
  keys = new Map<string, Uint8Array>(); // client hex -> K
  listeners = new Set<(b: ArrayLike<number>) => void>();
  serviceListeners = new Set<(s: FoundService[]) => void>();
  ch: c.Channel | null = null;
  sid = 0;
  accept: Uint8Array | null = null;
  inners: number[] = []; // types of the sealed messages the phone sent
  counters: bigint[] = [];
  sentInits = 0;
  sentConfirms = 0;
  // what the script does
  answerHello: "status" | "full" | "none" = "status";
  forgeFirstReply = false;
  duplicateAccept = false;
  dropConfirms = false; // every PAIR_CONFIRM lost: the Mac keeps the key it had
  rejectStarts = 0; // answer PAIR_START with REJECT <n> (and nothing else) when set
  keysTyped: string[] = [];

  open() {}
  close() {}
  stop() {}
  start() {
    setTimeout(() => {
      for (const l of this.serviceListeners) l([{ name: "Fake", host: "fake", port: 1 }]);
    }, 1);
  }
  onServices(l: (s: FoundService[]) => void) {
    this.serviceListeners.add(l);
    return () => this.serviceListeners.delete(l);
  }
  async setTarget() {
    return true;
  }
  onMessage(l: (b: ArrayLike<number>) => void) {
    this.listeners.add(l);
    return () => this.listeners.delete(l);
  }
  deliver(b: Uint8Array) {
    setTimeout(() => {
      for (const l of this.listeners) l(b);
    }, 1);
  }

  send(d: Uint8Array): boolean {
    const type = d[5];
    const client = d.subarray(8, 16);
    if (type === 0x30) this.onPairStart(client, d.subarray(16, 48));
    else if (type === 0x32) this.onConfirm(client, d.subarray(16, 48), d.subarray(48, 80));
    else if (type === 0x34) this.onInit(client, d.subarray(16, 48));
    else if (type === 0x40) this.onSealed(d);
    return true;
  }

  private pending: { client: Uint8Array; pA: Uint8Array; result: c.PairResult } | null = null;
  pairStarts = 0;
  replyNow(): void {
    // the real Mac's PAIR_REPLY for the last PAIR_START (after a forged REJECT, say)
    this.rejectStarts = 0;
  }

  private onPairStart(client: Uint8Array, pA: Uint8Array) {
    this.pairStarts++;
    if (this.rejectStarts) {
      this.deliver(this.reject(client, pA.subarray(0, 8), this.rejectStarts));
      return;
    }
    const { pB, result } = c.macPairing(PIN, client, this.macId, pA, random);
    this.pending = { client, pA, result };
    const reply = (cB: Uint8Array) => bytes(header(0x31), client, pA.subarray(0, 8), this.macId, pB, cB);
    if (this.forgeFirstReply) this.deliver(reply(random(32))); // someone else's answer first
    this.deliver(reply(result.cB));
  }

  private onConfirm(client: Uint8Array, cA: Uint8Array, eP: Uint8Array) {
    this.sentConfirms++;
    if (this.dropConfirms) return;
    const p = this.pending;
    if (!p || !c.sameBytes(p.result.cA, cA)) return;
    this.keys.set(bytesToHex(client), p.result.k);
    this.onInit(client, eP);
  }

  private onInit(client: Uint8Array, eP: Uint8Array) {
    this.sentInits++;
    const k = this.keys.get(bytesToHex(client));
    if (!k) {
      this.deliver(this.reject(client, eP.subarray(0, 8), 1));
      return;
    }
    const em = c.sessionKeyPair(random);
    this.sid = (this.sid + 1) >>> 0;
    const keys = c.deriveSession(k, em.secret, eP, client, this.macId, eP, em.pub, this.sid)!;
    this.ch = new c.Channel(this.sid, keys.mp, keys.pm);
    this.accept = bytes(header(0x35), client, eP.subarray(0, 8), this.macId, em.pub, u32(this.sid), keys.tag);
    this.deliver(this.accept);
    if (this.duplicateAccept) this.deliver(this.accept);
  }

  reject(client: ArrayLike<number>, ref: ArrayLike<number>, reason: number, sid = 0): Uint8Array {
    return bytes(header(0x82), client, ref, [reason], u32(sid));
  }

  private onSealed(d: Uint8Array) {
    if (!this.ch) return;
    let ctr = 0n;
    for (let i = 19; i >= 12; i--) ctr = (ctr << 8n) | BigInt(d[i]);
    const inner = this.ch.open(d);
    if (!inner) return;
    this.counters.push(ctr);
    this.inners.push(inner[0]);
    if (inner[0] === 0x04) {
      const n = inner[11];
      this.keysTyped.push(Buffer.from(inner.subarray(12, 12 + n)).toString("utf8"));
      this.deliver(this.ch.seal(bytes([0x84], inner.subarray(1, 5), inner.subarray(5, 9)))); // KEYS_ACK
    }
    if (inner[0] === 0x01 && this.answerHello === "status") {
      this.deliver(this.ch.seal(bytes([0x81], [0, 0], [0, 0], inner.subarray(1, 5), [4], [0x46, 0x61, 0x6b, 0x65]))); // "Fake"
    } else if (inner[0] === 0x01 && this.answerHello === "full") {
      this.deliver(this.ch.seal(Uint8Array.of(0x82)));
    }
  }
}

class MemoryPairings implements PairingStore {
  keys = new Map<string, Uint8Array>();
  get(mac: string) {
    return this.keys.get(mac) ?? null;
  }
  put(mac: string, key: Uint8Array) {
    this.keys.set(mac, key);
  }
}

/** Real time plus jumps the test makes (clock.t += …). */
function setup() {
  const clock = { t: 0 };
  const mac = new FakeMac();
  const pairings = new MemoryPairings();
  const client = new BridgeClient({
    clientId: CLIENT, playerName: "Test", transport: mac, discovery: mac, pairings, random, now: () => Date.now() + clock.t,
  });
  return { mac, client, pairings, clock };
}

async function until(client: BridgeClient, ok: (s: Status) => boolean, ms = 6000): Promise<void> {
  const deadline = Date.now() + ms;
  while (Date.now() < deadline) {
    if (ok(client.status)) return;
    await sleep(10);
  }
  assert.fail(`status ${JSON.stringify(client.status)}`);
}

async function pairAndConnect(t: ReturnType<typeof setup>) {
  t.client.onNeedsPin(() => setTimeout(() => t.client.submitPin(PIN), 1));
  t.client.start();
  await until(t.client, (s) => s.kind === "connected");
}

test("pairs, then a forged REJECT does not break the session", async () => {
  const t = setup();
  try {
    await pairAndConnect(t);
    assert.equal(t.pairings.keys.size, 1);
    const any8 = random(8);
    for (const reason of [1, 3, 5]) t.mac.deliver(t.mac.reject(CLIENT, any8, reason));
    t.mac.deliver(t.mac.reject(new Uint8Array(8), new Uint8Array(8), 6, t.mac.sid)); // right sid, but packets keep opening
    await sleep(100);
    assert.equal(t.client.status.kind, "connected");
  } finally {
    t.client.stop();
  }
});

test("a repeated SESSION_ACCEPT does not start the counter again", async () => {
  const t = setup();
  t.mac.duplicateAccept = true;
  try {
    await pairAndConnect(t);
    t.client.update({ buttons: 1, lt: 0, rt: 0, lx: 0, ly: 0, rx: 0, ry: 0 });
    t.client.update({ buttons: 2, lt: 0, rt: 0, lx: 0, ly: 0, rx: 0, ry: 0 });
    await sleep(100);
    const seen = new Set(t.mac.counters.map(String));
    assert.equal(seen.size, t.mac.counters.length, `a counter came twice: ${t.mac.counters.join(",")}`);
  } finally {
    t.client.stop();
  }
});

test("the first PAIR_REPLY decides: a forged one ends the attempt, the real one after it is not taken", async () => {
  const t = setup();
  t.mac.forgeFirstReply = true;
  const why: string[] = [];
  t.client.onNeedsPin((_s, w) => why.push(w));
  try {
    t.client.start();
    await until(t.client, (s) => s.kind === "needsPin");
    t.client.submitPin(PIN);
    await until(t.client, (s) => s.kind === "needsPin" && s.why === "wrong");
    await sleep(100);
    assert.equal(t.mac.sentConfirms, 0, "the phone confirmed after a reply it had already judged");
    assert.equal(t.pairings.keys.size, 0);
    assert.deepEqual(why, ["new", "wrong"]);
  } finally {
    t.client.stop();
  }
});

test("a full Mac keeps the phone waiting, without new handshakes", async () => {
  const t = setup();
  try {
    await pairAndConnect(t);
    t.mac.answerHello = "full";
    t.clock.t += 6000; // past LOST_AFTER_MS: a STATUS-less session would start over
    await until(t.client, (s) => s.kind === "connecting" || s.kind === "full");
    const inits = t.mac.sentInits;
    for (let i = 0; i < 5; i++) {
      t.clock.t += 2000;
      await sleep(80);
    }
    assert.equal(t.client.status.kind, "full");
    assert.ok(t.mac.sentInits - inits <= 1, `${t.mac.sentInits - inits} handshakes while the Mac was full`);
    t.mac.answerHello = "status";
    for (let i = 0; i < 20 && t.client.status.kind !== "connected"; i++) {
      t.clock.t += 600; // the next HELLO
      await sleep(80);
    }
    assert.equal(t.client.status.kind, "connected", "a free place must let the phone in");
  } finally {
    t.client.stop();
  }
});

test("an unknown session gets a new handshake and the same key", async () => {
  const t = setup();
  try {
    await pairAndConnect(t);
    const before = t.mac.sid;
    t.mac.ch = null; // the Mac restarted: it opens nothing of the old session
    t.clock.t += 1500; // nothing opened for a second
    await sleep(80);
    t.mac.deliver(t.mac.reject(new Uint8Array(8), new Uint8Array(8), 6, before));
    await until(t.client, (s) => s.kind === "connected" && t.mac.sid > before);
    assert.equal(t.pairings.keys.size, 1, "no new pairing for a new session");
  } finally {
    t.client.stop();
  }
});

test("REJECTs for another phone or another request are ignored", async () => {
  const t = setup();
  try {
    t.client.start();
    await until(t.client, (s) => s.kind === "needsPin"); // REJECT 1 for its own eP
    t.client.submitPin(PIN);
    // while pairing: a "too many" for another client and one for another pA change nothing
    t.mac.deliver(t.mac.reject(random(8), random(8), 5));
    t.mac.deliver(t.mac.reject(CLIENT, random(8), 5));
    await until(t.client, (s) => s.kind === "connected");
  } finally {
    t.client.stop();
  }
});

test("re-pairing whose PAIR_CONFIRMs are all lost: the phone goes on with the key the Mac kept", async () => {
  const t = setup();
  try {
    await pairAndConnect(t);
    const mac = bytesToHex(t.mac.macId);
    const oldK = Uint8Array.from(t.pairings.get(mac)!);
    t.mac.dropConfirms = true;
    t.client.submitPin(PIN); // again, say from Settings
    await until(t.client, (s) => s.kind === "connected", 12000); // via the handshake after CONFIRM_TIMEOUT_MS
    assert.ok(c.sameBytes(t.pairings.get(mac)!, oldK), "the phone must go back to the Mac's key");
  } finally {
    t.client.stop();
  }
});

test("a Mac that knows the phone by a key the phone lacks: the phone asks for a new PIN", async () => {
  const t = setup();
  t.mac.keys.set(bytesToHex(CLIENT), random(32)); // paired once; the phone has lost its key since
  const why: string[] = [];
  t.client.onNeedsPin((_s, w) => why.push(w));
  try {
    t.client.start();
    await until(t.client, (s) => s.kind === "needsPin" && s.why === "stale", 8000);
  } finally {
    t.client.stop();
  }
});

test("REJECT 3 and 5 change what is shown, the attempt still takes the real PAIR_REPLY", async () => {
  for (const reason of [3, 5]) {
    const t = setup();
    try {
      t.client.start();
      await until(t.client, (s) => s.kind === "needsPin");
      t.mac.rejectStarts = reason;
      t.client.submitPin(PIN);
      await until(t.client, (s) => s.kind === "needsPin" && s.why === (reason === 5 ? "tooMany" : "closed"));
      t.mac.replyNow(); // the real Mac answers the repeated PAIR_START
      await until(t.client, (s) => s.kind === "connected", 8000);
    } finally {
      t.client.stop();
    }
  }
});

test("the same PIN sent twice is one attempt", async () => {
  const t = setup();
  try {
    t.client.start();
    await until(t.client, (s) => s.kind === "needsPin");
    t.mac.rejectStarts = 3; // keep the attempt open, so the second submit finds it
    t.client.submitPin(PIN);
    t.client.submitPin(PIN); // a double tap, or Enter after the sixth digit
    await sleep(50);
    const starts = t.mac.pairStarts;
    t.client.submitPin(PIN);
    await sleep(50);
    assert.equal(t.mac.pairStarts, starts, "a repeat of the same PIN made a new attempt");
  } finally {
    t.client.stop();
  }
});

test("keys: events older than 10 s are dropped, the fresher ones are typed", async () => {
  const t = setup();
  try {
    await pairAndConnect(t);
    t.mac.answerHello = "none";
    t.mac.ch = null; // the Mac goes quiet
    t.client.typeText("old");
    t.clock.t += 11000;
    await sleep(80);
    t.client.typeText("new");
    t.mac.answerHello = "status";
    t.mac.ch = null;
    // the Mac comes back: a new session
    t.clock.t += 6000;
    await until(t.client, (s) => s.kind === "connected", 8000);
    await sleep(200);
    assert.deepEqual(t.mac.keysTyped, ["new"], `typed: ${JSON.stringify(t.mac.keysTyped)}`);
  } finally {
    t.client.stop();
  }
});
