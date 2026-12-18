package ui_test

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/google/go-cmp/cmp"

	"github.com/muncus/a2term/pkg/agent"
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

func TestAMessageTypedWhileAReplyIsInProgressIsQueued(t *testing.T) {
	m := ui.NewModel(ui.Config{Client: &a2uiTestClient{}})
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	updated, _ = submit(updated, "first question")

	updated, _ = submit(updated, "second question")

	model := updated.(ui.Model)
	if got := model.InputValue(); got != "" {
		t.Errorf("expected the queued message to leave the input, got %q", got)
	}
	if content := model.ChatViewportContentForTest(); !strings.Contains(content, "Queued") || !strings.Contains(content, "/sendnow") {
		t.Errorf("expected the chat to say the message is queued and how to send it now, got:\n%s", content)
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

func TestEscapeCancelsAReplyInProgress(t *testing.T) {
	client := &cancellableClient{a2uiTestClient: &a2uiTestClient{}}
	m := ui.NewModel(ui.Config{Client: client})
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	updated, _ = submit(updated, "a long question")

	updated, cmd := updated.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	updated = run(updated, cmd)

	if diff := cmp.Diff([]string{"task-1"}, client.cancelled); diff != "" {
		t.Errorf("cancelled tasks mismatch (-want +got):\n%s", diff)
	}
	model := updated.(ui.Model)
	if got := model.StatusForTest(); got != "Connected" {
		t.Errorf("expected the model to stop waiting, status is %q", got)
	}
	if content := model.ChatViewportContentForTest(); !strings.Contains(content, "Cancelled") {
		t.Errorf("expected the chat to say the reply was cancelled, got:\n%s", content)
	}
}

func TestEscapeWithoutAReplyInProgressCancelsNothing(t *testing.T) {
	client := &cancellableClient{a2uiTestClient: &a2uiTestClient{}}
	m := ui.NewModel(ui.Config{Client: client})
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})

	updated, cmd := updated.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	run(updated, cmd)

	if len(client.cancelled) != 0 {
		t.Errorf("expected nothing to be cancelled, got %v", client.cancelled)
	}
}

func TestAChunkWhichArrivesAfterACancelIsIgnored(t *testing.T) {
	client := &cancellableClient{a2uiTestClient: &a2uiTestClient{}}
	m := ui.NewModel(ui.Config{Client: client})
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	updated, _ = submit(updated, "a long question")
	updated, cmd := updated.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	updated = run(updated, cmd)

	updated, _ = updated.Update(ui.NewAgentStreamChunkMsgForTest("too late", false))

	model := updated.(ui.Model)
	if got := model.StatusForTest(); got != "Connected" {
		t.Errorf("expected a late chunk not to bring back the streaming status, got %q", got)
	}
	if content := model.ChatViewportContentForTest(); strings.Contains(content, "too late") {
		t.Errorf("expected a late chunk not to be shown, got:\n%s", content)
	}
}

// submit types text into the input and presses Enter.
func submit(m tea.Model, text string) (tea.Model, tea.Cmd) {
	for _, r := range text {
		m, _ = m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	return m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
}

// cancellableClient is a client with a task in progress, which records the tasks it is asked to cancel.
type cancellableClient struct {
	*a2uiTestClient
	cancelled []string
}

func (c *cancellableClient) CurrentSession() agent.SessionInfo {
	return agent.SessionInfo{TaskID: "task-1"}
}

func (c *cancellableClient) CancelTask(_ context.Context, taskID string) error {
	c.cancelled = append(c.cancelled, taskID)
	return nil
}
