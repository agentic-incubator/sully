package schedule

import (
	"context"
	"os"
	"strings"
	"testing"
)

// The archive pass left sully in 0.2.0. Nothing installs its job any more, but a Mac that ran 0.1.1
// may still have one, which would keep calling a command that is gone.

func TestNoPlanInstallsAnArchiveJob(t *testing.T) {
	for _, tg := range []target{mac, linux} {
		for path := range fileMap(t, tg, both()) {
			if strings.Contains(path, "archive") {
				t.Errorf("%s: install writes %s", tg.goos, path)
			}
		}
		for _, argv := range both().commands(tg) {
			if argv[1] == "bootstrap" && strings.Contains(strings.Join(argv, " "), "archive") {
				t.Errorf("%s: install loads the archive job: %v", tg.goos, argv)
			}
		}
	}
}

// writeOldArchiveJob puts a 0.1.1 archive plist where launchd reads it.
func writeOldArchiveJob(t *testing.T, tg target) {
	t.Helper()
	if err := os.MkdirAll(tg.unitDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tg.retiredArchivePath(), []byte("<plist/>"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestInstallTakesAwayTheOldArchiveJob(t *testing.T) {
	tg := tempTarget(t, "darwin")
	(&recorder{}).install(t)
	writeOldArchiveJob(t, tg)
	if !tg.leftoverArchive() {
		t.Fatal("the leftover archive job was not seen")
	}
	if err := both().install(context.Background(), tg); err != nil {
		t.Fatal(err)
	}
	if exists(tg.retiredArchivePath()) || tg.leftoverArchive() {
		t.Error("install left the 0.1.1 archive job in place")
	}
}

func TestRemoveTakesAwayTheOldArchiveJob(t *testing.T) {
	tg := tempTarget(t, "darwin")
	(&recorder{}).install(t)
	writeOldArchiveJob(t, tg)
	if err := tg.uninstall(context.Background()); err != nil {
		t.Fatal(err)
	}
	if exists(tg.retiredArchivePath()) {
		t.Error("remove left the 0.1.1 archive job in place")
	}
	stops := false
	for _, s := range tg.stopSteps() {
		if strings.HasSuffix(strings.Join(s.argv, " "), RetiredArchiveLabel) {
			stops = true
		}
	}
	if !stops {
		t.Error("the stop steps do not unload the old archive job")
	}
}
