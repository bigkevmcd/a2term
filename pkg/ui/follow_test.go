package ui_test

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/a2aproject/a2a-go/v2/a2a"

	"github.com/muncus/a2term/pkg/agent"
	"github.com/muncus/a2term/pkg/ui"
)

// waitingClient is an agent which answers with a task which isn't finished, and says how it ends.
type waitingClient struct {
	a2uiTestClient
	streams bool
	// sent says how the agent was spoken to.
	sent []string
}

var (
	_ agent.Client   = (*waitingClient)(nil)
	_ agent.Streamer = (*waitingClient)(nil)
	_ agent.Follower = (*waitingClient)(nil)
)

func (c *waitingClient) SupportsStreaming() bool { return c.streams }

func (c *waitingClient) SendMessage(context.Context, string) ([]*a2a.Part, error) {
	c.sent = append(c.sent, "send")
	return []*a2a.Part{a2a.NewTextPart("Waiting for the user to approve")}, nil
}

func (c *waitingClient) StreamMessage(_ context.Context, _ string, onChunk func([]*a2a.Part, bool, error)) error {
	c.sent = append(c.sent, "stream")
	onChunk([]*a2a.Part{a2a.NewTextPart("Waiting for the user to approve")}, false, nil)
	onChunk([]*a2a.Part{a2a.NewTextPart("The request expired before the user decided")}, true, nil)
	return nil
}

func (c *waitingClient) CurrentSession() agent.SessionInfo {
	return agent.SessionInfo{TaskID: "task-1"}
}

func (c *waitingClient) Follow(_ context.Context, onUpdate func([]*a2a.Part, bool, error)) error {
	c.sent = append(c.sent, "follow")
	onUpdate([]*a2a.Part{a2a.NewTextPart("The request expired before the user decided")}, true, nil)
	return nil
}

// run does what Bubble Tea does with a command: it runs it, and gives what it returns to the model.
func run(m tea.Model, cmd tea.Cmd) tea.Model {
	for range 20 {
		if cmd == nil {
			return m
		}
		msg := cmd()
		if msg == nil {
			return m
		}
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, c := range batch {
				m = run(m, c)
			}
			return m
		}
		m, cmd = m.Update(msg)
	}
	return m
}

func chatOf(m tea.Model) string {
	var sb strings.Builder
	for _, item := range m.(ui.Model).Items() {
		sb.WriteString(item.Content + "\n")
	}
	return sb.String()
}

func TestAnAgentWhichStreamsIsSentTheMessageAsAStream(t *testing.T) {
	cli := &waitingClient{streams: true}
	m := ui.NewModel(ui.Config{Client: cli})

	got := run(m, m.SendForTest("ask"))

	if want := []string{"stream"}; strings.Join(cli.sent, ",") != strings.Join(want, ",") {
		t.Errorf("agent was spoken to with %v, want %v", cli.sent, want)
	}
	if text := chatOf(got); !strings.Contains(text, "expired before the user decided") {
		t.Errorf("chat doesn't say how the request ended:\n%s", text)
	}
	if got.(ui.Model).IsLoading() {
		t.Error("model is still loading after the stream ended")
	}
}

func TestAnAgentWhichDoesntStreamIsFollowedAfterItsReply(t *testing.T) {
	cli := &waitingClient{streams: false}
	m := ui.NewModel(ui.Config{Client: cli})

	got := run(m, m.SendForTest("ask"))

	if want := []string{"send", "follow"}; strings.Join(cli.sent, ",") != strings.Join(want, ",") {
		t.Errorf("agent was spoken to with %v, want %v", cli.sent, want)
	}
	if text := chatOf(got); !strings.Contains(text, "expired before the user decided") {
		t.Errorf("chat doesn't say how the request ended:\n%s", text)
	}
}
