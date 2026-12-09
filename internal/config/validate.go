package config

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

// ErrNoEmailDelivery is what settings get that still ask for a brief by email: "email" in brief.deliver,
// an [email] table, or `sully config set email.to`. sully sends nothing for now, not even a brief to
// yourself.
var ErrNoEmailDelivery = errors.New("email delivery isn't available yet; use markdown, html, obsidian or notion")

// Validate checks values that would otherwise fail later, in the background, with nobody watching.
func (c Config) Validate() error {
	checks := []func() error{
		c.Accounts.validate,
		c.File.Validate,
		c.Watch.validate,
		c.Brief.validate,
		func() error { return c.Rhythms.validate(c.Brief) },
		c.Engine.Validate,
		c.validateEmbed,
		c.Archive.validate,
		c.Review.validate,
		c.Tools.validate,
	}
	for _, check := range checks {
		if err := check(); err != nil {
			return err
		}
	}
	return nil
}

func (a Accounts) validate() error {
	if !slices.Contains(AllClients, a.Client) {
		return fmt.Errorf("accounts.client must be one of %s, got %q", strings.Join(AllClients, ", "), a.Client)
	}
	for _, email := range a.Use {
		if !looksLikeEmail(email) {
			return fmt.Errorf("accounts.use must list email addresses, like you@example.com, got %q", email)
		}
	}
	return nil
}

// Validate checks the filing settings and every rule.
func (f File) Validate() error {
	if f.Delay < 0 {
		return errors.New("file.delay can't be negative: use 0 to file mail at once")
	}
	if err := ValidateFolders(f.Folders); err != nil {
		return err
	}
	if f.Batch < 1 || f.Batch > 1000 {
		return fmt.Errorf("file.batch must be between 1 and 1000, got %d (200 is the usual value)", f.Batch)
	}
	for i, r := range f.Rules {
		if err := r.Validate(); err != nil {
			return fmt.Errorf("filing rule %d: %w", i+1, err)
		}
	}
	return nil
}

// Validate checks one filing rule.
func (r Rule) Validate() error {
	if !r.HasCondition() {
		return errors.New("it has no condition, so it would match every message: add from, to, label, list_id, subject, flagged or unread")
	}
	if r.Action != "" && r.Action != ActionKeep {
		return fmt.Errorf("action must be %q (leave the mail in the Inbox) or left out, got %q", ActionKeep, r.Action)
	}
	if r.Delay != nil && *r.Delay < 0 {
		return errors.New("delay can't be negative")
	}
	if r.Keeps() && r.Delay != nil {
		return errors.New("it has both action = \"keep\" and a delay: a rule either keeps mail in the Inbox or gives it its own delay")
	}
	conditions := []struct {
		name string
		list Patterns
	}{{"from", r.From}, {"to", r.To}, {"label", r.Label}, {"list_id", r.ListID}, {"subject", r.Subject}}
	for _, c := range conditions {
		for _, p := range c.list {
			if strings.TrimSpace(p) == "" {
				return fmt.Errorf("%s has an empty pattern", c.name)
			}
		}
	}
	return nil
}

// FolderTokens are the placeholders a folder name pattern may use.
var FolderTokens = []string{"{yyyy}", "{mm}", "{Mon}", "{Month}"}

var folderToken = regexp.MustCompile(`\{[^{}]*\}`)

// ValidateFolders checks a folder name pattern such as "{yyyy}/{mm}". It needs the year and a month,
// so that every month gets a folder of its own.
func ValidateFolders(pattern string) error {
	usual := `(the usual value is "{yyyy}/{mm}")`
	if strings.TrimSpace(pattern) == "" {
		return fmt.Errorf("file.folders is empty %s", usual)
	}
	for _, token := range folderToken.FindAllString(pattern, -1) {
		if !slices.Contains(FolderTokens, token) {
			return fmt.Errorf("file.folders has %s, which sully does not know: use %s", token, strings.Join(FolderTokens, ", "))
		}
	}
	if strings.ContainsAny(folderToken.ReplaceAllString(pattern, ""), "{}") {
		return fmt.Errorf("file.folders has a stray { or }: got %q %s", pattern, usual)
	}
	if !strings.Contains(pattern, "{yyyy}") {
		return fmt.Errorf("file.folders must include the year as {yyyy}, got %q %s", pattern, usual)
	}
	if !strings.Contains(pattern, "{mm}") && !strings.Contains(pattern, "{Mon}") && !strings.Contains(pattern, "{Month}") {
		return fmt.Errorf("file.folders must include the month as {mm}, {Mon} or {Month}, got %q %s", pattern, usual)
	}
	for _, level := range strings.Split(pattern, "/") {
		if strings.TrimSpace(level) == "" {
			return fmt.Errorf("file.folders has an empty folder name between the slashes: got %q %s", pattern, usual)
		}
	}
	return nil
}

func (w Watch) validate() error {
	if w.Poll.Std() < time.Second {
		return fmt.Errorf("watch.poll must be at least 1s, got %s (15s is the usual value)", w.Poll)
	}
	if w.IdlePoll < w.Poll {
		return fmt.Errorf("watch.idle_poll (%s) can't be shorter than watch.poll (%s)", w.IdlePoll, w.Poll)
	}
	if w.IdleAfter <= 0 {
		return errors.New("watch.idle_after must be more than 0 (1h is the usual value)")
	}
	return nil
}

func (b Brief) validate() error {
	if b.Every.Std() < time.Minute {
		return fmt.Errorf("brief.every must be at least 1m, got %s (24h is the usual value)", b.Every)
	}
	if _, _, err := ParseClock(b.At); err != nil {
		return fmt.Errorf("brief.at: %w", err)
	}
	days, err := ParseDays(b.Days)
	if err != nil {
		return fmt.Errorf("brief.days: %w", err)
	}
	if days.Count() == 0 {
		return errors.New("brief.days leaves no day to write a brief on")
	}
	if _, err := ParseQuiet(b.Quiet); err != nil {
		return fmt.Errorf("brief.quiet: %w", err)
	}
	if !slices.Contains(AllLengths, b.Length) {
		return fmt.Errorf("brief.length must be one of %s, got %q", strings.Join(AllLengths, ", "), b.Length)
	}
	if !slices.Contains(AllRequests, b.Requests) {
		return fmt.Errorf("brief.requests must be one of %s, got %q", strings.Join(AllRequests, ", "), b.Requests)
	}
	if len(b.Deliver) == 0 {
		return fmt.Errorf("brief.deliver is empty: choose at least one of %s", strings.Join(AllFormats, ", "))
	}
	for _, f := range b.Deliver {
		if strings.EqualFold(strings.TrimSpace(f), "email") {
			return ErrNoEmailDelivery
		}
		if !slices.Contains(AllFormats, f) {
			return fmt.Errorf("brief.deliver has %q, which sully can't deliver: use any of %s", f, strings.Join(AllFormats, ", "))
		}
	}
	if err := checkNames("brief.skip", b.Skip); err != nil {
		return err
	}
	if slices.Contains(b.Skip, SectionHeadsUp) {
		return fmt.Errorf("brief.skip can't include %s: it is the section that warns about mail that tried to instruct the AI", SectionHeadsUp)
	}
	if err := checkNames("brief.order", []string(b.Order)); err != nil {
		return err
	}
	if strings.TrimSpace(b.OutputDir) == "" {
		return errors.New("brief.output_dir is empty: say where briefs should be saved, like ~/Documents/sully")
	}
	return b.Sections.validate()
}

func (s Sections) validate() error {
	names := make([]string, 0, len(s))
	for name := range s {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if !plainName.MatchString(name) {
			return fmt.Errorf("brief section name %q must be lowercase letters, digits and dashes, like needs-you", name)
		}
		keys := make([]string, 0, len(s[name]))
		for key := range s[name] {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			value, err := normalizeOption(s[name][key])
			if err != nil {
				return fmt.Errorf("brief.%s.%s %w", name, key, err)
			}
			if kind, known := knownOptions[name][key]; known {
				if err := checkOption(kind, value); err != nil {
					return fmt.Errorf("brief.%s.%s %w", name, key, err)
				}
			}
		}
	}
	return nil
}

// validateEmbed checks the embedding settings. The local-only promise covers embeddings too: the text
// of a message is sent to this address.
func (c Config) validateEmbed() error {
	e := c.Embed
	if e.Dims < 0 {
		return errors.New("embed.dims can't be negative: use 0 for the model's own size")
	}
	if e.Batch < 1 {
		return fmt.Errorf("embed.batch must be at least 1, got %d (16 is the usual value)", e.Batch)
	}
	if e.MaxChars < 1 {
		return fmt.Errorf("embed.max_chars must be at least 1, got %d (5000 is the usual value)", e.MaxChars)
	}
	if _, _, err := ParseClock(e.At); err != nil {
		return fmt.Errorf("embed.at: %w", err)
	}
	if _, _, err := ParseClock(e.Until); err != nil {
		return fmt.Errorf("embed.until: %w", err)
	}
	if _, err := e.Night(); err != nil {
		return fmt.Errorf("embed.at and embed.until are both %s: the nightly job needs time between them, like 02:00 and 06:00", strings.TrimSpace(e.At))
	}
	if !e.Enabled {
		return nil
	}
	if strings.TrimSpace(e.Model) == "" {
		return errors.New("embed.model is empty: name an embedding model, like nomic-embed-text, or set embed.enabled to false")
	}
	if err := checkServerURL("embed.base_url", e.BaseURL); err != nil {
		return err
	}
	if c.Engine.LocalOnly && !IsLocalURL(e.BaseURL) {
		return fmt.Errorf("engine.local_only is on, so mail text must stay on this computer, but embed.base_url is %s: use an embedding model on this computer, set embed.enabled to false, or turn engine.local_only off", e.BaseURL)
	}
	return nil
}

var currencyCode = regexp.MustCompile(`^[A-Z]{3}$`)

func (r Review) validate() error {
	if err := checkNames("review.skip", r.Skip); err != nil {
		return err
	}
	if r.Currency != "" && !currencyCode.MatchString(r.Currency) {
		return fmt.Errorf("review.currency must be a three-letter code like USD or EUR, or empty, got %q", r.Currency)
	}
	merchants := make([]string, 0, len(r.Merchants))
	for m := range r.Merchants {
		merchants = append(merchants, m)
	}
	sort.Strings(merchants)
	for _, m := range merchants {
		if strings.TrimSpace(m) == "" {
			return errors.New("review.merchants has an entry with no merchant name")
		}
		if !slices.Contains(ReviewCategories, r.Merchants[m]) {
			return fmt.Errorf("review.merchants: %q is set to %q, which is not a category: use one of %s", m, r.Merchants[m], strings.Join(ReviewCategories, ", "))
		}
	}
	return nil
}

func (t Tools) validate() error {
	if t.MaxCalls < 1 || t.MaxCalls > 100 {
		return fmt.Errorf("tools.max_calls must be between 1 and 100, got %d (12 is the usual value)", t.MaxCalls)
	}
	if t.ReadMaxChars < 1 {
		return fmt.Errorf("tools.read_max_chars must be at least 1, got %d (8000 is the usual value)", t.ReadMaxChars)
	}
	if t.ResultLimit < 1 {
		return fmt.Errorf("tools.result_limit must be at least 1, got %d (20 is the usual value)", t.ResultLimit)
	}
	return nil
}

func checkNames(key string, names []string) error {
	seen := map[string]bool{}
	for _, n := range names {
		if !plainName.MatchString(n) {
			return fmt.Errorf("%s has %q, which is not a section name: names look like needs-you or money", key, n)
		}
		if seen[n] {
			return fmt.Errorf("%s lists %q twice", key, n)
		}
		seen[n] = true
	}
	return nil
}

func looksLikeEmail(s string) bool {
	local, domain, ok := strings.Cut(strings.TrimSpace(s), "@")
	return ok && local != "" && strings.Contains(domain, ".") && !strings.ContainsAny(s, " ,;<>")
}
