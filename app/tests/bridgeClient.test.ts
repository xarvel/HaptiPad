// The app's BridgeClient against the real Mac bridge (../mac, Go) and the real XInput DLL code
// (tests/xinput_harness, built with `make -C wine harness`): phone -> bridge -> game and back.
import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import type { ChildProcessWithoutNullStreams } from "node:child_process";
import dgram from "node:dgram";
import { existsSync, mkdtempSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createInterface } from "node:readline";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { randomBytes } from "node:crypto";
import { BridgeClient, splitHostPort } from "../src/bridgeClient.ts";
import type { Discovery, FoundService, PairingStore, Status, Transport } from "../src/bridgeClient.ts";
import { Btn, Key, Mod, clientIdFromHex } from "../src/protocol.ts";

const random = (n: number) => Uint8Array.from(randomBytes(n));

class MemoryPairings implements PairingStore {
  keys = new Map<string, Uint8Array>();
  get(mac: string) {
    return this.keys.get(mac) ?? null;
  }
  put(mac: string, key: Uint8Array) {
    this.keys.set(mac, key);
  }
}

const root = fileURLToPath(new URL("../../", import.meta.url));
const harnessPath = join(root, "tests", "xinput_harness");

// HAPTIPAD_BRIDGE may point at a built Mac bridge; otherwise it is built here once, which
// needs Go 1.24+ (`go` on PATH, or GO=/path/to/go).
function buildBridge(): string | null {
  if (process.env.HAPTIPAD_BRIDGE) return process.env.HAPTIPAD_BRIDGE;
  const out = join(mkdtempSync(join(tmpdir(), "haptipad-bridge-")), "haptipad");
  try {
    execFileSync(process.env.GO ?? "go", ["build", "-o", out, "."], {
      cwd: join(root, "mac"),
      env: { ...process.env, CGO_ENABLED: "0", GOTOOLCHAIN: "local", GOFLAGS: "-buildvcs=false" },
      stdio: ["ignore", "ignore", "inherit"],
    });
    return out;
  } catch {
    return null;
  }
}
const bridgeBin = buildBridge();
const noBridge = !bridgeBin && "needs Go to build the Mac bridge (or HAPTIPAD_BRIDGE=/path/to/haptipad)";

class NodeTransport implements Transport {
  sock = dgram.createSocket("udp4");
  target: { host: string; port: number } | null = null;
  listeners = new Set<(b: ArrayLike<number>) => void>();
  ready: Promise<void>;
  constructor() {
    this.ready = new Promise((resolve) => this.sock.once("listening", () => resolve()));
    this.sock.on("message", (m) => {
      for (const l of this.listeners) l(m);
    });
  }
  open() {
    this.sock.bind(0, "127.0.0.1");
  }
  async setTarget(host: string, port: number) {
    this.target = { host, port };
    return true;
  }
  send(data: Uint8Array) {
    if (!this.target) return false;
    this.sock.send(data, this.target.port, this.target.host);
    return true;
  }
  close() {
    this.sock.close();
  }
  onMessage(l: (b: ArrayLike<number>) => void) {
    this.listeners.add(l);
    return () => this.listeners.delete(l);
  }
}

/** Loses a share of the packets both ways, like a bad Wi-Fi; the same losses on every run. */
class LossyTransport extends NodeTransport {
  loss: number;
  private rnd = 12345;
  constructor(loss: number) {
    super();
    this.loss = loss;
  }
  private lose() {
    this.rnd = (this.rnd * 1103515245 + 12345) & 0x7fffffff;
    return this.rnd / 0x7fffffff < this.loss;
  }
  send(data: Uint8Array) {
    return this.lose() ? true : super.send(data);
  }
  onMessage(l: (b: ArrayLike<number>) => void) {
    return super.onMessage((b) => {
      if (!this.lose()) l(b);
    });
  }
}

class FixedDiscovery implements Discovery {
  services: FoundService[];
  listeners = new Set<(s: FoundService[]) => void>();
  constructor(services: FoundService[]) {
    this.services = services;
  }
  start() {
    setTimeout(() => {
      for (const l of this.listeners) l(this.services);
    }, 10);
  }
  stop() {}
  onServices(l: (s: FoundService[]) => void) {
    this.listeners.add(l);
    return () => this.listeners.delete(l);
  }
}

type Bridge = { proc: ChildProcessWithoutNullStreams; port: number; gamePort: number; pin: string; lines: string[]; home: string };

async function startBridge(pin: boolean, extra: string[] = [], reuse?: { home: string; port: number }): Promise<Bridge> {
  const home = reuse?.home ?? mkdtempSync(join(tmpdir(), "haptipad-test-"));
  const args = ["run", "--port", String(reuse?.port ?? 0), "--game-port", "0", "--no-bonjour", "--name", "TestMac", ...extra];
  if (!pin) args.push("--no-pin");
  const proc = spawn(bridgeBin!, args, { env: { ...process.env, HAPTIPAD_HOME: home } });
  const lines: string[] = [];
  const rl = createInterface({ input: proc.stdout });
  rl.on("line", (l) => lines.push(l));
  const deadline = Date.now() + 5000;
  while (Date.now() < deadline && !lines.some((l) => l.includes("Waiting for the phone"))) await sleep(20);
  const port = Number(/Address:\s+\S+:(\d+)/.exec(lines.join("\n"))?.[1]);
  const gamePort = Number(/Games:\s+127\.0\.0\.1:(\d+)/.exec(lines.join("\n"))?.[1]);
  const pinValue = (/PIN:\s+(\d{3} ?\d{3})/.exec(lines.join("\n"))?.[1] ?? "").replace(" ", "");
  assert.ok(port > 0 && gamePort > 0 && pinValue.length === 6, `bridge did not start: ${lines.join(" | ")}`);
  return { proc, port, gamePort, pin: pinValue, lines, home };
}

class Harness {
  proc: ChildProcessWithoutNullStreams;
  queue: string[] = [];
  waiters: Array<(l: string) => void> = [];
  constructor(gamePort: number) {
    this.proc = spawn(harnessPath, [], { env: { ...process.env, HAPTIPAD_PORT: String(gamePort), HAPTIPAD_TEST_EXE: "Game.exe" } });
    createInterface({ input: this.proc.stdout }).on("line", (l) => {
      const w = this.waiters.shift();
      if (w) w(l);
      else this.queue.push(l);
    });
  }
  call(cmd: string): Promise<Record<string, number>> {
    return new Promise((resolve) => {
      this.waiters.push((l) => resolve(JSON.parse(l)));
      this.proc.stdin.write(cmd + "\n");
    });
  }
  async until(cmd: string, ok: (r: Record<string, number>) => boolean, ms = 3000) {
    const deadline = Date.now() + ms;
    let last: Record<string, number> = {};
    while (Date.now() < deadline) {
      last = await this.call(cmd);
      if (ok(last)) return last;
      await sleep(20);
    }
    assert.fail(`${cmd}: ${JSON.stringify(last)}`);
  }
  stop() {
    this.proc.stdin.end("quit\n");
  }
}

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

async function waitStatus(client: BridgeClient, ok: (s: Status) => boolean, ms = 5000): Promise<Status> {
  const deadline = Date.now() + ms;
  while (Date.now() < deadline) {
    if (ok(client.status)) return client.status;
    await sleep(20);
  }
  assert.fail(`status ${JSON.stringify(client.status)}`);
}

/** A phone app; with autoPin it types that PIN whenever the Mac asks (the --no-pin bridges' 000000). */
function makeClient(port: number, opts: { autoPin?: string; pairings?: MemoryPairings; transport?: NodeTransport; id?: string } = {}) {
  const transport = opts.transport ?? new NodeTransport();
  const pairings = opts.pairings ?? new MemoryPairings();
  const discovery = new FixedDiscovery([{ name: "TestMac", host: "127.0.0.1", port }]);
  const client = new BridgeClient({
    clientId: clientIdFromHex(opts.id ?? "0102030405060708")!,
    playerName: "Pixel test",
    transport,
    discovery,
    pairings,
    random,
  });
  if (opts.autoPin) client.onNeedsPin(() => setTimeout(() => client.submitPin(opts.autoPin!), 10));
  return { client, transport, pairings };
}

test("splitHostPort", () => {
  assert.deepEqual(splitHostPort("192.168.1.5"), ["192.168.1.5", 47800]);
  assert.deepEqual(splitHostPort(" 192.168.1.5:1234 "), ["192.168.1.5", 1234]);
  assert.deepEqual(splitHostPort("mac.local:99999"), ["mac.local", 47800]);
  assert.deepEqual(splitHostPort("[fe80::1]:5000"), ["fe80::1", 5000]);
  assert.deepEqual(splitHostPort("fe80::1"), ["fe80::1", 47800]);
});

test("phone -> bridge -> DLL and rumble back", { skip: noBridge || (!existsSync(harnessPath) && "build tests/xinput_harness") }, async () => {
  const bridge = await startBridge(false);
  const harness = new Harness(bridge.gamePort);
  const { client, transport } = makeClient(bridge.port, { autoPin: bridge.pin });
  try {
    assert.equal((await harness.call("state 0")).rc, 1167);
    const rumbles: Array<[number, number]> = [];
    client.onRumble((l, r) => rumbles.push([l, r]));
    client.start();
    await transport.ready;
    const s = await waitStatus(client, (x) => x.kind === "connected" && x.games >= 1);
    assert.equal(s.kind === "connected" && s.player, 1);
    assert.equal(s.kind === "connected" && s.server, "TestMac");

    client.update({ buttons: Btn.a | Btn.dpadUp, lt: 0, rt: 200, lx: 12345, ly: -32768, rx: 0, ry: 32767 });
    const st = await harness.until("state 0", (r) => r.rc === 0 && r.buttons === (Btn.a | Btn.dpadUp));
    assert.deepEqual([st.rt, st.lx, st.ly, st.ry], [200, 12345, -32768, 32767]);

    assert.equal((await harness.call("vibrate 0 30000 1000")).rc, 0);
    const deadline = Date.now() + 2000;
    while (Date.now() < deadline && !rumbles.some(([l, r]) => l === 30000 && r === 1000)) await sleep(20);
    assert.ok(rumbles.some(([l, r]) => l === 30000 && r === 1000), JSON.stringify(rumbles));

    client.stop();
    await harness.until("state 0", (r) => r.rc === 1167);
  } finally {
    client.stop();
    transport.close();
    harness.stop();
    bridge.proc.kill();
  }
});

test("pairing with the PIN, then never again", { skip: noBridge }, async () => {
  let bridge = await startBridge(true);
  const { client, transport, pairings } = makeClient(bridge.port);
  const asked: string[] = [];
  client.onNeedsPin((_server, why) => asked.push(why));
  try {
    client.start();
    await transport.ready;
    await waitStatus(client, (x) => x.kind === "needsPin" && x.why === "new");
    const wrong = bridge.pin === "000000" ? "000001" : "000000";
    client.submitPin(wrong);
    await waitStatus(client, (x) => x.kind === "needsPin" && x.why === "wrong");
    client.submitPin(bridge.pin);
    await waitStatus(client, (x) => x.kind === "connected");
    assert.deepEqual(asked, ["new", "wrong"]);
    assert.equal(pairings.keys.size, 1, "the phone keeps one pairing key");

    // the Mac app restarts (same port, same config): the phone reconnects by itself, no PIN
    const { home, port } = bridge;
    bridge.proc.kill();
    await sleep(300);
    bridge = await startBridge(true, [], { home, port });
    const fresh = bridge;
    const deadline = Date.now() + 8000;
    while (Date.now() < deadline && !fresh.lines.some((l) => l.includes("Pixel test connected"))) await sleep(20);
    assert.ok(fresh.lines.some((l) => l.includes("Pixel test connected")), `the phone did not come back: ${fresh.lines.join(" | ")}`);
    await waitStatus(client, (x) => x.kind === "connected");
    assert.deepEqual(asked, ["new", "wrong"], "no PIN after a restart of the Mac app");
  } finally {
    client.stop();
    transport.close();
    bridge.proc.kill();
  }
});

test("a few lost seconds do not drop the connection; a long silence does", { skip: noBridge }, async () => {
  const bridge = await startBridge(false);
  const { client, transport } = makeClient(bridge.port, { autoPin: bridge.pin });
  const seen: string[] = [];
  client.onStatus((s) => seen.push(s.kind));
  try {
    client.start();
    await transport.ready;
    await waitStatus(client, (x) => x.kind === "connected");
    seen.length = 0;
    bridge.proc.kill("SIGSTOP");  // the bridge stops answering, like a burst of Wi-Fi loss
    await sleep(3500);
    bridge.proc.kill("SIGCONT");
    await sleep(800);
    assert.ok(seen.every((k) => k === "connected"), `a 3.5 s gap must stay connected: ${seen.join(",")}`);
    bridge.proc.kill("SIGSTOP");
    await sleep(6500);
    assert.equal(client.status.kind, "connecting");
    bridge.proc.kill("SIGCONT");
    await waitStatus(client, (x) => x.kind === "connected", 6000);
  } finally {
    bridge.proc.kill("SIGCONT");
    client.stop();
    transport.close();
    bridge.proc.kill();
  }
});

test("keyboard mode: every character arrives once and in order over a lossy Wi-Fi", { skip: noBridge }, async () => {
  const bridge = await startBridge(false, ["--print-keys"]);
  const transport = new LossyTransport(0.3);
  const { client } = makeClient(bridge.port, { autoPin: bridge.pin, transport, id: "0102030405060709" });
  try {
    client.start();
    await transport.ready;
    await waitStatus(client, (x) => x.kind === "connected", 10000);
    const words = ["Привет, ", "мир! ", "a", "b", "c", " 😀"];
    for (const w of words) client.typeText(w);
    client.pressKey(Key.enter);
    client.typeText("q", Mod.command);
    client.pressKey(Key.tab, Mod.shift);
    const deadline = Date.now() + 15000;
    while (Date.now() < deadline && client.pendingKeys > 0) await sleep(20);
    assert.equal(client.pendingKeys, 0, "the Mac did not acknowledge everything");
    await sleep(100);

    // plain text may arrive joined into fewer events; it must read the same, once, before the keys
    let text = "";
    const keys: string[] = [];
    for (const line of bridge.lines) {
      const ev = /⌨️\s+(.*)$/u.exec(line)?.[1];
      if (!ev) continue;
      const plain = /^text (".*")$/.exec(ev);
      if (plain && keys.length === 0) text += JSON.parse(plain[1]);
      else keys.push(ev);
    }
    assert.equal(text, words.join(""));
    assert.deepEqual(keys, ["key Enter", 'text "q"+cmd', "key Tab+shift"]);
  } finally {
    client.stop();
    transport.close();
    bridge.proc.kill();
  }
});
