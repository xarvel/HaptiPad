#!/bin/sh
# Signs dist/HaptiPad.app with a Developer ID, notarizes it and staples the ticket, so people can
# open it without Gatekeeper warnings. Run on a Mac after package/build.sh.
#
#   package/sign.sh "Developer ID Application: Your Name (TEAMID)" notary-profile
#
# notary-profile is stored once with:
#   xcrun notarytool store-credentials notary-profile --apple-id you@example.com --team-id TEAMID
#
# With package/devid/HaptiPad.provisionprofile the app is signed with package/haptipad.entitlements
# and the profile, as in package/sign-yubikey.sh; without it, with no entitlements.
set -eu
[ $# -eq 2 ] || { sed -n '2,11p' "$0"; exit 2; }
IDENTITY=$1
PROFILE=$2
cd "$(dirname "$0")/../dist"
VERSION=$(/usr/libexec/PlistBuddy -c 'Print CFBundleShortVersionString' HaptiPad.app/Contents/Info.plist)

# PROFILE is notarytool's keychain profile; the provisioning profile has its own name
PROVISION=../package/devid/HaptiPad.provisionprofile
if [ -f "$PROVISION" ]; then
	cp "$PROVISION" HaptiPad.app/Contents/embedded.provisionprofile
	codesign --force --timestamp --options runtime --entitlements ../package/haptipad.entitlements --sign "$IDENTITY" HaptiPad.app
else
	rm -f HaptiPad.app/Contents/embedded.provisionprofile
	codesign --force --timestamp --options runtime --sign "$IDENTITY" HaptiPad.app
fi
codesign --verify --strict --verbose=2 HaptiPad.app

ditto -c -k --keepParent HaptiPad.app notarize.zip
xcrun notarytool submit notarize.zip --keychain-profile "$PROFILE" --wait
rm notarize.zip
xcrun stapler staple HaptiPad.app
spctl --assess --type execute --verbose HaptiPad.app

ZIP="HaptiPad-$VERSION-mac.zip"
rm -f "$ZIP"
ditto -c -k --keepParent HaptiPad.app "$ZIP"
echo "dist/$ZIP"
