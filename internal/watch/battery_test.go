package watch

import (
	"context"
	"errors"
	"testing"
	"testing/fstest"
)

// Recorded `pmset -g batt` output. The plugged-in laptop sample is from a real run on macOS (with the
// battery id changed); the others follow the same layout.
const (
	pmsetPluggedIn = "Now drawing from 'AC Power'\n -InternalBattery-0 (id=1234567)\t100%; charged; 0:00 remaining present: true\n"
	pmsetCharging  = "Now drawing from 'AC Power'\n -InternalBattery-0 (id=1234567)\t62%; charging; 1:05 remaining present: true\n"
	pmsetOnBattery = "Now drawing from 'Battery Power'\n -InternalBattery-0 (id=1234567)\t87%; discharging; 4:12 remaining present: true\n"
	pmsetDesktop   = "Now drawing from 'AC Power'\n"
	pmsetOnUPS     = "Now drawing from 'UPS Power'\n -Back-UPS ES 700 (id=7654321)\t95%; discharging; 0:40 remaining present: true\n"
)

func TestParsePmset(t *testing.T) {
	cases := []struct {
		name, out   string
		want, known bool
	}{
		{"laptop plugged in and full", pmsetPluggedIn, false, true},
		{"laptop plugged in and charging", pmsetCharging, false, true},
		{"laptop on battery", pmsetOnBattery, true, true},
		{"desktop", pmsetDesktop, false, true},
		{"desktop running from a UPS", pmsetOnUPS, true, true},
		{"empty output", "", false, false},
		{"an unknown source", "Now drawing from 'Solar Power'\n", false, false},
		{"a cut-off line", "Now drawing from 'Battery Pow", false, false},
		{"something else entirely", "pmset: command not understood\n", false, false},
	}
	for _, tc := range cases {
		if got, known := parsePmset(tc.out); got != tc.want || known != tc.known {
			t.Errorf("%s: on battery %v, known %v; want %v, %v", tc.name, got, known, tc.want, tc.known)
		}
	}
}

func file(text string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(text + "\n")} }

func TestReadLinuxPower(t *testing.T) {
	cases := []struct {
		name        string
		sys         fstest.MapFS
		want, known bool
	}{
		{"laptop plugged in", fstest.MapFS{
			"AC/type": file("Mains"), "AC/online": file("1"),
			"BAT0/type": file("Battery"), "BAT0/status": file("Charging"), "BAT0/capacity": file("62"),
		}, false, true},
		{"laptop plugged in and full", fstest.MapFS{
			"AC/type": file("Mains"), "AC/online": file("1"),
			"BAT0/type": file("Battery"), "BAT0/status": file("Full"),
		}, false, true},
		{"laptop on battery", fstest.MapFS{
			"AC/type": file("Mains"), "AC/online": file("0"),
			"BAT0/type": file("Battery"), "BAT0/status": file("Discharging"),
		}, true, true},
		{"laptop on a USB-C charger", fstest.MapFS{
			"ucsi-source-psy-USBC000:001/type": file("USB"), "ucsi-source-psy-USBC000:001/online": file("1"),
			"BAT1/type": file("Battery"), "BAT1/status": file("Not charging"),
		}, false, true},
		{"laptop with the USB-C charger unplugged", fstest.MapFS{
			"ucsi-source-psy-USBC000:001/type": file("USB"), "ucsi-source-psy-USBC000:001/online": file("0"),
			"BAT1/type": file("Battery"), "BAT1/status": file("Discharging"),
		}, true, true},
		{"battery only, discharging", fstest.MapFS{
			"BAT0/type": file("Battery"), "BAT0/status": file("Discharging"),
		}, true, true},
		{"desktop with a wireless mouse running down", fstest.MapFS{
			"hidpp_battery_0/type": file("Battery"), "hidpp_battery_0/scope": file("Device"), "hidpp_battery_0/status": file("Discharging"),
		}, false, false},
		{"laptop plugged in, with a wireless mouse running down", fstest.MapFS{
			"AC/type": file("Mains"), "AC/online": file("1"),
			"BAT0/type": file("Battery"), "BAT0/scope": file("System"), "BAT0/status": file("Full"),
			"hidpp_battery_0/type": file("Battery"), "hidpp_battery_0/scope": file("Device"), "hidpp_battery_0/status": file("Discharging"),
		}, false, true},
		{"desktop: no power supplies listed", fstest.MapFS{}, false, false},
		{"a supply sully can't read", fstest.MapFS{"odd/uevent": file("POWER_SUPPLY_NAME=odd")}, false, false},
	}
	for _, tc := range cases {
		if got, known := readLinuxPower(tc.sys); got != tc.want || known != tc.known {
			t.Errorf("%s: on battery %v, known %v; want %v, %v", tc.name, got, known, tc.want, tc.known)
		}
	}
}

func TestOnBatteryByOperatingSystem(t *testing.T) {
	pmset := func(out string, err error) func(context.Context, string, ...string) ([]byte, error) {
		return func(_ context.Context, name string, args ...string) ([]byte, error) {
			if name != "/usr/bin/pmset" || len(args) != 2 || args[0] != "-g" || args[1] != "batt" {
				t.Errorf("ran %s %v, want /usr/bin/pmset -g batt", name, args)
			}
			return []byte(out), err
		}
	}
	never := func(context.Context, string, ...string) ([]byte, error) {
		t.Error("no command should be run on this system")
		return nil, nil
	}
	discharging := fstest.MapFS{"BAT0/type": file("Battery"), "BAT0/status": file("Discharging")}
	cases := []struct {
		name string
		p    power
		want bool
	}{
		{"mac on battery", power{goos: "darwin", run: pmset(pmsetOnBattery, nil), sys: fstest.MapFS{}}, true},
		{"mac plugged in", power{goos: "darwin", run: pmset(pmsetPluggedIn, nil), sys: discharging}, false},
		{"mac where pmset fails", power{goos: "darwin", run: pmset(pmsetOnBattery, errors.New("exit status 1")), sys: fstest.MapFS{}}, false},
		{"mac where pmset says something new", power{goos: "darwin", run: pmset("unexpected", nil), sys: fstest.MapFS{}}, false},
		{"linux on battery", power{goos: "linux", run: never, sys: discharging}, true},
		{"linux with nothing to read", power{goos: "linux", run: never, sys: fstest.MapFS{}}, false},
		{"another system", power{goos: "plan9", run: never, sys: discharging}, false},
	}
	for _, tc := range cases {
		if got := tc.p.onBattery(); got != tc.want {
			t.Errorf("%s: on battery = %v, want %v", tc.name, got, tc.want)
		}
	}
}
