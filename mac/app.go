package main

// App mode: the bridge stays up in the background, HaptiPad keeps itself in every CrossOver
// bottle (bottles_auto.go), and an icon in the menu bar says how things stand (tray.go).

import (
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type runOptions struct {
	phonePort, gamePort int
	name                string
	noPIN, noBonjour    bool
}

// logBuffer appends every line, with the time, to the log file (and the terminal, if any).
type logBuffer struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *logBuffer) Add(s string) {
	l.mu.Lock()
	if l.w != nil {
		fmt.Fprintf(l.w, "%s %s\n", time.Now().Format("2006-01-02 15:04:05"), s)
	}
	l.mu.Unlock()
}

func logFilePath() string {
	if runtime.GOOS == "darwin" {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, "Library", "Logs", "HaptiPad.log")
		}
	}
	return filepath.Join(configDir(), "haptipad.log")
}

// openLogFile appends to the log, starting over (one old copy kept) past 1 MB.
func openLogFile() io.Writer {
	p := logFilePath()
	if st, err := os.Stat(p); err == nil && st.Size() > 1<<20 {
		_ = os.Rename(p, p+".1")
	}
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil
	}
	return f
}

type App struct {
	cfg       *Config
	opts      runOptions
	name      string
	crossover string
	logs      *logBuffer
	keys      KeySink       // nil where this computer cannot type (not macOS)
	native    *NativeOutput // Mac games: HaptiPad's own DualSense, or a virtual controller through OpenJoystickDriver

	mu          sync.Mutex
	bridge      *Bridge
	bridgeErr   string
	pairAskedAt time.Time            // the PIN was last shown
	viaCLI      map[string]time.Time // bottles CrossOver just took overrides for; user.reg catches up later
	attempts    map[string]*attempt  // automatic installs, by bottle path
	bottles     []bottleView         // what the last look at the bottles found
	scanned     bool                 // the bottles have been looked at at least once

	installMu  sync.Mutex
	scanNow    chan struct{}
	quit       chan struct{}
	quitOnce   sync.Once
	bridgeDone chan struct{}
}

func newApp(cfg *Config, opts runOptions, crossover string, logs *logBuffer, keys KeySink) *App {
	name := opts.name
	if name == "" {
		name = computerName()
	}
	a := &App{
		cfg: cfg, opts: opts, name: name, crossover: crossover, logs: logs, keys: keys,
		native: newNativeOutput(logs.Add, filepath.Join(filepath.Dir(cfg.path), macGamesOff), openAppInBackground),
		viaCLI: map[string]time.Time{}, attempts: map[string]*attempt{},
		scanNow: make(chan struct{}, 1), quit: make(chan struct{}), bridgeDone: make(chan struct{}),
	}
	// HaptiPad's own DualSense, where the app has the entitlement; the Mac id makes the
	// controllers' addresses the same at every launch
	a.native.setOwn(newVirtualPads(newHIDSystem(), logs.Add, cfg.MacID()))
	return a
}

// openAppInBackground opens an app without bringing it to the front (macOS only).
func openAppInBackground(app string) {
	if runtime.GOOS == "darwin" {
		_ = exec.Command("open", "-g", "-a", app).Start()
	}
}

func (a *App) logf(format string, args ...any) { a.logs.Add(fmt.Sprintf(format, args...)) }

// openPairing opens the pairing window (or keeps it open) and returns its PIN; "" while the
// bridge is not up.
func (a *App) openPairing() string {
	a.mu.Lock()
	b := a.bridge
	a.mu.Unlock()
	if b == nil {
		return ""
	}
	return b.OpenPairing()
}

// pairingStillOpen keeps an open window open (the PIN is still on screen); it never opens one.
func (a *App) pairingStillOpen() bool {
	a.mu.Lock()
	b := a.bridge
	a.mu.Unlock()
	return b != nil && b.KeepPairingOpen()
}

// forget drops one paired phone (0: every phone), on disk and on the network.
func (a *App) forget(id uint64) {
	a.mu.Lock()
	b := a.bridge
	a.mu.Unlock()
	if b != nil {
		b.Forget(id)
	} else if id == 0 {
		a.cfg.ForgetAll()
	} else {
		a.cfg.ForgetPhone(id)
	}
	if id == 0 {
		a.logf("Forgot every phone: each one pairs again with a new PIN")
	} else {
		a.logf("Forgot a phone: it pairs again with a new PIN")
	}
}

// paired is set when a phone pairs; the tray closes the PIN window then.
var paired atomic.Bool

func (a *App) onPaired(string) { paired.Store(true) }

func (a *App) Quit() { a.quitOnce.Do(func() { close(a.quit) }) }

// shutdown stops the bridge (games see the controller go away) and waits a little for it.
func (a *App) shutdown() {
	a.Quit()
	select {
	case <-a.bridgeDone:
	case <-time.After(3 * time.Second):
	}
	a.native.Close()
	a.logf("Bye")
}

// runBridge keeps trying while the ports are taken (say, a bridge in a terminal) and serves
// until Quit.
func (a *App) runBridge() {
	defer close(a.bridgeDone)
	lastErr := ""
	for {
		b, err := NewBridge(a.cfg, a.name, a.opts.phonePort, a.opts.gamePort, !a.opts.noPIN, a.logs.Add)
		if err == nil {
			b.Keys = a.keys
			b.Native = a.native
			a.native.SetRumble(b.NativeRumble)
			var adv *Advertiser
			if !a.opts.noBonjour {
				adv = StartAdvertiser(a.name, b.PhonePort, a.logs.Add)
			}
			b.OnPaired = a.onPaired
			a.mu.Lock()
			a.bridge, a.bridgeErr = b, ""
			a.mu.Unlock()
			a.logf("Bridge is up: phones on UDP %d, games on 127.0.0.1:%d", b.PhonePort, b.GamePort)
			go func() { <-a.quit; b.Stop() }()
			b.Run()
			adv.Stop()
			a.native.SetRumble(nil)
			a.mu.Lock()
			a.bridge = nil
			a.mu.Unlock()
			return
		}
		if msg := err.Error(); msg != lastErr {
			a.mu.Lock()
			a.bridgeErr = msg
			a.mu.Unlock()
			a.logf("⚠️  Bridge not started: %s. Retrying every few seconds.", msg)
			lastErr = msg
		}
		select {
		case <-a.quit:
			return
		case <-time.After(3 * time.Second):
		}
	}
}

type actionResult struct {
	OK     bool
	Log    []string
	Method string // "cli" (CrossOver's reg) or "file" (user.reg)
}

// installLocked puts HaptiPad into (or takes it out of) a bottle; method is "auto" or "file".
// The caller holds installMu.
func (a *App) installLocked(b Bottle, method string, install bool) actionResult {
	wine := ""
	if method == "auto" {
		wine, _ = crossoverWine(a.crossover)
	}
	used := "file"
	if wine != "" {
		used = "cli"
	}
	var lines []string
	logf := func(s string) {
		lines = append(lines, s)
		a.logs.Add(s)
	}
	var ok bool
	if install {
		ok = installBottle(b.Path, method, wine, logf)
	} else {
		ok = uninstallBottle(b.Path, method, wine, logf)
	}
	a.mu.Lock()
	if ok && install && used == "cli" {
		a.viaCLI[b.Path] = time.Now()
	} else {
		delete(a.viaCLI, b.Path)
	}
	a.mu.Unlock()
	return actionResult{ok, lines, used}
}

// ---- start at login (a LaunchAgent) ----

const launchAgentLabel = "me.xarvel.haptipad.mac"

func launchAgentPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", launchAgentLabel+".plist")
}

func loginItemSupported() bool { return runtime.GOOS == "darwin" }

func loginItemEnabled() bool { return loginItemSupported() && fileExists(launchAgentPath()) }

func setLoginItem(enabled bool) error {
	if !loginItemSupported() {
		return fmt.Errorf("only on macOS")
	}
	p := launchAgentPath()
	if !enabled {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	var esc strings.Builder
	_ = xml.EscapeText(&esc, []byte(exe))
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key><string>` + launchAgentLabel + `</string>
	<key>ProgramArguments</key>
	<array><string>` + esc.String() + `</string><string>app</string><string>--login</string></array>
	<key>RunAtLoad</key><true/>
	<key>ProcessType</key><string>Interactive</string>
	<key>LimitLoadToSessionType</key><string>Aqua</string>
</dict>
</plist>
`
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return writeFileAtomic(p, []byte(plist), 0o644)
}
