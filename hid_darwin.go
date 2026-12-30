//go:build amd64 || arm64

package main

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const (
	deviceArgument  = "hid:ID"
	getTerminalMode = unix.TIOCGETA
	setTerminalMode = unix.TIOCSETA

	hidPageDesktop    = 0x01
	hidPageSimulation = 0x02
	hidPageButton     = 0x09
	hidJoystick       = 0x04
	hidGamepad        = 0x05
	hidHatSwitch      = 0x39

	// IOHIDElementType input kinds are contiguous (misc, button, axis, scan codes).
	hidInputMisc     = 1
	hidInputScanCode = 4
)

type hidControlKind uint8

const (
	hidButton hidControlKind = iota
	hidAxis
	hidHat
)

type hidControl struct {
	kind  hidControlKind
	index int
	hat   int
}

type hidElement struct {
	ref              uintptr
	cookie           uint32
	page, usage      uint32
	minimum, maximum int32
	kind             hidControlKind
	name             string
}

type gamepadInput struct {
	hid        *hidAPI
	device     uintptr
	queue      uintptr
	registryID uint64
	controls   map[uint32]hidControl
	nextCheck  time.Time
}

func (p *gamepad) close() {
	p.hid.queueStop(p.queue)
	p.hid.release(p.queue)
	p.hid.deviceClose(p.device, 0)
	p.hid.release(p.device)
}

func (a *hidAPI) visitUSBGamepads(visit func(device uintptr, id uint64)) error {
	manager := a.managerCreate(0, 0)
	if manager == 0 {
		return errors.New("could not create IOKit HID manager")
	}
	defer a.release(manager)

	key := a.stringCreate(0, "Transport", cfUTF8)
	value := a.stringCreate(0, "USB", cfUTF8)
	if key != 0 {
		defer a.release(key)
	}
	if value != 0 {
		defer a.release(value)
	}
	if key == 0 || value == 0 {
		return errors.New("could not create USB HID matching criteria")
	}
	matching := a.dictionaryCreate(0, &key, &value, 1, a.dictKeys, a.dictValues)
	if matching == 0 {
		return errors.New("could not create USB HID matching dictionary")
	}
	defer a.release(matching)
	a.managerMatch(manager, matching)

	// Enumeration does not open the USB interfaces.
	devices := a.managerCopy(manager)
	if devices == 0 {
		return nil
	}
	defer a.release(devices)
	refs := make([]uintptr, a.setCount(devices))
	if len(refs) == 0 {
		return nil
	}
	a.setValues(devices, &refs[0])
	for _, device := range refs {
		if !a.deviceConforms(device, hidPageDesktop, hidGamepad) &&
			!a.deviceConforms(device, hidPageDesktop, hidJoystick) {
			continue
		}
		var id uint64
		if service := a.deviceService(device); service != 0 && a.registryID(service, &id) == 0 {
			visit(device, id)
		}
	}
	return nil
}

func darwinDeviceID(id uint64) string { return fmt.Sprintf("hid:%x", id) }

func openGamepad(path string, _ bool) (*gamepad, error) {
	id, err := strconv.ParseUint(strings.TrimPrefix(path, "hid:"), 16, 64)
	if !strings.HasPrefix(path, "hid:") || err != nil {
		return nil, errors.New("use a hid:ID from --list")
	}
	api, err := loadHID()
	if err != nil {
		return nil, err
	}
	var pad *gamepad
	var openErr error
	err = api.visitUSBGamepads(func(device uintptr, registryID uint64) {
		if registryID == id {
			pad, openErr = api.openUSBGamepad(device, registryID)
		}
	})
	if err != nil {
		return nil, err
	}
	if pad == nil && openErr == nil {
		openErr = errors.New("USB HID gamepad is not connected")
	}
	return pad, openErr
}

func discoverGamepads() ([]*gamepad, string) {
	api, err := loadHID()
	if err != nil {
		return nil, err.Error()
	}
	var pads []*gamepad
	var failures []string
	err = api.visitUSBGamepads(func(device uintptr, id uint64) {
		pad, err := api.openUSBGamepad(device, id)
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s: %s", darwinDeviceID(id), err))
			return
		}
		pads = append(pads, pad)
	})
	if err != nil {
		return nil, err.Error()
	}
	slices.SortFunc(pads, func(a, b *gamepad) int { return cmp.Compare(a.registryID, b.registryID) })
	return pads, strings.Join(failures, ", ")
}

func (a *hidAPI) openUSBGamepad(device uintptr, id uint64) (*gamepad, error) {
	if result := a.deviceOpen(device, 0); result != 0 {
		return nil, fmt.Errorf("IOHIDDeviceOpen failed (0x%08x)", uint32(result))
	}
	array := a.deviceElements(device, 0, 0)
	if array == 0 {
		a.deviceClose(device, 0)
		return nil, errors.New("could not read HID input elements")
	}
	defer a.release(array)
	elements := a.readElements(array)
	if len(elements) == 0 {
		a.deviceClose(device, 0)
		return nil, errors.New("no supported HID input elements")
	}

	queue := a.queueCreate(0, device, 256, 0)
	if queue == 0 {
		a.deviceClose(device, 0)
		return nil, errors.New("could not create HID input queue")
	}
	a.retain(device)
	pad := &gamepad{
		gamepadInput: gamepadInput{
			hid: a, device: device, queue: queue, registryID: id,
			controls:  make(map[uint32]hidControl, len(elements)),
			nextCheck: time.Now().Add(time.Second),
		},
		path: darwinDeviceID(id), name: "USB HID Gamepad",
		vendor: a.propertyNumber(device, "VendorID"), product: a.propertyNumber(device, "ProductID"),
	}
	var name [512]byte
	if product := a.property(device, "Product"); product != 0 && a.stringGetCString(product, &name[0], len(name), cfUTF8) {
		if text, _, _ := bytes.Cut(name[:], []byte{0}); len(text) != 0 {
			pad.name = string(text)
		}
	}

	for _, element := range elements {
		control := pad.addHIDControl(element)
		pad.controls[element.cookie] = control
		var initial uintptr
		if a.deviceValue(device, element.ref, &initial) == 0 && initial != 0 {
			pad.applyHIDValue(control, int32(a.valueInteger(initial)), false)
		}
		a.queueAdd(queue, element.ref)
	}
	a.queueStart(queue)
	return pad, nil
}

func (a *hidAPI) readElements(array uintptr) []hidElement {
	elements := make([]hidElement, 0)
	seen := make(map[uint32]bool)
	for i, n := 0, a.arrayCount(array); i < n; i++ {
		ref := a.arrayValue(array, i)
		if kind := a.elementType(ref); kind < hidInputMisc || kind > hidInputScanCode || a.elementRel(ref) {
			continue
		}
		page, usage := a.elementPage(ref), a.elementUsage(ref)
		kind, name := hidElementName(page, usage)
		cookie := a.elementCookie(ref)
		if name == "" || seen[cookie] {
			continue
		}
		seen[cookie] = true
		elements = append(elements, hidElement{
			ref: ref, cookie: cookie, page: page, usage: usage, kind: kind, name: name,
			minimum: int32(a.elementMinimum(ref)), maximum: int32(a.elementMaximum(ref)),
		})
	}
	slices.SortFunc(elements, func(a, b hidElement) int {
		if a.kind == hidButton && b.kind != hidButton {
			return -1
		}
		if b.kind == hidButton && a.kind != hidButton {
			return 1
		}
		if a.page != b.page {
			return cmp.Compare(a.page, b.page)
		}
		if a.usage != b.usage {
			return cmp.Compare(a.usage, b.usage)
		}
		return cmp.Compare(a.cookie, b.cookie)
	})
	return elements
}

func hidElementName(page, usage uint32) (hidControlKind, string) {
	switch page {
	case hidPageButton:
		if usage > 0 && usage <= 0xffff {
			return hidButton, fmt.Sprintf("BTN_%d", usage)
		}
	case hidPageDesktop:
		names := [...]string{"X", "Y", "Z", "RX", "RY", "RZ", "SLIDER", "DIAL", "WHEEL"}
		if usage >= 0x30 && usage < 0x30+uint32(len(names)) {
			return hidAxis, "HID_" + names[usage-0x30]
		}
		if usage == hidHatSwitch {
			return hidHat, "HID_HAT"
		}
		if usage >= 0x90 && usage <= 0x93 {
			directions := [...]string{"UP", "DOWN", "RIGHT", "LEFT"}
			return hidButton, "DPAD_" + directions[usage-0x90]
		}
	case hidPageSimulation:
		switch usage {
		case 0xba:
			return hidAxis, "HID_RUDDER"
		case 0xbb:
			return hidAxis, "HID_THROTTLE"
		case 0xc4:
			return hidAxis, "HID_ACCELERATOR"
		case 0xc5:
			return hidAxis, "HID_BRAKE"
		case 0xc8:
			return hidAxis, "HID_STEERING"
		}
	}
	return hidAxis, ""
}

func (p *gamepad) addHIDControl(element hidElement) hidControl {
	code := uint16(element.usage)
	if element.kind == hidButton {
		index := len(p.buttons)
		p.buttons = append(p.buttons, button{code: code, label: element.name})
		return hidControl{kind: hidButton, index: index}
	}
	control := hidControl{kind: element.kind, index: len(p.axes)}
	p.axes = append(p.axes, axis{code: code, label: element.name, minimum: element.minimum, maximum: element.maximum})
	if element.kind == hidHat {
		control.hat = len(p.buttons)
		for _, direction := range []string{"Up", "Right", "Down", "Left"} {
			p.buttons = append(p.buttons, button{code: code, label: "Hat " + direction})
		}
	}
	return control
}

func (p *gamepad) applyHIDValue(control hidControl, value int32, count bool) {
	if control.kind == hidButton {
		p.setButton(control.index, value != 0, count)
		return
	}
	a := &p.axes[control.index]
	a.value = value
	if control.kind == hidHat {
		directions := hatDirections(value, a.minimum, a.maximum)
		for i := range 4 {
			p.setButton(control.hat+i, directions&(1<<i) != 0, count)
		}
	}
}

// The first logical hat position is up. Positions advance clockwise, with
// diagonals on eight-position hats. A value outside the range is neutral.
func hatDirections(value, minimum, maximum int32) uint8 {
	if value < minimum || value > maximum {
		return 0
	}
	position := value - minimum
	switch maximum - minimum {
	case 3:
		return 1 << position
	case 7:
		directions := [...]uint8{1, 3, 2, 6, 4, 12, 8, 9}
		return directions[position]
	default:
		return 0
	}
}

func (p *gamepad) readEvents() error {
	if time.Now().After(p.nextCheck) {
		p.nextCheck = time.Now().Add(time.Second)
		matching := p.hid.registryIDMatch(p.registryID)
		if matching == 0 {
			return errors.New("could not check USB connection")
		}
		// IOServiceGetMatchingService consumes the matching dictionary.
		service := p.hid.serviceMatching(0, matching)
		if service == 0 {
			return errors.New("USB gamepad disconnected")
		}
		p.hid.objectRelease(service)
	}
	// As with evdev, bound work per frame but process each queued transition.
	for range 1024 {
		value := p.hid.queueNext(p.queue)
		if value == 0 {
			break
		}
		if element := p.hid.valueElement(value); element != 0 {
			if control, ok := p.controls[p.hid.elementCookie(element)]; ok {
				p.applyHIDValue(control, int32(p.hid.valueInteger(value)), true)
			}
		}
		p.hid.release(value)
	}
	return nil
}
