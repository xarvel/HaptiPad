package main

// Wire protocol, see ../PROTOCOL.md: one UDP datagram per packet, integers little-endian,
// strings UTF-8 with a one-byte length prefix. The phone side is version 2 (paired, sealed), the
// game side on 127.0.0.1 stays version 1. ../protocol-vectors.json pins the exact bytes.

import (
	"encoding/binary"
	"strings"
	"unicode/utf8"
)

const (
	phoneVersion = 2
	gameVersion  = 1
	hdrSize      = 8

	// phone side, plain
	tPairStart     = 0x30
	tPairReply     = 0x31
	tPairConfirm   = 0x32
	tSessionInit   = 0x34
	tSessionAccept = 0x35
	tSealed        = 0x40
	tReject        = 0x82

	// phone side, inside SEALED
	iHello   = 0x01
	iState   = 0x02
	iBye     = 0x03
	iKeys    = 0x04
	iStatus  = 0x81
	iFull    = 0x82
	iRumble  = 0x83
	iKeysAck = 0x84

	// game side
	tAttach     = 0x10
	tGameRumble = 0x11
	tPad        = 0x20

	// REJECT reasons
	rejectNotPaired = 1
	rejectClosed    = 3
	rejectTooMany   = 5
	rejectNoSession = 6

	maxSlots = 4

	defaultPhonePort = 47800
	defaultGamePort  = 47801
	serviceType      = "_haptipad._udp"

	// requests are padded to at least the size of their answers: no amplification
	pairStartSize     = 112
	pairReplySize     = 104
	pairConfirmSize   = 96
	sessionInitSize   = 96
	sessionAcceptSize = 92
	rejectSize        = 29
	keysInnerSize     = 212 // KEYS padded: the size does not tell what was typed

	attachSize = hdrSize + 5 // + name
	padSize    = hdrSize + 18
	rumbleSize = hdrSize + 6

	maxKeyText = 200
	maxName    = 60

	// STATUS flags
	statusKeyboard  = 0x0001 // the Mac types what the phone sends
	statusShapes    = 0x0002 // games see this player's controller with shapes (✕○□△) on its buttons
	statusCanShapes = 0x0004 // the Mac can show games a controller with shapes when the phone asks
)

// The buttons a phone asks for, in the byte after its name in HELLO; a HELLO without that byte
// is the same as auto.
const (
	buttonsAuto    byte = 0 // what the games see
	buttonsShapes  byte = 1 // ✕○□△: a PlayStation-style controller where the Mac can show one
	buttonsLetters byte = 2 // A B X Y: an Xbox-style controller
)

// Keys of the keyboard mode (KEYS). Letters, digits and everything else arrive as text.
const (
	KeyEnter     = 1
	KeyEscape    = 2
	KeyBackspace = 3
	KeyTab       = 4
	KeySpace     = 5
	KeyDelete    = 6
	KeyLeft      = 7
	KeyRight     = 8
	KeyUp        = 9
	KeyDown      = 10
	KeyHome      = 11
	KeyEnd       = 12
	KeyPageUp    = 13
	KeyPageDown  = 14
	KeyF1        = 21 // F1..F12 are 21..32
	KeyF12       = 32

	ModShift   = 1
	ModControl = 2
	ModOption  = 4
	ModCommand = 8
)

var (
	magic = [4]byte{'C', 'P', 'A', 'D'}
	le    = binary.LittleEndian
)

// Pad is one controller state in XInput terms (stick Y: + is up).
type Pad struct {
	Buttons        uint16
	LT, RT         uint8
	LX, LY, RX, RY int16
}

func (p Pad) Neutral() bool { return p == Pad{} }

func headerV(version, ptype byte, size int) []byte {
	b := make([]byte, hdrSize, size)
	copy(b, magic[:])
	b[4] = version
	b[5] = ptype
	return b // flags stay 0
}

func header(ptype byte, size int) []byte     { return headerV(phoneVersion, ptype, size) }
func gameHeader(ptype byte, size int) []byte { return headerV(gameVersion, ptype, size) }

func packetTypeV(d []byte, version byte) (byte, bool) {
	if len(d) < hdrSize || [4]byte(d[:4]) != magic || d[4] != version {
		return 0, false
	}
	return d[5], true
}

func packetType(d []byte) (byte, bool)     { return packetTypeV(d, phoneVersion) }
func gamePacketType(d []byte) (byte, bool) { return packetTypeV(d, gameVersion) }

// nameBytes cuts a name to limit bytes without splitting a character.
func nameBytes(name string, limit int) []byte {
	b := []byte(strings.ToValidUTF8(name, "�"))
	if len(b) <= limit {
		return b
	}
	b = b[:limit]
	for len(b) > 0 {
		r, size := utf8.DecodeLastRune(b)
		if r != utf8.RuneError || size > 1 {
			break
		}
		b = b[:len(b)-1]
	}
	return b
}

func readName(d []byte) string { return strings.ToValidUTF8(string(d), "�") }

// cleanName makes a name from the network fit for the log, a terminal and the menu: no control
// or direction-changing characters, at most maxName bytes.
func cleanName(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r < 0x20, r == 0x7f, r >= 0x80 && r <= 0x9f, r == 0x2028, r == 0x2029,
			r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069:
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(string(nameBytes(s, maxName)))
}

// readString reads a length-prefixed string at d[0]; ok false if it runs past the end.
func readString(d []byte) (string, bool) {
	if len(d) < 1 || len(d) < 1+int(d[0]) {
		return "", false
	}
	return readName(d[1 : 1+int(d[0])]), true
}

func appendString(b []byte, s string, limit int) []byte {
	nb := nameBytes(s, limit)
	return append(append(b, byte(len(nb))), nb...)
}

func appendPad(b []byte, p Pad) []byte {
	b = le.AppendUint16(b, p.Buttons)
	b = append(b, p.LT, p.RT)
	for _, v := range [4]int16{p.LX, p.LY, p.RX, p.RY} {
		b = le.AppendUint16(b, uint16(v))
	}
	return b
}

func readPad(d []byte) Pad {
	return Pad{
		Buttons: le.Uint16(d), LT: d[2], RT: d[3],
		LX: int16(le.Uint16(d[4:])), LY: int16(le.Uint16(d[6:])),
		RX: int16(le.Uint16(d[8:])), RY: int16(le.Uint16(d[10:])),
	}
}

// ---- pairing and handshake (plain) ----

// pad grows b with zeros to n bytes.
func pad(b []byte, n int) []byte {
	for len(b) < n {
		b = append(b, 0)
	}
	return b
}

// ref is how an answer names its request: the first 8 bytes of its pA or eP.
func ref(b []byte) uint64 { return le.Uint64(b) }

type pairStartMsg struct {
	ClientID uint64
	PA       []byte
	Name     string
}

func packPairStart(clientID uint64, pA []byte, name string) []byte {
	b := le.AppendUint64(header(tPairStart, pairStartSize), clientID)
	return pad(appendString(append(b, pA...), name, maxName), pairStartSize)
}

func parsePairStart(d []byte) (pairStartMsg, bool) {
	if len(d) < pairStartSize {
		return pairStartMsg{}, false
	}
	name, ok := readString(d[48:])
	return pairStartMsg{le.Uint64(d[8:]), d[16:48], name}, ok
}

type pairReplyMsg struct {
	ClientID uint64
	Ref      uint64
	MacID    [16]byte
	PB, CB   []byte
}

func packPairReply(m pairReplyMsg) []byte {
	b := le.AppendUint64(le.AppendUint64(header(tPairReply, pairReplySize), m.ClientID), m.Ref)
	return append(append(append(b, m.MacID[:]...), m.PB...), m.CB...)
}

func parsePairReply(d []byte) (pairReplyMsg, bool) {
	if len(d) < pairReplySize {
		return pairReplyMsg{}, false
	}
	return pairReplyMsg{le.Uint64(d[8:]), le.Uint64(d[16:]), [16]byte(d[24:40]), d[40:72], d[72:104]}, true
}

func packPairConfirm(clientID uint64, cA, eP []byte) []byte {
	b := le.AppendUint64(header(tPairConfirm, pairConfirmSize), clientID)
	return pad(append(append(b, cA...), eP...), pairConfirmSize)
}

func parsePairConfirm(d []byte) (clientID uint64, cA, eP []byte, ok bool) {
	if len(d) < pairConfirmSize {
		return 0, nil, nil, false
	}
	return le.Uint64(d[8:]), d[16:48], d[48:80], true
}

func packSessionInit(clientID uint64, eP []byte) []byte {
	return pad(append(le.AppendUint64(header(tSessionInit, sessionInitSize), clientID), eP...), sessionInitSize)
}

func parseSessionInit(d []byte) (clientID uint64, eP []byte, ok bool) {
	if len(d) < sessionInitSize {
		return 0, nil, false
	}
	return le.Uint64(d[8:]), d[16:48], true
}

type sessionAcceptMsg struct {
	ClientID uint64
	Ref      uint64
	MacID    [16]byte
	EM       []byte
	SID      uint32
	Tag      []byte
}

func packSessionAccept(m sessionAcceptMsg) []byte {
	b := le.AppendUint64(le.AppendUint64(header(tSessionAccept, sessionAcceptSize), m.ClientID), m.Ref)
	b = append(append(b, m.MacID[:]...), m.EM...)
	return append(le.AppendUint32(b, m.SID), m.Tag...)
}

func parseSessionAccept(d []byte) (sessionAcceptMsg, bool) {
	if len(d) < sessionAcceptSize {
		return sessionAcceptMsg{}, false
	}
	return sessionAcceptMsg{le.Uint64(d[8:]), le.Uint64(d[16:]), [16]byte(d[24:40]), d[40:72], le.Uint32(d[72:]), d[76:92]}, true
}

type rejectMsg struct {
	ClientID uint64
	Ref      uint64
	Reason   byte
	SID      uint32
}

func packReject(m rejectMsg) []byte {
	b := le.AppendUint64(le.AppendUint64(header(tReject, rejectSize), m.ClientID), m.Ref)
	return le.AppendUint32(append(b, m.Reason), m.SID)
}

func parseReject(d []byte) (rejectMsg, bool) {
	if len(d) < rejectSize {
		return rejectMsg{}, false
	}
	return rejectMsg{le.Uint64(d[8:]), le.Uint64(d[16:]), d[24], le.Uint32(d[25:])}, true
}

// ---- inside SEALED ----

func innerHello(echoMs uint32, name string) []byte {
	return appendString(le.AppendUint32([]byte{iHello}, echoMs), name, maxName)
}

// innerHelloButtons is HELLO with the buttons the phone asks for after the name.
func innerHelloButtons(echoMs uint32, name string, buttons byte) []byte {
	return append(innerHello(echoMs, name), buttons)
}

func parseInnerHello(d []byte) (echoMs uint32, name string, buttons byte, ok bool) {
	if len(d) < 6 {
		return 0, "", buttonsAuto, false
	}
	name, ok = readString(d[5:])
	if n := 6 + int(d[5]); ok && len(d) > n && d[n] <= buttonsLetters {
		buttons = d[n]
	}
	return le.Uint32(d[1:]), name, buttons, ok
}

func innerState(seq uint32, p Pad) []byte {
	return appendPad(le.AppendUint32([]byte{iState}, seq), p)
}

func parseInnerState(d []byte) (seq uint32, p Pad, ok bool) {
	if len(d) < 17 {
		return 0, Pad{}, false
	}
	return le.Uint32(d[1:]), readPad(d[5:]), true
}

func innerBye() []byte { return []byte{iBye} }

// keysMsg is one keyboard event: text, a key, or both, with modifiers. Session (the key stream)
// and seq make it reliable: the bridge takes seq = last+1 only and acknowledges what it has.
type keysMsg struct {
	Session uint32
	Seq     uint32
	Key     byte
	Mods    byte
	Text    string
}

func innerKeys(m keysMsg) []byte {
	b := le.AppendUint32(le.AppendUint32(make([]byte, 0, keysInnerSize), m.Session), m.Seq)
	b = append([]byte{iKeys}, b...)
	return pad(appendString(append(b, m.Key, m.Mods), m.Text, maxKeyText), keysInnerSize)
}

func parseInnerKeys(d []byte) (keysMsg, bool) {
	if len(d) < 12 {
		return keysMsg{}, false
	}
	text, ok := readString(d[11:])
	return keysMsg{le.Uint32(d[1:]), le.Uint32(d[5:]), d[9], d[10], text}, ok
}

type statusMsg struct {
	Flags       uint16
	Slot, Games int
	EchoMs      uint32
	Name        string
}

func innerStatus(m statusMsg) []byte {
	b := le.AppendUint16([]byte{iStatus}, m.Flags)
	b = append(b, byte(m.Slot), byte(min(m.Games, 255)))
	return appendString(le.AppendUint32(b, m.EchoMs), m.Name, maxName)
}

func parseInnerStatus(d []byte) (statusMsg, bool) {
	if len(d) < 10 {
		return statusMsg{}, false
	}
	name, ok := readString(d[9:])
	return statusMsg{le.Uint16(d[1:]), int(d[3]), int(d[4]), le.Uint32(d[5:]), name}, ok
}

func innerFull() []byte { return []byte{iFull} }

func innerRumble(slot int, left, right uint16) []byte {
	return le.AppendUint16(le.AppendUint16([]byte{iRumble, byte(slot), 0}, left), right)
}

func parseInnerRumble(d []byte) (slot int, left, right uint16, ok bool) {
	if len(d) < 7 {
		return 0, 0, 0, false
	}
	return int(d[1]), le.Uint16(d[3:]), le.Uint16(d[5:]), true
}

func innerKeysAck(session, seq uint32) []byte {
	return le.AppendUint32(le.AppendUint32([]byte{iKeysAck}, session), seq)
}

func parseInnerKeysAck(d []byte) (session, seq uint32, ok bool) {
	if len(d) < 9 {
		return 0, 0, false
	}
	return le.Uint32(d[1:]), le.Uint32(d[5:]), true
}

// ---- game DLL <-> bridge (version 1) ----

// packRumble builds GAME_RUMBLE (DLL -> bridge, what the tests' fake game sends).
func packRumble(ptype byte, slot int, left, right uint16) []byte {
	b := append(gameHeader(ptype, rumbleSize), byte(slot), 0)
	b = le.AppendUint16(b, left)
	return le.AppendUint16(b, right)
}

func parseRumble(d []byte) (slot int, left, right uint16, ok bool) {
	if len(d) < rumbleSize {
		return 0, 0, 0, false
	}
	return int(d[8]), le.Uint16(d[10:]), le.Uint16(d[12:]), true
}

func packAttach(pid uint32, name string) []byte {
	nb := nameBytes(name, 100)
	b := le.AppendUint32(gameHeader(tAttach, attachSize+len(nb)), pid)
	b = append(b, byte(len(nb)))
	return append(b, nb...)
}

func parseAttach(d []byte) (pid uint32, name string, ok bool) {
	if len(d) < attachSize {
		return 0, "", false
	}
	n := int(d[12])
	if len(d) < attachSize+n {
		return 0, "", false
	}
	return le.Uint32(d[8:]), readName(d[13 : 13+n]), true
}

func packPad(slot int, connected bool, p Pad, seq uint32) []byte {
	c := byte(0)
	if connected {
		c = 1
	}
	b := append(gameHeader(tPad, padSize), byte(slot), c)
	b = appendPad(b, p)
	return le.AppendUint32(b, seq)
}

func parsePad(d []byte) (slot int, connected bool, p Pad, seq uint32, ok bool) {
	if len(d) < padSize {
		return 0, false, Pad{}, 0, false
	}
	return int(d[8]), d[9] != 0, readPad(d[10:]), le.Uint32(d[22:]), true
}

// seqIsNewer reports whether seq follows last (-1 = nothing yet). A big jump backwards means
// the phone app restarted, so that counts as newer too.
func seqIsNewer(seq uint32, last int64) bool {
	if last < 0 {
		return true
	}
	d := seq - uint32(last)
	if d == 0 {
		return false
	}
	if d < 0x80000000 {
		return true
	}
	return (uint64(1)<<32)-uint64(d) > 1000
}
