# HaptiPad

Your phone as a game controller for your Mac: Mac games from Steam for Mac, the App Store and
GOG, and Windows games running in CrossOver.

![HaptiPad on a phone: two sticks, a D-pad, the face buttons, the triggers and a touchpad, with a pulled L2 and a finger on the touchpad](docs/screenshots/hero.png)

The phone shows a full DualSense-style layout: two sticks with L3/R3, a D-pad, the four face
buttons, L1/R1, L2/R2, the touchpad, Create, Options and Home. Every press gets a haptic click
(Taptic Engine on iPhone, the vibration motor on Android), the triggers have a "break" click,
rumble from the game plays on the phone, and gyro aiming is there when you want it. Up to four
phones play as four players.

- **Mac games** see HaptiPad's own virtual DualSense, or an Xbox controller through
  [OpenJoystickDriver](https://github.com/OpenJoystickDriver/OpenJoystickDriver).
- **Windows games in CrossOver** see a wired Xbox 360 controller (XInput) through a small DLL
  that HaptiPad puts into your CrossOver bottles.
- **Keyboard mode** types on the Mac from the phone: Steam logins, chat, a character's name.

The phone and the Mac pair once with a six-digit PIN; after that every packet is encrypted and
authenticated. Nothing leaves your own devices: there are no servers, accounts or analytics.

## Shapes or letters

The phone draws the buttons the game shows: ✕ ○ □ △ for HaptiPad's own DualSense, A B X Y with
LB/LT/RB/RT and View for an Xbox controller and for Windows games. Or pick one yourself in
Settings → Buttons.

| ✕ ○ □ △ | A B X Y |
|:---:|:---:|
| ![The controller with PlayStation-style shapes on the face buttons](docs/screenshots/shapes.png) | ![The controller with Xbox-style letters A B X Y and LB/LT/RB/RT](docs/screenshots/letters.png) |

## Install

1. **Mac** (macOS 12 or later, Apple Silicon or Intel): download `HaptiPad-<version>.dmg` from
   [Releases](https://github.com/xarvel/HaptiPad/releases/latest), open it, drag HaptiPad to
   Applications and open it from there. A gamepad icon appears in the menu bar, and a window shows
   a PIN. The app and the disk image are signed with Developer ID and notarized by Apple; the same
   app also comes as `HaptiPad-<version>-mac.zip`.
2. **Phone:** HaptiPad for iPhone is on the [App Store](https://apps.apple.com/app/id6839230567);
   the Android app is not in Google Play yet, build it from `app/` (see Development).
3. Put the phone on the same Wi-Fi as the Mac, open HaptiPad, allow Local Network access (iOS),
   tap **⋯** below the Home button and enter the six digits. From then on the phone connects by
   itself.
4. Start a game. Mac games need nothing else. For Windows games, HaptiPad has already added itself
   to every CrossOver bottle; the menu shows "Game: …" once the game reads the controller, and
   the phone's light bar turns the player's colour.

macOS asks whether HaptiPad may use the local network: allow it, or the phone cannot connect.
On macOS 26 and later new menu bar icons stay hidden until you allow them in System Settings →
Menu Bar; the first window has a button that opens that page.

## Mac games

Mac games read controllers through Apple's GameController framework (or SDL), and macOS lets an
app publish a virtual controller only with an entitlement Apple grants on request, **HID Virtual
Device** (`com.apple.developer.hid.virtual.device`). The HaptiPad release has it, so HaptiPad
shows Mac games its own DualSense:

- each player gets a USB "DualSense Wireless Controller" (Sony 054C:0CE6) with the real report
  descriptor, so games show ✕ ○ □ △ and their PlayStation prompts;
- L1/R1, analog L2/R2, L3/R3, Options and Home work as on the real controller; Back on the phone
  (Create, or a click on the touchpad) arrives as Create, which is where GameController's
  extended profile and SDL read View/Back;
- rumble from the game plays on the phone (the left motor is the heavy one); the light bar and
  player LEDs a game sets are read but not shown on the phone yet;
- the gyro is silent and the accelerometer reads 1 g: the controller "lies on a table";
- while a Windows game in CrossOver reads the phone through HaptiPad's DLL there is no DualSense:
  Wine takes every HID gamepad of the Mac, and the game would see the phone twice, through the DLL
  and as a DualSense. It comes back a few seconds after that game closes. Launchers in the bottle
  (Steam, Ubisoft Connect, the Epic, EA, GOG and Battle.net apps) read XInput for their own menus
  too; they do not count, and while the DualSense is there they get the phone only as the DualSense;
- a player has one controller at a time: when the phone switches its buttons or reconnects, the
  new controller appears once the old one is gone (up to three seconds).

macOS may ask for **Input Monitoring** for HaptiPad: the menu then says so and opens the right
page in System Settings. Allow it and reconnect the phone.

**OpenJoystickDriver.** A phone set to *A B X Y* buttons gets an Xbox Wireless Controller from
the free OpenJoystickDriver (OJD, MPL-2.0) when it is installed, and so does every phone with a
HaptiPad build signed without the entitlement. Install OJD from its releases, open it (its
service lives in its menu bar app, which has to be running) and allow it Input Monitoring.
HaptiPad finds OJD by itself and runs `ojd virtual feed --as game-controller-compatible` for each
phone; the menu says "Mac games see an Xbox controller". If OJD's service does not answer,
HaptiPad opens OJD (at most once every 10 minutes) and shows what is wrong in the menu.

Games that read USB/HID devices themselves (IOHIDManager, old SDL2: some older Feral and Unity
ports, Super Meat Boy, Cuphead, see OJD's compatibility table) do not see OJD's controller.

**Cyberpunk 2077 for Mac** 2.3.1 shows controller prompts but, by the analysis of
[cyberpunk2077-mac-controller-fix](https://github.com/SL33PiNg/cyberpunk2077-mac-controller-fix),
may not react to any controller during play, a real one included: it handles GameController
events on the main queue and does not drain it while the game runs. That project's small library
(MIT) fixes it: `./build.sh`, then Steam → Cyberpunk 2077 → Properties → Launch Options
`DYLD_INSERT_LIBRARIES=$HOME/.local/lib/cp2077-padfix.dylib %command%`.

## Windows games in CrossOver

HaptiPad puts `haptipad_xinput.dll` (source in `wine/`) into every CrossOver bottle, new ones
included, as `xinput1_1` … `xinput1_4` and `xinput9_1_0`, and sets the DLL overrides through
CrossOver itself, so running games can stay open. If CrossOver rewrites a bottle on an update,
HaptiPad goes back into it. The bottle's own DLLs are kept as `*.haptipad-orig`, and a running
game keeps the DLL it has loaded. Where CrossOver is not found (it is looked for in
`/Applications` and `~/Applications`, or pass `--crossover`) or does not take the settings, they
are written into the bottle; the next start of the game picks them up.

Games that read controllers through Windows.Gaming.Input, GameInput or DirectInput instead of
XInput (Star Wars Outlaws, for one) never load the DLL. Wine shows them HaptiPad's DualSense like
any controller connected to the Mac, so with the release (signed with the HID Virtual Device
entitlement) they get the phone that way, with ✕ ○ □ △. Steam or another launcher running in the
same bottle does not take the DualSense away.

| DualSense on the phone | the Windows game sees |
|---|---|
| ✕ ○ □ △ | A B X Y |
| L1 R1 / L2 R2 | LB RB / LT RT (0–255) |
| L3 R3 | the stick clicks |
| Create, touchpad click | View (Back) |
| Options | Menu (Start) |
| Home | Guide |
| ⋯ (where Mute is) | the app's settings; never sent to the game |
| gyro | added to the right stick (Steam style), when it is on |

## The menu bar app

- at the top, what is going on: "Waiting for the phone", "Pixel is connected", "Game: …";
- **Pair a Phone…** shows a new PIN. A PIN works while its window is open and for five minutes
  after; three wrong guesses close the pairing, and the menu shows who tried and from where;
- **CrossOver Bottles**: a check mark means HaptiPad is in the bottle. Click a bottle to take
  HaptiPad out of it (it does not come back by itself) or to put it back;
- **Paired Phones**, each with **Forget This Phone**: a forgotten phone is disconnected at once
  and needs a new PIN;
- **Mac Games**: the virtual controller switch, OpenJoystickDriver's state, Input Monitoring;
- **Open at Login**; **More**: Forget All Phones, the log, the Mac's address for typing it in by
  hand; **Quit HaptiPad**.

The icon is an outlined gamepad with no phone, a filled one with a phone, and a triangle when
phones cannot connect (usually another copy of HaptiPad holds the port). Opening the app again
opens its menu. The log is `~/Library/Logs/HaptiPad.log`. The keys of paired phones are in
`~/Library/Application Support/HaptiPad/config.json` (readable by you only, excluded from Time
Machine).

The same from a terminal, without the icon:

```sh
HaptiPad.app/Contents/MacOS/haptipad bottles
HaptiPad.app/Contents/MacOS/haptipad install "Steam"    # the bottle with the game
HaptiPad.app/Contents/MacOS/haptipad uninstall "Steam"  # take it out; the app will not put it back
HaptiPad.app/Contents/MacOS/haptipad run                # the bridge in this terminal; prints a PIN, Enter for a new one
HaptiPad.app/Contents/MacOS/haptipad forget             # forget every phone (in the running app too)
```

## Keyboard mode

On the phone: **⋯** → **Keyboard**. What you type appears in the active window on the Mac right
away: a game, CrossOver, a browser. Autocorrect arrives as the right number of backspaces and the
new word, and pasting works.

- A row of keys on top: esc, tab, ← ↑ ↓ →, ⌫, ⏎ and the modifiers ⇧ ⌃ ⌥ ⌘. A modifier applies to
  the next key: ⌘ and then q is ⌘Q, ⇧ and then tab is ⇧Tab. Shortcuts work with other keyboard
  layouts too.
- Every key arrives once and in order, even when Wi-Fi drops packets: the phone resends until
  the Mac confirms. Whatever has not arrived within 10 seconds is dropped, never typed late.
- macOS takes keystrokes only from apps allowed under Accessibility. Until HaptiPad is, its menu
  has **Allow Typing from the Phone…**, which adds HaptiPad to that list and opens the settings,
  and the phone says that the Mac cannot type yet.

## Controls and feel

| Press a stick harder for L3/R3 | Four phones, four players | Pair once with a PIN |
|:---:|:---:|:---:|
| ![Both sticks held, the glow under them shows how hard they are pressed](docs/screenshots/sticks.png) | ![Player 4: a pink light bar and four player lights](docs/screenshots/coop.png) | ![Before pairing the phone asks for the PIN from the Mac](docs/screenshots/pairing.png) |

- The sticks float: the base appears under your thumb and follows it past the edge, with a click
  at the edge. The bottom corners and the strips outside the safe area never take a stick, since
  that is where your hands rest; a thumb that lands at a stick takes it from a resting hand.
- L3/R3: press the stick harder. iPhones since the 11 and Pixel phones have no force sensor, so
  HaptiPad reads the size of the touch (`majorRadius` on iOS, `getTouchMajor` on Android): a press
  counts when the touch quickly grows by 15, 30 or 55 % (Settings → Stick press: light, medium,
  firm), and the glow under the stick grows as you press. Tapping the stick and touching it again
  at once works too.
- The D-pad has eight directions and a detent click when the direction changes; you can slide
  across the face buttons.
- L2/R2: a touch is a full pull with a "break" click. Settings has analog triggers: slide your
  thumb down, with clicks of growing resistance.
- Clip-on triggers and buttons (the kind that clips onto the phone's edge and touches the screen
  with a conductive pad): Settings → Clip-on triggers and buttons, choose a controller button and
  press the clip-on key once. The phone remembers where the key lands, and a touch there is that
  button from then on, whatever is drawn underneath; a ring marks the spot. A key on L2/R2 is a
  full pull. Move the clip later and you choose the button again.
- The touchpad clicks as View, with a fine texture under a moving finger.
- Rumble: the left motor is a heavy low rumble, the right one a sharp buzz; Core Haptics
  intensity and sharpness on iPhone, amplitude on Android.
- Gyro aiming: off, always, or only while L2 is held; sensitivity and vertical invert.
- Buttons: *like the game*, *✕ ○ □ △* or *A B X Y*. "Like the game" draws what the game shows:
  shapes for HaptiPad's DualSense, letters (and LB/LT/RB/RT) for an Xbox controller and for
  Windows games. Shapes through OpenJoystickDriver need an OJD with its DualShock 4 profile
  (newer than 0.6.0-alpha.3); with an older one the Mac falls back to Xbox and tells the phone.

The apps speak English and Russian.

## Limitations

- Windows games: the DLL serves XInput, which almost every game with controller support reads.
  Games that read Windows.Gaming.Input, GameInput or DirectInput get the phone only as HaptiPad's
  DualSense, so only from a build with the HID Virtual Device entitlement. Steam Input does not
  see the DLL's controller.
- Mac games: only those that read controllers through GameController or SDL.
- A Mac game and a game in CrossOver that reads the DLL at the same time: HaptiPad's DualSense
  waits until the CrossOver game closes.
- Pairing protects the connection, not the devices: someone who gets a copy of `config.json` from
  the Mac can connect as that phone. [PROTOCOL.md](PROTOCOL.md) says what is and is not covered.

## How it works

```
phone (app/)  --UDP 47800-->  HaptiPad.app on the Mac  --UDP 127.0.0.1:47801-->  XInput DLL in the game (Wine)
              <--rumble----                             <--rumble---------------
                                       |
                                       +--IOHIDUserDevice-->  virtual DualSense  -->  Mac game (GameController, SDL)
                                       +--stdin/stdout----->  ojd virtual feed   -->  Mac game (Xbox controller)
```

- **app/**: the phone app in Expo (React Native) for iPhone and Android. Skia draws the controller;
  input, the protocol and the bridge client are plain TypeScript with tests. A small native module,
  `modules/haptipad-native` (Swift and Kotlin), does UDP, finding the Mac over Bonjour/NSD, the
  touch surface with touch sizes, Core Haptics and VibrationEffect.
- **mac/**: HaptiPad for Mac in Go, one binary without cgo: the bridge between the phones and the
  games, the virtual DualSense (`dualsense.go` has the bytes, `virtualpad.go` one device per player,
  `virtualhid_darwin.go` hands them to IOKit), the OpenJoystickDriver path (`native.go`), the DLL
  installer for CrossOver bottles, typing for keyboard mode and the menu bar icon. What the menu
  says is built as plain data in `tray.go` and tested; `tray_darwin.go` only turns it into an
  NSMenu. macOS is called through [purego](https://github.com/ebitengine/purego).
- **wine/**: the source of `haptipad_xinput.dll`; the x64 and x86 builds are in `mac/dlls/` and
  inside the app.
- **PROTOCOL.md** and **protocol-vectors.json**: the packet formats and the reference bytes that
  the bridge and the phone app are both tested against.

## Development

You need Go 1.26 or later, Node.js 24 with npm, and, for the DLL, mingw-w64.

```sh
make -C wine && make -C wine harness       # the DLLs (into mac/dlls) and a native build of the same code for the tests
cd mac && go test ./...                    # bridge, phone-to-DLL end to end, DualSense, installer, menu
cd mac && go run . --no-bonjour            # HaptiPad from source (the menu bar icon only on a Mac)
cd app && npm ci
cd app && node --test 'tests/*.test.ts'    # protocol, the client against the real bridge (needs Go), input
cd app && npx tsc --noEmit
cd app && node tools/preview/build.mjs     # PNG previews of the phone screen, no phone needed
cd app && python3 tools/store/make_screens.py --readme   # the pictures in this README (needs Pillow)
```

`mac/dlls/` holds what `make -C wine` builds; with Debian's mingw-w64 (GCC 14, binutils 2.44)
the result is byte for byte the same. The Mac code builds and its tests run on Linux too: macOS
is faked behind small interfaces, and `GOOS=darwin go vet ./...` checks the Mac-only files.
`haptipad run --print-keys` prints what the phone types instead of typing it.

The phone app: `cd app && npx expo run:ios --device` (Xcode, your own signing team) or
`npx expo run:android`. It needs a development build, not Expo Go, because of the native module.
`eas.json` has the profiles for EAS Build.

### Building and signing the Mac app

```sh
mac/package/build.sh     # mac/dist/HaptiPad.app (Apple Silicon + Intel) and its zip; runs on Linux too
mac/package/sign.sh "Developer ID Application: Your Name (TEAMID)" notary-profile   # on a Mac: sign, notarize, staple
mac/package/sign-yubikey.sh notary-key.json   # the same with a Developer ID key in a YubiKey, anywhere (rcodesign)
mac/package/make-dmg.py --app mac/dist/HaptiPad.app --out mac/dist/HaptiPad-<version>.dmg   # the installer image
```

`make-dmg.py` builds the disk image on Linux without `hdiutil`: an HFS+ volume with the app, a
link to Applications, a background with an arrow and the window layout, compressed into a UDIF
image. It needs `mkfs.hfsplus` (hfsprogs), `dmg` and `hfsplus` from
[mozilla/libdmg-hfsplus](https://github.com/mozilla/libdmg-hfsplus) (`MKFS_HFSPLUS`, `DMG_TOOL`,
`HFS_TOOL` point at them) and `pip install pillow ds_store mac_alias`. Sign, notarize and staple
the image after it: `rcodesign sign --smartcard-slot 9c X.dmg` and `rcodesign notary-submit
--api-key-file notary-key.json --wait --staple X.dmg`, or on a Mac `codesign --sign "Developer ID
Application: …" --timestamp X.dmg`, `xcrun notarytool submit X.dmg --keychain-profile
notary-profile --wait` and `xcrun stapler staple X.dmg`.

`build.sh` signs ad hoc only, which is fine on your own Mac. HaptiPad's own DualSense needs
Apple's HID Virtual Device entitlement in the signature, and that comes only with a provisioning
profile that grants it: see [mac/package/devid/README.md](mac/package/devid/README.md). Built
without one, HaptiPad works with OpenJoystickDriver for Mac games.

## Contributing and security

Issues and pull requests are welcome, see [CONTRIBUTING.md](CONTRIBUTING.md). Please report
security problems privately, as [SECURITY.md](SECURITY.md) describes.

## Support

HaptiPad is a personal project. If it is useful to you, you can support its development in
Bitcoin:

**BTC:** `bc1qcentspekpn7vjfcsdgw05vy33vxu3878tmkr84`

![BTC QR code](docs/support-bitcoin.png)

## License

HaptiPad is licensed under the [Apache License 2.0](LICENSE). Third-party code and its licenses:
[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

PlayStation, DualSense and DualShock are trademarks of Sony Interactive Entertainment, Xbox is a
trademark of Microsoft, and CrossOver is a trademark of CodeWeavers. HaptiPad is not affiliated
with or endorsed by any of them.
