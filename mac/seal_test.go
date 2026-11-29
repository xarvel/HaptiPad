package main

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"testing"
)

func TestReplayWindow(t *testing.T) {
	var w replayWindow
	take := func(c uint64) bool {
		if !w.fresh(c) {
			return false
		}
		w.take(c)
		return true
	}
	mustf(t, take(0) && !take(0), "0 twice")
	mustf(t, take(5) && take(3) && !take(3) && take(4) && take(1), "out of order inside the window")
	mustf(t, take(100) && !take(36) && take(37) && !take(37), "the window edge")
	mustf(t, take(1000) && !take(100) && take(999), "a big jump")
	mustf(t, !w.fresh(^uint64(0)), "the last counter must never be taken")
}

func TestSealOpen(t *testing.T) {
	var k1, k2 [32]byte
	rand.Read(k1[:])
	rand.Read(k2[:])
	phone := newChannel(77, k1, k2)
	mac := newChannel(77, k2, k1)
	p1 := phone.seal(innerHello(5, "Pixel"))
	p2 := phone.seal(innerState(1, Pad{Buttons: 1}))
	in, _, ok := mac.open(p2)
	mustf(t, ok && in[0] == iState, "state did not open")
	in, _, ok = mac.open(p1)
	mustf(t, ok && in[0] == iHello, "an older packet inside the window must open")
	_, _, ok = mac.open(p1)
	mustf(t, !ok, "a replay opened")

	reflected := mac.seal(innerStatus(statusMsg{Name: "Mac"}))
	_, _, ok = mac.open(reflected)
	mustf(t, !ok, "the Mac opened its own packet (reflection)")
	in, _, ok = phone.open(reflected)
	mustf(t, ok && in[0] == iStatus, "the phone could not open the Mac's packet")

	for i := range p2 {
		bad := bytes.Clone(phone.seal(innerBye()))
		bad[i%len(bad)] ^= 0x40
		_, _, ok = mac.open(bad)
		mustf(t, !ok, "a packet with byte %d changed opened", i%len(bad))
	}
	other := newChannel(78, k1, k2)
	_, _, ok = mac.open(other.seal(innerBye()))
	mustf(t, !ok, "a packet of another session opened")
}

func TestSessionKeysAgree(t *testing.T) {
	var k [32]byte
	rand.Read(k[:])
	eP, _ := ecdh.X25519().GenerateKey(rand.Reader)
	eM, _ := ecdh.X25519().GenerateKey(rand.Reader)
	macID := [16]byte{4, 2}
	ssP, err := x25519Shared(eP, eM.PublicKey().Bytes())
	mustf(t, err == nil, "phone ECDH: %v", err)
	ssM, err := x25519Shared(eM, eP.PublicKey().Bytes())
	mustf(t, err == nil, "Mac ECDH: %v", err)
	a, err := deriveSession(k, ssP, testPhoneID, macID, eP.PublicKey().Bytes(), eM.PublicKey().Bytes(), 9)
	mustf(t, err == nil, "%v", err)
	b, _ := deriveSession(k, ssM, testPhoneID, macID, eP.PublicKey().Bytes(), eM.PublicKey().Bytes(), 9)
	mustf(t, a == b && a.PM != a.MP, "the two sides disagree")
	var k2 [32]byte
	c, _ := deriveSession(k2, ssP, testPhoneID, macID, eP.PublicKey().Bytes(), eM.PublicKey().Bytes(), 9)
	mustf(t, c.Tag != a.Tag && c.PM != a.PM, "another pairing key gave the same keys")
	_, err = x25519Shared(eP, make([]byte, 32))
	mustf(t, err != nil, "the zero point was accepted")
	_, err = deriveSession(k, make([]byte, 32), testPhoneID, macID, nil, nil, 1)
	mustf(t, err != nil, "an all-zero secret was accepted")
}
