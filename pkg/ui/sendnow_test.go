package ui_test

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/google/go-cmp/cmp"

	"github.com/muncus/a2term/pkg/agent"
	"github.com/muncus/a2term/pkg/ui"
)

func TestQueuedMessagesAreSentTogetherWhenTheReplyEnds(t *testing.T) {
	client := &recordingClient{a2uiTestClient: &a2uiTestClient{}}
	updated := busyModel(client)
	updated, _ = submit(updated, "second")
	updated, _ = submit(updated, "third")

	updated, cmd := updated.Update(ui.NewAgentStreamChunkMsgForTest("", true))
	run(updated, cmd)

	if diff := cmp.Diff([]string{"send second\n\nthird"}, client.events); diff != "" {
		t.Errorf("events mismatch (-want +got):\n%s", diff)
	}
}

func TestSendNowSendsTheQueueAtOnceAndCancelsTheReply(t *testing.T) {
	client := &recordingClient{a2uiTestClient: &a2uiTestClient{}}
	updated := busyModel(client)
	updated, _ = submit(updated, "second")

	updated, cmd := submit(updated, "/sendnow")
	run(updated, cmd)

	if diff := cmp.Diff([]string{"cancel task-1", "send second"}, client.events); diff != "" {
		t.Errorf("events mismatch (-want +got):\n%s", diff)
	}
}

func TestSendNowSendsItsOwnTextAfterTheQueue(t *testing.T) {
	client := &recordingClient{a2uiTestClient: &a2uiTestClient{}}
	updated := busyModel(client)
	updated, _ = submit(updated, "second")

	updated, cmd := submit(updated, "/sendnow third")
	run(updated, cmd)

	if diff := cmp.Diff([]string{"cancel task-1", "send second\n\nthird"}, client.events); diff != "" {
		t.Errorf("events mismatch (-want +got):\n%s", diff)
	}
}

func TestSendNowWithNothingToSendSaysSo(t *testing.T) {
	client := &recordingClient{a2uiTestClient: &a2uiTestClient{}}
	m := ui.NewModel(ui.Config{Client: client})
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})

	updated, cmd := submit(updated, "/sendnow")
	run(updated, cmd)

	if len(client.events) != 0 {
		t.Errorf("expected nothing to happen, got %v", client.events)
	}
	if content := updated.(ui.Model).ChatViewportContentForTest(); !strings.Contains(content, "Nothing to send") {
		t.Errorf("expected the chat to say there is nothing to send, got:\n%s", content)
	}
}

func TestSendNowWhenNothingIsInProgressJustSends(t *testing.T) {
	client := &recordingClient{a2uiTestClient: &a2uiTestClient{}}
	m := ui.NewModel(ui.Config{Client: client})
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})

	updated, cmd := submit(updated, "/sendnow hello")
	run(updated, cmd)

	if diff := cmp.Diff([]string{"send hello"}, client.events); diff != "" {
		t.Errorf("events mismatch (-want +got):\n%s", diff)
	}
}

func TestTheOldRepliesChunksAreIgnoredAfterSendNow(t *testing.T) {
	client := &recordingClient{a2uiTestClient: &a2uiTestClient{}}
	updated := busyModel(client)
	oldReply := updated.(ui.Model).ReplyForTest()
	updated, cmd := submit(updated, "/sendnow again")
	updated = run(updated, cmd)

	updated, _ = updated.Update(ui.NewAgentStreamChunkMsgOfReplyForTest("from the old reply", false, oldReply))
	stale := updated.(ui.Model).ChatViewportContentForTest()
	newReply := updated.(ui.Model).ReplyForTest()
	updated, _ = updated.Update(ui.NewAgentStreamChunkMsgOfReplyForTest("from the new reply", false, newReply))
	current := updated.(ui.Model).ChatViewportContentForTest()

	if strings.Contains(stale, "from the old reply") {
		t.Errorf("expected the old reply to be ignored, got:\n%s", stale)
	}
	if !strings.Contains(current, "from the new reply") {
		t.Errorf("expected the new reply to be shown, got:\n%s", current)
	}
}

func TestAMessageSentAfterAFailedReplyCarriesWhatWasQueued(t *testing.T) {
	client := &recordingClient{a2uiTestClient: &a2uiTestClient{}}
	updated := busyModel(client)
	updated, _ = submit(updated, "second")
	updated, _ = updated.Update(ui.AuthFailureMsgForTest("http://agent.example.com"))

	updated, cmd := submit(updated, "third")
	run(updated, cmd)

	if diff := cmp.Diff([]string{"send second\n\nthird"}, client.events); diff != "" {
		t.Errorf("events mismatch (-want +got):\n%s", diff)
	}
}

func TestResetDiscardsWhatWasQueued(t *testing.T) {
	client := &recordingClient{a2uiTestClient: &a2uiTestClient{}}
	updated := busyModel(client)
	updated, _ = submit(updated, "second")
	updated, _ = submit(updated, "/reset")

	updated, cmd := submit(updated, "/sendnow")
	run(updated, cmd)

	if len(client.events) != 0 {
		t.Errorf("expected the queue to be gone, got %v", client.events)
	}
}

// busyModel is a model whose first message is still waiting for its reply.
func busyModel(client agent.Client) tea.Model {
	m := ui.NewModel(ui.Config{Client: client})
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	updated, _ = submit(updated, "first")
	return updated
}

// recordingClient has a task in progress, and records what it is asked to do, in order.
type recordingClient struct {
	*a2uiTestClient
	events []string
}

func (c *recordingClient) CurrentSession() agent.SessionInfo {
	return agent.SessionInfo{TaskID: "task-1"}
}

func (c *recordingClient) CancelTask(_ context.Context, taskID string) error {
	c.events = append(c.events, "cancel "+taskID)
	return nil
}

func (c *recordingClient) SendMessage(_ context.Context, text string) ([]*a2a.Part, error) {
	c.events = append(c.events, "send "+text)
	return []*a2a.Part{a2a.NewTextPart("ok")}, nil
}
