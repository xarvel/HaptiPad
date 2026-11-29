package main

// Sessions: an X25519 exchange bound to the pairing key, then ChaCha20-Poly1305 on every packet
// with a counter and a replay window (see ../PROTOCOL.md, "Sessions").

import (
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"math"

	"golang.org/x/crypto/chacha20poly1305"
)

const (
	sealedHead = hdrSize + 12 // header, sid u32, counter u64: the associated data
	sealTag    = chacha20poly1305.Overhead
	acceptTag  = 16
)

var errWeakShared = errors.New("X25519 gave the all-zero secret")

// sessionKeys are what both sides derive from the pairing key and one X25519 exchange.
type sessionKeys struct {
	PM, MP [32]byte // phone → Mac, Mac → phone
	Tag    [acceptTag]byte
}

// deriveSession: ss = X25519, prk = HKDF-Extract("HaptiPad v2 session", K || ss),
// keys = HKDF-Expand(prk, clientID || macID || eP || eM || sid, 96).
func deriveSession(k [32]byte, ss []byte, clientID uint64, macID [16]byte, eP, eM []byte, sid uint32) (sessionKeys, error) {
	allZero := byte(0)
	for _, b := range ss {
		allZero |= b
	}
	if len(ss) != 32 || allZero == 0 {
		return sessionKeys{}, errWeakShared
	}
	ikm := append(append(make([]byte, 0, 64), k[:]...), ss...)
	prk, err := hkdf.Extract(sha256.New, ikm, []byte("HaptiPad v2 session"))
	if err != nil {
		return sessionKeys{}, err
	}
	info := le.AppendUint64(nil, clientID)
	info = append(info, macID[:]...)
	info = append(info, eP...)
	info = append(info, eM...)
	info = le.AppendUint32(info, sid)
	keys, err := hkdf.Expand(sha256.New, prk, string(info), 96)
	if err != nil {
		return sessionKeys{}, err
	}
	var s sessionKeys
	copy(s.PM[:], keys[0:32])
	copy(s.MP[:], keys[32:64])
	copy(s.Tag[:], hmacSHA256(keys[64:96], []byte("HaptiPad v2 accept")))
	return s, nil
}

// x25519Shared is X25519(own, peer) with the peer's 32-byte public key.
func x25519Shared(own *ecdh.PrivateKey, peer []byte) ([]byte, error) {
	pub, err := ecdh.X25519().NewPublicKey(peer)
	if err != nil {
		return nil, err
	}
	return own.ECDH(pub) // crypto/ecdh refuses the all-zero result itself
}

// replayWindow takes each counter once: anything above the highest so far, or one of the 64
// below it that has not come yet.
type replayWindow struct {
	top    uint64 // highest counter taken + 1; 0: none yet
	bitmap uint64 // bit i: counter top-1-i was taken
}

func (w *replayWindow) fresh(c uint64) bool {
	if c == math.MaxUint64 {
		return false
	}
	if c >= w.top {
		return true
	}
	d := w.top - 1 - c
	return d < 64 && w.bitmap&(1<<d) == 0
}

func (w *replayWindow) take(c uint64) {
	if c >= w.top {
		if shift := c + 1 - w.top; shift >= 64 {
			w.bitmap = 0
		} else {
			w.bitmap <<= shift
		}
		w.bitmap |= 1
		w.top = c + 1
		return
	}
	w.bitmap |= 1 << (w.top - 1 - c)
}

// channel is one direction-pair of a session: seal what we send, open what we get.
type channel struct {
	sid    uint32
	send   cipher.AEAD
	recv   cipher.AEAD
	next   uint64 // our next counter
	window replayWindow
}

func newChannel(sid uint32, sendKey, recvKey [32]byte) *channel {
	s, err := chacha20poly1305.New(sendKey[:])
	if err != nil {
		panic(err) // 32-byte key: cannot fail
	}
	r, err := chacha20poly1305.New(recvKey[:])
	if err != nil {
		panic(err)
	}
	return &channel{sid: sid, send: s, recv: r}
}

func sealNonce(counter uint64) []byte {
	n := make([]byte, chacha20poly1305.NonceSize)
	le.PutUint64(n[4:], counter)
	return n
}

// seal wraps one inner message into a SEALED packet.
func (c *channel) seal(inner []byte) []byte {
	b := header(tSealed, sealedHead+len(inner)+sealTag)
	b = le.AppendUint32(b, c.sid)
	b = le.AppendUint64(b, c.next)
	out := c.send.Seal(b, sealNonce(c.next), inner, b[:sealedHead])
	c.next++
	return out
}

// sealedSID reads the session id of a SEALED packet without opening it.
func sealedSID(d []byte) (uint32, bool) {
	if len(d) < sealedHead+1+sealTag {
		return 0, false
	}
	return le.Uint32(d[hdrSize:]), true
}

// open checks and unwraps a SEALED packet; replays, forgeries and other sessions' packets fail.
// newest: the packet raised the highest counter (only such a packet may move the peer's address).
func (c *channel) open(d []byte) (inner []byte, newest, ok bool) {
	sid, ok := sealedSID(d)
	if !ok || sid != c.sid {
		return nil, false, false
	}
	ctr := le.Uint64(d[hdrSize+4:])
	if !c.window.fresh(ctr) {
		return nil, false, false
	}
	inner, err := c.recv.Open(nil, sealNonce(ctr), d[sealedHead:], d[:sealedHead])
	if err != nil || len(inner) == 0 {
		return nil, false, false
	}
	newest = ctr >= c.window.top
	c.window.take(ctr)
	return inner, newest, true
}

// acceptTagOK compares SESSION_ACCEPT tags in constant time.
func acceptTagOK(want [acceptTag]byte, got []byte) bool { return hmac.Equal(want[:], got) }
