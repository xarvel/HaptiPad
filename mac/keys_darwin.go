//go:build darwin

package main

// Types on the Mac with CoreGraphics events, called through purego (no cgo, so the universal
// app still builds anywhere). macOS delivers them only after the user allows HaptiPad in
// System Settings → Privacy & Security → Accessibility.

import (
	"fmt"
	"os/exec"
	"runtime"
	"time"
	"unicode/utf16"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	cgHIDEventTap = 0
	flagShift     = 0x00020000
	flagControl   = 0x00040000
	flagOption    = 0x00080000
	flagCommand   = 0x00100000
)

var modifierKeys = []struct {
	mod  byte
	code uint16
	flag uint64
}{
	{ModControl, 0x3B, flagControl}, {ModOption, 0x3A, flagOption}, {ModShift, 0x38, flagShift}, {ModCommand, 0x37, flagCommand},
}

type macKeys struct {
	logf    func(string)
	queue   chan KeyEvent
	loadErr error

	createKeyboardEvent  func(source uintptr, code uint16, down bool) uintptr
	setUnicodeString     func(event uintptr, n uint64, chars *uint16)
	setFlags             func(event uintptr, flags uint64)
	post                 func(tap uint32, event uintptr)
	release              func(ref uintptr)
	isTrusted            func() bool
	isTrustedWithOptions func(options uintptr) bool
	dictionaryCreate     func(alloc uintptr, keys, values *uintptr, n int64, keyCallbacks, valueCallbacks uintptr) uintptr

	promptKey, cfTrue, keyCallbacks, valueCallbacks uintptr
}

func newSystemKeySink(logf func(string)) KeySink {
	m := &macKeys{logf: logf, queue: make(chan KeyEvent, 256)}
	if m.loadErr = m.load(); m.loadErr != nil {
		logf("⚠️  Keyboard mode is off: " + m.loadErr.Error())
		return m
	}
	go m.loop()
	return m
}

func (m *macKeys) load() (err error) {
	defer func() { // RegisterLibFunc panics when a symbol is missing
		if r := recover(); r != nil {
			err = fmt.Errorf("%v", r)
		}
	}()
	open := func(path string) uintptr {
		h, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			panic(err)
		}
		return h
	}
	sym := func(h uintptr, name string) uintptr {
		p, err := purego.Dlsym(h, name)
		if err != nil {
			panic(err)
		}
		return p
	}
	cg := open("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics")
	cf := open("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation")
	as := open("/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices")
	purego.RegisterLibFunc(&m.createKeyboardEvent, cg, "CGEventCreateKeyboardEvent")
	purego.RegisterLibFunc(&m.setUnicodeString, cg, "CGEventKeyboardSetUnicodeString")
	purego.RegisterLibFunc(&m.setFlags, cg, "CGEventSetFlags")
	purego.RegisterLibFunc(&m.post, cg, "CGEventPost")
	purego.RegisterLibFunc(&m.release, cf, "CFRelease")
	purego.RegisterLibFunc(&m.dictionaryCreate, cf, "CFDictionaryCreate")
	purego.RegisterLibFunc(&m.isTrusted, as, "AXIsProcessTrusted")
	purego.RegisterLibFunc(&m.isTrustedWithOptions, as, "AXIsProcessTrustedWithOptions")
	m.promptKey = deref(sym(as, "kAXTrustedCheckOptionPrompt")) // a CFStringRef constant
	m.cfTrue = deref(sym(cf, "kCFBooleanTrue"))
	m.keyCallbacks = sym(cf, "kCFTypeDictionaryKeyCallBacks") // structs: their address is what CF wants
	m.valueCallbacks = sym(cf, "kCFTypeDictionaryValueCallBacks")
	return nil
}

// deref reads the pointer-sized global at address p.
func deref(p uintptr) uintptr { return **(**uintptr)(unsafe.Pointer(&p)) }

func (m *macKeys) Ready() (bool, string) {
	if m.loadErr != nil {
		return false, m.loadErr.Error()
	}
	if !m.isTrusted() {
		return false, "accessibility"
	}
	return true, ""
}

// Ask shows the system dialog that leads to Accessibility and puts HaptiPad in the list there.
func (m *macKeys) Ask() {
	if m.loadErr != nil {
		return
	}
	keys, values := []uintptr{m.promptKey}, []uintptr{m.cfTrue}
	dict := m.dictionaryCreate(0, &keys[0], &values[0], 1, m.keyCallbacks, m.valueCallbacks)
	runtime.KeepAlive(keys)
	runtime.KeepAlive(values)
	if m.isTrustedWithOptions(dict) {
		m.logf("⌨️  Keyboard mode is allowed")
	}
	if dict != 0 {
		m.release(dict)
	}
	_ = exec.Command("open", "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility").Start()
}

func (m *macKeys) Type(e KeyEvent) bool {
	if m.loadErr != nil {
		return true // nothing will ever type it, so the phone should not keep resending
	}
	select {
	case m.queue <- e:
		return true
	default:
		return false
	}
}

func (m *macKeys) loop() {
	warned := false
	for e := range m.queue {
		if ok, _ := m.Ready(); !ok {
			if !warned {
				m.logf("⌨️  The phone is typing, but macOS does not let HaptiPad yet: allow it in Accessibility")
				warned = true
			}
			continue
		}
		warned = false
		for _, a := range keyActions(e) {
			if a.text != "" {
				m.typeText(a.text)
			} else {
				m.press(a.code, a.mods)
			}
		}
	}
}

func (m *macKeys) event(code uint16, down bool, flags uint64) {
	ev := m.createKeyboardEvent(0, code, down)
	if ev == 0 {
		return
	}
	m.setFlags(ev, flags)
	m.post(cgHIDEventTap, ev)
	m.release(ev)
}

// press holds the modifier keys down around the key, so Wine and games see them too.
func (m *macKeys) press(code uint16, mods byte) {
	var flags uint64
	for _, k := range modifierKeys {
		if mods&k.mod != 0 {
			flags |= k.flag
			m.event(k.code, true, flags)
		}
	}
	m.event(code, true, flags)
	m.event(code, false, flags)
	for i := len(modifierKeys) - 1; i >= 0; i-- {
		if k := modifierKeys[i]; mods&k.mod != 0 {
			flags &^= k.flag
			m.event(k.code, false, flags)
		}
	}
}

// typeText sends each character as its own key press carrying the character itself, so any
// language types right whatever keyboard layout the Mac has.
func (m *macKeys) typeText(s string) {
	for _, r := range s {
		units := utf16.Encode([]rune{r})
		for _, down := range [2]bool{true, false} {
			ev := m.createKeyboardEvent(0, 0, down)
			if ev == 0 {
				return
			}
			m.setFlags(ev, 0)
			m.setUnicodeString(ev, uint64(len(units)), &units[0])
			runtime.KeepAlive(units)
			m.post(cgHIDEventTap, ev)
			m.release(ev)
		}
		time.Sleep(time.Millisecond) // some games miss characters that arrive in the same instant
	}
}
