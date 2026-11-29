# HaptiPad wire protocol, version 2

Every packet is one UDP datagram. Integers are little-endian. Strings are UTF-8 with a one-byte
length prefix. Unknown packet types are ignored. `||` is concatenation; `x[0:8]` is the first 8
bytes of x.

```
phone app  --UDP 47800-->  bridge (HaptiPad.app on the Mac)  --UDP 127.0.0.1:47801-->  XInput DLL in each Wine process
           <--------------                                  <-------------------
           version 2: paired, encrypted                     version 1: plain, loopback only
```

The phone side is version 2: the phone and the Mac pair once with a PAKE (the PIN never leaves
either device and cannot be tested offline), keep a 32-byte pairing key on both sides, and seal
every packet of a connection with keys from a fresh X25519 exchange bound to that pairing key.
Anyone else on the same Wi-Fi can neither pose as a paired phone nor read what it sends. Packets
with another version on the phone port are ignored.

The game side (bridge <-> DLL on 127.0.0.1) is version 1, plain: it never leaves the Mac.

## Header (8 bytes, every packet)

| offset | type   | field                      |
|-------:|--------|----------------------------|
| 0      | 4 × u8 | magic `CPAD` (43 50 41 44) |
| 4      | u8     | version: 2 phone side, 1 game side |
| 5      | u8     | packet type                |
| 6      | u16    | flags, 0                   |

## Names and keys

| name | size | what |
|------|-----:|------|
| client id | 8 | random per phone app install (kept in the Keychain/Keystore with the keys); public |
| Mac id | 16 | random per Mac (config.json); public |
| PIN | 6 digits | fresh and random for every pairing window, shown only on the Mac; never logged |
| K | 32 | pairing key, made by SPAKE2, stored by both sides |
| eP, eM | 32 | X25519 public keys, fresh for every handshake |
| sid | u32 | session id, random, non-zero, unique on the Mac |
| ref | 8 | the first 8 bytes of the pA or eP an answer belongs to |

Randomness comes only from the system generator (`crypto/rand` on the Mac; `SecRandomCopyBytes` on
iOS and `SecureRandom` on Android through the app's native module). The phone checks it at start
and refuses to pair or connect if it is missing; there is no fallback.

## Pairing: SPAKE2 (RFC 9382)

Group edwards25519: base point P, cofactor h = 8, order L = 2^252 + 27742317777372353535851937790883648493.
M and N are the RFC 9382 edwards25519 points (iterated SHA-256 of "edwards25519 point generation
seed (M)" and "(N)"; `mac/pake_test.go` recomputes them):

```
M = d048032c6ea0b6d697ddc2e86bda85a33adac920f1bf18e1b0c6d166a5cecdaf
N = d3bfb518f44f3430f29d0c92af503865a1ed3281dc69b35dd868ba85f886c4ab
```

- w = SHA-512("HaptiPad v2 SPAKE2 w" || 0x00 || PIN as ASCII digits) read as a little-endian
  integer, mod L. No slow hash: nobody can test PINs offline against a SPAKE2 transcript, every
  guess costs one attempt against the Mac, and the Mac allows three per window.
- Identities: A = "HaptiPad phone" || client id, B = "HaptiPad Mac" || Mac id.
- Phone: x = 64 random bytes mod L, fresh for every attempt, pA = x·P + w·M. Mac: y likewise
  (fresh for every attempt), pB = y·P + w·N. Scalar multiplication is constant-time.
- A received point must be the canonical encoding of a point, and h·point must not be the
  identity. Then phone Z = h·x·(pB − w·N), Mac Z = h·y·(pA − w·M); Z must not be the identity.
- TT = len(A) || A || len(B) || B || len(pA) || pA || len(pB) || pB || len(Z) || Z || len(w) || w,
  each len an 8-byte little-endian count, points in their 32-byte encoding, w as 32 bytes LE.
- Ke || Ka = SHA-256(TT), 16 bytes each.
- KcA || KcB = HKDF-SHA256(salt = none, IKM = Ka, info = "ConfirmationKeysHaptiPad v2", 32 bytes).
- cA = HMAC-SHA256(KcA, TT), cB = HMAC-SHA256(KcB, TT).
- K = HKDF-SHA256(salt = none, IKM = Ke, info = "HaptiPad v2 pairing key", 32 bytes).

### 0x30 PAIR_START, phone → Mac, 112 bytes
| offset | type | field |
|-------:|------|-------|
| 8  | 8 bytes  | client id |
| 16 | 32 bytes | pA |
| 48 | u8 | name length (at most 60 bytes) |
| 49 | …  | phone name, for the Mac's menu and log; zero padding to 112 bytes |

The phone repeats it every 500 ms (every 2 s once a REJECT for it came), the same pA, until a
PAIR_REPLY for it, at most 10 s. One PIN entry is one attempt; the phone never starts another
attempt by itself, and the same PIN sent again within 3 s (a double tap) is the same attempt.

### 0x31 PAIR_REPLY, Mac → phone, 104 bytes
| offset | type | field |
|-------:|------|-------|
| 8  | 8 bytes  | client id |
| 16 | 8 bytes  | ref = pA[0:8] |
| 24 | 16 bytes | Mac id |
| 40 | 32 bytes | pB |
| 72 | 32 bytes | cB |

The Mac answers a repeated PAIR_START (same client id and pA) with the same reply and does not
count it again. The phone takes the first PAIR_REPLY whose ref matches the current attempt and
decides on it alone: if cB does not match, the PIN was wrong and the attempt is over. (Checking
further replies would let a fake Mac test many PINs against one pA.)

### 0x32 PAIR_CONFIRM, phone → Mac, 96 bytes
| 8  | 8 bytes  | client id |
| 16 | 32 bytes | cA |
| 48 | 32 bytes | eP for the first session; zero padding to 96 bytes |

After a matching cB the phone stores K under the Mac id (keeping the key it replaces, if any) and
repeats PAIR_CONFIRM every 500 ms until a SESSION_ACCEPT for this eP, at most 5 s; then it falls
back to SESSION_INIT and checks the SESSION_ACCEPT against both keys: the one that opens it is the
one the Mac kept (a lost PAIR_CONFIRM leaves the Mac with the old key), and the other is dropped. The Mac checks cA
(constant time) against the attempt of that client id. A wrong cA is ignored (it cannot help a
guesser, and answering it would let anyone cancel a real attempt). A right one stores K for that
phone, closes the pairing window, and is answered like a SESSION_INIT with this eP. Repeats get
the same SESSION_ACCEPT; the attempt is kept 30 s after its PAIR_REPLY.

### Pairing window and tries (Mac)

- The Mac takes PAIR_START only while its pairing window is open. The window opens with a fresh
  PIN when the user asks for it: "Pair a Phone…" in the menu, the welcome alert of the first
  launch, the start of `haptipad run` or Enter in its terminal. It stays open while the PIN is on
  screen and 5 minutes after (asking again while it is open shows the same PIN and adds 5
  minutes). It closes when a phone pairs, when the time is up, or after three tries.
- A try is a new attempt: a PAIR_START with a pA the Mac has not seen. It counts before any
  computation. A try not confirmed within 30 s puts a warning with the phone's name and address
  in the menu. The fourth PAIR_START of a window closes the window, discards its PIN, puts a
  warning in the menu and the log, and is answered REJECT 5.
- So someone on the network gets at most three guesses at a random six-digit PIN, and only while
  the user is pairing: 3 in 1 000 000. The PIN is not in the regular menu, only while pairing.
- `haptipad run --no-pin` (tests, development): PIN 000000 (still entered on the phone), the window
  never closes, no limit, the Mac does not type (`--print-keys` prints instead). Not in the app.

## Sessions

Every connection starts with a handshake. Both sides make a fresh X25519 key pair for it; a new
handshake (after REJECT 6, a timeout, a new address) always uses a new eP.

### 0x34 SESSION_INIT, phone → Mac, 96 bytes
| 8  | 8 bytes  | client id |
| 16 | 32 bytes | eP; zero padding to 96 bytes |

Repeated every 500 ms, the same eP, until a SESSION_ACCEPT for it. The Mac answers REJECT 1 (ref =
eP[0:8]) if it has no K for this client id.

### 0x35 SESSION_ACCEPT, Mac → phone, 92 bytes
| 8  | 8 bytes  | client id |
| 16 | 8 bytes  | ref = eP[0:8] |
| 24 | 16 bytes | Mac id |
| 40 | 32 bytes | eM |
| 72 | u32      | sid |
| 76 | 16 bytes | tag |

Both sides compute:

```
ss   = X25519(own secret, other public)            all-zero ss: abort
prk  = HKDF-Extract(salt = "HaptiPad v2 session", IKM = K || ss)
keys = HKDF-Expand(prk, info = client id || Mac id || eP || eM || sid as u32, 96 bytes)
kPM  = keys[0:32]    phone → Mac
kMP  = keys[32:64]   Mac → phone
tag  = HMAC-SHA256(keys[64:96], "HaptiPad v2 accept"), first 16 bytes
```

- The phone takes a SESSION_ACCEPT only while handshaking, only for its current eP (ref and the
  full key derivation), and only with a matching tag (constant time); it checks at most five a
  second and does not check the same failing packet twice. It looks up K by the Mac id. After the
  first good one it derives the keys once, wipes the eP secret and ignores every later
  SESSION_ACCEPT: one set of keys, one counter.
- SESSION_ACCEPTs for the current eP that no key of the phone opens (the Mac knows this phone, the
  phone has lost or replaced its key): after three of them, and 2 s into the handshake, the phone
  asks for a PIN.
- The Mac keeps an unconfirmed session 10 s, at most two per client id and 32 in all, and
  answers a repeated SESSION_INIT (same client id and eP) with the same SESSION_ACCEPT. A repeat
  never makes a new channel or resets one; a SESSION_INIT for the eP of a confirmed session is
  ignored. The first SEALED packet that opens under kPM confirms the session: it becomes the
  phone's session and replaces any older one for that client id.
- Session keys live in memory only.

### 0x40 SEALED, both ways
| offset | type | field |
|-------:|------|-------|
| 8  | u32 | sid |
| 12 | u64 | counter |
| 20 | …   | ciphertext |
| end − 16 | 16 bytes | Poly1305 tag |

- ChaCha20-Poly1305 (RFC 8439); key kPM from the phone, kMP from the Mac; nonce = 4 zero bytes ||
  counter as u64; associated data = bytes 0–19 (header, sid, counter).
- Each side counts its own packets from 0 within a session, one counter per channel, increased
  with every packet sealed; it never repeats.
- The receiver keeps the highest counter that opened and a window of 64 counters ending at it
  (the highest and the 63 below): a counter above the highest, or inside the window and not seen
  yet, is taken; the rest are dropped. The
  window moves only after the tag checks. The Mac follows a phone to a new address only on a
  packet that opened and raised the highest counter.
- The plaintext is one inner message: a type byte, then its body (below).

## Inner messages (inside SEALED)

### phone → Mac
| type | name | body |
|-----:|------|------|
| 0x01 | HELLO | u32 echo ms (phone clock, returned in STATUS), u8 name length, name; then u8 buttons the phone asks for: 0 like the game, 1 shapes (✕○□△), 2 letters (A B X Y), anything else (or no byte) counts as 0. Twice a second. |
| 0x02 | STATE | u32 sequence (wraps), u16 buttons (XInput bitmask, guide = 0x0400), u8 left trigger, u8 right trigger, i16 left X, i16 left Y (+ = up), i16 right X, i16 right Y. On every change and at least every 100 ms. Create and a touchpad click are both Back (0x0020); HaptiPad's own DualSense (`mac/virtualpad.go`) makes Back its Create. |
| 0x03 | BYE | empty |
| 0x04 | KEYS | u32 key stream, u32 sequence, u8 key, u8 modifiers, u8 text length (≤ 200), text; zero padding to 212 bytes, so the size does not tell what was typed |

### Mac → phone
| type | name | body |
|-----:|------|------|
| 0x81 | STATUS | u16 flags (bit 0: the Mac can type what keyboard mode sends; bit 1: games see this player's controller with shapes ✕○□△, otherwise letters A B X Y; bit 2: the Mac can show games a controller with shapes when the phone asks), u8 player slot 0–3, u8 games: game processes attached, plus 1 while Mac games see this player's virtual controller (`mac/native.go`, `mac/virtualpad.go`), u32 echo ms from the HELLO, u8 name length, Mac name. Answer to every HELLO. The phone shows this name, not the Bonjour one. |
| 0x82 | FULL | empty: all four player slots are busy |
| 0x83 | RUMBLE | u8 slot, u8 reserved, u16 left (low-frequency) motor, u16 right (high-frequency) motor. Repeated every 0.5 s while non-zero. |
| 0x84 | KEYS_ACK | u32 key stream, u32 the last sequence taken in it |

KEYS keys: 0 none, 1 Enter, 2 Esc, 3 Backspace, 4 Tab, 5 Space, 6 Delete, 7 ←, 8 →, 9 ↑, 10 ↓,
11 Home, 12 End, 13 PageUp, 14 PageDown, 21–32 F1–F12. Modifiers: 1 Shift, 2 Control, 4 Option,
8 Command. Text with Control, Option or Command and a single character is a shortcut (⌘ + «q» is
⌘Q, by key position, so Cyrillic letters work too).

Delivery is reliable and does not depend on the session: the Mac takes an event only when its
sequence is the last taken + 1 in that key stream and answers every KEYS with KEYS_ACK; the phone
resends its oldest unacknowledged event every 120 ms.

- The phone keeps the queue and the stream across reconnects to the same Mac; a new session with
  nothing in flight starts a new stream. The queue belongs to the Mac it was typed for (by Mac id):
  it is dropped when the phone turns to another Mac, so nothing is typed on a Mac it was not meant
  for.
- Events older than 10 s are dropped, in any state, and never typed late. They are the front of the
  queue; what is behind them has never been sent and goes on as a new stream, numbered from 1.
- A stream new to the Mac starts where the phone is: at 1 for a new stream, further on after the
  Mac app restarted (then an event whose acknowledgement was lost just before can be typed twice).
  The Mac remembers each phone's stream and last sequence for 60 s after the phone went away, and
  ignores streams that phone has already replaced. A KEYS_ACK of 0 for the current stream, before
  any other in the session, means the Mac does not know it: the phone numbers its queue from 1.

## 0x82 REJECT, Mac → phone, plain, 29 bytes

| offset | type | field |
|-------:|------|-------|
| 8  | 8 bytes | client id (0 for reason 6) |
| 16 | 8 bytes | ref: pA[0:8] (reasons 3, 5), eP[0:8] (reason 1), 0 (reason 6) |
| 24 | u8  | reason |
| 25 | u32 | sid (reason 6), else 0 |

| reason | answer to | meaning | the phone |
|-------:|-----------|---------|-----------|
| 1 | SESSION_INIT | this Mac does not know the phone | asks for the PIN |
| 3 | PAIR_START | the pairing window is closed (or the PIN is old) | "choose Pair a Phone… on the Mac" |
| 5 | PAIR_START | too many tries, the window closed | "choose Pair a Phone… on the Mac again" |
| 6 | SEALED | unknown sid: the Mac restarted or dropped the phone | handshake again |

REJECT is not authenticated. It only changes what the phone shows: it never ends an attempt or a
handshake early by itself, never deletes a key, and an authenticated answer overrides it. The phone
takes it only for the request it refers to (client id and ref), reasons 1 only while handshaking
(and shows it only if no SESSION_ACCEPT came within 2.5 s), 3 and 5 only while pairing (the attempt
still waits for its PAIR_REPLY until it times out), and 6 only for its current sid and only if
nothing sealed has opened for a second. The Mac sends at most one REJECT per address every 200 ms and answers repeats from
its caches at most five times a second per address; requests are padded to at least the size of
their answers, so the bridge cannot amplify a spoofed request.

## Timers

| who    | rule |
|--------|------|
| bridge | phone silent for 0.3 s → its input goes neutral, slot stays connected |
| bridge | phone silent for 5 s, or BYE → slot disconnected, session dropped |
| bridge | no GAME_RUMBLE refresh for 1.5 s → rumble 0 sent to the phone |
| phone  | no RUMBLE for 1.5 s → haptics off |
| phone  | no STATUS for 5 s → "connecting", new handshake |
| phone  | nothing at all from the Mac for 8 s, in any state → find the Mac again (Bonjour or the typed address), new handshake |
| phone  | PAIR_START unanswered for 10 s → "the Mac does not answer" (or what a REJECT said), the attempt is over |
| phone  | waiting for the user (a PIN on screen): SESSION_INIT and PAIR_START every 2 s instead of 500 ms |

## What it protects, and what not

- Someone who only listens learns nothing about the PIN or K, cannot read what is typed (its size
  is padded), and cannot replay or forge packets. Every session has its own X25519 keys, so a K that
  leaks later does not open recorded sessions. Timing is visible: when someone types, not what.
- Someone who can send packets gets at most three PIN guesses per pairing window, and can delay or
  block connections (as anyone on a Wi-Fi can by flooding it). A phone paired with two Macs could
  be steered to the other one by someone who controls that other Mac; the phone shows the name the
  Mac sends sealed.
- Not covered: a compromised Mac or phone. The Mac keeps K in `config.json` (mode 0600, the folder
  excluded from Time Machine) in `~/Library/Application Support/HaptiPad`. A copy of that file
  lets someone in the same network connect as that phone or pose as the Mac to it. "Forget" on the
  Mac revokes the phone's access to the Mac; the phone stops trusting the old key when it pairs
  with that Mac again (the new K replaces it). The phone keeps K and its client id in the Keychain
  (iOS) or the Keystore (Android), this device only, out of Android backups.

## Game DLL ↔ bridge (version 1, 127.0.0.1:47801, plain)

### 0x10 ATTACH, DLL → bridge, once a second
| 8  | u32 | Windows process id |
| 12 | u8  | name length |
| 13 | …   | exe file name |

### 0x11 GAME_RUMBLE, DLL → bridge; on change and every 0.5 s while non-zero
| 8  | u8  | slot |
| 9  | u8  | reserved |
| 10 | u16 | left motor |
| 12 | u16 | right motor |

### 0x20 PAD, bridge → DLL (26 bytes)
Sent on every phone STATE, as a full refresh of all four slots every 250 ms, and right after a new
ATTACH. A program the bridge takes for a launcher by its exe name (Steam, Ubisoft Connect and the
like, `mac/launchers.go`) gets a slot as not connected while games can see that player's virtual
controller (HaptiPad's DualSense or OpenJoystickDriver's): Wine already shows it that controller.

| offset | type | field |
|-------:|------|-------|
| 8  | u8  | slot 0–3 |
| 9  | u8  | connected 0/1 |
| 10 | u16 | buttons |
| 12 | u8  | left trigger |
| 13 | u8  | right trigger |
| 14 | i16 | left X |
| 16 | i16 | left Y |
| 18 | i16 | right X |
| 20 | i16 | right Y |
| 22 | u32 | sequence |

| who    | rule |
|--------|------|
| bridge | DLL silent for 3 s → game detached, its rumble stopped |
| DLL    | no PAD for 1.5 s → every slot reports ERROR_DEVICE_NOT_CONNECTED |
