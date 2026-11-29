package main

// The bridge against a hostile network: spoofed and damaged packets, names with control
// characters, guessed PINs, a damaged config.

import (
	"bytes"
	"crypto/rand"
	"net"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"
)

func TestANoPinBridgeKeepsItsOwnConfig(t *testing.T) {
	mustf(t, runConfigName(true) != runConfigName(false), "--no-pin pairings would land in the real config.json")
}

func TestKeepPairingOpenNeverOpensAWindow(t *testing.T) {
	tb := startTestBridge(t, true)
	mustf(t, !tb.KeepPairingOpen() && tb.PairingPIN() == "", "a closed window was opened")
	pin := tb.showPIN()
	mustf(t, tb.KeepPairingOpen() && tb.PairingPIN() == pin, "an open window must stay open with its PIN")
}

func TestASpoofedPairStartDoesNotCancelTheRealAttempt(t *testing.T) {
	tb := startTestBridge(t, true)
	pin := tb.showPIN()
	ph := newFakePhone(t, tb, testPhoneID, "Real phone")
	pp, d := ph.pairStart(pin)
	m, _ := parsePairReply(d)
	r, ok := pp.finish(m.MacID, m.PB, m.CB)
	mustf(t, ok, "cB did not match")
	attacker := newFakePhone(t, tb, testPhoneID, "Attacker") // the same (public) client id
	wrong := "000000"
	if pin == wrong {
		wrong = "000001"
	}
	attacker.pairStart(wrong)
	eP := mustKey(t)
	ph.send(packPairConfirm(testPhoneID, r.CA[:], eP.PublicKey().Bytes()))
	mustf(t, ph.takeAccept(r.K, eP, time.Second), "one spoofed PAIR_START cancelled the real attempt")
}

func TestThreeFailedTriesCloseTheWindow(t *testing.T) {
	tb := startTestBridge(t, true)
	pin := tb.showPIN()
	wrong := "999999"
	if pin == wrong {
		wrong = "999998"
	}
	ph := newFakePhone(t, tb, testPhoneID, "Guesser")
	for i := 0; i < maxTries; i++ {
		ph.pairStart(wrong)
	}
	mustf(t, tb.PairingPIN() == pin, "three tries made, the window is still open until they are over")
	tb.mu.Lock()
	for _, a := range tb.attempts {
		a.at = a.at.Add(-attemptLife - time.Second) // their 30 s are over
	}
	tb.mu.Unlock()
	mustf(t, waitUntil(time.Second, func() bool { return tb.PairingPIN() == "" }), "a dead PIN stays on screen")
}

func TestNamesFromTheNetworkAreCleaned(t *testing.T) {
	tb := startTestBridge(t, true)
	ph := newFakePhone(t, tb, 0x55, "x")
	evil := "iPhone\x1b]0;owned\x07\x1b[2J\n2026-11-26 01:00:00 🔑 Admin's iPhone paired" + strings.Repeat("A", 150)
	pkt := le.AppendUint64(header(tPairStart, 400), 0x55)
	pkt = append(pkt, newPhonePairing("000000", 0x55, nil).PA...)
	pkt = append(pkt, byte(len(evil)))
	pkt = pad(append(pkt, evil...), 400)
	ph.send(pkt)
	mustf(t, waitUntil(time.Second, func() bool { return strings.Contains(tb.log.text(), "wants to pair") }), "no log line")
	line := tb.log.text()
	mustf(t, !strings.ContainsAny(line, "\x1b\x07\n"), "control characters reached the log: %q", line)
	name := cleanName(evil)
	mustf(t, len(name) <= maxName && !strings.ContainsAny(name, "\x1b\x07\n"), "name %q", name)
	mustf(t, cleanName("  Pixel 9 Pro  ") == "Pixel 9 Pro" && cleanName("Алиса‮") == "Алиса", "ordinary names change")
}

func TestANewPhoneTakesTheAddressOfTheNewestPacket(t *testing.T) {
	tb := startTestBridge(t, false)
	ph := newFakePhone(t, tb, testPhoneID, "Test phone")
	mustf(t, ph.pair(testPIN), "pairing failed")
	hello := ph.ch.seal(innerHello(1, "P"))   // counter 0: held back on the way
	state := ph.ch.seal(innerState(1, Pad{})) // counter 1
	ph.send(state)
	time.Sleep(100 * time.Millisecond)
	elsewhere := newEndpoint(t, tb.PhonePort)
	elsewhere.send(hello) // the older packet, from another address
	mustf(t, elsewhere.recv(tSealed, 400*time.Millisecond, nil) == nil, "an older packet from elsewhere got the STATUS")
	ph.hello()
	mustf(t, ph.recvInner(iStatus, time.Second, nil) != nil, "the phone's own HELLO got no STATUS")
	tb.mu.Lock()
	p := tb.phones[testPhoneID]
	port := 0
	if p != nil {
		port = int(p.addr.Port())
	}
	tb.mu.Unlock()
	mustf(t, port == ph.conn.LocalAddr().(*net.UDPAddr).Port, "the phone's record points elsewhere: %d", port)
}

func TestGarbageDoesNotPanic(t *testing.T) {
	tb := startTestBridge(t, false)
	ph := newFakePhone(t, tb, testPhoneID, "Test phone")
	ph.connect()
	addr := netip.MustParseAddrPort("127.0.0.1:9")
	feed := func(game bool, d []byte) {
		tb.mu.Lock()
		defer tb.mu.Unlock()
		if game {
			tb.onGamePacket(d, addr, time.Now())
		} else {
			tb.onPhonePacket(d, addr, time.Now())
		}
	}
	types := []byte{tPairStart, tPairReply, tPairConfirm, tSessionInit, tSessionAccept, tSealed, tReject, tAttach, tGameRumble, tPad, 0x00, 0x01, 0xff}
	for _, version := range []byte{0, 1, 2, 3} {
		for _, pt := range types {
			for size := 0; size <= 260; size += 3 {
				for _, fill := range []byte{0x00, 0xff, 0x5a} {
					d := bytes.Repeat([]byte{fill}, size)
					if fill == 0x5a {
						rand.Read(d)
					}
					if size >= 8 {
						copy(d, magic[:])
						d[4], d[5] = version, pt
					}
					feed(false, d)
					feed(true, d)
				}
			}
		}
	}
	for it := 0; it < 256; it++ { // every inner type, sealed with the real keys
		for size := 1; size <= 24; size += 5 {
			if it == iBye {
				continue
			}
			inner := bytes.Repeat([]byte{0xff}, size)
			inner[0] = byte(it)
			ph.sealed(inner)
		}
	}
	time.Sleep(300 * time.Millisecond)
	ph.hello()
	mustf(t, ph.recvInner(iStatus, 2*time.Second, nil) != nil, "the bridge died or dropped the phone")
}

func TestADamagedConfigIsKept(t *testing.T) {
	path := t.TempDir() + "/config.json"
	must(t, os.WriteFile(path, []byte("{not json"), 0o600))
	c := loadConfig(path)
	mustf(t, c.MacID() != [16]byte{}, "no Mac id after a damaged file")
	bad, err := os.ReadFile(path + ".bad")
	mustf(t, err == nil && string(bad) == "{not json", "the damaged file was not kept: %v", err)
	mustf(t, peekPhoneCount(path) == 0, "a fresh config was not written")
}

func TestClientIDZeroCannotPair(t *testing.T) {
	tb := startTestBridge(t, false)
	ph := newFakePhone(t, tb, 0, "Zero")
	mustf(t, !ph.pair(testPIN), "client id 0 paired (it means every phone to Forget)")
}
