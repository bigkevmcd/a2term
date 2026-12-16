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

package a2a

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2aclient/agentcard"
	"golang.org/x/oauth2"
)

// OAuthFlow describes the OAuth 2.0 authorization code flow an agent card advertises.
type OAuthFlow struct {
	AuthURL      string
	TokenURL     string
	Scopes       []string
	PKCERequired bool
	// MetadataURL is the card's RFC 8414 metadata URL, from which missing endpoints can be discovered.
	MetadataURL string
}

// SelectOAuthFlow returns the authorization code flow declared by the card, if it
// declares one. Its scopes are those of the flow plus those the card's requirements ask of the
// scheme, sorted so the result is stable.
func SelectOAuthFlow(card *a2a.AgentCard) (OAuthFlow, bool) {
	if card == nil {
		return OAuthFlow{}, false
	}
	names := make([]string, 0, len(card.SecuritySchemes))
	for name := range card.SecuritySchemes {
		names = append(names, string(name))
	}
	slices.Sort(names)

	for _, name := range names {
		scheme, ok := card.SecuritySchemes[a2a.SecuritySchemeName(name)].(a2a.OAuth2SecurityScheme)
		if !ok {
			continue
		}
		var flow a2a.AuthorizationCodeOAuthFlow
		switch f := scheme.Flows.(type) {
		case a2a.AuthorizationCodeOAuthFlow:
			flow = f
		case *a2a.AuthorizationCodeOAuthFlow:
			flow = *f
		default:
			continue
		}
		scopes := make([]string, 0, len(flow.Scopes))
		for scope := range flow.Scopes {
			scopes = append(scopes, scope)
		}
		// The card's requirements say what the agent needs, which the flow may not list.
		for _, requirement := range card.SecurityRequirements {
			scopes = append(scopes, requirement[a2a.SecuritySchemeName(name)]...)
		}
		slices.Sort(scopes)
		scopes = slices.Compact(scopes)
		return OAuthFlow{
			AuthURL:      flow.AuthorizationURL,
			TokenURL:     flow.TokenURL,
			Scopes:       scopes,
			PKCERequired: flow.PKCERequired,
			MetadataURL:  scheme.Oauth2MetadataURL,
		}, true
	}
	return OAuthFlow{}, false
}

// defaultDiscoveredScopes are requested when the flow comes from a discovery document, which
// lists what the server supports rather than what the agent needs.
var defaultDiscoveredScopes = []string{"openid", "offline_access"}

// ResolveOAuthFlow finds the authorization code flow to log in with. A non-empty issuer is
// discovered through its OpenID configuration and the card is not read. Otherwise the flow
// comes from the card, whose metadata URL fills in endpoints it leaves out.
func ResolveOAuthFlow(ctx context.Context, opts ClientOptions, issuer string) (OAuthFlow, error) {
	httpClient := newHTTPClient(opts.Insecure)
	if issuer != "" {
		return discoverOAuthFlow(ctx, httpClient, strings.TrimRight(issuer, "/")+"/.well-known/openid-configuration")
	}

	card, err := ResolveCard(ctx, opts)
	if err != nil {
		return OAuthFlow{}, fmt.Errorf("reading the agent card: %w", err)
	}
	flow, ok := SelectOAuthFlow(card)
	if !ok {
		return OAuthFlow{}, errors.New("the agent card does not offer an OAuth authorization code flow")
	}
	if (flow.AuthURL == "" || flow.TokenURL == "") && flow.MetadataURL != "" {
		discovered, err := discoverOAuthFlow(ctx, httpClient, flow.MetadataURL)
		if err != nil {
			return OAuthFlow{}, err
		}
		flow.AuthURL, flow.TokenURL = discovered.AuthURL, discovered.TokenURL
		flow.PKCERequired = flow.PKCERequired || discovered.PKCERequired
	}
	if flow.AuthURL == "" || flow.TokenURL == "" {
		return OAuthFlow{}, fmt.Errorf("the agent card's OAuth flow is missing its authorization or token URL "+
			"(authorization %q, token %q): use --oauth-issuer to discover them", flow.AuthURL, flow.TokenURL)
	}
	return flow, nil
}

// discoverOAuthFlow reads an OpenID or RFC 8414 metadata document.
func discoverOAuthFlow(ctx context.Context, client *http.Client, metadataURL string) (OAuthFlow, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, metadataURL, nil)
	if err != nil {
		return OAuthFlow{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return OAuthFlow{}, fmt.Errorf("discovering OAuth endpoints at %s: %w", metadataURL, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return OAuthFlow{}, fmt.Errorf("discovering OAuth endpoints at %s: %s", metadataURL, resp.Status)
	}

	var doc struct {
		AuthorizationEndpoint         string   `json:"authorization_endpoint"`
		TokenEndpoint                 string   `json:"token_endpoint"`
		CodeChallengeMethodsSupported []string `json:"code_challenge_methods_supported"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&doc); err != nil {
		return OAuthFlow{}, fmt.Errorf("reading the metadata at %s: %w", metadataURL, err)
	}
	if doc.AuthorizationEndpoint == "" || doc.TokenEndpoint == "" {
		return OAuthFlow{}, fmt.Errorf("the metadata at %s has no authorization or token endpoint", metadataURL)
	}
	return OAuthFlow{
		AuthURL:      doc.AuthorizationEndpoint,
		TokenURL:     doc.TokenEndpoint,
		Scopes:       slices.Clone(defaultDiscoveredScopes),
		PKCERequired: slices.Contains(doc.CodeChallengeMethodsSupported, "S256"),
	}, nil
}

// logLogin records what the login obtained, so a rejected token can be told from one never sent. It
// never logs a token. For a JWT access token it logs the claims an agent checks.
func logLogin(tok *oauth2.Token) {
	attrs := []any{
		"token_type", tok.Type(),
		"has_refresh_token", tok.RefreshToken != "",
		"expires_in", time.Until(tok.Expiry).Round(time.Second).String(),
	}
	if scope, ok := tok.Extra("scope").(string); ok {
		attrs = append(attrs, "scope", scope)
	}
	if claims, ok := jwtClaims(tok.AccessToken); ok {
		for _, name := range []string{"iss", "aud", "scope", "scp", "exp"} {
			if value, present := claims[name]; present {
				attrs = append(attrs, "jwt_"+name, value)
			}
		}
	}
	slog.Info("oauth login complete", attrs...)
}

// jwtClaims reads the claims of a JWT without verifying it, for logging only.
func jwtClaims(raw string) (map[string]any, bool) {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return nil, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, false
	}
	var claims map[string]any
	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil, false
	}
	return claims, true
}

// ResolveCard fetches the agent card for opts without connecting or authenticating, so that its
// security schemes can be read before a token exists.
func ResolveCard(ctx context.Context, opts ClientOptions) (*a2a.AgentCard, error) {
	resolver := agentcard.NewResolver(newHTTPClient(opts.Insecure))
	if opts.CardURL != "" {
		return resolver.Resolve(ctx, opts.CardURL)
	}
	base := strings.TrimRight(opts.AgentURL, "/")
	if base == "" {
		return nil, errors.New("either AgentURL or CardURL must be provided")
	}
	card, err := resolver.Resolve(ctx, base, agentcard.WithPath(".well-known/agent-card.json"))
	if err != nil {
		// Preserve support for URLs that already point directly to a card.
		return resolver.Resolve(ctx, base)
	}
	return card, nil
}

// LoginOptions configures an interactive authorization code login.
type LoginOptions struct {
	Flow         OAuthFlow
	ClientID     string
	ClientSecret string
	// ListenAddr is where the local redirect server listens, for authorization servers which only
	// accept registered redirect URIs. It defaults to a random port on 127.0.0.1.
	ListenAddr string
	// OpenURL shows the authorization URL to the user, typically by opening a browser.
	OpenURL func(authURL string) error
	// HTTPClient is used for the token exchange and refreshes. It defaults to a client which
	// verifies certificates unless Insecure is set.
	HTTPClient *http.Client
	// Insecure skips TLS certificate verification, for authorization servers with self-signed certificates.
	Insecure bool
}

// Login runs the authorization code flow with PKCE. It listens on a loopback port for the
// redirect, asks OpenURL to send the user to the authorization server, and exchanges the
// code for a token. The returned source refreshes the token when it expires.
func Login(ctx context.Context, opts LoginOptions) (oauth2.TokenSource, error) {
	if opts.OpenURL == nil {
		return nil, errors.New("login needs a way to show the authorization URL")
	}
	httpClient := opts.HTTPClient
	if httpClient == nil {
		// Not the logging client: token requests and responses carry credentials.
		httpClient = newPlainHTTPClient(opts.Insecure)
	}
	ctx = context.WithValue(ctx, oauth2.HTTPClient, httpClient)

	listenAddr := opts.ListenAddr
	if listenAddr == "" {
		listenAddr = "127.0.0.1:0"
	}
	listener, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return nil, fmt.Errorf("listening for the login redirect: %w", err)
	}
	defer func() { _ = listener.Close() }()

	cfg := &oauth2.Config{
		ClientID:     opts.ClientID,
		ClientSecret: opts.ClientSecret,
		Endpoint:     oauth2.Endpoint{AuthURL: opts.Flow.AuthURL, TokenURL: opts.Flow.TokenURL},
		RedirectURL:  fmt.Sprintf("http://%s/callback", listener.Addr()),
		Scopes:       opts.Flow.Scopes,
	}
	verifier := oauth2.GenerateVerifier()
	state := oauth2.GenerateVerifier()

	type result struct {
		code string
		err  error
	}
	results := make(chan result, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		var res result
		switch {
		case q.Get("state") != state:
			res.err = errors.New("login redirect had an unexpected state")
		case q.Get("error") != "":
			res.err = fmt.Errorf("authorization server refused the login: %s %s", q.Get("error"), q.Get("error_description"))
		case q.Get("code") == "":
			res.err = errors.New("login redirect had no code")
		default:
			res.code = q.Get("code")
		}
		if res.err != nil {
			http.Error(w, "Login failed. You can close this window.", http.StatusBadRequest)
		} else {
			_, _ = fmt.Fprintln(w, "Login complete. You can close this window.")
		}
		select {
		case results <- res:
		default:
		}
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = server.Serve(listener) }()
	defer func() { _ = server.Close() }()

	authURL := cfg.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier))
	if err := opts.OpenURL(authURL); err != nil {
		return nil, fmt.Errorf("showing the authorization URL: %w", err)
	}

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res := <-results:
		if res.err != nil {
			return nil, res.err
		}
		tok, err := cfg.Exchange(ctx, res.code, oauth2.VerifierOption(verifier))
		if err != nil {
			return nil, fmt.Errorf("exchanging the login code: %w", err)
		}
		logLogin(tok)
		// The source refreshes long after this login has ended, so it must outlive ctx.
		return cfg.TokenSource(context.WithoutCancel(ctx), tok), nil
	}
}
