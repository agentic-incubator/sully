package schedule

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/agentic-incubator/sully/internal/config"
)

func withArchive(every, at, day string) Plan {
	p := both()
	p.Archive = config.Archive{Every: every, At: at, Day: day, Batch: 50}
	return p
}

// calendarOf returns the archive plist's StartCalendarInterval as "Day=15 Hour=2 Minute=30".
func calendarOf(t *testing.T, doc string) string {
	t.Helper()
	cal, ok := decodePlist(t, doc)["StartCalendarInterval"].(map[string]any)
	if !ok {
		t.Fatalf("no single StartCalendarInterval entry:\n%s", doc)
	}
	var parts []string
	for _, k := range []string{"Day", "Weekday", "Hour", "Minute"} {
		if v, ok := cal[k]; ok {
			parts = append(parts, fmt.Sprintf("%s=%v", k, v))
		}
	}
	if len(parts) != len(cal) {
		t.Errorf("unexpected keys in %v", cal)
	}
	return strings.Join(parts, " ")
}

func TestArchivePlistForEachCadence(t *testing.T) {
	for _, tc := range []struct {
		every, at, day, want string
	}{
		{"nightly", "02:30", "", "Hour=2 Minute=30"},
		{"weekly", "03:15", "friday", "Weekday=5 Hour=3 Minute=15"},
		{"weekly", "02:30", "", "Weekday=1 Hour=2 Minute=30"}, // Monday unless set
		{"weekly", "02:30", "sun", "Weekday=0 Hour=2 Minute=30"},
		{"monthly", "02:30", "15", "Day=15 Hour=2 Minute=30"},
		{"monthly", "23:05", "", "Day=1 Hour=23 Minute=5"},
	} {
		t.Run(tc.every+"-"+tc.day, func(t *testing.T) {
			files := fileMap(t, mac, withArchive(tc.every, tc.at, tc.day))
			doc, ok := files[ArchiveLabel+".plist"]
			if !ok {
				t.Fatalf("no archive plist among %v", keys(files))
			}
			if got := calendarOf(t, doc); got != tc.want {
				t.Errorf("StartCalendarInterval = %s, want %s", got, tc.want)
			}
			v := decodePlist(t, doc)
			args := fmt.Sprint(v["ProgramArguments"])
			if args != "[/opt/homebrew/bin/sully archive --scheduled]" {
				t.Errorf("ProgramArguments = %s", args)
			}
			if v["Label"] != ArchiveLabel || !strings.HasSuffix(fmt.Sprint(v["StandardOutPath"]), "/archive.log") {
				t.Errorf("label %v, log %v", v["Label"], v["StandardOutPath"])
			}
			if _, keep := v["KeepAlive"]; keep {
				t.Error("the archive pass must not be kept alive")
			}
		})
	}
}

func TestArchiveOnlyWhenScheduledAndOnlyOnMac(t *testing.T) {
	for _, every := range []string{"", "on-demand"} {
		if files := fileMap(t, mac, withArchive(every, "02:30", "")); len(files) != 2 {
			t.Errorf("every %q: %v, want only the watcher and the brief", every, keys(files))
		}
	}
	if files := fileMap(t, linux, withArchive("nightly", "02:30", "")); len(files) != 3 {
		t.Errorf("Linux: %v, want the watcher, the brief and its timer only", keys(files))
	}
	for _, f := range linux.allPaths() {
		if strings.Contains(f, "archive") {
			t.Errorf("Linux tidies up %s", f)
		}
	}
	// The archive pass on its own is something to schedule on a Mac, and nothing on Linux.
	alone := Plan{Sully: "/usr/local/bin/sully", Archive: config.Archive{Every: "nightly", At: "02:30", Batch: 50}}
	if _, err := alone.files(mac); err != nil {
		t.Errorf("archive alone on a Mac: %v", err)
	}
	if _, err := alone.files(linux); err == nil || !strings.Contains(err.Error(), "nothing to schedule") {
		t.Errorf("archive alone on Linux: %v", err)
	}
}

func TestArchiveCommands(t *testing.T) {
	got := withArchive("weekly", "03:15", "friday").commands(mac)
	if !reflect.DeepEqual(got[0], []string{"launchctl", "bootout", "gui/501/" + ArchiveLabel}) {
		t.Errorf("first command %v, want the archive pass stopped", got[0])
	}
	last := got[len(got)-1]
	if want := []string{"launchctl", "bootstrap", "gui/501", "/Users/dana/Library/LaunchAgents/" + ArchiveLabel + ".plist"}; !reflect.DeepEqual(last, want) {
		t.Errorf("last command %v, want %v", last, want)
	}
	for _, argv := range withArchive("on-demand", "02:30", "").commands(mac) {
		if argv[1] == "bootstrap" && strings.Contains(strings.Join(argv, " "), "archive") {
			t.Errorf("on-demand loads the archive pass: %v", argv)
		}
	}
}

func TestOnDemandRemovesTheArchivePlist(t *testing.T) {
	tg := tempTarget(t, "darwin")
	(&recorder{}).install(t)
	if err := withArchive("nightly", "02:30", "").install(context.Background(), tg); err != nil {
		t.Fatal(err)
	}
	if !exists(tg.archivePath()) {
		t.Fatal("the archive plist was not written")
	}
	if err := withArchive("on-demand", "02:30", "").install(context.Background(), tg); err != nil {
		t.Fatal(err)
	}
	if exists(tg.archivePath()) {
		t.Error("the archive plist is still there after archive.every went back to on-demand")
	}
}

func TestPlutilAcceptsTheArchivePlists(t *testing.T) {
	plutil, err := exec.LookPath("plutil")
	if err != nil {
		t.Skip("plutil is not on this computer (it is part of macOS)")
	}
	dir := t.TempDir()
	for _, p := range []Plan{withArchive("nightly", "02:30", ""), withArchive("weekly", "02:30", "fri"), withArchive("monthly", "02:30", "28")} {
		doc := fileMap(t, mac, p)[ArchiveLabel+".plist"]
		path := filepath.Join(dir, "archive.plist")
		if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(plutil, "-lint", path).CombinedOutput(); err != nil {
			t.Errorf("plutil rejects the %s plist: %s", p.Archive.Every, out)
		}
	}
}
