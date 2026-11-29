package main

// The menu bar menu as data: what it says and what its items do.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeKeys struct{ asked bool }

func (f *fakeKeys) Ready() (bool, string) { return false, "accessibility" }
func (f *fakeKeys) Type(KeyEvent) bool    { return true }
func (f *fakeKeys) Ask()                  { f.asked = true }

func testEnv(lang string) trayEnv {
	return trayEnv{lang: lang, crossover: true, loginItem: true, keysReady: true, address: "192.168.1.23",
		quit: func() {}, openURL: func(string) {}}
}

func titles(items []menuEntry) []string {
	var out []string
	for _, e := range items {
		if !e.Separator {
			out = append(out, e.Title)
		}
	}
	return out
}

func entry(t *testing.T, items []menuEntry, prefix string) menuEntry {
	t.Helper()
	for _, e := range items {
		if !e.Separator && strings.HasPrefix(e.Title, prefix) {
			return e
		}
	}
	t.Fatalf("no item %q in %q", prefix, titles(items))
	return menuEntry{}
}

func hasEntry(items []menuEntry, prefix string) bool {
	for _, e := range items {
		if !e.Separator && strings.HasPrefix(e.Title, prefix) {
			return true
		}
	}
	return false
}

func TestMenuWaitingForThePhone(t *testing.T) {
	setupBottles(t)
	a, _ := testApp(t)
	a.scanBottles(time.Now())
	v := a.trayView(testEnv("ru"))
	mustf(t, v.Icon == iconWaiting, "icon %d", v.Icon)
	mustf(t, v.Items[0].Title == "Жду телефон" && v.Items[0].Action == nil, "first line %+v", v.Items[0])
	mustf(t, v.Tooltip == "HaptiPad: Жду телефон", "tooltip %q", v.Tooltip)
	mustf(t, !hasEntry(v.Items, "PIN"), "no PIN in the menu unless pairing is open")
	mustf(t, !hasEntry(v.Items, "Разрешить печать"), "no keyboard item without a phone")

	bottles := entry(t, v.Items, "Бутылки CrossOver")
	mustf(t, len(bottles.Sub) >= 2, "bottles submenu %q", titles(bottles.Sub))
	for _, name := range []string{"Old Games", "Steam"} {
		b := entry(t, bottles.Sub, name)
		mustf(t, b.Checked && b.Action != nil, "%s: %+v", name, b)
	}
	login := entry(t, v.Items, "Запускать при входе")
	mustf(t, !login.Checked && login.Action != nil, "login item %+v", login)
	more := entry(t, v.Items, "Ещё")
	for _, s := range []string{"Открыть журнал", "Адрес этого Mac: 192.168.1.23", "HaptiPad " + version} {
		entry(t, more.Sub, s)
	}
	mustf(t, !hasEntry(more.Sub, "Забыть все телефоны") && !hasEntry(v.Items, "Спаренные телефоны"), "nothing to forget yet")
	last := v.Items[len(v.Items)-1]
	mustf(t, last.Title == "Выйти из HaptiPad" && last.Key == "q" && last.Action != nil, "last item %+v", last)
}

func TestMenuWithAPhoneAndAGame(t *testing.T) {
	setupBottles(t)
	a, _ := testApp(t)
	a.scanBottles(time.Now())
	tb := startTestBridge(t, false)
	a.bridge = tb.Bridge
	before := a.trayView(testEnv("en")).signature()
	newFakeGame(t, tb).attach()
	newFakePhone(t, tb, testPhoneID, "Pixel").connect()
	var v trayView
	mustf(t, waitUntil(time.Second, func() bool {
		v = a.trayView(testEnv("en"))
		return v.Icon == iconPlaying && len(v.Items) > 1 && v.Items[1].Title == "Game: Game"
	}), "menu %q", titles(v.Items))
	mustf(t, v.Items[0].Title == "Pixel is connected", "first line %q", v.Items[0].Title)
	mustf(t, v.signature() != before, "the menu must be rebuilt when a phone comes")
	mustf(t, !hasEntry(v.Items, "Allow Typing"), "typing is allowed in this env")

	a.keys = &fakeKeys{}
	env := testEnv("en")
	env.keysReady = false
	v = a.trayView(env)
	allow := entry(t, v.Items, "Allow Typing from the Phone")
	allow.Action()
	mustf(t, a.keys.(*fakeKeys).asked, "the item must ask macOS")
}

func TestMenuWithoutBottles(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Bottles") // CrossOver not installed: not even the folder
	t.Setenv("HAPTIPAD_BOTTLES_DIR", root)
	a, _ := testApp(t)
	v := a.trayView(testEnv("ru"))
	mustf(t, v.Items[0].Title == "Жду телефон", "before the first look: %q", v.Items[0].Title)
	a.scanBottles(time.Now())

	env := testEnv("ru")
	env.crossover = false
	opened := ""
	env.openURL = func(u string) { opened = u }
	v = a.trayView(env)
	mustf(t, v.Items[0].Title == "Установи игру в CrossOver", "first line %q", v.Items[0].Title)
	get := entry(t, v.Items, "Скачать CrossOver")
	get.Action()
	mustf(t, opened == crossoverURL, "opened %q", opened)
	mustf(t, !hasEntry(v.Items, "Бутылки CrossOver"), "no bottles, no submenu")

	v = a.trayView(testEnv("ru"))
	mustf(t, !hasEntry(v.Items, "Скачать CrossOver"), "CrossOver is there: nothing to download")
}

func TestMenuWhenPhonesCannotConnect(t *testing.T) {
	setupBottles(t)
	a, _ := testApp(t)
	a.bridgeErr = "listen udp4 :47800: bind: address already in use"
	v := a.trayView(testEnv("ru"))
	mustf(t, v.Icon == iconProblem, "icon %d", v.Icon)
	mustf(t, v.Items[0].Title == "Телефоны не могут подключиться", "first line %q", v.Items[0].Title)
	mustf(t, strings.Contains(v.Items[1].Title, "address already in use"), "reason %q", v.Items[1].Title)
}

func TestMenuShowsABottleThatDidNotWork(t *testing.T) {
	bs := setupBottles(t)
	a, _ := testApp(t)
	broken := makeBottle(t, bs.root, "Broken", "win32")
	must(t, os.RemoveAll(filepath.Join(broken, "drive_c", "windows")))
	a.scanBottles(time.Now())
	v := a.trayView(testEnv("ru"))
	entry(t, v.Items, "⚠️ Не вышло добавить HaptiPad в «Broken»")
	sub := entry(t, v.Items, "Бутылки CrossOver").Sub
	b := entry(t, sub, "Broken — не вышло")
	mustf(t, !b.Checked && b.Action != nil, "item %+v", b)
	entry(t, sub, "Не вышло? Закрой игры")
}

func TestMenuSwitchesABottle(t *testing.T) {
	bs := setupBottles(t)
	a, _ := testApp(t)
	a.scanBottles(time.Now())
	steam := entry(t, entry(t, a.trayView(testEnv("en")).Items, "CrossOver Bottles").Sub, "Steam")
	steam.Action() // runs in the background, like a click
	mustf(t, waitUntil(3*time.Second, func() bool { return bottleIsOff(bs.steam) && bottleStatus(bs.steam).State == "not installed" }),
		"Steam not switched off: %v", bottleStatus(bs.steam))
}

func TestMenuWithoutPIN(t *testing.T) {
	setupBottles(t)
	a, _ := testApp(t)
	a.opts.noPIN = true
	a.bridge = startTestBridge(t, false).Bridge
	v := a.trayView(testEnv("en"))
	mustf(t, !hasEntry(v.Items, "PIN") && !hasEntry(v.Items, "Pair a Phone"), "a --no-pin bridge has nothing to pair with: %q", titles(v.Items))
	more := entry(t, v.Items, "More")
	mustf(t, !hasEntry(more.Sub, "Forget All Phones"), "more %q", titles(more.Sub))
}

func TestMenuWhilePairing(t *testing.T) {
	setupBottles(t)
	a, _ := testApp(t)
	tb := startTestBridge(t, true)
	a.bridge = tb.Bridge
	a.cfg = tb.cfg
	v := a.trayView(testEnv("en"))
	pair := entry(t, v.Items, "Pair a Phone…")
	mustf(t, pair.Action != nil && !hasEntry(v.Items, "PIN"), "pair item %+v", pair)
	pair.Action()
	mustf(t, pairRequested.Swap(false), "the item must ask the tray for the PIN window")

	pin := a.openPairing()
	line := entry(t, a.trayView(testEnv("en")).Items, "PIN for the new phone: ")
	mustf(t, line.Title == "PIN for the new phone: "+pinDisplay(pin) && line.Action == nil, "pin line %+v", line)

	ph := newFakePhone(t, tb, testPhoneID, "Pixel")
	ph.connect()
	v = a.trayView(testEnv("en"))
	mustf(t, !hasEntry(v.Items, "PIN for the new phone"), "pairing closes when the phone paired")
	phones := entry(t, v.Items, "Paired Phones")
	pixel := entry(t, phones.Sub, "Pixel")
	forget := entry(t, pixel.Sub, "Forget This Phone")
	entry(t, entry(t, v.Items, "More").Sub, "Forget All Phones")
	forget.Action()
	_, paired := tb.cfg.PhoneKey(testPhoneID)
	mustf(t, !paired, "Forget did not forget")
	mustf(t, !hasEntry(a.trayView(testEnv("en")).Items, "Paired Phones"), "no phones, no list")
}

func TestMenuWarnsAboutFailedPairing(t *testing.T) {
	setupBottles(t)
	a, _ := testApp(t)
	tb := startTestBridge(t, true)
	a.bridge = tb.Bridge
	pin := tb.showPIN()
	wrong := "000001"
	if pin == wrong {
		wrong = "000002"
	}
	ph := newFakePhone(t, tb, testPhoneID, "Stranger")
	ph.pairStart(wrong)
	ph.pairStart(wrong) // a new attempt replaces the failed one: that one is a warning now
	entry(t, a.trayView(testEnv("ru")).Items, "⚠️ Не подключился: Stranger (127.0.0.1)")
}

func TestBothLanguagesHaveEveryText(t *testing.T) {
	for key := range trayText["en"] {
		_, ok := trayText["ru"][key]
		mustf(t, ok, "ru has no %q", key)
	}
	for key := range trayText["ru"] {
		_, ok := trayText["en"][key]
		mustf(t, ok, "en has no %q", key)
	}
	for _, c := range []struct{ locale, want string }{{"ru-RS", "ru"}, {"ru_RU.UTF-8", "ru"}, {"en-GB", "en"}, {"sr-Latn", "en"}, {"", "en"}} {
		mustf(t, pickLanguage(c.locale) == c.want, "%q -> %q", c.locale, pickLanguage(c.locale))
	}
	mustf(t, shorten("Hollow Knight Silksong", 10) == "Hollow Kn…", "shorten %q", shorten("Hollow Knight Silksong", 10))
	mustf(t, gameNames([]GameInfo{{Name: "Hades.EXE"}, {Name: "Celeste.exe"}}) == "Hades, Celeste", "names %q", gameNames([]GameInfo{{Name: "Hades.EXE"}, {Name: "Celeste.exe"}}))
	mustf(t, gameNames([]GameInfo{{Name: "steam.exe", Launcher: true}, {Name: "Outlaws.exe"}}) == "Outlaws", "launchers are not games")
	mustf(t, gameNames([]GameInfo{{Name: "upc.exe", Launcher: true}}) == "", "only a launcher: no game line")
}

func TestOnlyOneHaptipadRuns(t *testing.T) {
	dir := t.TempDir()
	first, other, err := lockInstance(dir)
	must(t, err)
	mustf(t, first != nil && other == 0, "the first copy must get the lock")
	second, other, err := lockInstance(dir)
	must(t, err)
	mustf(t, second == nil, "a second copy must not get the lock")
	mustf(t, other > 0, "the second copy must learn who runs: %d", other)
	first.release()
	third, _, err := lockInstance(dir)
	must(t, err)
	mustf(t, third != nil, "the lock is free once the first copy is gone")
	third.release()
}

func TestWelcomeUntilTheFirstPhonePairs(t *testing.T) {
	a, _ := testApp(t)
	mustf(t, a.firstRun(), "no phone yet: the welcome window")
	title, text := pairAlert("ru", "123456", true)
	mustf(t, title == "HaptiPad работает" && strings.Contains(text, "123 456"), "welcome %q %q", title, text)
	mustf(t, strings.Contains(text, "Строка меню") && strings.Contains(text, "Подключить телефон"), "no hints in %q", text)
	title, text = pairAlert("en", "123456", false)
	mustf(t, title == "Pair a Phone" && strings.Contains(text, "123 456") && strings.Contains(text, "5 minutes"), "pair %q %q", title, text)
	a.cfg.AddPhone(0x42, [32]byte{1}, "Pixel")
	mustf(t, !a.firstRun(), "once a phone has paired the menu is enough")
	b, _ := testApp(t)
	b.opts.noPIN = true
	mustf(t, !b.firstRun(), "no PIN, nothing to tell")
}
