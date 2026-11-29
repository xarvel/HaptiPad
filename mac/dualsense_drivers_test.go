package main

// HaptiPad's own DualSense as the public drivers read it. The decoders below are ports of what
// those drivers do with the bytes, written from these sources:
//   SDL  https://github.com/libsdl-org/SDL/blob/main/src/joystick/hidapi/SDL_hidapi_ps5.c
//   Linux https://github.com/torvalds/linux/blob/master/drivers/hid/hid-playstation.c

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"testing"
	"time"
)

// sdlState is what SDL's HIDAPI_DriverPS5_HandleStatePacketCommon (SDL_hidapi_ps5.c, the
// function after HandleSimpleStatePacket) makes of a USB report 0x01: data[1:] is PS5StatePacket_t.
type sdlState struct {
	buttons                    map[string]bool
	hat                        string
	lx, ly, rx, ry, ltrig, rtr int
}

func sdlDecode(r []byte) sdlState {
	p := r[1:] // SDL: (PS5StatePacket_t *)&data[1]
	b := p[7:11]
	s := sdlState{buttons: map[string]bool{}}
	hi := b[0] >> 4
	s.buttons["WEST"], s.buttons["SOUTH"], s.buttons["EAST"], s.buttons["NORTH"] = hi&1 != 0, hi&2 != 0, hi&4 != 0, hi&8 != 0
	s.hat = map[byte]string{0: "UP", 1: "RIGHTUP", 2: "RIGHT", 3: "RIGHTDOWN", 4: "DOWN", 5: "LEFTDOWN", 6: "LEFT", 7: "LEFTUP"}[b[0]&0x0f]
	if s.hat == "" {
		s.hat = "CENTERED"
	}
	s.buttons["LEFT_SHOULDER"], s.buttons["RIGHT_SHOULDER"] = b[1]&0x01 != 0, b[1]&0x02 != 0
	s.buttons["BACK"], s.buttons["START"] = b[1]&0x10 != 0, b[1]&0x20 != 0
	s.buttons["LEFT_STICK"], s.buttons["RIGHT_STICK"] = b[1]&0x40 != 0, b[1]&0x80 != 0
	s.buttons["GUIDE"], s.buttons["TOUCHPAD"], s.buttons["MIC"] = b[2]&0x01 != 0, b[2]&0x02 != 0, b[2]&0x04 != 0
	trig := func(v byte, bit byte) int {
		if v == 0 && b[1]&bit != 0 {
			return 32767
		}
		return int(v)*257 - 32768
	}
	s.ltrig, s.rtr = trig(p[4], 0x04), trig(p[5], 0x08)
	ax := func(v byte) int { return int(v)*257 - 32768 }
	s.lx, s.ly, s.rx, s.ry = ax(p[0]), ax(p[1]), ax(p[2]), ax(p[3])
	return s
}

// What the OJD path says about the same Pad: ojdFrame (native.go) as JSON.
type ojdView struct {
	Buttons []string           `json:"buttons"`
	Dpad    []string           `json:"dpad"`
	Axes    map[string]float64 `json:"axes"`
}

func ojdDecode(t *testing.T, p Pad) ojdView {
	var v ojdView
	if err := json.Unmarshal([]byte(ojdFrame(p)), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// The two paths must agree: the same Pad is the same control on the DualSense (as SDL reads it)
// and on OJD's Xbox controller (as native.go writes it).
func TestSDLReadsTheDualSenseAsOJDsControllerIsFed(t *testing.T) {
	ojdToSDL := map[string]string{
		"South": "SOUTH", "East": "EAST", "West": "WEST", "North": "NORTH",
		"LeftShoulder": "LEFT_SHOULDER", "RightShoulder": "RIGHT_SHOULDER",
		"Back": "BACK", "Start": "START", "Guide": "GUIDE",
		"LeftStickClick": "LEFT_STICK", "RightStickClick": "RIGHT_STICK",
	}
	rng := rand.New(rand.NewSource(1))
	pads := []Pad{{}, {LX: -32768, LY: -32768, RX: 32767, RY: 32767}, {LX: 32767, LY: 32767, RX: -32768, RY: -32768},
		{LX: -1, LY: 1, RX: 1, RY: -1}, {LT: 255, RT: 1}, {Buttons: 0xffff}}
	for i := 0; i < 5000; i++ {
		pads = append(pads, Pad{Buttons: uint16(rng.Intn(1 << 16)), LT: uint8(rng.Intn(256)), RT: uint8(rng.Intn(256)),
			LX: int16(rng.Intn(1<<16) - 32768), LY: int16(rng.Intn(1<<16) - 32768), RX: int16(rng.Intn(1<<16) - 32768), RY: int16(rng.Intn(1<<16) - 32768)})
	}
	for _, p := range pads {
		r := dsInputReport(p, 7, time.Second)
		s := sdlDecode(r[:])
		o := ojdDecode(t, p)
		want := map[string]bool{}
		for _, b := range o.Buttons {
			want[ojdToSDL[b]] = true
		}
		for _, name := range ojdToSDL {
			mustf(t, s.buttons[name] == want[name], "pad %+v: %s is %v on the DualSense, %v on OJD", p, name, s.buttons[name], want[name])
		}
		mustf(t, !s.buttons["TOUCHPAD"] && !s.buttons["MIC"], "touchpad/mic never pressed")
		// hat versus OJD's dpad list (OJD gets the raw dpad bits; the DualSense cancels opposites)
		d := map[string]bool{}
		for _, x := range o.Dpad {
			d[x] = true
		}
		up, down := d["DpadUp"] && !d["DpadDown"], d["DpadDown"] && !d["DpadUp"]
		left, right := d["DpadLeft"] && !d["DpadRight"], d["DpadRight"] && !d["DpadLeft"]
		hat := "CENTERED"
		switch {
		case up && right:
			hat = "RIGHTUP"
		case down && right:
			hat = "RIGHTDOWN"
		case down && left:
			hat = "LEFTDOWN"
		case up && left:
			hat = "LEFTUP"
		case up:
			hat = "UP"
		case down:
			hat = "DOWN"
		case left:
			hat = "LEFT"
		case right:
			hat = "RIGHT"
		}
		mustf(t, s.hat == hat, "pad %04x: hat %s, dpad %v", p.Buttons, s.hat, o.Dpad)
		// axes: SDL -32768..32767 (Y down) against OJD -1..1 (Y down): within one byte step
		near := func(name string, sdl int) {
			got := float64(sdl) / 32767
			mustf(t, got-o.Axes[name] < 0.01 && o.Axes[name]-got < 0.01, "pad %+v: %s SDL %d (%.4f), OJD %.4f", p, name, sdl, got, o.Axes[name])
		}
		near("LeftStickX", s.lx)
		near("LeftStickY", s.ly)
		near("RightStickX", s.rx)
		near("RightStickY", s.ry)
		nearT := func(name string, sdl int) {
			got := float64(sdl+32768) / 65535
			mustf(t, got-o.Axes[name] < 0.001 && o.Axes[name]-got < 0.001, "pad %+v: %s SDL %d, OJD %.4f", p, name, sdl, o.Axes[name])
		}
		nearT("LeftTrigger", s.ltrig)
		nearT("RightTrigger", s.rtr)
	}
}

// Linux dualsense_parse_report + dualsense_input_report (hid-playstation.c): status[0] battery,
// status[1] jack bits, touch points, the 1/3 µs sensor clock; SDL PS5StatePacket_t ucBatteryLevel/ucConnectState.
func TestDualSenseStatusTouchAndClockAsLinuxAndSDLReadThem(t *testing.T) {
	r := dsInputReport(Pad{}, 0, 0)
	ds := r[1:] // Linux: (struct dualsense_input_report *)&data[1]
	status0, status1 := ds[52], ds[53]
	mustf(t, status0>>4 == 2, "Linux charging_status 0x2 = FULL (capacity 100): %x", status0)
	mustf(t, status1&0x03 == 0, "no headphone, no mic (DS_STATUS1_JACK_DETECT): %x", status1)
	mustf(t, status1&0x04 == 0, "DS_STATUS1_MIC_MUTE off: %x", status1)
	mustf(t, ds[32]&0x80 != 0 && ds[36]&0x80 != 0, "both touch points inactive (DS_TOUCH_POINT_INACTIVE)")
	mustf(t, status1 == 0x08, "SDL ucConnectState 0x08 = USB")
	// SDL's 32-bit tick delta (HandleStatePacketCommon) across the wrap at 2^32 ticks (~1431.66 s)
	var last uint32
	var ticks uint64
	prev := 1431*time.Second + 600*time.Millisecond
	{
		rr := dsInputReport(Pad{}, 0, prev)
		last = le.Uint32(rr[28:])
	}
	for _, d := range []time.Duration{prev + 8*time.Millisecond, prev + 16*time.Millisecond, prev + 70*time.Millisecond, prev + 200*time.Millisecond} {
		rr := dsInputReport(Pad{}, 0, d)
		tick := le.Uint32(rr[28:])
		var delta uint32
		if last < tick {
			delta = tick - last
		} else {
			delta = ^uint32(0) - last + tick + 1
		}
		last = tick
		ticks += uint64(delta)
	}
	got := time.Duration(ticks * 1000 / 3)
	mustf(t, got > 199*time.Millisecond && got < 201*time.Millisecond, "SDL sees %v across the wrap, want 200ms", got)
}

// SDL InitDevice: the 12-character serial is turned into "xx-xx-xx-xx-xx-xx", then feature 0x09
// overwrites it with data[6..1] "%.2x"; Linux dualsense_get_mac_address copies buf[1..6] and prints
// it %pMR (reversed). All three must name the same address.
func TestDualSenseSerialAndPairingReportAgree(t *testing.T) {
	for slot := range maxSlots {
		mac := dsMAC([16]byte{0xde, 0xad, byte(slot)}, slot)
		s := dsDeviceSpec(mac).Serial
		mustf(t, len(s) == 12, "serial %q", s)
		fromSerial := ""
		for i := 0; i < 12; i += 2 {
			if i > 0 {
				fromSerial += "-"
			}
			fromSerial += s[i : i+2]
		}
		d, ok := dsFeature(dsFeaturePairing, mac)
		mustf(t, ok, "0x09")
		fromFeature := fmt.Sprintf("%.2x-%.2x-%.2x-%.2x-%.2x-%.2x", d[6], d[5], d[4], d[3], d[2], d[1])
		mustf(t, fromSerial == fromFeature, "slot %d: serial %s, feature 0x09 %s", slot, fromSerial, fromFeature)
		linux := fmt.Sprintf("%02x:%02x:%02x:%02x:%02x:%02x", d[6], d[5], d[4], d[3], d[2], d[1]) // %pMR of buf[1..6]
		mustf(t, linux[:2] == fmt.Sprintf("%02x", mac[0]) && mac[0]&0x03 == 0x02, "the first printed octet carries U/L=1, I/G=0: %s", linux)
	}
}

// SDL UpdateEffects for the whole life of a rumble on firmware 2.24 (enhanced_rumble), with an
// LED update in the middle (SetDevicePlayerIndex), then the stop: the motors follow.
func TestSDLRumbleLifecycleOnTheDualSense(t *testing.T) {
	type step struct {
		r            []byte
		rumble       bool
		heavy, light uint8
	}
	led := sdlEffects(0, 0x04|0x10, 0, 0, 0)
	ledWhileRumbling := sdlEffects(0x02, 0x04|0x10, 0x04, 0x40, 0x80)
	for i, s := range []step{
		{sdlEffects(0, 0, 0, 0, 0), true, 0, 0},                   // SetEnhancedMode: UpdateEffects(ctx, 0)
		{led, false, 0, 0},                                        // LED + pad lights
		{sdlEffects(0x02, 0, 0, 0, 0), false, 0, 0},               // RumbleStart
		{sdlEffects(0x02, 0, 0x04, 0x40, 0x80), true, 0x80, 0x40}, // low 0x80xx, high 0x40xx
		{ledWhileRumbling, true, 0x80, 0x40},
		{sdlEffects(0, 0, 0, 0, 0), true, 0, 0}, // stop
	} {
		o, ok := parseDSOutput(dsOutputID, s.r)
		mustf(t, ok && o.Rumble == s.rumble && (!o.Rumble || o.Heavy == s.heavy && o.Light == s.light), "step %d: %+v", i, o)
	}
}

// hidReportSizes follows Push (0xA4) and Pop (0xB4), so a descriptor that saves Report Size/Count/ID
// on the stack gets the right sizes. HID 1.11 §6.2.2.7 (Global items): Push "places a copy of the
// global item state table on the stack", Pop "replaces the item state table with the top structure
// from the stack". The DualSense descriptor itself has no Push/Pop.
func TestHIDReportSizesKnowPushAndPop(t *testing.T) {
	desc := []byte{
		0x05, 0x01, 0x09, 0x05, 0xa1, 0x01,
		0x85, 0x01, 0x75, 0x08, 0x95, 0x02, // ID 1, 8 bits × 2
		0xa4,                   // Push
		0x75, 0x01, 0x95, 0x08, // 1 bit × 8
		0x81, 0x02, // input: 8 bits
		0xb4,       // Pop: back to 8 bits × 2
		0x81, 0x02, // input: 16 bits
		0xc0,
	}
	s := hidReportSizes(desc)
	mustf(t, s[hidInput][1] == 1+3, "report 1: %d bytes with its ID, HID says 1+1+2 = 4", s[hidInput][1])
}

// With id 0 (the system did not say which report), a 47-byte USB report without its ID whose
// valid_flag0 is 0x31 (COMPATIBLE_VIBRATION | headphone volume 0x10 | speaker volume 0x20 — SDL
// DS5EffectsState_t ucHeadphoneVolume/ucSpeakerVolume, Linux DS_OUTPUT_VALID_FLAG0_SPEAKER_VOLUME_ENABLE
// BIT(5)) is still a USB report, not the Bluetooth report 0x31 (whose fields sit 3 bytes later).
func TestAUSBOutputReportWithoutItsIDIsNotBluetooth(t *testing.T) {
	r := sdlEffects(0x31, 0, 0, 0x11, 0x22)[1:] // 47 bytes, no ID
	o, ok := parseDSOutput(0, r)
	mustf(t, ok && o.Rumble && o.Heavy == 0x22 && o.Light == 0x11, "47-byte USB report taken as Bluetooth: %+v", o)
}
