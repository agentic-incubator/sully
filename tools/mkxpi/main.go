// Command mkxpi writes sully's Thunderbird add-on as an .xpi file, for the release.
//
//	go run ./tools/mkxpi -o sully-thunderbird-0.3.0.xpi
//
// The add-on's files come from bridges/thunderbird, embedded at build time. The output is the
// same, byte for byte, every time it is built from the same files, so its checksum is stable.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	addon "github.com/agentic-incubator/sully/bridges/thunderbird"
)

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "mkxpi:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("mkxpi", flag.ContinueOnError)
	flags.SetOutput(stderr)
	out := flags.String("o", "", "the file to write, for example sully-thunderbird-0.3.0.xpi")
	version := flags.String("version", "", "fail unless the add-on has this version (a leading v is ignored)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *out == "" || flags.NArg() > 0 {
		return fmt.Errorf("usage: mkxpi -o <file> [-version <x.y.z>]")
	}
	if want := trimV(*version); want != "" && want != addon.Version() {
		return fmt.Errorf("the add-on's manifest.json says version %s but the release is %s; release-please keeps them equal, so check release-please-config.json", addon.Version(), want)
	}
	var buf bytes.Buffer
	if err := addon.WriteXPI(&buf); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(*out), 0o755); err != nil { // #nosec G301 -- a build output folder
		return err
	}
	if err := os.WriteFile(*out, buf.Bytes(), 0o644); err != nil { // #nosec G306 -- a release file, meant to be read by anyone
		return err
	}
	_, err := fmt.Fprintf(stdout, "wrote %s (add-on %s, %d bytes)\n", *out, addon.Version(), buf.Len())
	return err
}

func trimV(v string) string {
	if len(v) > 0 && v[0] == 'v' {
		return v[1:]
	}
	return v
}
