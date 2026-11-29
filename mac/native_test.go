package main

// Mac games: frames and rumble in OpenJoystickDriver's format, and the feeds against a stand-in
// for `ojd virtual feed` (this test binary, see fakeOJD).

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func frameOf(t *testing.T, p Pad) ojdFrameJSON {
	t.Helper()
	var f ojdFrameJSON
	mustf(t, json.Unmarshal([]byte(ojdFrame(p)), &f) == nil, "not JSON: %s", ojdFrame(p))
	return f
}

func TestFramesUseOJDNames(t *testing.T) {
	mustf(t, ojdFrame(Pad{}) == "{}", "a pad at rest is an empty frame, got %s", ojdFrame(Pad{}))

	f := frameOf(t, Pad{Buttons: 0x1000 | 0x8000 | 0x0100 | 0x0020 | 0x0010 | 0x0400 | 0x0080 | 0x0001 | 0x0008})
	mustf(t, reflect.DeepEqual(f.Buttons, []string{"South", "North", "LeftShoulder", "Back", "Start", "Guide", "RightStickClick"}), "buttons %v", f.Buttons)
	mustf(t, reflect.DeepEqual(f.Dpad, []string{"DpadUp", "DpadRight"}), "dpad %v", f.Dpad)

	f = frameOf(t, Pad{LX: 32767, LY: 32767, RX: -32768, RY: -16384, LT: 255, RT: 51})
	want := map[string]float64{"LeftStickX": 1, "LeftStickY": -1, "RightStickX": -1, "RightStickY": 0.5, "LeftTrigger": 1, "RightTrigger": 0.2}
	mustf(t, reflect.DeepEqual(f.Axes, want), "axes %v, want %v (stick Y points down for OJD)", f.Axes, want)
	mustf(t, ojdFrame(Pad{LX: 100, Buttons: 0x2000}) == ojdFrame(Pad{LX: 100, Buttons: 0x2000}), "the same pad must be the same line")
}

func TestRumbleLinesFromOJD(t *testing.T) {
	r, ok := parseOJDRumble([]byte(`{"apiVersion":"openjoystickdriver/v1alpha3","kind":"RumbleCommand","type":"SetRumble","intensities":{"lowFrequency":40000,"highFrequency":2000,"leftTrigger":0},"durationMilliseconds":450}`))
	mustf(t, ok && !r.stop && r.left == 40000 && r.right == 2000 && r.duration == 450*time.Millisecond, "set %+v %v", r, ok)
	r, ok = parseOJDRumble([]byte(`{"type":"SetRumble","intensities":{"lowFrequency":0.5,"highFrequency":1}}`))
	mustf(t, ok && r.left == 32767 && r.right == 1 && r.duration == 0, "a fraction is 0…1, 1 is a raw 1, no duration is held: %+v", r)
	r, ok = parseOJDRumble([]byte(`{"apiVersion":"openjoystickdriver/v1alpha3","kind":"RumbleCommand","type":"StopRumble"}`))
	mustf(t, ok && r.stop, "stop %+v %v", r, ok)
	for _, junk := range []string{"", "Publishing a GameControllerCompatible virtual gamepad...", `{"kind":"Status"}`, `{"type":"SetRGB"}`} {
		_, ok := parseOJDRumble([]byte(junk))
		mustf(t, !ok, "%q is not rumble", junk)
	}
}

// fakeOJD stands in for `ojd virtual feed --as game-controller-compatible --json`: it writes what
// it reads to HAPTIPAD_FAKE_OJD_LOG, rumbles once South is pressed and stops on North.
func fakeOJD(args []string) int {
	shapes := os.Getenv("HAPTIPAD_FAKE_OJD_SHAPES") == "1"
	if len(args) == 5 && args[2] == "--as" && args[3] == ojdShapes && !shapes {
		fmt.Fprintf(os.Stderr, "Error: The value '%s' is invalid for '--as <profile>'\nHelp:  --as <profile>  The persona.\n", ojdShapes)
		return 64 // what 0.6.0-alpha.3 says: it has no DualShock 4
	}
	if !reflect.DeepEqual(args, []string{"virtual", "feed", "--as", ojdLetters, "--json"}) &&
		!reflect.DeepEqual(args, []string{"virtual", "feed", "--as", ojdShapes, "--json"}) {
		fmt.Fprintf(os.Stderr, "Error: unexpected arguments %q\n", args)
		return 64
	}
	if os.Getenv("HAPTIPAD_FAKE_OJD_MODE") == "down" {
		fmt.Fprintln(os.Stderr, "Publishing a GameControllerCompatible virtual gamepad...")
		fmt.Fprintln(os.Stderr, "Error: E2034 The OpenJoystickDriver service can't be reached. Open OpenJoystickDriver.")
		return 69
	}
	logf, err := os.OpenFile(os.Getenv("HAPTIPAD_FAKE_OJD_LOG"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return 70
	}
	defer logf.Close()
	fmt.Fprintln(logf, "start "+args[3])
	sc := bufio.NewScanner(os.Stdin)
	rumbled := false
	for sc.Scan() {
		line := sc.Text()
		fmt.Fprintln(logf, line)
		if strings.Contains(line, `"South"`) && !rumbled {
			rumbled = true
			fmt.Println(`{"apiVersion":"openjoystickdriver/v1alpha3","kind":"RumbleCommand","type":"SetRumble","intensities":{"lowFrequency":40000,"highFrequency":2000},"durationMilliseconds":700}`)
		}
		if strings.Contains(line, `"North"`) {
			fmt.Println(`{"apiVersion":"openjoystickdriver/v1alpha3","kind":"RumbleCommand","type":"StopRumble"}`)
		}
	}
	fmt.Fprintln(logf, "eof")
	return 0
}

type opened struct {
	mu   sync.Mutex
	apps []string
}

func (o *opened) open(app string) {
	o.mu.Lock()
	o.apps = append(o.apps, app)
	o.mu.Unlock()
}

func (o *opened) count() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.apps)
}

// fakeOJDOutput is a Mac games output whose ojd is this test binary.
func fakeOJDOutput(t *testing.T, mode string) (*NativeOutput, string, *opened, *memLog) {
	t.Helper()
	logPath := filepath.Join(t.TempDir(), "ojd.log")
	t.Setenv("HAPTIPAD_FAKE_OJD", "1")
	t.Setenv("HAPTIPAD_FAKE_OJD_LOG", logPath)
	t.Setenv("HAPTIPAD_FAKE_OJD_MODE", mode)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	log, op := &memLog{}, &opened{}
	n := newNativeOutput(log.add, filepath.Join(t.TempDir(), macGamesOff), op.open)
	n.find = func() (ojdTool, bool) {
		return ojdTool{Path: exe, Argv0: exe, App: "/Applications/OpenJoystickDriver.app", Via: "link"}, true
	}
	t.Cleanup(n.Close)
	return n, logPath, op, log
}

func readText(path string) string {
	data, _ := os.ReadFile(path)
	return string(data)
}

func attachNative(tb *testBridge, n *NativeOutput) {
	tb.mu.Lock()
	tb.Native = n
	tb.mu.Unlock()
	n.SetRumble(tb.NativeRumble)
}

func TestMacGamesFeedFollowsThePhone(t *testing.T) {
	n, ojdLog, _, log := fakeOJDOutput(t, "")
	tb := startTestBridge(t, false)
	attachNative(tb, n)
	ph := newFakePhone(t, tb, testPhoneID, "Pixel")
	st := ph.connect()
	mustf(t, st.Games == 0, "no game yet: %+v", st)
	mustf(t, waitUntil(3*time.Second, func() bool { return n.Live(0) }), "the virtual controller must come up: %s", log.text())
	ph.hello()
	got := parseStatus(t, ph)
	mustf(t, got.Games == 1, "a live virtual controller counts as a game for the phone: %+v", got)

	ph.state(Pad{Buttons: 0x1000, LX: 32767})
	mustf(t, waitUntil(2*time.Second, func() bool {
		return strings.Contains(readText(ojdLog), `{"buttons":["South"],"axes":{"LeftStickX":1}}`)
	}), "the frame must reach ojd: %q", readText(ojdLog))
	mustf(t, ph.recvInner(iRumble, 2*time.Second, rumbleIs(40000, 2000)) != nil, "the game's rumble must reach the phone")
	mustf(t, ph.recvInner(iRumble, 2*time.Second, rumbleIs(40000, 2000)) != nil, "rumble that lasts must be repeated")
	mustf(t, ph.recvInner(iRumble, 2500*time.Millisecond, rumbleIs(0, 0)) != nil, "rumble must end after its duration")

	ph.state(Pad{})
	mustf(t, waitUntil(3*time.Second, func() bool {
		lines := strings.Split(strings.TrimSpace(readText(ojdLog)), "\n")
		return len(lines) > 3 && lines[len(lines)-1] == "{}"
	}), "keep-alive frames must keep coming: %q", readText(ojdLog))

	ph.bye()
	mustf(t, waitUntil(4*time.Second, func() bool {
		return strings.HasSuffix(strings.TrimSpace(readText(ojdLog)), "eof") && len(n.Status().Feeds) == 0
	}), "the feed must end when the phone leaves: %q / %+v", readText(ojdLog), n.Status())
	mustf(t, strings.Contains(log.text(), "player 1 is on") && strings.Contains(log.text(), "player 1 is off"), "log: %s", log.text())
	mustf(t, n.Status().Failures == 0, "an ended feed is not a failure: %+v", n.Status())
}

func parseStatus(t *testing.T, ph *fakePhone) statusMsg {
	t.Helper()
	d := ph.recvInner(iStatus, time.Second, nil)
	st, ok := parseInnerStatus(d)
	mustf(t, ok, "no STATUS")
	return st
}

func TestMacGamesWhenOJDServiceIsDown(t *testing.T) {
	n, _, op, log := fakeOJDOutput(t, "down")
	n.Pad(0, true, Pad{}, buttonsAuto)
	mustf(t, waitUntil(3*time.Second, func() bool { return n.Status().Failures >= 1 }), "the failure must be seen: %+v", n.Status())
	st := n.Status()
	mustf(t, !n.Live(0) && strings.Contains(st.Err, "E2034") && !strings.Contains(st.Err, "Publishing"), "status %+v", st)
	mustf(t, op.count() == 1, "OJD's app must be opened once, opened %d times", op.count())
	mustf(t, strings.Contains(log.text(), "⚠️  OpenJoystickDriver"), "log: %s", log.text())
	n.Pad(0, true, Pad{}, buttonsAuto) // within the back-off: no new feed
	mustf(t, len(n.Status().Feeds) == 0 && n.Status().Starts == 1, "a failed feed must wait before the next try: %+v", n.Status())
	n.Pad(0, false, Pad{}, buttonsAuto) // the phone left: the next phone starts at once
	n.Pad(0, true, Pad{}, buttonsAuto)
	mustf(t, n.Status().Starts == 2, "a new phone must not wait: %+v", n.Status())
	mustf(t, waitUntil(3*time.Second, func() bool { return n.Status().Failures >= 2 }), "second failure: %+v", n.Status())
	mustf(t, op.count() == 1, "OJD's app is opened at most every 10 minutes, opened %d times", op.count())
}

func TestMacGamesCanBeSwitchedOff(t *testing.T) {
	n, ojdLog, _, _ := fakeOJDOutput(t, "")
	n.SetOff(true)
	n.Pad(1, true, Pad{Buttons: 0x1000}, buttonsAuto)
	time.Sleep(300 * time.Millisecond)
	mustf(t, len(n.Status().Feeds) == 0 && readText(ojdLog) == "", "switched off: no feed, ojd log %q", readText(ojdLog))
	again := newNativeOutput(nil, n.offPath, nil)
	mustf(t, again.Status().Off, "the choice must outlive a restart")
	n.SetOff(false)
	mustf(t, !fileExists(n.offPath), "switched on: no marker")
	n.Pad(1, true, Pad{}, buttonsAuto)
	mustf(t, waitUntil(3*time.Second, func() bool { return n.Live(1) }), "switched on again: %+v", n.Status())
}

func TestFindOJD(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("HAPTIPAD_OJD", "")
	if _, ok := findOJD(); ok && !fileExists("/usr/local/bin/ojd") && !fileExists("/opt/homebrew/bin/ojd") {
		t.Fatal("found an ojd that is not there")
	}
	app := filepath.Join(home, "Applications", "OpenJoystickDriver.app")
	exe := filepath.Join(app, "Contents", "MacOS", "OJD Menu")
	mustf(t, os.MkdirAll(filepath.Dir(exe), 0o755) == nil, "mkdir")
	mustf(t, os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte("<plist><dict>\n\t<key>CFBundleExecutable</key>\n\t<string>OJD Menu</string>\n</dict></plist>"), 0o644) == nil, "plist")
	mustf(t, os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755) == nil, "exe")
	if fileExists("/usr/local/bin/ojd") || fileExists("/opt/homebrew/bin/ojd") {
		t.Skip("a real ojd link on this computer comes first")
	}
	tool, ok := findOJD()
	mustf(t, ok && tool.Path == exe && tool.Argv0 == "ojd" && tool.App == app && tool.Via == "app", "from the app: %+v %v", tool, ok)
	link := filepath.Join(home, ".local", "bin", "ojd")
	mustf(t, os.MkdirAll(filepath.Dir(link), 0o755) == nil && os.Symlink(exe, link) == nil, "link")
	tool, ok = findOJD()
	mustf(t, ok && tool.Path == link && tool.App == app && tool.Via == "link", "the link comes first: %+v", tool)
}

func TestMenuForMacGames(t *testing.T) {
	setupBottles(t)
	a, _ := testApp(t)
	a.scanBottles(time.Now())
	a.native.find = func() (ojdTool, bool) { return ojdTool{}, false }
	v := a.trayView(testEnv("ru"))
	mac := submenu(t, v.Items, "Игры для Mac")
	sw := entry(t, mac.Sub, "Контроллер Xbox для игр Mac")
	mustf(t, sw.Checked && sw.Action != nil, "on by default: %+v", sw)
	mustf(t, entry(t, mac.Sub, "Скачать OpenJoystickDriver").Action != nil, "without OJD: a way to get it")

	n, _, _, _ := fakeOJDOutput(t, "")
	n.offPath = a.native.offPath
	a.native = n
	tb := startTestBridge(t, false)
	a.bridge = tb.Bridge
	attachNative(tb, n)
	newFakePhone(t, tb, testPhoneID, "Pixel").connect()
	mustf(t, waitUntil(3*time.Second, func() bool {
		v = a.trayView(testEnv("ru"))
		return hasEntry(v.Items, "Игры для Mac видят контроллер Xbox")
	}), "a live controller must show: %q", titles(v.Items))
	mustf(t, !hasEntry(v.Items, "Скачать OpenJoystickDriver"), "OJD is there: %q", titles(v.Items))
	mac = submenu(t, v.Items, "Игры для Mac")
	entry(t, mac.Sub, "Открыть OpenJoystickDriver")
}

// submenu is the item with this exact title that opens a submenu.
func submenu(t *testing.T, items []menuEntry, title string) menuEntry {
	t.Helper()
	for _, e := range items {
		if e.Title == title && e.Sub != nil {
			return e
		}
	}
	t.Fatalf("no submenu %q in %q", title, titles(items))
	return menuEntry{}
}

func TestMenuWithoutBottlesButWithOJD(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Bottles")
	t.Setenv("HAPTIPAD_BOTTLES_DIR", root)
	a, _ := testApp(t)
	a.scanBottles(time.Now())
	a.native.find = func() (ojdTool, bool) { return ojdTool{}, false }
	v := a.trayView(testEnv("en"))
	mustf(t, v.Items[0].Title == "Install a game in CrossOver", "no CrossOver, no OJD: %q", titles(v.Items))
	entry(t, v.Items, "Get OpenJoystickDriver for Mac Games")

	a.native.find = func() (ojdTool, bool) { return ojdTool{Path: "/x/ojd", Argv0: "ojd", Via: "link"}, true }
	a.native.lookedAt = time.Time{}
	v = a.trayView(testEnv("en"))
	mustf(t, v.Items[0].Title == "Waiting for the phone", "with OJD, Mac games are enough: %q", titles(v.Items))
}

func TestPhoneAsksForShapesButOJDHasNone(t *testing.T) {
	n, ojdLog, _, log := fakeOJDOutput(t, "")
	tb := startTestBridge(t, false)
	attachNative(tb, n)
	ph := newFakePhone(t, tb, testPhoneID, "Pixel")
	ph.connectButtons(buttonsShapes)
	mustf(t, waitUntil(4*time.Second, func() bool { return n.Live(0) }), "the Xbox controller must come after the refusal: %s / %+v", log.text(), n.Status())
	st := n.Status()
	mustf(t, st.NoShapes && st.Failures == 0 && st.Shapes == 0 && !n.CanShapes(), "a refused persona is not a failure: %+v", st)
	mustf(t, strings.Contains(readText(ojdLog), "start "+ojdLetters) && !strings.Contains(readText(ojdLog), "start "+ojdShapes), "ojd log %q", readText(ojdLog))
	ph.helloButtons(buttonsShapes)
	got := parseStatus(t, ph)
	mustf(t, got.Flags&(statusShapes|statusCanShapes) == 0 && got.Games == 1, "the phone must hear letters: %+v", got)
	mustf(t, strings.Contains(log.text(), "no controller with shapes"), "log: %s", log.text())
}

func TestPhoneGetsShapesWhereOJDHasThem(t *testing.T) {
	n, ojdLog, _, _ := fakeOJDOutput(t, "")
	t.Setenv("HAPTIPAD_FAKE_OJD_SHAPES", "1")
	tb := startTestBridge(t, false)
	attachNative(tb, n)
	ph := newFakePhone(t, tb, testPhoneID, "Pixel")
	ph.connectButtons(buttonsShapes)
	mustf(t, waitUntil(3*time.Second, func() bool { return n.Shapes(0) }), "a DualShock 4 for a phone that asks for shapes: %+v", n.Status())
	ph.helloButtons(buttonsShapes)
	got := parseStatus(t, ph)
	mustf(t, got.Flags&statusShapes != 0 && got.Flags&statusCanShapes != 0, "flags %b", got.Flags)

	ph.helloButtons(buttonsLetters) // the phone switched to letters: the controller follows
	mustf(t, waitUntil(4*time.Second, func() bool { return n.Live(0) && !n.Shapes(0) }), "back to the Xbox controller: %+v", n.Status())
	mustf(t, strings.Count(readText(ojdLog), "start ") == 2 && strings.Contains(readText(ojdLog), "start "+ojdLetters), "ojd log %q", readText(ojdLog))
	ph.helloButtons(buttonsLetters)
	got = parseStatus(t, ph)
	mustf(t, got.Flags&statusShapes == 0 && got.Flags&statusCanShapes != 0, "letters now, shapes still possible: %b", got.Flags)
	mustf(t, n.Status().Failures == 0, "a switch is not a failure: %+v", n.Status())
}

func TestHelloCarriesTheButtons(t *testing.T) {
	for _, c := range []struct {
		hello []byte
		want  byte
	}{
		{innerHello(5, "Pixel"), buttonsAuto}, // no buttons byte: auto
		{innerHelloButtons(5, "Pixel", buttonsShapes), buttonsShapes},
		{innerHelloButtons(5, "Pixel", buttonsLetters), buttonsLetters},
		{innerHelloButtons(5, "Pixel", 9), buttonsAuto}, // unknown: auto
	} {
		echo, name, b, ok := parseInnerHello(c.hello)
		mustf(t, ok && echo == 5 && name == "Pixel" && b == c.want, "%x: %v %d %q %d", c.hello, ok, echo, name, b)
	}
}

func TestMenuAsksForInputMonitoring(t *testing.T) {
	setupBottles(t)
	a, _ := testApp(t)
	a.scanBottles(time.Now())
	a.native.find = func() (ojdTool, bool) {
		return ojdTool{Path: "/x/ojd", Argv0: "ojd", App: "/Applications/OpenJoystickDriver.app", Via: "app"}, true
	}
	tb := startTestBridge(t, false)
	a.bridge = tb.Bridge
	newFakePhone(t, tb, testPhoneID, "Pixel").connect()
	a.native.mu.Lock()
	a.native.err = "error[E2006]: The service did not complete the request: The virtual controller did not start: Input Monitoring denied for the virtual HID device. Check it with 'ojd status'."
	a.native.mu.Unlock()
	var opened string
	env := testEnv("ru")
	env.openURL = func(u string) { opened = u }
	var v trayView
	mustf(t, waitUntil(time.Second, func() bool {
		v = a.trayView(env)
		return hasEntry(v.Items, "⚠️ OpenJoystickDriver нужен «Мониторинг ввода»")
	}), "menu %q", titles(v.Items))
	entry(t, v.Items, "Открыть «Мониторинг ввода»").Action()
	mustf(t, opened == inputMonitoringURL, "opened %q", opened)
}
