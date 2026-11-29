// Which face buttons the phone draws.
import assert from "node:assert/strict";
import test from "node:test";
import { buttonsByte, faceStyle, shapesNotShown } from "../src/buttons.ts";
import { Buttons } from "../src/protocol.ts";

test("like the game: letters unless the Mac says the games see shapes", () => {
  assert.equal(faceStyle("auto", false, false), "shapes", "no Mac yet: HaptiPad's own look");
  assert.equal(faceStyle("auto", true, false), "letters", "CrossOver games and the Xbox controller for Mac games");
  assert.equal(faceStyle("auto", true, true), "shapes", "a Mac that shows games a controller with shapes");
  assert.equal(faceStyle("shapes", true, false), "shapes", "a choice is a choice");
  assert.equal(faceStyle("letters", true, true), "letters");
  assert.equal(faceStyle("letters", false, false), "letters");
});

test("HELLO says what the phone asks for", () => {
  assert.equal(buttonsByte("auto"), Buttons.auto);
  assert.equal(buttonsByte("shapes"), Buttons.shapes);
  assert.equal(buttonsByte("letters"), Buttons.letters);
});

test("a word in settings only when shapes were asked for and the games see letters", () => {
  assert.equal(shapesNotShown("shapes", true, false), true);
  assert.equal(shapesNotShown("shapes", true, true), false);
  assert.equal(shapesNotShown("shapes", false, false), false, "not connected: nothing to say yet");
  assert.equal(shapesNotShown("auto", true, false), false);
  assert.equal(shapesNotShown("letters", true, false), false);
});
