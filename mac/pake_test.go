package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"filippo.io/edwards25519"
)

// RFC 9382's M and N must be what its seeds give: SHA-256 iterated until the hash decodes to a
// point of the prime-order subgroup. Nobody knows their discrete logs, which SPAKE2 needs.
func TestSpakeMNFromSeeds(t *testing.T) {
	order := mustScalarLE(t, "ecd3f55c1a631258d69cf7a2def9de1400000000000000000000000000000010") // L - 1
	for name, want := range map[string]*edwards25519.Point{"M": spakeM, "N": spakeN} {
		h := []byte("edwards25519 point generation seed (" + name + ")")
		var got *edwards25519.Point
		for i := 1; i < 1000 && got == nil; i++ {
			s := sha256.Sum256(h)
			h = s[:]
			p, err := new(edwards25519.Point).SetBytes(h)
			if err != nil {
				continue
			}
			lp := new(edwards25519.Point).ScalarMult(order, p) // [L-1]P + P = [L]P
			if lp.Add(lp, p).Equal(edwards25519.NewIdentityPoint()) == 1 {
				got = p
			}
		}
		mustf(t, got != nil && got.Equal(want) == 1, "%s does not come from its seed", name)
	}
}

func mustScalarLE(t *testing.T, h string) *edwards25519.Scalar {
	t.Helper()
	b, _ := hex.DecodeString(h)
	s, err := edwards25519.NewScalar().SetCanonicalBytes(b)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSpakeSamePINSameKey(t *testing.T) {
	macID := [16]byte{1, 2, 3}
	ph := newPhonePairing("123456", testPhoneID, nil)
	pB, mac, err := macPairing("123456", testPhoneID, macID, ph.PA, nil)
	mustf(t, err == nil, "mac: %v", err)
	got, ok := ph.finish(macID, pB, mac.CB[:])
	mustf(t, ok, "the phone refused the right cB")
	mustf(t, got == mac, "the two sides disagree")
	mustf(t, got.K != [32]byte{} && got.CA != got.CB, "degenerate keys")
}

func TestSpakeWrongPIN(t *testing.T) {
	macID := [16]byte{9}
	ph := newPhonePairing("123456", testPhoneID, nil)
	pB, mac, err := macPairing("123457", testPhoneID, macID, ph.PA, nil)
	mustf(t, err == nil, "mac: %v", err)
	_, ok := ph.finish(macID, pB, mac.CB[:])
	mustf(t, !ok, "a wrong PIN paired")
}

func TestSpakeBindsIdentities(t *testing.T) {
	macID := [16]byte{7}
	ph := newPhonePairing("000000", testPhoneID, nil)
	pB, mac, _ := macPairing("000000", testPhoneID, macID, ph.PA, nil)
	_, ok := ph.finish([16]byte{8}, pB, mac.CB[:])
	mustf(t, !ok, "another Mac id was accepted")
	pB2, mac2, _ := macPairing("000000", testPhoneID+1, macID, ph.PA, nil)
	_, ok = ph.finish(macID, pB2, mac2.CB[:])
	mustf(t, !ok, "a reply for another client id was accepted")
}

func TestSpakeRejectsBadShares(t *testing.T) {
	identity := edwards25519.NewIdentityPoint().Bytes()
	// a point of order 8 (small subgroup) and a non-canonical encoding of the identity
	small, _ := hex.DecodeString("c7176a703d4dd84fba3c0b760d10670f2a2053fa2c39ccc64ec7fd7792ac037a")
	nonCanon, _ := hex.DecodeString("0100000000000000000000000000000000000000000000000000000000000080")
	garbage := bytes.Repeat([]byte{0xff}, 32)
	for name, b := range map[string][]byte{"identity": identity, "small order": small, "non-canonical": nonCanon, "garbage": garbage, "short": {1, 2, 3}} {
		_, _, err := macPairing("123456", testPhoneID, [16]byte{}, b, nil)
		mustf(t, err != nil, "the Mac took a %s pA", name)
		ph := newPhonePairing("123456", testPhoneID, nil)
		_, ok := ph.finish([16]byte{}, b, make([]byte, 32))
		mustf(t, !ok, "the phone took a %s pB", name)
	}
}

func TestPINScalarDiffers(t *testing.T) {
	seen := map[string]bool{}
	for _, pin := range []string{"", "000000", "123456", "654321", "1234567"} {
		s := hex.EncodeToString(pinScalar(pin).Bytes())
		mustf(t, !seen[s], "two PINs gave the same w")
		seen[s] = true
	}
}
