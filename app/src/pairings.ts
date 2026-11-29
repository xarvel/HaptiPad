// This phone's identity for the Mac: its client id and the pairing key of every Mac it paired
// with, in the Keychain (iOS) or the Keystore (Android), this device only. On Android the
// expo-secure-store config plugin keeps them out of Auto Backup; on iPhone the Keychain may keep
// them after the app is deleted (a reinstall then still knows its Macs).
import * as SecureStore from "expo-secure-store";
import type { PairingStore } from "./bridgeClient";
import type { Random } from "./crypto";
import { bytesToHex, clientIdFromHex, hexToBytes, newClientId } from "./protocol";
import type { ClientId } from "./protocol";

const OPTS: SecureStore.SecureStoreOptions = { keychainAccessible: SecureStore.WHEN_UNLOCKED_THIS_DEVICE_ONLY };
const CLIENT_KEY = "haptipad.clientId";
const PAIRINGS_KEY = "haptipad.pairings.v2"; // one value, {macIdHex: keyHex}: written in one go

/** Reads a SecureStore value: null when there is none; throws only if it fails twice. */
async function read(key: string): Promise<string | null> {
  try {
    return await SecureStore.getItemAsync(key, OPTS);
  } catch {
    return await SecureStore.getItemAsync(key, OPTS); // a passing Keystore hiccup: once more
  }
}

async function write(key: string, value: string): Promise<boolean> {
  for (let i = 0; i < 2; i++) {
    try {
      await SecureStore.setItemAsync(key, value, OPTS);
      return true;
    } catch {
      // once more
    }
  }
  return false;
}

/** Keys in memory for the bridge client (it needs them at once), written through to SecureStore. */
export class SecurePairings implements PairingStore {
  private keys = new Map<string, Uint8Array>();
  private writing = Promise.resolve();
  /** The last write failed: the pairing holds for this run only. */
  failed = false;

  get(macId: string): Uint8Array | null {
    return this.keys.get(macId) ?? null;
  }

  put(macId: string, key: Uint8Array) {
    this.keys.set(macId, Uint8Array.from(key));
    const snapshot: Record<string, string> = {};
    for (const [mac, k] of this.keys) snapshot[mac] = bytesToHex(k);
    // writes in order, the newest map last
    this.writing = this.writing.then(async () => {
      this.failed = !(await write(PAIRINGS_KEY, JSON.stringify(snapshot)));
    });
  }

  /** Loads every stored key; a value that cannot be read leaves the map empty (those Macs pair again). */
  async load(): Promise<void> {
    let raw: string | null = null;
    try {
      raw = await read(PAIRINGS_KEY);
    } catch {
      return;
    }
    try {
      const all = JSON.parse(raw ?? "{}") as Record<string, string>;
      for (const [mac, hex] of Object.entries(all)) {
        if (/^[0-9a-f]{32}$/.test(mac) && /^[0-9a-f]{64}$/.test(hex)) this.keys.set(mac, hexToBytes(hex));
      }
    } catch {
      // damaged: pair again
    }
  }
}

/** The client id, made once from the system generator. A read error is not "none": it does not
 *  replace a stored id with a new one (that would make every Mac forget this phone). */
export async function loadClientId(random: Random): Promise<ClientId> {
  let stored: string | null;
  try {
    stored = await read(CLIENT_KEY);
  } catch {
    return newClientId(random); // this run only; the stored one is back next time
  }
  const id = stored ? clientIdFromHex(stored) : null;
  if (id) return id;
  const fresh = newClientId(random);
  await write(CLIENT_KEY, bytesToHex(fresh));
  return fresh;
}
