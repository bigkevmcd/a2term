package ui_test

import (
	"testing"

	"golang.org/x/oauth2"

	"github.com/muncus/a2term/pkg/ui"
)

func TestAuthFailureStartsALoginWhenAnOAuthClientIsConfigured(t *testing.T) {
	m := ui.NewModel(ui.Config{AgentURL: "http://agent.example.com", OAuthClientID: "my-client"})

	updated, cmd := m.Update(ui.AuthFailureMsgForTest("http://agent.example.com"))

	if cmd == nil {
		t.Fatal("expected a login to start")
	}
	if got := updated.(ui.Model).StatusForTest(); got != "Waiting for login..." {
		t.Errorf("expected the status to say we are waiting for login, got %q", got)
	}
}

func TestAuthFailureWithoutAnOAuthClientDoesNotStartALogin(t *testing.T) {
	m := ui.NewModel(ui.Config{AgentURL: "http://agent.example.com"})

	_, cmd := m.Update(ui.AuthFailureMsgForTest("http://agent.example.com"))

	if cmd != nil {
		t.Error("expected no login without an OAuth client")
	}
}

func TestAuthFailureAfterALoginDoesNotLoginAgain(t *testing.T) {
	m := ui.NewModel(ui.Config{AgentURL: "http://agent.example.com", OAuthClientID: "my-client"})
	m.SetTokensForTest(oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "rejected"}))

	_, cmd := m.Update(ui.AuthFailureMsgForTest("http://agent.example.com"))

	if cmd != nil {
		t.Error("expected no second login, which would loop when the token is rejected")
	}
}
