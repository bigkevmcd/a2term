package ui

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/google/uuid"

	a2aclient "github.com/muncus/a2term/pkg/a2a"
)

// loginTimeout is how long the user has to finish signing in.
const loginTimeout = 5 * time.Minute

// startLogin begins an OAuth login against the agent's authorization server.
func (m *Model) startLogin() tea.Cmd {
	opts := a2aclient.ClientOptions{AgentURL: m.agentURL, CardURL: m.cardURL, Insecure: m.insecure}
	if opts.AgentURL == "" && opts.CardURL == "" {
		m.items = append(m.items, NewErrorItem(uuid.NewString(), "No agent to log in to. Use /agent or /card first."))
		m.updateViewportContent()
		return nil
	}
	if m.oauthClientID == "" {
		m.items = append(m.items, NewErrorItem(uuid.NewString(),
			"No OAuth client configured. Start with --oauth-client-id and --oauth-client-secret."))
		m.updateViewportContent()
		return nil
	}
	m.isLoading = true
	m.status = "Waiting for login..."
	m.updateViewportContent()
	return loginCmd(opts, m.oauthIssuer, m.oauthClientID, m.oauthClientSecret, m.oauthListenAddr)
}

// loginCmd resolves the card, then runs the login. It returns the authorization URL as soon as
// there is one, so it can be shown, with a command which waits for the outcome.
func loginCmd(opts a2aclient.ClientOptions, issuer, clientID, clientSecret, listenAddr string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), loginTimeout)

		flow, err := a2aclient.ResolveOAuthFlow(ctx, opts, issuer)
		if err != nil {
			cancel()
			return loginDoneMsg{err: err}
		}

		urls := make(chan string, 1)
		done := make(chan loginDoneMsg, 1)
		go func() {
			defer cancel()
			tokens, err := a2aclient.Login(ctx, a2aclient.LoginOptions{
				Flow:         flow,
				ClientID:     clientID,
				ClientSecret: clientSecret,
				ListenAddr:   listenAddr,
				Insecure:     opts.Insecure,
				OpenURL: func(authURL string) error {
					urls <- authURL
					return nil
				},
			})
			done <- loginDoneMsg{tokens: tokens, err: err}
		}()

		select {
		case authURL := <-urls:
			return loginURLMsg{url: authURL, wait: func() tea.Msg { return <-done }}
		case res := <-done:
			return res
		}
	}
}

func (m *Model) handleLoginURL(msg loginURLMsg) (tea.Model, tea.Cmd) {
	text := "Sign in to continue: " + msg.url
	if err := openBrowserFunc(msg.url); err == nil {
		text = "Opened your browser to sign in. If it did not open: " + msg.url
	}
	m.items = append(m.items, NewSystemItem(uuid.NewString(), text))
	m.updateViewportContent()
	m.chatViewport.GotoBottom()
	return *m, msg.wait
}

func (m *Model) handleLoginDone(msg loginDoneMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.isLoading = false
		m.status = "Login failed"
		m.items = append(m.items, NewErrorItem(uuid.NewString(), "Login failed: "+msg.err.Error()))
		m.updateViewportContent()
		return *m, nil
	}
	m.tokens = msg.tokens
	m.authToken = ""
	m.items = append(m.items, NewSystemItem(uuid.NewString(), "Logged in."))

	target := m.agentURL
	opts := a2aclient.ClientOptions{AgentURL: target, TokenSource: m.tokens, Insecure: m.insecure}
	if target == "" {
		target = m.cardURL
		opts = a2aclient.ClientOptions{CardURL: target, TokenSource: m.tokens, Insecure: m.insecure}
	}
	m.status = "Reconnecting with new login..."
	m.updateViewportContent()
	return *m, m.reconnectCmd(opts, target)
}
