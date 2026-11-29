//go:build !windows

package main

// package/sign.sh, run with stand-ins for codesign, xcrun, ditto, spctl and PlistBuddy.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// signShRun runs a copy of package/sign.sh with stub codesign/xcrun/ditto/spctl/PlistBuddy and
// returns what xcrun was called with. The only change to the script is the absolute path of
// PlistBuddy, which points at a stub (there is no /usr/libexec/PlistBuddy off a Mac).
func signShRun(t *testing.T, withProfile bool) (xcrunArgs string, out string, err error) {
	t.Helper()
	if _, e := exec.LookPath("sh"); e != nil {
		t.Skip("no sh")
	}
	src, e := os.ReadFile("package/sign.sh")
	if e != nil {
		t.Fatal(e)
	}
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	pkg := filepath.Join(root, "package")
	app := filepath.Join(root, "dist", "HaptiPad.app", "Contents")
	for _, d := range []string{bin, filepath.Join(pkg, "devid"), app} {
		if e := os.MkdirAll(d, 0o755); e != nil {
			t.Fatal(e)
		}
	}
	log := filepath.Join(root, "calls.log")
	stub := func(name, body string) {
		s := "#!/bin/sh\necho \"" + name + " $*\" >> " + log + "\n" + body + "\n"
		if e := os.WriteFile(filepath.Join(bin, name), []byte(s), 0o755); e != nil {
			t.Fatal(e)
		}
	}
	stub("codesign", "exit 0")
	stub("ditto", `for a; do last=$a; done; : > "$last"`)
	stub("spctl", "exit 0")
	stub("PlistBuddy", "echo 0.1.0")
	// notarytool fails, as the real one does, when there is no keychain profile of that name
	stub("xcrun", `case "$*" in *"--keychain-profile notary-profile"*) exit 0;; *notarytool*) echo "No Keychain password item found for profile" >&2; exit 1;; esac`)
	script := strings.ReplaceAll(string(src), "/usr/libexec/PlistBuddy", filepath.Join(bin, "PlistBuddy"))
	if e := os.WriteFile(filepath.Join(pkg, "sign.sh"), []byte(script), 0o755); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(pkg, "haptipad.entitlements"), []byte("<plist/>"), 0o644); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(app, "Info.plist"), []byte("<plist/>"), 0o644); e != nil {
		t.Fatal(e)
	}
	if withProfile {
		if e := os.WriteFile(filepath.Join(pkg, "devid", "HaptiPad.provisionprofile"), []byte("profile"), 0o644); e != nil {
			t.Fatal(e)
		}
	}
	cmd := exec.Command("sh", filepath.Join(pkg, "sign.sh"), "Developer ID Application: X (TEAMID)", "notary-profile")
	cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
	b, err := cmd.CombinedOutput()
	calls, _ := os.ReadFile(log)
	for _, l := range strings.Split(string(calls), "\n") {
		if strings.HasPrefix(l, "xcrun notarytool") {
			xcrunArgs = l
		}
	}
	return xcrunArgs, string(b), err
}

// sign.sh keeps notarytool's keychain profile (its second argument) apart from the provisioning
// profile: notarization asks for "notary-profile" with or without package/devid/HaptiPad.provisionprofile.
func TestSignShKeepsTheNotaryProfile(t *testing.T) {
	for _, withProfile := range []bool{false, true} {
		args, out, err := signShRun(t, withProfile)
		if err != nil || !strings.Contains(args, "--keychain-profile notary-profile") {
			t.Errorf("provisionprofile present=%v: notarytool called as %q; sign.sh err=%v\n%s", withProfile, args, err, out)
		}
	}
}
