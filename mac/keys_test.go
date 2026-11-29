package main

import (
	"reflect"
	"sync"
	"testing"
	"time"
)

type fakeSink struct {
	mu     sync.Mutex
	events []KeyEvent
	ready  bool
	full   bool
}

func (f *fakeSink) Ready() (bool, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ready {
		return true, ""
	}
	return false, "accessibility"
}

func (f *fakeSink) Type(e KeyEvent) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.full {
		return false
	}
	f.events = append(f.events, e)
	return true
}

func (f *fakeSink) Ask() {}

func (f *fakeSink) set(ready, full bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ready, f.full = ready, full
}

func (f *fakeSink) got() []KeyEvent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]KeyEvent(nil), f.events...)
}

func (p *fakePhone) keys(session, seq uint32, key, mods byte, text string) {
	p.sealed(innerKeys(keysMsg{session, seq, key, mods, text}))
}

// keysAck waits for the next KEYS_ACK and returns (session, seq); ok is false when none came.
func (p *fakePhone) keysAck(timeout time.Duration) (uint32, uint32, bool) {
	return parseInnerKeysAck(p.recvInner(iKeysAck, timeout, nil))
}

func expectAck(t *testing.T, p *fakePhone, session, seq uint32) {
	t.Helper()
	s, q, ok := p.keysAck(time.Second)
	mustf(t, ok && s == session && q == seq, "ack: got %v %x/%d, want %x/%d", ok, s, q, session, seq)
}

func TestKeysArriveOnceAndInOrder(t *testing.T) {
	sink := &fakeSink{ready: true}
	tb := startTestBridgeKeys(t, false, sink)
	ph := newFakePhone(t, tb, testPhoneID, "Test phone")
	ph.connect()
	const s = 0xA1B2C3D4
	ph.keys(s, 1, 0, 0, "ab")
	expectAck(t, ph, s, 1)
	ph.keys(s, 1, 0, 0, "ab") // a resend after a lost ACK
	expectAck(t, ph, s, 1)
	ph.keys(s, 3, KeyEnter, 0, "") // 2 was lost on the way
	expectAck(t, ph, s, 1)
	ph.keys(s, 2, KeyTab, ModShift, "")
	expectAck(t, ph, s, 2)
	ph.keys(s, 3, KeyEnter, 0, "")
	expectAck(t, ph, s, 3)
	want := []KeyEvent{{0, 0, "ab"}, {KeyTab, ModShift, ""}, {KeyEnter, 0, ""}}
	mustf(t, reflect.DeepEqual(sink.got(), want), "events %v", sink.got())
}

func TestANewKeySessionStartsOver(t *testing.T) {
	sink := &fakeSink{ready: true}
	tb := startTestBridgeKeys(t, false, sink)
	ph := newFakePhone(t, tb, testPhoneID, "Test phone")
	ph.connect()
	ph.keys(1, 1, 0, 0, "a")
	ph.keys(1, 2, 0, 0, "b")
	expectAck(t, ph, 1, 1)
	expectAck(t, ph, 1, 2)
	ph.keys(2, 1, 0, 0, "c") // the app restarted
	expectAck(t, ph, 2, 1)
	mustf(t, reflect.DeepEqual(sink.got(), []KeyEvent{{0, 0, "a"}, {0, 0, "b"}, {0, 0, "c"}}), "events %v", sink.got())
}

func TestKeysFromStrangersAreIgnored(t *testing.T) {
	sink := &fakeSink{ready: true}
	tb := startTestBridgeKeys(t, true, sink)
	ph := newFakePhone(t, tb, testPhoneID, "Test phone")
	ph.connect()

	stranger := newFakePhone(t, tb, 0x99, "Stranger")
	mustf(t, !stranger.pair("123456"), "a stranger paired without the window")
	stranger.ch = newChannel(ph.sid, [32]byte{7}, [32]byte{8}) // the paired phone's sid, made-up keys
	stranger.keys(1, 1, 0, 0, "rm -rf ~")
	_, _, ok := stranger.keysAck(400 * time.Millisecond)
	mustf(t, !ok, "a stranger got an ACK")
	mustf(t, len(sink.got()) == 0, "typed: %v", sink.got())
}

func TestKeyStreamOutlivesTheSession(t *testing.T) {
	sink := &fakeSink{ready: true}
	tb := startTestBridgeKeys(t, false, sink)
	ph := newFakePhone(t, tb, testPhoneID, "Test phone")
	ph.connect()
	ph.keys(5, 1, 0, 0, "a")
	expectAck(t, ph, 5, 1)
	ph.keys(5, 2, 0, 0, "b") // taken, but say its ACK got lost and then the Wi-Fi went away
	expectAck(t, ph, 5, 2)
	ph.bye()
	time.Sleep(100 * time.Millisecond)
	ph.ch = nil
	ph.connect()             // a new session
	ph.keys(5, 2, 0, 0, "b") // the phone resends what it has not seen acknowledged
	expectAck(t, ph, 5, 2)
	ph.keys(5, 3, 0, 0, "c")
	expectAck(t, ph, 5, 3)
	mustf(t, reflect.DeepEqual(sink.got(), []KeyEvent{{0, 0, "a"}, {0, 0, "b"}, {0, 0, "c"}}), "events %v", sink.got())
}

func TestAStreamNewToTheMacStartsWhereThePhoneIs(t *testing.T) {
	sink := &fakeSink{ready: true}
	tb := startTestBridgeKeys(t, false, sink)
	ph := newFakePhone(t, tb, testPhoneID, "Test phone")
	ph.connect()
	ph.keys(9, 42, 0, 0, "b") // the Mac app restarted while the phone was at event 42
	expectAck(t, ph, 9, 42)
	ph.keys(9, 43, 0, 0, "c")
	expectAck(t, ph, 9, 43)
	mustf(t, reflect.DeepEqual(sink.got(), []KeyEvent{{0, 0, "b"}, {0, 0, "c"}}), "events %v", sink.got())
}

func TestAReplacedKeyStreamStaysReplaced(t *testing.T) {
	sink := &fakeSink{ready: true}
	tb := startTestBridgeKeys(t, false, sink)
	ph := newFakePhone(t, tb, testPhoneID, "Test phone")
	ph.connect()
	ph.keys(1, 1, 0, 0, "a")
	expectAck(t, ph, 1, 1)
	ph.keys(2, 1, 0, 0, "b") // a new stream
	expectAck(t, ph, 2, 1)
	ph.keys(1, 2, 0, 0, "late") // a late packet of the old stream: ignored, no switching back
	_, _, ok := ph.keysAck(300 * time.Millisecond)
	mustf(t, !ok, "the old stream got an answer")
	ph.keys(2, 2, 0, 0, "c")
	expectAck(t, ph, 2, 2)
	mustf(t, reflect.DeepEqual(sink.got(), []KeyEvent{{0, 0, "a"}, {0, 0, "b"}, {0, 0, "c"}}), "events %v", sink.got())
}

func TestAFullKeyQueueIsResent(t *testing.T) {
	sink := &fakeSink{ready: true, full: true}
	tb := startTestBridgeKeys(t, false, sink)
	ph := newFakePhone(t, tb, testPhoneID, "Test phone")
	ph.connect()
	ph.keys(7, 1, 0, 0, "a")
	expectAck(t, ph, 7, 0)
	sink.set(true, false)
	ph.keys(7, 1, 0, 0, "a")
	expectAck(t, ph, 7, 1)
	mustf(t, reflect.DeepEqual(sink.got(), []KeyEvent{{0, 0, "a"}}), "events %v", sink.got())
}

func TestStatusSaysWhetherTheMacCanType(t *testing.T) {
	flags := func(tb *testBridge) uint16 {
		ph := newFakePhone(t, tb, testPhoneID, "Test phone")
		return ph.connect().Flags
	}
	mustf(t, flags(startTestBridgeKeys(t, false, nil)) == 0, "no keyboard: the flag must be off")
	sink := &fakeSink{}
	tb := startTestBridgeKeys(t, false, sink)
	mustf(t, flags(tb) == 0, "no permission: the flag must be off")
	sink.set(true, false)
	mustf(t, flags(tb) == statusKeyboard, "ready: the flag must be on")
}

func TestKeyActions(t *testing.T) {
	enter, tab := macKeyCodes[KeyEnter], macKeyCodes[KeyTab]
	for _, c := range []struct {
		in   KeyEvent
		want []keyAction
	}{
		{KeyEvent{Text: "Привет"}, []keyAction{{text: "Привет"}}},
		{KeyEvent{Text: "a\nb\tc\x07"}, []keyAction{{text: "a"}, {code: enter}, {text: "b"}, {code: tab}, {text: "c"}}},
		{KeyEvent{Text: "a\r\nb\r\rc"}, []keyAction{{text: "a"}, {code: enter}, {text: "b"}, {code: enter}, {code: enter}, {text: "c"}}},
		{KeyEvent{Key: KeyLeft, Mods: ModShift}, []keyAction{{code: 0x7B, mods: ModShift}}},
		{KeyEvent{Text: "q", Mods: ModCommand}, []keyAction{{code: 0x0C, mods: ModCommand}}},
		{KeyEvent{Text: "Z", Mods: ModCommand}, []keyAction{{code: 0x06, mods: ModCommand | ModShift}}},
		{KeyEvent{Text: "?", Mods: ModControl}, []keyAction{{code: 0x2C, mods: ModControl | ModShift}}},
		{KeyEvent{Text: "с", Mods: ModCommand}, []keyAction{{code: 0x08, mods: ModCommand}}}, // Cyrillic es: ⌘C
		{KeyEvent{Text: "é", Mods: ModCommand}, []keyAction{{text: "é"}}},                    // no key for it: just type it
		{KeyEvent{Key: KeyEnter, Text: "x"}, []keyAction{{code: enter}, {text: "x"}}},
		{KeyEvent{Key: 99}, nil},
		{KeyEvent{Key: KeyF1 + 4}, []keyAction{{code: 0x60}}}, // F5
	} {
		if got := keyActions(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%v: got %+v, want %+v", c.in, got, c.want)
		}
	}
}

func TestEveryKeyHasAMacKeyCode(t *testing.T) {
	for k := byte(KeyEnter); k <= KeyPageDown; k++ {
		_, ok := macKeyCodes[k]
		mustf(t, ok, "no key code for %s", keyName(k))
	}
	for k := byte(KeyF1); k <= KeyF12; k++ {
		_, ok := macKeyCodes[k]
		mustf(t, ok, "no key code for %s", keyName(k))
	}
}

func TestKeyEventsPrintReadably(t *testing.T) {
	for _, c := range []struct {
		in   KeyEvent
		want string
	}{
		{KeyEvent{Text: "Привет \"мир\""}, `text "Привет \"мир\""`},
		{KeyEvent{Key: KeyTab, Mods: ModShift}, "key Tab+shift"},
		{KeyEvent{Text: "q", Mods: ModCommand | ModControl}, `text "q"+ctrl+cmd`},
		{KeyEvent{Key: KeyF12}, "key F12"},
	} {
		mustf(t, c.in.String() == c.want, "%q, want %q", c.in.String(), c.want)
	}
}
