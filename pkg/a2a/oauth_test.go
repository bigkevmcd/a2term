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

package a2a_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/google/go-cmp/cmp"

	a2aclient "github.com/muncus/a2term/pkg/a2a"
)

func TestSelectOAuthFlowFindsTheAuthorizationCodeFlow(t *testing.T) {
	card := cardWithOAuthFlow(a2a.AuthorizationCodeOAuthFlow{
		AuthorizationURL: "https://idp.example.com/authorize",
		TokenURL:         "https://idp.example.com/token",
		Scopes:           map[string]string{"openid": "", "agent": "Use the agent"},
		PKCERequired:     true,
	})

	got, ok := a2aclient.SelectOAuthFlow(card)

	if !ok {
		t.Fatal("expected a flow to be selected")
	}
	want := a2aclient.OAuthFlow{
		AuthURL:      "https://idp.example.com/authorize",
		TokenURL:     "https://idp.example.com/token",
		Scopes:       []string{"agent", "openid"},
		PKCERequired: true,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("flow mismatch (-want +got):\n%s", diff)
	}
}

func TestSelectOAuthFlowAddsTheScopesTheCardRequires(t *testing.T) {
	card := cardWithOAuthFlow(a2a.AuthorizationCodeOAuthFlow{
		AuthorizationURL: "https://idp.example.com/authorize",
		TokenURL:         "https://idp.example.com/token",
		Scopes:           map[string]string{"openid": ""},
	})
	card.SecurityRequirements = a2a.SecurityRequirementsOptions{
		{"oauth": {"a2a:invoke", "openid"}},
	}

	got, _ := a2aclient.SelectOAuthFlow(card)

	if diff := cmp.Diff([]string{"a2a:invoke", "openid"}, got.Scopes); diff != "" {
		t.Errorf("scopes mismatch (-want +got):\n%s", diff)
	}
}

func TestSelectOAuthFlowIgnoresScopesRequiredOfOtherSchemes(t *testing.T) {
	card := cardWithOAuthFlow(a2a.AuthorizationCodeOAuthFlow{
		AuthorizationURL: "https://idp.example.com/authorize",
		TokenURL:         "https://idp.example.com/token",
		Scopes:           map[string]string{"openid": ""},
	})
	card.SecurityRequirements = a2a.SecurityRequirementsOptions{
		{"apiKey": {"admin"}},
	}

	got, _ := a2aclient.SelectOAuthFlow(card)

	if diff := cmp.Diff([]string{"openid"}, got.Scopes); diff != "" {
		t.Errorf("scopes mismatch (-want +got):\n%s", diff)
	}
}

func TestSelectOAuthFlowIgnoresOtherFlows(t *testing.T) {
	card := cardWithOAuthFlow(a2a.ClientCredentialsOAuthFlow{TokenURL: "https://idp.example.com/token"})

	if _, ok := a2aclient.SelectOAuthFlow(card); ok {
		t.Error("expected no flow for a client credentials only card")
	}
}

func TestSelectOAuthFlowWithoutACardOrSchemes(t *testing.T) {
	if _, ok := a2aclient.SelectOAuthFlow(nil); ok {
		t.Error("expected no flow for a nil card")
	}
	if _, ok := a2aclient.SelectOAuthFlow(&a2a.AgentCard{}); ok {
		t.Error("expected no flow for a card without security schemes")
	}
}

func TestLoginObtainsATokenWithPKCE(t *testing.T) {
	idp := newFakeIdentityProvider(t)

	source, err := a2aclient.Login(t.Context(), a2aclient.LoginOptions{
		Flow:         idp.flow(),
		ClientID:     "my-client",
		ClientSecret: "my-secret",
		OpenURL:      idp.approve,
	})
	if err != nil {
		t.Fatalf("Login failed: %v", err)
	}

	tok, err := source.Token()
	if err != nil {
		t.Fatalf("Token failed: %v", err)
	}
	if tok.AccessToken != "access-1" {
		t.Errorf("expected access-1, got %q", tok.AccessToken)
	}
	if got := idp.tokenRequest.Get("code_verifier"); challengeFor(got) != idp.challenge {
		t.Errorf("code_verifier %q does not match the challenge %q", got, idp.challenge)
	}
}

func TestLoginReportsADeniedLogin(t *testing.T) {
	idp := newFakeIdentityProvider(t)

	_, err := a2aclient.Login(t.Context(), a2aclient.LoginOptions{
		Flow:     idp.flow(),
		ClientID: "my-client",
		OpenURL:  idp.deny,
	})

	if err == nil || !strings.Contains(err.Error(), "access_denied") {
		t.Errorf("expected an access_denied error, got %v", err)
	}
}

func TestLoginRejectsARedirectWithTheWrongState(t *testing.T) {
	idp := newFakeIdentityProvider(t)

	_, err := a2aclient.Login(t.Context(), a2aclient.LoginOptions{
		Flow:     idp.flow(),
		ClientID: "my-client",
		OpenURL:  idp.forgeState,
	})

	if err == nil || !strings.Contains(err.Error(), "state") {
		t.Errorf("expected a state error, got %v", err)
	}
}

func TestResolveCardFetchesTheCardWithoutConnecting(t *testing.T) {
	server, authHeaders := authRecordingServer(t)

	card, err := a2aclient.ResolveCard(t.Context(), a2aclient.ClientOptions{AgentURL: server.URL})
	if err != nil {
		t.Fatalf("ResolveCard failed: %v", err)
	}

	if card.Name != "Auth Recording Agent" {
		t.Errorf("unexpected card name %q", card.Name)
	}
	if diff := cmp.Diff([]string{""}, authHeaders()); diff != "" {
		t.Errorf("expected one unauthenticated request (-want +got):\n%s", diff)
	}
}

func TestLoginUsesTheConfiguredRedirectAddress(t *testing.T) {
	idp := newFakeIdentityProvider(t)
	addr := freeLoopbackAddr(t)

	_, err := a2aclient.Login(t.Context(), a2aclient.LoginOptions{
		Flow:       idp.flow(),
		ClientID:   "my-client",
		ListenAddr: addr,
		OpenURL:    idp.approve,
	})
	if err != nil {
		t.Fatalf("Login failed: %v", err)
	}

	if want := "http://" + addr + "/callback"; idp.redirectURI != want {
		t.Errorf("expected redirect_uri %q, got %q", want, idp.redirectURI)
	}
}

func TestLoginLogsWhatItObtainedButNotTheTokens(t *testing.T) {
	logs := captureLogs(t)
	idp := newFakeIdentityProvider(t)

	_, err := a2aclient.Login(t.Context(), a2aclient.LoginOptions{
		Flow:     idp.flow(),
		ClientID: "my-client",
		OpenURL:  idp.approve,
	})
	if err != nil {
		t.Fatalf("Login failed: %v", err)
	}

	got := logs.String()
	for _, want := range []string{"oauth login complete", "token_type=Bearer", "has_refresh_token=true", "expires_in="} {
		if !strings.Contains(got, want) {
			t.Errorf("expected the logs to contain %q, got:\n%s", want, got)
		}
	}
	for _, secret := range []string{"access-1", "refresh-1"} {
		if strings.Contains(got, secret) {
			t.Errorf("the logs must not contain the token %q:\n%s", secret, got)
		}
	}
}

func TestLoginLogsTheClaimsOfAJWTAccessToken(t *testing.T) {
	logs := captureLogs(t)
	jwt := unsignedJWT(t, map[string]any{
		"iss": "https://idp.example.com/oidc", "aud": "agent", "scope": []string{"openid", "a2a:invoke"}, "exp": 4102444800,
	})
	idp := newFakeIdentityProvider(t, withAccessToken(jwt))

	_, err := a2aclient.Login(t.Context(), a2aclient.LoginOptions{
		Flow:     idp.flow(),
		ClientID: "my-client",
		OpenURL:  idp.approve,
	})
	if err != nil {
		t.Fatalf("Login failed: %v", err)
	}

	got := logs.String()
	for _, want := range []string{"jwt_iss=https://idp.example.com/oidc", "jwt_aud=agent", `jwt_scope="[openid a2a:invoke]"`} {
		if !strings.Contains(got, want) {
			t.Errorf("expected the logs to contain %q, got:\n%s", want, got)
		}
	}
	if strings.Contains(got, jwt) {
		t.Errorf("the logs must not contain the token:\n%s", got)
	}
}

func TestResolveOAuthFlowDiscoversTheIssuerWithoutReadingTheCard(t *testing.T) {
	issuer := newFakeIssuer(t, "/oidc")

	got, err := a2aclient.ResolveOAuthFlow(t.Context(), a2aclient.ClientOptions{AgentURL: "http://unreachable.invalid"}, issuer.url)
	if err != nil {
		t.Fatalf("ResolveOAuthFlow failed: %v", err)
	}

	want := a2aclient.OAuthFlow{
		AuthURL:      issuer.url + "/authorize",
		TokenURL:     issuer.url + "/token",
		Scopes:       []string{"openid", "offline_access"},
		PKCERequired: true,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("flow mismatch (-want +got):\n%s", diff)
	}
}

func TestResolveOAuthFlowToleratesATrailingSlashOnTheIssuer(t *testing.T) {
	issuer := newFakeIssuer(t, "/oidc")

	if _, err := a2aclient.ResolveOAuthFlow(t.Context(), a2aclient.ClientOptions{}, issuer.url+"/"); err != nil {
		t.Errorf("ResolveOAuthFlow failed: %v", err)
	}
}

func TestResolveOAuthFlowReportsAnIssuerWithoutDiscovery(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(server.Close)

	if _, err := a2aclient.ResolveOAuthFlow(t.Context(), a2aclient.ClientOptions{}, server.URL); err == nil {
		t.Error("expected an error for an issuer with no discovery document")
	}
}

func TestResolveOAuthFlowUsesTheCardWhenThereIsNoIssuer(t *testing.T) {
	server, _ := authRecordingServerWithCard(t, cardWithOAuthFlow(a2a.AuthorizationCodeOAuthFlow{
		AuthorizationURL: "https://idp.example.com/authorize",
		TokenURL:         "https://idp.example.com/token",
		Scopes:           map[string]string{"openid": ""},
	}))

	got, err := a2aclient.ResolveOAuthFlow(t.Context(), a2aclient.ClientOptions{AgentURL: server.URL}, "")
	if err != nil {
		t.Fatalf("ResolveOAuthFlow failed: %v", err)
	}

	if got.AuthURL != "https://idp.example.com/authorize" {
		t.Errorf("expected the card's authorization URL, got %q", got.AuthURL)
	}
}

func TestResolveOAuthFlowFollowsTheCardsMetadataURL(t *testing.T) {
	issuer := newFakeIssuer(t, "")
	scheme := a2a.OAuth2SecurityScheme{
		Oauth2MetadataURL: issuer.url + "/.well-known/openid-configuration",
		Flows:             a2a.AuthorizationCodeOAuthFlow{Scopes: map[string]string{"openid": ""}},
	}
	server, _ := authRecordingServerWithCard(t, &a2a.AgentCard{
		SecuritySchemes: a2a.NamedSecuritySchemes{"oauth": scheme},
	})

	got, err := a2aclient.ResolveOAuthFlow(t.Context(), a2aclient.ClientOptions{AgentURL: server.URL}, "")
	if err != nil {
		t.Fatalf("ResolveOAuthFlow failed: %v", err)
	}

	if got.TokenURL != issuer.url+"/token" {
		t.Errorf("expected the discovered token URL, got %q", got.TokenURL)
	}
}

func TestLoginTokenSourceRefreshesAfterTheLoginContextEnds(t *testing.T) {
	idp := newFakeIdentityProvider(t, withFirstTokenLifetime(1))
	ctx, cancel := context.WithCancel(t.Context())

	source, err := a2aclient.Login(ctx, a2aclient.LoginOptions{
		Flow:     idp.flow(),
		ClientID: "my-client",
		OpenURL:  idp.approve,
	})
	if err != nil {
		t.Fatalf("Login failed: %v", err)
	}
	cancel()

	tok, err := source.Token()
	if err != nil {
		t.Fatalf("refreshing the token failed: %v", err)
	}
	if tok.AccessToken != "access-2" {
		t.Errorf("expected the refreshed token access-2, got %q", tok.AccessToken)
	}
}

func TestLoginTrustsASelfSignedServerWhenInsecure(t *testing.T) {
	idp := newFakeIdentityProvider(t, overTLS())

	_, err := a2aclient.Login(t.Context(), a2aclient.LoginOptions{
		Flow:     idp.flow(),
		ClientID: "my-client",
		Insecure: true,
		OpenURL:  idp.approve,
	})

	if err != nil {
		t.Errorf("Login failed: %v", err)
	}
}

func TestResolveOAuthFlowRejectsACardFlowWithoutEndpoints(t *testing.T) {
	server, _ := authRecordingServerWithCard(t, cardWithOAuthFlow(a2a.AuthorizationCodeOAuthFlow{
		AuthorizationURL: "https://idp.example.com/oidc/token",
		Scopes:           map[string]string{"openid": ""},
	}))

	_, err := a2aclient.ResolveOAuthFlow(t.Context(), a2aclient.ClientOptions{AgentURL: server.URL}, "")

	if err == nil || !strings.Contains(err.Error(), "--oauth-issuer") {
		t.Errorf("expected an error pointing to --oauth-issuer, got %v", err)
	}
}

// fakeIdentityProvider is an authorization server that redirects straight back
// with a code, and checks the code exchange.
type fakeIdentityProvider struct {
	t             *testing.T
	server        *httptest.Server
	challenge     string
	redirectURI   string
	firstLifetime int
	accessToken   string
	tls           bool
	tokenRequest  url.Values
}

type idpOption func(*fakeIdentityProvider)

// withAccessToken makes the first access token the given string.
func withAccessToken(token string) idpOption {
	return func(p *fakeIdentityProvider) { p.accessToken = token }
}

// withFirstTokenLifetime makes the first access token expire after seconds.
func withFirstTokenLifetime(seconds int) idpOption {
	return func(p *fakeIdentityProvider) { p.firstLifetime = seconds }
}

// overTLS serves the provider with a self-signed certificate.
func overTLS() idpOption {
	return func(p *fakeIdentityProvider) { p.tls = true }
}

func newFakeIdentityProvider(t *testing.T, options ...idpOption) *fakeIdentityProvider {
	t.Helper()
	idp := &fakeIdentityProvider{t: t, firstLifetime: 3600, accessToken: "access-1"}
	for _, option := range options {
		option(idp)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		idp.challenge = q.Get("code_challenge")
		idp.redirectURI = q.Get("redirect_uri")
		redirect, _ := url.Parse(q.Get("redirect_uri"))
		rq := redirect.Query()
		rq.Set("code", "code-1")
		rq.Set("state", q.Get("state"))
		redirect.RawQuery = rq.Encode()
		http.Redirect(w, r, redirect.String(), http.StatusFound)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		idp.tokenRequest = r.PostForm
		access, lifetime := idp.accessToken, idp.firstLifetime
		if r.PostForm.Get("grant_type") == "refresh_token" {
			access, lifetime = "access-2", 3600
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  access,
			"refresh_token": "refresh-1",
			"token_type":    "Bearer",
			"expires_in":    lifetime,
		})
	})
	if idp.tls {
		idp.server = httptest.NewTLSServer(mux)
	} else {
		idp.server = httptest.NewServer(mux)
	}
	t.Cleanup(idp.server.Close)
	return idp
}

func (p *fakeIdentityProvider) flow() a2aclient.OAuthFlow {
	return a2aclient.OAuthFlow{
		AuthURL:      p.server.URL + "/authorize",
		TokenURL:     p.server.URL + "/token",
		Scopes:       []string{"openid"},
		PKCERequired: true,
	}
}

// approve plays the user's browser: it opens the authorization URL and follows
// the redirect back to the client's loopback listener.
func (p *fakeIdentityProvider) approve(authURL string) error {
	go func() {
		resp, err := p.browser().Get(authURL)
		if err != nil {
			p.t.Errorf("approving the login failed: %v", err)
			return
		}
		_ = resp.Body.Close()
	}()
	return nil
}

// browser is an HTTP client which, like a user clicking through, accepts the test certificate.
func (p *fakeIdentityProvider) browser() *http.Client {
	return p.server.Client()
}

// deny plays a user who refuses the login.
func (p *fakeIdentityProvider) deny(authURL string) error {
	return p.redirectBack(authURL, "error", "access_denied", "")
}

// forgeState plays an attacker who redirects back with a state the client never issued.
func (p *fakeIdentityProvider) forgeState(authURL string) error {
	return p.redirectBack(authURL, "code", "code-1", "forged")
}

func (p *fakeIdentityProvider) redirectBack(authURL, key, value, state string) error {
	u, err := url.Parse(authURL)
	if err != nil {
		return err
	}
	if state == "" {
		state = u.Query().Get("state")
	}
	redirect, err := url.Parse(u.Query().Get("redirect_uri"))
	if err != nil {
		return err
	}
	rq := url.Values{key: {value}, "state": {state}}
	redirect.RawQuery = rq.Encode()
	go func() {
		resp, err := http.Get(redirect.String())
		if err == nil {
			_ = resp.Body.Close()
		}
	}()
	return nil
}

// freeLoopbackAddr returns a loopback address with a port nothing is using.
func freeLoopbackAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("finding a free port: %v", err)
	}
	addr := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatalf("releasing the port: %v", err)
	}
	return addr
}

// fakeIssuer serves an OpenID discovery document under its path prefix.
type fakeIssuer struct {
	url string
}

func newFakeIssuer(t *testing.T, prefix string) fakeIssuer {
	t.Helper()
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	base := server.URL + prefix
	mux.HandleFunc(prefix+"/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                           base,
			"authorization_endpoint":           base + "/authorize",
			"token_endpoint":                   base + "/token",
			"code_challenge_methods_supported": []string{"S256"},
		})
	})
	return fakeIssuer{url: base}
}

// unsignedJWT returns a token with the given claims and a signature nothing can verify.
func unsignedJWT(t *testing.T, claims map[string]any) string {
	t.Helper()
	payload, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("encoding claims: %v", err)
	}
	enc := base64.RawURLEncoding.EncodeToString
	return enc([]byte(`{"alg":"none"}`)) + "." + enc(payload) + ".c2lnbmF0dXJl"
}

func challengeFor(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func cardWithOAuthFlow(flow a2a.OAuthFlows) *a2a.AgentCard {
	return &a2a.AgentCard{
		SecuritySchemes: a2a.NamedSecuritySchemes{
			"oauth": a2a.OAuth2SecurityScheme{Flows: flow},
		},
	}
}
