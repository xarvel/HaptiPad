# Developer ID files for HaptiPad for Mac

Nothing here is in git except this README (see `.gitignore`). The signing scripts look in this
folder for:

- `HaptiPad.provisionprofile`: a Developer ID provisioning profile for the App ID
  `me.xarvel.haptipad.mac` with the **HID Virtual Device** capability
  (`com.apple.developer.hid.virtual.device`). With it, `package/sign.sh` and
  `package/sign-yubikey.sh` embed the profile and sign with `package/haptipad.entitlements`, and
  HaptiPad shows Mac games its own DualSense. Without it the app is signed with no entitlements
  and Mac games get a controller through OpenJoystickDriver instead.
- the certificate request and certificate (`*.certSigningRequest`, `*.cer`) if you keep the
  Developer ID key in a YubiKey.

## Signing your own build

The bundle id, team id and entitlements belong to the HaptiPad release. For your own signed
build, use your own App ID: change `CFBundleIdentifier` in `package/Info.plist` and the team id and
application identifier in `package/haptipad.entitlements`. The HID Virtual Device capability is
granted by Apple on request (developer.apple.com → Certificates, IDs & Profiles → Capability
Requests); without it, leave the profile out and the app works through OpenJoystickDriver.

## A Developer ID key in a YubiKey

`package/sign-yubikey.sh` signs with a key in PIV slot 9C through
[rcodesign](https://github.com/indygreg/apple-platform-rs), so it runs on Linux as well:

1. Generate an RSA 2048 key in slot 9C and a certificate request for it (`ykman piv keys
   generate` and `ykman piv certificates request`).
2. developer.apple.com → Certificates → **Developer ID Application** (G2 Sub-CA) → upload the
   request → download the certificate.
3. Check that the certificate holds the public key of the request, then import it into slot 9C
   (`ykman piv certificates import 9c <file>.cer`).
