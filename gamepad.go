//go:build (linux || darwin) && (amd64 || arm64)

package main

import "fmt"

type button struct {
	code    uint16
	label   string
	hatSign int32
	down    bool
	presses uint64
}

type axis struct {
	code    uint16
	label   string
	value   int32
	minimum int32
	maximum int32
}

type gamepad struct {
	gamepadInput
	path            string
	name            string
	vendor, product uint16
	buttons         []button
	axes            []axis
	lastPress       string
	resyncs         uint64
}

func (p *gamepad) setButton(index int, down, count bool) {
	b := &p.buttons[index]
	if count && down && !b.down {
		b.presses++
		p.lastPress = fmt.Sprintf("%s (%d)", numberedName(index, b.label), b.presses)
	}
	b.down = down
}
