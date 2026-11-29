#!/bin/sh
# Builds dist/HaptiPad.app (one universal binary for Apple Silicon and Intel) and
# dist/HaptiPad-<version>-mac.zip. Runs on macOS or Linux with Go 1.24+; no Xcode needed.
# The app is ad-hoc signed only: fine on your own Mac, but for other people sign and
# notarize it first (package/sign.sh on a Mac, or package/sign-yubikey.sh anywhere).
# TAGS="..." passes Go build tags through.
set -eu
cd "$(dirname "$0")/.."
GO=${GO:-go}
export GOTOOLCHAIN=local CGO_ENABLED=0
VERSION=$(sed -n 's/^var version = "\(.*\)"$/\1/p' main.go)
[ -n "$VERSION" ] || { echo "version not found in main.go" >&2; exit 1; }

APP=dist/HaptiPad.app
rm -rf "$APP" dist/haptipad-darwin-*
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"
for arch in arm64 amd64; do
	GOOS=darwin GOARCH=$arch "$GO" build -trimpath -tags "${TAGS:-}" -ldflags "-s -w" -o "dist/haptipad-darwin-$arch" .
done
"$GO" run ./tools/lipo "$APP/Contents/MacOS/haptipad" dist/haptipad-darwin-arm64 dist/haptipad-darwin-amd64
rm -f dist/haptipad-darwin-*
"$GO" run ./tools/icns ../app/assets/icon.png "$APP/Contents/Resources/AppIcon.icns"
cp ../LICENSE ../NOTICE package/THIRD_PARTY_LICENSES.txt "$APP/Contents/Resources/"
sed "s/@VERSION@/$VERSION/g" package/Info.plist > "$APP/Contents/Info.plist"
printf 'APPL????' > "$APP/Contents/PkgInfo"
chmod 755 "$APP/Contents/MacOS/haptipad"
if command -v codesign >/dev/null 2>&1; then
	codesign --force --sign - "$APP" # on a Mac: ad-hoc seal the whole bundle, not just the binary
fi

ZIP="HaptiPad-$VERSION-mac.zip"
( cd dist && rm -f "$ZIP" && zip -qry -X "$ZIP" HaptiPad.app )
echo "dist/$ZIP"
