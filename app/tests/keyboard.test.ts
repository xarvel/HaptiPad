// Keyboard mode helpers: turning edits of the text field into keys for the Mac.
import assert from "node:assert/strict";
import { test } from "node:test";
import { fitsInOnePacket, splitKeyText, textDiff } from "../src/keyboard.ts";
import { MAX_KEY_TEXT, utf8Encode } from "../src/protocol.ts";

test("typing, deleting and autocorrect become backspaces and text", () => {
  assert.deepEqual(textDiff("", "h"), { removed: 0, added: "h" });
  assert.deepEqual(textDiff("hel", "hello"), { removed: 0, added: "lo" });
  assert.deepEqual(textDiff("hello", "hell"), { removed: 1, added: "" });
  assert.deepEqual(textDiff("teh ", "the "), { removed: 3, added: "he " }); // autocorrect
  assert.deepEqual(textDiff("ok 😀", "ok "), { removed: 1, added: "" }); // an emoji is one Backspace
  assert.deepEqual(textDiff("Привет", "Привет, мир"), { removed: 0, added: ", мир" });
  assert.deepEqual(textDiff("abc", ""), { removed: 3, added: "" });
  assert.deepEqual(textDiff("same", "same"), { removed: 0, added: "" });
});

test("long pastes are split into packets without cutting characters", () => {
  const text = "я".repeat(150) + "😀".repeat(80) + "abc";
  const pieces = splitKeyText(text);
  assert.equal(pieces.join(""), text);
  for (const piece of pieces) assert.ok(utf8Encode(piece).length <= MAX_KEY_TEXT);
  assert.deepEqual(splitKeyText(""), []);
  assert.deepEqual(splitKeyText("hi"), ["hi"]);
  assert.ok(fitsInOnePacket("a".repeat(100), "b".repeat(100)));
  assert.ok(!fitsInOnePacket("a".repeat(100), "я".repeat(51)));
});
