package config

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// setting is one plain setting that `sully config get` and `sully config set` reach by a dotted key.
type setting struct {
	key string
	get func(c *Config) string
	set func(c *Config, value string) error
}

func textKey(key string, field func(c *Config) *string) setting {
	return setting{key,
		func(c *Config) string { return *field(c) },
		func(c *Config, v string) error { *field(c) = strings.TrimSpace(v); return nil },
	}
}

func listKey(key string, field func(c *Config) *[]string) setting {
	return setting{key,
		func(c *Config) string { return strings.Join(*field(c), ",") },
		func(c *Config, v string) error { *field(c) = splitList(v); return nil },
	}
}

func boolKey(key string, field func(c *Config) *bool) setting {
	return setting{key,
		func(c *Config) string { return strconv.FormatBool(*field(c)) },
		func(c *Config, v string) error {
			b, err := strconv.ParseBool(strings.TrimSpace(v))
			if err != nil {
				return fmt.Errorf("must be true or false, got %q", v)
			}
			*field(c) = b
			return nil
		},
	}
}

func intKey(key string, field func(c *Config) *int) setting {
	return setting{key,
		func(c *Config) string { return strconv.Itoa(*field(c)) },
		func(c *Config, v string) error {
			n, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil {
				return fmt.Errorf("must be a whole number, got %q", v)
			}
			*field(c) = n
			return nil
		},
	}
}

func durationKey(key string, field func(c *Config) *Duration) setting {
	return setting{key,
		func(c *Config) string { return field(c).String() },
		func(c *Config, v string) error {
			d, err := ParseDuration(v)
			if err != nil {
				return err
			}
			*field(c) = d
			return nil
		},
	}
}

// settings lists every plain setting, in the order of the settings file. Filing rules ([[file.rule]])
// are changed with AddRule and RemoveRule or by editing the file; section options and pinned merchants
// are reached by the patterns brief.<section>.<option> and review.merchants.<merchant>.
var settings = []setting{
	listKey("accounts.use", func(c *Config) *[]string { return &c.Accounts.Use }),
	textKey("accounts.client", func(c *Config) *string { return &c.Accounts.Client }),

	durationKey("file.delay", func(c *Config) *Duration { return &c.File.Delay }),
	textKey("file.folders", func(c *Config) *string { return &c.File.Folders }),
	boolKey("file.keep_unread", func(c *Config) *bool { return &c.File.KeepUnread }),
	boolKey("file.sent", func(c *Config) *bool { return &c.File.Sent }),
	intKey("file.batch", func(c *Config) *int { return &c.File.Batch }),

	durationKey("watch.poll", func(c *Config) *Duration { return &c.Watch.Poll }),
	durationKey("watch.idle_poll", func(c *Config) *Duration { return &c.Watch.IdlePoll }),
	durationKey("watch.idle_after", func(c *Config) *Duration { return &c.Watch.IdleAfter }),

	{"calendar.week_starts",
		func(c *Config) string { return c.Calendar.WeekStarts },
		func(c *Config, v string) error {
			c.Calendar.WeekStarts = strings.ToLower(strings.TrimSpace(v))
			return nil
		},
	},
	textKey("calendar.work_days", func(c *Config) *string { return &c.Calendar.WorkDays }),

	durationKey("brief.every", func(c *Config) *Duration { return &c.Brief.Every }),
	textKey("brief.at", func(c *Config) *string { return &c.Brief.At }),
	textKey("brief.days", func(c *Config) *string { return &c.Brief.Days }),
	textKey("brief.quiet", func(c *Config) *string { return &c.Brief.Quiet }),
	listKey("brief.skip", func(c *Config) *[]string { return &c.Brief.Skip }),
	textKey("brief.length", func(c *Config) *string { return &c.Brief.Length }),
	listKey("brief.deliver", func(c *Config) *[]string { return &c.Brief.Deliver }),
	{"brief.order",
		func(c *Config) string { return c.Brief.Order.String() },
		func(c *Config, v string) error {
			if strings.TrimSpace(v) == OrderDefault {
				v = ""
			}
			c.Brief.Order = Order(splitList(v))
			return nil
		},
	},
	textKey("brief.output_dir", func(c *Config) *string { return &c.Brief.OutputDir }),
	listKey("brief.my_names", func(c *Config) *[]string { return &c.Brief.MyNames }),

	boolKey("rhythms.weekly.enabled", func(c *Config) *bool { return &c.Rhythms.Weekly.Enabled }),
	{"rhythms.weekly.day",
		func(c *Config) string { return c.Rhythms.Weekly.Day },
		func(c *Config, v string) error {
			c.Rhythms.Weekly.Day = strings.ToLower(strings.TrimSpace(v))
			return nil
		},
	},
	textKey("rhythms.weekly.at", func(c *Config) *string { return &c.Rhythms.Weekly.At }),
	boolKey("rhythms.monthly.enabled", func(c *Config) *bool { return &c.Rhythms.Monthly.Enabled }),
	textKey("rhythms.monthly.month", func(c *Config) *string { return &c.Rhythms.Monthly.Month }),
	textKey("rhythms.monthly.at", func(c *Config) *string { return &c.Rhythms.Monthly.At }),
	boolKey("rhythms.yearly.enabled", func(c *Config) *bool { return &c.Rhythms.Yearly.Enabled }),
	yearKey("rhythms.yearly.year", func(c *Config) *int { return &c.Rhythms.Yearly.Year }),
	textKey("rhythms.yearly.at", func(c *Config) *string { return &c.Rhythms.Yearly.At }),

	textKey("engine.preset", func(c *Config) *string { return &c.Engine.Preset }),
	{"engine.base_url",
		func(c *Config) string { return c.Engine.BaseURL },
		func(c *Config, v string) error {
			c.Engine.BaseURL = strings.TrimRight(strings.TrimSpace(v), "/")
			return nil
		},
	},
	textKey("engine.model", func(c *Config) *string { return &c.Engine.Model }),
	textKey("engine.api_key_env", func(c *Config) *string { return &c.Engine.APIKeyEnv }),
	boolKey("engine.local_only", func(c *Config) *bool { return &c.Engine.LocalOnly }),
	intKey("engine.context_tokens", func(c *Config) *int { return &c.Engine.ContextTokens }),
	boolKey("engine.tools", func(c *Config) *bool { return &c.Engine.Tools }),

	boolKey("embed.enabled", func(c *Config) *bool { return &c.Embed.Enabled }),
	{"embed.base_url",
		func(c *Config) string { return c.Embed.BaseURL },
		func(c *Config, v string) error {
			c.Embed.BaseURL = strings.TrimRight(strings.TrimSpace(v), "/")
			return nil
		},
	},
	textKey("embed.model", func(c *Config) *string { return &c.Embed.Model }),
	intKey("embed.dims", func(c *Config) *int { return &c.Embed.Dims }),
	intKey("embed.batch", func(c *Config) *int { return &c.Embed.Batch }),
	intKey("embed.max_chars", func(c *Config) *int { return &c.Embed.MaxChars }),
	boolKey("embed.fetch_from_mail", func(c *Config) *bool { return &c.Embed.FetchFromMail }),
	textKey("embed.at", func(c *Config) *string { return &c.Embed.At }),
	textKey("embed.until", func(c *Config) *string { return &c.Embed.Until }),

	{"archive.every",
		func(c *Config) string { return c.Archive.Every },
		func(c *Config, v string) error {
			c.Archive.Every = strings.ToLower(strings.TrimSpace(v))
			// A day that only made sense for the old cadence ("tue" for weekly, then monthly) goes back
			// to the new cadence's default instead of making the change fail.
			if !c.Archive.dayFits() {
				c.Archive.Day = ""
			}
			return nil
		},
	},
	textKey("archive.at", func(c *Config) *string { return &c.Archive.At }),
	{"archive.day",
		func(c *Config) string { return c.Archive.Day },
		func(c *Config, v string) error { c.Archive.Day = strings.ToLower(strings.TrimSpace(v)); return nil },
	},
	intKey("archive.batch", func(c *Config) *int { return &c.Archive.Batch }),

	listKey("review.skip", func(c *Config) *[]string { return &c.Review.Skip }),
	textKey("review.currency", func(c *Config) *string { return &c.Review.Currency }),

	boolKey("tools.sql", func(c *Config) *bool { return &c.Tools.SQL }),
	intKey("tools.max_calls", func(c *Config) *int { return &c.Tools.MaxCalls }),
	intKey("tools.read_max_chars", func(c *Config) *int { return &c.Tools.ReadMaxChars }),
	intKey("tools.result_limit", func(c *Config) *int { return &c.Tools.ResultLimit }),

	listKey("views.skip", func(c *Config) *[]string { return &c.Views.Skip }),

	listKey("inbox.bulk", func(c *Config) *[]string { return &c.Inbox.Bulk }),

	textKey("obsidian.vault", func(c *Config) *string { return &c.Obsidian.Vault }),
	textKey("obsidian.folder", func(c *Config) *string { return &c.Obsidian.Folder }),
	textKey("notion.parent_page", func(c *Config) *string { return &c.Notion.ParentPage }),
}

const merchantPrefix = "review.merchants."

func findSetting(key string) (setting, bool) {
	for _, s := range settings {
		if s.key == key {
			return s, true
		}
	}
	return setting{}, false
}

// sectionKey splits "brief.<section>.<option>".
func sectionKey(key string) (section, option string, ok bool) {
	rest, found := strings.CutPrefix(key, "brief.")
	if !found {
		return "", "", false
	}
	section, option, found = strings.Cut(rest, ".")
	if !found || !plainName.MatchString(section) || !plainName.MatchString(option) {
		return "", "", false
	}
	return section, option, true
}

func unknownKey(key string) error {
	return fmt.Errorf("sully does not know the setting %q: run `sully config get` to see every setting", key)
}

// Set changes one setting by its dotted key, as `sully config set` does, and checks the result. Lists
// are written with commas ("markdown,html"). Besides the keys Keys lists, it accepts
// brief.<section>.<option> for a section option and review.merchants.<merchant> to pin a merchant to a
// category; an empty value removes either. If the new value is refused, nothing changes.
func (c *Config) Set(key, value string) error {
	next := c.clone()
	if err := next.apply(key, value); err != nil {
		return fmt.Errorf("%s: %w", key, err)
	}
	if err := next.Validate(); err != nil {
		return err
	}
	*c = next
	return nil
}

// isEmailKey reports whether a key belongs to the email delivery sully does not have yet.
func isEmailKey(key string) bool { return key == "email" || strings.HasPrefix(key, "email.") }

func (c *Config) apply(key, value string) error {
	if isEmailKey(key) {
		return ErrNoEmailDelivery
	}
	if s, ok := findSetting(key); ok {
		return s.set(c, value)
	}
	if merchant, ok := strings.CutPrefix(key, merchantPrefix); ok && merchant != "" {
		if strings.TrimSpace(value) == "" {
			delete(c.Review.Merchants, merchant)
			return nil
		}
		if c.Review.Merchants == nil {
			c.Review.Merchants = map[string]string{}
		}
		c.Review.Merchants[merchant] = strings.TrimSpace(value)
		return nil
	}
	if section, option, ok := sectionKey(key); ok {
		if strings.TrimSpace(value) == "" {
			delete(c.Brief.Sections[section], option)
			if len(c.Brief.Sections[section]) == 0 {
				delete(c.Brief.Sections, section)
			}
			return nil
		}
		kind, known := knownOptions[section][option]
		parsed, err := parseOption(kind, known, value)
		if err != nil {
			return err
		}
		if c.Brief.Sections == nil {
			c.Brief.Sections = Sections{}
		}
		if c.Brief.Sections[section] == nil {
			c.Brief.Sections[section] = Section{}
		}
		c.Brief.Sections[section][option] = parsed
		return nil
	}
	return unknownKey(key)
}

// Get returns one setting as text, the way Set accepts it.
func (c Config) Get(key string) (string, error) {
	if isEmailKey(key) {
		return "", ErrNoEmailDelivery
	}
	if s, ok := findSetting(key); ok {
		return s.get(&c), nil
	}
	if merchant, ok := strings.CutPrefix(key, merchantPrefix); ok && merchant != "" {
		return c.Review.Merchants[merchant], nil
	}
	if section, option, ok := sectionKey(key); ok {
		return formatOption(c.Brief.Sections[section][option]), nil
	}
	return "", unknownKey(key)
}

// Keys lists every key Get and Set accept for these settings, in the order of the settings file: the
// plain settings, then the section options the design names plus any others that are set, then the
// pinned merchants.
func (c Config) Keys() []string {
	out := make([]string, 0, len(settings)+16)
	for _, s := range settings {
		out = append(out, s.key)
	}
	options := map[string]bool{}
	for section, opts := range knownOptions {
		for option := range opts {
			options["brief."+section+"."+option] = true
		}
	}
	for section, opts := range c.Brief.Sections {
		for option := range opts {
			options["brief."+section+"."+option] = true
		}
	}
	out = append(out, sortedKeys(options)...)
	merchants := map[string]bool{}
	for m := range c.Review.Merchants {
		merchants[merchantPrefix+m] = true
	}
	return append(out, sortedKeys(merchants)...)
}

func sortedKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// AddRule appends a filing rule, after checking it. Rules are checked in order, so a new rule only
// applies to mail no earlier rule matched.
func (c *Config) AddRule(r Rule) error {
	if err := r.Validate(); err != nil {
		return fmt.Errorf("filing rule: %w", err)
	}
	c.File.Rules = append(c.File.Rules, r)
	return nil
}

// RemoveRule removes the filing rule at position n, counting from 1 as `sully config get` shows them.
func (c *Config) RemoveRule(n int) error {
	if n < 1 || n > len(c.File.Rules) {
		return fmt.Errorf("there is no filing rule %d: there are %d", n, len(c.File.Rules))
	}
	c.File.Rules = append(c.File.Rules[:n-1:n-1], c.File.Rules[n:]...)
	return nil
}

// clone copies the settings deeply enough that changing the copy never changes the original.
func (c Config) clone() Config {
	out := c
	out.Accounts.Use = cloneList(c.Accounts.Use)
	out.File.Rules = append([]Rule(nil), c.File.Rules...)
	out.Brief.Skip = cloneList(c.Brief.Skip)
	out.Brief.Deliver = cloneList(c.Brief.Deliver)
	out.Brief.Order = Order(cloneList(c.Brief.Order))
	out.Brief.MyNames = cloneList(c.Brief.MyNames)
	out.Review.Skip = cloneList(c.Review.Skip)
	out.Views.Skip = cloneList(c.Views.Skip)
	out.Inbox.Bulk = cloneList(c.Inbox.Bulk)
	if c.Review.Merchants != nil {
		out.Review.Merchants = make(map[string]string, len(c.Review.Merchants))
		for k, v := range c.Review.Merchants {
			out.Review.Merchants[k] = v
		}
	}
	if c.Brief.Sections != nil {
		out.Brief.Sections = make(Sections, len(c.Brief.Sections))
		for name, section := range c.Brief.Sections {
			copied := make(Section, len(section))
			for k, v := range section {
				copied[k] = v
			}
			out.Brief.Sections[name] = copied
		}
	}
	return out
}

func cloneList(list []string) []string {
	if list == nil {
		return nil
	}
	return append([]string{}, list...)
}
