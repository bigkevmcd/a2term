package ui

import (
	"bytes"
	"encoding/json"
	"strings"

	"charm.land/glamour/v2"
	"charm.land/glamour/v2/styles"
	"github.com/a2aproject/a2a-go/v2/a2a"
)

// isMarkdown reports whether the agent said its text is Markdown. Only the media type says so: text
// which merely looks like Markdown is shown as sent.
func isMarkdown(mediaType string) bool {
	return isMediaType(mediaType, "text/markdown")
}

func isMediaType(mediaType, expected string) bool {
	base, _, _ := strings.Cut(mediaType, ";")
	return strings.EqualFold(strings.TrimSpace(base), expected)
}

func formatJSON(text string) string {
	var out bytes.Buffer
	if err := json.Indent(&out, []byte(text), "", "  "); err != nil {
		return text
	}
	return out.String()
}

// textMediaType returns the media type the agent gave its text, which is that of the first text part to
// have one.
func textMediaType(parts []*a2a.Part) string {
	for _, part := range parts {
		if part != nil && part.Text() != "" && part.MediaType != "" {
			return part.MediaType
		}
	}
	return ""
}

// markdownRenderer turns Markdown into styled terminal text. It remembers what it has rendered, since the
// chat is drawn again for every key press and every chunk of a streamed answer.
type markdownRenderer struct {
	renderers map[int]*glamour.TermRenderer
	rendered  map[markdownKey]string
}

type markdownKey struct {
	width int
	text  string
}

// maxRenderedMarkdown bounds the cache, which a streamed answer fills with each of its stages.
const maxRenderedMarkdown = 256

func newMarkdownRenderer() *markdownRenderer {
	return &markdownRenderer{
		renderers: map[int]*glamour.TermRenderer{},
		rendered:  map[markdownKey]string{},
	}
}

// render returns text as styled terminal text wrapped to width, or text itself if it can't be rendered.
func (r *markdownRenderer) render(text string, width int) string {
	key := markdownKey{width: width, text: text}
	if out, ok := r.rendered[key]; ok {
		return out
	}
	out := text
	if renderer := r.renderer(width); renderer != nil {
		if rendered, err := renderer.Render(text); err == nil {
			out = strings.Trim(rendered, "\n")
		}
	}
	if len(r.rendered) >= maxRenderedMarkdown {
		clear(r.rendered)
	}
	r.rendered[key] = out
	return out
}

func (r *markdownRenderer) renderer(width int) *glamour.TermRenderer {
	if renderer, ok := r.renderers[width]; ok {
		return renderer
	}
	style := styles.DarkStyleConfig
	noMargin := uint(0)
	style.Document.Margin = &noMargin
	renderer, err := glamour.NewTermRenderer(glamour.WithStyles(style), glamour.WithWordWrap(width))
	if err != nil {
		renderer = nil
	}
	r.renderers[width] = renderer
	return renderer
}
