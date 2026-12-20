package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/agentic-incubator/sully/internal/atomicfile"
	"github.com/agentic-incubator/sully/internal/view"
)

const fileHeader = "# sully settings. Change with `sully config set <key> <value>`, or edit by hand.\n" +
	"# No password or API key belongs here: the mail client holds the sign-in, and an API key\n" +
	"# is read from the environment variable named in engine.api_key_env.\n\n"

// Load reads the settings file, filling anything missing with defaults. A missing file is not an error.
func Load() (Config, error) {
	p, err := Path()
	if err != nil {
		return Config{}, err
	}
	return LoadFile(p)
}

// LoadFile reads a specific settings file.
func LoadFile(p string) (Config, error) {
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return Default(), nil
	}
	if err != nil {
		return Default(), err
	}
	c, err := Parse(b)
	if err != nil {
		return c, fmt.Errorf("settings file %s: %w", p, err)
	}
	return c, nil
}

// Parse reads settings from TOML text, on top of the defaults, and checks them. A setting sully does
// not know is an error, so a typing mistake can't quietly change what sully does. The [file] and
// [archive] sections of a 0.1.1 file are the exception: they are listed in Retired and ignored.
func Parse(data []byte) (Config, error) {
	c := Default()
	md, err := toml.Decode(string(data), &c)
	if err != nil {
		return c, err
	}
	sections, err := decodeSections(data)
	if err != nil {
		return c, err
	}
	c.Brief.Sections = sections
	if c.View, c.ViewProblems, err = decodeViews(data); err != nil {
		return c, err
	}

	if md.IsDefined("email") {
		return c, ErrNoEmailDelivery // an [email] table, from before email delivery was put off
	}
	var unknown []string
	retired := map[string]bool{}
	for _, key := range md.Undecoded() {
		if isRetiredSection(key[0]) {
			retired[key[0]] = true // [file] or [archive] from 0.1.1: read, ignored, named in a notice
			continue
		}
		if key[0] == "view" {
			continue // the [[view]] blocks: read by decodeViews and checked by package view
		}
		if len(key) >= 2 && key[0] == "brief" {
			if _, isSection := sections[key[1]]; isSection {
				continue // a section's own table: carried in Brief.Sections
			}
		}
		unknown = append(unknown, key.String())
	}
	for name := range retired {
		c.Retired = append(c.Retired, name)
	}
	if dropRetiredBriefSection(&c.Brief) {
		c.Retired = append(c.Retired, retiredBriefSection)
	}
	sort.Strings(c.Retired)
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return c, fmt.Errorf("sully does not know the setting %s: check the spelling, or run `sully config get` to see every setting", strings.Join(unknown, ", "))
	}
	return c, c.Validate()
}

// decodeSections collects the tables under [brief]: each one holds the options of one brief section.
// The plain keys under [brief] (every, at, skip ...) are decoded into the Brief struct by the caller.
func decodeSections(data []byte) (Sections, error) {
	var raw struct {
		Brief map[string]any `toml:"brief"`
	}
	if _, err := toml.Decode(string(data), &raw); err != nil {
		return nil, err
	}
	var out Sections
	for name, v := range raw.Brief {
		table, ok := v.(map[string]any)
		if !ok {
			continue
		}
		section := Section{}
		for key, value := range table {
			norm, err := normalizeOption(value)
			if err != nil {
				return nil, fmt.Errorf("brief.%s.%s %w", name, key, err)
			}
			section[key] = norm
		}
		if out == nil {
			out = Sections{}
		}
		out[name] = section
	}
	return out, nil
}

// Marshal writes the settings as TOML text, the way Save stores them.
func Marshal(c Config) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString(fileHeader)
	encode := func(v any) error {
		enc := toml.NewEncoder(&buf)
		enc.Indent = ""
		return enc.Encode(v)
	}
	head := struct {
		Accounts Accounts `toml:"accounts"`
		Watch    Watch    `toml:"watch"`
		Calendar Calendar `toml:"calendar"`
		Brief    Brief    `toml:"brief"`
	}{c.Accounts, c.Watch, c.Calendar, c.Brief}
	if err := encode(head); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(c.Brief.Sections))
	for name, section := range c.Brief.Sections {
		if len(section) > 0 {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		if !plainName.MatchString(name) {
			return nil, fmt.Errorf("brief section name %q can't be saved: use lowercase letters, digits and dashes", name)
		}
		buf.WriteString("\n[brief." + name + "]\n")
		if err := encode(map[string]any(c.Brief.Sections[name])); err != nil {
			return nil, err
		}
	}
	tail := struct {
		Rhythms  Rhythms  `toml:"rhythms"`
		Engine   Engine   `toml:"engine"`
		Embed    Embed    `toml:"embed"`
		Review   Review   `toml:"review"`
		Tools    Tools    `toml:"tools"`
		Obsidian Obsidian `toml:"obsidian"`
		Notion   Notion   `toml:"notion"`
	}{c.Rhythms, c.Engine, c.Embed, c.Review, c.Tools, c.Obsidian, c.Notion}
	buf.WriteString("\n")
	if err := encode(tail); err != nil {
		return nil, err
	}
	views := struct {
		Views Views `toml:"views"`
		Inbox Inbox `toml:"inbox"`
	}{c.Views, c.Inbox}
	buf.WriteString("\n")
	if err := encode(views); err != nil {
		return nil, err
	}
	if len(c.Lists) > 0 {
		buf.WriteString("\n")
		if err := encode(struct {
			Lists map[string]Patterns `toml:"lists"`
		}{c.Lists}); err != nil {
			return nil, err
		}
	}
	for _, v := range c.View {
		block, err := view.FormatRaw(v)
		if err != nil {
			return nil, fmt.Errorf("a [[view]] block can't be saved: %w", err)
		}
		buf.WriteString("\n" + block)
	}
	return buf.Bytes(), nil
}

// Save writes the settings file with owner-only permissions.
func Save(c Config) error {
	p, err := Path()
	if err != nil {
		return err
	}
	return SaveFile(p, c)
}

// SaveFile checks the settings and writes them to a specific file. The file is written beside its final
// place and then moved over it, so a crash never leaves half a settings file. The folder is created
// with mode 0700 and the file with 0600.
func SaveFile(p string, c Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	data, err := Marshal(c)
	if err != nil {
		return err
	}
	if target, err := filepath.EvalSymlinks(p); err == nil {
		p = target // keep a linked settings file linked
	}
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return atomicfile.Write(p, data, 0o600)
}
