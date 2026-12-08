package render

import (
	"bytes"
	_ "embed" // for the page template and sully's look
	"encoding/base64"
	"html/template"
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
		Brand template.CSS
		Sully template.HTML
		Mark  template.HTML
	}{Title(md), toc, template.HTML(body), //nolint:gosec // G203: layout escapes every piece of text it is given
		template.CSS(brandStyle), template.HTML(sullySymbol), template.HTML(brandMark)}) //nolint:gosec // G203: sully's own files, built in

	return buf.String(), err
}
