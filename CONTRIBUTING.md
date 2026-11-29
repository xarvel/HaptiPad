# Contributing

Thank you for looking into HaptiPad. Reports of games that work or do not, and of phones and Macs
that behave differently, are the most useful things you can send; patches are welcome too.
Security problems go the private way described in [SECURITY.md](SECURITY.md).

## Reporting a problem

Open an issue with:

- the HaptiPad version on the Mac (menu → More) and on the phone, the macOS version and the
  phone model with its system version;
- the game and how you run it: Steam for Mac, the App Store, GOG, or CrossOver (with its version);
- what you did, what happened and what you expected;
- the relevant part of `~/Library/Logs/HaptiPad.log` (menu → More → Open the Log). Look it over
  before pasting: it has the names of your phones and your Mac.

## Building and testing

The README explains the build. Before sending a change, run:

```sh
cd mac && gofmt -l . && go vet ./... && GOOS=darwin go vet ./... && go test ./...
cd app && npx tsc --noEmit && node --test 'tests/*.test.ts'
make -C wine && git diff --exit-code mac/dlls     # only when wine/ changed
sh mac/package/third-party-licenses.sh && git diff --exit-code mac/package/THIRD_PARTY_LICENSES.txt
```

The tests run on Linux and macOS; the phone app's tests start the real bridge, so they need Go.
A change to the wire format changes `PROTOCOL.md` and the reference bytes in
`protocol-vectors.json` together (`HAPTIPAD_UPDATE_VECTORS=1 go test -run TestGoldenVectors` in
`mac/`). A change to what the phone shows should come with a picture of it
(`node tools/preview/build.mjs`) and fresh README pictures (`python3 tools/store/make_screens.py
--readme`); a change to the virtual DualSense, the menu bar, typing or the
haptics should be tried on a real Mac or phone as well. Say in the pull request what you tried it
on.

## Code

- Go is formatted with `gofmt`, TypeScript passes `tsc`. Comments, docs and commit messages are in
  English; each commit says what changed and why.
- The texts people see are in `mac/tray.go` (the Mac menu) and `app/src/i18n.ts` (the phone), in
  English and Russian. A new language is a new column there.
- No new dependencies without a good reason: HaptiPad for Mac links only purego,
  edwards25519 and x/crypto, and the phone app uses Expo's modules where it can.

By contributing you agree that your contribution is licensed under the Apache License 2.0, like
the rest of HaptiPad.
