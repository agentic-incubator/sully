package main

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/agentic-incubator/sully/internal/recipe"
)

// section is what one brief lists under one heading: the count the heading shows, and the messages its
// rows link to. Links are compared between runs, never text.
type section struct {
	Name    string // the recipe name, like "needs-you"; "" for a heading the catalog does not know
	Heading string
	Shown   int // the count in the heading, or 0
	Links   map[string]bool
	Lost    bool // sully says the model's answer for it was cut off twice
}

// lostNote opens the line sully writes in a section whose request was cut off twice.
const lostNote = "The model could not write all of this section"

var (
	messageLink = regexp.MustCompile(`\]\((message:[^)\s]+)\)`)
	headCount   = regexp.MustCompile(`\((\d+)\)\s*$`)
)

// byHeading maps a bare heading to its section in the catalog.
func byHeading() map[string]recipe.SectionInfo {
	out := map[string]recipe.SectionInfo{}
	for _, s := range recipe.Sections() {
		out[strings.ToLower(s.Heading)] = s
	}
	return out
}

// parseBrief reads a brief's Markdown into its sections, by recipe name. A "###" heading the catalog
// knows (Can't unsubscribe) is a section of its own; any other "###" belongs to the section above it.
func parseBrief(md string) map[string]*section {
	known := byHeading()
	out := map[string]*section{}
	var cur *section
	for line := range strings.Lines(md) {
		line = strings.TrimRight(line, "\r\n")
		level := 0
		switch {
		case strings.HasPrefix(line, "## "):
			level = 2
		case strings.HasPrefix(line, "### "):
			level = 3
		}
		if level > 0 {
			raw := strings.TrimSpace(line[level+1:])
			bare := recipe.BareHeading(raw)
			info, ok := known[strings.ToLower(bare)]
			if level == 3 && !ok {
				// A sub-heading inside a section, such as a month or a currency.
			} else {
				name := info.Name
				if !ok {
					name = "?" + bare
				}
				s := out[name]
				if s == nil {
					s = &section{Name: info.Name, Heading: bare, Links: map[string]bool{}}
					out[name] = s
				}
				if m := headCount.FindStringSubmatch(raw); m != nil {
					s.Shown, _ = strconv.Atoi(m[1])
				}
				cur = s
				continue
			}
		}
		if cur == nil {
			continue
		}
		if strings.HasPrefix(line, lostNote) {
			cur.Lost = true
		}
		for _, m := range messageLink.FindAllStringSubmatch(line, -1) {
			cur.Links[m[1]] = true
		}
	}
	return out
}

// writtenBy says who writes a section: recipe.ByModel or recipe.BySully, or "" when unknown.
func writtenBy(name string) string {
	for _, s := range recipe.Sections() {
		if s.Name == name {
			return s.WrittenBy
		}
	}
	return ""
}

// agreement compares the messages a run listed with the reference's.
type agreement struct {
	Ref, Got, Both int
}

func agree(ref, got map[string]bool) agreement {
	a := agreement{Ref: len(ref), Got: len(got)}
	for k := range got {
		if ref[k] {
			a.Both++
		}
	}
	return a
}

// recall is the share of the reference's messages this run also listed; -1 when the reference listed none.
func (a agreement) recall() float64 {
	if a.Ref == 0 {
		return -1
	}
	return float64(a.Both) / float64(a.Ref)
}

// precision is the share of this run's messages the reference also listed; -1 when this run listed none.
func (a agreement) precision() float64 {
	if a.Got == 0 {
		return -1
	}
	return float64(a.Both) / float64(a.Got)
}

// modelLinks gathers the links of every section the model writes, so that a message listed under a
// different section than the reference's still counts as found.
func modelLinks(secs map[string]*section) map[string]bool {
	out := map[string]bool{}
	for name, s := range secs {
		if writtenBy(name) != recipe.ByModel {
			continue
		}
		for k := range s.Links {
			out[k] = true
		}
	}
	return out
}

// leftOut lists the sections the model writes that list nothing although they should have: sully
// handed them messages, or the reference listed some. Deadlines, Travel, Deliveries and At a glance get
// no messages of their own (the model picks them from all the mail), so only the reference tells.
func leftOut(cands map[string]int, secs, ref map[string]*section) []string {
	var out []string
	for _, name := range recipe.Names() {
		if writtenBy(name) != recipe.ByModel {
			continue
		}
		expected := cands[name] > 0
		if r := ref[name]; r != nil && len(r.Links) > 0 {
			expected = true
		}
		switch s := secs[name]; {
		case s != nil && s.Lost:
			out = append(out, name+" lost") // its request was cut off twice: the brief says so
		case expected && (s == nil || len(s.Links) == 0):
			out = append(out, name)
		}
	}
	return out
}
