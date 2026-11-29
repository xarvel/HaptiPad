package main

// The bridge: phones on one side (UDP 47800, protocol v2: paired once with a PIN, every
// connection sealed), every Wine process with the HaptiPad XInput DLL on the other (UDP
// 127.0.0.1:47801, v1). Each phone gets a player slot; its state goes to every game, and rumble
// from the games goes back to the phone in that slot.

import (
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/netip"
	"sort"
	"sync"
	"time"
)

const (
	neutralAfter      = 300 * time.Millisecond  // phone silent this long: neutral input, still connected
	phoneTimeout      = 5 * time.Second         // phone silent this long: disconnected
	gameTimeout       = 3 * time.Second         // DLL silent this long: detached
	gameRumbleTimeout = 1500 * time.Millisecond // rumble value not refreshed this long: expired
	padRefresh        = 250 * time.Millisecond  // full PAD refresh to every game
	rumbleRefresh     = 500 * time.Millisecond  // repeat non-zero rumble to the phone
	tickInterval      = 50 * time.Millisecond

	pinDigits        = 6
	testPIN          = "000000"        // --no-pin bridges
	pairWindow       = 5 * time.Minute // how long a shown PIN keeps the window open
	maxTries         = 3               // new pairing attempts per window
	attemptLife      = 30 * time.Second
	maxAttempts      = 32
	pendingLife      = 10 * time.Second // an unconfirmed session is kept this long
	pendingPerPhone  = 2
	maxPending       = 32
	keyStreamLife    = 60 * time.Second // a phone's key stream outlives its session this long
	rejectEvery      = 200 * time.Millisecond
	repliesPerSecond = 5   // answers from the caches, per IP
	handshakesPerSec = 200 // new sessions in all (each costs two X25519): beyond this, dropped
	pairHintEvery    = 10 * time.Second
	warningShownFor  = time.Hour
)

type phone struct {
	clientID     uint64
	sess         *session
	addr         netip.AddrPort
	name         string
	slot         int
	since        time.Time
	lastSeen     time.Time
	lastStateAt  time.Time
	lastSeq      int64
	pad          Pad
	buttons      byte // the buttons the phone asks for (HELLO)
	neutralized  bool
	rumbleSentAt time.Time
}

// session is one sealed connection; it is the phone's once a packet opened under it.
type session struct {
	sid       uint32
	clientID  uint64
	ch        *channel
	eP        []byte // the phone's X25519 key: a repeated SESSION_INIT gets the same answer
	accept    []byte
	created   time.Time
	used      time.Time // the last packet that opened
	confirmed bool
}

type attemptKey struct {
	clientID uint64
	pA       [32]byte
}

// pairAttempt is one SPAKE2 run with a phone.
type pairAttempt struct {
	clientID  uint64
	pA        []byte
	name      string
	addr      netip.AddrPort
	reply     []byte // PAIR_REPLY, sent again for a repeated PAIR_START
	result    pairResult
	confirmed bool
	warned    bool
	at        time.Time
}

// keyStream is where keyboard mode stands for one phone, kept across reconnects.
type keyStream struct {
	stream  uint32
	seq     uint32
	retired [4]uint32 // streams this phone has replaced: their late packets are ignored
	at      time.Time
}

// PairWarning is a pairing attempt that did not work out, for the menu.
type PairWarning struct {
	Name string
	Addr string
	At   time.Time
}

type game struct {
	addr     netip.AddrPort
	pid      uint32
	name     string
	since    time.Time
	lastSeen time.Time
	launcher bool // Steam and the like (launchers.go): they read XInput but do not take the phones
}

type rumbleSource struct {
	left, right uint16
	at          time.Time
}

// PadSink gets every player's state as the games do; the Mac games output (native.go) is one.
// Pad is called with the bridge's lock held and must not call back into the bridge.
type PadSink interface {
	Pad(slot int, connected bool, pad Pad, buttons byte)
	Live(slot int) bool   // games can see this player's controller there
	Shapes(slot int) bool // and its buttons have shapes (✕○□△), not letters
	CanShapes() bool      // a controller with shapes can be shown when a phone asks
	WineGames(n int)      // how many Wine games have the phones now; a Pad for every player follows
}

// nativeRumbleKey is where rumble from the Mac games output sits among the games' rumble: no
// game has an IPv6 address.
var nativeRumbleKey = netip.AddrPortFrom(netip.IPv6Unspecified(), 1)

type Bridge struct {
	mu         sync.Mutex
	cfg        *Config
	name       string
	requirePIN bool
	logf       func(string)
	Keys       KeySink // types what phones send in keyboard mode; nil: received and dropped
	Native     PadSink // the Mac games output; nil: none
	OnPaired   func(name string)

	phoneConn *net.UDPConn
	gameConn  *net.UDPConn
	PhonePort int
	GamePort  int

	phones      map[uint64]*phone
	slots       [maxSlots]*phone
	slotPref    map[uint64]int
	sessions    map[uint32]*session
	attempts    map[attemptKey]*pairAttempt // by client id and pA: a stranger's PAIR_START cannot replace a real one
	keys        map[uint64]*keyStream
	pin         string    // of the open window; "" when closed
	openUntil   time.Time // the pairing window
	tries       int
	warnings    []PairWarning
	rejectedAt  map[netip.Addr]time.Time
	replies     map[netip.Addr][]time.Time
	handshakes  []time.Time // new sessions in the last second
	pairHintAt  time.Time
	oldPhoneAt  time.Time // a phone with protocol 1 knocked
	oldPhone    bool
	games       map[netip.AddrPort]*game
	padSeq      [maxSlots]uint32
	rumbleSrc   [maxSlots]map[netip.AddrPort]rumbleSource
	rumble      [maxSlots][2]uint16
	nextRefresh time.Time

	stopOnce sync.Once
	done     chan struct{}
	readers  sync.WaitGroup
}

// NewBridge opens both sockets; port 0 picks a free one. Without requirePIN the PIN is 000000
// and pairing never closes: tests and development only.
func NewBridge(cfg *Config, name string, phonePort, gamePort int, requirePIN bool, logf func(string)) (*Bridge, error) {
	pc, err := net.ListenUDP("udp", &net.UDPAddr{Port: phonePort}) // dual-stack where IPv6 exists
	if err != nil {
		return nil, fmt.Errorf("UDP port %d: %w", phonePort, err)
	}
	gc, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: gamePort})
	if err != nil {
		pc.Close()
		return nil, fmt.Errorf("UDP port 127.0.0.1:%d: %w", gamePort, err)
	}
	b := &Bridge{
		cfg: cfg, name: name, requirePIN: requirePIN, logf: logf,
		phoneConn: pc, gameConn: gc,
		PhonePort:  pc.LocalAddr().(*net.UDPAddr).Port,
		GamePort:   gc.LocalAddr().(*net.UDPAddr).Port,
		phones:     map[uint64]*phone{},
		slotPref:   map[uint64]int{},
		sessions:   map[uint32]*session{},
		attempts:   map[attemptKey]*pairAttempt{},
		keys:       map[uint64]*keyStream{},
		rejectedAt: map[netip.Addr]time.Time{},
		replies:    map[netip.Addr][]time.Time{},
		games:      map[netip.AddrPort]*game{},
		done:       make(chan struct{}),
	}
	if !requirePIN {
		b.pin = testPIN
	}
	for i := range b.rumbleSrc {
		b.rumbleSrc[i] = map[netip.AddrPort]rumbleSource{}
	}
	return b, nil
}

// Run serves until Stop.
func (b *Bridge) Run() {
	b.readers.Add(2)
	go b.readLoop(b.phoneConn, b.onPhonePacket)
	go b.readLoop(b.gameConn, b.onGamePacket)
	t := time.NewTicker(tickInterval)
	defer t.Stop()
	for {
		select {
		case <-b.done:
			b.readers.Wait()
			return
		case <-t.C:
			b.mu.Lock()
			b.tick(time.Now())
			b.mu.Unlock()
		}
	}
}

// Stop closes the sockets; games see no PAD and report the controller gone after 1.5 s.
func (b *Bridge) Stop() {
	b.stopOnce.Do(func() {
		close(b.done)
		b.phoneConn.Close()
		b.gameConn.Close()
	})
}

func (b *Bridge) stopped() bool {
	select {
	case <-b.done:
		return true
	default:
		return false
	}
}

func (b *Bridge) readLoop(conn *net.UDPConn, handle func([]byte, netip.AddrPort, time.Time)) {
	defer b.readers.Done()
	buf := make([]byte, 2048)
	for {
		n, addr, err := conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			if b.stopped() || errors.Is(err, net.ErrClosed) {
				return
			}
			time.Sleep(10 * time.Millisecond) // e.g. an ICMP error reported on the socket
			continue
		}
		b.mu.Lock()
		if !b.stopped() {
			handle(buf[:n], addr, time.Now())
		}
		b.mu.Unlock()
	}
}

func (b *Bridge) log(format string, args ...any) {
	if b.logf != nil {
		b.logf(fmt.Sprintf(format, args...))
	}
}

func (b *Bridge) send(conn *net.UDPConn, data []byte, addr netip.AddrPort) {
	_, _ = conn.WriteToUDPAddrPort(data, addr) // a phone that left or a game that exited: timeouts clean up
}

func fmtAddr(a netip.AddrPort) string {
	ip := a.Addr().Unmap()
	if ip.Is6() {
		return fmt.Sprintf("[%s]:%d", ip, a.Port())
	}
	return fmt.Sprintf("%s:%d", ip, a.Port())
}

// ---- the pairing window ----

func randomPIN() string {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		panic(err) // crypto/rand does not fail on supported systems
	}
	return fmt.Sprintf("%0*d", pinDigits, n.Int64())
}

// OpenPairing lets new phones pair for the next 5 minutes and returns the PIN to show: a fresh one
// if the window was closed, the same one if it is open. Call it whenever the PIN is on screen.
func (b *Bridge) OpenPairing() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.requirePIN {
		return b.pin
	}
	now := time.Now()
	if !b.pairingOpen(now) {
		b.pin, b.tries = randomPIN(), 0
		for k, x := range b.attempts {
			if !x.confirmed {
				delete(b.attempts, k) // made with an old PIN; a confirmed one may still need its answer
			}
		}
	}
	b.openUntil = now.Add(pairWindow)
	return b.pin
}

// KeepPairingOpen adds 5 minutes to an open window and says whether it is open; it never opens one.
func (b *Bridge) KeepPairingOpen() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	if !b.pairingOpen(now) {
		return false
	}
	if b.requirePIN {
		b.openUntil = now.Add(pairWindow)
	}
	return true
}

// PairingPIN is the PIN of the open window, or "" when pairing is closed.
func (b *Bridge) PairingPIN() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.pairingOpen(time.Now()) {
		return ""
	}
	return b.pin
}

func (b *Bridge) pairingOpen(now time.Time) bool {
	return !b.requirePIN || (b.pin != "" && now.Before(b.openUntil))
}

func (b *Bridge) closePairing() {
	if b.requirePIN {
		b.pin, b.openUntil, b.tries = "", time.Time{}, 0
	}
}

// Warnings are the pairing attempts of the last hour that did not work out.
func (b *Bridge) Warnings() []PairWarning {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]PairWarning(nil), b.warnings...)
}

// OldPhone: a phone with HaptiPad 0.x (protocol 1) tried to connect in the last hour.
func (b *Bridge) OldPhone() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.oldPhone && time.Since(b.oldPhoneAt) < warningShownFor
}

func (b *Bridge) warn(name string, addr netip.AddrPort, now time.Time) {
	b.warnings = append(b.warnings, PairWarning{name, addr.Addr().Unmap().String(), now})
	if len(b.warnings) > 3 {
		b.warnings = b.warnings[len(b.warnings)-3:]
	}
}

// Forget drops one paired phone (0: all of them), its sessions and its connection.
func (b *Bridge) Forget(id uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if id == 0 {
		b.cfg.ForgetAll()
	} else {
		b.cfg.ForgetPhone(id)
	}
	for _, p := range b.phones {
		if id == 0 || p.clientID == id {
			b.disconnect(p, "was forgotten")
		}
	}
	for sid, s := range b.sessions {
		if id == 0 || s.clientID == id {
			delete(b.sessions, sid)
		}
	}
	for k := range b.attempts {
		if id == 0 || k.clientID == id {
			delete(b.attempts, k)
		}
	}
	for cid := range b.slotPref {
		if id == 0 || cid == id {
			delete(b.slotPref, cid)
		}
	}
	for cid := range b.keys {
		if id == 0 || cid == id {
			delete(b.keys, cid)
		}
	}
}

// reject answers with a plain REJECT, at most every 200 ms per IP (it is not worth more).
func (b *Bridge) reject(addr netip.AddrPort, m rejectMsg, now time.Time) {
	ip := addr.Addr().Unmap()
	if now.Sub(b.rejectedAt[ip]) < rejectEvery {
		return
	}
	b.rejectedAt[ip] = now
	b.send(b.phoneConn, packReject(m), addr)
}

// resend answers a repeated request from a cache, at most five times a second per IP.
func (b *Bridge) resend(data []byte, addr netip.AddrPort, now time.Time) {
	ip := addr.Addr().Unmap()
	recent := b.replies[ip][:0]
	for _, at := range b.replies[ip] {
		if now.Sub(at) < time.Second {
			recent = append(recent, at)
		}
	}
	if len(recent) >= repliesPerSecond {
		b.replies[ip] = recent
		return
	}
	b.replies[ip] = append(recent, now)
	b.send(b.phoneConn, data, addr)
}

// ---- pads and rumble ----

func (b *Bridge) padPacket(slot int) []byte {
	p := b.slots[slot]
	if p == nil {
		return packPad(slot, false, Pad{}, b.padSeq[slot])
	}
	pad := p.pad
	if p.neutralized {
		pad = Pad{}
	}
	return packPad(slot, true, pad, b.padSeq[slot])
}

func (b *Bridge) pushPad(slot int, bump bool) {
	if bump {
		b.padSeq[slot]++
	}
	pkt := b.padPacket(slot)
	var empty []byte
	for addr, g := range b.games {
		if g.launcher && empty == nil && b.virtualLive(slot) {
			empty = packPad(slot, false, Pad{}, b.padSeq[slot])
		}
		if g.launcher && empty != nil {
			b.send(b.gameConn, empty, addr)
		} else {
			b.send(b.gameConn, pkt, addr)
		}
	}
	b.nativePad(slot)
}

// padPacketFor is the PAD packet for one attached program. A launcher gets the player's slot empty
// while the player's virtual controller is live: Wine shows it that controller, so through the DLL
// it would see the phone a second time.
func (b *Bridge) padPacketFor(slot int, g *game) []byte {
	if g.launcher && b.virtualLive(slot) {
		return packPad(slot, false, Pad{}, b.padSeq[slot])
	}
	return b.padPacket(slot)
}

// virtualLive says whether the player's virtual controller (HaptiPad's DualSense or
// OpenJoystickDriver's) is live: Wine sees it as a HID gamepad.
func (b *Bridge) virtualLive(slot int) bool {
	return b.Native != nil && b.Native.Live(slot)
}

// playingGames counts the attached programs that are games, not launchers.
func (b *Bridge) playingGames() int {
	n := 0
	for _, g := range b.games {
		if !g.launcher {
			n++
		}
	}
	return n
}

// nativePad gives the Mac games output the player's newest state.
func (b *Bridge) nativePad(slot int) {
	if b.Native == nil {
		return
	}
	var pad Pad
	var buttons byte
	p := b.slots[slot]
	if p != nil && !p.neutralized {
		pad = p.pad
	}
	if p != nil {
		buttons = p.buttons
	}
	b.Native.Pad(slot, p != nil, pad, buttons)
}

// wineGamesChanged tells the Mac games output that a Wine game came or went: a phone that plays a
// Windows game through the DLL gets no DualSense of HaptiPad's beside it. Launchers do not count.
func (b *Bridge) wineGamesChanged() {
	if b.Native == nil {
		return
	}
	b.Native.WineGames(b.playingGames())
	for s := 0; s < maxSlots; s++ {
		b.nativePad(s)
	}
}

// NativeRumble is rumble from a Mac game for one player; 0, 0 ends it.
func (b *Bridge) NativeRumble(slot int, left, right uint16) {
	if slot < 0 || slot >= maxSlots {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.stopped() {
		return
	}
	now := time.Now()
	if left == 0 && right == 0 {
		delete(b.rumbleSrc[slot], nativeRumbleKey)
	} else {
		b.rumbleSrc[slot][nativeRumbleKey] = rumbleSource{left, right, now}
	}
	b.updateRumble(slot, now)
}

// gamesFor is what the phone in this slot hears as the number of games: the Wine games, and the
// Mac games output while games can see its controller.
func (b *Bridge) gamesFor(slot int) int {
	n := b.playingGames()
	if b.Native != nil && b.Native.Live(slot) {
		n++
	}
	return min(n, 255)
}

func (b *Bridge) sendSealed(p *phone, inner []byte) {
	b.send(b.phoneConn, p.sess.ch.seal(inner), p.addr)
}

func (b *Bridge) sendRumble(slot int, now time.Time) {
	p := b.slots[slot]
	if p == nil {
		return
	}
	r := b.rumble[slot]
	b.sendSealed(p, innerRumble(slot, r[0], r[1]))
	p.rumbleSentAt = now
}

func (b *Bridge) updateRumble(slot int, now time.Time) {
	var l, r uint16
	for a, s := range b.rumbleSrc[slot] {
		if now.Sub(s.at) > gameRumbleTimeout {
			delete(b.rumbleSrc[slot], a)
			continue
		}
		l, r = max(l, s.left), max(r, s.right)
	}
	if v := [2]uint16{l, r}; v != b.rumble[slot] {
		b.rumble[slot] = v
		b.sendRumble(slot, now)
	}
}

// ---- phones ----

func (b *Bridge) onPhonePacket(d []byte, addr netip.AddrPort, now time.Time) {
	pt, ok := packetType(d)
	if !ok {
		if t, v1 := gamePacketType(d); v1 && t == 0x01 && len(d) >= 23 && now.Sub(b.oldPhoneAt) > time.Minute {
			b.oldPhoneAt = now // a HELLO of protocol 1: HaptiPad 0.x on the phone
			b.log("📱 A phone at %s has an old HaptiPad: update the app on the phone to connect", fmtAddr(addr))
			b.oldPhone = true
		}
		return
	}
	switch pt {
	case tSealed:
		b.onSealed(d, addr, now)
	case tSessionInit:
		if id, eP, ok := parseSessionInit(d); ok {
			b.onSessionInit(id, eP, addr, now)
		}
	case tPairStart:
		b.onPairStart(d, addr, now)
	case tPairConfirm:
		b.onPairConfirm(d, addr, now)
	}
}

func (b *Bridge) onPairStart(d []byte, addr netip.AddrPort, now time.Time) {
	m, ok := parsePairStart(d)
	if !ok {
		return
	}
	if m.ClientID == 0 {
		return // 0 stands for "every phone" in Forget; phones never pick it
	}
	key := attemptKey{m.ClientID, [32]byte(m.PA)}
	if a := b.attempts[key]; a != nil {
		b.resend(a.reply, addr, now) // the phone did not get it: same answer, not a new try
		return
	}
	name := cleanName(m.Name)
	if name == "" {
		name = "Phone"
	}
	rj := rejectMsg{ClientID: m.ClientID, Ref: ref(m.PA)}
	if !b.pairingOpen(now) {
		rj.Reason = rejectClosed
		b.reject(addr, rj, now)
		if now.Sub(b.pairHintAt) > pairHintEvery {
			b.pairHintAt = now
			b.log("🔒 %s (%s) wants to pair: choose Pair a Phone… in the HaptiPad menu to show a PIN", name, fmtAddr(addr))
		}
		return
	}
	if b.requirePIN {
		if b.tries >= maxTries {
			b.closePairing() // the attempts already made may still finish within their 30 s
			b.warn(name, addr, now)
			b.log("🔒 %d tries did not pair; pairing is closed, its PIN is void. The last try: %s from %s", maxTries, name, fmtAddr(addr))
			rj.Reason = rejectTooMany
			b.reject(addr, rj, now)
			return
		}
		b.tries++ // before any work: parallel attempts cannot get past the count
	}
	macID := b.cfg.MacID()
	pB, r, err := macPairing(b.pin, m.ClientID, macID, m.PA, nil)
	if err != nil {
		return // not a valid share; it used up a try all the same
	}
	for _, old := range b.attempts {
		if old.clientID == m.ClientID && !old.confirmed && !old.warned {
			old.warned = true
			b.warn(old.name, old.addr, now) // the same phone tries again: the last PIN was wrong
		}
	}
	a := &pairAttempt{
		clientID: m.ClientID, pA: append([]byte(nil), m.PA...), name: name, addr: addr,
		reply:  packPairReply(pairReplyMsg{m.ClientID, ref(m.PA), macID, pB, r.CB[:]}),
		result: r, at: now,
	}
	if len(b.attempts) >= maxAttempts { // only reachable without a PIN: tries are not counted there
		var oldest attemptKey
		var at time.Time
		for k, x := range b.attempts {
			if !x.confirmed && (at.IsZero() || x.at.Before(at)) {
				oldest, at = k, x.at
			}
		}
		delete(b.attempts, oldest)
	}
	b.attempts[key] = a
	b.send(b.phoneConn, a.reply, addr)
}

func (b *Bridge) onPairConfirm(d []byte, addr netip.AddrPort, now time.Time) {
	id, cA, eP, ok := parsePairConfirm(d)
	if !ok {
		return
	}
	var a *pairAttempt
	for _, x := range b.attempts {
		if x.clientID == id && hmac.Equal(x.result.CA[:], cA) {
			a = x
		}
	}
	if a == nil {
		return // a wrong cA cannot help a guesser; answering it would let anyone cancel a real attempt
	}
	if !a.confirmed {
		a.confirmed = true
		b.cfg.AddPhone(id, a.result.K, a.name)
		b.closePairing()
		b.log("🔑 %s paired", a.name)
		if b.OnPaired != nil {
			go b.OnPaired(a.name)
		}
	}
	b.onSessionInit(id, eP, addr, now)
}

func (b *Bridge) onSessionInit(id uint64, eP []byte, addr netip.AddrPort, now time.Time) {
	if id == 0 {
		return
	}
	k, paired := b.cfg.PhoneKey(id)
	if !paired {
		b.reject(addr, rejectMsg{ClientID: id, Ref: ref(eP), Reason: rejectNotPaired}, now)
		return
	}
	var mine []*session
	for _, s := range b.sessions {
		if s.clientID != id {
			continue
		}
		if hmac.Equal(s.eP, eP) {
			if !s.confirmed {
				b.resend(s.accept, addr, now) // the phone did not get it
			}
			return // never a second channel for the same keys
		}
		if !s.confirmed {
			mine = append(mine, s)
		}
	}
	recent := b.handshakes[:0]
	for _, at := range b.handshakes {
		if now.Sub(at) < time.Second {
			recent = append(recent, at)
		}
	}
	b.handshakes = recent
	if len(recent) >= handshakesPerSec {
		return // a flood: the phone repeats its SESSION_INIT anyway
	}
	b.handshakes = append(b.handshakes, now)
	eM, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return
	}
	ss, err := x25519Shared(eM, eP)
	if err != nil {
		return
	}
	sid := b.newSID()
	macID := b.cfg.MacID()
	eMPub := eM.PublicKey().Bytes()
	keys, err := deriveSession(k, ss, id, macID, eP, eMPub, sid)
	if err != nil {
		return
	}
	if len(mine) >= pendingPerPhone {
		sort.Slice(mine, func(i, j int) bool { return mine[i].created.Before(mine[j].created) })
		delete(b.sessions, mine[0].sid)
	}
	b.dropPendingOver(maxPending - 1)
	s := &session{
		sid: sid, clientID: id, ch: newChannel(sid, keys.MP, keys.PM),
		eP: append([]byte(nil), eP...), created: now,
		accept: packSessionAccept(sessionAcceptMsg{id, ref(eP), macID, eMPub, sid, keys.Tag[:]}),
	}
	b.sessions[sid] = s
	b.send(b.phoneConn, s.accept, addr)
}

func (b *Bridge) newSID() uint32 {
	for {
		var r [4]byte
		rand.Read(r[:])
		if sid := le.Uint32(r[:]); sid != 0 && b.sessions[sid] == nil {
			return sid
		}
	}
}

// dropPendingOver keeps at most n unconfirmed sessions, dropping the oldest.
func (b *Bridge) dropPendingOver(n int) {
	var pending []*session
	for _, s := range b.sessions {
		if !s.confirmed {
			pending = append(pending, s)
		}
	}
	if len(pending) <= n {
		return
	}
	sort.Slice(pending, func(i, j int) bool { return pending[i].created.Before(pending[j].created) })
	for _, s := range pending[:len(pending)-n] {
		delete(b.sessions, s.sid)
	}
}

func (b *Bridge) onSealed(d []byte, addr netip.AddrPort, now time.Time) {
	sid, ok := sealedSID(d)
	if !ok {
		return
	}
	s := b.sessions[sid]
	if s == nil {
		b.reject(addr, rejectMsg{Reason: rejectNoSession, SID: sid}, now)
		return
	}
	inner, newest, ok := s.ch.open(d)
	if !ok {
		return
	}
	s.used = now
	p := b.phones[s.clientID]
	if !s.confirmed {
		s.confirmed = true
		s.accept = nil
		for other, o := range b.sessions { // this one is the phone's session now
			if o.clientID == s.clientID && o != s {
				delete(b.sessions, other)
			}
		}
		if p != nil {
			p.sess = s
			p.addr = addr
			p.lastSeq = -1 // AEAD guards against replays now; a restarted app's STATE numbers start anywhere
		}
	}
	if p != nil {
		if newest && p.addr != addr {
			b.log("📱 %s: address changed to %s", p.name, fmtAddr(addr))
			p.addr = addr // sealed and the newest: it is the phone, follow it
		}
		p.lastSeen = now
	}
	switch inner[0] {
	case iHello:
		b.onHello(s, inner, addr, newest, now)
	case iState:
		if p != nil {
			b.onState(p, inner, now)
		}
	case iKeys:
		if p != nil {
			b.onKeys(p, inner, now)
		}
	case iBye:
		if p != nil {
			b.disconnect(p, "left")
		} else {
			delete(b.sessions, s.sid)
		}
	}
}

func (b *Bridge) allocateSlot(id uint64) int {
	if pref, ok := b.slotPref[id]; ok && b.slots[pref] == nil {
		return pref
	}
	for i, p := range b.slots {
		if p == nil {
			return i
		}
	}
	return -1
}

func (b *Bridge) onHello(s *session, d []byte, addr netip.AddrPort, newest bool, now time.Time) {
	echo, name, buttons, ok := parseInnerHello(d)
	if !ok {
		return
	}
	name = cleanName(name)
	if name == "" {
		name = "Phone"
	}
	p := b.phones[s.clientID]
	if p == nil {
		if !newest {
			return // an older packet does not say where the phone is; its next HELLO will
		}
		slot := b.allocateSlot(s.clientID)
		if slot < 0 {
			b.send(b.phoneConn, s.ch.seal(innerFull()), addr)
			return
		}
		p = &phone{clientID: s.clientID, sess: s, addr: addr, name: name, buttons: buttons, slot: slot, since: now, lastSeen: now, lastSeq: -1}
		b.phones[s.clientID] = p
		b.slots[slot] = p
		b.slotPref[s.clientID] = slot
		b.log("📱 %s connected from %s → player %d", name, fmtAddr(addr), slot+1)
		b.pushPad(slot, true)
	} else {
		p.name = name
		if p.buttons != buttons {
			p.buttons = buttons
			b.pushPad(p.slot, false) // the Mac games output may show games another controller
		}
	}
	var flags uint16
	if b.Keys != nil {
		if ok, _ := b.Keys.Ready(); ok {
			flags = statusKeyboard
		}
	}
	if b.Native != nil {
		if b.Native.Shapes(p.slot) {
			flags |= statusShapes
		}
		if b.Native.CanShapes() {
			flags |= statusCanShapes
		}
	}
	b.sendSealed(p, innerStatus(statusMsg{Flags: flags, Slot: p.slot, Games: b.gamesFor(p.slot), EchoMs: echo, Name: b.name}))
}

// onKeys takes keyboard events strictly in order, once each, and acknowledges the last one
// taken; the phone resends until it sees the acknowledgement. The stream outlives sessions.
func (b *Bridge) onKeys(p *phone, d []byte, now time.Time) {
	k, ok := parseInnerKeys(d)
	if !ok {
		return
	}
	st := b.keys[p.clientID]
	if st == nil {
		st = &keyStream{}
		b.keys[p.clientID] = st
	}
	st.at = now
	if k.Session != st.stream {
		for _, r := range st.retired {
			if r == k.Session {
				return // a late packet of a stream the phone left
			}
		}
		if st.stream != 0 {
			copy(st.retired[1:], st.retired[:len(st.retired)-1])
			st.retired[0] = st.stream
		}
		// a stream new to this Mac starts where the phone is: 1 for a new one, further on after
		// this app restarted (an event whose ACK was lost just then can be typed twice)
		st.stream, st.seq = k.Session, k.Seq-1
	}
	if k.Seq == st.seq+1 && (b.Keys == nil || b.Keys.Type(KeyEvent{k.Key, k.Mods, k.Text})) {
		st.seq = k.Seq
	}
	b.sendSealed(p, innerKeysAck(st.stream, st.seq))
}

func (b *Bridge) onState(p *phone, d []byte, now time.Time) {
	seq, pad, ok := parseInnerState(d)
	if !ok || !seqIsNewer(seq, p.lastSeq) {
		return
	}
	p.lastSeq = int64(seq)
	p.lastStateAt = now
	changed := p.neutralized || pad != p.pad
	p.pad = pad
	p.neutralized = false
	if changed {
		b.pushPad(p.slot, true)
	}
}

func (b *Bridge) disconnect(p *phone, why string) {
	if st := b.keys[p.clientID]; st != nil {
		st.at = time.Now() // the key stream is kept 60 s from now
	}
	delete(b.phones, p.clientID)
	if p.sess != nil {
		delete(b.sessions, p.sess.sid)
	}
	if b.slots[p.slot] == p {
		b.slots[p.slot] = nil
	}
	b.log("📴 %s (player %d) %s", p.name, p.slot+1, why)
	b.pushPad(p.slot, true)
}

// ---- games ----

func (b *Bridge) onGamePacket(d []byte, addr netip.AddrPort, now time.Time) {
	pt, ok := gamePacketType(d)
	if !ok {
		return
	}
	switch pt {
	case tAttach:
		pid, name, ok := parseAttach(d)
		if !ok {
			return
		}
		if g := b.games[addr]; g != nil {
			g.lastSeen = now
			return
		}
		name = cleanName(name)
		g := &game{addr: addr, pid: pid, name: name, since: now, lastSeen: now, launcher: isLauncher(name)}
		b.games[addr] = g
		if g.launcher {
			b.log("🎮 %s (pid %d) attached: a launcher, it does not take the phones from the virtual controller", name, pid)
		} else {
			b.log("🎮 %s (pid %d) attached", name, pid)
		}
		for s := 0; s < maxSlots; s++ {
			b.send(b.gameConn, b.padPacketFor(s, g), addr)
		}
		b.wineGamesChanged()
	case tGameRumble:
		slot, l, r, ok := parseRumble(d)
		if !ok || slot < 0 || slot >= maxSlots {
			return
		}
		if g := b.games[addr]; g != nil {
			g.lastSeen = now
		}
		b.rumbleSrc[slot][addr] = rumbleSource{l, r, now}
		b.updateRumble(slot, now)
	}
}

// ---- timers ----

func (b *Bridge) tick(now time.Time) {
	for _, p := range b.phones {
		if now.Sub(p.lastSeen) > phoneTimeout {
			b.disconnect(p, "timed out")
		} else if !p.neutralized && !p.pad.Neutral() && now.Sub(p.lastStateAt) > neutralAfter {
			p.neutralized = true
			b.pushPad(p.slot, true)
		}
	}
	for sid, s := range b.sessions {
		if !s.confirmed && now.Sub(s.created) > pendingLife {
			delete(b.sessions, sid)
		} else if s.confirmed && b.phones[s.clientID] == nil && now.Sub(s.used) > pendingLife {
			delete(b.sessions, sid) // a session without a slot (the phone heard FULL) that went quiet
		}
	}
	for k, a := range b.attempts {
		if !a.confirmed && !a.warned && now.Sub(a.at) > attemptLife {
			a.warned = true
			b.warn(a.name, a.addr, now)
		}
		if now.Sub(a.at) > attemptLife {
			delete(b.attempts, k)
		}
	}
	if b.requirePIN && b.pin != "" && b.tries >= maxTries && len(b.attempts) == 0 {
		b.closePairing() // three tries, none can still pair: the PIN on screen is dead, say so
		b.log("🔒 %d tries did not pair; pairing is closed", maxTries)
	}
	for id, st := range b.keys {
		if b.phones[id] == nil && now.Sub(st.at) > keyStreamLife {
			delete(b.keys, id)
		}
	}
	for a, at := range b.rejectedAt {
		if now.Sub(at) > rejectEvery {
			delete(b.rejectedAt, a)
		}
	}
	for a, at := range b.replies {
		if len(at) == 0 || now.Sub(at[len(at)-1]) > time.Second {
			delete(b.replies, a)
		}
	}
	for len(b.warnings) > 0 && now.Sub(b.warnings[0].At) > warningShownFor {
		b.warnings = b.warnings[1:]
	}
	if b.requirePIN && b.pin != "" && !now.Before(b.openUntil) {
		b.closePairing()
	}
	detached := false
	for a, g := range b.games {
		if now.Sub(g.lastSeen) > gameTimeout {
			delete(b.games, a)
			detached = true
			b.log("🎮 %s (pid %d) detached", g.name, g.pid)
		}
	}
	if detached {
		b.wineGamesChanged()
	}
	for s := 0; s < maxSlots; s++ {
		b.updateRumble(s, now)
		if b.rumble[s] != [2]uint16{} {
			if p := b.slots[s]; p != nil && now.Sub(p.rumbleSentAt) >= rumbleRefresh {
				b.sendRumble(s, now)
			}
		}
	}
	if !now.Before(b.nextRefresh) {
		b.nextRefresh = now.Add(padRefresh)
		for s := 0; s < maxSlots; s++ {
			b.pushPad(s, false)
		}
	}
}

// ---- what the menu shows ----

type PhoneInfo struct {
	Slot    int    `json:"slot"`
	Name    string `json:"name"`
	Addr    string `json:"addr"`
	Seconds int    `json:"seconds"`
}

type GameInfo struct {
	Name     string `json:"name"`
	PID      uint32 `json:"pid"`
	Seconds  int    `json:"seconds"`
	Launcher bool   `json:"launcher,omitempty"` // Steam and the like: not a game (launchers.go)
}

func (b *Bridge) Snapshot() ([]PhoneInfo, []GameInfo) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	phones := []PhoneInfo{}
	for _, p := range b.slots {
		if p != nil {
			phones = append(phones, PhoneInfo{p.slot, p.name, p.addr.Addr().Unmap().String(), int(now.Sub(p.since).Seconds())})
		}
	}
	games := []GameInfo{}
	for _, g := range b.games {
		games = append(games, GameInfo{g.name, g.pid, int(now.Sub(g.since).Seconds()), g.launcher})
	}
	sort.Slice(games, func(i, j int) bool { return games[i].Seconds > games[j].Seconds })
	return phones, games
}
