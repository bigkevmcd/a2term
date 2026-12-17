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
