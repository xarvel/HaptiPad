# App Review notes (App Store Connect → App Review Information → Notes)

Goes into `store.config.json` → `apple.review.notes` together with the contact once the
contact details are confirmed. Under 4000 characters.

---

HaptiPad is a game controller app with a companion Mac app: the phone sends button presses over the local network to HaptiPad for Mac, which shows Mac games a game controller and passes the buttons to Windows games running in CrossOver.

How to review:
1. On a Mac with macOS 12 or later, download HaptiPad for Mac from https://xarvel.github.io/apps/haptipad/HaptiPad-mac.zip (signed and notarized), unzip it and open HaptiPad. A gamepad icon appears in the menu bar, and a window shows a 6-digit PIN. (Later, for another phone: the menu bar icon → Pair a Phone… shows a new PIN.)
2. Connect the iPhone to the same Wi-Fi network as the Mac and open HaptiPad. Allow Local Network access when asked; the app finds the Mac by itself.
3. Tap ⋯ below the Home button on the phone's screen and enter the PIN; the sixth digit sends it. The phone then shows the Mac's name and the player number, and the Mac's menu shows the phone as connected. The connection is paired with that PIN and encrypted; the phone connects by itself from then on.
4. Every button press gives a haptic click. Settings (⋯) → Test haptics plays the rumble that games send.
5. Keyboard mode (⋯ → Keyboard) types on the Mac after HaptiPad is allowed in System Settings → Privacy & Security → Accessibility (the Mac menu item "Allow Typing from the Phone…" opens it).

A game is optional for the review: pairing, the connection status, haptics and keyboard mode work without one. Any Mac game that supports controllers reacts to the phone, no CrossOver needed: the Mac's menu → Mac Games shows that Mac games see the controller. If that menu asks for Input Monitoring, allow HaptiPad in System Settings → Privacy & Security → Input Monitoring and reconnect the phone. With CrossOver installed, any Windows game that supports controllers reacts to the phone as well.

No account or sign-in is needed. The app has no servers, collects no data and connects only to the user's own Mac on the local network.
