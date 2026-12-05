package server

import (
	"bytes"
	"html/template"
	"regexp"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// md renders Markdown without raw HTML: goldmark's default (non-unsafe) mode
// drops HTML blocks and inline HTML and refuses javascript:/vbscript: URLs.
var md = goldmark.New(
	goldmark.WithExtensions(extension.GFM),
	goldmark.WithParserOptions(
		parser.WithASTTransformers(util.Prioritized(externalLinks{}, 100)),
	),
)

// externalLinks makes every link open in a new tab, so clicking a link in an
// announcement doesn't navigate away from the gate before it is acknowledged.
type externalLinks struct{}

func (externalLinks) Transform(doc *ast.Document, _ text.Reader, _ parser.Context) {
	ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		if _, ok := n.(*ast.Link); ok {
			n.SetAttributeString("target", []byte("_blank"))
			n.SetAttributeString("rel", []byte("noopener noreferrer"))
		}
		if _, ok := n.(*ast.AutoLink); ok {
			n.SetAttributeString("target", []byte("_blank"))
			n.SetAttributeString("rel", []byte("noopener noreferrer"))
		}
		return ast.WalkContinue, nil
	})
}

func renderMarkdown(src string) template.HTML {
	var buf bytes.Buffer
	if err := md.Convert([]byte(src), &buf); err != nil {
		return template.HTML(template.HTMLEscapeString(src))
	}
	return template.HTML(buf.String())
}

// uploadRefRe matches references to uploaded images inside Markdown bodies.
var uploadRefRe = regexp.MustCompile(regexp.QuoteMeta(PathPrefix) + `/uploads/([0-9a-f]{32}\.(?:png|jpg|gif|webp))`)

// uploadRefs returns the upload file names referenced in a Markdown body.
func uploadRefs(body string) []string {
	var out []string
	for _, m := range uploadRefRe.FindAllStringSubmatch(body, -1) {
		out = append(out, m[1])
	}
	return out
}
