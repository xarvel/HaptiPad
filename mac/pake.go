package main

// Pairing: SPAKE2 (RFC 9382) over edwards25519, the PIN as the password (see ../PROTOCOL.md).
// The phone is A, the Mac is B. Nothing here touches the network.

import (
	"bytes"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"encoding/hex"
	"errors"

	"filippo.io/edwards25519"
)

// M and N from RFC 9382 for edwards25519: SHA-256 iterated over "edwards25519 point generation
// seed (M)" and "(N)" until the hash is a point in the prime-order subgroup (pake_test.go
// recomputes them).
var (
	spakeM = mustPoint("d048032c6ea0b6d697ddc2e86bda85a33adac920f1bf18e1b0c6d166a5cecdaf")
	spakeN = mustPoint("d3bfb518f44f3430f29d0c92af503865a1ed3281dc69b35dd868ba85f886c4ab")
)

var errBadShare = errors.New("not a valid SPAKE2 share")

func mustPoint(h string) *edwards25519.Point {
	b, err := hex.DecodeString(h)
	if err != nil {
		panic(err)
	}
	p, err := new(edwards25519.Point).SetBytes(b)
	if err != nil {
		panic(err)
	}
	return p
}

// pinScalar is w, the PIN as a scalar, from its six ASCII digits (a --no-pin bridge uses 000000).
func pinScalar(pin string) *edwards25519.Scalar {
	h := sha512.New()
	h.Write([]byte("HaptiPad v2 SPAKE2 w"))
	h.Write([]byte{0})
	h.Write([]byte(pin))
	w, err := edwards25519.NewScalar().SetUniformBytes(h.Sum(nil))
	if err != nil {
		panic(err) // 64 bytes in, cannot fail
	}
	return w
}

func phoneIdentity(clientID uint64) []byte {
	return binary.LittleEndian.AppendUint64([]byte("HaptiPad phone"), clientID)
}

func macIdentity(macID [16]byte) []byte { return append([]byte("HaptiPad Mac"), macID[:]...) }

// randomScalar is a uniformly random scalar; rnd nil means crypto/rand.
func randomScalar(rnd func([]byte)) *edwards25519.Scalar {
	var b [64]byte
	if rnd != nil {
		rnd(b[:])
	} else {
		rand.Read(b[:])
	}
	s, err := edwards25519.NewScalar().SetUniformBytes(b[:])
	if err != nil {
		panic(err)
	}
	return s
}

// decodeShare reads the other side's pA or pB: the canonical encoding of a point that is not of
// small order.
func decodeShare(b []byte) (*edwards25519.Point, error) {
	if len(b) != 32 {
		return nil, errBadShare
	}
	p, err := new(edwards25519.Point).SetBytes(b)
	if err != nil || !bytes.Equal(p.Bytes(), b) {
		return nil, errBadShare
	}
	if new(edwards25519.Point).MultByCofactor(p).Equal(edwards25519.NewIdentityPoint()) == 1 {
		return nil, errBadShare
	}
	return p, nil
}

// spakeShare is x·P + w·blind: pA (blind M) or pB (blind N).
func spakeShare(x, w *edwards25519.Scalar, blind *edwards25519.Point) []byte {
	p := new(edwards25519.Point).ScalarBaseMult(x)
	return p.Add(p, new(edwards25519.Point).ScalarMult(w, blind)).Bytes()
}

// pairResult is what one SPAKE2 run gives both sides when the PINs match.
type pairResult struct {
	K  [32]byte // the pairing key
	CA [32]byte // phone's confirmation, PAIR_CONFIRM
	CB [32]byte // Mac's confirmation, PAIR_REPLY
}

// spakeFinish computes Z = h·x·(peer − w·peerBlind) and the keys from the transcript.
func spakeFinish(x, w *edwards25519.Scalar, peerShare []byte, peerBlind *edwards25519.Point, idA, idB, pA, pB []byte) (pairResult, error) {
	peer, err := decodeShare(peerShare)
	if err != nil {
		return pairResult{}, err
	}
	t := new(edwards25519.Point).ScalarMult(w, peerBlind)
	t.Subtract(peer, t)
	z := new(edwards25519.Point).ScalarMult(x, t)
	z.MultByCofactor(z)
	if z.Equal(edwards25519.NewIdentityPoint()) == 1 {
		return pairResult{}, errBadShare
	}
	tt := spakeTranscript(idA, idB, pA, pB, z.Bytes(), w.Bytes())
	sum := sha256.Sum256(tt)
	ke, ka := sum[:16], sum[16:]
	kc, err := hkdf.Key(sha256.New, ka, nil, "ConfirmationKeysHaptiPad v2", 32)
	if err != nil {
		return pairResult{}, err
	}
	k, err := hkdf.Key(sha256.New, ke, nil, "HaptiPad v2 pairing key", 32)
	if err != nil {
		return pairResult{}, err
	}
	var r pairResult
	copy(r.K[:], k)
	copy(r.CA[:], hmacSHA256(kc[:16], tt))
	copy(r.CB[:], hmacSHA256(kc[16:], tt))
	return r, nil
}

// spakeTranscript is TT: every piece with its length as 8 bytes, little-endian.
func spakeTranscript(parts ...[]byte) []byte {
	var tt []byte
	for _, p := range parts {
		tt = binary.LittleEndian.AppendUint64(tt, uint64(len(p)))
		tt = append(tt, p...)
	}
	return tt
}

func hmacSHA256(key []byte, parts ...[]byte) []byte {
	m := hmac.New(sha256.New, key)
	for _, p := range parts {
		m.Write(p)
	}
	return m.Sum(nil)
}

// ---- the two roles, as the bridge and the tests use them ----

// macPairing is the Mac's half of one attempt: it answers pA with pB and cB at once.
func macPairing(pin string, clientID uint64, macID [16]byte, pA []byte, rnd func([]byte)) (pB []byte, r pairResult, err error) {
	if _, err := decodeShare(pA); err != nil {
		return nil, pairResult{}, err
	}
	w := pinScalar(pin)
	y := randomScalar(rnd)
	pB = spakeShare(y, w, spakeN)
	r, err = spakeFinish(y, w, pA, spakeM, phoneIdentity(clientID), macIdentity(macID), pA, pB)
	return pB, r, err
}

// phonePairing is the phone's half (Go tests; the app has its own in TypeScript).
type phonePairing struct {
	x, w     *edwards25519.Scalar
	clientID uint64
	PA       []byte
}

func newPhonePairing(pin string, clientID uint64, rnd func([]byte)) *phonePairing {
	p := &phonePairing{x: randomScalar(rnd), w: pinScalar(pin), clientID: clientID}
	p.PA = spakeShare(p.x, p.w, spakeM)
	return p
}

// finish checks the Mac's reply; an error or a cB that does not match means a wrong PIN.
func (p *phonePairing) finish(macID [16]byte, pB []byte, cB []byte) (pairResult, bool) {
	r, err := spakeFinish(p.x, p.w, pB, spakeN, phoneIdentity(p.clientID), macIdentity(macID), p.PA, pB)
	if err != nil || !hmac.Equal(r.CB[:], cB) {
		return pairResult{}, false
	}
	return r, true
}
