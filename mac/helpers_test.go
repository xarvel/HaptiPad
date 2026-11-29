package main

// Shared test pieces: a bridge on free ports, a fake phone and a fake game.

import (
	"crypto/ecdh"
	"crypto/rand"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	// the CrossOver tests use this test binary as a stand-in for CrossOver's wine
	if os.Getenv("HAPTIPAD_FAKE_WINE") == "1" {
		os.Exit(fakeWine(os.Args[1:]))
	}
	// and as a stand-in for OpenJoystickDriver's ojd
	if os.Getenv("HAPTIPAD_FAKE_OJD") == "1" {
		os.Exit(fakeOJD(os.Args[1:]))
	}
	os.Exit(m.Run())
}

type memLog struct {
	mu    sync.Mutex
	lines []string
}

func (l *memLog) add(s string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, s)
}

func (l *memLog) text() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "\n")
}

type testBridge struct {
	*Bridge
	cfg  *Config
	log  *memLog
	done chan struct{}
}

func startTestBridge(t *testing.T, requirePIN bool) *testBridge {
	t.Helper()
	return startTestBridgeKeys(t, requirePIN, nil)
}

func startTestBridgeKeys(t *testing.T, requirePIN bool, keys KeySink) *testBridge {
	t.Helper()
	cfg := loadConfig(filepath.Join(t.TempDir(), "config.json"))
	log := &memLog{}
	b, err := NewBridge(cfg, "TestMac", 0, 0, requirePIN, log.add)
	if err != nil {
		t.Fatal(err)
	}
	b.Keys = keys
	tb := &testBridge{Bridge: b, cfg: cfg, log: log, done: make(chan struct{})}
	go func() { b.Run(); close(tb.done) }()
	t.Cleanup(tb.stop)
	return tb
}

func (tb *testBridge) stop() {
	tb.Stop()
	<-tb.done
}

// showPIN is the user opening Pair a Phone on the Mac: the window opens, here is its PIN.
func (tb *testBridge) showPIN() string { return tb.OpenPairing() }

type endpoint struct {
	t    *testing.T
	conn *net.UDPConn
	peer *net.UDPAddr
}

func newEndpoint(t *testing.T, port int) *endpoint {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return &endpoint{t, conn, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}}
}

func (e *endpoint) send(d []byte) {
	if _, err := e.conn.WriteToUDP(d, e.peer); err != nil {
		e.t.Fatal(err)
	}
}

// recv returns the first packet of ptype (either side's version, matching where) within
// timeout, or nil. Packets of other types are dropped.
func (e *endpoint) recv(ptype byte, timeout time.Duration, where func([]byte) bool) []byte {
	deadline := time.Now().Add(timeout)
	buf := make([]byte, 2048)
	for time.Now().Before(deadline) {
		_ = e.conn.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
		n, _, err := e.conn.ReadFromUDP(buf)
		if err != nil {
			continue
		}
		d := append([]byte(nil), buf[:n]...)
		pt, ok := packetType(d)
		if !ok {
			pt, ok = gamePacketType(d)
		}
		if ok && pt == ptype && (where == nil || where(d)) {
			return d
		}
	}
	return nil
}

// fakePhone speaks protocol v2 the way the app does: pairs with a PIN, then a sealed session.
type fakePhone struct {
	*endpoint
	tb       *testBridge
	clientID uint64
	name     string
	seq      uint32
	key      [32]byte // the pairing key, once paired
	macID    [16]byte
	paired   bool
	ch       *channel // the current session
	sid      uint32
}

func newFakePhone(t *testing.T, tb *testBridge, clientID uint64, name string) *fakePhone {
	return &fakePhone{endpoint: newEndpoint(t, tb.PhonePort), tb: tb, clientID: clientID, name: name}
}

// pairStart sends one attempt's PAIR_START and returns the attempt and the first answer to it
// (PAIR_REPLY or REJECT), nil if none.
func (p *fakePhone) pairStart(pin string) (*phonePairing, []byte) {
	pp := newPhonePairing(pin, p.clientID, nil)
	for i := 0; i < 6; i++ {
		p.send(packPairStart(p.clientID, pp.PA, p.name))
		d := p.recvAny(300*time.Millisecond, func(pt byte, d []byte) bool {
			if pt == tPairReply {
				m, ok := parsePairReply(d)
				return ok && m.Ref == ref(pp.PA)
			}
			if pt == tReject {
				m, ok := parseReject(d)
				return ok && m.Ref == ref(pp.PA)
			}
			return false
		})
		if d != nil {
			return pp, d
		}
	}
	return pp, nil
}

// pair runs one attempt with pin; it says whether the phone is paired and in a session now.
func (p *fakePhone) pair(pin string) bool {
	p.t.Helper()
	pp, d := p.pairStart(pin)
	if d == nil || d[5] != tPairReply {
		return false
	}
	m, _ := parsePairReply(d)
	r, ok := pp.finish(m.MacID, m.PB, m.CB)
	if !ok {
		return false
	}
	eP := mustKey(p.t)
	for i := 0; i < 6; i++ {
		p.send(packPairConfirm(p.clientID, r.CA[:], eP.PublicKey().Bytes()))
		if p.takeAccept(r.K, eP, 300*time.Millisecond) {
			p.key, p.macID, p.paired = r.K, m.MacID, true
			return true
		}
	}
	return false
}

// handshake starts a session with the stored key.
func (p *fakePhone) handshake() bool {
	p.t.Helper()
	eP := mustKey(p.t)
	for i := 0; i < 6; i++ {
		p.send(packSessionInit(p.clientID, eP.PublicKey().Bytes()))
		if p.takeAccept(p.key, eP, 300*time.Millisecond) {
			return true
		}
	}
	return false
}

func (p *fakePhone) takeAccept(k [32]byte, eP *ecdh.PrivateKey, timeout time.Duration) bool {
	d := p.recv(tSessionAccept, timeout, func(d []byte) bool {
		m, ok := parseSessionAccept(d)
		return ok && m.Ref == ref(eP.PublicKey().Bytes())
	})
	return d != nil && p.acceptFrom(d, k, eP)
}

// acceptFrom checks one SESSION_ACCEPT and switches to its session.
func (p *fakePhone) acceptFrom(d []byte, k [32]byte, eP *ecdh.PrivateKey) bool {
	m, ok := parseSessionAccept(d)
	if !ok {
		return false
	}
	ss, err := x25519Shared(eP, m.EM)
	if err != nil {
		return false
	}
	keys, err := deriveSession(k, ss, p.clientID, m.MacID, eP.PublicKey().Bytes(), m.EM, m.SID)
	if err != nil || !acceptTagOK(keys.Tag, m.Tag) {
		return false
	}
	p.ch, p.sid, p.macID = newChannel(m.SID, keys.PM, keys.MP), m.SID, m.MacID
	return true
}

func mustKey(t *testing.T) *ecdh.PrivateKey {
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// recvAny returns the first phone-side packet that where likes.
func (p *fakePhone) recvAny(timeout time.Duration, where func(pt byte, d []byte) bool) []byte {
	deadline := time.Now().Add(timeout)
	buf := make([]byte, 2048)
	for time.Now().Before(deadline) {
		_ = p.conn.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
		n, _, err := p.conn.ReadFromUDP(buf)
		if err != nil {
			continue
		}
		d := append([]byte(nil), buf[:n]...)
		if pt, ok := packetType(d); ok && where(pt, d) {
			return d
		}
	}
	return nil
}

// connect pairs (with the PIN the Mac shows) if needed, starts a session if needed, and says
// HELLO until STATUS arrives.
func (p *fakePhone) connect() statusMsg {
	p.t.Helper()
	return p.connectButtons(buttonsAuto)
}

// connectButtons connects with HELLOs that ask for these buttons.
func (p *fakePhone) connectButtons(buttons byte) statusMsg {
	p.t.Helper()
	if !p.paired {
		mustf(p.t, p.pair(p.tb.showPIN()), "pairing failed")
	} else if p.ch == nil {
		mustf(p.t, p.handshake(), "no session")
	}
	for i := 0; i < 10; i++ {
		p.helloButtons(buttons)
		if d := p.recvInner(iStatus, 300*time.Millisecond, nil); d != nil {
			s, _ := parseInnerStatus(d)
			return s
		}
	}
	p.t.Fatal("no STATUS from the bridge")
	return statusMsg{}
}

func (p *fakePhone) sealed(inner []byte) { p.send(p.ch.seal(inner)) }

func (p *fakePhone) hello() { p.sealed(innerHello(1234, p.name)) }

func (p *fakePhone) helloButtons(b byte) { p.sealed(innerHelloButtons(1234, p.name, b)) }

// recvInner returns the next sealed message of itype (matching where), or nil.
func (p *fakePhone) recvInner(itype byte, timeout time.Duration, where func([]byte) bool) []byte {
	var got []byte
	p.recv(tSealed, timeout, func(d []byte) bool {
		if p.ch == nil {
			return false
		}
		in, _, ok := p.ch.open(d)
		if ok && in[0] == itype && (where == nil || where(in)) {
			got = in
			return true
		}
		return false
	})
	return got
}

func (p *fakePhone) state(pad Pad) {
	p.seq++
	p.sealed(innerState(p.seq, pad))
}

func (p *fakePhone) stateSeq(pad Pad, seq uint32) { p.sealed(innerState(seq, pad)) }

func (p *fakePhone) bye() { p.sealed(innerBye()) }

func rumbleIs(left, right uint16) func([]byte) bool {
	return func(d []byte) bool {
		_, l, r, ok := parseInnerRumble(d)
		return ok && l == left && r == right
	}
}

type padMsg struct {
	slot      int
	connected bool
	pad       Pad
	seq       uint32
}

type fakeGame struct {
	*endpoint
	pid  uint32
	name string
}

func newFakeGame(t *testing.T, tb *testBridge) *fakeGame {
	return &fakeGame{endpoint: newEndpoint(t, tb.GamePort), pid: 4242, name: "Game.exe"}
}

func (g *fakeGame) attach() { g.send(packAttach(g.pid, g.name)) }

func (g *fakeGame) pad(slot int, timeout time.Duration, where func(padMsg) bool) *padMsg {
	var got *padMsg
	g.recv(tPad, timeout, func(d []byte) bool {
		s, c, p, q, ok := parsePad(d)
		m := padMsg{s, c, p, q}
		if ok && s == slot && (where == nil || where(m)) {
			got = &m
			return true
		}
		return false
	})
	return got
}

func waitUntil(timeout time.Duration, fn func() bool) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return fn()
}

func mustf(t *testing.T, ok bool, format string, args ...any) {
	t.Helper()
	if !ok {
		t.Fatalf(format, args...)
	}
}
