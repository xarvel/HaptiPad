package main

// HaptiPad's own virtual DualSense for Mac games: one virtual HID device per player. macOS makes
// such devices only for apps signed with Apple's HID Virtual Device entitlement
// (com.apple.developer.hid.virtual.device); without it Ready is false, nothing here runs, and Mac
// games get OpenJoystickDriver's controller as before (native.go decides who gets which).
//
// The device is the one described in dualsense.go. The system is behind hidSystem: IOKit on a Mac
// (virtualhid_darwin.go), a fake in the tests.

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

type hidReportType uint32

const (
	hidInput   hidReportType = 0 // IOKit's kIOHIDReportTypeInput
	hidOutput  hidReportType = 1 // kIOHIDReportTypeOutput
	hidFeature hidReportType = 2 // kIOHIDReportTypeFeature
)

// hidDeviceSpec is what the system shows of a virtual HID device.
type hidDeviceSpec struct {
	VendorID, ProductID, Version  int
	Product, Manufacturer, Serial string
	Transport                     string
	Descriptor                    []byte
	UsagePage, Usage              int
	MaxInput, MaxOutput           int
	MaxFeature                    int
}

// hidHandler answers the system's requests to one device. It is called on the system's own
// thread: it answers at once and never calls into the bridge. data and buf belong to the system
// and are valid only during the call.
type hidHandler interface {
	// GetReport fills buf with the report, ID byte first, and says how long it is; false: no such report.
	GetReport(typ hidReportType, id byte, buf []byte) (int, bool)
	// SetReport takes a report the system sends; false: refused.
	SetReport(typ hidReportType, id byte, data []byte) bool
}

// hidDevice is one virtual HID device the system shows.
type hidDevice interface {
	Send(report []byte) error // an input report, ID byte first
	Close()                   // the device goes away
}

// hidSystem makes virtual HID devices.
type hidSystem interface {
	Ready() (bool, string) // this app may make them; if not, why
	Create(spec hidDeviceSpec, h hidHandler) (hidDevice, error)
	AskInputMonitoring() // the system's prompt that puts the app into Input Monitoring
}

// errHIDAccess: macOS refused the device while HaptiPad has no Input Monitoring. OpenJoystickDriver's
// virtual controller needed it on macOS 27.2.1; whether ours does, only a real Mac can tell.
var errHIDAccess = errors.New("HaptiPad has no Input Monitoring")

// noHID is a system without virtual HID devices.
type noHID struct{ why string }

func (n noHID) Ready() (bool, string) { return false, n.why }
func (n noHID) Create(hidDeviceSpec, hidHandler) (hidDevice, error) {
	return nil, errors.New(n.why)
}
func (noHID) AskInputMonitoring() {}

const (
	// how often a report goes out while nothing changes: a real DualSense sends one every 4 ms
	// over USB (SDL: 250 Hz); half that keeps SDL's first read (16 ms) fed and costs little
	dsReportEvery   = 8 * time.Millisecond
	dsSendFailures  = 25               // input reports in a row the system refused: the device is gone
	dsRumbleHoldMax = 30 * time.Second // rumble with no word from the game this long: the game died
)

// OwnPadStatus is one player's own DualSense, for diagnostics.
type OwnPadStatus struct {
	Slot     int
	State    string
	Seconds  int
	Outputs  int    // output reports from the system
	Heavy    uint8  // the heavy (left) motor as the game set it
	Light    uint8  // the light (right) motor
	Lightbar string // "#rrggbb" as the system set it, "" before
	Players  int    // the player LEDs as set, -1 before
	Asked    string // feature reports the system asked for: "05:2 09:1 20:1"
}

// OwnStatus is how HaptiPad's own DualSense stands.
type OwnStatus struct {
	Ready                bool   // the app has the entitlement and macOS has the API
	Why                  string // why not
	Off                  bool
	Live                 int // controllers games can see now
	Err                  string
	ErrAt                time.Time
	NeedsInputMonitoring bool // the last failure looks like missing Input Monitoring
	Starts, Failures     int
	Pads                 []OwnPadStatus
}

// virtualPads is HaptiPad's own DualSense for every player. Its lock comes after NativeOutput's:
// nothing here calls into NativeOutput or the bridge while holding it.
type virtualPads struct {
	sys   hidSystem
	logf  func(string)
	seed  [16]byte // per install: the controllers' addresses
	ready bool
	why   string

	mu      sync.Mutex
	rumble  func(slot int, left, right uint16)
	pads    [maxSlots]*virtualPad
	failed  [maxSlots]int // failures in a row, per slot, until the phone leaves
	retryAt [maxSlots]time.Time
	// the last failure of each player's controller, until it works or the phone leaves: another
	// phone is not told about it
	errs     [maxSlots]string
	errAts   [maxSlots]time.Time
	accesses [maxSlots]bool
	// one controller per player at a time: a new device waits for these to be gone
	prev     [maxSlots]<-chan struct{} // the player's device before this one
	hold     [maxSlots]<-chan struct{} // another controller of the player (OpenJoystickDriver's feed)
	asked    map[byte]bool             // feature reports logged already
	outSeen  bool                      // the first output report is in the log
	starts   int
	failures int
	off      bool
	closed   bool
	running  sync.WaitGroup
}

type virtualPad struct {
	v     *virtualPads
	slot  int
	mac   [6]byte
	wake  chan struct{}
	stop  chan struct{}
	done  chan struct{}
	after [2]<-chan struct{} // the player's controllers that must be gone before this one is made
	since time.Time
	// under virtualPads.mu
	pad          Pad
	state        feedState
	last         [dsInputSize]byte // the newest input report: GET_REPORT (input) answers it
	heavy, light uint8             // the motors the game asks for
	rumbleAt     time.Time         // when it last said so
	outputs      int
	lightbar     string
	players      int
	asked        map[byte]int
}

func newVirtualPads(sys hidSystem, logf func(string), seed [16]byte) *virtualPads {
	v := &virtualPads{sys: sys, logf: logf, seed: seed, asked: map[byte]bool{}}
	if sys != nil {
		v.ready, v.why = sys.Ready()
	}
	if v.ready {
		v.log("🕹️ HaptiPad has Apple's HID Virtual Device entitlement: Mac games get its own DualSense")
	}
	return v
}

func (v *virtualPads) log(format string, args ...any) {
	if v.logf != nil {
		v.logf(fmt.Sprintf(format, args...))
	}
}

// SetRumble says where the game's rumble goes (the bridge); nil drops it.
func (v *virtualPads) SetRumble(f func(slot int, left, right uint16)) {
	v.mu.Lock()
	v.rumble = f
	v.mu.Unlock()
}

// Ready says whether the app can give Mac games its own DualSense at all.
func (v *virtualPads) Ready() bool { return v != nil && v.ready }

// Usable says whether a controller for this player may be made now (not in a pause after a failure).
func (v *virtualPads) Usable(slot int) bool {
	if !v.Ready() {
		return false
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return !v.off && !v.closed && !time.Now().Before(v.retryAt[slot])
}

// FailedFor says whether this player's controller failed since the phone came.
func (v *virtualPads) FailedFor(slot int) bool {
	if !v.Ready() {
		return false
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.failed[slot] > 0
}

// Live says whether games can see this player's controller.
func (v *virtualPads) Live(slot int) bool {
	if !v.Ready() || slot < 0 || slot >= maxSlots {
		return false
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	p := v.pads[slot]
	return p != nil && p.state == feedLive
}

// After names another controller of this player that is on its way out (OpenJoystickDriver's
// feed): the player's next DualSense is made only once done is closed, so a game never sees two
// controllers for one player. It waits no longer than a feed is given to stop.
func (v *virtualPads) After(slot int, done <-chan struct{}) {
	if !v.Ready() || slot < 0 || slot >= maxSlots {
		return
	}
	v.mu.Lock()
	v.hold[slot] = done
	v.mu.Unlock()
}

// Pad gives the player's controller the newest state; use false takes the controller away (the
// phone left, or the player is OpenJoystickDriver's now). connected false also forgets the
// player's failures: the next phone starts afresh.
func (v *virtualPads) Pad(slot int, connected, use bool, pad Pad) {
	if !v.Ready() || slot < 0 || slot >= maxSlots {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if !connected {
		v.failed[slot], v.retryAt[slot] = 0, time.Time{}
		v.errs[slot], v.accesses[slot] = "", false
	}
	p := v.pads[slot]
	if !use || v.off || v.closed {
		if p != nil {
			v.pads[slot] = nil
			close(p.stop)
		}
		return
	}
	now := time.Now()
	if p == nil {
		if now.Before(v.retryAt[slot]) {
			return
		}
		p = &virtualPad{v: v, slot: slot, mac: dsMAC(v.seed, slot), wake: make(chan struct{}, 1), stop: make(chan struct{}),
			done: make(chan struct{}), since: now, state: feedStarting, players: -1, asked: map[byte]int{}}
		p.last = dsInputReport(Pad{}, 0, 0)
		p.after = [2]<-chan struct{}{v.prev[slot], v.hold[slot]}
		v.prev[slot], v.hold[slot] = p.done, nil
		v.pads[slot] = p
		v.starts++
		v.running.Add(1)
		go v.run(p)
	}
	if p.pad != pad {
		p.pad = pad
		select {
		case p.wake <- struct{}{}:
		default:
		}
	}
}

// SetOff takes every controller away while Mac games are switched off.
func (v *virtualPads) SetOff(off bool) {
	if v == nil {
		return
	}
	v.mu.Lock()
	v.off = off
	if off {
		v.stopAllLocked()
	}
	v.errs, v.accesses, v.failed, v.retryAt = [maxSlots]string{}, [maxSlots]bool{}, [maxSlots]int{}, [maxSlots]time.Time{}
	v.mu.Unlock()
}

func (v *virtualPads) stopAllLocked() {
	for i, p := range v.pads {
		if p != nil {
			v.pads[i] = nil
			close(p.stop)
		}
	}
}

// Close takes every controller away and waits a little for them.
func (v *virtualPads) Close() {
	if v == nil {
		return
	}
	v.mu.Lock()
	v.closed = true
	v.stopAllLocked()
	v.mu.Unlock()
	done := make(chan struct{})
	go func() { v.running.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(feedStopWait + time.Second):
	}
}

// AskInputMonitoring shows the system's Input Monitoring prompt; it may wait for the answer, so it
// runs on its own.
func (v *virtualPads) AskInputMonitoring() {
	if v != nil && v.sys != nil {
		go v.sys.AskInputMonitoring()
	}
}

// Status is a copy of how things stand.
func (v *virtualPads) Status() OwnStatus {
	if v == nil {
		return OwnStatus{}
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	s := OwnStatus{Ready: v.ready, Why: v.why, Off: v.off, Starts: v.starts, Failures: v.failures}
	for slot, e := range v.errs { // the newest failure among the players who are here
		if e != "" && (s.Err == "" || v.errAts[slot].After(s.ErrAt)) {
			s.Err, s.ErrAt, s.NeedsInputMonitoring = e, v.errAts[slot], v.accesses[slot]
		}
	}
	now := time.Now()
	for _, p := range v.pads {
		if p == nil {
			continue
		}
		if p.state == feedLive {
			s.Live++
		}
		var asked []string
		for id, n := range p.asked {
			asked = append(asked, fmt.Sprintf("%02x:%d", id, n))
		}
		sort.Strings(asked)
		s.Pads = append(s.Pads, OwnPadStatus{Slot: p.slot, State: string(p.state), Seconds: int(now.Sub(p.since).Seconds()),
			Outputs: p.outputs, Heavy: p.heavy, Light: p.light, Lightbar: p.lightbar, Players: p.players, Asked: strings.Join(asked, " ")})
	}
	return s
}

// run makes the player's device and feeds it until the controller is taken away.
func (v *virtualPads) run(p *virtualPad) {
	defer v.running.Done()
	defer close(p.done)
	for _, gone := range p.after {
		if gone == nil {
			continue
		}
		wait := time.NewTimer(feedStopWait + time.Second)
		select {
		case <-gone:
		case <-wait.C: // it never went: better two controllers than none
		case <-p.stop:
			wait.Stop()
			v.ended(p, true, nil)
			return
		}
		wait.Stop()
	}
	dev, err := v.sys.Create(dsDeviceSpec(p.mac), p)
	if err != nil {
		v.ended(p, false, fmt.Errorf("the controller did not start: %w", err))
		return
	}
	tick := time.NewTicker(dsReportEvery)
	defer tick.Stop()
	var counter uint32
	var sentL, sentR uint16
	var sentAt time.Time
	fails := 0
	var failure error
	for failure == nil {
		select {
		case <-p.stop:
			dev.Close()
			v.stopRumble(p.slot, sentL, sentR)
			v.ended(p, true, nil)
			return
		case <-p.wake:
		case <-tick.C:
		}
		now := time.Now()
		v.mu.Lock()
		pad, heavy, light, at, toRumble := p.pad, p.heavy, p.light, p.rumbleAt, v.rumble
		v.mu.Unlock()
		report := dsInputReport(pad, counter, now.Sub(p.since))
		counter++
		if err := dev.Send(report[:]); err != nil {
			if fails++; fails >= dsSendFailures {
				failure = fmt.Errorf("macOS stopped taking its reports: %w", err)
			}
		} else {
			fails = 0
			v.mu.Lock()
			p.last = report
			first := p.state != feedLive
			if first {
				p.state = feedLive
				v.errs[p.slot], v.accesses[p.slot], v.failed[p.slot] = "", false, 0
			}
			v.mu.Unlock()
			if first {
				v.log("🕹️ Mac games: HaptiPad's DualSense (✕○□△) for player %d is on", p.slot+1)
			}
		}
		// the game's rumble: on at once, repeated so the bridge keeps it (it forgets after 1.5 s)
		l, r := uint16(heavy)*257, uint16(light)*257
		if (l != 0 || r != 0) && now.Sub(at) > dsRumbleHoldMax {
			l, r = 0, 0
		}
		if toRumble != nil && (l != sentL || r != sentR || ((l != 0 || r != 0) && now.Sub(sentAt) >= rumbleRepeat)) {
			toRumble(p.slot, l, r)
			sentL, sentR, sentAt = l, r, now
		}
	}
	dev.Close()
	v.stopRumble(p.slot, sentL, sentR)
	v.ended(p, false, failure)
}

func (v *virtualPads) stopRumble(slot int, l, r uint16) {
	v.mu.Lock()
	toRumble := v.rumble
	v.mu.Unlock()
	if toRumble != nil && (l != 0 || r != 0) {
		toRumble(slot, 0, 0)
	}
}

// ended records how a controller ended: on purpose (taken away) or on its own.
func (v *virtualPads) ended(p *virtualPad, onPurpose bool, err error) {
	now := time.Now()
	v.mu.Lock()
	if v.pads[p.slot] == p {
		v.pads[p.slot] = nil
	}
	wasLive := p.state == feedLive
	p.state = feedOff
	if onPurpose {
		v.mu.Unlock()
		if wasLive {
			v.log("🕹️ Mac games: HaptiPad's DualSense for player %d is off", p.slot+1)
		}
		return
	}
	v.failed[p.slot]++
	v.failures++
	wait := []time.Duration{3 * time.Second, 10 * time.Second, 30 * time.Second, time.Minute}[min(v.failed[p.slot], 4)-1]
	v.retryAt[p.slot] = now.Add(wait)
	why := shorten(err.Error(), 200)
	v.errs[p.slot], v.errAts[p.slot], v.accesses[p.slot] = why, now, errors.Is(err, errHIDAccess)
	v.mu.Unlock()
	v.log("⚠️  HaptiPad's DualSense for player %d: %s", p.slot+1, why)
}

// ---- the system's requests (on its thread) ----

func (p *virtualPad) GetReport(typ hidReportType, id byte, buf []byte) (int, bool) {
	switch typ {
	case hidFeature:
		r, ok := dsFeature(id, p.mac)
		v := p.v
		v.mu.Lock()
		p.asked[id]++
		first := !v.asked[id]
		v.asked[id] = true
		v.mu.Unlock()
		if first { // which ones macOS asks for is worth knowing: once per launch and ID
			v.log("🕹️ HaptiPad's DualSense: the system asked for feature report 0x%02x (%s)", id, map[bool]string{true: "answered", false: "not one of its reports"}[ok])
		}
		if !ok {
			return 0, false
		}
		return copy(buf, r), true
	case hidInput:
		if id != dsInputID {
			return 0, false
		}
		p.v.mu.Lock()
		last := p.last
		p.v.mu.Unlock()
		return copy(buf, last[:]), true
	}
	return 0, false
}

func (p *virtualPad) SetReport(typ hidReportType, id byte, data []byte) bool {
	switch typ {
	case hidOutput:
		o, ok := parseDSOutput(id, data)
		v := p.v
		v.mu.Lock()
		first := !v.outSeen
		v.outSeen = true
		v.mu.Unlock()
		if first { // how macOS hands output reports over (with the ID byte or not) is worth knowing: once per launch
			head := -1
			if len(data) > 0 {
				head = int(data[0])
			}
			v.log("🕹️ HaptiPad's DualSense: the first output report from the system: ID 0x%02x, %d bytes, first byte %#02x (%s)",
				id, len(data), head, map[bool]string{true: "read", false: "not read"}[ok])
		}
		if !ok {
			return false
		}
		v.mu.Lock()
		p.outputs++
		changed := false
		if o.Rumble {
			changed = o.Heavy != p.heavy || o.Light != p.light
			p.heavy, p.light, p.rumbleAt = o.Heavy, o.Light, time.Now()
		}
		if o.Lightbar {
			p.lightbar = fmt.Sprintf("#%02x%02x%02x", o.R, o.G, o.B)
		}
		if o.PlayerLEDs {
			p.players = int(o.Players)
		}
		v.mu.Unlock()
		if changed {
			select {
			case p.wake <- struct{}{}:
			default:
			}
		}
		return true
	case hidFeature:
		_, ok := dsReportSizes[hidFeature][id]
		return ok // taken and ignored, as long as the controller has it
	}
	return false
}
