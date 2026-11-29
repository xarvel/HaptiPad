// Keyboard mode helpers without React Native imports, so they run under `node --test`.
import { MAX_KEY_TEXT, utf8Decode, utf8Encode, utf8Prefix } from "./protocol.ts";

/**
 * What changed in the text field: how many characters went away at the end and what was added.
 * Autocorrect replacing a word shows up as a few deletions and the new word. Characters are
 * code points, so an emoji is one Backspace on the Mac.
 */
export function textDiff(prev: string, next: string): { removed: number; added: string } {
  const a = Array.from(prev);
  const b = Array.from(next);
  let i = 0;
  while (i < a.length && i < b.length && a[i] === b[i]) i++;
  return { removed: a.length - i, added: b.slice(i).join("") };
}

/** Splits text into pieces one KEYS packet can carry, never cutting a character in half. */
export function splitKeyText(text: string): string[] {
  const out: string[] = [];
  let rest = text;
  while (rest.length > 0) {
    const piece = utf8Decode(utf8Prefix(rest, MAX_KEY_TEXT));
    if (piece.length === 0) break; // cannot happen: one character is at most 4 bytes
    out.push(piece);
    rest = rest.slice(piece.length);
  }
  return out;
}

/** Whether two plain-text events still fit in one packet. */
export function fitsInOnePacket(a: string, b: string): boolean {
  return utf8Encode(a + b).length <= MAX_KEY_TEXT;
}
