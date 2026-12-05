package watch

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// OnBattery reports whether the computer is running on battery power, so the watcher can check less
// often. On macOS it asks pmset; on Linux it reads /sys/class/power_supply. When it can't tell (a
// desktop, an unknown system, a command that fails) it says no: the watcher never stops over this.
func OnBattery() bool {
	return power{goos: runtime.GOOS, run: runCommand, sys: os.DirFS(linuxPowerDir)}.onBattery()
}

const (
	pmsetPath     = "/usr/bin/pmset"
	linuxPowerDir = "/sys/class/power_supply"
)

// power is what the battery check needs from the computer, so tests can stand in for it.
type power struct {
	goos string
	run  func(ctx context.Context, name string, args ...string) ([]byte, error) // runs a command and returns its output
	sys  fs.FS                                                                  // the Linux power-supply folder
}

func (p power) onBattery() bool {
	switch p.goos {
	case "darwin":
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		out, err := p.run(ctx, pmsetPath, "-g", "batt")
		if err != nil {
			return false
		}
		on, _ := parsePmset(string(out))
		return on
	case "linux":
		on, _ := readLinuxPower(p.sys)
		return on
	}
	return false
}

func runCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).Output()
}

// parsePmset reads the output of `pmset -g batt`, whose first line says where the power comes from:
//
//	Now drawing from 'Battery Power'
//
// known is false when the output has no such line.
//
// UNVERIFIED: only the 'AC Power' line was seen on a real Mac. 'Battery Power' and 'UPS Power' are the
// names Apple's IOKit header gives the three power sources (IOPowerSources.h: kIOPMACPowerKey,
// kIOPMBatteryPowerKey, kIOPMUPSPowerKey); pmset printing them was not seen on a machine running on
// battery or on a UPS.
func parsePmset(out string) (onBattery, known bool) {
	const marker = "drawing from '"
	i := strings.Index(out, marker)
	if i < 0 {
		return false, false
	}
	rest := out[i+len(marker):]
	end := strings.Index(rest, "'")
	if end < 0 {
		return false, false
	}
	switch rest[:end] {
	case "AC Power":
		return false, true
	case "Battery Power", "UPS Power": // on a UPS the mains are out: go easy, too
		return true, true
	}
	return false, false
}

// readLinuxPower reads the power supplies Linux lists, one folder each, with small text files inside:
// type (Mains, Battery, USB ...), online (1 or 0) for chargers and status (Discharging, Charging,
// Full ...) for batteries. The computer is on battery when no charger is online and its own battery is
// discharging. known is false when there is nothing to go by.
//
// UNVERIFIED: written from the kernel's description of these files (Documentation/ABI/testing/
// sysfs-class-power) and tested on made-up folders only; it has not been run on a Linux laptop.
func readLinuxPower(sys fs.FS) (onBattery, known bool) {
	entries, err := fs.ReadDir(sys, ".")
	if err != nil {
		return false, false
	}
	read := func(supply, file string) string {
		b, err := fs.ReadFile(sys, supply+"/"+file)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(b))
	}
	chargerOnline, discharging := false, false
	for _, e := range entries {
		name := e.Name()
		switch kind := read(name, "type"); kind {
		case "":
			continue
		case "Battery":
			if read(name, "scope") == "Device" {
				continue // the battery of a mouse or keyboard, not of the computer
			}
			known = true
			if read(name, "status") == "Discharging" {
				discharging = true
			}
		case "UPS":
			continue
		default: // Mains, USB, USB_C, USB_PD, Wireless: something that feeds the computer
			if online := read(name, "online"); online != "" {
				known = true
				if online == "1" {
					chargerOnline = true
				}
			}
		}
	}
	return known && discharging && !chargerOnline, known
}
