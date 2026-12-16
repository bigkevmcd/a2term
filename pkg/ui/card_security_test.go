package ui_test

import (
	"strings"
	"testing"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/google/go-cmp/cmp"

	"github.com/muncus/a2term/pkg/ui"
)

func TestCardShowsAnOAuthSchemeAndWhatRequiresIt(t *testing.T) {
	card := &a2a.AgentCard{
		Name: "Secured",
		SecuritySchemes: a2a.NamedSecuritySchemes{
			"oauth": a2a.OAuth2SecurityScheme{
				Oauth2MetadataURL: "https://idp.example.com/.well-known/oauth-authorization-server",
				Flows: a2a.AuthorizationCodeOAuthFlow{
					AuthorizationURL: "https://idp.example.com/authorize",
					TokenURL:         "https://idp.example.com/token",
					Scopes:           map[string]string{"openid": "", "agent": "Use the agent"},
					PKCERequired:     true,
				},
			},
		},
		SecurityRequirements: a2a.SecurityRequirementsOptions{
			{"oauth": {"agent", "openid"}},
		},
	}

	want := `Security
  Schemes
    oauth: OAuth 2.0 authorization code (PKCE required)
      Authorization URL: https://idp.example.com/authorize
      Token URL: https://idp.example.com/token
      Metadata URL: https://idp.example.com/.well-known/oauth-authorization-server
      Scopes: agent (Use the agent), openid
  Requires one of
    oauth [agent, openid]`
	if diff := cmp.Diff(want, securitySection(t, card)); diff != "" {
		t.Errorf("security section mismatch (-want +got):\n%s", diff)
	}
}

func TestCardShowsTheOtherKindsOfScheme(t *testing.T) {
	card := &a2a.AgentCard{
		Name: "Secured",
		SecuritySchemes: a2a.NamedSecuritySchemes{
			"basic": a2a.HTTPAuthSecurityScheme{Scheme: "Bearer", BearerFormat: "JWT"},
			"key":   a2a.APIKeySecurityScheme{Location: a2a.APIKeySecuritySchemeLocationHeader, Name: "X-API-Key"},
			"mtls":  a2a.MutualTLSSecurityScheme{},
			"oidc":  a2a.OpenIDConnectSecurityScheme{OpenIDConnectURL: "https://idp.example.com/.well-known/openid-configuration"},
		},
	}

	want := `Security
  Schemes
    basic: HTTP Bearer (JWT)
    key: API key in header X-API-Key
    mtls: Mutual TLS
    oidc: OpenID Connect (https://idp.example.com/.well-known/openid-configuration)`
	if diff := cmp.Diff(want, securitySection(t, card)); diff != "" {
		t.Errorf("security section mismatch (-want +got):\n%s", diff)
	}
}

func TestCardShowsRequirementsThatNeedSeveralSchemes(t *testing.T) {
	card := &a2a.AgentCard{
		Name: "Secured",
		SecurityRequirements: a2a.SecurityRequirementsOptions{
			{"key": {}, "mtls": {}},
			{"oauth": {"read"}},
		},
	}

	want := `Security
  Requires one of
    key + mtls
    oauth [read]`
	if diff := cmp.Diff(want, securitySection(t, card)); diff != "" {
		t.Errorf("security section mismatch (-want +got):\n%s", diff)
	}
}

func TestCardShowsWhatASkillRequires(t *testing.T) {
	card := &a2a.AgentCard{
		Name: "Secured",
		Skills: []a2a.AgentSkill{{
			ID: "deploy", Name: "Deploy",
			SecurityRequirements: a2a.SecurityRequirementsOptions{{"oauth": {"deploy"}}},
		}},
	}

	got := ui.FormatAgentCardForTest(card)

	if want := "    Requires one of: oauth [deploy]\n"; !strings.Contains(got+"\n", want) {
		t.Errorf("expected the skill to show %q, got:\n%s", want, got)
	}
}

func TestCardWithoutSecurityHasNoSecuritySection(t *testing.T) {
	got := ui.FormatAgentCardForTest(&a2a.AgentCard{Name: "Open"})

	if strings.Contains(got, "Security") {
		t.Errorf("expected no security section, got:\n%s", got)
	}
}

// securitySection returns the Security part of the formatted card.
func securitySection(t *testing.T, card *a2a.AgentCard) string {
	t.Helper()
	got := ui.FormatAgentCardForTest(card)
	_, section, found := strings.Cut(got, "Security\n")
	if !found {
		t.Fatalf("no Security section in:\n%s", got)
	}
	section, _, _ = strings.Cut(section, "\n\n")
	return "Security\n" + section
}
