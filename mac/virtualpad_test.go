package main

// HaptiPad's own DualSense against a stand-in for macOS (fakeHID): who gets which controller,
// what the device receives, what the system can ask of it, rumble back to the phone, failures and
// the menu.

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeHID stands in for IOKit: it records the devices it makes and what they are sent.
type fakeHID struct {
	mu       sync.Mutex
	ready    bool
	why      string
	failNext int // Create fails this many more times
	failErr  error
	sendErr  error
	devices  []*fakeHIDDevice
	asked    int // Input Monitoring prompts
}

type fakeHIDDevice struct {
	sys    *fakeHID
	spec   hidDeviceSpec
	h      hidHandler
	mu     sync.Mutex
	last   []byte
	sent   int
	closed bool
}

func (f *fakeHID) Ready() (bool, string) { return f.ready, f.why }

func (f *fakeHID) Create(spec hidDeviceSpec, h hidHandler) (hidDevice, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failNext > 0 {
		f.failNext--
		return nil, f.failErr
	}
	d := &fakeHIDDevice{sys: f, spec: spec, h: h}
	f.devices = append(f.devices, d)
	return d, nil
}

func (f *fakeHID) AskInputMonitoring() {
	f.mu.Lock()
	f.asked++
	f.mu.Unlock()
}

func (f *fakeHID) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.devices)
}

func (f *fakeHID) device(t *testing.T, i int) *fakeHIDDevice {
	t.Helper()
	mustf(t, waitUntil(2*time.Second, func() bool { return f.count() > i }), "no device %d", i)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.devices[i]
}

// player is the newest device of this player (devices for different players start in any order).
func (f *fakeHID) player(t *testing.T, slot int) *fakeHIDDevice {
	t.Helper()
	serial := dsSerial(dsMAC(testSeed, slot))
	var d *fakeHIDDevice
	mustf(t, waitUntil(2*time.Second, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, x := range f.devices {
			if x.spec.Serial == serial {
				d = x
			}
		}
		return d != nil
	}), "no device for player %d", slot+1)
	return d
}

func (f *fakeHID) setSendErr(err error) {
	f.mu.Lock()
	f.sendErr = err
	f.mu.Unlock()
}

func (f *fakeHID) prompts() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.asked
}

func (d *fakeHIDDevice) Send(r []byte) error {
	d.sys.mu.Lock()
	err := d.sys.sendErr
	d.sys.mu.Unlock()
	if err != nil {
		return err
	}
	d.mu.Lock()
	d.last = append([]byte(nil), r...)
	d.sent++
	d.mu.Unlock()
	return nil
}

func (d *fakeHIDDevice) Close() {
	d.mu.Lock()
	d.closed = true
	d.mu.Unlock()
}

func (d *fakeHIDDevice) report() []byte {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.last
}

func (d *fakeHIDDevice) sentCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.sent
}

func (d *fakeHIDDevice) isClosed() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.closed
}

var testSeed = [16]byte{7, 7, 7}

// drain throws away what the phone has got so far.
func (p *fakePhone) drain(d time.Duration) { p.recv(0, d, func([]byte) bool { return false }) }

// ownOutput is a Mac games output with the entitlement (a fake system) and a fake OJD.
func ownOutput(t *testing.T) (*NativeOutput, *fakeHID, string, *memLog) {
	t.Helper()
	n, ojdLog, _, log := fakeOJDOutput(t, "")
	sys := &fakeHID{ready: true}
	n.setOwn(newVirtualPads(sys, log.add, testSeed))
	return n, sys, ojdLog, log
}

func noOJD(n *NativeOutput) {
	n.mu.Lock()
	n.find = func() (ojdTool, bool) { return ojdTool{}, false }
	n.mu.Unlock()
}

func TestOwnDualSenseForShapesAndAuto(t *testing.T) {
	n, sys, ojdLog, log := ownOutput(t)
	n.Pad(0, true, Pad{}, buttonsAuto)
	n.Pad(1, true, Pad{}, buttonsShapes)
	mustf(t, waitUntil(2*time.Second, func() bool { return n.Live(0) && n.Live(1) }), "both controllers must come up: %+v", n.Status())
	mustf(t, n.Shapes(0) && n.Shapes(1) && n.CanShapes(), "a DualSense has shapes on its buttons")
	mustf(t, sys.count() == 2, "one device per player: %d", sys.count())
	a, b := sys.player(t, 0), sys.player(t, 1)
	mustf(t, a != b && a.spec.VendorID == dsVendorID && a.spec.ProductID == dsProductID && bytes.Equal(a.spec.Descriptor, dsReportDescriptor), "spec %+v", a.spec)
	time.Sleep(300 * time.Millisecond)
	mustf(t, readText(ojdLog) == "", "no OJD feed for them: %q", readText(ojdLog))
	st := n.Status()
	mustf(t, st.Live == 2 && st.Shapes == 2 && st.Own.Live == 2 && st.Own.Ready && len(st.Feeds) == 2 && st.Feeds[0].Own, "status %+v", st)
	mustf(t, strings.Contains(log.text(), "HaptiPad's DualSense (✕○□△) for player 1 is on"), "log: %s", log.text())

	n.Pad(0, true, Pad{}, buttonsLetters) // letters, and OJD is there: its Xbox controller
	mustf(t, waitUntil(4*time.Second, func() bool { return n.Live(0) && !n.Shapes(0) }), "OJD's Xbox controller for letters: %+v", n.Status())
	mustf(t, a.isClosed() && strings.Contains(readText(ojdLog), "start "+ojdLetters), "ours went away, OJD's came: %q", readText(ojdLog))
	mustf(t, strings.Contains(log.text(), "HaptiPad's DualSense for player 1 is off"), "log: %s", log.text())

	n.Pad(0, true, Pad{}, buttonsShapes) // shapes again: ours again
	mustf(t, waitUntil(4*time.Second, func() bool { return n.Shapes(0) && sys.count() == 3 }), "ours again: %+v", n.Status())
	mustf(t, waitUntil(4*time.Second, func() bool { return strings.HasSuffix(strings.TrimSpace(readText(ojdLog)), "eof") }), "the OJD feed must end: %q", readText(ojdLog))
	mustf(t, n.Status().Failures == 0 && n.Status().Own.Failures == 0, "switching is not a failure: %+v", n.Status())

	n.Pad(1, false, Pad{}, buttonsShapes) // the phone left
	mustf(t, waitUntil(2*time.Second, func() bool { return b.isClosed() && !n.Live(1) }), "the controller goes with the phone")
}

func TestOwnDualSenseForLettersWithoutOJD(t *testing.T) {
	n, sys, _, _ := ownOutput(t)
	noOJD(n)
	n.Pad(2, true, Pad{}, buttonsLetters)
	mustf(t, waitUntil(2*time.Second, func() bool { return n.Live(2) }), "no OJD: letters get the DualSense too: %+v", n.Status())
	mustf(t, sys.count() == 1 && n.Shapes(2), "status %+v", n.Status())
}

func TestWithoutTheEntitlementNothingChanges(t *testing.T) {
	n, ojdLog, _, log := fakeOJDOutput(t, "")
	sys := &fakeHID{ready: false, why: "no HID Virtual Device entitlement"}
	n.setOwn(newVirtualPads(sys, log.add, testSeed))
	mustf(t, !n.CanShapes(), "nothing with shapes before OJD has shown one")
	mustf(t, waitUntil(4*time.Second, func() bool {
		n.Pad(0, true, Pad{}, buttonsShapes) // as the bridge does every 250 ms
		return n.Live(0)
	}), "OJD's controller as before: %+v", n.Status())
	mustf(t, sys.count() == 0 && !n.Shapes(0), "no own device: %d", sys.count())
	mustf(t, strings.Contains(readText(ojdLog), "start "+ojdLetters), "ojd %q", readText(ojdLog))
	st := n.Status()
	mustf(t, !st.Own.Ready && st.Own.Why == "no HID Virtual Device entitlement" && st.Own.Live == 0, "own %+v", st.Own)
	mustf(t, !strings.Contains(log.text(), "DualSense"), "nothing about it in the log: %s", log.text())
}

func TestOwnDualSenseGetsThePad(t *testing.T) {
	n, sys, _, _ := ownOutput(t)
	n.Pad(0, true, Pad{Buttons: 0x1000, LX: 32767, LT: 255}, buttonsAuto)
	d := sys.device(t, 0)
	mustf(t, waitUntil(2*time.Second, func() bool {
		r := d.report()
		return r != nil && r[8]&0x20 != 0 && r[1] == 255 && r[5] == 255 && r[9]&0x04 != 0
	}), "✕, the stick and L2 must reach the device: % x", d.report())
	first := d.sentCount()
	time.Sleep(200 * time.Millisecond)
	mustf(t, d.sentCount() >= first+10, "reports keep coming while nothing changes: %d → %d", first, d.sentCount())
	r := d.report()
	mustf(t, r[0] == dsInputID && len(r) == dsInputSize, "report %d, %d bytes", r[0], len(r))
	n.Pad(0, true, Pad{}, buttonsAuto)
	mustf(t, waitUntil(time.Second, func() bool { r := d.report(); return r[8] == 0x08 && r[1] == 128 }), "back at rest: % x", d.report())
}

func TestTheSystemAsksTheController(t *testing.T) {
	n, sys, _, log := ownOutput(t)
	n.Pad(0, true, Pad{}, buttonsAuto)
	d := sys.device(t, 0)
	buf := make([]byte, 128)
	k, ok := d.h.GetReport(hidFeature, dsFeaturePairing, buf)
	mac := dsMAC(testSeed, 0)
	mustf(t, ok && k == 20 && buf[0] == 0x09 && buf[1] == mac[5] && buf[6] == mac[0], "pairing: %d % x", k, buf[:k])
	k, ok = d.h.GetReport(hidFeature, dsFeatureCalibration, buf)
	mustf(t, ok && k == 41 && buf[0] == 0x05, "calibration: %d", k)
	k, ok = d.h.GetReport(hidFeature, dsFeatureFirmware, buf)
	mustf(t, ok && k == 64 && le.Uint16(buf[44:]) == dsUpdateVersion, "firmware: %d", k)
	k, ok = d.h.GetReport(hidFeature, dsFeatureFirmware, buf[:10])
	mustf(t, ok && k == 10, "a short buffer gets what fits: %d", k)
	_, ok = d.h.GetReport(hidFeature, 0x03, buf)
	mustf(t, !ok, "0x03 is not one of its reports")
	k, ok = d.h.GetReport(hidInput, dsInputID, buf)
	mustf(t, ok && k == 64 && buf[0] == dsInputID && buf[8] == 0x08, "the newest input report: %d % x", k, buf[:12])
	_, ok = d.h.GetReport(hidOutput, dsOutputID, buf)
	mustf(t, !ok, "no GET_REPORT for output")
	mustf(t, d.h.SetReport(hidFeature, 0x08, make([]byte, 48)) && !d.h.SetReport(hidFeature, 0x03, make([]byte, 4)), "feature SET_REPORT: taken if declared")
	mustf(t, !d.h.SetReport(hidInput, dsInputID, make([]byte, 64)), "input reports are not set")
	st := n.Status()
	mustf(t, len(st.Own.Pads) == 1 && st.Own.Pads[0].Asked == "03:1 05:1 09:1 20:2", "asked %+v", st.Own.Pads)
	mustf(t, strings.Contains(log.text(), "feature report 0x05 (answered)") && strings.Contains(log.text(), "feature report 0x03 (not one of its reports)"), "log: %s", log.text())
	mustf(t, strings.Count(log.text(), "feature report 0x20") == 1, "once per report: %s", log.text())
}

func TestOwnDualSenseRumblesThePhone(t *testing.T) {
	n, sys, _, _ := ownOutput(t)
	tb := startTestBridge(t, false)
	attachNative(tb, n)
	ph := newFakePhone(t, tb, testPhoneID, "Pixel")
	ph.connectButtons(buttonsShapes)
	mustf(t, waitUntil(3*time.Second, func() bool { return n.Live(0) }), "the DualSense must come up: %+v", n.Status())
	ph.helloButtons(buttonsShapes)
	st := parseStatus(t, ph)
	mustf(t, st.Flags&statusShapes != 0 && st.Flags&statusCanShapes != 0 && st.Games == 1, "the phone hears shapes and a game: %+v", st)

	d := sys.device(t, 0)
	ph.state(Pad{Buttons: 0x8000})
	mustf(t, waitUntil(2*time.Second, func() bool { r := d.report(); return r != nil && r[8]&0x80 != 0 }), "△ must reach the device")

	heavy, light := uint16(0xc0)*257, uint16(0x30)*257
	mustf(t, d.h.SetReport(hidOutput, dsOutputID, sdlEffects(0x02, 0, 0x04, 0x30, 0xc0)), "SDL's rumble report must be taken")
	mustf(t, ph.recvInner(iRumble, 2*time.Second, rumbleIs(heavy, light)) != nil, "the game's rumble must reach the phone, heavy motor left")
	time.Sleep(1700 * time.Millisecond) // longer than the bridge keeps a rumble without news
	ph.drain(100 * time.Millisecond)    // what came before
	mustf(t, ph.recvInner(iRumble, 1500*time.Millisecond, rumbleIs(heavy, light)) != nil, "rumble that lasts must be kept up")
	mustf(t, d.h.SetReport(hidOutput, dsOutputID, sdlEffects(0, 0, 0, 0, 0)), "SDL's stop")
	mustf(t, ph.recvInner(iRumble, 2*time.Second, rumbleIs(0, 0)) != nil, "rumble must stop")

	lights := sdlEffects(0, 0x04|0x10, 0, 0, 0)
	lights[44], lights[45], lights[46], lights[47] = 0x04, 0x00, 0x00, 0x40
	d.h.SetReport(hidOutput, dsOutputID, lights)
	p := n.Status().Own.Pads[0]
	mustf(t, p.Lightbar == "#000040" && p.Players == 0x04 && p.Outputs == 3, "lights %+v", p)

	ph.bye()
	mustf(t, waitUntil(2*time.Second, func() bool { return d.isClosed() && !n.Live(0) }), "the controller goes with the phone")
}

func TestRumbleEndsWithTheGameAndThePhone(t *testing.T) {
	n, sys, _, _ := ownOutput(t)
	var mu sync.Mutex
	var last [3]int
	n.SetRumble(func(slot int, l, r uint16) {
		mu.Lock()
		last = [3]int{slot, int(l), int(r)}
		mu.Unlock()
	})
	is := func(want [3]int) func() bool {
		return func() bool {
			mu.Lock()
			defer mu.Unlock()
			return last == want
		}
	}
	n.Pad(1, true, Pad{}, buttonsAuto)
	d := sys.device(t, 0)
	d.h.SetReport(hidOutput, dsOutputID, sdlEffects(0x01, 0, 0, 0x80, 0xff))
	mustf(t, waitUntil(time.Second, is([3]int{1, 0xffff, 0x80 * 257})), "rumble on: %v", last)
	n.own.mu.Lock()
	n.own.pads[1].rumbleAt = time.Now().Add(-dsRumbleHoldMax - time.Second) // the game went quiet for good
	n.own.mu.Unlock()
	mustf(t, waitUntil(time.Second, is([3]int{1, 0, 0})), "a game that died stops rumbling: %v", last)
	d.h.SetReport(hidOutput, dsOutputID, sdlEffects(0x01, 0, 0, 0x80, 0xff))
	mustf(t, waitUntil(time.Second, is([3]int{1, 0xffff, 0x80 * 257})), "rumble on again: %v", last)
	n.Pad(1, false, Pad{}, buttonsAuto)
	mustf(t, waitUntil(time.Second, is([3]int{1, 0, 0})) && d.isClosed(), "rumble ends with the controller: %v", last)
}

func TestOwnDualSenseThatFailsLeavesOJD(t *testing.T) {
	n, sys, _, log := ownOutput(t)
	sys.failNext, sys.failErr = 1, errors.New("boom")
	n.Pad(0, true, Pad{}, buttonsAuto)
	mustf(t, waitUntil(2*time.Second, func() bool { return n.Status().Own.Failures == 1 }), "the failure must be seen: %+v", n.Status().Own)
	st := n.Status().Own
	mustf(t, strings.Contains(st.Err, "boom") && !st.NeedsInputMonitoring, "own %+v", st)
	mustf(t, strings.Contains(log.text(), "⚠️  HaptiPad's DualSense for player 1: the controller did not start: boom"), "log: %s", log.text())
	n.Pad(0, true, Pad{}, buttonsAuto) // in the pause after the failure: OJD stands in
	mustf(t, waitUntil(4*time.Second, func() bool { return n.Live(0) && !n.Shapes(0) }), "OJD's Xbox controller stands in: %+v", n.Status())

	n.own.mu.Lock()
	n.own.retryAt[0] = time.Time{} // the pause is over
	n.own.mu.Unlock()
	n.Pad(0, true, Pad{}, buttonsAuto)
	time.Sleep(100 * time.Millisecond)
	mustf(t, sys.count() == 0 && n.Live(0) && !n.Shapes(0), "a working controller is not taken away to try ours again: %+v", n.Status())

	n.Pad(0, false, Pad{}, buttonsAuto) // the phone left and came back: ours again
	n.Pad(0, true, Pad{}, buttonsAuto)
	mustf(t, waitUntil(2*time.Second, func() bool { return n.own.Live(0) }), "ours for the next phone: %+v", n.Status())
	mustf(t, n.Status().Own.Err == "", "a working controller clears the problem")
}

func TestOwnDualSenseWithoutOJDRetries(t *testing.T) {
	n, sys, _, _ := ownOutput(t)
	noOJD(n)
	sys.failNext, sys.failErr = 1, fmt.Errorf("%w: macOS made no virtual device", errHIDAccess)
	n.Pad(0, true, Pad{}, buttonsAuto)
	mustf(t, waitUntil(2*time.Second, func() bool { return n.Status().Own.NeedsInputMonitoring }), "a refusal without Input Monitoring: %+v", n.Status().Own)
	n.Pad(0, true, Pad{}, buttonsAuto)
	time.Sleep(50 * time.Millisecond)
	mustf(t, sys.count() == 0, "it waits before trying again")
	n.own.mu.Lock()
	n.own.retryAt[0] = time.Time{}
	n.own.mu.Unlock()
	n.Pad(0, true, Pad{}, buttonsAuto)
	mustf(t, waitUntil(2*time.Second, func() bool { return n.Live(0) }), "nothing else to show: it tries again: %+v", n.Status())
	mustf(t, !n.Status().Own.NeedsInputMonitoring, "it works now")
}

func TestOwnDualSenseThatMacOSDrops(t *testing.T) {
	n, sys, _, _ := ownOutput(t)
	noOJD(n)
	n.Pad(0, true, Pad{}, buttonsAuto)
	mustf(t, waitUntil(2*time.Second, func() bool { return n.Live(0) }), "up: %+v", n.Status())
	sys.setSendErr(errors.New("0xe00002d9"))
	mustf(t, waitUntil(2*time.Second, func() bool { return n.Status().Own.Failures == 1 && !n.Live(0) }), "the device must be given up: %+v", n.Status().Own)
	mustf(t, sys.device(t, 0).isClosed() && strings.Contains(n.Status().Own.Err, "macOS stopped taking its reports"), "own %+v", n.Status().Own)
}

func TestMacGamesOffTakesOwnControllersAway(t *testing.T) {
	n, sys, _, _ := ownOutput(t)
	n.Pad(0, true, Pad{}, buttonsAuto)
	mustf(t, waitUntil(2*time.Second, func() bool { return n.Live(0) }), "up")
	n.SetOff(true)
	mustf(t, waitUntil(2*time.Second, func() bool { return sys.device(t, 0).isClosed() && !n.Live(0) }), "switched off: gone")
	n.Pad(0, true, Pad{}, buttonsAuto)
	time.Sleep(100 * time.Millisecond)
	mustf(t, sys.count() == 1 && n.Status().Own.Off, "switched off: no new one")
	n.SetOff(false)
	n.Pad(0, true, Pad{}, buttonsAuto)
	mustf(t, waitUntil(2*time.Second, func() bool { return n.Live(0) && sys.count() == 2 }), "switched on again: %+v", n.Status())
	n.Close()
	mustf(t, sys.device(t, 1).isClosed(), "Close takes it away")
}

func TestMenuForOwnDualSense(t *testing.T) {
	setupBottles(t)
	a, _ := testApp(t)
	a.scanBottles(time.Now())
	noOJD(a.native)
	sys := &fakeHID{ready: true}
	a.native.setOwn(newVirtualPads(sys, nil, testSeed))
	t.Cleanup(a.native.Close)
	v := a.trayView(testEnv("ru"))
	mac := submenu(t, v.Items, "Игры для Mac")
	sw := entry(t, mac.Sub, "Виртуальный контроллер для игр Mac")
	mustf(t, sw.Checked && sw.Action != nil, "the switch %+v", sw)
	entry(t, mac.Sub, "Свой DualSense HaptiPad")
	mustf(t, !hasEntry(mac.Sub, "Скачать OpenJoystickDriver") && !hasEntry(v.Items, "Скачать OpenJoystickDriver"), "no need for OJD: %q", titles(mac.Sub))

	tb := startTestBridge(t, false)
	a.bridge = tb.Bridge
	attachNative(tb, a.native)
	newFakePhone(t, tb, testPhoneID, "Pixel").connect()
	mustf(t, waitUntil(3*time.Second, func() bool {
		v = a.trayView(testEnv("ru"))
		return hasEntry(v.Items, "Игры для Mac видят DualSense от HaptiPad")
	}), "menu %q", titles(v.Items))
	mustf(t, !hasEntry(v.Items, "Игры для Mac видят контроллер") && !hasEntry(v.Items, "Запусти игру в CrossOver"), "menu %q", titles(v.Items))
	entry(t, a.trayView(testEnv("en")).Items, "Mac games see HaptiPad's DualSense")
}

func TestMenuAsksInputMonitoringForOwnDualSense(t *testing.T) {
	setupBottles(t)
	a, _ := testApp(t)
	a.scanBottles(time.Now())
	noOJD(a.native)
	sys := &fakeHID{ready: true, failNext: 1000, failErr: fmt.Errorf("%w: macOS made no virtual device", errHIDAccess)}
	a.native.setOwn(newVirtualPads(sys, nil, testSeed))
	t.Cleanup(a.native.Close)
	tb := startTestBridge(t, false)
	a.bridge = tb.Bridge
	attachNative(tb, a.native)
	newFakePhone(t, tb, testPhoneID, "Pixel").connect()
	var opened string
	env := testEnv("ru")
	env.openURL = func(u string) { opened = u }
	var v trayView
	mustf(t, waitUntil(3*time.Second, func() bool {
		v = a.trayView(env)
		return hasEntry(v.Items, "⚠️ HaptiPad нужен «Мониторинг ввода»")
	}), "menu %q", titles(v.Items))
	entry(t, v.Items, "Разрешить HaptiPad «Мониторинг ввода»…").Action()
	mustf(t, opened == inputMonitoringURL && waitUntil(time.Second, func() bool { return sys.prompts() == 1 }), "opened %q, prompts %d", opened, sys.prompts())

	sys.mu.Lock()
	sys.failErr = errors.New("something else")
	sys.mu.Unlock()
	a.native.own.mu.Lock()
	a.native.own.retryAt[0] = time.Time{}
	a.native.own.mu.Unlock()
	mustf(t, waitUntil(3*time.Second, func() bool {
		v = a.trayView(testEnv("en"))
		return hasEntry(v.Items, "⚠️ HaptiPad's DualSense: the controller did not start: something else")
	}), "another problem is shown as it is: %q", titles(v.Items))
}
