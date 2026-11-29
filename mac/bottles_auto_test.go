package main

// The app keeps HaptiPad in every bottle by itself: fake bottles, fake CrossOver, a fake clock.

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// testApp is an App without CrossOver.app (settings go into user.reg) whose log is kept.
func testApp(t *testing.T) (*App, *syncBuffer) {
	t.Helper()
	t.Setenv("HAPTIPAD_CROSSOVER", filepath.Join(t.TempDir(), "none.app"))
	log := &syncBuffer{}
	cfg := loadConfig(filepath.Join(t.TempDir(), "config.json"))
	return newApp(cfg, runOptions{name: "TestMac"}, "", &logBuffer{w: log}, nil), log
}

func viewOf(t *testing.T, a *App, name string) bottleView {
	t.Helper()
	views, _ := a.bottleViews()
	for _, v := range views {
		if v.Name == name {
			return v
		}
	}
	t.Fatalf("no bottle %s in %+v", name, views)
	return bottleView{}
}

func TestEveryBottleGetsHaptipadByItself(t *testing.T) {
	bs := setupBottles(t)
	a, _ := testApp(t)
	_, scanned := a.bottleViews()
	mustf(t, !scanned, "nothing scanned yet")
	a.scanBottles(time.Now())
	for _, b := range []string{bs.steam, bs.old} {
		mustf(t, bottleStatus(b).State == "installed", "%s: %v", b, bottleStatus(b))
	}
	views, scanned := a.bottleViews()
	mustf(t, scanned && len(views) == 2, "views %+v", views)
	for _, v := range views {
		mustf(t, v.On && !v.Off && v.Failed == "", "view %+v", v)
	}
}

func TestABottleThatLostHaptipadGetsItBack(t *testing.T) {
	bs := setupBottles(t)
	a, _ := testApp(t)
	now := time.Now()
	a.scanBottles(now)
	// CrossOver upgraded the bottle: the original DLL is back, the overrides are gone
	mustf(t, uninstallBottle(bs.steam, "file", "", bs.log.add), "uninstall failed")
	a.scanBottles(now.Add(30 * time.Second))
	mustf(t, bottleStatus(bs.steam).State == "not installed", "put back sooner than a minute after the last try")
	mustf(t, !viewOf(t, a, "Steam").On, "the menu must not claim it is there")
	a.scanBottles(now.Add(61 * time.Second))
	mustf(t, bottleStatus(bs.steam).State == "installed", "not put back: %v", bottleStatus(bs.steam))
}

func TestABottleSwitchedOffStaysOff(t *testing.T) {
	bs := setupBottles(t)
	a, _ := testApp(t)
	now := time.Now()
	a.scanBottles(now)
	mustf(t, a.SetBottle("Steam", false), "switching off failed")
	mustf(t, bottleStatus(bs.steam).State == "not installed", "still there: %v", bottleStatus(bs.steam))
	mustf(t, fileExists(filepath.Join(bs.steam, offMarker)), "no marker in the bottle")
	a.scanBottles(now.Add(time.Hour))
	mustf(t, bottleStatus(bs.steam).State == "not installed", "the app put it back into a bottle switched off")
	v := viewOf(t, a, "Steam")
	mustf(t, v.Off && !v.On && v.Failed == "", "view %+v", v)
	mustf(t, bottleStatus(bs.old).State == "installed", "the other bottle must not be touched")

	mustf(t, a.SetBottle("Steam", true), "switching on failed")
	mustf(t, bottleStatus(bs.steam).State == "installed", "not back: %v", bottleStatus(bs.steam))
	mustf(t, !fileExists(filepath.Join(bs.steam, offMarker)), "marker left behind")
	mustf(t, !a.SetBottle("Nope", true), "an unknown bottle cannot be switched")
}

func TestUninstallFromTheTerminalKeepsTheAppAway(t *testing.T) {
	bs := setupBottles(t)
	t.Setenv("HAPTIPAD_CROSSOVER", filepath.Join(t.TempDir(), "none.app"))
	a, _ := testApp(t)
	a.scanBottles(time.Now())
	mustf(t, cmdInstall([]string{"Steam"}, false) == 0, "uninstall failed")
	a.scanBottles(time.Now().Add(time.Hour))
	mustf(t, bottleStatus(bs.steam).State == "not installed", "the app put back what the terminal took out")
	mustf(t, cmdInstall([]string{"Steam"}, true) == 0, "install failed")
	mustf(t, !bottleIsOff(bs.steam), "install from the terminal must switch the bottle back on")
}

func TestABrokenBottleIsTriedLessAndLessOften(t *testing.T) {
	bs := setupBottles(t)
	must(t, os.MkdirAll(filepath.Join(bs.root, "Broken", "drive_c"), 0o755)) // no windows/system32
	a, log := testApp(t)
	tries := func() int { return strings.Count(log.String(), "Adding HaptiPad to Broken") }
	now := time.Now()
	for _, step := range []struct {
		after time.Duration
		tries int
	}{
		{0, 1},
		{time.Minute, 1}, // two minutes after a failure
		{2 * time.Minute, 2},
		{4 * time.Minute, 3},
		{6 * time.Minute, 3}, // three failures: half an hour
		{20 * time.Minute, 3},
		{34 * time.Minute, 4},
	} {
		a.scanBottles(now.Add(step.after))
		mustf(t, tries() == step.tries, "after %v: %d tries, want %d", step.after, tries(), step.tries)
	}
	v := viewOf(t, a, "Broken")
	mustf(t, !v.On && strings.Contains(v.Failed, "system32"), "view %+v", v)
	mustf(t, viewOf(t, a, "Steam").On, "a broken bottle must not hold up the others")

	// clicking it in the menu tries again at once
	mustf(t, !a.SetBottle("Broken", true), "it is still broken")
	mustf(t, tries() == 5, "the click did not try: %d", tries())
}

func TestCrossOverRefusingMeansUserReg(t *testing.T) {
	bs := setupBottles(t)
	app, _ := fakeCrossOver(t, "Broken.app", "#!/bin/sh\necho 'wineserver: cannot start' >&2\nexit 1\n")
	a, log := testApp(t)
	t.Setenv("HAPTIPAD_CROSSOVER", app)
	a.scanBottles(time.Now())
	mustf(t, bottleStatus(bs.steam).State == "installed", "status %v\n%s", bottleStatus(bs.steam), log)
	mustf(t, strings.Contains(log.String(), "writing the settings straight into the bottle"), "log:\n%s", log)
}

func TestCrossOverGetsTimeToWriteUserReg(t *testing.T) {
	bs := setupBottles(t)
	self, err := os.Executable()
	must(t, err)
	app, _ := fakeCrossOver(t, "CrossOver.app", fmt.Sprintf("#!/bin/sh\nHAPTIPAD_FAKE_WINE=1 exec '%s' \"$@\"\n", self))
	a, _ := testApp(t)
	t.Setenv("HAPTIPAD_CROSSOVER", app)
	calls := func() int {
		data, _ := os.ReadFile(filepath.Join(bs.steam, "fake-wine-calls.txt"))
		return strings.Count(string(data), "\n")
	}
	now := time.Now()
	a.scanBottles(now)
	mustf(t, calls() == 2, "reg import and reg query, got %d calls", calls())
	// the fake CrossOver never writes user.reg; the real one does a little later
	mustf(t, bottleStatus(bs.steam).State != "installed", "user.reg must not have the overrides yet")
	mustf(t, viewOf(t, a, "Steam").On, "the menu must count it as there while CrossOver catches up")
	a.scanBottles(now.Add(5 * time.Minute))
	mustf(t, calls() == 2, "tried again while CrossOver was catching up: %d calls", calls())
	a.scanBottles(now.Add(11 * time.Minute))
	mustf(t, calls() == 4, "ten minutes and still nothing in user.reg: try again (%d calls)", calls())
}
