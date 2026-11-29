package main

// HaptiPad's own virtual DualSense, byte for byte: what the controller is, the reports it sends
// and the reports it understands. Pure data and pure functions, tested anywhere; virtualpad.go
// runs one device per player and virtualhid_darwin.go hands them to macOS.
//
// Every offset is a fact from public sources, cited where it is used. No code was taken from them:
//   - SDL, src/joystick/hidapi/SDL_hidapi_ps5.c (zlib): report layouts, which feature reports SDL
//     reads, the output report it sends; SDL test/testcontroller.c: the trigger-effect bits.
//   - Linux, drivers/hid/hid-playstation.c (GPL-2.0, facts only): the same layouts, the feature
//     report sizes, the names of the output flags.
//   - github.com/nondebug/dualsense: a raw dump of a CFI-ZCT1W's USB report descriptor (273
//     bytes) and its lsusb output.
//   - hid-tools, hidtools/device/sony_gamepad.py (GPL-2.0, facts only): feature reports dumped
//     from a real controller.
//
// Mac: SDL's and Linux's drivers are public, Apple's GameController driver is not. Everything here
// is what SDL and Linux read and send; what GameController reads and sends only a real Mac shows.
// HaptiPad logs each feature report the system asks for and the first output report it sends.

import (
	"crypto/sha256"
	"encoding/hex"
	"time"
)

const (
	dsVendorID      = 0x054C // Sony
	dsProductID     = 0x0CE6 // DualSense Wireless Controller
	dsVersionNumber = 0x0100 // bcdDevice 1.00 (nondebug's lsusb dump)
	dsProductName   = "DualSense Wireless Controller"
	dsManufacturer  = "Sony Interactive Entertainment"

	dsInputID      = 0x01 // the USB input report
	dsInputSize    = 64   // with its ID byte (SDL: 64 bytes over USB; Linux DS_INPUT_REPORT_USB_SIZE)
	dsOutputID     = 0x02 // the USB output report: 47 bytes after the ID (descriptor; SDL sends 48)
	dsOutputSize   = 48
	dsOutputBTID   = 0x31 // the Bluetooth output report: 2 more header bytes before the same fields
	dsOutputBTSize = 78   // with its ID (Linux DS_OUTPUT_REPORT_BT_SIZE)
	dsFeatureMax   = 64

	dsFeatureCalibration = 0x05 // SDL and Linux read it for the motion sensors
	dsFeaturePairing     = 0x09 // the Bluetooth address; SDL takes it as the serial number
	dsFeatureFirmware    = 0x20 // versions; SDL and Linux pick the rumble method by it

	dsAccelPerG     = 8192 // Linux DS_ACC_RES_PER_G, SDL ACCEL_RES_PER_G
	dsTouchInactive = 0x80 // a touch point with bit 7 set is not touched (Linux DS_TOUCH_POINT_INACTIVE)

	// The firmware the controller says it has. SDL sends rumble at full strength with the newer
	// flag (valid_flag2 bit 2) from update version 2.24, Linux from 2.21; older ones get the first
	// flag and, from SDL, half the strength.
	dsUpdateVersion   = 0x0224
	dsHardwareVersion = 0x00000313 // as in hid-tools' dump of a real controller
	dsFirmwareVersion = 0x01000224 // only Linux shows it (sysfs); SDL does not read it
)

// dsReportDescriptor is the USB HID report descriptor of a DualSense (CFI-ZCT1W), the 273 bytes of
// nondebug's raw dump. hid-tools' copy (257 bytes) lacks feature reports 0xF4 and 0xF5 and has
// other vendor usages for reports 5 and 8; vendor usages mean nothing to the HID layer.
var dsReportDescriptor = []byte{
	0x05, 0x01, 0x09, 0x05, 0xa1, 0x01, // Usage Page (Generic Desktop), Usage (Game Pad), Collection (Application)
	// input report 1: X Y Z Rz Rx Ry (left stick, right stick, L2, R2), one vendor byte (a counter),
	// the hat, 15 buttons, 13 vendor bits, 52 vendor bytes: 63 bytes after the ID
	0x85, 0x01,
	0x09, 0x30, 0x09, 0x31, 0x09, 0x32, 0x09, 0x35, 0x09, 0x33, 0x09, 0x34,
	0x15, 0x00, 0x26, 0xff, 0x00, 0x75, 0x08, 0x95, 0x06, 0x81, 0x02,
	0x06, 0x00, 0xff, 0x09, 0x20, 0x95, 0x01, 0x81, 0x02,
	0x05, 0x01, 0x09, 0x39, 0x15, 0x00, 0x25, 0x07, 0x35, 0x00, 0x46, 0x3b, 0x01,
	0x65, 0x14, 0x75, 0x04, 0x95, 0x01, 0x81, 0x42, 0x65, 0x00, // the hat: 0–7, anything else is centred (Null)
	0x05, 0x09, 0x19, 0x01, 0x29, 0x0f, 0x15, 0x00, 0x25, 0x01, 0x75, 0x01, 0x95, 0x0f, 0x81, 0x02,
	0x06, 0x00, 0xff, 0x09, 0x21, 0x95, 0x0d, 0x81, 0x02,
	0x06, 0x00, 0xff, 0x09, 0x22, 0x15, 0x00, 0x26, 0xff, 0x00, 0x75, 0x08, 0x95, 0x34, 0x81, 0x02,
	// output report 2: 47 bytes
	0x85, 0x02, 0x09, 0x23, 0x95, 0x2f, 0x91, 0x02,
	// feature reports: ID, vendor usage, size in bytes
	0x85, 0x05, 0x09, 0x33, 0x95, 0x28, 0xb1, 0x02,
	0x85, 0x08, 0x09, 0x34, 0x95, 0x2f, 0xb1, 0x02,
	0x85, 0x09, 0x09, 0x24, 0x95, 0x13, 0xb1, 0x02,
	0x85, 0x0a, 0x09, 0x25, 0x95, 0x1a, 0xb1, 0x02,
	0x85, 0x20, 0x09, 0x26, 0x95, 0x3f, 0xb1, 0x02,
	0x85, 0x21, 0x09, 0x27, 0x95, 0x04, 0xb1, 0x02,
	0x85, 0x22, 0x09, 0x40, 0x95, 0x3f, 0xb1, 0x02,
	0x85, 0x80, 0x09, 0x28, 0x95, 0x3f, 0xb1, 0x02,
	0x85, 0x81, 0x09, 0x29, 0x95, 0x3f, 0xb1, 0x02,
	0x85, 0x82, 0x09, 0x2a, 0x95, 0x09, 0xb1, 0x02,
	0x85, 0x83, 0x09, 0x2b, 0x95, 0x3f, 0xb1, 0x02,
	0x85, 0x84, 0x09, 0x2c, 0x95, 0x3f, 0xb1, 0x02,
	0x85, 0x85, 0x09, 0x2d, 0x95, 0x02, 0xb1, 0x02,
	0x85, 0xa0, 0x09, 0x2e, 0x95, 0x01, 0xb1, 0x02,
	0x85, 0xe0, 0x09, 0x2f, 0x95, 0x3f, 0xb1, 0x02,
	0x85, 0xf0, 0x09, 0x30, 0x95, 0x3f, 0xb1, 0x02,
	0x85, 0xf1, 0x09, 0x31, 0x95, 0x3f, 0xb1, 0x02,
	0x85, 0xf2, 0x09, 0x32, 0x95, 0x0f, 0xb1, 0x02,
	0x85, 0xf4, 0x09, 0x35, 0x95, 0x3f, 0xb1, 0x02,
	0x85, 0xf5, 0x09, 0x36, 0x95, 0x03, 0xb1, 0x02,
	0xc0, // End Collection
}

// dsReportSizes: every report of the descriptor, in bytes with its ID byte, by type and ID.
var dsReportSizes = hidReportSizes(dsReportDescriptor)

// hidReportSizes adds up the reports a descriptor declares: bytes with the ID byte, by type and
// ID. It understands what HID descriptors are made of (short items, Report Size/Count/ID and the
// Input/Output/Feature items, Push and Pop of those globals), enough for the DualSense's.
func hidReportSizes(desc []byte) map[hidReportType]map[byte]int {
	bits := map[hidReportType]map[byte]int{hidInput: {}, hidOutput: {}, hidFeature: {}}
	var size, count uint32
	var id byte
	type globals struct {
		size, count uint32
		id          byte
	}
	var pushed []globals
	for i := 0; i < len(desc); {
		prefix := desc[i]
		if prefix == 0xfe { // a long item: never in game controllers, skipped
			if i+1 >= len(desc) {
				break
			}
			i += 3 + int(desc[i+1])
			continue
		}
		n := [4]int{0, 1, 2, 4}[prefix&3]
		if i+1+n > len(desc) {
			break
		}
		var v uint32
		for k := 0; k < n; k++ {
			v |= uint32(desc[i+1+k]) << (8 * k)
		}
		switch prefix &^ 3 {
		case 0x74:
			size = v
		case 0x94:
			count = v
		case 0x84:
			id = byte(v)
		case 0xa4: // Push (HID 1.11 §6.2.2.7): the globals are kept...
			pushed = append(pushed, globals{size, count, id})
		case 0xb4: // ...and Pop brings them back; a Pop with nothing kept changes nothing
			if n := len(pushed); n > 0 {
				size, count, id = pushed[n-1].size, pushed[n-1].count, pushed[n-1].id
				pushed = pushed[:n-1]
			}
		case 0x80:
			bits[hidInput][id] += int(size * count)
		case 0x90:
			bits[hidOutput][id] += int(size * count)
		case 0xb0:
			bits[hidFeature][id] += int(size * count)
		}
		i += 1 + n
	}
	out := map[hidReportType]map[byte]int{}
	for typ, m := range bits {
		out[typ] = map[byte]int{}
		for rid, b := range m {
			bytes := (b + 7) / 8
			if rid != 0 {
				bytes++
			}
			out[typ][rid] = bytes
		}
	}
	return out
}

// ---- input report 0x01 ----

// The XInput buttons and where the DualSense has them: the byte of the USB input report (with its
// ID byte) and the bit. Bytes 8–10 are buttons[0..2] of Linux's dualsense_input_report
// (DS_BUTTONS0_*, DS_BUTTONS1_*, DS_BUTTONS2_*), rgucButtonsAndHat in SDL.
//
// Back is Create. The phone sends Back for both its Create button and a click on its touchpad,
// and games read "View/Back" from Create: GameController's extended profile has Create as
// buttonOptions and SDL makes it BACK, while the touchpad click reaches only games that know the
// DualSense itself. The touchpad gets its own bit once the protocol tells the two apart.
var dsButtons = []struct {
	xinput uint16
	at     int
	bit    byte
}{
	{0x4000, 8, 0x10},  // X → □ square
	{0x1000, 8, 0x20},  // A → ✕ cross
	{0x2000, 8, 0x40},  // B → ○ circle
	{0x8000, 8, 0x80},  // Y → △ triangle
	{0x0100, 9, 0x01},  // LB → L1
	{0x0200, 9, 0x02},  // RB → R1
	{0x0020, 9, 0x10},  // Back → Create
	{0x0010, 9, 0x20},  // Start → Options
	{0x0040, 9, 0x40},  // left stick click → L3
	{0x0080, 9, 0x80},  // right stick click → R3
	{0x0400, 10, 0x01}, // Guide → PS
	// 9 0x04 / 0x08 are L2 / R2 pressed (below), 10 0x02 the touchpad click, 10 0x04 Mute: never
}

// dsHat is the D-pad as the hat switch: 0 is up, then clockwise in eighths, 8 is centred
// (the values SDL and Linux map; the descriptor's Null state covers 8). Opposite directions
// cancel out.
func dsHat(buttons uint16) byte {
	up, down := buttons&0x0001 != 0, buttons&0x0002 != 0
	left, right := buttons&0x0004 != 0, buttons&0x0008 != 0
	if up && down {
		up, down = false, false
	}
	if left && right {
		left, right = false, false
	}
	switch {
	case up && right:
		return 1
	case down && right:
		return 3
	case down && left:
		return 5
	case up && left:
		return 7
	case up:
		return 0
	case right:
		return 2
	case down:
		return 4
	case left:
		return 6
	}
	return 8
}

// dsAxis turns an XInput stick value (-32768…32767) into the DualSense's 0…255, 128 at rest.
// flip turns XInput's +Y (up) into the DualSense's 0 (up).
func dsAxis(v int16, flip bool) byte {
	x := int(v) + 32768
	if flip {
		x = 32768 - int(v)
	}
	return byte(min(x>>8, 255))
}

// dsInputReport is the 64-byte USB input report 0x01 for a pad. counter goes up by one with each
// report; since is how long the device has been up, its sensor clock. Offsets are with the ID
// byte, one more than in SDL's PS5StatePacket_t and Linux's dualsense_input_report.
func dsInputReport(p Pad, counter uint32, since time.Duration) [dsInputSize]byte {
	var r [dsInputSize]byte
	r[0] = dsInputID
	r[1], r[2] = dsAxis(p.LX, false), dsAxis(p.LY, true) // left stick X, Y
	r[3], r[4] = dsAxis(p.RX, false), dsAxis(p.RY, true) // right stick X, Y
	r[5], r[6] = p.LT, p.RT                              // L2, R2: how far they are pulled
	r[7] = byte(counter)                                 // seq_number (Linux), ucCounter (SDL)
	r[8] = dsHat(p.Buttons)
	for _, b := range dsButtons {
		if p.Buttons&b.xinput != 0 {
			r[b.at] |= b.bit
		}
	}
	if p.LT > 0 {
		r[9] |= 0x04 // L2 pressed: with any pull, like the analog value
	}
	if p.RT > 0 {
		r[9] |= 0x08
	}
	le.PutUint32(r[12:], counter) // 12–15: a 32-bit sequence (SDL rgucPacketSequence; Linux: reserved)
	// 16–21: gyro X Y Z, 0: the controller does not turn
	le.PutUint16(r[24:], dsAccelPerG)                        // 22–27: accel X Y Z: 1 g on Y, lying still face up (SDL's axes; not checked on a real one)
	le.PutUint32(r[28:], uint32(since.Nanoseconds()*3/1000)) // 28–31: sensor clock in 1/3 µs (SDL, Linux)
	r[33] = dsTouchInactive                                  // 33–36: touch point 1
	r[37] = dsTouchInactive                                  // 37–40: touch point 2
	r[53] = 0x2a                                             // battery: charging done (2 << 4), level 10 (Linux DS_STATUS0_*)
	r[54] = 0x08                                             // connected over USB (SDL ucConnectState); no headset
	return r
}

// ---- output report 0x02 ----

// dsOutput is what one output report from the system asks of the controller. Field offsets are in
// the 47 bytes after the ID (Linux dualsense_output_report_common, SDL DS5EffectsState_t).
type dsOutput struct {
	Flags        [3]byte // valid_flag0, valid_flag1, valid_flag2 (bytes 0, 1, 38)
	Rumble       bool    // the report sets the motors
	Heavy, Light uint8   // motor_left (low frequency, byte 3) and motor_right (high frequency, byte 2)
	Lightbar     bool
	R, G, B      uint8 // bytes 44–46
	PlayerLEDs   bool
	Players      uint8 // byte 43: bits 0–4 the five player LEDs, 0x20 without fading (SDL)
	Triggers     byte  // valid_flag0 0x04 / 0x08: the right / left trigger effect is in the report
	RightTrigger [11]byte
	LeftTrigger  [11]byte // bytes 10–20 and 21–31: adaptive trigger effects, parsed and not used
}

// parseDSOutput reads an output report as macOS hands it over: report 0x02 with its ID byte first
// (what hidapi and HID-class drivers send), the same without the ID (47 bytes), or the Bluetooth
// report 0x31, whose fields start 3 bytes in (Linux dualsense_output_report_bt: ID, seq_tag, tag).
// With no ID from the system, a first byte 0x31 means Bluetooth only in a report as long as the
// Bluetooth one: in a USB report without its ID 0x31 is valid_flag0 (rumble and speaker volume).
//
// Rumble: the motors count when valid_flag0 bit 0 or valid_flag2 bit 2 is set (Linux
// DS_OUTPUT_VALID_FLAG0_COMPATIBLE_VIBRATION, DS_OUTPUT_VALID_FLAG2_COMPATIBLE_VIBRATION2), the way
// Linux and SDL start and change rumble. A report with no flag at all stops it: that is how SDL
// stops rumble ("leaving emulated rumble bits off"). A report with other flags only (the light
// bar, say) leaves the motors as they are.
func parseDSOutput(id byte, report []byte) (dsOutput, bool) {
	var c []byte
	switch {
	case id == dsOutputBTID || (id == 0 && len(report) >= dsOutputBTSize && report[0] == dsOutputBTID):
		if len(report) > 0 && report[0] == dsOutputBTID {
			report = report[1:]
		}
		if len(report) < 2 {
			return dsOutput{}, false
		}
		c = report[2:]
	case id == dsOutputID || id == 0:
		if len(report) != dsOutputSize-1 && len(report) > 0 && report[0] == dsOutputID {
			report = report[1:]
		}
		c = report
	default:
		return dsOutput{}, false
	}
	if len(c) < 4 {
		return dsOutput{}, false
	}
	var o dsOutput
	o.Flags[0], o.Flags[1] = c[0], c[1]
	if len(c) > 38 {
		o.Flags[2] = c[38]
	}
	switch {
	case o.Flags[0]&0x01 != 0 || o.Flags[2]&0x04 != 0:
		o.Rumble, o.Light, o.Heavy = true, c[2], c[3]
	case o.Flags == [3]byte{}:
		o.Rumble = true
	}
	if o.Flags[1]&0x04 != 0 && len(c) >= 47 { // DS_OUTPUT_VALID_FLAG1_LIGHTBAR_CONTROL_ENABLE
		o.Lightbar, o.R, o.G, o.B = true, c[44], c[45], c[46]
	}
	if o.Flags[1]&0x10 != 0 && len(c) >= 44 { // DS_OUTPUT_VALID_FLAG1_PLAYER_INDICATOR_CONTROL_ENABLE
		o.PlayerLEDs, o.Players = true, c[43]
	}
	if len(c) >= 32 { // SDL testcontroller: valid_flag0 0x04 | 0x08 "modify right and left trigger effect"
		o.Triggers = o.Flags[0] & 0x0c
		copy(o.RightTrigger[:], c[10:21])
		copy(o.LeftTrigger[:], c[21:32])
	}
	return o, true
}

// ---- feature reports ----

// dsFeature is feature report id as the controller answers GET_REPORT, ID byte first; false for an
// ID the descriptor does not have. The three that SDL and Linux read carry data; the others are
// zeros of the right size, so a driver that asks gets an answer.
func dsFeature(id byte, mac [6]byte) ([]byte, bool) {
	size, ok := dsReportSizes[hidFeature][id]
	if !ok {
		return nil, false
	}
	r := make([]byte, size)
	r[0] = id
	switch id {
	case dsFeatureCalibration:
		// Calibration that changes nothing: SDL (LoadCalibrationData) and Linux
		// (dualsense_get_calibration_data) read these 17 values at bytes 1–34 and turn raw gyro
		// into raw/16 °/s, raw accel into raw/8192 g, the scale they use without calibration.
		for i, v := range []int16{
			0, 0, 0, // gyro pitch, yaw, roll bias
			8640, -8640, 8640, -8640, 8640, -8640, // gyro pitch, yaw, roll: plus, minus
			540, 540, // gyro speed plus, minus (°/s): (540+540)·1024/17280 = 64
			8192, -8192, 8192, -8192, 8192, -8192, // accel X, Y, Z: plus, minus (±1 g)
		} {
			le.PutUint16(r[1+2*i:], uint16(v))
		}
	case dsFeaturePairing:
		for i := range 6 { // bytes 1–6: the address, last byte first (SDL, Linux)
			r[1+i] = mac[5-i]
		}
	case dsFeatureFirmware:
		copy(r[1:12], "Nov 28 2026")            // build date and time as text, like a real
		copy(r[12:20], "00:00:00")              // controller's (hid-tools' dump)
		le.PutUint32(r[24:], dsHardwareVersion) // Linux hw_version
		le.PutUint32(r[28:], dsFirmwareVersion) // Linux fw_version
		le.PutUint16(r[44:], dsUpdateVersion)   // Linux update_version, SDL firmware_version
	}
	return r, true
}

// dsMAC is the Bluetooth-like address of one player's controller: the same for this install and
// slot every time, different between slots and installs, and locally administered, so it is never
// a real controller's.
func dsMAC(seed [16]byte, slot int) [6]byte {
	h := sha256.Sum256(append(append([]byte("HaptiPad virtual DualSense "), seed[:]...), byte(slot)))
	var m [6]byte
	copy(m[:], h[:6])
	m[0] = m[0]&^0x01 | 0x02
	return m
}

// dsSerial is the address as 12 hex digits: SDL takes a 12-character serial number as the address.
func dsSerial(mac [6]byte) string { return hex.EncodeToString(mac[:]) }

// dsDeviceSpec is how one player's controller shows itself to macOS.
func dsDeviceSpec(mac [6]byte) hidDeviceSpec {
	return hidDeviceSpec{
		VendorID: dsVendorID, ProductID: dsProductID, Version: dsVersionNumber,
		Product: dsProductName, Manufacturer: dsManufacturer, Serial: dsSerial(mac),
		Transport: "USB", Descriptor: dsReportDescriptor, UsagePage: 0x01, Usage: 0x05,
		MaxInput: dsInputSize, MaxOutput: dsOutputSize, MaxFeature: dsFeatureMax,
	}
}
