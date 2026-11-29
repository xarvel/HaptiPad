package main

// The life of HaptiPad's own DualSense next to OpenJoystickDriver and CrossOver games: one
// controller per player, warnings that belong to a phone, no DualSense beside the XInput DLL.

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A failure of HaptiPad's own DualSense leaves the menu with the phone it failed for: the next
// phone, which asks for letters and is served by OJD's Xbox controller, is not told that HaptiPad
// needs Input Monitoring.
func TestOwnWarningLeavesWithItsPhone(t *testing.T) {
	setupBottles(t)
	a, _ := testApp(t)
	a.scanBottles(time.Now())
	a.native, _, _, _ = fakeOJDOutput(t, "") // OJD is installed
	sys := &fakeHID{ready: true, failNext: 1, failErr: fmt.Errorf("%w: macOS made no virtual device", errHIDAccess)}
	a.native.setOwn(newVirtualPads(sys, nil, testSeed))
	tb := startTestBridge(t, false)
	a.bridge = tb.Bridge
	attachNative(tb, a.native)

	ph := newFakePhone(t, tb, testPhoneID, "Pixel")
	ph.connectButtons(buttonsShapes)
	mustf(t, waitUntil(3*time.Second, func() bool { return a.native.Status().Own.Failures == 1 }), "the failure: %+v", a.native.Status().Own)
	ph.bye()
	mustf(t, waitUntil(2*time.Second, func() bool { ps, _ := tb.Bridge.Snapshot(); return len(ps) == 0 || !a.native.Live(0) }), "the phone left")

	// another phone, letters: OJD's Xbox controller, our DualSense is not involved at all
	ph2 := newFakePhone(t, tb, testPhoneID+1, "Galaxy")
	ph2.connectButtons(buttonsLetters)
	mustf(t, waitUntil(4*time.Second, func() bool { return a.native.Live(0) && !a.native.own.Live(0) }), "OJD serves letters: %+v", a.native.Status())
	v := a.trayView(testEnv("ru"))
	mustf(t, !hasEntry(v.Items, "⚠️ HaptiPad нужен «Мониторинг ввода»"),
		"a phone with OJD's working controller is told to grant Input Monitoring for a DualSense nobody uses: %q", titles(v.Items))
}

// A Windows game in CrossOver gets the phone through HaptiPad's XInput DLL. A USB DualSense
// (054C:0CE6, usage page 1, usage 5) for the same phone would reach the game a second time: Wine's
// winebus on macOS takes every Generic Desktop gamepad from IOHID and prefers raw HID for a
// DualSense (wine dlls/winebus.sys/bus_iohid.c handle_DeviceMatchingCallback, main.c
// is_hidraw_enabled). So no DualSense is made while a CrossOver game is attached.
func TestACrossOverGameGetsNoDualSenseBesideTheDLL(t *testing.T) {
	n, sys, _, _ := ownOutput(t)
	noOJD(n) // a CrossOver player who never installed OpenJoystickDriver
	tb := startTestBridge(t, false)
	attachNative(tb, n)
	g := newFakeGame(t, tb)
	g.attach()
	ph := newFakePhone(t, tb, testPhoneID, "Pixel")
	ph.connect()
	mustf(t, g.pad(0, 2*time.Second, func(m padMsg) bool { return m.connected }) != nil, "the CrossOver game has the phone")
	time.Sleep(300 * time.Millisecond)
	ph.hello()
	st := parseStatus(t, ph)
	mustf(t, sys.count() == 0,
		"the phone already reaches the CrossOver game through XInput, yet macOS got %d virtual DualSense for it (STATUS games=%d)", sys.count(), st.Games)
}

// sign-yubikey.sh signs, notarizes and zips the app under the version in its Info.plist.
func TestSignYubikeyZipsTheAppUnderItsVersion(t *testing.T) {
	if _, err := exec.LookPath("zip"); err != nil {
		t.Skip("no zip")
	}
	src, err := os.ReadFile("package/sign-yubikey.sh")
	mustf(t, err == nil, "read: %v", err)
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	app := filepath.Join(root, "mac/dist/HaptiPad.app/Contents")
	for _, d := range []string{bin, filepath.Join(root, "mac/package"), filepath.Join(app, "MacOS")} {
		mustf(t, os.MkdirAll(d, 0o755) == nil, "mkdir %s", d)
	}
	mustf(t, os.WriteFile(filepath.Join(bin, "rcodesign"), []byte("#!/bin/sh\nexit 0\n"), 0o755) == nil, "stub")
	mustf(t, os.WriteFile(filepath.Join(root, "mac/package/sign-yubikey.sh"), src, 0o755) == nil, "copy")
	plist := "<key>CFBundleShortVersionString</key>\n\t<string>0.1.0</string>\n"
	mustf(t, os.WriteFile(filepath.Join(app, "Info.plist"), []byte(plist), 0o644) == nil, "plist")
	mustf(t, os.WriteFile(filepath.Join(app, "MacOS/haptipad"), []byte("binary"), 0o755) == nil, "bin")
	cmd := exec.Command("sh", filepath.Join(root, "mac/package/sign-yubikey.sh"), "notary-key.json")
	cmd.Env = append(os.Environ(), "RCODESIGN="+filepath.Join(bin, "rcodesign"))
	out, err := cmd.CombinedOutput()
	mustf(t, err == nil, "sign-yubikey.sh: %v\n%s", err, out)
	mustf(t, strings.TrimSpace(string(out)) == "dist/HaptiPad-0.1.0-mac.zip", "output: %s", out)
	mustf(t, fileExists(filepath.Join(root, "mac/dist/HaptiPad-0.1.0-mac.zip")), "no zip")
}

// overlapHID is fakeHID that notes, at every Create, how many devices with the same serial are
// still open: macOS would show a game that many controllers for one player.
type overlapHID struct {
	*fakeHID
	overlaps int
}

func (o *overlapHID) Create(spec hidDeviceSpec, h hidHandler) (hidDevice, error) {
	o.fakeHID.mu.Lock()
	for _, d := range o.fakeHID.devices {
		if d.spec.Serial == spec.Serial && !d.isClosed() {
			o.overlaps++
		}
	}
	o.fakeHID.mu.Unlock()
	return o.fakeHID.Create(spec, h)
}

// The phone leaves and comes back (or the player goes to OJD and back): the new device is made only
// once the old one, which its goroutine closes a little later, is gone.
func TestOneDualSensePerPlayerAcrossReconnects(t *testing.T) {
	sys := &overlapHID{fakeHID: &fakeHID{ready: true}}
	v := newVirtualPads(sys, nil, testSeed)
	t.Cleanup(v.Close)
	const rounds = 30
	for i := 0; i < rounds; i++ {
		v.Pad(0, true, true, Pad{})
		mustf(t, waitUntil(2*time.Second, func() bool { return v.Live(0) }), "up %d", i)
		v.Pad(0, false, false, Pad{}) // the phone left...
		v.Pad(0, true, true, Pad{})   // ...and is back
		mustf(t, waitUntil(2*time.Second, func() bool { return v.Live(0) }), "up again %d", i)
		v.Pad(0, false, false, Pad{})
		time.Sleep(30 * time.Millisecond)
	}
	sys.fakeHID.mu.Lock()
	o := sys.overlaps
	sys.fakeHID.mu.Unlock()
	mustf(t, o == 0, "in %d of %d reconnects macOS had two DualSense with the same serial for player 1", o, rounds)
}

// ojdStillUpHID notes whether OJD's feed process was still running when our DualSense was made.
type ojdStillUpHID struct {
	*fakeHID
	ojdLog  string
	ojdUpAt []bool
}

func (o *ojdStillUpHID) Create(spec hidDeviceSpec, h hidHandler) (hidDevice, error) {
	up := !strings.HasSuffix(strings.TrimSpace(readText(o.ojdLog)), "eof")
	o.fakeHID.mu.Lock()
	o.ojdUpAt = append(o.ojdUpAt, up)
	o.fakeHID.mu.Unlock()
	return o.fakeHID.Create(spec, h)
}

// Letters → shapes: OJD's Xbox controller is told to go, and HaptiPad's DualSense comes only once
// OJD's feed has closed (it has up to feedStopWait = 2 s).
func TestTheDualSenseWaitsForOJDsControllerToGo(t *testing.T) {
	n, ojdLog, _, _ := fakeOJDOutput(t, "")
	sys := &ojdStillUpHID{fakeHID: &fakeHID{ready: true}, ojdLog: ojdLog}
	n.setOwn(newVirtualPads(sys, nil, testSeed))
	n.Pad(0, true, Pad{}, buttonsLetters)
	mustf(t, waitUntil(4*time.Second, func() bool { return n.Live(0) && !n.Shapes(0) }), "OJD's Xbox controller: %+v", n.Status())
	n.Pad(0, true, Pad{}, buttonsShapes)
	mustf(t, waitUntil(2*time.Second, func() bool { return sys.count() == 1 }), "ours")
	sys.fakeHID.mu.Lock()
	up := sys.ojdUpAt[0]
	sys.fakeHID.mu.Unlock()
	mustf(t, !up, "the DualSense was made while OJD's Xbox controller was still there: the game saw two controllers for player 1")
}

var _ = errors.New

// The CrossOver game comes while the phone already has HaptiPad's DualSense: the DualSense goes,
// and it is back once the game has gone.
func TestTheDualSenseStepsAsideForACrossOverGame(t *testing.T) {
	n, sys, _, _ := ownOutput(t)
	noOJD(n)
	tb := startTestBridge(t, false)
	attachNative(tb, n)
	ph := newFakePhone(t, tb, testPhoneID, "Pixel")
	ph.connect()
	mustf(t, waitUntil(2*time.Second, func() bool { return n.own.Live(0) }), "the DualSense for a Mac game: %+v", n.Status())
	g := newFakeGame(t, tb)
	g.attach()
	mustf(t, waitUntil(2*time.Second, func() bool { return !n.own.Live(0) && sys.device(t, 0).isClosed() }),
		"a game in CrossOver has the phone, the DualSense must go: %+v", n.Status())
	mustf(t, sys.count() == 1, "and no other is made while the game is there: %d", sys.count())
	// the game stops talking: the bridge forgets it, the DualSense is back
	mustf(t, waitUntil(gameTimeout+3*time.Second, func() bool { return n.own.Live(0) }), "the game is gone, the DualSense is back: %+v", n.Status())
	mustf(t, sys.count() == 2, "one new device: %d", sys.count())
}

// Steam and Ubisoft Connect read XInput as soon as they run. They are launchers, not games: the
// DualSense stays for games that read it through Wine (Windows.Gaming.Input, DirectInput), the
// launcher gets the player's slot empty while the DualSense is live, and the phone hears no game.
// A game that reads the DLL still takes the phone from the DualSense, and the launcher then gets
// the phone through the DLL again.
func TestALauncherLeavesTheDualSenseAlone(t *testing.T) {
	n, sys, _, _ := ownOutput(t)
	noOJD(n)
	tb := startTestBridge(t, false)
	attachNative(tb, n)
	steam := newFakeGame(t, tb)
	steam.pid, steam.name = 4243, "steam.exe"
	steam.attach()
	ph := newFakePhone(t, tb, testPhoneID, "Pixel")
	ph.connect()
	mustf(t, waitUntil(2*time.Second, func() bool { return n.own.Live(0) }),
		"Steam running in the bottle must not keep HaptiPad's DualSense away: %+v", n.Status())
	steam.attach() // keep it attached
	steam.recv(0, 300*time.Millisecond, func([]byte) bool { return false })
	m := steam.pad(0, time.Second, nil)
	mustf(t, m != nil && !m.connected, "while the DualSense is live Steam gets the slot empty, or it sees the phone twice: %+v", m)
	ph.drain(100 * time.Millisecond)
	ph.hello()
	st := parseStatus(t, ph)
	mustf(t, st.Games == 1, "the phone hears the Mac games controller, not Steam as a game: games=%d", st.Games)

	game := newFakeGame(t, tb)
	game.attach()
	mustf(t, waitUntil(2*time.Second, func() bool { return !n.own.Live(0) && sys.device(t, 0).isClosed() }),
		"a game that reads the DLL takes the phone, the DualSense goes: %+v", n.Status())
	mustf(t, game.pad(0, 2*time.Second, func(m padMsg) bool { return m.connected }) != nil, "the game gets the phone through the DLL")
	steam.attach()
	mustf(t, steam.pad(0, 2*time.Second, func(m padMsg) bool { return m.connected }) != nil,
		"with no virtual controller left Steam gets the phone through the DLL again")

	// the game exits (its DLL falls silent), Steam stays: the DualSense is back
	deadline := time.Now().Add(gameTimeout + 3*time.Second)
	for time.Now().Before(deadline) && !n.own.Live(0) {
		steam.attach()
		time.Sleep(200 * time.Millisecond)
	}
	mustf(t, n.own.Live(0), "the game is gone and only Steam is left: the DualSense is back: %+v", n.Status())
	mustf(t, sys.count() == 2, "one new device: %d", sys.count())
}

func TestLaunchersByName(t *testing.T) {
	for _, name := range []string{"steam.exe", "Steam.EXE", " upc.exe ", "steamwebhelper.exe", "UplayWebCore.exe",
		"EpicGamesLauncher.exe", "EADesktop.exe", "GalaxyClient.exe", "Battle.net.exe"} {
		mustf(t, isLauncher(name), "%q is a launcher", name)
	}
	for _, name := range []string{"RDR2.exe", "Outlaws.exe", "Launcher.exe", "Game.exe", "joy.cpl", ""} {
		mustf(t, !isLauncher(name), "%q is not a launcher", name)
	}
}
