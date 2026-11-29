package main

// Keyboard mode: what the phone types arrives as KeyEvents and a KeySink types them on this
// computer (keys_darwin.go on a Mac). The tables here are plain data so they are tested anywhere.

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// KeyEvent is one thing typed on the phone: text, a key, or a key/character with modifiers.
type KeyEvent struct {
	Key  byte
	Mods byte
	Text string
}

// KeySink types KeyEvents on this computer.
type KeySink interface {
	// Ready tells whether typing works now; why is a short reason when it does not
	// ("accessibility" when macOS has not allowed it yet).
	Ready() (ok bool, why string)
	// Type queues an event and returns false when the queue is full (the phone sends it again).
	Type(e KeyEvent) bool
	// Ask asks the system for the permission typing needs.
	Ask()
}

var keyNames = map[byte]string{
	KeyEnter: "Enter", KeyEscape: "Esc", KeyBackspace: "Backspace", KeyTab: "Tab", KeySpace: "Space",
	KeyDelete: "Delete", KeyLeft: "Left", KeyRight: "Right", KeyUp: "Up", KeyDown: "Down",
	KeyHome: "Home", KeyEnd: "End", KeyPageUp: "PageUp", KeyPageDown: "PageDown",
}

func keyName(k byte) string {
	if k >= KeyF1 && k <= KeyF12 {
		return fmt.Sprintf("F%d", k-KeyF1+1)
	}
	if n, ok := keyNames[k]; ok {
		return n
	}
	return fmt.Sprintf("key%d", k)
}

func modNames(m byte) string {
	var s strings.Builder
	for _, x := range []struct {
		bit  byte
		name string
	}{{ModControl, "+ctrl"}, {ModOption, "+opt"}, {ModShift, "+shift"}, {ModCommand, "+cmd"}} {
		if m&x.bit != 0 {
			s.WriteString(x.name)
		}
	}
	return s.String()
}

func (e KeyEvent) String() string {
	var parts []string
	if e.Key != 0 {
		parts = append(parts, "key "+keyName(e.Key))
	}
	if e.Text != "" {
		parts = append(parts, "text "+strconv.Quote(e.Text))
	}
	return strings.Join(parts, ", ") + modNames(e.Mods)
}

// printSink only logs what arrives: `haptipad run --print-keys`, and computers that cannot type.
type printSink struct{ logf func(string) }

func (p printSink) Ready() (bool, string) { return true, "" }
func (p printSink) Type(e KeyEvent) bool {
	p.logf("⌨️  " + e.String())
	return true
}
func (p printSink) Ask() {}

// macKeyCodes: the keyboard mode's keys as macOS virtual key codes (Carbon kVK_*).
var macKeyCodes = map[byte]uint16{
	KeyEnter: 0x24, KeyEscape: 0x35, KeyBackspace: 0x33, KeyTab: 0x30, KeySpace: 0x31, KeyDelete: 0x75,
	KeyLeft: 0x7B, KeyRight: 0x7C, KeyUp: 0x7E, KeyDown: 0x7D,
	KeyHome: 0x73, KeyEnd: 0x77, KeyPageUp: 0x74, KeyPageDown: 0x79,
	KeyF1: 0x7A, KeyF1 + 1: 0x78, KeyF1 + 2: 0x63, KeyF1 + 3: 0x76, KeyF1 + 4: 0x60, KeyF1 + 5: 0x61,
	KeyF1 + 6: 0x62, KeyF1 + 7: 0x64, KeyF1 + 8: 0x65, KeyF1 + 9: 0x6D, KeyF1 + 10: 0x67, KeyF1 + 11: 0x6F,
}

// Key positions of the US layout. Shortcuts (⌘C, Ctrl+A…) are sent by position, which is how
// macOS matches them whatever the input language is.
var ansiCodes = map[rune]uint16{
	'a': 0x00, 's': 0x01, 'd': 0x02, 'f': 0x03, 'h': 0x04, 'g': 0x05, 'z': 0x06, 'x': 0x07, 'c': 0x08,
	'v': 0x09, 'b': 0x0B, 'q': 0x0C, 'w': 0x0D, 'e': 0x0E, 'r': 0x0F, 'y': 0x10, 't': 0x11, '1': 0x12,
	'2': 0x13, '3': 0x14, '4': 0x15, '6': 0x16, '5': 0x17, '=': 0x18, '9': 0x19, '7': 0x1A, '-': 0x1B,
	'8': 0x1C, '0': 0x1D, ']': 0x1E, 'o': 0x1F, 'u': 0x20, '[': 0x21, 'i': 0x22, 'p': 0x23, 'l': 0x25,
	'j': 0x26, '\'': 0x27, 'k': 0x28, ';': 0x29, '\\': 0x2A, ',': 0x2B, '/': 0x2C, 'n': 0x2D, 'm': 0x2E,
	'.': 0x2F, '`': 0x32, ' ': 0x31,
}

// what Shift makes of each key on the US layout
var ansiShifted = map[rune]rune{
	'!': '1', '@': '2', '#': '3', '$': '4', '%': '5', '^': '6', '&': '7', '*': '8', '(': '9', ')': '0',
	'_': '-', '+': '=', '{': '[', '}': ']', '|': '\\', ':': ';', '"': '\'', '<': ',', '>': '.', '?': '/', '~': '`',
}

// the Russian layout's letters sit on these US keys: ⌘+с on a Russian phone keyboard is ⌘C
var russianKeys = map[rune]rune{
	'й': 'q', 'ц': 'w', 'у': 'e', 'к': 'r', 'е': 't', 'н': 'y', 'г': 'u', 'ш': 'i', 'щ': 'o', 'з': 'p', 'х': '[', 'ъ': ']',
	'ф': 'a', 'ы': 's', 'в': 'd', 'а': 'f', 'п': 'g', 'р': 'h', 'о': 'j', 'л': 'k', 'д': 'l', 'ж': ';', 'э': '\'',
	'я': 'z', 'ч': 'x', 'с': 'c', 'м': 'v', 'и': 'b', 'т': 'n', 'ь': 'm', 'б': ',', 'ю': '.', 'ё': '`',
}

// ansiKey finds the key for a character typed with ⌘/Ctrl/Option, and whether it needs Shift.
func ansiKey(r rune) (code uint16, shift, ok bool) {
	if lower := unicode.ToLower(r); lower != r && (russianKeys[lower] != 0 || (r >= 'A' && r <= 'Z')) {
		r, shift = lower, true
	}
	if base, found := russianKeys[r]; found {
		r = base
	} else if base, found := ansiShifted[r]; found {
		r, shift = base, true
	}
	code, ok = ansiCodes[r]
	return code, shift, ok
}

// keyActions turns an event into presses and text runs in order: the key first, then the text;
// a single character with ⌘/Ctrl/Option becomes a shortcut, Enter/Tab inside text become keys,
// other control characters are dropped.
type keyAction struct {
	code uint16 // a key press when text is empty
	mods byte
	text string
}

func keyActions(e KeyEvent) []keyAction {
	var out []keyAction
	if code, ok := macKeyCodes[e.Key]; ok {
		out = append(out, keyAction{code: code, mods: e.Mods})
	}
	if e.Text == "" {
		return out
	}
	if e.Mods&(ModControl|ModOption|ModCommand) != 0 {
		if r := []rune(e.Text); len(r) == 1 {
			if code, shift, ok := ansiKey(r[0]); ok {
				mods := e.Mods
				if shift {
					mods |= ModShift
				}
				return append(out, keyAction{code: code, mods: mods})
			}
		}
	}
	var run strings.Builder
	flush := func() {
		if run.Len() > 0 {
			out = append(out, keyAction{text: run.String()})
			run.Reset()
		}
	}
	prev := rune(0)
	for _, r := range e.Text {
		cr := prev == '\r'
		prev = r
		switch {
		case r == '\n' && cr: // "\r\n" is one Enter
		case r == '\n' || r == '\r':
			flush()
			out = append(out, keyAction{code: macKeyCodes[KeyEnter]})
		case r == '\t':
			flush()
			out = append(out, keyAction{code: macKeyCodes[KeyTab]})
		case r < 0x20 || r == 0x7F:
		default:
			run.WriteRune(r)
		}
	}
	flush()
	return out
}
