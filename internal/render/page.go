package render

import (
	"bytes"
	_ "embed" // for the page template and sully's look
	"encoding/base64"
	"html/template"
	"strings"
)

//go:embed page.html
var pageTemplate string

var page = template.Must(template.New("page").Parse(pageTemplate))

// sully's look: two fonts (SIL Open Font License, the texts beside them), the styles that use them,
// Sully's drawing and the small beanie mark. All of it travels inside the page, which asks the network
// for nothing.
var (
	//go:embed brand/titan-one-latin.woff2
	titanOne []byte
	//go:embed brand/nunito-latin-variable.woff2
	nunito []byte
	//go:embed brand/brand.css
	brandCSS string
	//go:embed brand/sully.svg
	sullySymbol string
	//go:embed brand/mark.svg
	brandMark string
)

// brandStyle is the fonts as data and the styles of sully's look, ready for the page's second <style>.
var brandStyle = `@font-face { font-family: "Titan One"; src: url(data:font/woff2;base64,` + base64.StdEncoding.EncodeToString(titanOne) +
	`) format("woff2"); font-display: swap; }
@font-face { font-family: "Nunito"; src: url(data:font/woff2;base64,` + base64.StdEncoding.EncodeToString(nunito) +
	`) format("woff2"); font-weight: 200 1000; font-display: swap; }
` + brandCSS

// Page renders Markdown as one self-contained HTML document: the styles and the few lines of script are
// inside it, and it asks for nothing from anywhere else. Each "##" section folds at its heading, a list
// folds at its "and 12 more" line, and a contents list built from the headings stays at the side on a
// wide screen. On screen it wears sully's own look, the night sky of the explainer page with Sully on it;
// in print it is plain black on white.
//
// The brief and the annual review both use it.
func Page(md string, opts ...Option) (string, error) {
	var o pageOptions
	for _, opt := range opts {
		opt(&o)
	}
	body, toc := layout(md)
	if len(toc) < 2 {
		toc = nil // a contents list of one line helps no one
	}
	for i := range toc {
		toc[i].Hint = o.hint(toc[i].Name)
	}
	var buf bytes.Buffer
	err := page.Execute(&buf, struct {
		Title string
		TOC   []tocEntry
		Body  template.HTML
		Brand template.CSS
		Sully template.HTML
		Mark  template.HTML
	}{Title(md), toc, template.HTML(body), //nolint:gosec // G203: layout escapes every piece of text it is given
		template.CSS(brandStyle), template.HTML(sullySymbol), template.HTML(brandMark)}) //nolint:gosec // G203: sully's own files, built in

	return buf.String(), err
}

// Option changes how Page lays a page out.
type Option func(*pageOptions)

type pageOptions struct {
	hints map[string]string
}

// Hints gives the contents list a line for each heading, by its words, saying what the section holds.
// The line shows when the pointer rests on the heading's entry.
func Hints(byHeading map[string]string) Option {
	return func(o *pageOptions) {
		o.hints = make(map[string]string, len(byHeading))
		for h, hint := range byHeading {
			o.hints[hintKey(h)] = hint
		}
	}
}

// hint finds a heading's line, also for a heading with a note in brackets after it, such as
// "Other currencies (CAD)".
func (o pageOptions) hint(heading string) string {
	if h, ok := o.hints[hintKey(heading)]; ok {
		return h
	}
	if i := strings.LastIndex(heading, " ("); i > 0 && strings.HasSuffix(heading, ")") {
		return o.hints[hintKey(heading[:i])]
	}
	return ""
}

// hintKey matches a heading however its apostrophes and capitals were written.
func hintKey(heading string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(heading), "\u2019", "'"))
}
