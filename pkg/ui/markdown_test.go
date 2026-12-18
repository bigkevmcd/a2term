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

func TestJSONResponsesAreIndented(t *testing.T) {
	for _, tc := range []struct {
		name string
		part *a2a.Part
		want string
	}{
		{"text with parameters", jsonPart(a2a.NewTextPart(`{"b":12345678901234567890,"a":[true,null]}`), "Application/JSON; charset=utf-8"), "\"b\": 12345678901234567890,\n"},
		{"raw", jsonPart(a2a.NewRawPart([]byte(`{"nested":{"ok":true}}`)), "application/json"), "\"nested\": {\n"},
		{"data", jsonPart(a2a.NewDataPart(map[string]any{"answer": 42}), "application/json"), "\"answer\": 42"},
		{"invalid", jsonPart(a2a.NewTextPart(`{"unfinished":`), "application/json"), `{"unfinished":`},
		{"plain", jsonPart(a2a.NewTextPart(`{"answer":42}`), "text/plain"), `{"answer":42}`},
		{"a2ui-shaped JSON", jsonPart(a2a.NewTextPart(`{"deleteSurface":{"surfaceId":"example"}}`), "application/json"), `"deleteSurface": {`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := ui.NewModel(ui.Config{})
			updated, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
			updated, _ = updated.Update(ui.NewAgentResponsePartsMsgForTest([]*a2a.Part{tc.part}))
			content := ansi.Strip(updated.(ui.Model).ChatViewportContentForTest())
			// Message borders and padding appear after each displayed line.
			if !strings.Contains(content, strings.TrimSuffix(tc.want, "\n")) {
				t.Errorf("expected %q in chat, got:\n%s", tc.want, content)
			}
		})
	}
}

func TestStreamedJSONIsShownUntilComplete(t *testing.T) {
	m := ui.NewModel(ui.Config{})
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	updated, _ = updated.Update(ui.NewAgentStreamPartsMsgForTest([]*a2a.Part{jsonPart(a2a.NewTextPart(`{"answer":`), "application/json")}, false))
	if content := ansi.Strip(updated.(ui.Model).ChatViewportContentForTest()); !strings.Contains(content, `{"answer":`) {
		t.Fatalf("incomplete JSON missing from chat: %s", content)
	}
	updated, _ = updated.Update(ui.NewAgentStreamPartsMsgForTest([]*a2a.Part{jsonPart(a2a.NewTextPart(`{"answer":42}`), "application/json")}, false))
	updated, _ = updated.Update(ui.NewAgentStreamPartsMsgForTest(nil, true))
	if content := ansi.Strip(updated.(ui.Model).ChatViewportContentForTest()); !strings.Contains(content, `"answer": 42`) {
		t.Errorf("completed JSON not formatted: %s", content)
	}
}

func TestStreamedJSONDataIsShownInChatAndLogs(t *testing.T) {
	m := ui.NewModel(ui.Config{})
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	part := jsonPart(a2a.NewDataPart(map[string]any{"answer": 42}), "application/json")
	updated, _ = updated.Update(ui.NewAgentStreamPartsMsgForTest([]*a2a.Part{part}, false))
	updated, _ = updated.Update(ui.NewAgentStreamPartsMsgForTest(nil, true))
	model := updated.(ui.Model)
	if content := ansi.Strip(model.ChatViewportContentForTest()); !strings.Contains(content, `  "answer": 42`) {
		t.Errorf("streamed JSON data not indented in chat: %s", content)
	}
	var logged bool
	for _, item := range model.Items() {
		logged = logged || (item.Kind == ui.KindToolCall && strings.Contains(item.Content, `"answer": 42`))
	}
	if !logged {
		t.Error("streamed JSON data missing from logs")
	}
}

func jsonPart(part *a2a.Part, mediaType string) *a2a.Part {
	part.MediaType = mediaType
	return part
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
