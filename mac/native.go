package main

// Mac games: a virtual Xbox controller through OpenJoystickDriver.
//
// Native Mac games (Steam for Mac, the App Store, GOG) read controllers through Apple's
// GameController framework, which the XInput DLL cannot reach, and macOS lets an app publish a
// virtual gamepad only with an entitlement Apple grants on request. OpenJoystickDriver (OJD,
// MPL-2.0, github.com/OpenJoystickDriver/OpenJoystickDriver) has one. Its command-line tool
//
//	ojd virtual feed --as game-controller-compatible --json
//
// publishes an Xbox Wireless Controller that GameController games see, takes one JSON frame per
// line on standard input and prints one line for each rumble command the game sends. HaptiPad
// runs one feed per connected phone while OJD is installed, at most four, as OJD allows. OJD's
// service runs inside its menu bar app, so that app has to be open.
//
// A phone that asks for shapes on its buttons (✕○□△) gets `--as in-control-compatible`, a
// DualShock 4 that GameController games show with PlayStation glyphs, where OJD has it (not in
// 0.6.0-alpha.3). Without it the feed fails at once with a usage error, and HaptiPad stays with
// the Xbox controller until it is restarted.
//
// Signed with Apple's HID Virtual Device entitlement (the release is), HaptiPad shows Mac games its
// own DualSense instead (virtualpad.go): to every phone that asks for shapes or for what the game
// shows, and to a phone that asks for letters while OJD is not there. A phone that asks for letters
// keeps OJD's Xbox controller. A build signed without the entitlement uses OJD for every phone.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	ojdReleasesURL = "https://github.com/OpenJoystickDriver/OpenJoystickDriver/releases/latest"
	ojdLetters     = "game-controller-compatible" // Xbox Wireless Controller: A B X Y
	ojdShapes      = "in-control-compatible"      // DualShock 4: ✕○□△ (newer OJD only)
	macGamesOff    = "mac-games-off"              // in configDir: someone switched Mac games off in the menu

	feedTick      = 250 * time.Millisecond
	feedKeepAlive = time.Second     // a frame at least this often; OJD drops a feed after 2 s
	feedStopWait  = 2 * time.Second // after standard input closes, then it is killed
	feedLiveAfter = time.Second     // a feed running this long is shown to games
	feedQuickEnd  = 3 * time.Second // a feed that ends sooner did not work
	feedStableFor = 30 * time.Second
	ojdLookEvery  = 30 * time.Second // how often a missing OJD is looked for again
	ojdOpenEvery  = 10 * time.Minute // how often HaptiPad may open OJD's app by itself
	rumbleRepeat  = 400 * time.Millisecond
)

// ojdTool is how to run OJD's command-line tool.
type ojdTool struct {
	Path  string // the file to run
	Argv0 string // the name it runs under: OJD's app executable is the tool when called ojd
	App   string // OpenJoystickDriver.app, "" if unknown
	Via   string // "link" (an ojd link on disk), "app" (straight from the app) or "env"
}

func isExecutable(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0
}

// appOf is the .app around path, or "".
func appOf(path string) string {
	for dir := path; dir != "/" && dir != "."; dir = filepath.Dir(dir) {
		if strings.HasSuffix(dir, ".app") {
			return dir
		}
	}
	return ""
}

var plistExecutable = regexp.MustCompile(`<key>CFBundleExecutable</key>\s*<string>([^<]+)</string>`)

// bundleExecutable is the main executable of an .app, or "".
func bundleExecutable(app string) string {
	data, err := os.ReadFile(filepath.Join(app, "Contents", "Info.plist"))
	if err != nil {
		return ""
	}
	if m := plistExecutable.FindSubmatch(data); m != nil {
		return filepath.Join(app, "Contents", "MacOS", string(m[1]))
	}
	return ""
}

// findOJD looks for the ojd link the app installs, then for the app itself.
func findOJD() (ojdTool, bool) {
	if env := os.Getenv("HAPTIPAD_OJD"); env != "" {
		return ojdTool{Path: env, Argv0: env, Via: "env"}, isExecutable(env)
	}
	home, _ := os.UserHomeDir()
	for _, p := range []string{"/usr/local/bin/ojd", "/opt/homebrew/bin/ojd", filepath.Join(home, ".local", "bin", "ojd")} {
		if isExecutable(p) {
			t := ojdTool{Path: p, Argv0: p, Via: "link"}
			if r, err := filepath.EvalSymlinks(p); err == nil {
				t.App = appOf(r)
			}
			return t, true
		}
	}
	for _, app := range []string{"/Applications/OpenJoystickDriver.app", filepath.Join(home, "Applications", "OpenJoystickDriver.app")} {
		if exe := bundleExecutable(app); exe != "" && isExecutable(exe) {
			return ojdTool{Path: exe, Argv0: "ojd", App: app, Via: "app"}, true
		}
	}
	return ojdTool{}, false
}

// ---- frames ----

// The XInput buttons and the names OJD gives the same controls.
var ojdButtons = []struct {
	bit  uint16
	name string
}{
	{0x1000, "South"}, {0x2000, "East"}, {0x4000, "West"}, {0x8000, "North"},
	{0x0100, "LeftShoulder"}, {0x0200, "RightShoulder"},
	{0x0020, "Back"}, {0x0010, "Start"}, {0x0400, "Guide"},
	{0x0040, "LeftStickClick"}, {0x0080, "RightStickClick"},
}

var ojdDpad = []struct {
	bit  uint16
	name string
}{
	{0x0001, "DpadUp"}, {0x0002, "DpadDown"}, {0x0004, "DpadLeft"}, {0x0008, "DpadRight"},
}

type ojdFrameJSON struct {
	Buttons []string           `json:"buttons,omitempty"`
	Dpad    []string           `json:"dpad,omitempty"`
	Axes    map[string]float64 `json:"axes,omitempty"`
}

// stick turns an XInput stick value into OJD's -1…1.
func stick(v int16) float64 {
	return math.Round(max(-1, float64(v)/32767)*10000) / 10000
}

// ojdFrame is one line for `ojd virtual feed`: sticks run from -1 to 1 with Y pointing down,
// triggers from 0 to 1, and a missing control is at rest.
func ojdFrame(p Pad) string {
	var f ojdFrameJSON
	for _, b := range ojdButtons {
		if p.Buttons&b.bit != 0 {
			f.Buttons = append(f.Buttons, b.name)
		}
	}
	for _, d := range ojdDpad {
		if p.Buttons&d.bit != 0 {
			f.Dpad = append(f.Dpad, d.name)
		}
	}
	axes := map[string]float64{}
	set := func(name string, v float64) {
		if v != 0 {
			axes[name] = v
		}
	}
	set("LeftStickX", stick(p.LX))
	set("LeftStickY", -stick(p.LY))
	set("RightStickX", stick(p.RX))
	set("RightStickY", -stick(p.RY))
	set("LeftTrigger", math.Round(float64(p.LT)/255*10000)/10000)
	set("RightTrigger", math.Round(float64(p.RT)/255*10000)/10000)
	if len(axes) > 0 {
		f.Axes = axes
	}
	out, _ := json.Marshal(f) // map keys come out sorted: the same pad is the same line
	return string(out)
}

// ---- rumble from the game ----

type ojdRumble struct {
	stop        bool
	left, right uint16        // the low- and high-frequency motors
	duration    time.Duration // 0: held until the next command
}

// rumbleLevel reads one intensity: OJD writes 0…65535, a fraction is taken as 0…1 too.
func rumbleLevel(v any) uint16 {
	f, ok := v.(float64)
	if !ok || f <= 0 {
		return 0
	}
	if f <= 1 && f != math.Trunc(f) {
		f *= 65535
	}
	return uint16(min(f, 65535))
}

// parseOJDRumble reads a RumbleCommand line of `ojd virtual feed --json`.
func parseOJDRumble(line []byte) (ojdRumble, bool) {
	var m map[string]any
	if json.Unmarshal(bytes.TrimSpace(line), &m) != nil {
		return ojdRumble{}, false
	}
	if k, _ := m["kind"].(string); k != "" && k != "RumbleCommand" {
		return ojdRumble{}, false
	}
	switch t, _ := m["type"].(string); t {
	case "StopRumble", "stop-rumble":
		return ojdRumble{stop: true}, true
	case "SetRumble", "set-rumble":
		in, _ := m["intensities"].(map[string]any)
		r := ojdRumble{left: rumbleLevel(in["lowFrequency"]), right: rumbleLevel(in["highFrequency"])}
		if ms, ok := m["durationMilliseconds"].(float64); ok && ms > 0 {
			r.duration = time.Duration(ms) * time.Millisecond
		}
		return r, true
	}
	return ojdRumble{}, false
}

// ---- feeds ----

type feedState string

const (
	feedOff      feedState = ""
	feedStarting feedState = "starting"
	feedLive     feedState = "live"
	feedFailed   feedState = "failed"
)

// tailBuffer keeps the last bytes written to it.
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > 2048 {
		t.buf = t.buf[len(t.buf)-2048:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.buf))
}

type ojdFeed struct {
	slot    int
	persona string // ojdLetters or ojdShapes
	wake    chan struct{}
	stop    chan struct{}
	done    chan struct{}
	since   time.Time
	// only runFeed's goroutine
	announced bool
	// under NativeOutput.mu
	pad    Pad
	state  feedState
	rumble *ojdRumble // the last command the game sent, not yet played
}

// FeedStatus is one player's virtual gamepad, for the menu and diagnostics.
type FeedStatus struct {
	Slot    int    `json:"slot"`
	State   string `json:"state"`
	Shapes  bool   `json:"shapes"`        // a DualShock 4 or DualSense (✕○□△), not an Xbox controller
	Own     bool   `json:"own,omitempty"` // HaptiPad's own DualSense, not OJD's
	Seconds int    `json:"seconds,omitempty"`
}

// NativeStatus is how Mac games stand.
type NativeStatus struct {
	Off       bool         // switched off in the menu
	Found     bool         // OJD is installed
	Via       string       // how HaptiPad runs it
	App       string       // OpenJoystickDriver.app
	Live      int          // virtual gamepads games can see now
	Shapes    int          // of them, with shapes on the buttons
	NoShapes  bool         // this OJD has no controller with shapes
	Feeds     []FeedStatus // every slot with a phone
	Err       string       // the last problem, "" once a feed works
	ErrAt     time.Time
	Starts    int // feeds started since launch
	Failures  int // feeds that ended on their own
	LastStart time.Time
	Own       OwnStatus // HaptiPad's own DualSense; Live and Shapes above count its controllers too
}

// NativeOutput drives one OJD feed per connected phone. Pad is called by the bridge with its own
// lock held, so nothing here calls back into the bridge while holding mu.
type NativeOutput struct {
	logf    func(string)
	find    func() (ojdTool, bool)
	openApp func(app string) // opens OJD's app; nil: never
	offPath string           // the marker file that keeps Mac games off

	mu       sync.Mutex
	rumble   func(slot int, left, right uint16)
	off      bool
	tool     ojdTool
	found    bool
	lookedAt time.Time
	feeds    [maxSlots]*ojdFeed
	failed   [maxSlots]int       // failures in a row, per slot
	retryAt  [maxSlots]time.Time // no new feed before this
	err      string
	errAt    time.Time
	openedAt time.Time
	starts   int
	failures int
	lastRun  time.Time
	closed   bool
	running  sync.WaitGroup
	noShapes bool // OJD refused the DualShock 4 persona
	shapesOK bool // a DualShock 4 feed has worked
	wine     int  // Wine games that have the phones now (the bridge says)

	own *virtualPads // HaptiPad's own DualSense; nil or not Ready: OJD only
}

func newNativeOutput(logf func(string), offPath string, openApp func(string)) *NativeOutput {
	n := &NativeOutput{logf: logf, find: findOJD, openApp: openApp, offPath: offPath}
	n.off = offPath != "" && fileExists(offPath)
	return n
}

// SetRumble says where the game's rumble goes (the bridge); nil drops it.
func (n *NativeOutput) SetRumble(f func(slot int, left, right uint16)) {
	n.mu.Lock()
	n.rumble = f
	own := n.own
	n.mu.Unlock()
	if own != nil {
		own.SetRumble(f)
	}
}

// setOwn gives Mac games HaptiPad's own DualSense where it is Ready; before the bridge runs.
func (n *NativeOutput) setOwn(v *virtualPads) {
	n.mu.Lock()
	n.own = v
	f, off := n.rumble, n.off
	n.mu.Unlock()
	if v != nil {
		v.SetRumble(f)
		if off {
			v.SetOff(true)
		}
	}
}

// WineGames is how many Wine games have the phones now; the bridge sends every player's Pad after it.
func (n *NativeOutput) WineGames(games int) {
	n.mu.Lock()
	was := n.wine
	n.wine = games
	own := n.own.Ready() && !n.off
	n.mu.Unlock()
	if own && (was > 0) != (games > 0) {
		n.log("🕹️ Mac games: %s", map[bool]string{
			true:  "a game in CrossOver has the phones, HaptiPad's own DualSense waits until it is gone",
			false: "no game in CrossOver any more, HaptiPad's own DualSense is back",
		}[games > 0])
	}
}

// ownForLocked says whether this player gets HaptiPad's own DualSense rather than an OJD feed:
// with the entitlement every player does, except a phone that asks for letters while OJD can show
// the Xbox controller, except while OJD's working controller stands in for ours that failed
// for this phone, and except while a Wine game has the phones: Wine takes every HID gamepad of
// the Mac, a DualSense as raw HID (winebus.sys), so the Windows game would get the phone twice,
// through HaptiPad's DLL and as the DualSense. Then it is as without the entitlement. Launchers
// that read XInput (Steam, Ubisoft Connect: launchers.go) are not counted by the bridge.
func (n *NativeOutput) ownForLocked(slot int, buttons byte) bool {
	v := n.own
	if !v.Ready() || n.wine > 0 {
		return false
	}
	if buttons == buttonsLetters && n.lookLocked(time.Now()) {
		return false
	}
	if f := n.feeds[slot]; f != nil && f.state == feedLive && v.FailedFor(slot) {
		return false
	}
	return v.Usable(slot)
}

func (n *NativeOutput) log(format string, args ...any) {
	if n.logf != nil {
		n.logf(fmt.Sprintf(format, args...))
	}
}

// lookLocked finds OJD, again every 30 s while it is missing.
func (n *NativeOutput) lookLocked(now time.Time) bool {
	if n.found || (!n.lookedAt.IsZero() && now.Sub(n.lookedAt) < ojdLookEvery) {
		return n.found
	}
	n.lookedAt = now
	n.tool, n.found = n.find()
	if n.found {
		n.log("🕹️ OpenJoystickDriver found (%s): Mac games get a virtual Xbox controller", n.tool.Via)
	}
	return n.found
}

// Pad is the newest state of a player; connected is false once the phone has left. buttons is
// what the phone asks for: shapes get HaptiPad's own DualSense, or the DualShock 4 where OJD has
// it.
func (n *NativeOutput) Pad(slot int, connected bool, pad Pad, buttons byte) {
	if slot < 0 || slot >= maxSlots {
		return
	}
	n.mu.Lock()
	own := connected && !n.off && !n.closed && n.ownForLocked(slot, buttons)
	var leaving <-chan struct{}
	if f := n.feeds[slot]; own && f != nil {
		n.feeds[slot] = nil // HaptiPad's own DualSense takes the player over...
		close(f.stop)
		leaving = f.done // ...once OJD's controller is gone: never two for one player
	} else if !own {
		n.feedLocked(slot, connected, pad, buttons)
	}
	v := n.own
	n.mu.Unlock()
	// after n.mu: the order is n.mu, then the own DualSense's lock
	if leaving != nil {
		v.After(slot, leaving)
	}
	v.Pad(slot, connected, own, pad)
}

// feedLocked keeps the player's OJD feed in step with the phone.
func (n *NativeOutput) feedLocked(slot int, connected bool, pad Pad, buttons byte) {
	f := n.feeds[slot]
	want := ojdLetters
	if buttons == buttonsShapes && !n.noShapes {
		want = ojdShapes
	}
	if f != nil && connected && f.persona != want {
		n.feeds[slot] = nil // the other controller: this one ends on purpose, the new one starts now
		close(f.stop)
		f = nil
		n.retryAt[slot] = time.Time{}
	}
	if !connected || n.off || n.closed {
		if f != nil {
			n.feeds[slot] = nil
			close(f.stop)
		}
		if !connected {
			n.failed[slot], n.retryAt[slot] = 0, time.Time{}
		}
		return
	}
	now := time.Now()
	if f == nil {
		if now.Before(n.retryAt[slot]) || !n.lookLocked(now) {
			return
		}
		f = &ojdFeed{slot: slot, persona: want, wake: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{}), since: now, state: feedStarting}
		n.feeds[slot] = f
		n.starts++
		n.lastRun = now
		n.running.Add(1)
		go n.runFeed(f, n.tool)
	}
	if f.pad != pad {
		f.pad = pad
		select {
		case f.wake <- struct{}{}:
		default:
		}
	}
}

// Live says whether games can see the virtual gamepad of this player.
func (n *NativeOutput) Live(slot int) bool {
	if n == nil || slot < 0 || slot >= maxSlots {
		return false
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	f := n.feeds[slot]
	return (f != nil && f.state == feedLive) || n.own.Live(slot)
}

// Shapes says whether games see this player's virtual gamepad with shapes on its buttons.
func (n *NativeOutput) Shapes(slot int) bool {
	if n == nil || slot < 0 || slot >= maxSlots {
		return false
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	f := n.feeds[slot]
	return (f != nil && f.state == feedLive && f.persona == ojdShapes) || n.own.Live(slot)
}

// CanShapes says whether a controller with shapes can be shown: HaptiPad's own DualSense, or one
// that has worked with this OJD.
func (n *NativeOutput) CanShapes() bool {
	if n == nil {
		return false
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	return (n.found && n.shapesOK && !n.noShapes) || n.own.Ready()
}

// AskInputMonitoring shows the system's Input Monitoring prompt for HaptiPad's own DualSense.
func (n *NativeOutput) AskInputMonitoring() {
	if n == nil {
		return
	}
	n.mu.Lock()
	own := n.own
	n.mu.Unlock()
	own.AskInputMonitoring()
}

// Status is a copy of how things stand.
func (n *NativeOutput) Status() NativeStatus {
	if n == nil {
		return NativeStatus{}
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.lookLocked(time.Now())
	s := NativeStatus{Off: n.off, Found: n.found, Via: n.tool.Via, App: n.tool.App, Err: n.err, ErrAt: n.errAt,
		Starts: n.starts, Failures: n.failures, LastStart: n.lastRun, NoShapes: n.noShapes}
	now := time.Now()
	for i, f := range n.feeds {
		if f == nil {
			continue
		}
		shapes := f.persona == ojdShapes
		if f.state == feedLive {
			s.Live++
			if shapes {
				s.Shapes++
			}
		}
		s.Feeds = append(s.Feeds, FeedStatus{Slot: i, State: string(f.state), Shapes: shapes, Seconds: int(now.Sub(f.since).Seconds())})
	}
	if n.own.Ready() {
		s.Own = n.own.Status()
		s.Live += s.Own.Live
		s.Shapes += s.Own.Live
		for _, p := range s.Own.Pads {
			s.Feeds = append(s.Feeds, FeedStatus{Slot: p.Slot, State: p.State, Shapes: true, Own: true, Seconds: p.Seconds})
		}
	} else if n.own != nil {
		s.Own = OwnStatus{Why: n.own.why}
	}
	return s
}

// SetOff switches Mac games off (or back on) and remembers it.
func (n *NativeOutput) SetOff(off bool) {
	n.mu.Lock()
	n.off = off
	if off {
		for i, f := range n.feeds {
			if f != nil {
				n.feeds[i] = nil
				close(f.stop)
			}
		}
	}
	n.err, n.failed, n.retryAt = "", [maxSlots]int{}, [maxSlots]time.Time{}
	path, own := n.offPath, n.own
	n.mu.Unlock()
	own.SetOff(off)
	if path != "" {
		if off {
			_ = os.WriteFile(path, []byte("HaptiPad gives Mac games no virtual gamepad until this is switched back on in its menu.\n"), 0o644)
		} else {
			_ = os.Remove(path)
		}
	}
	n.log("🕹️ Mac games: virtual gamepad %s", map[bool]string{true: "switched off", false: "switched on"}[off])
}

// Close ends every feed and waits a little for them.
func (n *NativeOutput) Close() {
	n.mu.Lock()
	n.closed = true
	for i, f := range n.feeds {
		if f != nil {
			n.feeds[i] = nil
			close(f.stop)
		}
	}
	own := n.own
	n.mu.Unlock()
	own.Close()
	done := make(chan struct{})
	go func() { n.running.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(feedStopWait + time.Second):
	}
}

// OpenOJD opens OJD's app, whose service the feeds need.
func (n *NativeOutput) OpenOJD() {
	n.mu.Lock()
	app, open := n.tool.App, n.openApp
	n.openedAt = time.Now()
	n.mu.Unlock()
	if app != "" && open != nil {
		open(app)
	}
}

var ojdNoise = regexp.MustCompile(`\s+`)

// whyEnded is one short line from what the feed printed on standard error.
func whyEnded(stderr string, err error) string {
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	msg := ""
	for i := len(lines) - 1; i >= 0 && msg == ""; i-- {
		msg = strings.TrimSpace(lines[i])
	}
	if msg == "" && err != nil {
		msg = err.Error()
	}
	if msg == "" {
		msg = "the feed ended"
	}
	return shorten(ojdNoise.ReplaceAllString(msg, " "), 200)
}

func serviceDown(msg string) bool {
	m := strings.ToLower(msg)
	return strings.Contains(m, "service") && (strings.Contains(m, "not running") || strings.Contains(m, "can't be reached") ||
		strings.Contains(m, "cannot be reached") || strings.Contains(m, "stopped") || strings.Contains(m, "connect"))
}

func (n *NativeOutput) runFeed(f *ojdFeed, tool ojdTool) {
	defer n.running.Done()
	defer close(f.done)
	cmd := exec.Command(tool.Path, "virtual", "feed", "--as", f.persona, "--json")
	cmd.Args[0] = tool.Argv0
	stdin, err := cmd.StdinPipe()
	var out *os.File
	var outW *os.File
	if err == nil {
		out, outW, err = os.Pipe() // not StdoutPipe: Wait must not close it under the reader
	}
	stderr := &tailBuffer{}
	cmd.Stderr = stderr
	if err == nil {
		cmd.Stdout = outW
		err = cmd.Start()
		outW.Close()
	}
	if err != nil {
		if out != nil {
			out.Close()
		}
		n.feedEnded(f, false, "cannot run ojd: "+err.Error(), 0)
		return
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	go n.readRumble(f, out)

	tick := time.NewTicker(feedTick)
	defer tick.Stop()
	var last string
	var lastAt, rumbleUntil, rumbleSent time.Time
	var rl, rr uint16
	held, live := false, false
	stopped, gotExit, procErr := false, false, error(nil)
	for ended := false; !ended; {
		select {
		case <-f.stop:
			stopped, ended = true, true
			continue
		case procErr = <-exited:
			gotExit, ended = true, true
			continue
		case <-f.wake:
		case <-tick.C:
		}
		now := time.Now()
		n.mu.Lock()
		pad, cmdR, toRumble := f.pad, f.rumble, n.rumble
		f.rumble = nil
		if !live && now.Sub(f.since) >= feedLiveAfter {
			live, f.state = true, feedLive
			n.err = "" // it works now
			if f.persona == ojdShapes {
				n.shapesOK = true
			}
		}
		n.mu.Unlock()
		if line := ojdFrame(pad); line != last || now.Sub(lastAt) >= feedKeepAlive {
			if _, err := io.WriteString(stdin, line+"\n"); err != nil {
				ended = true // the tool closed its input: it is ending
				continue
			}
			last, lastAt = line, now
		}
		// the game's rumble: played at once, repeated so the bridge keeps it, dropped when done
		if cmdR != nil {
			if cmdR.stop {
				rl, rr, held, rumbleUntil = 0, 0, false, time.Time{}
			} else {
				rl, rr, held = cmdR.left, cmdR.right, cmdR.duration == 0
				rumbleUntil = now.Add(cmdR.duration)
			}
			rumbleSent = time.Time{}
		}
		active := (rl != 0 || rr != 0) && (held || now.Before(rumbleUntil))
		if !active && (rl != 0 || rr != 0) {
			rl, rr = 0, 0
			rumbleSent = time.Time{}
		}
		if toRumble != nil && (rumbleSent.IsZero() || (active && now.Sub(rumbleSent) >= rumbleRepeat)) {
			toRumble(f.slot, rl, rr)
			rumbleSent = now
		}
		if live && !f.announced {
			f.announced = true
			kind := "Xbox controller (A B X Y)"
			if f.persona == ojdShapes {
				kind = "DualShock 4 (✕○□△)"
			}
			n.log("🕹️ Mac games: virtual %s for player %d is on", kind, f.slot+1)
		}
	}
	_ = stdin.Close()
	if !gotExit {
		select {
		case procErr = <-exited:
		case <-time.After(feedStopWait):
			_ = cmd.Process.Kill()
			procErr = <-exited
		}
	}
	n.mu.Lock()
	toRumble := n.rumble
	n.mu.Unlock()
	if toRumble != nil && (rl != 0 || rr != 0) {
		toRumble(f.slot, 0, 0)
	}
	if stopped {
		n.feedEnded(f, true, "", 0)
		return
	}
	code := 0
	var exit *exec.ExitError
	if errors.As(procErr, &exit) {
		code = exit.ExitCode()
	}
	n.feedEnded(f, false, whyEnded(stderr.String(), procErr), code)
}

// noSuchPersona: ojd did not know the persona HaptiPad asked for (a usage error, exit code 64).
func noSuchPersona(persona, why string, code int) bool {
	w := strings.ToLower(why)
	return persona == ojdShapes && code == 64 && (strings.Contains(w, persona) || strings.Contains(w, "--as"))
}

func (n *NativeOutput) readRumble(f *ojdFeed, r *os.File) {
	defer r.Close()
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 4096), 64*1024)
	for sc.Scan() {
		cmd, ok := parseOJDRumble(sc.Bytes())
		if !ok {
			continue
		}
		n.mu.Lock()
		f.rumble = &cmd
		n.mu.Unlock()
		select {
		case f.wake <- struct{}{}:
		default:
		}
	}
}

// feedEnded records how a feed ended: on purpose (the phone left) or on its own.
func (n *NativeOutput) feedEnded(f *ojdFeed, onPurpose bool, why string, code int) {
	now := time.Now()
	n.mu.Lock()
	if n.feeds[f.slot] == f {
		n.feeds[f.slot] = nil
	}
	f.state = feedOff
	open := false
	if onPurpose {
		n.mu.Unlock()
		n.log("🕹️ Mac games: virtual controller for player %d is off", f.slot+1)
		return
	}
	if noSuchPersona(f.persona, why, code) {
		n.noShapes, n.shapesOK = true, false
		n.retryAt[f.slot] = time.Time{} // the Xbox controller comes right away
		n.mu.Unlock()
		n.log("🕹️ This OpenJoystickDriver has no controller with shapes (✕○□△) yet: Mac games see A B X Y")
		return
	}
	lived := now.Sub(f.since)
	if lived >= feedStableFor {
		n.failed[f.slot] = 0
	}
	n.failed[f.slot]++
	n.failures++
	wait := []time.Duration{3 * time.Second, 10 * time.Second, 30 * time.Second, time.Minute}[min(n.failed[f.slot], 4)-1]
	n.retryAt[f.slot] = now.Add(wait)
	n.err, n.errAt = why, now
	if lived < feedQuickEnd && serviceDown(why) && n.openApp != nil && n.tool.App != "" && now.Sub(n.openedAt) >= ojdOpenEvery {
		n.openedAt, open = now, true
	}
	app := n.tool.App
	if !isExecutable(n.tool.Path) {
		n.found, n.lookedAt = false, time.Time{} // uninstalled: look again
	}
	n.mu.Unlock()
	n.log("⚠️  OpenJoystickDriver: the virtual controller for player %d stopped after %s: %s", f.slot+1, lived.Round(time.Second), why)
	if open {
		n.log("🕹️ Opening OpenJoystickDriver: its service has to run for Mac games")
		n.openApp(app)
	}
}
