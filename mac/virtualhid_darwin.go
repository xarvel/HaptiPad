//go:build darwin

package main

// Virtual HID devices through IOKit's IOHIDUserDevice, called through purego (no cgo, so the
// universal app still builds anywhere). The kernel makes them only for a process with the
// entitlement com.apple.developer.hid.virtual.device (IOHIDFamily, IOHIDResourceUserClient.cpp);
// Ready checks it first with Security.framework, and without it nothing here is ever called.
//
// The calls and their order follow Apple's headers and IOKitUser's IOHIDUserDevice.c: create
// with IOHIDUserDeviceOptionsCreateOnActivate (the kernel device appears only on activation, once
// the callbacks are in place), register the callbacks, set a dispatch queue, set a cancel handler,
// activate; cancel, and release in the cancel handler.
//
// "Mac:" marks what only a real Mac can confirm.

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

const (
	hidVirtualEntitlement = "com.apple.developer.hid.virtual.device"
	hidCreateOnActivate   = 1 << 0 // IOHIDUserDeviceOptionsCreateOnActivate (kIOHIDUserDeviceCreateOptionStartWhenScheduled)

	ioReturnSuccess       = 0
	ioReturnNotPrivileged = 0xe00002c1
	ioReturnUnsupported   = 0xe00002c7
	ioReturnNotPermitted  = 0xe00002e2

	cfStringEncodingUTF8 = 0x08000100
	cfNumberSInt32Type   = 3

	hidRequestListenEvent = 1 // kIOHIDRequestTypeListenEvent: Input Monitoring
	hidAccessGranted      = 0 // kIOHIDAccessTypeGranted
)

func newHIDSystem() hidSystem { return &macHID{} }

type macHID struct {
	once  sync.Once
	ready bool
	why   string

	// CoreFoundation
	cfRelease          func(ref uintptr)
	cfStringCreate     func(alloc uintptr, s string, encoding uint32) uintptr
	cfNumberCreate     func(alloc uintptr, typ int, value unsafe.Pointer) uintptr
	cfDataCreate       func(alloc uintptr, bytes *byte, n int) uintptr
	cfDictCreate       func(alloc uintptr, capacity int, keyCallbacks, valueCallbacks uintptr) uintptr
	cfDictSet          func(dict, key, value uintptr)
	cfGetTypeID        func(ref uintptr) uintptr
	cfBooleanGetTypeID func() uintptr
	cfBooleanGetValue  func(ref uintptr) bool
	keyCallbacks       uintptr
	valueCallbacks     uintptr
	// Security
	secTaskCreateFromSelf func(alloc uintptr) uintptr
	secTaskCopyValue      func(task, entitlement uintptr, err unsafe.Pointer) uintptr
	// IOKit
	create           func(alloc, properties uintptr, options uint32) uintptr
	registerGet      func(device, callback, refcon uintptr)
	registerGetLen   func(device, callback, refcon uintptr) // nil where IOKit lacks it
	registerSet      func(device, callback, refcon uintptr)
	setQueue         func(device, queue uintptr)
	setCancelHandler func(device uintptr, handler objc.Block) // nil where IOKit lacks it
	activate         func(device uintptr)
	cancel           func(device uintptr)
	handleReport     func(device uintptr, timestamp uint64, report *byte, n int) uint32
	checkAccess      func(request uint32) uint32
	requestAccess    func(request uint32) bool
	// libSystem
	queueCreate     func(label *byte, attr uintptr) uintptr
	dispatchRelease func(object uintptr)
	machTime        func() uint64
}

// hidQueueLabel names the devices' dispatch queues; it lives as long as the process, whether or
// not libdispatch copies it.
var hidQueueLabel = []byte("me.xarvel.haptipad.dualsense\x00")

// Ready loads what it needs once and checks the entitlement.
func (h *macHID) Ready() (bool, string) {
	h.once.Do(func() {
		if err := h.load(); err != nil {
			h.why = "IOKit: " + err.Error()
			return
		}
		if !h.entitled() {
			h.why = "no HID Virtual Device entitlement"
			return
		}
		hidCallbacksOnce.Do(makeHIDCallbacks)
		h.ready = true
	})
	return h.ready, h.why
}

func (h *macHID) load() (err error) {
	defer func() { // RegisterLibFunc panics when a symbol is missing
		if r := recover(); r != nil {
			err = fmt.Errorf("%v", r)
		}
	}()
	open := func(path string) uintptr {
		lib, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			panic(err)
		}
		return lib
	}
	sym := func(lib uintptr, name string) uintptr {
		p, err := purego.Dlsym(lib, name)
		if err != nil {
			panic(err)
		}
		return p
	}
	cf := open("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation")
	sec := open("/System/Library/Frameworks/Security.framework/Security")
	iokit := open("/System/Library/Frameworks/IOKit.framework/IOKit")
	system := open("/usr/lib/libSystem.B.dylib")
	purego.RegisterLibFunc(&h.cfRelease, cf, "CFRelease")
	purego.RegisterLibFunc(&h.cfStringCreate, cf, "CFStringCreateWithCString")
	purego.RegisterLibFunc(&h.cfNumberCreate, cf, "CFNumberCreate")
	purego.RegisterLibFunc(&h.cfDataCreate, cf, "CFDataCreate")
	purego.RegisterLibFunc(&h.cfDictCreate, cf, "CFDictionaryCreateMutable")
	purego.RegisterLibFunc(&h.cfDictSet, cf, "CFDictionarySetValue")
	purego.RegisterLibFunc(&h.cfGetTypeID, cf, "CFGetTypeID")
	purego.RegisterLibFunc(&h.cfBooleanGetTypeID, cf, "CFBooleanGetTypeID")
	purego.RegisterLibFunc(&h.cfBooleanGetValue, cf, "CFBooleanGetValue")
	h.keyCallbacks = sym(cf, "kCFTypeDictionaryKeyCallBacks") // structs: CF wants their address
	h.valueCallbacks = sym(cf, "kCFTypeDictionaryValueCallBacks")
	purego.RegisterLibFunc(&h.secTaskCreateFromSelf, sec, "SecTaskCreateFromSelf")
	purego.RegisterLibFunc(&h.secTaskCopyValue, sec, "SecTaskCopyValueForEntitlement")
	purego.RegisterLibFunc(&h.create, iokit, "IOHIDUserDeviceCreateWithProperties")
	// Mac: the callback (not block) registration is IOKitUser's older API; its header documents
	// it, the public header has only the block form. Both have to be exported.
	purego.RegisterLibFunc(&h.registerGet, iokit, "IOHIDUserDeviceRegisterGetReportCallback")
	purego.RegisterLibFunc(&h.registerSet, iokit, "IOHIDUserDeviceRegisterSetReportCallback")
	if _, err := purego.Dlsym(iokit, "IOHIDUserDeviceRegisterGetReportWithReturnLengthCallback"); err == nil {
		purego.RegisterLibFunc(&h.registerGetLen, iokit, "IOHIDUserDeviceRegisterGetReportWithReturnLengthCallback")
	}
	purego.RegisterLibFunc(&h.setQueue, iokit, "IOHIDUserDeviceSetDispatchQueue")
	if _, err := purego.Dlsym(iokit, "IOHIDUserDeviceSetCancelHandler"); err == nil {
		purego.RegisterLibFunc(&h.setCancelHandler, iokit, "IOHIDUserDeviceSetCancelHandler")
	}
	purego.RegisterLibFunc(&h.activate, iokit, "IOHIDUserDeviceActivate")
	purego.RegisterLibFunc(&h.cancel, iokit, "IOHIDUserDeviceCancel")
	purego.RegisterLibFunc(&h.handleReport, iokit, "IOHIDUserDeviceHandleReportWithTimeStamp")
	purego.RegisterLibFunc(&h.checkAccess, iokit, "IOHIDCheckAccess")
	purego.RegisterLibFunc(&h.requestAccess, iokit, "IOHIDRequestAccess")
	purego.RegisterLibFunc(&h.queueCreate, system, "dispatch_queue_create")
	purego.RegisterLibFunc(&h.dispatchRelease, system, "dispatch_release")
	purego.RegisterLibFunc(&h.machTime, system, "mach_absolute_time")
	return nil
}

// entitled says whether this process is signed with the HID Virtual Device entitlement. Mac: the
// signature has it only together with a provisioning profile that grants it (package/sign-yubikey.sh);
// macOS does not open an app that claims it without one.
func (h *macHID) entitled() bool {
	task := h.secTaskCreateFromSelf(0)
	if task == 0 {
		return false
	}
	defer h.cfRelease(task)
	key := h.cfString(hidVirtualEntitlement)
	if key == 0 {
		return false
	}
	defer h.cfRelease(key)
	value := h.secTaskCopyValue(task, key, nil)
	if value == 0 {
		return false
	}
	defer h.cfRelease(value)
	return h.cfGetTypeID(value) == h.cfBooleanGetTypeID() && h.cfBooleanGetValue(value)
}

func (h *macHID) cfString(s string) uintptr { return h.cfStringCreate(0, s, cfStringEncodingUTF8) }

func (h *macHID) cfNumber(v int) uintptr {
	n := int32(v)
	ref := h.cfNumberCreate(0, cfNumberSInt32Type, unsafe.Pointer(&n))
	runtime.KeepAlive(&n)
	return ref
}

func (h *macHID) cfData(b []byte) uintptr {
	if len(b) == 0 {
		return 0
	}
	ref := h.cfDataCreate(0, &b[0], len(b))
	runtime.KeepAlive(b)
	return ref
}

// properties is the device's property dictionary, keys as IOKit spells them (IOHIDDeviceKeys.h).
// Mac: for a third-party app the kernel shows Transport as "Virtual" whatever it is told
// (IOHIDUserDevice::newTransportString) and marks the device HIDVirtualDevice; SDL then sees an
// unknown bus and treats the controller like a USB one. GameController takes it as a DualSense all
// the same: on a real Mac it asked for feature reports 0x05, 0x09, 0x0B and 0x20 and games played.
func (h *macHID) properties(s hidDeviceSpec) uintptr {
	dict := h.cfDictCreate(0, 0, h.keyCallbacks, h.valueCallbacks)
	if dict == 0 {
		return 0
	}
	set := func(key string, value uintptr) {
		if value == 0 {
			return
		}
		if k := h.cfString(key); k != 0 {
			h.cfDictSet(dict, k, value) // the dictionary keeps both
			h.cfRelease(k)
		}
		h.cfRelease(value)
	}
	set("VendorID", h.cfNumber(s.VendorID))
	set("ProductID", h.cfNumber(s.ProductID))
	set("VersionNumber", h.cfNumber(s.Version))
	set("Product", h.cfString(s.Product))
	set("Manufacturer", h.cfString(s.Manufacturer))
	set("SerialNumber", h.cfString(s.Serial))
	set("Transport", h.cfString(s.Transport))
	set("CountryCode", h.cfNumber(0))
	set("PrimaryUsagePage", h.cfNumber(s.UsagePage))
	set("PrimaryUsage", h.cfNumber(s.Usage))
	set("MaxInputReportSize", h.cfNumber(s.MaxInput))
	set("MaxOutputReportSize", h.cfNumber(s.MaxOutput))
	set("MaxFeatureReportSize", h.cfNumber(s.MaxFeature))
	set("ReportDescriptor", h.cfData(s.Descriptor))
	return dict
}

func (h *macHID) Create(spec hidDeviceSpec, handler hidHandler) (hidDevice, error) {
	if ok, why := h.Ready(); !ok {
		return nil, errors.New(why)
	}
	props := h.properties(spec)
	if props == 0 {
		return nil, errors.New("CoreFoundation made no property dictionary")
	}
	ref := h.create(0, props, hidCreateOnActivate)
	h.cfRelease(props)
	if ref == 0 {
		// Mac: IOHIDUserDeviceCreateWithProperties says nothing about why; the kernel refuses
		// processes without the entitlement. Input Monitoring is a guess from OpenJoystickDriver.
		if h.checkAccess(hidRequestListenEvent) != hidAccessGranted {
			return nil, fmt.Errorf("%w: macOS made no virtual device", errHIDAccess)
		}
		return nil, errors.New("macOS made no virtual device (IOHIDUserDeviceCreateWithProperties)")
	}
	d := &macHIDDevice{sys: h, ref: ref, handler: handler}
	d.refcon = hidRouteAdd(d)
	if h.registerGetLen != nil { // answers with the report's real length, as a USB device does
		h.registerGetLen(ref, hidGetReportLenCB, d.refcon)
	} else { // answers with the length that was asked for, the rest zeros
		h.registerGet(ref, hidGetReportCB, d.refcon)
	}
	h.registerSet(ref, hidSetReportCB, d.refcon)
	queue := h.queueCreate(&hidQueueLabel[0], 0) // serial
	if queue == 0 {
		hidRouteDelete(d.refcon)
		h.cfRelease(ref) // never scheduled: nothing else holds it
		return nil, errors.New("no dispatch queue")
	}
	h.setQueue(ref, queue)
	if h.setCancelHandler != nil {
		refcon := d.refcon
		block := objc.NewBlock(func(objc.Block) {
			hidRouteDelete(refcon)
			h.cfRelease(ref)         // after cancellation, as IOHIDUserDevice.h says
			h.dispatchRelease(queue) // the device is done with it
		})
		h.setCancelHandler(ref, block) // it keeps a copy
		block.Release()
	}
	h.activate(ref)
	return d, nil
}

// AskInputMonitoring puts HaptiPad into Input Monitoring with the system's prompt.
func (h *macHID) AskInputMonitoring() {
	if ok, _ := h.Ready(); ok {
		h.requestAccess(hidRequestListenEvent)
	}
}

type macHIDDevice struct {
	sys     *macHID
	ref     uintptr // IOHIDUserDeviceRef
	refcon  uintptr // how the callbacks find it
	handler hidHandler
	once    sync.Once
}

func (d *macHIDDevice) Send(report []byte) error {
	if len(report) == 0 {
		return nil
	}
	r := d.sys.handleReport(d.ref, d.sys.machTime(), &report[0], len(report))
	runtime.KeepAlive(report)
	switch r {
	case ioReturnSuccess:
		return nil
	case ioReturnNotPermitted, ioReturnNotPrivileged:
		return fmt.Errorf("%w (IOHIDUserDeviceHandleReportWithTimeStamp: 0x%08x)", errHIDAccess, r)
	}
	return fmt.Errorf("IOHIDUserDeviceHandleReportWithTimeStamp: 0x%08x", r)
}

// Close cancels the device: macOS removes it, then the cancel handler releases it. Without a
// cancel handler the small object is kept (never released), which is safe.
func (d *macHIDDevice) Close() {
	d.once.Do(func() { d.sys.cancel(d.ref) })
}

// ---- callbacks: made once (purego keeps every callback for good, at most 2000), routed by refcon ----

var (
	hidCallbacksOnce  sync.Once
	hidGetReportCB    uintptr
	hidGetReportLenCB uintptr
	hidSetReportCB    uintptr

	hidRoutesMu sync.Mutex
	hidRoutes   = map[uintptr]*macHIDDevice{}
	hidRefcon   uintptr
)

func makeHIDCallbacks() {
	hidGetReportCB = purego.NewCallback(hidGetReport)
	hidGetReportLenCB = purego.NewCallback(hidGetReportLen)
	hidSetReportCB = purego.NewCallback(hidSetReport)
}

func hidRouteAdd(d *macHIDDevice) uintptr {
	hidRoutesMu.Lock()
	defer hidRoutesMu.Unlock()
	hidRefcon++
	hidRoutes[hidRefcon] = d
	return hidRefcon
}

func hidRouteDelete(refcon uintptr) {
	hidRoutesMu.Lock()
	delete(hidRoutes, refcon)
	hidRoutesMu.Unlock()
}

func hidRoute(refcon uintptr) hidHandler {
	hidRoutesMu.Lock()
	defer hidRoutesMu.Unlock()
	if d := hidRoutes[refcon]; d != nil {
		return d.handler
	}
	return nil
}

// safely runs a request's answer; a Go panic on IOKit's thread would end the app.
func safely(f func() uint32) (r uint32) {
	defer func() {
		if recover() != nil {
			r = ioReturnUnsupported
		}
	}()
	return f()
}

// hidGetReport is IOHIDUserDeviceReportCallback for GET_REPORT: IOReturn (void *refcon,
// IOHIDReportType type, uint32_t reportID, uint8_t *report, CFIndex reportLength). IOKit sends
// back all reportLength bytes, refused or not (IOHIDUserDevice.c hands the kernel the whole
// buffer before it looks at the result), so a refusal leaves zeros there, not whatever the heap had.
func hidGetReport(refcon uintptr, typ, id uint32, report *byte, length int) uint32 {
	return safely(func() uint32 {
		if report == nil || length <= 0 {
			return ioReturnUnsupported
		}
		buf := unsafe.Slice(report, length)
		h := hidRoute(refcon)
		if h == nil {
			clear(buf)
			return ioReturnUnsupported
		}
		n, ok := h.GetReport(hidReportType(typ), byte(id), buf)
		if !ok {
			clear(buf)
			return ioReturnUnsupported
		}
		clear(buf[n:])
		return ioReturnSuccess
	})
}

// hidGetReportLen is IOHIDUserDeviceReportWithReturnLengthCallback: the same with CFIndex
// *pReportLength, which says how much was written.
func hidGetReportLen(refcon uintptr, typ, id uint32, report *byte, length *int) uint32 {
	return safely(func() uint32 {
		if report == nil || length == nil || *length <= 0 {
			return ioReturnUnsupported
		}
		buf := unsafe.Slice(report, *length)
		h := hidRoute(refcon)
		if h == nil {
			clear(buf)
			*length = 0
			return ioReturnUnsupported
		}
		n, ok := h.GetReport(hidReportType(typ), byte(id), buf)
		if !ok {
			clear(buf)
			*length = 0
			return ioReturnUnsupported
		}
		*length = n
		return ioReturnSuccess
	})
}

// hidSetReport is IOHIDUserDeviceReportCallback for SET_REPORT: an output or feature report from
// the system. Mac: whether GameController's driver puts the report ID first in the bytes, as
// hidapi does, is not known; parseDSOutput takes both.
func hidSetReport(refcon uintptr, typ, id uint32, report *byte, length int) uint32 {
	return safely(func() uint32 {
		h := hidRoute(refcon)
		if h == nil || length < 0 {
			return ioReturnUnsupported
		}
		var data []byte
		if report != nil && length > 0 {
			data = unsafe.Slice(report, length)
		}
		if !h.SetReport(hidReportType(typ), byte(id), data) {
			return ioReturnUnsupported
		}
		return ioReturnSuccess
	})
}
