package main

import (
	"bytes"
	"testing"
	"time"
)

const testPhoneID = 0x1122334455667788

func rejectReason(d []byte) byte {
	m, ok := parseReject(d)
	if !ok {
		return 0
	}
	return m.Reason
}

func TestPairingWithThePIN(t *testing.T) {
	tb := startTestBridge(t, true)
	ph := newFakePhone(t, tb, testPhoneID, "Test phone")

	// not paired: SESSION_INIT gets REJECT 1 for its eP
	eP := mustKey(t)
	ph.send(packSessionInit(ph.clientID, eP.PublicKey().Bytes()))
	d := ph.recv(tReject, time.Second, nil)
	m, _ := parseReject(d)
	mustf(t, m.Reason == rejectNotPaired && m.Ref == ref(eP.PublicKey().Bytes()) && m.ClientID == testPhoneID, "reject %+v", m)

	// the window is closed until the user shows a PIN
	_, d = ph.pairStart("123456")
	mustf(t, d != nil && d[5] == tReject && rejectReason(d) == rejectClosed, "closed window: %x", d)

	pin := tb.showPIN()
	mustf(t, len(pin) == 6 && tb.showPIN() == pin, "an open window keeps its PIN: %q", pin)
	wrong := "000000"
	if pin == wrong {
		wrong = "111111"
	}
	mustf(t, !ph.pair(wrong), "a wrong PIN paired")
	mustf(t, ph.pair(pin), "the right PIN did not pair")
	_, ok := tb.cfg.PhoneKey(testPhoneID)
	mustf(t, ok, "the Mac did not keep the key")
	_, ok = loadConfig(tb.cfg.path).PhoneKey(testPhoneID)
	mustf(t, ok, "the pairing was not saved")
	mustf(t, tb.PairingPIN() == "", "pairing must close once a phone paired")

	s := ph.connect()
	mustf(t, s == statusMsg{Slot: 0, Games: 0, EchoMs: 1234, Name: "TestMac"}, "status %+v", s)

	// the same phone later: a new session with the stored key, no PIN
	again := newFakePhone(t, tb, testPhoneID, "Test phone")
	again.key, again.paired = ph.key, true
	mustf(t, again.handshake(), "a paired phone must get a session without the PIN")
	mustf(t, again.connect().Name == "TestMac", "no STATUS in the new session")
}

func TestAWindowHasThreeTries(t *testing.T) {
	tb := startTestBridge(t, true)
	pin := tb.showPIN()
	wrong := "999999"
	if pin == wrong {
		wrong = "999998"
	}
	ph := newFakePhone(t, tb, testPhoneID, "Guesser")
	for i := 0; i < maxTries; i++ {
		_, d := ph.pairStart(wrong)
		mustf(t, d != nil && d[5] == tPairReply, "try %d got no PAIR_REPLY", i+1)
	}
	_, d := ph.pairStart(pin)
	mustf(t, d != nil && rejectReason(d) == rejectTooMany, "a fourth try must be refused: %x", d)
	mustf(t, tb.PairingPIN() == "", "too many tries must close pairing")
	_, d = ph.pairStart(pin)
	mustf(t, d != nil && rejectReason(d) == rejectClosed, "the old PIN must not work after that")
	mustf(t, len(tb.Warnings()) > 0 && tb.Warnings()[0].Name == "Guesser", "no warning: %+v", tb.Warnings())
	mustf(t, tb.showPIN() != "", "the user can open a new window")
}

func TestARepeatedPairStartIsNotANewTry(t *testing.T) {
	tb := startTestBridge(t, true)
	pin := tb.showPIN()
	ph := newFakePhone(t, tb, testPhoneID, "Test phone")
	pp := newPhonePairing(pin, ph.clientID, nil)
	var first []byte
	for i := 0; i < maxTries+3; i++ {
		ph.send(packPairStart(ph.clientID, pp.PA, ph.name))
		d := ph.recv(tPairReply, time.Second, nil)
		mustf(t, d != nil, "repeat %d: no PAIR_REPLY", i)
		if first == nil {
			first = d
		}
		mustf(t, bytes.Equal(d, first), "a repeat must get the same answer")
		time.Sleep(210 * time.Millisecond) // the cache answers five times a second
	}
	mustf(t, tb.tries == 1, "repeats counted as tries: %d", tb.tries)
}

func TestAForgedConfirmDoesNotCancelTheAttempt(t *testing.T) {
	tb := startTestBridge(t, true)
	pin := tb.showPIN()
	ph := newFakePhone(t, tb, testPhoneID, "Test phone")
	pp, d := ph.pairStart(pin)
	m, _ := parsePairReply(d)
	r, ok := pp.finish(m.MacID, m.PB, m.CB)
	mustf(t, ok, "cB did not match")
	attacker := newFakePhone(t, tb, testPhoneID, "Attacker")
	attacker.send(packPairConfirm(testPhoneID, make([]byte, 32), mustKey(t).PublicKey().Bytes()))
	mustf(t, attacker.recvAny(300*time.Millisecond, func(byte, []byte) bool { return true }) == nil, "a wrong cA got an answer")
	eP := mustKey(t)
	ph.send(packPairConfirm(testPhoneID, r.CA[:], eP.PublicKey().Bytes()))
	mustf(t, ph.takeAccept(r.K, eP, time.Second), "the real confirmation did not pair")
}

func TestOneChannelPerKeys(t *testing.T) {
	tb := startTestBridge(t, false)
	ph := newFakePhone(t, tb, testPhoneID, "Test phone")
	ph.connect()
	eP := mustKey(t)
	init := packSessionInit(ph.clientID, eP.PublicKey().Bytes())
	ph.send(init)
	a1 := ph.recv(tSessionAccept, time.Second, nil)
	time.Sleep(210 * time.Millisecond)
	ph.send(init)
	a2 := ph.recv(tSessionAccept, time.Second, nil)
	mustf(t, a1 != nil && bytes.Equal(a1, a2), "a repeated SESSION_INIT must get the same SESSION_ACCEPT")
	mustf(t, ph.acceptFrom(a1, ph.key, eP), "the accept does not check")
	ph.hello() // confirms the new session
	mustf(t, ph.recvInner(iStatus, time.Second, nil) != nil, "no STATUS in the new session")
	time.Sleep(210 * time.Millisecond)
	ph.send(init) // late duplicate after the session is confirmed: nothing, and the session lives on
	mustf(t, ph.recv(tSessionAccept, 400*time.Millisecond, nil) == nil, "a confirmed session's eP got a new SESSION_ACCEPT")
	ph.hello()
	mustf(t, ph.recvInner(iStatus, time.Second, nil) != nil, "the session broke")
}

func TestUnknownSessionGetsReject6(t *testing.T) {
	tb := startTestBridge(t, false)
	ph := newFakePhone(t, tb, testPhoneID, "Test phone")
	ph.connect()
	stale := newChannel(0xDEAD, ph.key, ph.key)
	ph.send(stale.seal(innerHello(1, "x")))
	m, ok := parseReject(ph.recv(tReject, time.Second, nil))
	mustf(t, ok && m.Reason == rejectNoSession && m.SID == 0xDEAD, "reject %+v", m)
}

func TestStateReachesTheGame(t *testing.T) {
	tb := startTestBridge(t, true)
	ph := newFakePhone(t, tb, testPhoneID, "Test phone")
	g := newFakeGame(t, tb)
	g.attach()
	first := g.pad(0, time.Second, nil)
	mustf(t, first != nil && !first.connected, "a new game gets every slot, slot 0 empty: %+v", first)
	ph.connect()
	mustf(t, g.pad(0, time.Second, func(p padMsg) bool { return p.connected }) != nil, "slot 0 not connected")
	pad := Pad{Buttons: 0x1000 | 0x0001, RT: 255, LX: 12345, LY: -20000, RY: 32767}
	ph.state(pad)
	got := g.pad(0, time.Second, func(p padMsg) bool { return p.pad == pad })
	mustf(t, got != nil && got.connected, "state did not reach the game")
}

func TestStatusCountsGames(t *testing.T) {
	tb := startTestBridge(t, true)
	g := newFakeGame(t, tb)
	g.attach()
	g.pad(0, time.Second, nil)
	s := newFakePhone(t, tb, testPhoneID, "Test phone").connect()
	mustf(t, s.Games == 1, "games = %d", s.Games)
}

func TestSilenceMakesInputNeutralButKeepsTheSlot(t *testing.T) {
	tb := startTestBridge(t, true)
	ph := newFakePhone(t, tb, testPhoneID, "Test phone")
	g := newFakeGame(t, tb)
	g.attach()
	ph.connect()
	pad := Pad{Buttons: 0x1000, LX: 30000}
	ph.state(pad)
	mustf(t, g.pad(0, time.Second, func(p padMsg) bool { return p.pad == pad }) != nil, "state lost")
	neutral := g.pad(0, 1500*time.Millisecond, func(p padMsg) bool { return p.connected && p.pad.Neutral() })
	mustf(t, neutral != nil, "input did not go neutral after 0.3 s of silence")
	ph.state(pad)
	mustf(t, g.pad(0, time.Second, func(p padMsg) bool { return p.pad == pad }) != nil, "input did not come back")
}

func TestOldStatesAreDropped(t *testing.T) {
	tb := startTestBridge(t, true)
	ph := newFakePhone(t, tb, testPhoneID, "Test phone")
	g := newFakeGame(t, tb)
	g.attach()
	ph.connect()
	ph.stateSeq(Pad{Buttons: 0x2000}, 10)
	mustf(t, g.pad(0, time.Second, func(p padMsg) bool { return p.pad.Buttons == 0x2000 }) != nil, "state lost")
	ph.stateSeq(Pad{Buttons: 0x4000}, 9)
	mustf(t, g.pad(0, 400*time.Millisecond, func(p padMsg) bool { return p.pad.Buttons == 0x4000 }) == nil, "an old state got through")
}

func TestForgedAndReplayedPacketsAreIgnored(t *testing.T) {
	tb := startTestBridge(t, true)
	ph := newFakePhone(t, tb, testPhoneID, "Test phone")
	g := newFakeGame(t, tb)
	g.attach()
	ph.connect()
	captured := ph.ch.seal(innerState(1000, Pad{Buttons: 0x8000}))
	ph.send(captured)
	mustf(t, g.pad(0, time.Second, func(p padMsg) bool { return p.pad.Buttons == 0x8000 }) != nil, "state lost")
	ph.state(Pad{})
	mustf(t, g.pad(0, time.Second, func(p padMsg) bool { return p.connected && p.pad.Neutral() }) != nil, "state lost")

	spoof := newFakePhone(t, tb, testPhoneID, "Spoof")
	spoof.send(captured) // a replay from another address
	forged := bytes.Clone(captured)
	forged[len(forged)-1] ^= 1
	spoof.send(forged)
	other := newChannel(ph.sid, [32]byte{1}, [32]byte{2}) // the right sid, the wrong keys
	spoof.send(other.seal(innerState(2000, Pad{Buttons: 0x8000})))
	mustf(t, g.pad(0, 500*time.Millisecond, func(p padMsg) bool { return p.pad.Buttons == 0x8000 }) == nil, "a replayed or forged state got through")
	ph.hello()
	mustf(t, ph.recvInner(iStatus, time.Second, nil) != nil, "the replay moved the phone's address")
}

func TestByeFreesTheSlot(t *testing.T) {
	tb := startTestBridge(t, true)
	ph := newFakePhone(t, tb, testPhoneID, "Test phone")
	g := newFakeGame(t, tb)
	g.attach()
	ph.connect()
	mustf(t, g.pad(0, time.Second, func(p padMsg) bool { return p.connected }) != nil, "not connected")
	ph.bye()
	mustf(t, g.pad(0, time.Second, func(p padMsg) bool { return !p.connected }) != nil, "BYE did not free the slot")
}

func TestForgetDropsThePhone(t *testing.T) {
	tb := startTestBridge(t, true)
	ph := newFakePhone(t, tb, testPhoneID, "Test phone")
	g := newFakeGame(t, tb)
	g.attach()
	ph.connect()
	mustf(t, g.pad(0, time.Second, func(p padMsg) bool { return p.connected }) != nil, "not connected")
	tb.Forget(testPhoneID)
	mustf(t, g.pad(0, time.Second, func(p padMsg) bool { return !p.connected }) != nil, "a forgotten phone kept its slot")
	ph.hello()
	m, ok := parseReject(ph.recv(tReject, time.Second, nil))
	mustf(t, ok && m.Reason == rejectNoSession, "a forgotten phone's session lives on: %+v", m)
	mustf(t, !ph.handshake(), "a forgotten phone got a session")
	_, ok = loadConfig(tb.cfg.path).PhoneKey(testPhoneID)
	mustf(t, !ok, "the key is still on disk")
}

func TestRumbleGoesToThePhoneAndExpires(t *testing.T) {
	tb := startTestBridge(t, true)
	ph := newFakePhone(t, tb, testPhoneID, "Test phone")
	g := newFakeGame(t, tb)
	g.attach()
	ph.connect()
	g.send(packRumble(tGameRumble, 0, 40000, 2000))
	slot, l, r, ok := parseInnerRumble(ph.recvInner(iRumble, time.Second, nil))
	mustf(t, ok && slot == 0 && l == 40000 && r == 2000, "rumble %v %d %d %d", ok, slot, l, r)
	mustf(t, ph.recvInner(iRumble, time.Second, rumbleIs(40000, 2000)) != nil, "non-zero rumble must be repeated")
	mustf(t, ph.recvInner(iRumble, 2500*time.Millisecond, rumbleIs(0, 0)) != nil, "rumble must stop when the game stops refreshing it")
}

func TestFourPlayersThenFull(t *testing.T) {
	tb := startTestBridge(t, false)
	var phones []*fakePhone
	for i := 0; i < 5; i++ {
		phones = append(phones, newFakePhone(t, tb, uint64(100+i), "P"))
	}
	var slots []int
	for _, p := range phones[:4] {
		slots = append(slots, p.connect().Slot)
	}
	mustf(t, slots[0] == 0 && slots[1] == 1 && slots[2] == 2 && slots[3] == 3, "slots %v", slots)
	fifth := phones[4]
	mustf(t, fifth.pair(testPIN), "the fifth phone could not pair")
	fifth.hello()
	mustf(t, fifth.recvInner(iFull, time.Second, nil) != nil, "a fifth phone must hear FULL")
	phones[2].bye()
	time.Sleep(100 * time.Millisecond)
	mustf(t, fifth.connect().Slot == 2, "the freed slot was not reused")
}

func TestSnapshotForTheMenu(t *testing.T) {
	tb := startTestBridge(t, false)
	newFakeGame(t, tb).attach()
	newFakePhone(t, tb, testPhoneID, "Pixel").connect()
	mustf(t, waitUntil(time.Second, func() bool {
		phones, games := tb.Snapshot()
		return len(phones) == 1 && phones[0].Name == "Pixel" && phones[0].Addr == "127.0.0.1" &&
			len(games) == 1 && games[0].Name == "Game.exe" && games[0].PID == 4242
	}), "snapshot does not show the phone and the game")
}

func TestTestBridgePINIsFixed(t *testing.T) {
	tb := startTestBridge(t, false)
	mustf(t, tb.showPIN() == testPIN && tb.PairingPIN() == testPIN, "a --no-pin bridge uses %s", testPIN)
	ph := newFakePhone(t, tb, testPhoneID, "Test phone")
	mustf(t, !ph.pair("123456"), "even a test bridge wants its PIN")
	mustf(t, ph.pair(testPIN), "the test PIN did not pair")
}
