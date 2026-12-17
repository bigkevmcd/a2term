package ui_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/muncus/a2term/pkg/ui"
)

func TestAStreamWhichEndsWithoutAMessageKeepsWhatItStreamed(t *testing.T) {
	m := ui.NewModel(ui.Config{})
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})

	updated, _ = updated.Update(ui.NewAgentStreamChunkMsgForTest("The answer is 42.", false))
	updated, _ = updated.Update(ui.NewAgentStreamChunkMsgForTest("", true))

	if content := updated.View().Content; !strings.Contains(content, "The answer is 42.") {
		t.Errorf("expected the streamed text to stay after the stream ended, got %q", content)
	}
}

func TestAMessageTypedWhileAReplyIsInProgressWaitsForTheReply(t *testing.T) {
	m := ui.NewModel(ui.Config{Client: &a2uiTestClient{}})
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	updated, _ = submit(updated, "first question")

	updated, _ = submit(updated, "second question")

	model := updated.(ui.Model)
	if got := model.InputValue(); got != "second question" {
		t.Errorf("expected the second message to stay in the input, got %q", got)
	}
	if content := model.ChatViewportContentForTest(); strings.Contains(content, "second question") {
		t.Errorf("expected the second message not to be posted yet, got:\n%s", content)
	}
}

func TestACommandTypedWhileAReplyIsInProgressStillRuns(t *testing.T) {
	m := ui.NewModel(ui.Config{Client: &a2uiTestClient{}})
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	updated, _ = submit(updated, "first question")

	updated, _ = submit(updated, "/reset")

	if content := updated.(ui.Model).ChatViewportContentForTest(); !strings.Contains(content, "Session task and context reset.") {
		t.Errorf("expected /reset to run, got:\n%s", content)
	}
}

// submit types text into the input and presses Enter.
func submit(m tea.Model, text string) (tea.Model, tea.Cmd) {
	for _, r := range text {
		m, _ = m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	return m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
}
