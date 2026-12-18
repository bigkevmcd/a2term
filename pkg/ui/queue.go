package ui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/google/uuid"
)

// queueMessage keeps a message written while a reply is in progress.
func (m *Model) queueMessage(text string) {
	m.queue = append(m.queue, text)
	m.items = append(m.items, NewSystemItem(uuid.NewString(),
		"Queued: "+text+"\n   It is sent when the reply ends. /sendnow sends it now."))
	m.updateViewportContent()
	m.chatViewport.GotoBottom()
	m.syncActiveViewportMirror()
}

// takeQueue returns the queued messages followed by draft, as one message, and empties the queue. It
// reports false when there is nothing to send.
func (m *Model) takeQueue(draft string) (string, bool) {
	messages := m.queue
	if draft != "" {
		messages = append(messages[:len(messages):len(messages)], draft)
	}
	m.queue = nil
	if len(messages) == 0 {
		return "", false
	}
	return strings.Join(messages, "\n\n"), true
}

// flushQueue sends what was queued, if anything was.
func (m *Model) flushQueue() tea.Cmd {
	text, ok := m.takeQueue("")
	if !ok {
		return nil
	}
	return m.postMessage(text)
}

// sendNow sends the queued messages and draft at once. A reply in progress is cancelled first, which is
// why it is a command to be asked for and not what Enter does.
func (m *Model) sendNow(draft string) tea.Cmd {
	text, ok := m.takeQueue(draft)
	if !ok {
		m.items = append(m.items, NewSystemItem(uuid.NewString(), "Nothing to send."))
		m.updateViewportContent()
		m.chatViewport.GotoBottom()
		m.syncActiveViewportMirror()
		return nil
	}
	if m.isLoading || m.isStreaming {
		return m.cancelReply(&text)
	}
	return m.postMessage(text)
}

// postMessage shows the user's message in the chat and sends it to the agent.
func (m *Model) postMessage(text string) tea.Cmd {
	m.items = append(m.items, NewUserItem(uuid.NewString(), text))
	m.updateViewportContent()
	m.chatViewport.GotoBottom()
	m.syncActiveViewportMirror()

	if m.client == nil {
		diag := DiagnosticInfo{
			Title:     "No Agent Connected",
			TargetURL: m.agentURL,
			Phase:     "Pre-flight Check",
			ErrorMsg:  "Cannot send message because no A2A agent client is connected.",
			Tips: []string{
				"Use '/agent <url>' to connect to an agent endpoint (e.g. /agent http://localhost:9001).",
				"Use '/card <url>' to connect via Agent Card JSON URL.",
				"Use '/help' for more information.",
			},
		}
		m.items = append(m.items, NewDiagnosticItem(uuid.NewString(), diag))
		m.updateViewportContent()
		m.chatViewport.GotoBottom()
		m.logsViewport.GotoBottom()
		m.syncActiveViewportMirror()
		return nil
	}

	m.isLoading = true
	m.status = "Thinking..."
	return tea.Batch(m.sendMessageCmd(text), m.spinner.Tick)
}
