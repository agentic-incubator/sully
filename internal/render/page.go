package render

import (
	"bytes"
	_ "embed" // for the page template
	"html/template"
)

//go:embed page.html
var pageTemplate string

var page = template.Must(template.New("page").Parse(pageTemplate))

// Page renders Markdown as one self-contained HTML document: the styles and the few lines of script are
// inside it, and it asks for nothing from anywhere else. Each "##" section folds at its heading, a list
// folds at its "and 12 more" line, and a contents list built from the headings stays at the side on a
// wide screen. It follows the reader's light or dark setting and has a layout for print.
//
// The brief and the annual review both use it.
func Page(md string) (string, error) {
	body, toc := layout(md)
	if len(toc) < 2 {
		toc = nil // a contents list of one line helps no one
	}
	var buf bytes.Buffer
	err := page.Execute(&buf, struct {
		Title string
		TOC   []tocEntry
		Body  template.HTML
	}{Title(md), toc, template.HTML(body)}) //nolint:gosec // G203: layout escapes every piece of text it is given
	return buf.String(), err
}
