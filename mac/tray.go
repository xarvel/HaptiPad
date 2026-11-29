package main

// What the menu bar icon shows. The menu is built here as plain data, the same on every platform
// and testable anywhere; tray_darwin.go turns it into an NSMenu.

import (
	"fmt"
	"strings"
	"sync/atomic"
	"unicode/utf8"
)

const (
	crossoverURL = "https://www.codeweavers.com/crossover"
	// System Settings → Menu Bar, where macOS 26 lets icons of new apps into the menu bar
	menuBarSettingsURL = "x-apple.systempreferences:com.apple.ControlCenter-Settings.extension"
	// System Settings → Privacy & Security → Input Monitoring, which OpenJoystickDriver needs
	inputMonitoringURL = "x-apple.systempreferences:com.apple.preference.security?Privacy_ListenEvent"
)

type trayIcon int

const (
	iconWaiting trayIcon = iota // no phone yet
	iconPlaying                 // a phone is connected
	iconProblem                 // phones cannot connect
)

type menuEntry struct {
	Title     string
	Action    func() // nil: a grey line
	Checked   bool
	Key       string // key equivalent: "q" for Quit
	Sub       []menuEntry
	Separator bool
}

type trayView struct {
	Icon    trayIcon
	Tooltip string
	Items   []menuEntry
}

// signature tells two views apart without comparing their actions.
func (v trayView) signature() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "%d|%q|", v.Icon, v.Tooltip)
	writeEntries(&sb, v.Items)
	return sb.String()
}

func writeEntries(sb *strings.Builder, items []menuEntry) {
	for _, e := range items {
		fmt.Fprintf(sb, "[%q %t %t %t %q", e.Title, e.Separator, e.Checked, e.Action != nil, e.Key)
		writeEntries(sb, e.Sub)
		sb.WriteString("]")
	}
}

// trayEnv is what the menu needs from the system around App; tests fill it in by hand.
type trayEnv struct {
	lang      string // "ru" or "en"
	crossover bool   // CrossOver.app was found
	loginItem bool   // starting at login is possible here
	loginOn   bool
	keysReady bool   // the Mac may type what the phone sends
	address   string // this Mac on the LAN
	quit      func()
	openURL   func(string)
}

// menuRequested: open the menu at the next chance (the app was opened again, or just now).
var menuRequested atomic.Bool

func requestMenu() { menuRequested.Store(true) }

// pairRequested: show the Pair a Phone window at the next chance.
var pairRequested atomic.Bool

func requestPair() { pairRequested.Store(true) }

// pickLanguage turns a locale such as "ru-RS" or "ru_RU.UTF-8" into "ru"; anything else is "en".
func pickLanguage(locale string) string {
	if strings.HasPrefix(strings.ToLower(locale), "ru") {
		return "ru"
	}
	return "en"
}

var trayText = map[string]map[string]string{
	"en": {
		"bridgeError":         "Phones cannot connect",
		"bridgeErrorHint":     "Quit the other copy of HaptiPad, this one keeps trying",
		"noBottles":           "Install a game in CrossOver",
		"getCrossOver":        "Get CrossOver…",
		"waiting":             "Waiting for the phone",
		"waitingHint":         "Open HaptiPad on the phone, on the same Wi-Fi",
		"phoneOne":            "%s is connected",
		"phoneMany":           "%d phones connected",
		"game":                "Game: %s",
		"noGame":              "Start a game in CrossOver",
		"bottleFailedLine":    "⚠️ Could not add HaptiPad to %s",
		"pin":                 "PIN for the new phone: %s",
		"pairPhone":           "Pair a Phone…",
		"oldPhone":            "⚠️ A phone has an old HaptiPad: update it there",
		"pairFailed":          "⚠️ Did not pair: %s (%s)",
		"phones":              "Paired Phones",
		"forgetPhone":         "Forget This Phone",
		"pairTitle":           "Pair a Phone",
		"pairText":            "Open HaptiPad on the phone, on the same Wi-Fi, and enter the PIN:\n\n%s\n\nThe PIN works while this window is open and for 5 minutes after.",
		"pairDone":            "Done",
		"allowKeys":           "Allow Typing from the Phone…",
		"bottles":             "CrossOver Bottles",
		"bottleFailedItem":    "%s — did not work",
		"bottlesHint":         "Checked: HaptiPad is in the bottle",
		"bottlesFailHint":     "Did not work? Quit the games in that bottle and click it",
		"login":               "Open at Login",
		"more":                "More",
		"forget":              "Forget All Phones",
		"openLog":             "Open the Log",
		"address":             "This Mac: %s",
		"version":             "HaptiPad %s",
		"macGames":            "Mac Games",
		"macGamesSwitch":      "Xbox Controller for Mac Games",
		"macGamesLive":        "Mac games see an Xbox controller",
		"macGamesLiveShapes":  "Mac games see a PlayStation controller",
		"macGamesNoShapes":    "No ✕○□△ controller in this OpenJoystickDriver yet",
		"ojdInputMonitoring":  "⚠️ OpenJoystickDriver needs Input Monitoring",
		"openInputMonitoring": "Open Input Monitoring Settings…",
		"macGamesHint":        "Through OpenJoystickDriver: Steam for Mac, App Store, GOG",
		"macGamesNeedOJD":     "Mac games need OpenJoystickDriver (free)",
		"getOJD":              "Get OpenJoystickDriver for Mac Games…",
		"openOJD":             "Open OpenJoystickDriver",
		"macGamesProblem":     "⚠️ Mac games: %s",
		"macGamesSwitchOwn":   "Virtual Controller for Mac Games",
		"macGamesLiveOwn":     "Mac games see HaptiPad's DualSense",
		"macGamesOwnHint":     "HaptiPad's own DualSense: Steam for Mac, App Store, GOG",
		"ownProblem":          "⚠️ HaptiPad's DualSense: %s",
		"ownInputMonitoring":  "⚠️ HaptiPad needs Input Monitoring",
		"askInputMonitoring":  "Allow Input Monitoring for HaptiPad…",
		"quit":                "Quit HaptiPad",
		"welcomeTitle":        "HaptiPad is running",
		"welcomeText": "Its gamepad icon is in the menu bar at the top of the screen. HaptiPad adds itself to your CrossOver games.\n\n" +
			"Open HaptiPad on the phone (same Wi-Fi) and enter the PIN:\n\n%s\n\n" +
			"No icon? Allow it in System Settings → Menu Bar. Another phone later: the icon → Pair a Phone…",
		"welcomeDone":     "Done",
		"welcomeSettings": "Open Menu Bar Settings",
	},
	"ru": {
		"bridgeError":         "Телефоны не могут подключиться",
		"bridgeErrorHint":     "Закрой другую копию HaptiPad, эта попробует снова",
		"noBottles":           "Установи игру в CrossOver",
		"getCrossOver":        "Скачать CrossOver…",
		"waiting":             "Жду телефон",
		"waitingHint":         "Открой HaptiPad на телефоне в той же Wi-Fi",
		"phoneOne":            "%s подключён",
		"phoneMany":           "Подключено телефонов: %d",
		"game":                "Игра: %s",
		"noGame":              "Запусти игру в CrossOver",
		"bottleFailedLine":    "⚠️ Не вышло добавить HaptiPad в «%s»",
		"pin":                 "PIN для нового телефона: %s",
		"pairPhone":           "Подключить телефон…",
		"oldPhone":            "⚠️ На телефоне старый HaptiPad: обнови его",
		"pairFailed":          "⚠️ Не подключился: %s (%s)",
		"phones":              "Спаренные телефоны",
		"forgetPhone":         "Забыть этот телефон",
		"pairTitle":           "Подключить телефон",
		"pairText":            "Открой HaptiPad на телефоне в той же Wi-Fi и введи PIN:\n\n%s\n\nPIN действует, пока открыто это окно, и ещё 5 минут.",
		"pairDone":            "Готово",
		"allowKeys":           "Разрешить печать с телефона…",
		"bottles":             "Бутылки CrossOver",
		"bottleFailedItem":    "%s — не вышло",
		"bottlesHint":         "Галочка — HaptiPad в бутылке",
		"bottlesFailHint":     "Не вышло? Закрой игры в этой бутылке и нажми на неё",
		"login":               "Запускать при входе в систему",
		"more":                "Ещё",
		"forget":              "Забыть все телефоны",
		"openLog":             "Открыть журнал",
		"address":             "Адрес этого Mac: %s",
		"version":             "HaptiPad %s",
		"macGames":            "Игры для Mac",
		"macGamesSwitch":      "Контроллер Xbox для игр Mac",
		"macGamesLive":        "Игры для Mac видят контроллер Xbox",
		"macGamesLiveShapes":  "Игры для Mac видят контроллер PlayStation",
		"macGamesNoShapes":    "В этом OpenJoystickDriver пока нет контроллера с ✕○□△",
		"ojdInputMonitoring":  "⚠️ OpenJoystickDriver нужен «Мониторинг ввода»",
		"openInputMonitoring": "Открыть «Мониторинг ввода»…",
		"macGamesHint":        "Через OpenJoystickDriver: Steam для Mac, App Store, GOG",
		"macGamesNeedOJD":     "Для игр Mac нужен OpenJoystickDriver (бесплатный)",
		"getOJD":              "Скачать OpenJoystickDriver для игр Mac…",
		"openOJD":             "Открыть OpenJoystickDriver",
		"macGamesProblem":     "⚠️ Игры для Mac: %s",
		"macGamesSwitchOwn":   "Виртуальный контроллер для игр Mac",
		"macGamesLiveOwn":     "Игры для Mac видят DualSense от HaptiPad",
		"macGamesOwnHint":     "Свой DualSense HaptiPad: Steam для Mac, App Store, GOG",
		"ownProblem":          "⚠️ DualSense от HaptiPad: %s",
		"ownInputMonitoring":  "⚠️ HaptiPad нужен «Мониторинг ввода»",
		"askInputMonitoring":  "Разрешить HaptiPad «Мониторинг ввода»…",
		"quit":                "Выйти из HaptiPad",
		"welcomeTitle":        "HaptiPad работает",
		"welcomeText": "Значок геймпада — в строке меню вверху экрана. В игры CrossOver HaptiPad добавится сам.\n\n" +
			"Открой HaptiPad на телефоне (та же Wi-Fi) и введи PIN:\n\n%s\n\n" +
			"Значка не видно? Разреши его в Системных настройках → Строка меню. Ещё один телефон потом: значок → «Подключить телефон…».",
		"welcomeDone":     "Готово",
		"welcomeSettings": "Открыть настройки строки меню",
	},
}

func tr(lang, key string, args ...any) string {
	s, ok := trayText[lang][key]
	if !ok {
		s = trayText["en"][key]
	}
	if len(args) > 0 {
		return fmt.Sprintf(s, args...)
	}
	return s
}

// shorten cuts s to n characters on a character boundary.
func shorten(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// gameNames lists the games for the menu; launchers (Steam and the like) are not games.
func gameNames(games []GameInfo) string {
	names := make([]string, 0, len(games))
	for _, g := range games {
		if g.Launcher {
			continue
		}
		n := g.Name
		if strings.HasSuffix(strings.ToLower(n), ".exe") {
			n = n[:len(n)-4]
		}
		names = append(names, n)
	}
	return shorten(strings.Join(names, ", "), 60)
}

// firstRun: no phone has paired yet, so opening the app shows the welcome window with a PIN
// (where the icon is, and what to do when macOS 26 keeps it out of the menu bar).
func (a *App) firstRun() bool { return !a.opts.noPIN && a.cfg.PhoneCount() == 0 }

// pairAlert is the window that shows a PIN: the welcome one on the first run, Pair a Phone after.
// pin is the open window's PIN (App.openPairing).
func pairAlert(lang, pin string, welcome bool) (title, text string) {
	if welcome {
		return tr(lang, "welcomeTitle"), tr(lang, "welcomeText", pinDisplay(pin))
	}
	return tr(lang, "pairTitle"), tr(lang, "pairText", pinDisplay(pin))
}

// trayView is the icon and the menu for how things stand now.
func (a *App) trayView(env trayEnv) trayView {
	t := func(key string, args ...any) string { return tr(env.lang, key, args...) }
	a.mu.Lock()
	b, bridgeErr := a.bridge, a.bridgeErr
	a.mu.Unlock()
	bottles, scanned := a.bottleViews()
	nat := a.native.Status()
	var phones []PhoneInfo
	var games []GameInfo
	if b != nil {
		phones, games = b.Snapshot()
	}

	v := trayView{Icon: iconWaiting}
	line := func(s string) { v.Items = append(v.Items, menuEntry{Title: s}) }
	act := func(s string, f func()) { v.Items = append(v.Items, menuEntry{Title: s, Action: f}) }

	var head string
	switch {
	case bridgeErr != "":
		v.Icon = iconProblem
		head = t("bridgeError")
		line(head)
		line(shorten(bridgeErr, 70))
		line(t("bridgeErrorHint"))
	case scanned && len(bottles) == 0 && !nat.Found && !nat.Own.Ready:
		head = t("noBottles")
		line(head)
		if !env.crossover {
			act(t("getCrossOver"), func() { env.openURL(crossoverURL) })
		}
		if !nat.Off {
			act(t("getOJD"), func() { env.openURL(ojdReleasesURL) })
		}
	case len(phones) == 0:
		head = t("waiting")
		line(head)
		line(t("waitingHint"))
	default:
		v.Icon = iconPlaying
		if len(phones) == 1 {
			head = t("phoneOne", phones[0].Name)
		} else {
			head = t("phoneMany", len(phones))
		}
		line(head)
		if names := gameNames(games); names != "" {
			line(t("game", names))
		} else if nat.Live == 0 && len(bottles) > 0 {
			line(t("noGame"))
		}
		if !nat.Off {
			// Live and Shapes count HaptiPad's own controllers too: they all have shapes
			if nat.Live > nat.Shapes {
				line(t("macGamesLive"))
			}
			if nat.Shapes > nat.Own.Live {
				line(t("macGamesLiveShapes"))
			}
			if nat.Own.Live > 0 {
				line(t("macGamesLiveOwn"))
			}
			switch {
			case nat.Own.Err != "" && nat.Own.Live < len(phones):
				if nat.Own.NeedsInputMonitoring {
					line(t("ownInputMonitoring"))
					act(t("askInputMonitoring"), func() {
						a.native.AskInputMonitoring()
						env.openURL(inputMonitoringURL)
					})
				} else {
					line(t("ownProblem", shorten(nat.Own.Err, 60)))
				}
			case nat.Live > 0:
			case !nat.Found && !nat.Own.Ready:
				act(t("getOJD"), func() { env.openURL(ojdReleasesURL) })
			case strings.Contains(nat.Err, "Input Monitoring"):
				line(t("ojdInputMonitoring"))
				act(t("openInputMonitoring"), func() { env.openURL(inputMonitoringURL) })
			case nat.Err != "":
				line(t("macGamesProblem", shorten(nat.Err, 60)))
				if nat.App != "" {
					act(t("openOJD"), a.native.OpenOJD)
				}
			}
		}
	}
	for _, bv := range bottles {
		if bv.Failed != "" {
			line(t("bottleFailedLine", bv.Name))
		}
	}
	if b != nil && b.OldPhone() {
		line(t("oldPhone"))
	}
	if b != nil && !a.opts.noPIN {
		for _, w := range b.Warnings() {
			line(t("pairFailed", w.Name, w.Addr))
		}
		if pin := b.PairingPIN(); pin != "" {
			line(t("pin", pinDisplay(pin)))
		}
		act(t("pairPhone"), requestPair)
	}
	if a.keys != nil && !env.keysReady && len(phones) > 0 {
		act(t("allowKeys"), a.keys.Ask)
	}
	v.Items = append(v.Items, menuEntry{Separator: true})

	if len(bottles) > 0 {
		var sub []menuEntry
		failed := false
		for _, bv := range bottles {
			title := bv.Name
			if bv.Failed != "" {
				title, failed = t("bottleFailedItem", bv.Name), true
			}
			name, on := bv.Name, bv.On
			sub = append(sub, menuEntry{Title: title, Checked: on, Action: func() { go a.SetBottle(name, !on) }})
		}
		sub = append(sub, menuEntry{Separator: true}, menuEntry{Title: t("bottlesHint")})
		if failed {
			sub = append(sub, menuEntry{Title: t("bottlesFailHint")})
		}
		v.Items = append(v.Items, menuEntry{Title: t("bottles"), Sub: sub})
	}
	off := nat.Off
	switchTitle := t("macGamesSwitch")
	if nat.Own.Ready {
		switchTitle = t("macGamesSwitchOwn") // not only Xbox now
	}
	mac := []menuEntry{{Title: switchTitle, Checked: !off, Action: func() { go a.native.SetOff(!off) }}, {Separator: true}}
	if nat.Own.Ready {
		mac = append(mac, menuEntry{Title: t("macGamesOwnHint")})
	}
	switch {
	case nat.Found:
		mac = append(mac, menuEntry{Title: t("macGamesHint")})
		if nat.NoShapes && !nat.Own.Ready {
			mac = append(mac, menuEntry{Title: t("macGamesNoShapes")})
		}
		if nat.App != "" {
			mac = append(mac, menuEntry{Title: t("openOJD"), Action: a.native.OpenOJD})
		}
	case !nat.Own.Ready:
		mac = append(mac, menuEntry{Title: t("macGamesNeedOJD")}, menuEntry{Title: t("getOJD"), Action: func() { env.openURL(ojdReleasesURL) }})
	}
	v.Items = append(v.Items, menuEntry{Title: t("macGames"), Sub: mac})
	if phones := a.cfg.Phones(); len(phones) > 0 && !a.opts.noPIN {
		var sub []menuEntry
		for _, ph := range phones {
			id := ph.ID
			sub = append(sub, menuEntry{Title: shorten(ph.Name, 40), Sub: []menuEntry{{Title: t("forgetPhone"), Action: func() { a.forget(id) }}}})
		}
		v.Items = append(v.Items, menuEntry{Title: t("phones"), Sub: sub})
	}
	if env.loginItem {
		on := env.loginOn
		v.Items = append(v.Items, menuEntry{Title: t("login"), Checked: on, Action: func() {
			if err := setLoginItem(!on); err != nil {
				a.logf("⚠️  Open at login: %v", err)
			}
		}})
	}
	var more []menuEntry
	if !a.opts.noPIN && a.cfg.PhoneCount() > 0 {
		more = append(more, menuEntry{Title: t("forget"), Action: func() { a.forget(0) }})
	}
	more = append(more, menuEntry{Title: t("openLog"), Action: func() { env.openURL(logFilePath()) }}, menuEntry{Separator: true})
	if env.address != "" {
		more = append(more, menuEntry{Title: t("address", env.address)})
	}
	more = append(more, menuEntry{Title: t("version", version)})
	v.Items = append(v.Items,
		menuEntry{Title: t("more"), Sub: more},
		menuEntry{Separator: true},
		menuEntry{Title: t("quit"), Key: "q", Action: env.quit},
	)
	v.Tooltip = "HaptiPad: " + head
	return v
}
