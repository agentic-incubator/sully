// Package config loads and saves sully's settings file (TOML).
//
// Location: $SULLY_CONFIG, else $XDG_CONFIG_HOME/sully/config.toml, else ~/.config/sully/config.toml,
// the same on macOS and Linux. No secret ever lives here: the mail client holds the sign-in, and an API
// key for a cloud engine is read from the environment when it is needed (engine.api_key_env names the
// variable).
//
// The shape follows willy's config package (MIT, same owner).
package config

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Formats sully can deliver a brief in. There is no email delivery for now: sully sends nothing.
const (
	FormatMarkdown = "markdown"
	FormatHTML     = "html"
	FormatObsidian = "obsidian"
	FormatNotion   = "notion"
)

// AllFormats lists every supported delivery format.
var AllFormats = []string{FormatMarkdown, FormatHTML, FormatObsidian, FormatNotion}

// Brief lengths.
const (
	LengthShort    = "short"
	LengthStandard = "standard"
	LengthDetailed = "detailed"
)

// AllLengths lists the brief lengths.
var AllLengths = []string{LengthShort, LengthStandard, LengthDetailed}

// Which mail client sully works through. ClientAuto picks the one that is installed.
const (
	ClientAuto        = "auto"
	ClientAppleMail   = "applemail"
	ClientThunderbird = "thunderbird"
)

// AllClients lists the values of accounts.client.
var AllClients = []string{ClientAuto, ClientAppleMail, ClientThunderbird}

// ActionKeep is the filing-rule action that leaves mail in the Inbox.
const ActionKeep = "keep"

// SectionHeadsUp is the one brief section that can't be skipped.
const SectionHeadsUp = "heads-up"

// ReviewCategories is the fixed list of spending categories in the annual review. It is fixed so that
// one year can be compared with the next.
var ReviewCategories = []string{
	"Travel", "Shopping", "Electronics", "Groceries", "Dining and takeout", "Subscriptions and software",
	"Home", "Utilities and phone", "Health", "Kids and school", "Gifts and donations", "Fees and taxes", "Other",
}

// Config is the whole settings file.
type Config struct {
	Accounts Accounts `toml:"accounts"`
	File     File     `toml:"file"`
	Watch    Watch    `toml:"watch"`
	Calendar Calendar `toml:"calendar"`
	Brief    Brief    `toml:"brief"`
	Rhythms  Rhythms  `toml:"rhythms"`
	Engine   Engine   `toml:"engine"`
	Embed    Embed    `toml:"embed"`
	Archive  Archive  `toml:"archive"`
	Review   Review   `toml:"review"`
	Tools    Tools    `toml:"tools"`
	Obsidian Obsidian `toml:"obsidian"`
	Notion   Notion   `toml:"notion"`
	Views    Views    `toml:"views"`
	Inbox    Inbox    `toml:"inbox"`

	// Lists are named lists of addresses or companies, used in views as "@name".
	Lists map[string]Patterns `toml:"lists"`
	// View holds the person's [[view]] blocks as written. Package view reads and checks them; a broken
	// one is reported and skipped, never a reason for the settings to fail to load.
	View []map[string]any `toml:"-"`
	// ViewProblems are problems with how the views are written that are found while reading the file.
	ViewProblems []string `toml:"-"`
}

// Accounts says which mail accounts sully works with.
type Accounts struct {
	Use    []string `toml:"use"`    // email addresses; empty = every Gmail and Outlook account found
	Client string   `toml:"client"` // auto, applemail or thunderbird
}

// Uses reports whether the account with this address is one sully should work with.
func (a Accounts) Uses(email string) bool {
	if len(a.Use) == 0 {
		return true
	}
	for _, u := range a.Use {
		if strings.EqualFold(strings.TrimSpace(u), strings.TrimSpace(email)) {
			return true
		}
	}
	return false
}

// File is how mail is filed into month folders.
type File struct {
	Delay      Duration `toml:"delay"`       // how long new mail stays in the Inbox; 0 = filed at once
	Folders    string   `toml:"folders"`     // folder name pattern: {yyyy} {mm} {Mon} {Month}
	KeepUnread bool     `toml:"keep_unread"` // file only after the mail was read
	Sent       bool     `toml:"sent"`        // file Sent mail into the same month folders
	Batch      int      `toml:"batch"`       // how many messages to move in one request to the mail client
	Rules      []Rule   `toml:"rule"`        // checked in order; the first rule that matches wins
}

// Rule is one filing override. Every condition that is set must hold for the rule to match; within a
// list, one matching pattern is enough. Patterns may use * for "anything", and ignore upper and lower case.
type Rule struct {
	From    Patterns  `toml:"from,omitempty"`    // the sender's address: "boss@example.com", "*@school.example.org"
	To      Patterns  `toml:"to,omitempty"`      // a recipient's address
	Label   Patterns  `toml:"label,omitempty"`   // a Gmail label or Outlook category
	ListID  Patterns  `toml:"list_id,omitempty"` // a mailing list's List-ID
	Subject Patterns  `toml:"subject,omitempty"` // the subject line: "*invoice*"
	Flagged *bool     `toml:"flagged,omitempty"` // starred (true) or not starred (false)
	Unread  *bool     `toml:"unread,omitempty"`  // not yet read (true) or read (false)
	Action  string    `toml:"action,omitempty"`  // "keep" leaves the mail in the Inbox; "" files it
	Delay   *Duration `toml:"delay,omitempty"`   // a delay for this mail, instead of file.delay
}

// Keeps reports whether the rule leaves matching mail where it is.
func (r Rule) Keeps() bool { return r.Action == ActionKeep }

// HasCondition reports whether the rule says anything about which mail it is for.
func (r Rule) HasCondition() bool {
	return len(r.From)+len(r.To)+len(r.Label)+len(r.ListID)+len(r.Subject) > 0 || r.Flagged != nil || r.Unread != nil
}

// Watch is how often the background service checks for new mail.
type Watch struct {
	Poll      Duration `toml:"poll"`       // how often to check
	IdlePoll  Duration `toml:"idle_poll"`  // how often to check when it is quiet or the computer is on battery
	IdleAfter Duration `toml:"idle_after"` // how long without new mail counts as quiet
}

// Brief is the brief's schedule and recipe. Options of one section live in Sections, written in the
// settings file as a table of their own: [brief.needs-you], [brief.newsletters] and so on.
type Brief struct {
	Every     Duration `toml:"every"`      // how often a brief is written
	At        string   `toml:"at"`         // the time of day for daily or longer intervals: "06:00"
	Days      string   `toml:"days"`       // "mon-sun", "mon-fri", "mon,wed,fri"
	Quiet     string   `toml:"quiet"`      // "22:00-06:00"; "" = no quiet hours
	Skip      []string `toml:"skip"`       // sections to leave out; every section is on otherwise
	Length    string   `toml:"length"`     // short, standard or detailed
	Deliver   []string `toml:"deliver"`    // markdown, html, obsidian, notion
	Order     Order    `toml:"order"`      // "default", or the sections in the order wanted
	OutputDir string   `toml:"output_dir"` // where Markdown and HTML briefs are written
	MyNames   []string `toml:"my_names"`   // names people call you, to spot questions aimed at you

	Sections Sections `toml:"-"`
}

// Section returns the options the person set for one brief section. It is never nil-unsafe: a section
// with no options returns an empty Section whose getters give the fallback.
func (b Brief) Section(name string) Section { return b.Sections[name] }

// Skips reports whether the person left a section out of the brief.
func (b Brief) Skips(section string) bool {
	for _, s := range b.Skip {
		if s == section {
			return true
		}
	}
	return false
}

// Embed is the local embedding model used for topic search.
type Embed struct {
	Enabled  bool   `toml:"enabled"`
	BaseURL  string `toml:"base_url"`  // an OpenAI-compatible server offering /embeddings
	Model    string `toml:"model"`     // the embedding model's name
	Dims     int    `toml:"dims"`      // vector size; 0 = the model's own
	Batch    int    `toml:"batch"`     // messages per request
	MaxChars int    `toml:"max_chars"` // how much of a message's text is embedded, in characters
	// FetchFromMail lets sully ask the mail app for a message whose text is not on this computer when
	// preparing it. Off by default: asking is slow (up to a minute a message in Apple Mail) and makes the
	// app download the message. Off, such a message is prepared from its subject, and the nightly job
	// prepares it again once the mail app has downloaded its text.
	FetchFromMail bool `toml:"fetch_from_mail"`
	// At and Until bound the nightly job that prepares the mail still waiting (`sully embed
	// --scheduled`): it starts at At, stops at Until, and carries on the next night. "02:00" and
	// "06:00"; the stretch may run past midnight.
	At    string `toml:"at"`
	Until string `toml:"until"`
}

// Night is the stretch of the day in which the nightly job prepares mail for search by meaning.
func (e Embed) Night() (Quiet, error) { return ParseQuiet(e.At + "-" + e.Until) }

// Review is the annual review. The categories are fixed in code (ReviewCategories).
type Review struct {
	Skip      []string          `toml:"skip"`      // review sections to leave out
	Currency  string            `toml:"currency"`  // the currency shown first, as a three-letter code; "" = no preference
	Merchants map[string]string `toml:"merchants"` // merchant -> category, to pin a merchant to a category
}

// Tools limits what the model's read-only tools may do.
type Tools struct {
	SQL          bool `toml:"sql"`            // offer the read-only sql tool
	MaxCalls     int  `toml:"max_calls"`      // tool calls allowed for one question
	ReadMaxChars int  `toml:"read_max_chars"` // how much of one message read_message returns
	ResultLimit  int  `toml:"result_limit"`   // rows returned by one tool call
}

// Obsidian is where briefs go in an Obsidian vault.
type Obsidian struct {
	Vault  string `toml:"vault"`
	Folder string `toml:"folder"`
}

// Notion is where briefs go in Notion. The token is read from the NOTION_TOKEN environment variable
// when a brief is delivered; it is never stored.
type Notion struct {
	ParentPage string `toml:"parent_page"` // page ID or URL
}

// Default returns the settings a fresh install starts with.
func Default() Config {
	ollama, _ := FindPreset(PresetOllama)
	return Config{
		Accounts: Accounts{Use: []string{}, Client: ClientAuto},
		File: File{
			Delay:   Duration(time.Minute),
			Folders: "{yyyy}/{mm}",
			Sent:    true,
			Batch:   200,
		},
		Calendar: Calendar{WorkDays: "mon-fri"},
		Watch:    Watch{Poll: Duration(15 * time.Second), IdlePoll: Duration(5 * time.Minute), IdleAfter: Duration(time.Hour)},
		Brief: Brief{
			Every:     Duration(24 * time.Hour),
			At:        "06:00",
			Days:      "mon-sun",
			Quiet:     "22:00-06:00",
			Skip:      []string{},
			Length:    LengthStandard,
			Deliver:   []string{FormatMarkdown},
			Order:     Order{},
			OutputDir: "~/Documents/sully",
			MyNames:   []string{},
		},
		Engine: ollama.Engine,
		Embed: Embed{
			Enabled:  true,
			BaseURL:  "http://127.0.0.1:11434/v1",
			Model:    "nomic-embed-text",
			Batch:    16,
			MaxChars: 5000,
			At:       "02:00",
			Until:    "06:00",
		},
		Rhythms:  Rhythms{Weekly: Weekly{Day: "mon"}},
		Archive:  Archive{Every: ArchiveOnDemand, At: "02:30", Batch: 50},
		Review:   Review{Skip: []string{}},
		Tools:    Tools{MaxCalls: 12, ReadMaxChars: 8000, ResultLimit: 20},
		Obsidian: Obsidian{Folder: "Mail Briefs"},
		Views:    Views{Skip: []string{}},
		Inbox:    Inbox{Bulk: []string{}},
	}
}

// Path returns the settings file's location.
func Path() (string, error) {
	if p := os.Getenv("SULLY_CONFIG"); p != "" {
		return p, nil
	}
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.toml"), nil
}

// Dir returns sully's settings folder: $XDG_CONFIG_HOME/sully, else ~/.config/sully.
func Dir() (string, error) {
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "sully"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "sully"), nil
}

// Expand turns a leading ~ into the home folder.
func Expand(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[1:])
		}
	}
	return p
}
