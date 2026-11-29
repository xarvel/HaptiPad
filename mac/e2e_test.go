package main

// Phone -> bridge -> the real XInput DLL code, built natively as ../tests/xinput_harness
// (make -C ../wine harness).

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

const (
	errNotConnected = 1167
	errEmpty        = 4306
	vkPadA          = 0x5800
)

type harness struct {
	t   *testing.T
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Reader
}

func startHarness(t *testing.T, gamePort int) *harness {
	path := filepath.Join("..", "tests", "xinput_harness")
	if _, err := os.Stat(path); err != nil {
		t.Skip("build it first: make -C wine harness")
	}
	cmd := exec.Command(path)
	cmd.Env = append(os.Environ(), fmt.Sprintf("HAPTIPAD_PORT=%d", gamePort), "HAPTIPAD_TEST_EXE=Hades.exe")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	h := &harness{t, cmd, in, bufio.NewReader(out)}
	t.Cleanup(h.close)
	return h
}

func (h *harness) call(line string) map[string]int64 {
	h.t.Helper()
	if _, err := fmt.Fprintln(h.in, line); err != nil {
		h.t.Fatal(err)
	}
	s, err := h.out.ReadString('\n')
	if err != nil {
		h.t.Fatalf("%s: %v", line, err)
	}
	var m map[string]int64
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		h.t.Fatalf("%s: %q: %v", line, s, err)
	}
	return m
}

func (h *harness) until(line string, ok func(map[string]int64) bool, timeout time.Duration) map[string]int64 {
	h.t.Helper()
	deadline := time.Now().Add(timeout)
	var last map[string]int64
	for time.Now().Before(deadline) {
		if last = h.call(line); ok(last) {
			return last
		}
		time.Sleep(20 * time.Millisecond)
	}
	h.t.Fatalf("%s: last answer %v", line, last)
	return nil
}

func (h *harness) close() {
	_, _ = fmt.Fprintln(h.in, "quit")
	h.in.Close()
	done := make(chan struct{})
	go func() { _ = h.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		_ = h.cmd.Process.Kill()
		<-done
	}
}

func connected(r map[string]int64) bool { return r["rc"] == 0 }

func TestE2EFullPath(t *testing.T) {
	tb := startTestBridge(t, false)
	ph := newFakePhone(t, tb, testPhoneID, "Test phone")
	dll := startHarness(t, tb.GamePort)

	// no phone yet: no controller, but the DLL attached to the bridge
	mustf(t, dll.call("state 0")["rc"] == errNotConnected, "slot 0 must be empty")
	mustf(t, waitUntil(2*time.Second, func() bool {
		_, games := tb.Snapshot()
		return len(games) == 1 && games[0].Name == "Hades.exe"
	}), "the DLL did not attach")
	mustf(t, ph.connect().Games == 1, "STATUS should count the attached game")

	// buttons, sticks, triggers
	ph.state(Pad{Buttons: 0x1000, RT: 200, LX: 12345, LY: -32768, RY: 32767})
	s := dll.until("state 0", func(r map[string]int64) bool { return connected(r) && r["buttons"] == 0x1000 }, 2*time.Second)
	mustf(t, s["rt"] == 200 && s["lx"] == 12345 && s["ly"] == -32768 && s["ry"] == 32767, "state %v", s)
	packet := s["packet"]

	// the guide button only through XInputGetStateEx
	ph.state(Pad{Buttons: 0x1000 | 0x0400})
	dll.until("stateex 0", func(r map[string]int64) bool { return r["buttons"] == 0x1400 }, 2*time.Second)
	st := dll.call("state 0")
	mustf(t, st["buttons"] == 0x1000 && st["packet"] > packet, "state %v", st)

	// capabilities look like a wired Xbox 360 pad; other slots stay empty
	caps := dll.call("caps 0")
	mustf(t, caps["rc"] == 0 && caps["type"] == 1 && caps["vid"] == 0x045E && caps["pid"] == 0x028E, "caps %v", caps)
	mustf(t, dll.call("state 1")["rc"] == errNotConnected, "slot 1 must be empty")
	mustf(t, dll.call("battery 0 0")["rc"] == 0, "battery")

	// rumble travels back to the phone
	mustf(t, dll.call("vibrate 0 30000 1000")["rc"] == 0, "vibrate")
	mustf(t, ph.recvInner(iRumble, time.Second, rumbleIs(30000, 1000)) != nil, "rumble did not reach the phone")
	dll.call("vibrate 0 0 0")
	mustf(t, ph.recvInner(iRumble, time.Second, rumbleIs(0, 0)) != nil, "rumble did not stop")
}

func TestE2EKeystrokes(t *testing.T) {
	tb := startTestBridge(t, false)
	ph := newFakePhone(t, tb, testPhoneID, "Test phone")
	dll := startHarness(t, tb.GamePort)
	ph.connect()
	ph.state(Pad{})
	dll.until("state 0", connected, 2*time.Second)
	for dll.call("key 255")["rc"] == 0 { // flush anything left over
	}
	ph.state(Pad{Buttons: 0x1000})
	dll.until("state 0", func(r map[string]int64) bool { return connected(r) && r["buttons"] == 0x1000 }, 2*time.Second)
	down := dll.call("key 255")
	mustf(t, down["rc"] == 0 && down["vk"] == vkPadA && down["flags"] == 1 && down["user"] == 0, "key down %v", down)
	mustf(t, dll.call("key 255")["rc"] == errEmpty, "only one key event expected")
	ph.state(Pad{})
	dll.until("state 0", func(r map[string]int64) bool { return connected(r) && r["buttons"] == 0 }, 2*time.Second)
	up := dll.call("key 0")
	mustf(t, up["vk"] == vkPadA && up["flags"] == 2, "key up %v", up)
}

func TestE2EXInputEnableFalseSilencesEverything(t *testing.T) {
	tb := startTestBridge(t, false)
	ph := newFakePhone(t, tb, testPhoneID, "Test phone")
	dll := startHarness(t, tb.GamePort)
	ph.connect()
	ph.state(Pad{Buttons: 0x2000, LT: 255, RT: 255, LX: 1000, LY: 1000, RX: 1000, RY: 1000})
	dll.until("state 0", func(r map[string]int64) bool { return connected(r) && r["buttons"] == 0x2000 }, 2*time.Second)
	dll.call("vibrate 0 50000 50000")
	mustf(t, ph.recvInner(iRumble, time.Second, rumbleIs(50000, 50000)) != nil, "rumble did not reach the phone")
	dll.call("enable 0")
	s := dll.call("state 0")
	mustf(t, s["rc"] == 0 && s["buttons"] == 0 && s["lt"] == 0 && s["lx"] == 0, "disabled state %v", s)
	mustf(t, ph.recvInner(iRumble, time.Second, rumbleIs(0, 0)) != nil, "rumble must stop while disabled")
	dll.call("enable 1")
	mustf(t, dll.call("state 0")["buttons"] == 0x2000, "input must come back")
}

func TestE2EPhoneLeavingDisconnectsTheController(t *testing.T) {
	tb := startTestBridge(t, false)
	ph := newFakePhone(t, tb, testPhoneID, "Test phone")
	dll := startHarness(t, tb.GamePort)
	ph.connect()
	ph.state(Pad{Buttons: 0x1000})
	dll.until("state 0", connected, 2*time.Second)
	ph.bye()
	dll.until("state 0", func(r map[string]int64) bool { return r["rc"] == errNotConnected }, 2*time.Second)
}

func TestE2EBridgeGoneMeansNoController(t *testing.T) {
	tb := startTestBridge(t, false)
	ph := newFakePhone(t, tb, testPhoneID, "Test phone")
	dll := startHarness(t, tb.GamePort)
	ph.connect()
	ph.state(Pad{Buttons: 0x1000})
	dll.until("state 0", connected, 2*time.Second)
	tb.stop()
	dll.until("state 0", func(r map[string]int64) bool { return r["rc"] == errNotConnected }, 3*time.Second)
}
