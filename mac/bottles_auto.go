package main

// HaptiPad keeps itself in every CrossOver bottle without being asked: it goes into new bottles
// and back into bottles that lost it (CrossOver rewrites a bottle when it upgrades it). A bottle
// someone took it out of gets a marker file and is left alone until it is switched back on, from
// the menu or with `haptipad install`.

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

const offMarker = ".haptipad-off"

func bottleIsOff(path string) bool { return fileExists(filepath.Join(path, offMarker)) }

func setBottleOff(path string, off bool) error {
	p := filepath.Join(path, offMarker)
	if !off {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	return os.WriteFile(p, []byte("HaptiPad stays out of this bottle until it is switched back on in the HaptiPad menu.\n"), 0o644)
}

// bottleView is one bottle as the menu shows it.
type bottleView struct {
	Name   string
	On     bool   // HaptiPad is in it (or CrossOver is still writing the settings down)
	Off    bool   // someone took HaptiPad out of it
	Failed string // why the last try to put it in did not work
}

type attempt struct {
	at       time.Time
	failures int
	err      string
}

// retryAfter is how long a bottle rests before HaptiPad tries it again.
func (at *attempt) retryAfter() time.Duration {
	switch {
	case at.failures >= 3:
		return 30 * time.Minute
	case at.failures > 0:
		return 2 * time.Minute
	default:
		return time.Minute // it worked and got lost again: CrossOver rewrote the bottle
	}
}

// watchBottles looks at the bottles now, every 20 seconds and whenever rescan asks.
func (a *App) watchBottles() {
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	for {
		a.scanBottles(time.Now())
		select {
		case <-a.quit:
			return
		case <-t.C:
		case <-a.scanNow:
		}
	}
}

// rescan asks watchBottles for a look right away.
func (a *App) rescan() {
	select {
	case a.scanNow <- struct{}{}:
	default:
	}
}

// scanBottles puts HaptiPad into every bottle that should have it and does not, and remembers
// what it saw for the menu.
func (a *App) scanBottles(now time.Time) {
	views := []bottleView{}
	for _, b := range listBottles() {
		v := bottleView{Name: b.Name, Off: bottleIsOff(b.Path)}
		v.On = a.hasHaptipad(b.Path, now)
		if !v.On && !v.Off && a.due(b.Path, now) {
			v.On = a.autoInstall(b, now)
			v.Off = bottleIsOff(b.Path)
		}
		if !v.On && !v.Off {
			a.mu.Lock()
			if at := a.attempts[b.Path]; at != nil && at.failures > 0 {
				v.Failed = at.err
			}
			a.mu.Unlock()
		}
		views = append(views, v)
	}
	a.mu.Lock()
	a.bottles, a.scanned = views, true
	a.mu.Unlock()
}

// bottleViews is the last scan.
func (a *App) bottleViews() ([]bottleView, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]bottleView(nil), a.bottles...), a.scanned
}

// hasHaptipad: the DLLs and the overrides are in place, or CrossOver took the overrides a moment
// ago and has not written them to user.reg yet.
func (a *App) hasHaptipad(path string, now time.Time) bool {
	st := bottleStatus(path)
	a.mu.Lock()
	defer a.mu.Unlock()
	if st.State == "installed" {
		delete(a.viaCLI, path)
		return true
	}
	t, ok := a.viaCLI[path]
	if !ok {
		return false
	}
	if st.Ours == st.DLLs && st.DLLs > 0 && now.Sub(t) < 10*time.Minute {
		return true
	}
	delete(a.viaCLI, path)
	return false
}

func (a *App) due(path string, now time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	at := a.attempts[path]
	return at == nil || now.Sub(at.at) >= at.retryAfter()
}

// autoInstall puts HaptiPad into a bottle that should have it.
func (a *App) autoInstall(b Bottle, now time.Time) bool {
	a.installMu.Lock()
	defer a.installMu.Unlock()
	if bottleIsOff(b.Path) { // switched off from the menu while this scan was running
		return false
	}
	a.logf("Adding HaptiPad to %s", b.Name)
	ok, why := a.putIn(b)
	a.mu.Lock()
	defer a.mu.Unlock()
	at := a.attempts[b.Path]
	if at == nil {
		at = &attempt{}
		a.attempts[b.Path] = at
	}
	at.at = now
	if ok {
		at.failures, at.err = 0, ""
	} else {
		at.failures++
		at.err = why
	}
	return ok
}

// putIn installs through CrossOver's reg when CrossOver is there and writes user.reg directly
// when it is not or refuses. The caller holds installMu.
func (a *App) putIn(b Bottle) (bool, string) {
	res := a.installLocked(b, "auto", true)
	if !res.OK && res.Method == "cli" {
		a.logf("%s: writing the settings straight into the bottle", b.Name)
		res = a.installLocked(b, "file", true)
	}
	return res.OK, lastLine(res.Log)
}

// SetBottle switches HaptiPad on or off in one bottle. Off stays off until switched on again.
func (a *App) SetBottle(name string, on bool) bool {
	var bottle Bottle
	for _, b := range listBottles() {
		if b.Name == name {
			bottle = b
		}
	}
	if bottle.Path == "" {
		a.logf("⚠️  There is no bottle named %s any more", name)
		return false
	}
	defer a.rescan()
	a.installMu.Lock()
	defer a.installMu.Unlock()
	if err := setBottleOff(bottle.Path, !on); err != nil {
		a.logf("❌ %s: %v", name, err)
		return false
	}
	a.mu.Lock()
	delete(a.attempts, bottle.Path)
	a.mu.Unlock()
	if !on {
		a.logf("Taking HaptiPad out of %s", name)
		res := a.installLocked(bottle, "auto", false)
		if !res.OK && res.Method == "cli" {
			res = a.installLocked(bottle, "file", false)
		}
		return res.OK
	}
	a.logf("Adding HaptiPad to %s", name)
	ok, why := a.putIn(bottle)
	if !ok {
		a.mu.Lock()
		a.attempts[bottle.Path] = &attempt{at: time.Now(), failures: 1, err: why}
		a.mu.Unlock()
	}
	return ok
}

func lastLine(lines []string) string {
	for i := len(lines) - 1; i >= 0; i-- {
		if s := strings.TrimSpace(lines[i]); s != "" {
			return s
		}
	}
	return ""
}
