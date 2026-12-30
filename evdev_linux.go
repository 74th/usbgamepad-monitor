//go:build amd64 || arm64

package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	deviceArgument  = "/dev/input/eventN"
	getTerminalMode = unix.TCGETS
	setTerminalMode = unix.TCSETS

	evSyn = 0
	evKey = 1
	evAbs = 3

	synReport  = 0
	synDropped = 3

	busUSB   = 0x03
	absHat0X = 0x10
	absHat0Y = 0x11

	// Linux amd64/arm64 input_event: two 64-bit timestamps, type, code, value.
	eventSize = 24
)

type bitmap []byte

func (b bitmap) has(code uint16) bool {
	return int(code/8) < len(b) && b[code/8]&(1<<(code%8)) != 0
}

type gamepadInput struct {
	fd      int
	dropped bool
}

func (p *gamepad) close() { unix.Close(p.fd) }

func evdevRead(fd int, number uintptr, data []byte) error {
	// _IOC(_IOC_READ, 'E', number, size) from the Linux input UAPI.
	request := uintptr(2)<<30 | uintptr(len(data))<<16 | 'E'<<8 | number
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), request, uintptr(unsafe.Pointer(&data[0])))
	if errno != 0 {
		return errno
	}
	return nil
}

func udevJoystick(path string) bool {
	var stat unix.Stat_t
	if unix.Stat(path, &stat) != nil {
		return false
	}
	data, err := os.ReadFile(fmt.Sprintf("/run/udev/data/c%d:%d", unix.Major(stat.Rdev), unix.Minor(stat.Rdev)))
	return err == nil && bytes.Contains(data, []byte("\nE:ID_INPUT_JOYSTICK=1\n"))
}

var errNotGamepad = errors.New("not a USB gamepad")

func openGamepad(path string, auto bool) (*gamepad, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	pad, err := inspectGamepad(fd, path, auto)
	if err != nil {
		unix.Close(fd)
	}
	return pad, err
}

func inspectGamepad(fd int, path string, auto bool) (*gamepad, error) {
	id := make([]byte, 8)
	if err := evdevRead(fd, 0x02, id); err != nil {
		return nil, err
	}
	if auto && binary.LittleEndian.Uint16(id) != busUSB {
		return nil, errNotGamepad
	}

	eventTypes := make(bitmap, 4)
	keys := make(bitmap, 0x300/8)
	axes := make(bitmap, 0x40/8)
	if err := evdevRead(fd, 0x20, eventTypes); err != nil {
		return nil, err
	}
	if eventTypes.has(evKey) {
		if err := evdevRead(fd, 0x20+evKey, keys); err != nil {
			return nil, err
		}
	}
	if eventTypes.has(evAbs) {
		if err := evdevRead(fd, 0x20+evAbs, axes); err != nil {
			return nil, err
		}
	}

	pad := &gamepad{
		gamepadInput: gamepadInput{fd: fd}, path: path,
		vendor: binary.LittleEndian.Uint16(id[2:]), product: binary.LittleEndian.Uint16(id[4:]),
	}
	hasGamepadButton := false
	for code := uint16(0); int(code) < len(keys)*8; code++ {
		if !keys.has(code) {
			continue
		}
		pad.buttons = append(pad.buttons, button{code: code, label: buttonName(code)})
		if (code >= 0x120 && code <= 0x13e) || (code >= 0x220 && code <= 0x223) ||
			(code >= 0x2c0 && code <= 0x2e7) {
			hasGamepadButton = true
		}
	}
	if auto && !hasGamepadButton && !udevJoystick(path) {
		return nil, errNotGamepad
	}

	name := make([]byte, 256)
	if err := evdevRead(fd, 0x06, name); err != nil {
		return nil, err
	}
	pad.name = string(bytes.TrimRight(name, "\x00"))
	for code := uint16(0); int(code) < len(axes)*8; code++ {
		if axes.has(code) {
			pad.axes = append(pad.axes, axis{code: code, label: axisName(code)})
		}
	}
	if axes.has(absHat0X) {
		pad.buttons = append(pad.buttons,
			button{code: absHat0X, label: "Hat 0 Left", hatSign: -1},
			button{code: absHat0X, label: "Hat 0 Right", hatSign: 1})
	}
	if axes.has(absHat0Y) {
		pad.buttons = append(pad.buttons,
			button{code: absHat0Y, label: "Hat 0 Up", hatSign: -1},
			button{code: absHat0Y, label: "Hat 0 Down", hatSign: 1})
	}
	if err := pad.snapshot(); err != nil {
		return nil, err
	}
	return pad, nil
}

func (p *gamepad) snapshot() error {
	keys := make(bitmap, 0x300/8)
	if err := evdevRead(p.fd, 0x18, keys); err != nil {
		return err
	}
	for i := range p.buttons {
		b := &p.buttons[i]
		if b.hatSign == 0 {
			b.down = keys.has(b.code)
		}
	}
	for i := range p.axes {
		a := &p.axes[i]
		var info [24]byte // Linux input_absinfo: six signed 32-bit fields.
		if err := evdevRead(p.fd, 0x40+uintptr(a.code), info[:]); err != nil {
			return err
		}
		a.minimum = int32(binary.LittleEndian.Uint32(info[4:]))
		a.maximum = int32(binary.LittleEndian.Uint32(info[8:]))
		p.setAxis(a.code, int32(binary.LittleEndian.Uint32(info[:])), false)
	}
	return nil
}

func (p *gamepad) setAxis(code uint16, value int32, count bool) {
	for i := range p.axes {
		if p.axes[i].code == code {
			p.axes[i].value = value
			break
		}
	}
	if code == absHat0X || code == absHat0Y {
		for i := range p.buttons {
			b := &p.buttons[i]
			if b.hatSign != 0 && b.code == code {
				p.setButton(i, (b.hatSign < 0 && value < 0) || (b.hatSign > 0 && value > 0), count)
			}
		}
	}
}

func (p *gamepad) applyEvent(kind, code uint16, value int32) (resync bool) {
	if kind == evSyn && code == synDropped {
		p.dropped = true
	}
	if p.dropped {
		if kind == evSyn && code == synReport {
			p.dropped = false
			p.resyncs++
			return true
		}
		return false
	}
	switch kind {
	case evKey:
		if value == 0 || value == 1 {
			for i := range p.buttons {
				b := &p.buttons[i]
				if b.hatSign == 0 && b.code == code {
					p.setButton(i, value == 1, true)
					break
				}
			}
		}
	case evAbs:
		p.setAxis(code, value, true)
	}
	return false
}

func (p *gamepad) readEvents() error {
	var buffer [256 * eventSize]byte
	// Bound the work per refresh so a busy device cannot starve terminal input.
	for range 4 {
		n, err := unix.Read(p.fd, buffer[:])
		switch err {
		case unix.EAGAIN:
			return nil
		case unix.EINTR:
			continue
		case nil:
		default:
			return err
		}
		if n == 0 || n%eventSize != 0 {
			return errors.New("invalid or closed evdev stream")
		}
		for offset := 0; offset < n; offset += eventSize {
			event := buffer[offset : offset+eventSize]
			kind := binary.LittleEndian.Uint16(event[16:])
			code := binary.LittleEndian.Uint16(event[18:])
			value := int32(binary.LittleEndian.Uint32(event[20:]))
			if p.applyEvent(kind, code, value) {
				// State queried now includes events already read into this buffer.
				if err := p.snapshot(); err != nil {
					return err
				}
				break
			}
		}
	}
	return nil
}

func discoverGamepads() ([]*gamepad, string) {
	paths, _ := filepath.Glob("/dev/input/event*")
	var gamepads []*gamepad
	var denied []string
	for _, path := range paths {
		pad, err := openGamepad(path, true)
		switch {
		case err == nil:
			gamepads = append(gamepads, pad)
		case errors.Is(err, os.ErrPermission) && udevJoystick(path):
			denied = append(denied, path)
		}
	}
	if len(denied) > 0 {
		return gamepads, "Permission denied: " + strings.Join(denied, ", ")
	}
	return gamepads, ""
}

func buttonName(code uint16) string {
	switch {
	case code >= 0x100 && code <= 0x109:
		return fmt.Sprintf("BTN_%d", code-0x100)
	case code >= 0x120 && code <= 0x12b:
		return "BTN_" + joystickButtons[code-0x120]
	case code >= 0x130 && code <= 0x13e:
		return "BTN_" + gamepadButtons[code-0x130]
	case code >= 0x220 && code <= 0x223:
		return "BTN_DPAD_" + dpadButtons[code-0x220]
	case code >= 0x2c0 && code <= 0x2e7:
		return fmt.Sprintf("BTN_TRIGGER_HAPPY%d", code-0x2c0+1)
	case code == 0x12f:
		return "BTN_DEAD"
	default:
		return fmt.Sprintf("KEY/BTN 0x%03x", code)
	}
}

var (
	joystickButtons = [...]string{"TRIGGER", "THUMB", "THUMB2", "TOP", "TOP2", "PINKIE", "BASE", "BASE2", "BASE3", "BASE4", "BASE5", "BASE6"}
	gamepadButtons  = [...]string{"SOUTH", "EAST", "C", "NORTH", "WEST", "Z", "TL", "TR", "TL2", "TR2", "SELECT", "START", "MODE", "THUMBL", "THUMBR"}
	dpadButtons     = [...]string{"UP", "DOWN", "LEFT", "RIGHT"}
	standardAxes    = [...]string{"X", "Y", "Z", "RX", "RY", "RZ", "THROTTLE", "RUDDER", "WHEEL", "GAS", "BRAKE"}
)

func axisName(code uint16) string {
	switch {
	case int(code) < len(standardAxes):
		return "ABS_" + standardAxes[code]
	case code >= absHat0X && code <= 0x17:
		return fmt.Sprintf("ABS_HAT%d%c", (code-absHat0X)/2, "XY"[code%2])
	default:
		return fmt.Sprintf("ABS_0x%02x", code)
	}
}
