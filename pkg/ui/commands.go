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
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/google/uuid"
	"github.com/joestump-agent/a2tea/render"
	a2aclient "github.com/muncus/a2term/pkg/a2a"
	"github.com/muncus/a2term/pkg/a2ui"
)

// handleCommand parses and executes user slash commands.
func (m *Model) handleCommand(cmdStr string) (tea.Model, tea.Cmd) {
	parts := strings.Fields(cmdStr)
	cmd := parts[0]

	switch cmd {
	case "/help":
		var sb strings.Builder
		sb.WriteString("📖 github.com/muncus/a2term Commands & Help:\n")
		sb.WriteString("  /help, /quit     - Show this help message / Exit\n")
		sb.WriteString("  /tab <1|2|3>     - Switch tab (chat, surfaces, logs)\n")
		sb.WriteString("  /clear, /reset   - Clear conversation / Reset session & task\n")
		sb.WriteString("  /clear logs      - Clear the Logs tab, keeping the conversation\n")
		sb.WriteString("  /history [clear] - Show recent prompt history or clear it\n")
		sb.WriteString("  /agent <url>     - Connect to an agent endpoint\n")
		sb.WriteString("  /card [url]      - Show the current agent card / connect via card URL\n")
		sb.WriteString("  /auth <token>    - Set or update bearer authorization token\n")
		sb.WriteString("  /login           - Sign in with OAuth, as the agent card describes\n")
		sb.WriteString("  /sendnow [text]  - Cancel the reply in progress and send what is queued, and text\n\n")
		sb.WriteString("⌨️ Keybindings:\n")
		sb.WriteString("  [F1..F3] / [Shift+←/→] - Switch or cycle tabs\n")
		sb.WriteString("  [Tab] / [Shift+Tab]    - Cycle tabs, or controls on a focused surface\n")
		sb.WriteString("  [Ctrl+F] / [Esc]       - Next surface / Clear input or modal, or return to chat\n")
		sb.WriteString("  [Enter]                - Send message / activate focused button\n")
		sb.WriteString("  [Up/Dn] / [Ctrl+P/N]   - Recall previous / next prompt in history\n")
		sb.WriteString("  [Ctrl+A/E] / [Ctrl+U/K]- Line start/end • Delete before/after cursor\n")
		sb.WriteString("  [Ctrl+W] / [Alt+B/F]   - Delete word • Move word backward/forward\n")
		sb.WriteString("  [PgUp/Dn] / [Shift+↑/↓]- Scroll half page / 3 lines\n")
		sb.WriteString("  [Ctrl+Home / End]      - Jump to top / bottom of scrollback\n")
		sb.WriteString("  [Ctrl+L] / [Ctrl+C]    - Redraw screen / Cancel input or Quit")
		m.items = append(m.items, NewSystemItem(uuid.NewString(), sb.String()))

	case "/history":
		if len(parts) > 1 && strings.ToLower(parts[1]) == "clear" {
			m.history = make([]string, 0)
			m.historyIndex = 0
			m.historyDraft = ""
			m.items = append(m.items, NewSystemItem(uuid.NewString(), "Input history cleared."))
			m.updateViewportContent()
			m.chatViewport.GotoBottom()
			m.syncActiveViewportMirror()
			return *m, nil
		}
		if len(m.history) == 0 {
			m.items = append(m.items, NewSystemItem(uuid.NewString(), "No input history yet."))
		} else {
			var sb strings.Builder
			sb.WriteString("📜 Input History:\n")
			for i, h := range m.history {
				sb.WriteString(fmt.Sprintf("  %d: %s\n", i+1, h))
			}
			m.items = append(m.items, NewSystemItem(uuid.NewString(), strings.TrimRight(sb.String(), "\n")))
		}
		m.updateViewportContent()
		m.chatViewport.GotoBottom()
		m.syncActiveViewportMirror()
		return *m, nil

	case "/tab":
		if len(parts) < 2 {
			m.items = append(m.items, NewSystemItem(uuid.NewString(), "Usage: /tab <1|2|3|chat|surfaces|logs>"))
			m.updateViewportContent()
			return *m, nil
		}
		target := strings.ToLower(parts[1])
		switch target {
		case "1", "chat":
			return *m, m.SetActiveTab(TabChat)
		case "2", "surfaces", "surface", "a2ui":
			return *m, m.SetActiveTab(TabSurfaces)
		case "3", "logs", "log":
			return *m, m.SetActiveTab(TabLogs)
		default:
			m.items = append(m.items, NewErrorItem(uuid.NewString(), fmt.Sprintf("Unknown tab: %q. Use chat, surfaces, or logs.", parts[1])))
			m.updateViewportContent()
			return *m, nil
		}

	case "/clear":
		if len(parts) > 1 && parts[1] == "logs" {
			m.clearLogs()
			return *m, nil
		}
		m.items = make([]FeedItem, 0)
		m.queue = nil
		m.focusedSurfaceIndex = -1
		m.focusMode = FocusInput
		m.surfaceFeedMap = make(map[string]string)
		m.items = append(m.items, NewSystemItem(uuid.NewString(), "Conversation history cleared."))
		m.updateViewportContent()
		m.chatViewport.GotoBottom()
		m.surfacesViewport.GotoTop()
		m.logsViewport.GotoTop()
		m.syncActiveViewportMirror()
		return *m, nil

	case "/reset":
		m.queue = nil
		m.surfaceFeedMap = make(map[string]string)
		m.surfaceManager = a2ui.NewSurfaceManager()
		m.dispatcher = a2ui.NewDispatcher(m.surfaceManager, render.WithStyles(a2ui.DefaultTerminalStyles()))
		if m.client != nil {
			m.client.ResetSession()
			m.items = append(m.items, NewSystemItem(uuid.NewString(), "Session task and context reset."))
		} else {
			m.items = append(m.items, NewSystemItem(uuid.NewString(), "Session reset (no active client)."))
		}

	case "/agent":
		if len(parts) < 2 {
			m.items = append(m.items, NewErrorItem(uuid.NewString(), "Usage: /agent <url>"))
		} else {
			url := parts[1]
			m.queue = nil
			m.agentURL = url
			m.cardURL = ""
			m.isLoading = true
			m.status = "Connecting..."
			m.updateViewportContent()
			return *m, m.reconnectCmd(a2aclient.ClientOptions{AgentURL: url, AuthToken: m.authToken, TokenSource: m.tokens, Insecure: m.insecure}, url)
		}

	case "/card":
		if len(parts) < 2 {
			if m.client == nil {
				m.items = append(m.items, NewErrorItem(uuid.NewString(), "No agent connected. Use /agent <url> or /card <url> to connect."))
			} else if provider, ok := m.client.(interface{ AgentCard() *a2a.AgentCard }); !ok {
				m.items = append(m.items, NewErrorItem(uuid.NewString(), "No agent card is available for the current connection."))
			} else {
				current := provider.AgentCard()
				if current == nil {
					m.items = append(m.items, NewErrorItem(uuid.NewString(), "No agent card is available for the current connection."))
				} else {
					item := NewSystemItem(uuid.NewString(), formatAgentCard(current))
					item.Kind = KindAgentCard
					m.items = append(m.items, item)
					m.updateViewportContent()
					m.chatViewport.SetYOffset(m.chatViewport.TotalLineCount() - lipgloss.Height(m.renderChatFeedItem(len(m.items)-1, item)))
					m.syncActiveViewportMirror()
					return *m, nil
				}
			}
		} else {
			url := parts[1]
			m.queue = nil
			m.cardURL = url
			m.agentURL = ""
			m.isLoading = true
			m.status = "Resolving card..."
			m.updateViewportContent()
			return *m, m.reconnectCmd(a2aclient.ClientOptions{CardURL: url, AuthToken: m.authToken, TokenSource: m.tokens, Insecure: m.insecure}, url)
		}

	case "/auth":
		if len(parts) < 2 {
			if m.authToken != "" {
				m.items = append(m.items, NewSystemItem(uuid.NewString(), "Bearer token is currently configured."))
			} else {
				m.items = append(m.items, NewSystemItem(uuid.NewString(), "No bearer token configured. Usage: /auth <token>"))
			}
		} else {
			token := strings.TrimSpace(parts[1])
			if token == "none" || token == "clear" || token == `""` {
				m.authToken = ""
				m.items = append(m.items, NewSystemItem(uuid.NewString(), "Bearer authorization token cleared."))
			} else {
				m.authToken = token
				m.items = append(m.items, NewSystemItem(uuid.NewString(), "Bearer authorization token updated."))
			}
			target := m.agentURL
			opts := a2aclient.ClientOptions{AgentURL: target, AuthToken: m.authToken, TokenSource: m.tokens, Insecure: m.insecure}
			if target == "" {
				target = m.cardURL
				opts = a2aclient.ClientOptions{CardURL: target, AuthToken: m.authToken, TokenSource: m.tokens, Insecure: m.insecure}
			}
			if target != "" {
				m.isLoading = true
				m.status = "Reconnecting with updated auth..."
				m.updateViewportContent()
				return *m, m.reconnectCmd(opts, target)
			}
		}

	case "/login":
		return *m, m.startLogin()

	case "/sendnow":
		return *m, m.sendNow(strings.TrimSpace(strings.TrimPrefix(cmdStr, "/sendnow")))

	case "/quit", "/exit":
		return *m, tea.Quit

	default:
		m.items = append(m.items, NewErrorItem(uuid.NewString(), fmt.Sprintf("Unknown command: %s. Type /help for available commands.", cmd)))
	}

	m.updateViewportContent()
	m.chatViewport.GotoBottom()
	m.syncActiveViewportMirror()
	return *m, nil
}

func formatAgentCard(card *a2a.AgentCard) string {
	var sb strings.Builder
	sb.WriteString("Agent Card\n")
	writeField := func(label, value string) {
		if value != "" {
			fmt.Fprintf(&sb, "%s: %s\n", label, value)
		}
	}
	writeField("Name", card.Name)
	writeField("Description", card.Description)
	writeField("Version", card.Version)
	if card.Provider != nil {
		writeField("Provider", card.Provider.Org)
		writeField("Provider URL", card.Provider.URL)
	}
	writeField("Documentation", card.DocumentationURL)
	writeField("Input modes", strings.Join(card.DefaultInputModes, ", "))
	writeField("Output modes", strings.Join(card.DefaultOutputModes, ", "))
	fmt.Fprintf(&sb, "\nCapabilities\n  Streaming: %t\n  Push notifications: %t\n  Extended agent card: %t\n",
		card.Capabilities.Streaming, card.Capabilities.PushNotifications, card.Capabilities.ExtendedAgentCard)
	for _, extension := range card.Capabilities.Extensions {
		fmt.Fprintf(&sb, "  Extension: %s", extension.URI)
		if extension.Required {
			sb.WriteString(" (required)")
		}
		sb.WriteString("\n")
		if extension.Description != "" {
			fmt.Fprintf(&sb, "    %s\n", extension.Description)
		}
	}
	if len(card.SupportedInterfaces) > 0 {
		sb.WriteString("\nInterfaces\n")
		for _, iface := range card.SupportedInterfaces {
			if iface != nil {
				fmt.Fprintf(&sb, "  %s: %s (protocol %s)\n", iface.ProtocolBinding, iface.URL, iface.ProtocolVersion)
				if iface.Tenant != "" {
					fmt.Fprintf(&sb, "    Tenant: %s\n", iface.Tenant)
				}
			}
		}
	}
	if security := formatSecurity(card); security != "" {
		sb.WriteString("\n" + security + "\n")
	}
	if len(card.Skills) > 0 {
		sb.WriteString("\nSkills\n")
		for _, skill := range card.Skills {
			fmt.Fprintf(&sb, "  %s", skill.Name)
			if skill.ID != "" {
				fmt.Fprintf(&sb, " (%s)", skill.ID)
			}
			sb.WriteString("\n")
			if skill.Description != "" {
				fmt.Fprintf(&sb, "    %s\n", skill.Description)
			}
			if len(skill.SecurityRequirements) > 0 {
				fmt.Fprintf(&sb, "    Requires one of: %s\n", formatRequirements(skill.SecurityRequirements))
			}
			for _, field := range []struct {
				label  string
				values []string
			}{{"Tags", skill.Tags}, {"Input modes", skill.InputModes}, {"Output modes", skill.OutputModes}, {"Examples", skill.Examples}} {
				if len(field.values) > 0 {
					fmt.Fprintf(&sb, "    %s: %s\n", field.label, strings.Join(field.values, ", "))
				}
			}
		}
	}
	return strings.TrimSuffix(sb.String(), "\n")
}

// clearLogs removes what the Logs tab shows, log entries and the data parts of replies, and leaves the
// conversation.
func (m *Model) clearLogs() {
	kept := m.items[:0]
	for _, item := range m.items {
		if item.Kind != KindLog && item.Kind != KindToolCall {
			kept = append(kept, item)
		}
	}
	m.items = kept
	m.updateViewportContent()
	m.updateLogsViewportContent()
	m.logsViewport.GotoTop()
	m.syncActiveViewportMirror()
}
