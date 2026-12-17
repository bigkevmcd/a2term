package ui_test

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/charmbracelet/x/ansi"

	"github.com/muncus/a2term/pkg/ui"
)

func TestIsMarkdownOnlyForAMarkdownMediaType(t *testing.T) {
	for mediaType, want := range map[string]bool{
		"text/markdown":                true,
		"text/markdown; charset=utf-8": true,
		"TEXT/Markdown":                true,
		"text/plain":                   false,
		"application/json":             false,
		"":                             false,
	} {
		t.Run(mediaType, func(t *testing.T) {
			if got := ui.IsMarkdownForTest(mediaType); got != want {
				t.Errorf("IsMarkdown(%q) = %t, want %t", mediaType, got, want)
			}
		})
	}
}

func TestMarkdownLookingTextWithoutAMediaTypeIsShownAsSent(t *testing.T) {
	m := ui.NewModel(ui.Config{})
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})

	updated, _ = updated.Update(ui.NewAgentResponseMsgForTest("# Pods\n\nThere are **three**"))

	content := updated.(ui.Model).ChatViewportContentForTest()
	if !strings.Contains(content, "# Pods") || !strings.Contains(content, "**three**") {
		t.Errorf("expected text without a media type to be shown as sent, got:\n%s", content)
	}
}

func TestAMarkdownMediaTypeRendersTheText(t *testing.T) {
	m := ui.NewModel(ui.Config{})
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})

	updated, _ = updated.Update(ui.NewAgentResponsePartsMsgForTest([]*a2a.Part{markdownPart("this is _important_ now")}))

	content := updated.(ui.Model).ChatViewportContentForTest()
	if strings.Contains(content, "_important_") || !strings.Contains(content, "important") {
		t.Errorf("expected the emphasis to be rendered, got:\n%s", content)
	}
}

func TestAPlainMediaTypeKeepsMarkdownLookingTextAsItIs(t *testing.T) {
	m := ui.NewModel(ui.Config{})
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	part := a2a.NewTextPart("# Not a heading")
	part.MediaType = "text/plain"

	updated, _ = updated.Update(ui.NewAgentResponsePartsMsgForTest([]*a2a.Part{part}))

	if content := updated.(ui.Model).ChatViewportContentForTest(); !strings.Contains(content, "# Not a heading") {
		t.Errorf("expected the text to be shown as sent, got:\n%s", content)
	}
}

func TestAStreamedMarkdownMediaTypeIsRendered(t *testing.T) {
	m := ui.NewModel(ui.Config{})
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})

	updated, _ = updated.Update(ui.NewAgentStreamPartsMsgForTest([]*a2a.Part{markdownPart("so _very_ nearly")}, false))

	if content := updated.(ui.Model).ChatViewportContentForTest(); strings.Contains(content, "_very_") {
		t.Errorf("expected the streamed emphasis to be rendered, got:\n%s", content)
	}
}

func TestAMarkdownTableFitsTheChatBoxWithoutWrapping(t *testing.T) {
	table := "| Name | State | Version | Nodes | Provider | Created |\n|---|---|---|---|---|---|\n" +
		"| local | active | v1.31.4+rke2r1 | 3 | rke2 | 2026-11-30T10:21:00Z |\n" +
		"| dev | provisioning | v1.32.0+rke2r1 | 1 | rke2 | 2026-12-16T13:02:11Z |"
	for _, width := range []int{80, 100, 120} {
		t.Run(fmt.Sprintf("width %d", width), func(t *testing.T) {
			m := ui.NewModel(ui.Config{})
			updated, _ := m.Update(tea.WindowSizeMsg{Width: width, Height: 40})

			updated, _ = updated.Update(ui.NewAgentResponsePartsMsgForTest([]*a2a.Part{markdownPart(table)}))

			content := ansi.Strip(updated.(ui.Model).ChatViewportContentForTest())
			for line := range strings.SplitSeq(content, "\n") {
				inner := strings.Trim(line, "│ \t")
				if inner != "" && strings.Trim(inner, "─") == "" && !strings.ContainsAny(line, "╭╰") {
					t.Errorf("a table rule has wrapped onto its own line %q in:\n%s", line, content)
				}
			}
		})
	}
}

func TestAgentMarkdownIsRenderedInTheChat(t *testing.T) {
	m := ui.NewModel(ui.Config{})
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})

	updated, _ = updated.Update(ui.NewAgentResponsePartsMsgForTest([]*a2a.Part{markdownPart("# Pods\n\nThere are **three** pods:\n\n- web\n- db\n- cache")}))

	content := updated.(ui.Model).ChatViewportContentForTest()
	for _, shown := range []string{"Pods", "three", "web", "cache"} {
		if !strings.Contains(content, shown) {
			t.Errorf("expected %q to be shown, got:\n%s", shown, content)
		}
	}
	for _, raw := range []string{"# Pods", "**three**"} {
		if strings.Contains(content, raw) {
			t.Errorf("expected the Markdown syntax %q to be rendered away, got:\n%s", raw, content)
		}
	}
}

func TestAgentPlainTextIsShownAsItIs(t *testing.T) {
	m := ui.NewModel(ui.Config{})
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})

	updated, _ = updated.Update(ui.NewAgentResponseMsgForTest("Wait - what? 5 * 3 is 15."))

	if content := updated.(ui.Model).ChatViewportContentForTest(); !strings.Contains(content, "Wait - what? 5 * 3 is 15.") {
		t.Errorf("expected plain text to be unchanged, got:\n%s", content)
	}
}

func TestAStreamingMarkdownAnswerIsRenderedToo(t *testing.T) {
	m := ui.NewModel(ui.Config{})
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})

	updated, _ = updated.Update(ui.NewAgentStreamPartsMsgForTest([]*a2a.Part{markdownPart("## Result\n\nIt is **done**")}, false))

	content := updated.(ui.Model).ChatViewportContentForTest()
	if strings.Contains(content, "**done**") || strings.Contains(content, "## Result") {
		t.Errorf("expected the streamed Markdown to be rendered, got:\n%s", content)
	}
}

func markdownPart(text string) *a2a.Part {
	part := a2a.NewTextPart(text)
	part.MediaType = "text/markdown"
	return part
}
