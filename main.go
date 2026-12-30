//go:build (linux || darwin) && (amd64 || arm64)

package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

var version = "1.0.0"

func main() {
	list := flag.Bool("list", false, "list detected USB gamepads")
	showVersion := flag.Bool("version", false, "print the program version")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "Usage: usbgamepad-monitor [--version | --list | %s]\n", deviceArgument)
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() > 1 || (*list && flag.NArg() != 0) || (*showVersion && (*list || flag.NArg() != 0)) {
		flag.Usage()
		os.Exit(2)
	}
	if *showVersion {
		fmt.Println(version)
		return
	}
	if *list {
		listGamepads()
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	if err := monitor(ctx, flag.Arg(0)); err != nil {
		fmt.Fprintln(os.Stderr, "usbgamepad-monitor:", err)
		os.Exit(1)
	}
}

func listGamepads() {
	pads, status := discoverGamepads()
	for _, pad := range pads {
		fmt.Printf("%s  %04x:%04x  %q\n", pad.path, pad.vendor, pad.product, pad.name)
		pad.close()
	}
	if status != "" {
		fmt.Fprintln(os.Stderr, status)
	} else if len(pads) == 0 {
		fmt.Println("No USB gamepads detected.")
	}
}

func connect(path string) (*gamepad, string) {
	if path != "" {
		pad, err := openGamepad(path, false)
		if err != nil {
			return nil, fmt.Sprintf("Waiting for %s (%s)", displayText(path), displayText(err.Error()))
		}
		return pad, ""
	}
	pads, status := discoverGamepads()
	if len(pads) == 0 {
		if status != "" {
			return nil, status
		}
		return nil, "Waiting for a USB gamepad..."
	}
	for _, other := range pads[1:] {
		other.close()
	}
	return pads[0], ""
}

func monitor(ctx context.Context, path string) error {
	input, output := int(os.Stdin.Fd()), int(os.Stdout.Fd())
	original, err := unix.IoctlGetTermios(input, getTerminalMode)
	if err != nil {
		return fmt.Errorf("an interactive terminal is required: %w", err)
	}
	if _, err := unix.IoctlGetWinsize(output, unix.TIOCGWINSZ); err != nil {
		return fmt.Errorf("terminal output is required: %w", err)
	}
	mode := *original
	mode.Lflag &^= unix.ICANON | unix.ECHO | unix.ISIG
	mode.Cc[unix.VMIN], mode.Cc[unix.VTIME] = 0, 0
	if err := unix.IoctlSetTermios(input, setTerminalMode, &mode); err != nil {
		return err
	}
	defer unix.IoctlSetTermios(input, setTerminalMode, original)
	defer fmt.Fprint(os.Stdout, "\x1b[?25h\x1b[?1049l")
	if _, err := fmt.Fprint(os.Stdout, "\x1b[?1049h\x1b[?25l\x1b[2J"); err != nil {
		return err
	}

	var pad *gamepad
	defer func() {
		if pad != nil {
			pad.close()
		}
	}()

	var status string
	var nextScan time.Time
	var previousFrame string
	var previousWidth, previousHeight int
	scroll := 0
	ticker := time.NewTicker(time.Second / 30)
	defer ticker.Stop()
	for {
		var keys [32]byte
		n, err := unix.Read(input, keys[:])
		if err != nil && err != unix.EINTR && err != unix.EAGAIN {
			return err
		}
		for _, key := range keys[:max(0, n)] {
			switch key {
			case 'q', 3:
				return nil
			case 'j':
				scroll++
			case 'k':
				scroll = max(0, scroll-1)
			}
		}

		if pad == nil && time.Now().After(nextScan) {
			pad, status = connect(path)
			nextScan = time.Now().Add(time.Second)
			scroll = 0
		}
		if pad != nil {
			if err := pad.readEvents(); err != nil {
				status = "Device lost. Retrying (" + displayText(err.Error()) + ")"
				pad.close()
				pad = nil
				nextScan = time.Now().Add(time.Second)
			}
		}

		size, err := unix.IoctlGetWinsize(output, unix.TIOCGWINSZ)
		if err != nil {
			return err
		}
		width, height := int(size.Col), int(size.Row)
		if width == 0 || height == 0 {
			width, height = 80, 24
		}
		lines, newScroll := screen(pad, status, scroll, height)
		scroll = newScroll
		frame := terminalFrame(lines[:min(len(lines), height)], width)
		if frame != previousFrame || width != previousWidth || height != previousHeight {
			if _, err := fmt.Fprint(os.Stdout, frame); err != nil {
				return err
			}
			previousFrame = frame
			previousWidth, previousHeight = width, height
		}

		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func screen(pad *gamepad, status string, scroll, height int) ([]string, int) {
	lines := []string{"USB Gamepad Monitor"}
	if pad == nil {
		return append(lines, status, "", "q Quit"), 0
	}

	lines = append(lines, fmt.Sprintf("%s  %04x:%04x  %s",
		displayText(pad.name), pad.vendor, pad.product, displayText(pad.path)))
	last := pad.lastPress
	if last == "" {
		last = "waiting for input"
	}
	lines = append(lines, "Last press: "+last)
	if pad.resyncs > 0 {
		lines = append(lines, fmt.Sprintf("Input resyncs: %d (presses may have been missed)", pad.resyncs))
	}

	lines = append(lines, "")
	rows := []string{fmt.Sprintf("%-24s %-6s %-5s %s", "Button", "Code", "State", "Presses")}
	for i, b := range pad.buttons {
		state := "up"
		if b.down {
			state = "DOWN"
		}
		rows = append(rows, fmt.Sprintf("%-24s 0x%03x  %-5s %d", numberedName(i, b.label), b.code, state, b.presses))
	}
	if len(pad.buttons) == 0 {
		rows = append(rows, "(none reported)")
	}

	rows = append(rows, "", fmt.Sprintf("%-20s %-6s %8s %8s %8s", "Axis", "Code", "Value", "Min", "Max"))
	for i, a := range pad.axes {
		rows = append(rows, fmt.Sprintf("%-20s 0x%03x  %8d %8d %8d", numberedName(i, a.label), a.code, a.value, a.minimum, a.maximum))
	}
	if len(pad.axes) == 0 {
		rows = append(rows, "(none reported)")
	}

	visible := max(0, height-len(lines)-1)
	scroll = min(scroll, max(0, len(rows)-visible))
	lines = append(lines, rows[scroll:min(scroll+visible, len(rows))]...)
	footer := "q Quit"
	if visible > 0 && len(rows) > visible {
		footer = fmt.Sprintf("j/k Scroll  q Quit  [%d-%d/%d]", scroll+1, scroll+visible, len(rows))
	}
	return append(lines, footer), scroll
}

func terminalFrame(lines []string, width int) string {
	var frame strings.Builder
	frame.WriteString("\x1b[H")
	for i, line := range lines {
		if i != 0 {
			frame.WriteString("\r\n")
		}
		line = line[:min(len(line), width-1)]
		frame.WriteString("\x1b[2K")
		frame.WriteString(line)
	}
	frame.WriteString("\x1b[J")
	return frame.String()
}

func numberedName(index int, name string) string {
	return fmt.Sprintf("%02d:%s", index+1, name)
}

func displayText(value string) string {
	// Escape terminal control characters and keep column widths predictable.
	quoted := strconv.QuoteToASCII(value)
	return quoted[1 : len(quoted)-1]
}
