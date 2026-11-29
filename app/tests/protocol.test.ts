// node --test tests/*.test.ts  (Node 22.18+/24 strips the types itself)
// The app's packets and cryptography must match ../../protocol-vectors.json byte for byte; the
// Mac bridge makes the same file (mac/protocol_test.go).
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import * as c from "../src/crypto.ts";
import * as p from "../src/protocol.ts";

type V = Record<string, any>;
const VEC: Record<string, V> = JSON.parse(readFileSync(new URL("../../protocol-vectors.json", import.meta.url), "utf8"));
const hex = (b: ArrayLike<number>) => Buffer.from(b as Uint8Array).toString("hex");
const bytes = (h: string) => Uint8Array.from(Buffer.from(h, "hex"));
const id = p.clientIdFromHex("1122334455667788")!; // the bridge reads it as the u64 0x8877665544332211

/** The same repeatable bytes as the Go side: SHA-512 of a label. */
const seeded = (label: string): c.Random => (n) => Uint8Array.from(createHash("sha512").update(label).digest().subarray(0, n));

test("SPAKE2 matches the bridge", () => {
  const v = VEC.spake2;
  const macId = bytes(v.mac_id);
  assert.equal(hex(c.pinScalarBytes(v.pin)), v.w);
  const phone = new c.PhonePairing(v.pin, id, seeded("vector x"));
  assert.equal(hex(phone.pA), v.pa);
  const mac = c.macPairing(v.pin, id, macId, phone.pA, seeded("vector y"));
  assert.equal(hex(mac.pB), v.pb);
  assert.equal(hex(mac.result.k), v.k);
  assert.equal(hex(mac.result.cA), v.ca);
  assert.equal(hex(mac.result.cB), v.cb);
  const r = phone.finish(macId, bytes(v.pb), bytes(v.cb));
  assert.ok(r && hex(r.k) === v.k && hex(r.cA) === v.ca);
  // a wrong PIN, another Mac, a broken reply: no key
  assert.equal(new c.PhonePairing("654321", id, seeded("vector x")).finish(macId, bytes(v.pb), bytes(v.cb)), null);
  assert.equal(phone.finish(new Uint8Array(16), bytes(v.pb), bytes(v.cb)), null);
  assert.equal(phone.finish(macId, new Uint8Array(32), bytes(v.cb)), null); // the identity point
  assert.equal(phone.finish(macId, new Uint8Array(32).fill(0xff), bytes(v.cb)), null); // not a point
});

test("SPAKE2 with random scalars agrees, and fresh attempts differ", () => {
  const rnd: c.Random = (n) => {
    const out = new Uint8Array(n);
    globalThis.crypto.getRandomValues(out);
    return out;
  };
  const macId = rnd(16);
  const a = new c.PhonePairing("000123", id, rnd);
  const b = new c.PhonePairing("000123", id, rnd);
  assert.notEqual(hex(a.pA), hex(b.pA));
  const mac = c.macPairing("000123", id, macId, a.pA, rnd);
  const r = a.finish(macId, mac.pB, mac.result.cB);
  assert.ok(r && hex(r.k) === hex(mac.result.k));
});

test("session keys and sealed packets match the bridge", () => {
  const v = VEC.session;
  const k = bytes(v.k);
  const macId = bytes(v.mac_id);
  const ep = c.sessionKeyPair(() => bytes(v.ep_secret));
  const em = c.sessionKeyPair(() => bytes(v.em_secret));
  assert.equal(hex(ep.pub), v.ep);
  assert.equal(hex(em.pub), v.em);
  const phone = c.deriveSession(k, ep.secret, em.pub, id, macId, ep.pub, em.pub, v.sid)!;
  const mac = c.deriveSession(k, em.secret, ep.pub, id, macId, ep.pub, em.pub, v.sid)!;
  assert.equal(hex(phone.pm), v.kpm);
  assert.equal(hex(phone.mp), v.kmp);
  assert.equal(hex(phone.tag), v.tag);
  assert.equal(hex(mac.tag), v.tag);
  assert.equal(c.deriveSession(k, ep.secret, new Uint8Array(32), id, macId, ep.pub, em.pub, v.sid), null);

  const sp = VEC.sealed_phone;
  const ch = new c.Channel(sp.sid, bytes(sp.key), bytes(VEC.sealed_mac.key));
  ch.seal(bytes(sp.inner));
  ch.seal(bytes(sp.inner));
  assert.equal(hex(ch.seal(bytes(sp.inner))), sp.hex); // counter 2
  const fromMac = bytes(VEC.sealed_mac.hex);
  assert.equal(hex(ch.open(fromMac)!), VEC.sealed_mac.inner);
  assert.equal(ch.open(fromMac), null, "a replay must not open");
  const forged = Uint8Array.from(fromMac);
  forged[forged.length - 1] ^= 1;
  assert.equal(new c.Channel(sp.sid, bytes(sp.key), bytes(VEC.sealed_mac.key)).open(forged), null);
  assert.equal(new c.Channel(sp.sid + 1, bytes(sp.key), bytes(VEC.sealed_mac.key)).open(fromMac), null, "another session");
  // the phone's own packet bounced back does not open on the phone: no reflection
  assert.equal(new c.Channel(sp.sid, bytes(sp.key), bytes(VEC.sealed_mac.key)).open(bytes(sp.hex)), null);
});

test("the replay window", () => {
  const w = new c.ReplayWindow();
  const take = (n: number) => {
    const x = BigInt(n);
    if (!w.fresh(x)) return false;
    w.take(x);
    return true;
  };
  assert.ok(take(0) && !take(0));
  assert.ok(take(5) && take(3) && !take(3) && take(4) && take(1));
  assert.ok(take(100) && !take(36) && take(37) && !take(37));
  assert.ok(take(1000) && !take(100) && take(999));
});

test("plain packets match the bridge", () => {
  const pa = bytes(VEC.pair_start.pa);
  assert.equal(hex(p.encodePairStart(id, pa, "Алиса")), VEC.pair_start.hex);
  assert.equal(hex(p.encodePairStart(id, pa, "я".repeat(50))), VEC.pair_start_long_name.hex);
  assert.equal(hex(p.encodePairConfirm(id, bytes(VEC.pair_confirm.ca), bytes(VEC.pair_confirm.ep))), VEC.pair_confirm.hex);
  assert.equal(hex(p.encodeSessionInit(id, bytes(VEC.session_init.ep))), VEC.session_init.hex);

  const reply = p.decodePlain(bytes(VEC.pair_reply.hex));
  assert.ok(reply?.kind === "pairReply");
  assert.equal(reply.client, "1122334455667788");
  assert.equal(reply.ref, p.refOf(pa));
  assert.equal(hex(reply.macId), VEC.pair_reply.mac_id);
  assert.equal(hex(reply.pB), VEC.pair_reply.pb);
  assert.equal(hex(reply.cB), VEC.pair_reply.cb);

  const acc = p.decodePlain(bytes(VEC.session_accept.hex));
  assert.ok(acc?.kind === "sessionAccept");
  assert.equal(acc.ref, p.refOf(bytes(VEC.session_init.ep)));
  assert.equal(hex(acc.eM), VEC.session_accept.em);
  assert.equal(acc.sid, VEC.session_accept.sid);
  assert.equal(hex(acc.tag), VEC.session_accept.tag);

  for (const [name, reason] of [["reject_not_paired", 1], ["reject_closed", 3], ["reject_too_many", 5], ["reject_no_session", 6]] as const) {
    const r = p.decodePlain(bytes(VEC[name].hex));
    assert.ok(r?.kind === "reject" && r.reason === reason, name);
  }
  const ns = p.decodePlain(bytes(VEC.reject_no_session.hex));
  assert.ok(ns?.kind === "reject" && ns.sid === VEC.reject_no_session.sid);
  const cl = p.decodePlain(bytes(VEC.reject_closed.hex));
  assert.ok(cl?.kind === "reject" && cl.ref === p.refOf(pa));

  assert.equal(p.decodePlain(Buffer.from("garbage")), null);
  assert.equal(p.decodePlain(bytes(VEC.pair_reply.hex).subarray(0, 50)), null);
  assert.equal(p.decodePlain(bytes(VEC.pad_full.hex)), null); // the game side is not for phones
  // every request is at least as big as its answer
  assert.ok(p.encodePairStart(id, pa, "").length >= bytes(VEC.pair_reply.hex).length);
  assert.ok(p.encodeSessionInit(id, pa).length >= bytes(VEC.session_accept.hex).length);
  assert.ok(p.encodePairConfirm(id, pa, pa).length >= bytes(VEC.session_accept.hex).length);
});

test("inner messages match the bridge", () => {
  assert.equal(hex(p.innerHello(77, "Алиса")), VEC.in_hello.hex);
  assert.equal(hex(p.innerHello(77, "Алиса", p.Buttons.letters)), VEC.in_hello_letters.hex);
  const pad: p.PadState = { buttons: 0x1401, lt: 10, rt: 250, lx: -32768, ly: 32767, rx: -1, ry: 1 };
  assert.equal(hex(p.innerState(99, pad)), VEC.in_state.hex);
  assert.equal(hex(p.innerBye()), VEC.in_bye.hex);
  const s = 0xa1b2c3d4;
  assert.equal(hex(p.innerKeys(s, 1, 0, 0, "Привет, мир")), VEC.in_keys_text.hex);
  assert.equal(hex(p.innerKeys(s, 2, p.Key.enter, 0, "")), VEC.in_keys_enter.hex);
  assert.equal(hex(p.innerKeys(s, 3, 0, p.Mod.command, "q")), VEC.in_keys_shortcut.hex);
  assert.equal(hex(p.innerKeys(s, 4, p.Key.tab, p.Mod.shift, "")), VEC.in_keys_shift_tab.hex);
  assert.equal(hex(p.innerKeys(s, 5, 0, 0, "я".repeat(120))), VEC.in_keys_long_text.hex); // cut to 200 bytes
  assert.equal(p.innerKeys(s, 1, 0, 0, "a").length, p.innerKeys(s, 1, 0, 0, "я".repeat(99)).length, "KEYS has one size");

  assert.deepEqual(p.decodeInner(bytes(VEC.in_status.hex)), {
    kind: "status", slot: 2, games: 1, echoMs: 0xdeadbeef, serverName: "Алиса’s MacBook", keyboard: false,
    shapes: false, canShapes: false,
  });
  assert.deepEqual(p.decodeInner(bytes(VEC.in_status_keyboard.hex)), {
    kind: "status", slot: 0, games: 1, echoMs: 7, serverName: "Mac", keyboard: true,
    shapes: false, canShapes: false,
  });
  assert.deepEqual(p.decodeInner(bytes(VEC.in_status_shapes.hex)), {
    kind: "status", slot: 1, games: 1, echoMs: 9, serverName: "Mac", keyboard: false,
    shapes: true, canShapes: true,
  });
  assert.deepEqual(p.decodeInner(bytes(VEC.in_full.hex)), { kind: "full" });
  assert.deepEqual(p.decodeInner(bytes(VEC.in_rumble.hex)), { kind: "rumble", slot: 3, left: 65535, right: 1 });
  assert.deepEqual(p.decodeInner(bytes(VEC.in_keys_ack.hex)), { kind: "keysAck", stream: s, seq: 3 });
  assert.equal(p.decodeInner(bytes(VEC.in_status.hex).subarray(0, 8)), null);
});

test("utf-8 helpers", () => {
  for (const s of ["", "abc", "Алиса", "😀 emoji", "日本語"]) {
    assert.equal(p.utf8Decode(p.utf8Encode(s)), s);
    assert.deepEqual(p.utf8Encode(s), [...Buffer.from(s, "utf8")]);
  }
  assert.equal(p.utf8Prefix("😀😀", 5).length, 4);
});

test("client id", () => {
  const fresh = p.newClientId((n) => Uint8Array.from(createHash("sha256").update("id").digest().subarray(0, n)));
  assert.equal(fresh.length, 8);
  assert.equal(p.clientIdToHex(p.clientIdFromHex(p.clientIdToHex(fresh))!), p.clientIdToHex(fresh));
  assert.equal(p.clientIdFromHex("xyz"), null);
  assert.notEqual(p.clientIdToHex(p.newClientId((n) => new Uint8Array(n))), "0000000000000000");
});
