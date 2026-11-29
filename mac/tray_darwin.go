//go:build darwin

package main

// The menu bar icon, drawn by AppKit through the Objective-C runtime (purego, no cgo, so the
// universal app still builds anywhere). All of it runs on the main thread: init locks main() to
// it, [NSApp run] never returns, and the timer, the menu delegate and the menu actions are called
// back on it. What the menu says comes from App.trayView (tray.go).

import (
	"fmt"
	"os"
	"runtime"
	"sync"
	"time"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

func init() { runtime.LockOSThread() }

var (
	selMu    sync.Mutex
	selCache = map[string]objc.SEL{}
)

func sel(name string) objc.SEL {
	selMu.Lock()
	defer selMu.Unlock()
	s, ok := selCache[name]
	if !ok {
		s = objc.RegisterName(name)
		selCache[name] = s
	}
	return s
}

func class(name string) objc.ID { return objc.ID(objc.GetClass(name)) }

func nsString(s string) objc.ID { return class("NSString").Send(sel("stringWithUTF8String:"), s) }

type autoreleasePool objc.ID

func newPool() autoreleasePool { return autoreleasePool(class("NSAutoreleasePool").Send(sel("new"))) }

func (p autoreleasePool) drain() { objc.ID(p).Send(sel("drain")) }

type macTray struct {
	app        *App
	lang       string
	bar        objc.ID
	item       objc.ID
	button     objc.ID
	menu       objc.ID
	controller objc.ID
	images     [3]objc.ID // by trayIcon
	shown      trayIcon
	tooltip    string
	view       trayView
	built      string   // signature of the view the menu was built from
	actions    []func() // by menu item tag
	open       bool
	alerting   bool      // a PIN window is on screen
	alertSince time.Time // since when
	quitting   bool
}

var theTray *macTray // the Objective-C callbacks find it here

const maxAlertTime = 15 * time.Minute

// runTray shows the icon and runs AppKit until Quit. It returns only if the icon cannot be shown.
func runTray(a *App, openMenu bool) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%v", r)
		}
	}()
	if _, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_NOW|purego.RTLD_GLOBAL); err != nil {
		return err
	}
	if objc.GetClass("NSStatusBar") == 0 {
		return fmt.Errorf("AppKit did not load")
	}
	controller, err := registerTrayController()
	if err != nil {
		return err
	}
	pool := newPool()
	t := &macTray{app: a, shown: -1}
	theTray = t
	t.lang = macLanguage()
	nsApp := class("NSApplication").Send(sel("sharedApplication"))
	nsApp.Send(sel("setActivationPolicy:"), 1) // accessory: no Dock icon, as LSUIElement says
	t.controller = objc.ID(controller).Send(sel("new"))
	nsApp.Send(sel("setDelegate:"), t.controller) // for a second double-click on the app
	t.bar = class("NSStatusBar").Send(sel("systemStatusBar"))
	t.item = t.bar.Send(sel("statusItemWithLength:"), float64(-1)) // NSVariableStatusItemLength
	t.item.Send(sel("retain"))
	t.button = t.item.Send(sel("button"))
	for i, name := range [3]string{"gamecontroller", "gamecontroller.fill", "exclamationmark.triangle"} {
		t.images[i] = symbolImage(name)
	}
	t.menu = class("NSMenu").Send(sel("alloc")).Send(sel("initWithTitle:"), nsString("HaptiPad"))
	t.menu.Send(sel("setDelegate:"), t.controller)
	t.item.Send(sel("setMenu:"), t.menu)
	t.refresh()
	timer := class("NSTimer").Send(sel("timerWithTimeInterval:target:selector:userInfo:repeats:"),
		float64(1), t.controller, sel("tick:"), objc.ID(0), true)
	class("NSRunLoop").Send(sel("mainRunLoop")).Send(sel("addTimer:forMode:"), timer, commonModes())
	if openMenu {
		requestMenu()
	}
	pool.drain()
	nsApp.Send(sel("run"))
	return nil
}

func registerTrayController() (objc.Class, error) {
	if c := objc.GetClass("HaptipadTrayController"); c != 0 {
		return c, nil
	}
	var protocols []*objc.Protocol
	for _, name := range []string{"NSMenuDelegate", "NSApplicationDelegate"} {
		if p := objc.GetProtocol(name); p != nil {
			protocols = append(protocols, p)
		}
	}
	return objc.RegisterClass("HaptipadTrayController", objc.GetClass("NSObject"), protocols, nil, []objc.MethodDef{
		{Cmd: sel("tick:"), Fn: func(_ objc.ID, _ objc.SEL, _ objc.ID) { theTray.callback(theTray.tick) }},
		{Cmd: sel("menuAction:"), Fn: func(_ objc.ID, _ objc.SEL, sender objc.ID) {
			theTray.callback(func() { theTray.action(objc.Send[int](sender, sel("tag"))) })
		}},
		{Cmd: sel("welcome:"), Fn: func(_ objc.ID, _ objc.SEL, _ objc.ID) { theTray.callback(theTray.welcome) }},
		{Cmd: sel("pair:"), Fn: func(_ objc.ID, _ objc.SEL, _ objc.ID) { theTray.callback(func() { theTray.showPIN(false) }) }},
		{Cmd: sel("menuNeedsUpdate:"), Fn: func(_ objc.ID, _ objc.SEL, _ objc.ID) {
			theTray.callback(func() { theTray.refresh(); theTray.rebuild() })
		}},
		{Cmd: sel("menuWillOpen:"), Fn: func(_ objc.ID, _ objc.SEL, _ objc.ID) {
			theTray.open = true
			theTray.app.rescan()
		}},
		{Cmd: sel("menuDidClose:"), Fn: func(_ objc.ID, _ objc.SEL, _ objc.ID) { theTray.open = false }},
		// Finder does not start a second copy of a running app, it sends it "reopen" instead
		{Cmd: sel("applicationShouldHandleReopen:hasVisibleWindows:"), Fn: func(_ objc.ID, _ objc.SEL, _ objc.ID, _ bool) bool {
			requestMenu()
			return false
		}},
	})
}

// callback runs f inside an autorelease pool and keeps a Go panic from taking AppKit down.
func (t *macTray) callback(f func()) {
	pool := newPool()
	defer pool.drain()
	defer func() {
		if r := recover(); r != nil {
			t.app.logf("⚠️  Menu bar: %v", r)
		}
	}()
	f()
}

func (t *macTray) tick() {
	if t.quitting {
		return
	}
	if t.alerting {
		// the timer also runs in the alert's modal loop: the PIN on screen keeps pairing open,
		// and the alert goes away by itself once the phone has paired
		// (at most 15 minutes: an alert under other windows must not keep pairing open for hours)
		if paired.Swap(false) || time.Since(t.alertSince) > maxAlertTime || !t.app.pairingStillOpen() {
			class("NSApplication").Send(sel("sharedApplication")).Send(sel("stopModalWithCode:"), 1000)
		}
		return
	}
	t.refresh()
	if t.open && t.view.signature() != t.built {
		t.rebuild() // something changed while the menu is open: a phone came, a game started
	}
	if !t.open && menuRequested.Swap(false) {
		// after this timer call returns, so the timer keeps the open menu up to date
		t.controller.Send(sel("performSelector:withObject:afterDelay:"), sel("welcome:"), objc.ID(0), float64(0))
	} else if !t.open && pairRequested.Swap(false) {
		t.controller.Send(sel("performSelector:withObject:afterDelay:"), sel("pair:"), objc.ID(0), float64(0))
	}
}

// welcome answers a launch by hand: the welcome window with a PIN until a phone has paired,
// then the menu.
func (t *macTray) welcome() {
	if !t.app.firstRun() {
		t.button.Send(sel("performClick:"), objc.ID(0)) // opens the menu
		return
	}
	t.showPIN(true)
}

// showPIN opens the pairing window and shows its PIN until the user closes the alert or a phone
// pairs; pairing stays open 5 minutes after that.
func (t *macTray) showPIN(welcome bool) {
	pin := t.app.openPairing()
	if pin == "" {
		t.button.Send(sel("performClick:"), objc.ID(0)) // the bridge is not up: the menu says why
		return
	}
	paired.Store(false)
	title, text := pairAlert(t.lang, pin, welcome)
	alert := class("NSAlert").Send(sel("alloc")).Send(sel("init"))
	alert.Send(sel("setMessageText:"), nsString(title))
	alert.Send(sel("setInformativeText:"), nsString(text))
	alert.Send(sel("addButtonWithTitle:"), nsString(tr(t.lang, "pairDone")))
	if welcome {
		alert.Send(sel("addButtonWithTitle:"), nsString(tr(t.lang, "welcomeSettings")))
	}
	nsApp := class("NSApplication").Send(sel("sharedApplication"))
	if objc.Send[bool](nsApp, sel("respondsToSelector:"), sel("activate")) {
		nsApp.Send(sel("activate")) // macOS 14+
	} else {
		nsApp.Send(sel("activateIgnoringOtherApps:"), true)
	}
	t.alerting, t.alertSince = true, time.Now()
	answer := objc.Send[int](alert, sel("runModal"))
	t.alerting = false
	alert.Send(sel("release"))
	t.app.pairingStillOpen() // 5 more minutes from now, if no phone has paired yet
	if answer == 1001 {      // NSAlertSecondButtonReturn
		_ = openURL(menuBarSettingsURL)
	}
}

func (t *macTray) env() trayEnv {
	ready := true
	if t.app.keys != nil {
		ready, _ = t.app.keys.Ready()
	}
	wine, _ := crossoverWine(t.app.crossover)
	return trayEnv{
		lang: t.lang, crossover: wine != "", loginItem: true, loginOn: loginItemEnabled(),
		keysReady: ready, address: primaryIP(),
		quit:    t.quit,
		openURL: func(u string) { _ = openURL(u) },
	}
}

// refresh recomputes the view and updates the icon and its tooltip.
func (t *macTray) refresh() {
	t.view = t.app.trayView(t.env())
	if t.view.Icon != t.shown {
		t.shown = t.view.Icon
		if img := t.images[t.shown]; img != 0 {
			t.button.Send(sel("setImage:"), img)
		} else {
			t.button.Send(sel("setTitle:"), nsString([3]string{"🎮", "🎮", "⚠️"}[t.shown]))
		}
	}
	if t.view.Tooltip != t.tooltip {
		t.tooltip = t.view.Tooltip
		t.button.Send(sel("setToolTip:"), nsString(t.tooltip))
	}
}

// rebuild replaces the menu items with the current view.
func (t *macTray) rebuild() {
	t.menu.Send(sel("removeAllItems"))
	t.actions = t.actions[:0]
	t.add(t.menu, t.view.Items)
	t.built = t.view.signature()
}

func (t *macTray) add(menu objc.ID, items []menuEntry) {
	for _, e := range items {
		if e.Separator {
			menu.Send(sel("addItem:"), class("NSMenuItem").Send(sel("separatorItem")))
			continue
		}
		var action objc.SEL // none: AppKit greys the item out
		if e.Action != nil {
			action = sel("menuAction:")
		}
		it := class("NSMenuItem").Send(sel("alloc")).Send(sel("initWithTitle:action:keyEquivalent:"),
			nsString(e.Title), action, nsString(e.Key))
		if e.Action != nil {
			it.Send(sel("setTarget:"), t.controller)
			it.Send(sel("setTag:"), len(t.actions))
			t.actions = append(t.actions, e.Action)
		}
		if e.Checked {
			it.Send(sel("setState:"), 1) // NSControlStateValueOn
		}
		if len(e.Sub) > 0 {
			sub := class("NSMenu").Send(sel("alloc")).Send(sel("initWithTitle:"), nsString(e.Title))
			t.add(sub, e.Sub)
			it.Send(sel("setSubmenu:"), sub)
			sub.Send(sel("release"))
		}
		menu.Send(sel("addItem:"), it)
		it.Send(sel("release"))
	}
}

func (t *macTray) action(tag int) {
	if tag >= 0 && tag < len(t.actions) {
		t.actions[tag]()
	}
}

func (t *macTray) quit() {
	t.quitting = true
	t.bar.Send(sel("removeStatusItem:"), t.item)
	go func() {
		t.app.shutdown()
		os.Exit(0)
	}()
}

// symbolImage is an SF Symbol drawn like the other menu bar icons, or 0 when there is none.
func symbolImage(name string) objc.ID {
	img := class("NSImage").Send(sel("imageWithSystemSymbolName:accessibilityDescription:"), nsString(name), nsString("HaptiPad"))
	if img != 0 {
		img.Send(sel("setTemplate:"), true)
		img.Send(sel("retain"))
	}
	return img
}

// commonModes is NSRunLoopCommonModes: the timer then also fires while the menu is open.
func commonModes() objc.ID {
	if h, err := purego.Dlopen("/System/Library/Frameworks/Foundation.framework/Foundation", purego.RTLD_NOW|purego.RTLD_GLOBAL); err == nil {
		if p, err := purego.Dlsym(h, "NSRunLoopCommonModes"); err == nil && p != 0 {
			if mode := objc.ID(deref(p)); mode != 0 {
				return mode
			}
		}
	}
	return nsString("kCFRunLoopDefaultMode")
}

func macLanguage() string {
	langs := class("NSLocale").Send(sel("preferredLanguages"))
	if langs == 0 {
		return "en"
	}
	first := langs.Send(sel("firstObject"))
	if first == 0 {
		return "en"
	}
	return pickLanguage(objc.Send[string](first, sel("UTF8String")))
}
