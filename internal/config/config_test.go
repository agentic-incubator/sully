package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// designTOML is the settings text from the design: the filing overrides and the recipe. One line
// differs from the design: brief.deliver names html where the design had email, because email delivery
// was put off (see TestEmailDeliveryIsRefused).
const designTOML = `
[file]
delay = "1m"            # 0 = instant
folders = "{yyyy}/{mm}" # nested; "{yyyy}/{mm} {Mon}" gives 2026/12 Dec
keep_unread = false     # true = file only after you've read it
sent = true             # file Sent mail into the same month folders

[[file.rule]]           # leave these in the Inbox
from = ["boss@example.com", "*@school.example.org"]
action = "keep"

[[file.rule]]           # file starred mail only after a week
flagged = true
delay = "7d"

[brief]
every = "24h"
at = "06:00"
days = "mon-sun"
quiet = "22:00-06:00"           # hourly briefs skip these hours
skip = []                        # every section is on; list any to leave out
length = "standard"              # short | standard | detailed
deliver = ["markdown", "html"]   # markdown, html, obsidian, notion
order = "default"                # or a list of sections, to change the order

[brief.needs-you]
vip = ["*@acme.example", "partner@example.com"]

[brief.subscriptions]
renewals_within = "14d"

[brief.newsletters]
mode = "headlines"               # headlines | count | off
`

func TestDefaultIsValid(t *testing.T) {
	c := Default()
	if err := c.Validate(); err != nil {
		t.Fatalf("the default settings must be valid: %v", err)
	}
	if !c.Engine.LocalOnly || !c.Engine.IsLocal() {
		t.Error("a fresh install must be local-only with an engine on this computer")
	}
	if c.Engine.Tools || c.Tools.SQL {
		t.Error("engine.tools and tools.sql must be off by default")
	}
	if c.File.Delay.Std() != time.Minute || c.File.Folders != "{yyyy}/{mm}" || c.File.Batch != 200 || !c.File.Sent {
		t.Errorf("filing defaults are wrong: %+v", c.File)
	}
	if c.Watch.Poll.Std() != 15*time.Second || c.Watch.IdlePoll.Std() != 5*time.Minute || c.Watch.IdleAfter.Std() != time.Hour {
		t.Errorf("watch defaults are wrong: %+v", c.Watch)
	}
}

func TestPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cases := []struct {
		name, sully, xdg, want string
	}{
		{"SULLY_CONFIG wins", "/elsewhere/my.toml", "/xdg", "/elsewhere/my.toml"},
		{"XDG_CONFIG_HOME next", "", "/xdg", "/xdg/sully/config.toml"},
		{"home folder last", "", "", filepath.Join(home, ".config", "sully", "config.toml")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("SULLY_CONFIG", tc.sully)
			t.Setenv("XDG_CONFIG_HOME", tc.xdg)
			got, err := Path()
			if err != nil || got != tc.want {
				t.Errorf("Path() = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestLoadMissingFileGivesDefaults(t *testing.T) {
	c, err := LoadFile(filepath.Join(t.TempDir(), "none.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(c, Default()) {
		t.Errorf("a missing settings file must give the defaults, got %+v", c)
	}
}

func TestParseDesignSettings(t *testing.T) {
	c, err := Parse([]byte(designTOML))
	if err != nil {
		t.Fatal(err)
	}
	if got := len(c.File.Rules); got != 2 {
		t.Fatalf("want 2 filing rules, got %d", got)
	}
	keep := c.File.Rules[0]
	if !keep.Keeps() || !reflect.DeepEqual(keep.From, Patterns{"boss@example.com", "*@school.example.org"}) {
		t.Errorf("first rule should keep mail from two senders, got %+v", keep)
	}
	starred := c.File.Rules[1]
	if starred.Flagged == nil || !*starred.Flagged || starred.Delay == nil || starred.Delay.Std() != 7*24*time.Hour || starred.Keeps() {
		t.Errorf("second rule should delay starred mail by a week, got %+v", starred)
	}
	if !reflect.DeepEqual(c.Brief.Deliver, []string{"markdown", "html"}) || !c.Brief.Order.IsDefault() || c.Brief.Every.Std() != 24*time.Hour {
		t.Errorf("brief settings are wrong: %+v", c.Brief)
	}
	want := Sections{
		"needs-you":     {"vip": []string{"*@acme.example", "partner@example.com"}},
		"subscriptions": {"renewals_within": "14d"},
		"newsletters":   {"mode": "headlines"},
	}
	if !reflect.DeepEqual(c.Brief.Sections, want) {
		t.Errorf("section options = %#v, want %#v", c.Brief.Sections, want)
	}
	if got := c.Brief.Section("needs-you").Strings("vip"); len(got) != 2 {
		t.Errorf("needs-you vip = %v", got)
	}
	if got := c.Brief.Section("subscriptions").Duration("renewals_within", 0); got.Std() != 14*24*time.Hour {
		t.Errorf("renewals_within = %v", got)
	}
	if got := c.Brief.Section("waiting-on").Duration("after", Duration(72*time.Hour)); got.String() != "3d" {
		t.Errorf("an option that is not set must give the fallback, got %v", got)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	first, err := Parse([]byte(designTOML))
	if err != nil {
		t.Fatal(err)
	}
	first.Brief.Order = Order{"money", "needs-you"}
	first.Review.Merchants = map[string]string{"Northwind Market": "Groceries"}
	first.Brief.Sections["money"] = Section{"min_amount": 5.5, "totals": true}
	first.Brief.Sections["threads"] = Section{"max": int64(8)}
	unread := true
	first.File.Rules = append(first.File.Rules, Rule{Subject: Patterns{"[list] *"}, Unread: &unread, ListID: Patterns{"*.lists.example.org"}})

	dir := filepath.Join(t.TempDir(), "nested", "sully")
	path := filepath.Join(dir, "config.toml")
	if err := SaveFile(path, first); err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"[brief.needs-you]", "[brief.money]", "[[file.rule]]", `order = ["money", "needs-you"]`, `delay = "7d"`, `"Northwind Market" = "Groceries"`} {
		if !strings.Contains(string(text), want) {
			t.Errorf("saved file should contain %q:\n%s", want, text)
		}
	}
	if strings.Contains(string(text), "sections") {
		t.Errorf("section options must be saved as [brief.<section>] tables:\n%s", text)
	}
	second, err := LoadFile(path)
	if err != nil {
		t.Fatalf("the saved file must load again: %v\n%s", err, text)
	}
	if !reflect.DeepEqual(first, second) {
		t.Errorf("settings changed in a save and load:\nbefore %#v\nafter  %#v", first, second)
	}

	// Saving the defaults and loading them back changes nothing either.
	if err := SaveFile(path, Default()); err != nil {
		t.Fatal(err)
	}
	again, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again, Default()) {
		t.Errorf("defaults changed in a save and load:\nwant %#v\ngot  %#v", Default(), again)
	}
}

func TestSaveIsPrivateAndAtomic(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sully")
	path := filepath.Join(dir, "config.toml")
	if err := SaveFile(path, Default()); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("settings file mode = %v, want 0600", info.Mode().Perm())
	}
	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if dirInfo.Mode().Perm() != 0o700 {
		t.Errorf("settings folder mode = %v, want 0700", dirInfo.Mode().Perm())
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("only the settings file should be left behind, found %d files", len(entries))
	}

	bad := Default()
	bad.File.Batch = 0
	if err := SaveFile(path, bad); err == nil {
		t.Error("settings that would not load must not be saved")
	}
	if c, err := LoadFile(path); err != nil || c.File.Batch != 200 {
		t.Errorf("a refused save must leave the old file alone: %v, batch %d", err, c.File.Batch)
	}
}

func TestSaveThroughEnvPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "custom.toml")
	t.Setenv("SULLY_CONFIG", path)
	c := Default()
	if err := c.Set("file.delay", "0"); err != nil {
		t.Fatal(err)
	}
	if err := Save(c); err != nil {
		t.Fatal(err)
	}
	got, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if got.File.Delay != 0 {
		t.Errorf("file.delay = %v, want 0", got.File.Delay)
	}
}

func TestNoSecretsOnDisk(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "made-up-key-value-123")
	c := Default()
	openai, _ := FindPreset(PresetOpenAI)
	c.Engine = openai.Engine
	c.Engine.Model = "some-model"
	c.Embed.Enabled = false
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := c.Engine.APIKey(); got != "made-up-key-value-123" {
		t.Errorf("APIKey() = %q, want the value from the environment", got)
	}
	text, err := Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(text), "made-up-key-value-123") {
		t.Error("the API key must never be written to the settings file")
	}
	if !strings.Contains(string(text), `api_key_env = "OPENAI_API_KEY"`) {
		t.Errorf("the settings file should name the environment variable:\n%s", text)
	}
	for _, pasted := range []string{"sk-made-up-0123456789abcdef", "xai-MadeUpKey123", "Bearer abc"} {
		if err := c.Set("engine.api_key_env", pasted); err == nil {
			t.Errorf("a pasted key (%q) must be refused as engine.api_key_env", pasted)
		}
	}
	if c.Engine.APIKeyEnv != "OPENAI_API_KEY" {
		t.Errorf("a refused Set must change nothing, got %q", c.Engine.APIKeyEnv)
	}
}

func TestParseRejects(t *testing.T) {
	cases := []struct {
		name, toml, wantInError string
	}{
		{"unknown delivery format", "[brief]\ndeliver = [\"markdown\", \"fax\"]", "fax"},
		{"bad duration", "[file]\ndelay = \"soon\"", "length of time"},
		{"bare number duration", "[file]\ndelay = 5", "length of time"},
		{"folders without year", "[file]\nfolders = \"{mm}\"", "{yyyy}"},
		{"folders without month", "[file]\nfolders = \"{yyyy}\"", "month"},
		{"folders with unknown token", "[file]\nfolders = \"{yyyy}/{mm}/{dd}\"", "{dd}"},
		{"folders with empty level", "[file]\nfolders = \"{yyyy}//{mm}\"", "empty folder name"},
		{"rule with no condition", "[[file.rule]]\naction = \"keep\"", "no condition"},
		{"rule with only a delay", "[[file.rule]]\ndelay = \"7d\"", "no condition"},
		{"unknown rule action", "[[file.rule]]\nfrom = [\"a@example.com\"]\naction = \"delete\"", "action"},
		{"rule that keeps and delays", "[[file.rule]]\nfrom = \"a@example.com\"\naction = \"keep\"\ndelay = \"1d\"", "keep"},
		{"rule with empty pattern", "[[file.rule]]\nfrom = [\"\"]", "empty pattern"},
		{"mistyped rule condition", "[[file.rule]]\nfrom = \"a@example.com\"\nflaged = true", "file.rule.flaged"},
		{"mistyped setting", "[file]\ndealy = \"0\"", "file.dealy"},
		{"local only with cloud engine", "[engine]\npreset = \"openai\"\nbase_url = \"https://api.openai.com/v1\"\nlocal_only = true", "local_only"},
		{"local only with engine on another computer", "[engine]\nbase_url = \"http://192.168.1.20:11434/v1\"", "local_only"},
		{"local only with claude code", "[engine]\npreset = \"claude-code\"", "local_only"},
		{"local only with cloud embeddings", "[embed]\nbase_url = \"https://api.example.com/v1\"", "embed.base_url"},
		{"plain http over the internet", "[engine]\nlocal_only = false\nbase_url = \"http://api.example.com/v1\"", "unencrypted"},
		{"password in the address", "[engine]\nbase_url = \"http://dana:hunter2@127.0.0.1:11434/v1\"", "secrets"},
		{"unknown preset", "[engine]\npreset = \"hal\"", "hal"},
		{"batch too small", "[file]\nbatch = 0", "file.batch"},
		{"bad clock", "[brief]\nat = \"6am\"", "brief.at"},
		{"bad days", "[brief]\ndays = \"weekdays\"", "brief.days"},
		{"bad quiet hours", "[brief]\nquiet = \"night\"", "brief.quiet"},
		{"bad length", "[brief]\nlength = \"epic\"", "brief.length"},
		{"skipping heads-up", "[brief]\nskip = [\"heads-up\"]", "heads-up"},
		{"order as a wrong word", "[brief]\norder = \"random\"", "brief.order"},
		{"section option of the wrong type", "[brief.needs-you]\nvip = 3", "brief.needs-you.vip"},
		{"section option with a bad duration", "[brief.waiting-on]\nafter = \"later\"", "brief.waiting-on.after"},
		{"nested table in a section", "[brief.money.extra]\na = 1", "brief.money.extra"},
		{"unknown client", "[accounts]\nclient = \"pine\"", "accounts.client"},
		{"account that is not an address", "[accounts]\nuse = [\"Dana\"]", "accounts.use"},
		{"merchant with unknown category", "[review.merchants]\n\"Northwind Market\" = \"Snacks\"", "Snacks"},
		{"poll too fast", "[watch]\npoll = \"0\"", "watch.poll"},
		{"idle poll faster than poll", "[watch]\npoll = \"10m\"", "watch.idle_poll"},
		{"too many tool calls", "[tools]\nmax_calls = 0", "tools.max_calls"},
		{"broken toml", "[file\ndelay = 1", "toml"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.toml))
			if err == nil {
				t.Fatalf("expected an error for:\n%s", tc.toml)
			}
			if !strings.Contains(err.Error(), tc.wantInError) {
				t.Errorf("error %q should mention %q", err, tc.wantInError)
			}
		})
	}
}

// There is no email delivery for now. Settings that still ask for it get one plain sentence, whichever
// way they ask.
func TestEmailDeliveryIsRefused(t *testing.T) {
	const want = "email delivery isn't available yet; use markdown, html, obsidian or notion"
	for name, text := range map[string]string{
		"email in brief.deliver": "[brief]\ndeliver = [\"markdown\", \"email\"]",
		"an [email] table":       "[email]\nto = \"dana@example.com\"",
		"an empty [email] table": "[email]\n",
		"both":                   "[brief]\ndeliver = [\"email\"]\n\n[email]\nto = \"dana@example.com\"",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(text))
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("Parse error = %v, want it to say %q", err, want)
			}
			if !errors.Is(err, ErrNoEmailDelivery) {
				t.Errorf("the error should be ErrNoEmailDelivery, got %v", err)
			}
			if strings.Contains(err.Error(), "does not know the setting") {
				t.Errorf("the error should be the plain sentence, not the unknown-setting one: %v", err)
			}
		})
	}

	c := Default()
	for _, key := range []string{"email.to", "email"} {
		if err := c.Set(key, "dana@example.com"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Set(%q) error = %v, want %q", key, err, want)
		}
		if _, err := c.Get(key); !errors.Is(err, ErrNoEmailDelivery) {
			t.Errorf("Get(%q) error = %v, want ErrNoEmailDelivery", key, err)
		}
	}
	if err := c.Set("brief.deliver", "markdown,email"); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("Set(brief.deliver, email) error = %v, want %q", err, want)
	}
	if !reflect.DeepEqual(c.Brief.Deliver, []string{FormatMarkdown}) {
		t.Errorf("a refused Set must change nothing, got %v", c.Brief.Deliver)
	}
	for _, f := range AllFormats {
		if f == "email" {
			t.Error("email must not be a delivery format")
		}
	}
	if keys := strings.Join(c.Keys(), "\n"); strings.Contains(keys, "email") {
		t.Errorf("Keys() must not list an email setting:\n%s", keys)
	}
	text, err := Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(text), "[email]") {
		t.Errorf("a saved settings file must not have an [email] table:\n%s", text)
	}
}

func TestParseAccepts(t *testing.T) {
	cases := []struct {
		name, toml string
		check      func(t *testing.T, c Config)
	}{
		{"unquoted zero delay", "[file]\ndelay = 0", func(t *testing.T, c Config) {
			if c.File.Delay != 0 {
				t.Errorf("delay = %v", c.File.Delay)
			}
		}},
		{"rule pattern as one string", "[[file.rule]]\nfrom = \"boss@example.com\"\naction = \"keep\"", func(t *testing.T, c Config) {
			if !reflect.DeepEqual(c.File.Rules[0].From, Patterns{"boss@example.com"}) {
				t.Errorf("from = %v", c.File.Rules[0].From)
			}
		}},
		{"rule with a zero delay", "[[file.rule]]\nlabel = [\"Receipts\"]\ndelay = 0", func(t *testing.T, c Config) {
			if d := c.File.Rules[0].Delay; d == nil || *d != 0 {
				t.Errorf("delay = %v", d)
			}
		}},
		{"rule for read mail that is not starred", "[[file.rule]]\nunread = false\nflagged = false\ndelay = \"2w\"", func(t *testing.T, c Config) {
			r := c.File.Rules[0]
			if r.Unread == nil || *r.Unread || r.Flagged == nil || *r.Flagged {
				t.Errorf("rule = %+v", r)
			}
		}},
		{"folder pattern with month name", "[file]\nfolders = \"{yyyy}/{mm} {Mon}\"", nil},
		{"order as a list", "[brief]\norder = [\"money\", \"needs-you\"]", func(t *testing.T, c Config) {
			if !reflect.DeepEqual(c.Brief.Order, Order{"money", "needs-you"}) {
				t.Errorf("order = %v", c.Brief.Order)
			}
		}},
		{"no quiet hours", "[brief]\nquiet = \"\"\nevery = \"1h\"", nil},
		{"a section the design does not name yet", "[brief.pets]\nphotos = true\nlimit = 3", func(t *testing.T, c Config) {
			s := c.Brief.Section("pets")
			if !s.Bool("photos", false) || s.Int("limit", 0) != 3 {
				t.Errorf("pets = %#v", s)
			}
		}},
		{"cloud engine with local-only off", "[engine]\npreset = \"xai\"\nbase_url = \"https://api.x.ai/v1\"\napi_key_env = \"XAI_API_KEY\"\nlocal_only = false\ntools = true", func(t *testing.T, c Config) {
			if c.Engine.IsLocal() || !c.Engine.MayReadBodies() {
				t.Errorf("engine = %+v", c.Engine)
			}
		}},
		{"engine on the home network over http", "[engine]\nlocal_only = false\nbase_url = \"http://192.168.1.20:11434/v1\"", func(t *testing.T, c Config) {
			if c.Engine.MayReadBodies() {
				t.Error("an engine on another computer must not read message text unless engine.tools is on")
			}
		}},
		{"embeddings off allows any embed address", "[embed]\nenabled = false\nbase_url = \"https://api.example.com/v1\"", nil},
		{"pinned merchant", "[review]\ncurrency = \"EUR\"\n[review.merchants]\n\"Northwind Market\" = \"Groceries\"", func(t *testing.T, c Config) {
			if c.Review.Merchants["Northwind Market"] != "Groceries" {
				t.Errorf("merchants = %v", c.Review.Merchants)
			}
		}},
		{"chosen accounts", "[accounts]\nuse = [\"dana@example.com\"]\nclient = \"thunderbird\"", func(t *testing.T, c Config) {
			if !c.Accounts.Uses("Dana@Example.com") || c.Accounts.Uses("other@example.org") {
				t.Errorf("accounts = %+v", c.Accounts)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := Parse([]byte(tc.toml))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.check != nil {
				tc.check(t, c)
			}
		})
	}
}

func TestAccountsUsesEverythingWhenEmpty(t *testing.T) {
	if !Default().Accounts.Uses("anyone@example.com") {
		t.Error("an empty accounts.use means every account")
	}
}

func TestSetGetKeys(t *testing.T) {
	c := Default()
	// Every listed key can be read, and writing back what was read changes nothing.
	for _, key := range c.Keys() {
		value, err := c.Get(key)
		if err != nil {
			t.Errorf("Get(%q): %v", key, err)
			continue
		}
		if err := c.Set(key, value); err != nil {
			t.Errorf("Set(%q, %q): %v", key, value, err)
		}
	}
	if !reflect.DeepEqual(c, Default()) {
		t.Errorf("setting every key to its own value changed the settings:\nwant %#v\ngot  %#v", Default(), c)
	}

	sets := []struct{ key, value, want string }{
		{"file.delay", "0", "0"},
		{"file.delay", "24h", "24h"},
		{"file.delay", "2w", "14d"},
		{"file.folders", "{yyyy}/{mm} {Mon}", "{yyyy}/{mm} {Mon}"},
		{"file.keep_unread", "true", "true"},
		{"file.batch", "50", "50"},
		{"accounts.use", "dana@example.com, dana@example.org", "dana@example.com,dana@example.org"},
		{"brief.deliver", "markdown,html", "markdown,html"},
		{"brief.order", "money,needs-you", "money,needs-you"},
		{"brief.order", "default", "default"},
		{"brief.every", "1h", "1h"},
		{"brief.needs-you.vip", "*@acme.example, partner@example.com", "*@acme.example,partner@example.com"},
		{"brief.needs-you.include_cc", "true", "true"},
		{"brief.waiting-on.after", "3d", "3d"},
		{"brief.money.min_amount", "12.5", "12.5"},
		{"brief.threads.max", "8", "8"},
		{"brief.newsletters.mode", "count", "count"},
		{"brief.pets.photos", "true", "true"},
		{"review.merchants.Northwind Market", "Groceries", "Groceries"},
		{"engine.base_url", "http://127.0.0.1:1234/v1/", "http://127.0.0.1:1234/v1"},
		{"engine.model", "qwen3:14b", "qwen3:14b"},
		{"tools.sql", "true", "true"},
	}
	for _, s := range sets {
		if err := c.Set(s.key, s.value); err != nil {
			t.Errorf("Set(%q, %q): %v", s.key, s.value, err)
			continue
		}
		if got, err := c.Get(s.key); err != nil || got != s.want {
			t.Errorf("Get(%q) = %q, %v; want %q", s.key, got, err, s.want)
		}
	}
	if got := c.Brief.Section("needs-you").Strings("vip"); !reflect.DeepEqual(got, []string{"*@acme.example", "partner@example.com"}) {
		t.Errorf("vip = %v", got)
	}
	keys := strings.Join(c.Keys(), "\n")
	for _, want := range []string{"file.delay", "brief.pets.photos", "brief.deadlines.horizon", "review.merchants.Northwind Market"} {
		if !strings.Contains(keys, want) {
			t.Errorf("Keys() should list %q", want)
		}
	}

	// What was set survives a save and a load.
	text, err := Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := Parse(text)
	if err != nil {
		t.Fatalf("%v\n%s", err, text)
	}
	if !reflect.DeepEqual(c, loaded) {
		t.Errorf("settings changed in a save and load:\nbefore %#v\nafter  %#v\n%s", c, loaded, text)
	}

	// An empty value removes a section option or a pinned merchant.
	for _, key := range []string{"brief.pets.photos", "review.merchants.Northwind Market"} {
		if err := c.Set(key, ""); err != nil {
			t.Fatal(err)
		}
		if got, _ := c.Get(key); got != "" {
			t.Errorf("%s should be gone, got %q", key, got)
		}
	}
	if _, ok := c.Brief.Sections["pets"]; ok {
		t.Error("a section with no options left should be dropped")
	}
}

func TestSetRejectsAndChangesNothing(t *testing.T) {
	bad := []struct{ key, value string }{
		{"file.delay", "soon"},
		{"file.folders", "{mm}"},
		{"file.batch", "many"},
		{"file.keep_unread", "maybe"},
		{"brief.deliver", "markdown,fax"},
		{"brief.at", "25:00"},
		{"brief.threads.max", "lots"},
		{"brief.needs-you.include_cc", "sometimes"},
		{"engine.base_url", "https://api.openai.com/v1"}, // local_only is on
		{"embed.base_url", "https://api.example.com/v1"}, // local_only covers embeddings
		{"engine.preset", "claude-code"},                 // local_only is on
		{"review.merchants.Northwind Market", "Snacks"},
		{"no.such.key", "1"},
		{"brief", "1"},
		{"brief.Bad Section.x", "1"},
	}
	for _, b := range bad {
		c := Default()
		if err := c.Set(b.key, b.value); err == nil {
			t.Errorf("Set(%q, %q) should fail", b.key, b.value)
		}
		if !reflect.DeepEqual(c, Default()) {
			t.Errorf("a refused Set(%q, %q) must change nothing", b.key, b.value)
		}
	}
	if _, err := Default().Get("no.such.key"); err == nil {
		t.Error("Get of an unknown key should fail")
	}
}

// The nightly job for search by meaning runs from embed.at to embed.until, which may wrap midnight.
func TestEmbedNight(t *testing.T) {
	c := Default()
	night, err := c.Embed.Night()
	if err != nil {
		t.Fatal(err)
	}
	at := func(h, m int) time.Time { return time.Date(2026, 12, 6, h, m, 0, 0, time.UTC) }
	if !night.Contains(at(2, 0)) || !night.Contains(at(5, 59)) || night.Contains(at(6, 0)) || night.Contains(at(1, 59)) || night.Contains(at(14, 0)) {
		t.Errorf("the default night is 02:00 to 06:00: %+v", night)
	}
	if err := c.Set("embed.at", "23:30"); err != nil {
		t.Fatal(err)
	}
	if err := c.Set("embed.until", "4:15"); err != nil {
		t.Fatal(err)
	}
	if night, _ = c.Embed.Night(); !night.Contains(at(23, 45)) || !night.Contains(at(3, 0)) || night.Contains(at(4, 15)) || night.Contains(at(12, 0)) {
		t.Errorf("a night past midnight: %+v", night)
	}
	if got, _ := c.Get("embed.at"); got != "23:30" {
		t.Errorf("embed.at = %q", got)
	}
	for _, b := range []struct{ key, value string }{
		{"embed.at", "25:00"},
		{"embed.until", "late"},
		{"embed.until", "23:30"},  // the same as embed.at: no time to work
		{"embed.until", " 23:30"}, // still the same
	} {
		c2 := c
		if err := c2.Set(b.key, b.value); err == nil {
			t.Errorf("Set(%q, %q) should fail", b.key, b.value)
		}
	}
	if _, err := Parse([]byte("[embed]\nat = \"03:00\"\nuntil = \"03:00\"\n")); err == nil || !strings.Contains(err.Error(), "embed.at and embed.until") {
		t.Errorf("a night with no time in it: %v", err)
	}
}

// brief.waiting-on.after takes "until answered" as well as a length of time; no other option does.
func TestWaitingOnAfterTakesUntilAnswered(t *testing.T) {
	for _, typed := range []string{"until answered", "Until Answered", "  until   ANSWERED "} {
		c := Default()
		if err := c.Set("brief.waiting-on.after", typed); err != nil {
			t.Errorf("Set(brief.waiting-on.after, %q): %v", typed, err)
			continue
		}
		if got, _ := c.Get("brief.waiting-on.after"); got != UntilAnswered {
			t.Errorf("after %q, Get = %q, want %q", typed, got, UntilAnswered)
		}
		text, err := Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Parse(text); err != nil {
			t.Errorf("a saved %q does not load again: %v", typed, err)
		}
	}
	// Written by hand in the file, in any case, it loads too.
	if _, err := Parse([]byte("[brief.waiting-on]\nafter = \"Until  Answered\"\n")); err != nil {
		t.Errorf("a hand-written until answered: %v", err)
	}
	for _, b := range []struct{ key, value string }{
		{"brief.waiting-on.after", "forever"},
		{"brief.waiting-on.after", "until"},
		{"brief.deadlines.horizon", "until answered"},
		{"brief.subscriptions.renewals_within", "until answered"},
		{"file.delay", "until answered"},
	} {
		c := Default()
		if err := c.Set(b.key, b.value); err == nil {
			t.Errorf("Set(%q, %q) should fail", b.key, b.value)
		}
	}
	if _, err := Parse([]byte("[brief.deadlines]\nhorizon = \"until answered\"\n")); err == nil {
		t.Error("brief.deadlines.horizon must not take until answered")
	}
}

func TestRules(t *testing.T) {
	c := Default()
	if err := c.AddRule(Rule{Action: ActionKeep}); err == nil {
		t.Error("a rule with no condition must be refused")
	}
	if err := c.AddRule(Rule{From: Patterns{"boss@example.com"}, Action: ActionKeep}); err != nil {
		t.Fatal(err)
	}
	week := Duration(7 * 24 * time.Hour)
	starred := true
	if err := c.AddRule(Rule{Flagged: &starred, Delay: &week}); err != nil {
		t.Fatal(err)
	}
	if err := c.RemoveRule(3); err == nil {
		t.Error("removing a rule that is not there should fail")
	}
	if err := c.RemoveRule(1); err != nil {
		t.Fatal(err)
	}
	if len(c.File.Rules) != 1 || c.File.Rules[0].Flagged == nil {
		t.Errorf("rules = %+v", c.File.Rules)
	}
}

func TestEngineHelpers(t *testing.T) {
	for _, p := range Presets {
		e := p.Engine
		if e.Preset != p.Name {
			t.Errorf("preset %s fills in preset %q", p.Name, e.Preset)
		}
		if e.LocalOnly && !e.IsLocal() {
			t.Errorf("preset %s claims local-only but is not on this computer", p.Name)
		}
		if p.Name != PresetCustom {
			if err := e.Validate(); err != nil {
				t.Errorf("preset %s must be valid as it is: %v", p.Name, err)
			}
		}
	}
	urls := []struct {
		url            string
		local, private bool
	}{
		{"http://localhost:11434/v1", true, true},
		{"http://127.0.0.1:1234/v1", true, true},
		{"http://[::1]:8080/v1", true, true},
		{"http://192.168.1.20:11434/v1", false, true},
		{"http://studio.local:1234/v1", false, true},
		{"https://api.openai.com/v1", false, false},
		{"http://localhost.example.com/v1", false, false},
		{"not a url", false, false},
	}
	for _, u := range urls {
		if got := IsLocalURL(u.url); got != u.local {
			t.Errorf("IsLocalURL(%q) = %v", u.url, got)
		}
		if got := IsPrivateURL(u.url); got != u.private {
			t.Errorf("IsPrivateURL(%q) = %v", u.url, got)
		}
	}
	if (Engine{Preset: PresetClaudeCode}).MayReadBodies() {
		t.Error("Claude Code is not on this computer: no message text unless engine.tools is on")
	}
	if !(Engine{Preset: PresetClaudeCode, Tools: true}).MayReadBodies() {
		t.Error("engine.tools opts a cloud engine in to message text")
	}
}

func TestSectionGetters(t *testing.T) {
	s := Section{
		"text": "headlines", "one": "a@example.com", "list": []string{"a", "b"}, "raw": []any{"c", "d"},
		"yes": true, "whole": int64(4), "amount": 12.5, "wait": "2w", "none": int64(0),
	}
	if s.String("text", "x") != "headlines" || s.String("missing", "x") != "x" || s.String("yes", "x") != "x" {
		t.Error("String")
	}
	if !reflect.DeepEqual(s.Strings("one"), []string{"a@example.com"}) || !reflect.DeepEqual(s.Strings("list"), []string{"a", "b"}) ||
		!reflect.DeepEqual(s.Strings("raw"), []string{"c", "d"}) || s.Strings("missing") != nil || s.Strings("whole") != nil {
		t.Error("Strings")
	}
	if !s.Bool("yes", false) || !s.Bool("missing", true) || s.Bool("text", false) {
		t.Error("Bool")
	}
	if s.Int("whole", 0) != 4 || s.Int("missing", 9) != 9 || s.Int("amount", 9) != 9 {
		t.Error("Int")
	}
	if s.Float("amount", 0) != 12.5 || s.Float("whole", 0) != 4 || s.Float("missing", 1.5) != 1.5 {
		t.Error("Float")
	}
	if s.Duration("wait", 0).Std() != 14*24*time.Hour || s.Duration("none", 5) != 0 || s.Duration("missing", 5) != 5 || s.Duration("text", 5) != 5 {
		t.Error("Duration")
	}
	if !s.Has("yes") || s.Has("missing") {
		t.Error("Has")
	}
	var empty Section
	if empty.String("a", "b") != "b" || empty.Has("a") {
		t.Error("a section with no options must give fallbacks")
	}
}

func TestExpand(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if got := Expand("~/Documents/sully"); got != filepath.Join(home, "Documents", "sully") {
		t.Errorf("Expand = %q", got)
	}
	if got := Expand("/tmp/briefs"); got != "/tmp/briefs" {
		t.Errorf("Expand = %q", got)
	}
}

func TestIsLoopbackAddress(t *testing.T) {
	for addr, want := range map[string]bool{
		"127.0.0.1:11434":         true,
		"127.8.9.10:80":           true,
		"[::1]:11434":             true,
		"203.0.113.7:443":         false,
		"192.168.1.20:1234":       false,
		"10.0.0.5:11434":          false,
		"0.0.0.0:11434":           false,
		"[2001:db8::1]:443":       false,
		"localhost:11434":         false, // a name, not yet looked up: the dialer never passes one
		"127.0.0.1":               false, // no port
		"127.0.0.1.example.org:1": false,
		"not-an-address":          false,
		"":                        false,
	} {
		if got := IsLoopbackAddress(addr); got != want {
			t.Errorf("IsLoopbackAddress(%q) = %v, want %v", addr, got, want)
		}
	}
}
