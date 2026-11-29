#!/bin/sh
# Signs dist/HaptiPad.app with a Developer ID key that lives in a YubiKey (PIV slot 9C, see
# package/devid/README.md), notarizes it and staples the ticket, then makes the zip again. Runs on
# any computer, Linux included, with rcodesign built with YubiKey support:
#   cargo install --locked apple-codesign --features yubikey
# Run after package/build.sh:
#
#   RCODESIGN=/path/to/rcodesign package/sign-yubikey.sh notary-key.json
#
# notary-key.json is an App Store Connect API key in rcodesign's format
# (rcodesign encode-app-store-connect-api-key). rcodesign asks for the YubiKey PIN.
#
# With package/devid/HaptiPad.provisionprofile (Developer ID profile with the HID Virtual Device
# capability) the app gets it as Contents/embedded.provisionprofile and is signed with
# package/haptipad.entitlements: HaptiPad's own DualSense for Mac games. Without the profile it is
# signed with no entitlements (Mac games then go through OpenJoystickDriver): macOS refuses to
# open an app that claims this entitlement without a profile that grants it.
#
# Notarization usually takes minutes but can take much longer. If the wait runs out, the app is
# already signed and uploaded: wait for the printed submission id with
#   rcodesign notary-wait --api-key-file notary-key.json --max-wait-seconds 7200 <submission id>
# then run the staple and zip steps at the end of this script by hand.
set -eu
[ $# -eq 1 ] || { sed -n '2,22p' "$0"; exit 2; }
KEY=$1
RC=${RCODESIGN:-rcodesign}
cd "$(dirname "$0")/../dist"
VERSION=$(sed -n '/<key>CFBundleShortVersionString<\/key>/{n;s/.*<string>\(.*\)<\/string>.*/\1/p;}' HaptiPad.app/Contents/Info.plist)
[ -n "$VERSION" ] || { echo "no version in HaptiPad.app" >&2; exit 1; }

PROFILE=../package/devid/HaptiPad.provisionprofile
if [ -f "$PROFILE" ]; then
	cp "$PROFILE" HaptiPad.app/Contents/embedded.provisionprofile
	"$RC" sign --smartcard-slot 9c --code-signature-flags runtime --for-notarization \
		--entitlements-xml-file ../package/haptipad.entitlements HaptiPad.app
else
	rm -f HaptiPad.app/Contents/embedded.provisionprofile
	"$RC" sign --smartcard-slot 9c --code-signature-flags runtime --for-notarization HaptiPad.app
fi
"$RC" notary-submit --api-key-file "$KEY" --wait --max-wait-seconds 3600 --staple HaptiPad.app

ZIP="HaptiPad-$VERSION-mac.zip"
rm -f "$ZIP"
zip -qry -X "$ZIP" HaptiPad.app
echo "dist/$ZIP"
