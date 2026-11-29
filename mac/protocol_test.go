package main

import (
	"bytes"
	"crypto/ecdh"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// ../protocol-vectors.json: the exact bytes both implementations make, shared with the phone
// app's tests. HAPTIPAD_UPDATE_VECTORS=1 go test -run TestGoldenVectors writes it anew.

type padJSON struct {
	Buttons uint16 `json:"buttons"`
	LT      uint8  `json:"lt"`
	RT      uint8  `json:"rt"`
	LX      int16  `json:"lx"`
	LY      int16  `json:"ly"`
	RX      int16  `json:"rx"`
	RY      int16  `json:"ry"`
}

func (p padJSON) pad() Pad { return Pad{p.Buttons, p.LT, p.RT, p.LX, p.LY, p.RX, p.RY} }

type vec map[string]any

func hx(b []byte) string { return hex.EncodeToString(b) }

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// seeded fills b from SHA-512 of a label: repeatable "random" bytes for the vectors.
func seeded(label string) func([]byte) {
	return func(b []byte) {
		h := sha512.Sum512([]byte(label))
		copy(b, h[:])
	}
}

func seededBytes(label string, n int) []byte {
	b := make([]byte, n)
	seeded(label)(b)
	return b
}

const vecClient = uint64(0x8877665544332211) // on the wire: 11 22 33 44 55 66 77 88

func vecClientHex() string { return strconv.FormatUint(vecClient, 16) }

// vectors computes every vector from its inputs.
func vectors(t *testing.T) map[string]vec {
	t.Helper()
	macID := [16]byte(unhex(t, "0f0e0d0c0b0a09080706050403020100"))
	out := map[string]vec{}

	// SPAKE2 with fixed scalars
	xb, yb := seededBytes("vector x", 64), seededBytes("vector y", 64)
	ph := newPhonePairing("123456", vecClient, seeded("vector x"))
	pB, macSide, err := macPairing("123456", vecClient, macID, ph.PA, seeded("vector y"))
	if err != nil {
		t.Fatal(err)
	}
	phSide, ok := ph.finish(macID, pB, macSide.CB[:])
	if !ok || phSide != macSide {
		t.Fatal("the vector pairing does not agree")
	}
	out["spake2"] = vec{"pin": "123456", "client_id": vecClientHex(), "mac_id": hx(macID[:]),
		"x_random": hx(xb), "y_random": hx(yb), "w": hx(pinScalar("123456").Bytes()),
		"pa": hx(ph.PA), "pb": hx(pB), "k": hx(macSide.K[:]), "ca": hx(macSide.CA[:]), "cb": hx(macSide.CB[:])}

	// a session with fixed X25519 keys
	eP, _ := ecdh.X25519().NewPrivateKey(seededBytes("vector eP", 32))
	eM, _ := ecdh.X25519().NewPrivateKey(seededBytes("vector eM", 32))
	ss, _ := x25519Shared(eP, eM.PublicKey().Bytes())
	const sid = 0x0badf00d
	keys, err := deriveSession(macSide.K, ss, vecClient, macID, eP.PublicKey().Bytes(), eM.PublicKey().Bytes(), sid)
	if err != nil {
		t.Fatal(err)
	}
	out["session"] = vec{"k": hx(macSide.K[:]), "client_id": vecClientHex(), "mac_id": hx(macID[:]),
		"ep_secret": hx(eP.Bytes()), "em_secret": hx(eM.Bytes()), "ep": hx(eP.PublicKey().Bytes()), "em": hx(eM.PublicKey().Bytes()),
		"sid": sid, "kpm": hx(keys.PM[:]), "kmp": hx(keys.MP[:]), "tag": hx(keys.Tag[:])}

	// sealed packets: the phone's 3rd (counter 2) and the Mac's 1st (counter 0)
	phone := newChannel(sid, keys.PM, keys.MP)
	mac := newChannel(sid, keys.MP, keys.PM)
	hello := innerHello(77, "Алиса")
	phone.seal(hello)
	phone.seal(hello)
	out["sealed_phone"] = vec{"key": hx(keys.PM[:]), "sid": sid, "counter": 2, "inner": hx(hello), "hex": hx(phone.seal(hello))}
	status := innerStatus(statusMsg{Flags: statusKeyboard, Slot: 1, Games: 2, EchoMs: 77, Name: "Mac"})
	out["sealed_mac"] = vec{"key": hx(keys.MP[:]), "sid": sid, "counter": 0, "inner": hx(status), "hex": hx(mac.seal(status))}

	// plain packets
	out["pair_start"] = vec{"client_id": vecClientHex(), "pa": hx(ph.PA), "name": "Алиса", "hex": hx(packPairStart(vecClient, ph.PA, "Алиса"))}
	long := strings.Repeat("я", 50)
	out["pair_start_long_name"] = vec{"client_id": vecClientHex(), "pa": hx(ph.PA), "name": long, "hex": hx(packPairStart(vecClient, ph.PA, long))}
	out["pair_reply"] = vec{"client_id": vecClientHex(), "ref": strconv.FormatUint(ref(ph.PA), 16), "mac_id": hx(macID[:]), "pb": hx(pB), "cb": hx(macSide.CB[:]),
		"hex": hx(packPairReply(pairReplyMsg{vecClient, ref(ph.PA), macID, pB, macSide.CB[:]}))}
	out["pair_confirm"] = vec{"client_id": vecClientHex(), "ca": hx(macSide.CA[:]), "ep": hx(eP.PublicKey().Bytes()),
		"hex": hx(packPairConfirm(vecClient, macSide.CA[:], eP.PublicKey().Bytes()))}
	out["session_init"] = vec{"client_id": vecClientHex(), "ep": hx(eP.PublicKey().Bytes()), "hex": hx(packSessionInit(vecClient, eP.PublicKey().Bytes()))}
	epRef := ref(eP.PublicKey().Bytes())
	out["session_accept"] = vec{"client_id": vecClientHex(), "ref": strconv.FormatUint(epRef, 16), "mac_id": hx(macID[:]), "em": hx(eM.PublicKey().Bytes()), "sid": sid, "tag": hx(keys.Tag[:]),
		"hex": hx(packSessionAccept(sessionAcceptMsg{vecClient, epRef, macID, eM.PublicKey().Bytes(), sid, keys.Tag[:]}))}
	for name, m := range map[string]rejectMsg{
		"reject_not_paired": {vecClient, epRef, rejectNotPaired, 0},
		"reject_closed":     {vecClient, ref(ph.PA), rejectClosed, 0},
		"reject_too_many":   {vecClient, ref(ph.PA), rejectTooMany, 0},
		"reject_no_session": {0, 0, rejectNoSession, sid},
	} {
		out[name] = vec{"client_id": strconv.FormatUint(m.ClientID, 16), "ref": strconv.FormatUint(m.Ref, 16), "reason": m.Reason, "sid": m.SID, "hex": hx(packReject(m))}
	}

	// inner messages
	pad := padJSON{Buttons: 0x1401, LT: 10, RT: 250, LX: -32768, LY: 32767, RX: -1, RY: 1}
	out["in_hello"] = vec{"echo_ms": 77, "name": "Алиса", "hex": hx(hello)}
	out["in_hello_letters"] = vec{"echo_ms": 77, "name": "Алиса", "buttons": buttonsLetters, "hex": hx(innerHelloButtons(77, "Алиса", buttonsLetters))}
	out["in_state"] = vec{"seq": 99, "pad": pad, "hex": hx(innerState(99, pad.pad()))}
	out["in_bye"] = vec{"hex": hx(innerBye())}
	const ks = 0xa1b2c3d4
	for name, k := range map[string]keysMsg{
		"in_keys_text":      {ks, 1, 0, 0, "Привет, мир"},
		"in_keys_enter":     {ks, 2, KeyEnter, 0, ""},
		"in_keys_shortcut":  {ks, 3, 0, ModCommand, "q"},
		"in_keys_shift_tab": {ks, 4, KeyTab, ModShift, ""},
		"in_keys_long_text": {ks, 5, 0, 0, strings.Repeat("я", 120)},
	} {
		sent, _ := parseInnerKeys(innerKeys(k))
		out[name] = vec{"stream": k.Session, "seq": k.Seq, "key": k.Key, "mods": k.Mods, "text": k.Text, "text_sent": sent.Text, "hex": hx(innerKeys(k))}
	}
	out["in_status"] = vec{"flags": 0, "slot": 2, "games": 1, "echo_ms": uint32(0xdeadbeef), "name": "Алиса’s MacBook",
		"hex": hx(innerStatus(statusMsg{0, 2, 1, 0xdeadbeef, "Алиса’s MacBook"}))}
	out["in_status_keyboard"] = vec{"flags": 1, "slot": 0, "games": 1, "echo_ms": 7, "name": "Mac",
		"hex": hx(innerStatus(statusMsg{statusKeyboard, 0, 1, 7, "Mac"}))}
	out["in_status_shapes"] = vec{"flags": statusShapes | statusCanShapes, "slot": 1, "games": 1, "echo_ms": 9, "name": "Mac",
		"hex": hx(innerStatus(statusMsg{statusShapes | statusCanShapes, 1, 1, 9, "Mac"}))}
	out["in_full"] = vec{"hex": hx(innerFull())}
	out["in_rumble"] = vec{"slot": 3, "left": 65535, "right": 1, "hex": hx(innerRumble(3, 65535, 1))}
	out["in_keys_ack"] = vec{"stream": ks, "seq": 3, "hex": hx(innerKeysAck(ks, 3))}

	// the game side, version 1 as before
	out["pad_empty"] = vec{"slot": 0, "connected": false, "pad": padJSON{}, "seq": 1, "hex": hx(packPad(0, false, Pad{}, 1))}
	out["pad_full"] = vec{"slot": 3, "connected": true, "pad": pad, "seq": uint32(0xffffffff), "hex": hx(packPad(3, true, pad.pad(), 0xffffffff))}
	out["attach"] = vec{"pid": 42, "name": "Hades.exe", "hex": hx(packAttach(42, "Hades.exe"))}
	out["game_rumble"] = vec{"slot": 0, "left": 40000, "right": 2000, "hex": hx(packRumble(tGameRumble, 0, 40000, 2000))}
	return out
}

func TestGoldenVectors(t *testing.T) {
	got := vectors(t)
	if os.Getenv("HAPTIPAD_UPDATE_VECTORS") == "1" {
		names := make([]string, 0, len(got))
		for n := range got {
			names = append(names, n)
		}
		sort.Strings(names)
		var sb strings.Builder
		sb.WriteString("{\n")
		for i, n := range names {
			b, _ := json.Marshal(got[n])
			sb.WriteString("  " + strconv.Quote(n) + ": " + string(b))
			if i < len(names)-1 {
				sb.WriteString(",")
			}
			sb.WriteString("\n")
		}
		sb.WriteString("}\n")
		must(t, os.WriteFile("../protocol-vectors.json", []byte(sb.String()), 0o644))
	}
	data, err := os.ReadFile("../protocol-vectors.json")
	must(t, err)
	var want map[string]map[string]any
	must(t, json.Unmarshal(data, &want))
	mustf(t, len(want) == len(got), "%d vectors in the file, %d computed", len(want), len(got))
	for name, v := range got {
		w, ok := want[name]
		mustf(t, ok, "%s is not in the file", name)
		gb, _ := json.Marshal(v)
		var g map[string]any
		_ = json.Unmarshal(gb, &g)
		for k, x := range g {
			wb, _ := json.Marshal(w[k])
			xb, _ := json.Marshal(x)
			mustf(t, bytes.Equal(wb, xb), "%s.%s: file %s, computed %s", name, k, wb, xb)
		}
	}
	// the game side did not change: these are the bytes the DLLs were built against
	for name, h := range map[string]string{
		"pad_full":    "4350414401200000030101140afa0080ff7fffff0100ffffffff",
		"attach":      "43504144011000002a0000000948616465732e657865",
		"game_rumble": "43504144011100000000409cd007",
	} {
		mustf(t, want[name]["hex"] == h, "%s changed: %v", name, want[name]["hex"])
	}
}

func TestPacketSizes(t *testing.T) {
	pA := make([]byte, 32)
	for _, c := range []struct {
		name      string
		got, want int
	}{
		{"PAIR_START", len(packPairStart(1, pA, "")), 112},
		{"PAIR_START with a long name", len(packPairStart(1, pA, strings.Repeat("x", 200))), 112},
		{"PAIR_REPLY", len(packPairReply(pairReplyMsg{PB: pA, CB: pA})), 104},
		{"PAIR_CONFIRM", len(packPairConfirm(1, pA, pA)), 96},
		{"SESSION_INIT", len(packSessionInit(1, pA)), 96},
		{"SESSION_ACCEPT", len(packSessionAccept(sessionAcceptMsg{EM: pA, Tag: pA[:16]})), 92},
		{"REJECT", len(packReject(rejectMsg{})), 29},
		{"KEYS", len(innerKeys(keysMsg{Text: "a"})), 212},
		{"KEYS with long text", len(innerKeys(keysMsg{Text: strings.Repeat("я", 150)})), 212},
		{"PAD", len(packPad(0, true, Pad{}, 0)), 26},
	} {
		mustf(t, c.got == c.want, "%s: %d bytes, want %d", c.name, c.got, c.want)
	}
	// no answer is bigger than its request: the bridge does not amplify spoofed packets
	mustf(t, pairReplySize <= pairStartSize && sessionAcceptSize <= sessionInitSize && sessionAcceptSize <= pairConfirmSize && rejectSize <= sessionInitSize, "an answer outgrows its request")
}

func TestParseRoundTrips(t *testing.T) {
	pA := bytes.Repeat([]byte{7}, 32)
	ps, ok := parsePairStart(packPairStart(9, pA, "Алиса"))
	mustf(t, ok && ps.ClientID == 9 && bytes.Equal(ps.PA, pA) && ps.Name == "Алиса", "PAIR_START %+v", ps)
	ps, _ = parsePairStart(packPairStart(9, pA, strings.Repeat("я", 50)))
	mustf(t, ps.Name == strings.Repeat("я", 30), "a long name is cut on a character: %q", ps.Name)
	_, ok = parsePairStart(packPairStart(9, pA, "x")[:100])
	mustf(t, !ok, "a short PAIR_START must not parse")
	st, ok := parseInnerStatus(innerStatus(statusMsg{1, 2, 300, 55, "Mac"}))
	mustf(t, ok && st == statusMsg{1, 2, 255, 55, "Mac"}, "STATUS %+v", st)
	k, ok := parseInnerKeys(innerKeys(keysMsg{1, 2, KeyTab, ModShift, "Привет"}))
	mustf(t, ok && k == keysMsg{1, 2, KeyTab, ModShift, "Привет"}, "KEYS %+v", k)
	k, _ = parseInnerKeys(innerKeys(keysMsg{Text: strings.Repeat("a", 199) + "😀"}))
	mustf(t, k.Text == strings.Repeat("a", 199), "text is cut on a character: %d bytes", len(k.Text))
	seq, pad, ok := parseInnerState(innerState(99, Pad{Buttons: 3, LY: -5}))
	mustf(t, ok && seq == 99 && pad == Pad{Buttons: 3, LY: -5}, "STATE %d %+v", seq, pad)
	_, _, ok = parseInnerState(innerState(1, Pad{})[:10])
	mustf(t, !ok, "a short STATE must not parse")
	r, ok := parseReject(packReject(rejectMsg{5, 6, rejectClosed, 7}))
	mustf(t, ok && r == rejectMsg{5, 6, rejectClosed, 7}, "REJECT %+v", r)
	_, ok = packetType(packPad(0, false, Pad{}, 0))
	mustf(t, !ok, "a game packet is not a phone packet")
	_, ok = gamePacketType(packSessionInit(1, pA))
	mustf(t, !ok, "a phone packet is not a game packet")
}

func TestSeqIsNewer(t *testing.T) {
	for _, c := range []struct {
		seq  uint32
		last int64
		want bool
	}{
		{0, -1, true}, {5, 4, true}, {4, 4, false}, {3, 4, false},
		{0, 0xffffffff, true},  // wrap
		{10, 100000, true},     // far back: the phone restarted
		{99990, 100000, false}, // a little back: late
	} {
		mustf(t, seqIsNewer(c.seq, c.last) == c.want, "seqIsNewer(%d, %d) != %v", c.seq, c.last, c.want)
	}
}
