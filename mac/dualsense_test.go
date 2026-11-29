package main

// HaptiPad's own DualSense, byte for byte: the descriptor, the input report, the output report as
// SDL and Linux send it, the feature reports as SDL and Linux read them.

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"
)

func TestTheDescriptorIsTheDumpedOne(t *testing.T) {
	sum := sha256.Sum256(dsReportDescriptor)
	mustf(t, len(dsReportDescriptor) == 273, "descriptor: %d bytes, the dump has 273", len(dsReportDescriptor))
	mustf(t, hex.EncodeToString(sum[:]) == "7587a72ee49550f24da50cbbad203742a0eb9aefbb753c2aaa5bedf8466c0d33",
		"the bytes differ from nondebug's raw dump of a CFI-ZCT1W")
	in, out, feat := dsReportSizes[hidInput], dsReportSizes[hidOutput], dsReportSizes[hidFeature]
	mustf(t, len(in) == 1 && in[dsInputID] == dsInputSize, "input reports %v: SDL reads 64 bytes over USB", in)
	mustf(t, len(out) == 1 && out[dsOutputID] == dsOutputSize, "output reports %v: SDL sends 48 bytes", out)
	for id, size := range map[byte]int{dsFeatureCalibration: 41, dsFeaturePairing: 20, dsFeatureFirmware: 64} {
		mustf(t, feat[id] == size, "feature 0x%02x: %d bytes, Linux expects %d", id, feat[id], size)
	}
	mustf(t, len(feat) == 20, "feature reports %v", feat)
	for id, size := range feat {
		mustf(t, size <= dsFeatureMax, "feature 0x%02x is %d bytes, MaxFeatureReportSize is %d", id, size, dsFeatureMax)
	}
}

func TestHIDReportSizesReadsShortItems(t *testing.T) {
	// a keyboard-like descriptor without report IDs: 8 bits of modifiers, a reserved byte, 6 keys;
	// 5 LED bits and 3 bits of padding out
	desc := []byte{0x05, 0x01, 0x09, 0x06, 0xa1, 0x01, 0x75, 0x01, 0x95, 0x08, 0x81, 0x02, 0x75, 0x08, 0x95, 0x01, 0x81, 0x01,
		0x95, 0x06, 0x81, 0x00, 0x75, 0x01, 0x95, 0x05, 0x91, 0x02, 0x95, 0x03, 0x91, 0x01, 0xc0}
	s := hidReportSizes(desc)
	mustf(t, s[hidInput][0] == 8 && s[hidOutput][0] == 1 && len(s[hidFeature]) == 0, "sizes %v", s)
	mustf(t, len(hidReportSizes([]byte{0x75})[hidInput]) == 0, "a cut item must not panic or count")
}

func TestInputReportAtRest(t *testing.T) {
	r := dsInputReport(Pad{}, 0, 0)
	mustf(t, r[0] == 0x01 && len(r) == 64, "report ID %d, %d bytes", r[0], len(r))
	mustf(t, r[1] == 128 && r[2] == 128 && r[3] == 128 && r[4] == 128, "sticks at rest are 128: % x", r[1:5])
	mustf(t, r[5] == 0 && r[6] == 0, "triggers at rest")
	mustf(t, r[8] == 0x08 && r[9] == 0 && r[10] == 0 && r[11] == 0, "hat centred (8), no buttons: % x", r[8:12])
	mustf(t, r[33] == 0x80 && r[37] == 0x80, "both touch points inactive: %x %x", r[33], r[37])
	mustf(t, le.Uint16(r[16:]) == 0 && le.Uint16(r[18:]) == 0 && le.Uint16(r[20:]) == 0, "gyro still")
	mustf(t, le.Uint16(r[22:]) == 0 && le.Uint16(r[24:]) == 8192 && le.Uint16(r[26:]) == 0, "accel: 1 g on Y")
	mustf(t, r[53] == 0x2a && r[54] == 0x08, "battery full, USB: %x %x", r[53], r[54])
}

func TestInputReportSticksAndTriggers(t *testing.T) {
	r := dsInputReport(Pad{LX: -32768, LY: 32767, RX: 32767, RY: -32768, LT: 200, RT: 1}, 0, 0)
	mustf(t, r[1] == 0 && r[2] == 0, "left stick full left and up: %d %d (Y points down)", r[1], r[2])
	mustf(t, r[3] == 255 && r[4] == 255, "right stick full right and down: %d %d", r[3], r[4])
	mustf(t, r[5] == 200 && r[6] == 1, "triggers %d %d", r[5], r[6])
	mustf(t, r[9]&0x0c == 0x0c, "L2 and R2 are pressed with any pull: %x", r[9])
	r = dsInputReport(Pad{LX: 16384, LY: -16384}, 0, 0)
	mustf(t, r[1] == 192 && r[2] == 192, "half right, half down: %d %d", r[1], r[2])
}

func TestInputReportButtons(t *testing.T) {
	for _, c := range []struct {
		name   string
		xinput uint16
		at     int
		bit    byte
	}{
		{"A ✕", 0x1000, 8, 0x20}, {"B ○", 0x2000, 8, 0x40}, {"X □", 0x4000, 8, 0x10}, {"Y △", 0x8000, 8, 0x80},
		{"LB L1", 0x0100, 9, 0x01}, {"RB R1", 0x0200, 9, 0x02}, {"Back Create", 0x0020, 9, 0x10},
		{"Start Options", 0x0010, 9, 0x20}, {"LS L3", 0x0040, 9, 0x40}, {"RS R3", 0x0080, 9, 0x80},
		{"Guide PS", 0x0400, 10, 0x01},
	} {
		r := dsInputReport(Pad{Buttons: c.xinput}, 0, 0)
		want := [3]byte{0x08} // the hat stays centred
		want[c.at-8] |= c.bit
		mustf(t, [3]byte(r[8:11]) == want, "%s: % x, want % x", c.name, r[8:11], want)
	}
	r := dsInputReport(Pad{Buttons: 0xffff &^ 0x000f}, 0, 0)
	mustf(t, r[10]&0x06 == 0, "the touchpad click and Mute are never pressed: %x", r[10])
}

func TestHatFollowsTheDpad(t *testing.T) {
	const up, down, left, right = 0x0001, 0x0002, 0x0004, 0x0008
	for in, want := range map[uint16]byte{
		0: 8, up: 0, up | right: 1, right: 2, down | right: 3, down: 4, down | left: 5, left: 6, up | left: 7,
		up | down: 8, left | right: 8, up | down | right: 2, up | left | right: 0,
	} {
		mustf(t, dsHat(in) == want, "dpad %04b: hat %d, want %d", in, dsHat(in), want)
		r := dsInputReport(Pad{Buttons: in}, 0, 0)
		mustf(t, r[8]&0x0f == want, "in the report: %x", r[8])
	}
}

func TestInputReportCountersAndClock(t *testing.T) {
	r := dsInputReport(Pad{}, 0x1234_5678, 2*time.Second)
	mustf(t, r[7] == 0x78 && le.Uint32(r[12:]) == 0x1234_5678, "counters %x %x", r[7], le.Uint32(r[12:]))
	mustf(t, le.Uint32(r[28:]) == 6_000_000, "the sensor clock counts thirds of a microsecond: %d", le.Uint32(r[28:]))
}

// sdlEffects is an output report as SDL's HIDAPI_DriverPS5_UpdateEffects builds it for USB:
// 48 bytes, the ID first, DS5EffectsState_t after it.
func sdlEffects(flags0, flags1, flags2, right, left byte) []byte {
	r := make([]byte, 48)
	r[0], r[1], r[2], r[3], r[4], r[39] = 0x02, flags0, flags1, right, left, flags2
	return r
}

func TestOutputReportRumble(t *testing.T) {
	// SDL with firmware 2.24+: improved rumble (valid_flag2 0x04) and "disable audio haptics" (0x02)
	o, ok := parseDSOutput(dsOutputID, sdlEffects(0x02, 0, 0x04, 0x30, 0xc0))
	mustf(t, ok && o.Rumble && o.Heavy == 0xc0 && o.Light == 0x30, "SDL rumble: %+v %v", o, ok)
	// older firmware and Linux: compatible vibration (valid_flag0 0x01)
	o, _ = parseDSOutput(dsOutputID, sdlEffects(0x03, 0, 0, 0x10, 0x20))
	mustf(t, o.Rumble && o.Heavy == 0x20 && o.Light == 0x10, "flag0 rumble: %+v", o)
	// SDL stops rumble with a report that has no flag at all
	o, _ = parseDSOutput(dsOutputID, sdlEffects(0, 0, 0, 0, 0))
	mustf(t, o.Rumble && o.Heavy == 0 && o.Light == 0, "an empty report stops rumble: %+v", o)
	// SDL's first report on starting rumble, and a light bar change: the motors stay as they are
	o, _ = parseDSOutput(dsOutputID, sdlEffects(0x02, 0, 0, 0, 0))
	mustf(t, !o.Rumble, "haptics select alone is not rumble: %+v", o)
	o, _ = parseDSOutput(dsOutputID, sdlEffects(0, 0x04, 0, 0x55, 0x55))
	mustf(t, !o.Rumble, "a light bar report leaves the motors: %+v", o)
}

func TestOutputReportLightsAndTriggers(t *testing.T) {
	r := sdlEffects(0x0c, 0x04|0x10, 0, 0, 0)
	r[44], r[45], r[46], r[47] = 0x15, 0x00, 0x40, 0x10 // player LEDs, then R G B (Linux offsets + 1)
	r[11], r[22] = 0x21, 0x26                           // right and left trigger effect modes
	o, ok := parseDSOutput(dsOutputID, r)
	mustf(t, ok && o.Lightbar && o.R == 0 && o.G == 0x40 && o.B == 0x10, "light bar %+v", o)
	mustf(t, o.PlayerLEDs && o.Players == 0x15, "player LEDs %x", o.Players)
	mustf(t, o.Triggers == 0x0c && o.RightTrigger[0] == 0x21 && o.LeftTrigger[0] == 0x26, "triggers %x %x %x", o.Triggers, o.RightTrigger[0], o.LeftTrigger[0])
}

func TestOutputReportShapes(t *testing.T) {
	full := sdlEffects(0x01, 0, 0, 0x11, 0x22)
	o, ok := parseDSOutput(dsOutputID, full[1:]) // the ID taken off: 47 bytes
	mustf(t, ok && o.Rumble && o.Heavy == 0x22 && o.Light == 0x11, "without the ID byte: %+v", o)
	long := append(append([]byte(nil), full...), make([]byte, 15)...) // Linux sends 63 bytes
	o, ok = parseDSOutput(dsOutputID, long)
	mustf(t, ok && o.Heavy == 0x22, "63 bytes: %+v", o)
	bt := make([]byte, 78) // Bluetooth: ID, seq_tag, tag, then the same fields
	bt[0], bt[2], bt[3], bt[5], bt[6] = 0x31, 0x10, 0x01, 0x33, 0x44
	o, ok = parseDSOutput(dsOutputBTID, bt)
	mustf(t, ok && o.Rumble && o.Heavy == 0x44 && o.Light == 0x33, "Bluetooth report: %+v", o)
	for _, junk := range [][]byte{nil, {0x02}, {0x02, 0x01, 0, 0}} {
		_, ok := parseDSOutput(dsOutputID, junk)
		mustf(t, !ok, "too short: % x", junk)
	}
	_, ok = parseDSOutput(0x05, full)
	mustf(t, !ok, "not an output report of the DualSense")
}

func TestFeatureReportsAsSDLAndLinuxReadThem(t *testing.T) {
	mac := [6]byte{0x02, 0x11, 0x22, 0x33, 0x44, 0x55}
	cal, ok := dsFeature(dsFeatureCalibration, mac)
	mustf(t, ok && len(cal) == 41 && cal[0] == 0x05, "calibration %d bytes", len(cal))
	v := func(i int) int { return int(int16(le.Uint16(cal[i:]))) }
	// SDL HIDAPI_DriverPS5_LoadCalibrationData, Linux dualsense_get_calibration_data
	for i, at := range []int{7, 11, 15} {
		sens := float64((v(19)+v(21))*1024) / float64(v(at)-v(at+2))
		mustf(t, v(1+2*i) == 0 && sens == 64, "gyro axis %d: bias %d, sensitivity %v (64 changes nothing)", i, v(1+2*i), sens)
	}
	for i, at := range []int{23, 27, 31} {
		r2g := v(at) - v(at+2)
		bias, sens := v(at)-r2g/2, 2.0*8192/float64(r2g)
		mustf(t, bias == 0 && sens == 1, "accel axis %d: bias %d, sensitivity %v", i, bias, sens)
	}
	pair, ok := dsFeature(dsFeaturePairing, mac)
	mustf(t, ok && len(pair) == 20 && pair[0] == 0x09, "pairing %d bytes", len(pair))
	mustf(t, [6]byte(pair[1:7]) == [6]byte{0x55, 0x44, 0x33, 0x22, 0x11, 0x02}, "the address goes last byte first: % x", pair[1:7])
	fw, ok := dsFeature(dsFeatureFirmware, mac)
	mustf(t, ok && len(fw) == 64 && fw[0] == 0x20, "firmware %d bytes", len(fw))
	mustf(t, le.Uint16(fw[44:]) >= 0x0224, "SDL needs update version 2.24 for full-strength rumble: %x", le.Uint16(fw[44:]))
	mustf(t, le.Uint32(fw[24:]) == dsHardwareVersion && le.Uint32(fw[28:]) == dsFirmwareVersion, "versions")
	other, ok := dsFeature(0x22, mac)
	mustf(t, ok && len(other) == 64 && other[0] == 0x22 && other[1] == 0, "other declared reports are zeros: %d", len(other))
	_, ok = dsFeature(0x03, mac)
	mustf(t, !ok, "0x03 is not in the descriptor (SDL asks third-party controllers for it, not Sony's)")
}

func TestControllerAddresses(t *testing.T) {
	seed := [16]byte{1, 2, 3}
	seen := map[[6]byte]bool{}
	for slot := range maxSlots {
		m := dsMAC(seed, slot)
		mustf(t, m == dsMAC(seed, slot), "the same every time")
		mustf(t, m[0]&0x03 == 0x02, "locally administered, unicast: %x", m[0])
		mustf(t, !seen[m], "slot %d repeats an address", slot)
		seen[m] = true
		mustf(t, len(dsSerial(m)) == 12, "SDL takes a 12-character serial as the address: %q", dsSerial(m))
	}
	mustf(t, dsMAC([16]byte{9}, 0) != dsMAC(seed, 0), "another install, another address")
	s := dsDeviceSpec(dsMAC(seed, 0))
	mustf(t, s.VendorID == 0x054c && s.ProductID == 0x0ce6 && s.Product == "DualSense Wireless Controller" &&
		s.Manufacturer == "Sony Interactive Entertainment" && s.Transport == "USB" && s.UsagePage == 1 && s.Usage == 5, "spec %+v", s)
}
