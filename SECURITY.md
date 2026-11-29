# Security

HaptiPad lets a phone on the local network press buttons in your games and, in keyboard mode,
type on your Mac. A flaw in pairing or in the encrypted connection could let someone else on the
same Wi-Fi do the same, read what is typed, or crash HaptiPad. Reports of such flaws are welcome
and are handled in private first.

## Reporting a vulnerability

Use GitHub's private vulnerability reporting: the **Security** tab of
<https://github.com/xarvel/HaptiPad>, "Report a vulnerability". If that form is not available,
open an issue that says only that you have a security report and how to reach you; keep the
details out of the issue.

Please include the versions (the Mac menu → More shows HaptiPad's; the phone app's is in the App
Store or Google Play), macOS and the phone's system version, what an attacker needs (a place on
the same Wi-Fi, a paired phone, access to the Mac...) and how to reproduce it.
`~/Library/Logs/HaptiPad.log` holds the names of your phones and your Mac: mask them before
sending.

HaptiPad is a personal project without a security team. You should hear back within a week;
fixes go out as a new release, and the report is credited there unless you prefer not to be
named.

## What is in scope

- Pairing (SPAKE2 with a six-digit PIN) and the sessions after it: any way to pair without the
  PIN, to test PINs offline or faster than the three guesses per pairing window allow, to read
  or forge packets of a session, or to replay them.
- The bridge on UDP port 47800: anything a device on the network can do with packets beyond being
  ignored, such as crashing HaptiPad, growing its memory without bound, or amplifying traffic.
- Keyboard mode: anything that types on the Mac without a paired phone, or types other than what
  that phone sent.
- The CrossOver installer: anything that writes outside the bottles' DLL folders and their
  `user.reg`, or loses a bottle's original DLLs.
- The keys on the Mac (`config.json`) and on the phone (Keychain, Keystore).

[PROTOCOL.md](PROTOCOL.md) ("What it protects, and what not") lists what is out of scope by
design: a compromised Mac or phone, someone who has a copy of `config.json`, and flooding the
Wi-Fi.
