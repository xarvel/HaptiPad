// Which face buttons the phone draws: shapes (✕○□△) or letters (A B X Y). Games see an Xbox-style
// controller in CrossOver (XInput) and, for Mac games, whatever OpenJoystickDriver can publish;
// "auto" draws what the Mac says the games see. Pure TypeScript, tested in tests/buttons.test.ts.

/** What the face buttons show: like the game, shapes or letters. */
export type ButtonsPref = "auto" | "shapes" | "letters";
export type FaceStyle = "shapes" | "letters";

/** The face buttons to draw: "auto" follows the games, letters until the Mac says shapes. */
export function faceStyle(pref: ButtonsPref, connected: boolean, gamesSeeShapes: boolean): FaceStyle {
  if (pref !== "auto") return pref;
  if (!connected) return "shapes"; // HaptiPad's own look until a Mac says what the games see
  return gamesSeeShapes ? "shapes" : "letters";
}

/** The byte HELLO carries for a preference (protocol Buttons). */
export function buttonsByte(pref: ButtonsPref): number {
  return pref === "shapes" ? 1 : pref === "letters" ? 2 : 0;
}

/** The phone asked for shapes, and the games still see letters: worth a word in settings. */
export function shapesNotShown(pref: ButtonsPref, connected: boolean, gamesSeeShapes: boolean): boolean {
  return pref === "shapes" && connected && !gamesSeeShapes;
}
