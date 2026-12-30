//go:build amd64 || arm64

package main

import (
	"fmt"
	"sync"

	"github.com/ebitengine/purego"
)

const (
	cfUTF8       = 0x08000100
	cfSInt32Type = 3
)

// Core Foundation references and callbacks tables are pointers. CFIndex is a
// signed long on both supported architectures, while I/O Registry ports are 32-bit.
type hidAPI struct {
	retain           func(uintptr) uintptr
	release          func(uintptr)
	stringCreate     func(uintptr, string, uint32) uintptr
	stringGetCString func(uintptr, *byte, int, uint32) bool
	numberGetValue   func(uintptr, int, *int32) bool
	dictionaryCreate func(uintptr, *uintptr, *uintptr, int, uintptr, uintptr) uintptr
	dictKeys         uintptr
	dictValues       uintptr
	setCount         func(uintptr) int
	setValues        func(uintptr, *uintptr)
	arrayCount       func(uintptr) int
	arrayValue       func(uintptr, int) uintptr

	managerCreate func(uintptr, uint32) uintptr
	managerMatch  func(uintptr, uintptr)
	managerCopy   func(uintptr) uintptr

	deviceConforms func(uintptr, uint32, uint32) bool
	deviceService  func(uintptr) uint32
	deviceProperty func(uintptr, uintptr) uintptr
	deviceElements func(uintptr, uintptr, uint32) uintptr
	deviceOpen     func(uintptr, uint32) int32
	deviceClose    func(uintptr, uint32) int32
	deviceValue    func(uintptr, uintptr, *uintptr) int32

	elementType    func(uintptr) uint32
	elementCookie  func(uintptr) uint32
	elementPage    func(uintptr) uint32
	elementUsage   func(uintptr) uint32
	elementMinimum func(uintptr) int
	elementMaximum func(uintptr) int
	elementRel     func(uintptr) bool

	queueCreate  func(uintptr, uintptr, int, uint32) uintptr
	queueAdd     func(uintptr, uintptr)
	queueStart   func(uintptr)
	queueStop    func(uintptr)
	queueNext    func(uintptr) uintptr
	valueElement func(uintptr) uintptr
	valueInteger func(uintptr) int

	registryID      func(uint32, *uint64) int32
	registryIDMatch func(uint64) uintptr
	serviceMatching func(uint32, uintptr) uint32
	objectRelease   func(uint32) int32
}

// The frameworks ship with macOS. Loading them at runtime lets the Go toolchain
// build a single Mach-O binary without cgo or an SDK on the build host.
var loadHID = sync.OnceValues(func() (*hidAPI, error) {
	const frameworks = "/System/Library/Frameworks/"
	cf, err := purego.Dlopen(frameworks+"CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil, fmt.Errorf("load CoreFoundation: %w", err)
	}
	io, err := purego.Dlopen(frameworks+"IOKit.framework/IOKit", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		purego.Dlclose(cf)
		return nil, fmt.Errorf("load IOKit: %w", err)
	}

	api := &hidAPI{}
	err = api.bind(cf, io)
	if err != nil {
		purego.Dlclose(io)
		purego.Dlclose(cf)
		return nil, err
	}
	return api, nil
})

func (a *hidAPI) bind(cf, io uintptr) error {
	groups := []struct {
		handle uintptr
		funcs  map[string]any
	}{
		{cf, map[string]any{
			"CFRetain": &a.retain, "CFRelease": &a.release,
			"CFStringCreateWithCString": &a.stringCreate, "CFStringGetCString": &a.stringGetCString,
			"CFNumberGetValue": &a.numberGetValue, "CFDictionaryCreate": &a.dictionaryCreate,
			"CFSetGetCount": &a.setCount, "CFSetGetValues": &a.setValues,
			"CFArrayGetCount": &a.arrayCount, "CFArrayGetValueAtIndex": &a.arrayValue,
		}},
		{io, map[string]any{
			"IOHIDManagerCreate": &a.managerCreate, "IOHIDManagerSetDeviceMatching": &a.managerMatch,
			"IOHIDManagerCopyDevices": &a.managerCopy, "IOHIDDeviceConformsTo": &a.deviceConforms,
			"IOHIDDeviceGetService": &a.deviceService, "IOHIDDeviceGetProperty": &a.deviceProperty,
			"IOHIDDeviceCopyMatchingElements": &a.deviceElements, "IOHIDDeviceGetValue": &a.deviceValue,
			"IOHIDDeviceOpen": &a.deviceOpen, "IOHIDDeviceClose": &a.deviceClose,
			"IOHIDElementGetType": &a.elementType, "IOHIDElementGetCookie": &a.elementCookie,
			"IOHIDElementGetUsagePage": &a.elementPage, "IOHIDElementGetUsage": &a.elementUsage,
			"IOHIDElementGetLogicalMin": &a.elementMinimum, "IOHIDElementGetLogicalMax": &a.elementMaximum,
			"IOHIDElementIsRelative": &a.elementRel,
			"IOHIDQueueCreate":       &a.queueCreate, "IOHIDQueueAddElement": &a.queueAdd,
			"IOHIDQueueStart": &a.queueStart, "IOHIDQueueStop": &a.queueStop,
			"IOHIDQueueCopyNextValue": &a.queueNext,
			"IOHIDValueGetElement":    &a.valueElement, "IOHIDValueGetIntegerValue": &a.valueInteger,
			"IORegistryEntryGetRegistryEntryID": &a.registryID, "IORegistryEntryIDMatching": &a.registryIDMatch,
			"IOServiceGetMatchingService": &a.serviceMatching, "IOObjectRelease": &a.objectRelease,
		}},
	}
	for _, group := range groups {
		for name, target := range group.funcs {
			symbol, err := purego.Dlsym(group.handle, name)
			if err != nil {
				return fmt.Errorf("resolve %s: %w", name, err)
			}
			purego.RegisterFunc(target, symbol)
		}
	}

	var err error
	a.dictKeys, err = purego.Dlsym(cf, "kCFTypeDictionaryKeyCallBacks")
	if err != nil {
		return err
	}
	a.dictValues, err = purego.Dlsym(cf, "kCFTypeDictionaryValueCallBacks")
	return err
}

func (a *hidAPI) property(device uintptr, key string) uintptr {
	name := a.stringCreate(0, key, cfUTF8)
	if name == 0 {
		return 0
	}
	defer a.release(name)
	return a.deviceProperty(device, name)
}

func (a *hidAPI) propertyNumber(device uintptr, key string) uint16 {
	property := a.property(device, key)
	var value int32
	if property != 0 && a.numberGetValue(property, cfSInt32Type, &value) {
		return uint16(value)
	}
	return 0
}
