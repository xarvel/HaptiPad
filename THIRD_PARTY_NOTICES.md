# Third-party software in HaptiPad

HaptiPad itself is licensed under the Apache License 2.0 ([LICENSE](LICENSE)). The apps contain
code of others under their own licenses.

## HaptiPad for Mac

The Go standard library and runtime, `filippo.io/edwards25519`, `golang.org/x/crypto` and
`golang.org/x/sys` (BSD-3-Clause), and `github.com/ebitengine/purego` (Apache-2.0). The full
texts are in [mac/package/THIRD_PARTY_LICENSES.txt](mac/package/THIRD_PARTY_LICENSES.txt),
written by `mac/package/third-party-licenses.sh`; `mac/package/build.sh` puts that file, LICENSE
and NOTICE into `HaptiPad.app/Contents/Resources`.

The XInput DLL (`wine/`, built into `mac/dlls/`) is HaptiPad's own code, linked by mingw-w64
with its runtime startup code (the mingw-w64 runtime license) and libgcc (GPL with the GCC
Runtime Library Exception, which allows this use).

No code of OpenJoystickDriver (MPL-2.0) is in HaptiPad: HaptiPad runs its command-line tool when
it is installed. The DualSense report layouts follow the public descriptions in SDL (zlib),
Linux and hid-tools (facts only, no code); `mac/dualsense.go` cites them.

## HaptiPad for iPhone and Android

The phone app is built with these packages and what they depend on:

| package | license |
|---|---|
| react, react-native | MIT |
| expo and its modules: expo-build-properties, expo-dev-client, expo-keep-awake, expo-navigation-bar, expo-screen-orientation, expo-secure-store, expo-sensors, expo-status-bar, expo-system-ui | MIT |
| @shopify/react-native-skia (with Skia, BSD-3-Clause) | MIT |
| react-native-reanimated, react-native-worklets | MIT |
| react-native-safe-area-context | MIT |
| @react-native-async-storage/async-storage | MIT |
| @noble/ciphers, @noble/curves, @noble/hashes | MIT |

Every package in the tree, with its version and license, is listed in
[app/package-lock.json](app/package-lock.json).
