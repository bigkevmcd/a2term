package ui

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/google/uuid"

	"github.com/muncus/a2term/pkg/agent"
)

// cancelReply stops waiting for the agent's reply and asks the agent to stop work on its task.
func (m *Model) cancelReply() tea.Cmd {
	var taskID string
	canceller, canCancel := m.client.(agent.Canceller)
	if m.client != nil {
		// Read before the stream ends, which lets the client forget a task which was still working.
		taskID = m.client.CurrentSession().TaskID
	}

	m.stopFollowing()
	m.replyCancelled = true
	m.isLoading = false
	m.isStreaming = false
	m.streamItemID = ""
	m.status = "Connected"
	m.items = append(m.items, NewSystemItem(uuid.NewString(), "Cancelled the reply."))
	m.updateViewportContent()
	m.chatViewport.GotoBottom()
	m.syncActiveViewportMirror()

	if !canCancel || taskID == "" {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return cancelDoneMsg{err: canceller.CancelTask(ctx, taskID)}
	}
}

func (m *Model) handleCancelDone(msg cancelDoneMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.items = append(m.items, NewErrorItem(uuid.NewString(), "The agent could not cancel the task: "+msg.err.Error()))
		m.updateViewportContent()
		m.chatViewport.GotoBottom()
		m.syncActiveViewportMirror()
	}
	return *m, nil
}
