// Copyright 2026 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package ui

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/google/uuid"
	a2aclient "github.com/muncus/a2term/pkg/a2a"
	"github.com/muncus/a2term/pkg/agent"
)

var openBrowserFunc = openBrowser

func openBrowser(targetURL string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", targetURL)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", targetURL)
	default:
		cmd = exec.Command("xdg-open", targetURL)
	}
	return cmd.Start()
}

func (m *Model) handleUIAction(summary string, sendCmd tea.Cmd) (tea.Model, tea.Cmd) {
	m.items = append(m.items, NewActionItem(uuid.NewString(), summary))
	m.toast = summary
	m.updateViewportContent()
	m.chatViewport.GotoBottom()
	m.logsViewport.GotoBottom()
	m.syncActiveViewportMirror()

	var cmds []tea.Cmd
	cmds = append(cmds, m.clearToastAfter(3*time.Second))

	if sendCmd != nil {
		if m.client != nil {
			m.isLoading = true
			m.status = "Sending action..."
			cmds = append(cmds, sendCmd, m.spinner.Tick)
		} else {
			m.items = append(m.items, NewErrorItem(uuid.NewString(), "Cannot send action: No A2A agent connected. Use /agent <url> or /card <url> to connect."))
			m.updateViewportContent()
			m.chatViewport.GotoBottom()
			m.logsViewport.GotoBottom()
			m.syncActiveViewportMirror()
		}
	}
	return *m, tea.Batch(cmds...)
}

func (m *Model) handleLocalUIAction(summary string, localCmd tea.Cmd) (tea.Model, tea.Cmd) {
	m.items = append(m.items, NewActionItem(uuid.NewString(), summary))
	m.toast = summary
	// Local actions do not wait for agent response, so do not set "Sending action..." status
	m.isLoading = false
	if m.status == "Sending action..." {
		if m.client != nil {
			m.status = "Connected"
		} else {
			m.status = "Ready"
		}
	}
	m.updateViewportContent()
	m.chatViewport.GotoBottom()
	m.logsViewport.GotoBottom()
	m.syncActiveViewportMirror()

	var cmds []tea.Cmd
	cmds = append(cmds, m.clearToastAfter(3*time.Second))
	if localCmd != nil {
		cmds = append(cmds, localCmd)
	}
	return *m, tea.Batch(cmds...)
}

func (m *Model) sendMessageCmd(text string) tea.Cmd {
	client := m.client
	target := m.agentURL
	if target == "" {
		target = m.cardURL
	}
	if client == nil {
		return func() tea.Msg {
			return agentErrorMsg{err: fmt.Errorf("agent client not initialized"), target: target, phase: "Pre-flight"}
		}
	}

	// What follows a message outlives it, until another message is sent.
	m.stopFollowing()
	reply := m.replyGen
	ctx, cancel := context.WithCancel(context.Background())
	m.cancelFollow = cancel

	if s, ok := client.(agent.Streamer); ok && s.SupportsStreaming() {
		return listen(func(emit func(tea.Msg)) {
			err := client.StreamMessage(ctx, text, func(parts []*a2a.Part, isFinal bool, err error) {
				if err == nil {
					emit(agentStreamChunkMsg{parts: parts, isFinal: isFinal, reply: reply})
				}
			})
			if err != nil && ctx.Err() == nil {
				emit(agentErrorMsg{err: err, target: target, phase: "StreamMessage Execution"})
			}
		})
	}

	timeout := m.actionTimeout
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	return func() tea.Msg {
		sendCtx, cancelSend := context.WithTimeout(ctx, timeout)
		defer cancelSend()

		parts, err := client.SendMessage(sendCtx, text)
		if err != nil {
			if ctx.Err() != nil {
				return nil // The user gave up on this reply.
			}
			return agentErrorMsg{err: err, target: target, phase: "SendMessage Execution"}
		}
		return agentResponseMsg{parts: parts}
	}
}

// followCmd follows the task which a reply left open, for an agent which doesn't stream. It does nothing
// for an agent which can't be followed, or when no task is open.
func (m *Model) followCmd() tea.Cmd {
	follower, ok := m.client.(agent.Follower)
	if !ok || m.client.CurrentSession().TaskID == "" {
		return nil
	}
	target := m.agentURL
	if target == "" {
		target = m.cardURL
	}
	ctx := m.followContext()
	reply := m.replyGen
	return listen(func(emit func(tea.Msg)) {
		err := follower.Follow(ctx, func(parts []*a2a.Part, isFinal bool, err error) {
			if err == nil {
				emit(agentStreamChunkMsg{parts: parts, isFinal: isFinal, reply: reply})
			}
		})
		if err != nil && ctx.Err() == nil {
			emit(agentErrorMsg{err: err, target: target, phase: "Following the task"})
		}
	})
}

// followContext is the context of what follows the last message.
func (m *Model) followContext() context.Context {
	m.stopFollowing()
	ctx, cancel := context.WithCancel(context.Background())
	m.cancelFollow = cancel
	return ctx
}

func (m *Model) stopFollowing() {
	if m.cancelFollow != nil {
		m.cancelFollow()
		m.cancelFollow = nil
	}
}

// listen runs a producer of messages in the background and gives them to the model one at a time: each
// stream chunk carries the command which waits for the one after it.
func listen(produce func(emit func(tea.Msg))) tea.Cmd {
	ch := make(chan tea.Msg)
	go func() {
		defer close(ch)
		produce(func(msg tea.Msg) { ch <- msg })
	}()
	return waitFor(ch)
}

func waitFor(ch <-chan tea.Msg) tea.Cmd {
	return func() tea.Msg {
		msg, ok := <-ch
		if !ok {
			return nil
		}
		if chunk, ok := msg.(agentStreamChunkMsg); ok && !chunk.isFinal {
			chunk.next = waitFor(ch)
			return chunk
		}
		return msg
	}
}

func (m *Model) sendActionCmd(actionName, surfaceID, sourceID string, contextValues map[string]any, clientDataModel map[string]any) tea.Cmd {
	client := m.client
	target := m.agentURL
	if target == "" {
		target = m.cardURL
	}
	return func() tea.Msg {
		if client == nil {
			return agentErrorMsg{
				err:    fmt.Errorf("agent client not initialized"),
				target: target,
				phase:  "Pre-flight",
			}
		}

		timeout := m.actionTimeout
		if timeout <= 0 {
			timeout = 2 * time.Minute
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()

		parts, err := client.SendA2UIAction(ctx, actionName, surfaceID, sourceID, contextValues, clientDataModel)
		if err != nil {
			return agentErrorMsg{
				err:    err,
				target: target,
				phase:  fmt.Sprintf("SendA2UIAction (%s)", actionName),
			}
		}
		return agentResponseMsg{parts: parts}
	}
}

func (m *Model) reconnectCmd(opts a2aclient.ClientOptions, targetURL string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		cli, err := a2aclient.NewClient(ctx, opts)
		if err != nil {
			return agentErrorMsg{
				err:    err,
				target: targetURL,
				phase:  "Connection Establishment & Card Resolution",
			}
		}
		return reconnectSuccessMsg{
			client:    cli,
			agentName: cli.AgentName(),
			targetURL: targetURL,
		}
	}
}
