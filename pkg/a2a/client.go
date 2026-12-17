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
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2aclient"
	"github.com/a2aproject/a2a-go/v2/a2aclient/agentcard"
	"golang.org/x/oauth2"

	"github.com/muncus/a2term/pkg/a2ui"
	"github.com/muncus/a2term/pkg/agent"
)

var _ agent.Client = (*Client)(nil)

const (
	// A2UIMIMEType is the standard A2UI MIME type (v0.9.1+).
	A2UIMIMEType = a2ui.A2UIMIMEType
	// A2UIMIMETypeLegacy is the legacy A2UI MIME type (v0.9).
	A2UIMIMETypeLegacy = a2ui.A2UIMIMETypeLegacy
	// ClientCapabilitiesKey is the A2A message metadata key for A2UI capabilities.
	ClientCapabilitiesKey = "a2uiClientCapabilities"
	// ClientDataModelKey is the A2A message metadata key for A2UI client data model.
	ClientDataModelKey = "a2uiClientDataModel"
	// A2UIBasicCatalogID is the canonical v0.9 basic component catalog URI.
	A2UIBasicCatalogID = a2ui.A2UIBasicCatalogID
)

// DefaultClientCapabilities returns the standardized A2UI v0.9.1 client capabilities map.
func DefaultClientCapabilities() map[string]any {
	return map[string]any{
		"v0.9.1": map[string]any{
			"supportedCatalogIds": []string{
				A2UIBasicCatalogID,
			},
			"acceptsInlineCatalogs": false,
		},
	}
}

func applyClientCapabilities(msg *a2a.Message) {
	if msg == nil {
		return
	}
	msg.SetMeta(ClientCapabilitiesKey, DefaultClientCapabilities())
}

// IsA2UIPart reports whether a part carries A2UI content based on MIME type or metadata.
func IsA2UIPart(part *a2a.Part) bool {
	return a2ui.IsA2UIPart(part)
}

// Client wraps an A2A client instance and manages conversation state.
type Client struct {
	mu        sync.RWMutex
	baseURL   string
	cardURL   string
	authToken string
	tokens    oauth2.TokenSource
	insecure  bool
	pollEvery time.Duration
	card      *a2a.AgentCard
	client    *a2aclient.Client
	contextID string
	taskID    a2a.TaskID
}

// ClientOptions holds options for constructing a Client.
type ClientOptions struct {
	AgentURL  string
	CardURL   string
	AuthToken string
	// TokenSource supplies bearer tokens, refreshing them as needed. A static AuthToken, when set,
	// takes precedence.
	TokenSource oauth2.TokenSource
	// Insecure disables TLS certificate verification (e.g. for self-signed servers).
	Insecure bool
	// PollInterval is how often Follow reads a task. It defaults to two seconds.
	PollInterval time.Duration
}

// FormatAuthHeader formats a token into a Bearer Authorization header value.
// If a token is provided, it formats it as "Bearer <token>".
// If the token is empty, it returns an empty string.
func FormatAuthHeader(token string) string {
	token = strings.TrimSpace(token)
	if token == "" {
		return ""
	}
	return "Bearer " + token
}

type authInterceptor struct {
	getAuthHeader func() (string, error)
}

func (a *authInterceptor) Before(ctx context.Context, req *a2aclient.Request) (context.Context, any, error) {
	if a.getAuthHeader != nil {
		header, err := a.getAuthHeader()
		if err != nil {
			return ctx, nil, err
		}
		if header != "" {
			if req.ServiceParams == nil {
				req.ServiceParams = make(a2aclient.ServiceParams)
			}
			req.ServiceParams["Authorization"] = []string{header}
		}
	}
	return ctx, nil, nil
}

func (a *authInterceptor) After(ctx context.Context, resp *a2aclient.Response) error {
	return nil
}

// authHeader returns the Authorization header value for the next request: the static token if one
// is set, otherwise a token from the token source, otherwise empty.
func (c *Client) authHeader() (string, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.authHeaderLocked()
}

func (c *Client) authHeaderLocked() (string, error) {
	if c.authToken != "" || c.tokens == nil {
		return FormatAuthHeader(c.authToken), nil
	}
	tok, err := c.tokens.Token()
	if err != nil {
		return "", fmt.Errorf("%w: obtaining token: %v", agent.ErrAuthFailed, err)
	}
	return FormatAuthHeader(tok.AccessToken), nil
}

// NewClient initializes a new A2A client given an Agent URL or Card URL.
func NewClient(ctx context.Context, opts ClientOptions) (*Client, error) {
	c := &Client{
		baseURL:   strings.TrimRight(opts.AgentURL, "/"),
		cardURL:   opts.CardURL,
		authToken: opts.AuthToken,
		tokens:    opts.TokenSource,
		insecure:  opts.Insecure,
		pollEvery: opts.PollInterval,
	}

	if c.baseURL == "" && c.cardURL == "" {
		return nil, errors.New("either AgentURL or CardURL must be provided")
	}

	if err := c.Connect(ctx); err != nil {
		return nil, err
	}

	return c, nil
}

// wrapAuthError inspects err and wraps it with agent.ErrAuthFailed if it represents an
// authentication or authorization failure (e.g. HTTP 401/403, ErrStatusNotOK, or protocol auth errors).
func wrapAuthError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, agent.ErrAuthFailed) {
		return err
	}
	if errors.Is(err, a2a.ErrUnauthenticated) || errors.Is(err, a2a.ErrUnauthorized) || errors.Is(err, a2aclient.ErrCredentialNotFound) {
		return fmt.Errorf("%w: %v", agent.ErrAuthFailed, err)
	}
	var notOK *agentcard.ErrStatusNotOK
	if errors.As(err, &notOK) {
		if notOK.StatusCode == http.StatusUnauthorized || notOK.StatusCode == http.StatusForbidden {
			return fmt.Errorf("%w: %v", agent.ErrAuthFailed, err)
		}
	}
	var errStr = err.Error()
	if strings.Contains(errStr, "401") || strings.Contains(errStr, "403") {
		return fmt.Errorf("%w: %v", agent.ErrAuthFailed, err)
	}
	return err
}

type loggingTransport struct {
	base http.RoundTripper
}

type loggingBody struct {
	io.ReadCloser
	ctx     context.Context
	message string
	method  string
	url     string
	stream  bool
	mu      sync.Mutex
	body    bytes.Buffer
	logged  bool
}

func (b *loggingBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.logged {
		b.body.Write(p[:n])
		if err != nil {
			b.log(err == io.EOF)
			b.logged = true
		} else if b.body.Len() >= 64*1024 || (b.stream && b.body.Len() > 0) {
			b.log(false)
		}
	}
	return n, err
}

func (b *loggingBody) Close() error {
	err := b.ReadCloser.Close()
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.logged {
		b.log(false)
		b.logged = true
	}
	return err
}

func (b *loggingBody) log(complete bool) {
	slog.DebugContext(b.ctx, b.message, "method", b.method, "url", b.url, "body", b.body.String(), "complete", complete)
	b.body.Reset()
}

func logHeaders(headers http.Header) http.Header {
	safe := headers.Clone()
	for name := range safe {
		key := strings.NewReplacer("-", "", "_", "").Replace(strings.ToLower(name))
		if strings.Contains(key, "authorization") || strings.Contains(key, "cookie") ||
			strings.Contains(key, "token") || strings.Contains(key, "apikey") || strings.Contains(key, "secret") {
			safe[name] = []string{"[REDACTED]"}
		}
	}
	return safe
}

func (t loggingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx := req.Context()
	if !slog.Default().Enabled(ctx, slog.LevelDebug) {
		return t.base.RoundTrip(req)
	}

	u := *req.URL
	u.User = nil
	u.RawQuery = ""
	u.ForceQuery = false
	u.Fragment = ""
	u.RawFragment = ""
	target := u.String()
	start := time.Now()
	slog.DebugContext(ctx, "http request", "method", req.Method, "url", target, "headers", logHeaders(req.Header))
	if req.Method == http.MethodPost && req.Body != nil && req.Body != http.NoBody {
		req = req.Clone(ctx)
		req.Body = &loggingBody{ReadCloser: req.Body, ctx: ctx, message: "http request body", method: req.Method, url: target}
	}
	resp, err := t.base.RoundTrip(req)
	if err != nil {
		slog.DebugContext(ctx, "http request failed", "method", req.Method, "url", target, "duration", time.Since(start))
		return resp, err
	}
	slog.DebugContext(ctx, "http response", "method", req.Method, "url", target, "status", resp.StatusCode, "duration", time.Since(start), "headers", logHeaders(resp.Header))
	if resp.Body != nil && resp.Body != http.NoBody {
		resp.Body = &loggingBody{
			ReadCloser: resp.Body, ctx: ctx, message: "http response body", method: req.Method, url: target,
			stream: strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream"),
		}
	}
	return resp, nil
}

// newHTTPClient returns an HTTP client, skipping TLS verification if insecure.
func newHTTPClient(insecure bool) *http.Client {
	return withLoggingTransport(newPlainHTTPClient(insecure))
}

// newPlainHTTPClient is newHTTPClient without request and response logging, for exchanges whose bodies
// hold credentials.
func newPlainHTTPClient(insecure bool) *http.Client {
	// Match the A2A SDK's default request timeout.
	client := &http.Client{Timeout: 3 * time.Minute}
	if insecure {
		client.Timeout = 0
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // explicitly requested by the user
		client.Transport = tr
	}
	return client
}

func withLoggingTransport(client *http.Client) *http.Client {
	copy := *client
	transport := copy.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	copy.Transport = loggingTransport{base: transport}
	return &copy
}

// Connect establishes or re-establishes connection to the A2A agent.
func (c *Client) Connect(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	var card *a2a.AgentCard
	var err error

	targetURL := c.cardURL
	if targetURL == "" {
		targetURL = c.baseURL
	}

	authHeader, err := c.authHeaderLocked()
	if err != nil {
		return err
	}

	// Try resolving agent card first
	httpClient := newHTTPClient(c.insecure)
	resolver := agentcard.NewResolver(httpClient)
	if !c.insecure {
		resolverCopy := *agentcard.DefaultResolver
		cardClient := resolverCopy.Client
		if cardClient == nil {
			cardClient = &http.Client{Timeout: 30 * time.Second}
		}
		resolverCopy.Client = withLoggingTransport(cardClient)
		resolver = &resolverCopy
	}
	var cardOpts []agentcard.ResolveOption
	if authHeader != "" {
		cardOpts = append(cardOpts, agentcard.WithRequestHeader("Authorization", authHeader))
	}

	if c.cardURL != "" {
		// If explicit card URL provided
		u, parseErr := url.Parse(c.cardURL)
		if parseErr == nil {
			path := u.Path
			u.Path = ""
			base := u.String()
			opts := append([]agentcard.ResolveOption{agentcard.WithPath(path)}, cardOpts...)
			card, err = resolver.Resolve(ctx, base, opts...)
		} else {
			card, err = resolver.Resolve(ctx, c.cardURL, cardOpts...)
		}
	} else if c.baseURL != "" {
		opts := append([]agentcard.ResolveOption{agentcard.WithPath(".well-known/agent-card.json")}, cardOpts...)
		card, err = resolver.Resolve(ctx, c.baseURL, opts...)
		if err != nil {
			// Preserve support for URLs that already point directly to a card.
			card, err = resolver.Resolve(ctx, c.baseURL, cardOpts...)
		}
	}

	factoryOpts := []a2aclient.FactoryOption{
		a2aclient.WithCallInterceptors(&authInterceptor{
			getAuthHeader: c.authHeader,
		}),
		a2aclient.WithJSONRPCTransport(httpClient),
		a2aclient.WithRESTTransport(httpClient),
	}

	var createErr error
	if err == nil && card != nil {
		c.card = card
		var cli *a2aclient.Client
		cli, createErr = a2aclient.NewFromCard(ctx, card, factoryOpts...)
		if createErr == nil {
			c.client = cli
			return nil
		}
	}

	// Fallback to direct endpoints if agent card was not resolvable or card transport failed
	if c.baseURL != "" {
		endpoints := []*a2a.AgentInterface{
			a2a.NewAgentInterface(c.baseURL, a2a.TransportProtocolJSONRPC),
			a2a.NewAgentInterface(c.baseURL, a2a.TransportProtocolHTTPJSON),
		}
		cli, epErr := a2aclient.NewFromEndpoints(ctx, endpoints, factoryOpts...)
		if epErr == nil {
			c.client = cli
			return nil
		}
		if createErr != nil {
			return wrapAuthError(fmt.Errorf("agent card resolved (%s) but transport negotiation failed: %v; direct endpoint failed: %w", card.Name, createErr, epErr))
		}
		if err != nil {
			return wrapAuthError(fmt.Errorf("agent card resolution failed (%w); direct endpoint failed: %v", err, epErr))
		}
		return wrapAuthError(fmt.Errorf("failed to connect to agent endpoint: %w", epErr))
	}

	if createErr != nil {
		return wrapAuthError(fmt.Errorf("agent card resolved (%s) but transport negotiation failed: %w", card.Name, createErr))
	}
	if err != nil {
		return wrapAuthError(fmt.Errorf("failed to resolve agent card at %s: %w", targetURL, err))
	}
	return errors.New("unable to establish agent connection")
}

// AgentCard returns the discovered AgentCard if available.
func (c *Client) AgentCard() *a2a.AgentCard {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.card
}

// AgentName returns the agent name or a fallback display string.
func (c *Client) AgentName() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.card != nil && c.card.Name != "" {
		return c.card.Name
	}
	if c.baseURL != "" {
		return c.baseURL
	}
	return "A2A Agent"
}

// AuthToken returns the configured authentication token.
func (c *Client) AuthToken() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.authToken
}

// SetAuthToken updates the authentication token used by the client for future requests.
func (c *Client) SetAuthToken(token string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.authToken = token
}

// CurrentSession returns the current ContextID and TaskID encapsulated in agent.SessionInfo.
func (c *Client) CurrentSession() agent.SessionInfo {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return agent.SessionInfo{
		ContextID: c.contextID,
		TaskID:    string(c.taskID),
	}
}

// ResetSession resets the active TaskID and ContextID to start a fresh conversation.
func (c *Client) ResetSession() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.taskID = ""
	c.contextID = ""
}

// userInputPart encodes the user's text for the agent. Agents whose card
// declares input modes without text are sent the text as a JSON data part, so
// the text must be valid JSON; all other agents get a plain text part.
func userInputPart(card *a2a.AgentCard, text string) (*a2a.Part, error) {
	if acceptsText(card) || !acceptsInputMode(card, "application/json") {
		return a2a.NewTextPart(text), nil
	}
	var value any
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		return nil, fmt.Errorf("agent only accepts application/json, input is not valid JSON: %w", err)
	}
	part := a2a.NewDataPart(value)
	part.MediaType = "application/json"
	return part, nil
}

// acceptsText reports whether the agent may be sent plain text parts.
func acceptsText(card *a2a.AgentCard) bool {
	return card == nil || acceptsInputMode(card, "text/plain")
}

// sendConfig declares the output modes this client can render.
func sendConfig() *a2a.SendMessageConfig {
	return &a2a.SendMessageConfig{
		AcceptedOutputModes: []string{"text/plain", "application/json", A2UIMIMEType, A2UIMIMETypeLegacy},
	}
}

// acceptsInputMode reports whether the card's default input modes allow mode.
// A card that declares no modes is taken to accept anything.
func acceptsInputMode(card *a2a.AgentCard, mode string) bool {
	if len(card.DefaultInputModes) == 0 {
		return true
	}
	family, _, _ := strings.Cut(mode, "/")
	for _, m := range card.DefaultInputModes {
		if m == mode || m == "*/*" || m == family+"/*" {
			return true
		}
	}
	return false
}

// SendMessage sends a user message and returns the response parts.
func (c *Client) SendMessage(ctx context.Context, text string) ([]*a2a.Part, error) {
	c.mu.Lock()
	if c.client == nil {
		c.mu.Unlock()
		return nil, errors.New("client not connected")
	}

	taskInfo := a2a.TaskInfo{
		TaskID:    c.taskID,
		ContextID: c.contextID,
	}

	part, err := userInputPart(c.card, text)
	if err != nil {
		c.mu.Unlock()
		return nil, err
	}
	userMsg := a2a.NewMessageForTask(a2a.MessageRoleUser, taskInfo, part)
	applyClientCapabilities(userMsg)
	req := &a2a.SendMessageRequest{
		Message: userMsg,
		Config:  sendConfig(),
	}
	client := c.client
	c.mu.Unlock()

	result, err := client.SendMessage(ctx, req)
	if err != nil {
		return nil, wrapAuthError(err)
	}
	logResponse("SendMessage", result)

	p, err := c.processResultParts(result)
	return p, err
}

// CancelTask asks the agent to stop working on a task.
func (c *Client) CancelTask(ctx context.Context, taskID string) error {
	c.mu.RLock()
	client := c.client
	c.mu.RUnlock()
	if client == nil {
		return errors.New("client not connected")
	}
	if _, err := client.CancelTask(ctx, &a2a.CancelTaskRequest{ID: a2a.TaskID(taskID)}); err != nil {
		return wrapAuthError(err)
	}
	return nil
}

// SendActionEvent sends an interaction event (such as a button click or form submission) back to the agent.
func (c *Client) SendActionEvent(ctx context.Context, actionName string, sourceID string, contextValues map[string]any) ([]*a2a.Part, error) {
	return c.SendA2UIAction(ctx, actionName, "", sourceID, contextValues, nil)
}

// SendA2UIAction sends a full A2UI interaction event with optional surfaceID and client data model.
func (c *Client) SendA2UIAction(ctx context.Context, actionName string, surfaceID string, sourceID string, contextValues map[string]any, clientDataModel map[string]any) ([]*a2a.Part, error) {
	c.mu.Lock()
	if c.client == nil {
		c.mu.Unlock()
		return nil, errors.New("client not connected")
	}

	taskInfo := a2a.TaskInfo{
		TaskID:    c.taskID,
		ContextID: c.contextID,
	}

	actionPayload := map[string]any{
		"name":              actionName,
		"sourceComponentId": sourceID,
		"timestamp":         time.Now().UTC().Format(time.RFC3339),
		"context":           contextValues,
	}
	if surfaceID != "" {
		actionPayload["surfaceId"] = surfaceID
	} else if sID, ok := contextValues["surfaceId"].(string); ok && sID != "" {
		actionPayload["surfaceId"] = sID
	}

	clientMsg := map[string]any{
		"version": "v0.9",
		"action":  actionPayload,
		// For backward compatibility with older handlers expecting flat action:
		"actionName": actionName,
		"sourceId":   sourceID,
		"context":    contextValues,
	}

	dataPart := a2a.NewDataPart(clientMsg)
	dataPart.MediaType = A2UIMIMEType
	dataPart.Metadata = map[string]any{
		"mimeType": A2UIMIMEType,
	}

	parts := []*a2a.Part{dataPart}
	if acceptsText(c.card) {
		jsonBytes, _ := json.Marshal(clientMsg)
		parts = append(parts, a2a.NewTextPart(string(jsonBytes)))
	}

	userMsg := a2a.NewMessageForTask(a2a.MessageRoleUser, taskInfo, parts...)
	applyClientCapabilities(userMsg)
	if clientDataModel != nil {
		userMsg.SetMeta(ClientDataModelKey, clientDataModel)
	}

	req := &a2a.SendMessageRequest{
		Message: userMsg,
		Config:  sendConfig(),
	}
	client := c.client
	c.mu.Unlock()

	result, err := client.SendMessage(ctx, req)
	if err != nil {
		return nil, wrapAuthError(err)
	}
	logResponse("SendMessage", result)

	return c.processResultParts(result)
}

// logResponse logs what the agent sent back in full, so that what a chat doesn't show (artifacts, data
// parts) can still be read in the Logs tab.
func logResponse(call string, response any) {
	body, err := json.Marshal(response)
	if err != nil {
		body = []byte(fmt.Sprintf("%v", response))
	}
	slog.Info("agent response", "call", call, "body", string(body))
}

// SupportsStreaming reports whether the agent card says that the agent streams.
func (c *Client) SupportsStreaming() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.card != nil && c.card.Capabilities.Streaming
}

// Follow reports what becomes of the task which is open after a reply, for an agent which doesn't stream,
// by reading the task until it ends. It calls onUpdate when the status of the task changes, and with
// isFinal for the status it ends in. It returns at once when no task is open.
func (c *Client) Follow(ctx context.Context, onUpdate func(parts []*a2a.Part, isFinal bool, err error)) error {
	c.mu.Lock()
	id, client := c.taskID, c.client
	every := c.pollEvery
	c.mu.Unlock()
	if id == "" || client == nil {
		return nil
	}
	if every <= 0 {
		every = 2 * time.Second
	}

	ticker := time.NewTicker(every)
	defer ticker.Stop()
	var last a2a.TaskState
	var lastText string
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
		task, err := client.GetTask(ctx, &a2a.GetTaskRequest{ID: id})
		if err != nil {
			err = wrapAuthError(err)
			onUpdate(nil, true, err)
			return err
		}
		var parts []*a2a.Part
		if task.Status.Message != nil {
			parts = task.Status.Message.Parts
		}
		text := ExtractPartsText(parts)
		final := task.Status.State.Terminal()
		if final {
			c.mu.Lock()
			if c.taskID == id {
				c.taskID = ""
			}
			c.mu.Unlock()
		}
		// What the first read shows is what the reply showed.
		if final || (last != "" && (task.Status.State != last || text != lastText)) {
			logResponse("GetTask", task)
			onUpdate(parts, final, nil)
		}
		if final {
			return nil
		}
		last, lastText = task.Status.State, text
	}
}

// StreamMessage sends a message and yields streaming parts/events as they arrive.
func (c *Client) StreamMessage(ctx context.Context, text string, onChunk func(parts []*a2a.Part, isFinal bool, err error)) error {
	c.mu.Lock()
	if c.client == nil {
		c.mu.Unlock()
		return errors.New("client not connected")
	}

	taskInfo := a2a.TaskInfo{
		TaskID:    c.taskID,
		ContextID: c.contextID,
	}

	part, err := userInputPart(c.card, text)
	if err != nil {
		c.mu.Unlock()
		return err
	}
	userMsg := a2a.NewMessageForTask(a2a.MessageRoleUser, taskInfo, part)
	applyClientCapabilities(userMsg)
	req := &a2a.SendMessageRequest{
		Message: userMsg,
		Config:  sendConfig(),
	}
	client := c.client
	c.mu.Unlock()

	artifacts := artifactText{}
	var last a2a.TaskState
	// Only a task waiting for the user can be continued. One whose stream ended while it was working
	// is no task to send a message to.
	defer func() {
		if last != "" && last != a2a.TaskStateInputRequired && last != a2a.TaskStateAuthRequired {
			c.mu.Lock()
			c.taskID = ""
			c.mu.Unlock()
		}
	}()
	for event, err := range client.SendStreamingMessage(ctx, req) {
		if err != nil {
			wrappedErr := wrapAuthError(err)
			onChunk(nil, true, wrappedErr)
			return wrappedErr
		}

		if event == nil {
			continue
		}
		logResponse("SendStreamingMessage", event)

		// Update session IDs
		info := event.TaskInfo()
		if info.TaskID != "" || info.ContextID != "" {
			c.mu.Lock()
			if info.TaskID != "" {
				c.taskID = info.TaskID
			}
			if info.ContextID != "" {
				c.contextID = info.ContextID
			}
			c.mu.Unlock()
		}

		switch ev := event.(type) {
		case *a2a.Message:
			if len(ev.Parts) > 0 {
				onChunk(ev.Parts, false, nil)
			}
		case *a2a.TaskStatusUpdateEvent:
			last = ev.Status.State
			isFinal := ev.Status.State.Terminal()
			if isFinal {
				c.mu.Lock()
				c.taskID = ""
				c.mu.Unlock()
			}
			if ev.Status.Message != nil && len(ev.Status.Message.Parts) > 0 {
				onChunk(ev.Status.Message.Parts, isFinal, nil)
			} else if isFinal {
				onChunk(nil, true, nil)
			}
			if isFinal {
				return nil
			}
		case *a2a.TaskArtifactUpdateEvent:
			if ev.Artifact != nil && len(ev.Artifact.Parts) > 0 {
				onChunk(artifacts.add(ev.Artifact, ev.Append), false, nil)
			}
		case *a2a.Task:
			last = ev.Status.State
			isTerminal := ev.Status.State.Terminal()
			if isTerminal {
				c.mu.Lock()
				c.taskID = ""
				c.mu.Unlock()
			}
			var parts []*a2a.Part
			if ev.Status.Message != nil && len(ev.Status.Message.Parts) > 0 {
				parts = ev.Status.Message.Parts
			} else if len(ev.Artifacts) > 0 {
				for _, art := range ev.Artifacts {
					parts = append(parts, art.Parts...)
				}
			} else if len(ev.History) > 0 {
				for i := len(ev.History) - 1; i >= 0; i-- {
					if ev.History[i].Role == a2a.MessageRoleAgent && len(ev.History[i].Parts) > 0 {
						parts = ev.History[i].Parts
						break
					}
				}
			}
			if len(parts) > 0 || isTerminal {
				onChunk(parts, isTerminal, nil)
			}
			if isTerminal {
				return nil
			}
		}
	}

	onChunk(nil, true, nil)
	return nil
}

// artifactText joins the text of an artifact which an agent sends in fragments. An update with Append
// continues the artifact of that ID, and any other starts it again.
type artifactText map[a2a.ArtifactID]string

// add records update and returns its parts with the text of the artifact so far, as one text part.
func (a artifactText) add(update *a2a.Artifact, appendToArtifact bool) []*a2a.Part {
	var text strings.Builder
	var mediaType string
	var others []*a2a.Part
	for _, part := range update.Parts {
		if part == nil {
			continue
		}
		if _, isText := part.Content.(a2a.Text); isText {
			text.WriteString(part.Text())
			if mediaType == "" {
				mediaType = part.MediaType
			}
		} else {
			others = append(others, part)
		}
	}
	if text.Len() == 0 {
		return update.Parts
	}
	if appendToArtifact {
		a[update.ID] += text.String()
	} else {
		a[update.ID] = text.String()
	}
	joined := a2a.NewTextPart(a[update.ID])
	joined.MediaType = mediaType
	return append(others, joined)
}

func (c *Client) processResult(result a2a.SendMessageResult) (string, error) {
	parts, err := c.processResultParts(result)
	if err != nil {
		return "", err
	}
	return ExtractPartsText(parts), nil
}

func (c *Client) processResultParts(result a2a.SendMessageResult) ([]*a2a.Part, error) {
	if result == nil {
		return nil, nil
	}

	info := result.TaskInfo()
	c.mu.Lock()
	if info.TaskID != "" {
		c.taskID = info.TaskID
	}
	if info.ContextID != "" {
		c.contextID = info.ContextID
	}
	c.mu.Unlock()

	switch r := result.(type) {
	case *a2a.Message:
		return r.Parts, nil
	case *a2a.Task:
		if r.Status.State.Terminal() {
			c.mu.Lock()
			c.taskID = ""
			c.mu.Unlock()
		}

		// 1. Check Status.Message
		if r.Status.Message != nil && len(r.Status.Message.Parts) > 0 {
			return r.Status.Message.Parts, nil
		}

		// 2. Check Artifacts (common pattern for ADK and generative agents)
		if len(r.Artifacts) > 0 {
			var parts []*a2a.Part
			for _, art := range r.Artifacts {
				parts = append(parts, art.Parts...)
			}
			if len(parts) > 0 {
				return parts, nil
			}
		}

		// 3. Check History
		if len(r.History) > 0 {
			// Find latest agent message in history
			for i := len(r.History) - 1; i >= 0; i-- {
				if r.History[i].Role == a2a.MessageRoleAgent && len(r.History[i].Parts) > 0 {
					return r.History[i].Parts, nil
				}
			}
		}
		return []*a2a.Part{a2a.NewTextPart(fmt.Sprintf("Task %s: %s", r.ID, r.Status.State))}, nil
	default:
		return []*a2a.Part{a2a.NewTextPart(fmt.Sprintf("%v", result))}, nil
	}
}

// ExtractArtifactText retrieves all text content from an Artifact.
func ExtractArtifactText(art *a2a.Artifact) string {
	if art == nil {
		return ""
	}
	return ExtractPartsText(art.Parts)
}

// ExtractText retrieves all text content from an A2A Message.
func ExtractText(msg *a2a.Message) string {
	if msg == nil {
		return ""
	}
	return ExtractPartsText(msg.Parts)
}

// ExtractPartsText iterates through a slice of A2A Parts and concatenates all text/raw/url/data representations.
func ExtractPartsText(parts []*a2a.Part) string {
	var sb strings.Builder
	for _, part := range parts {
		if part == nil {
			continue
		}
		if IsA2UIPart(part) {
			raw := extractPartRawOrData(part)
			trimmed := strings.TrimSpace(raw)
			if trimmed != "" {
				if strings.HasPrefix(trimmed, "<a2ui-json>") {
					sb.WriteString(trimmed)
				} else {
					sb.WriteString("\n<a2ui-json>\n" + trimmed + "\n</a2ui-json>\n")
				}
			}
			continue
		}
		if t := part.Text(); t != "" {
			sb.WriteString(t)
		} else if r := part.Raw(); len(r) > 0 {
			sb.WriteString(string(r))
		} else if u := part.URL(); u != "" {
			sb.WriteString(string(u))
		} else if d := part.Data(); d != nil {
			switch v := d.(type) {
			case string:
				sb.WriteString(v)
			case map[string]any:
				if raw, ok := v["raw"].(string); ok {
					sb.WriteString(raw)
				} else if text, ok := v["text"].(string); ok {
					sb.WriteString(text)
				} else if jsonStr, err := json.Marshal(v); err == nil {
					sb.WriteString(string(jsonStr))
				}
			default:
				if jsonStr, err := json.Marshal(v); err == nil {
					sb.WriteString(string(jsonStr))
				}
			}
		}
	}
	return sb.String()
}

func extractPartRawOrData(part *a2a.Part) string {
	if t := part.Text(); t != "" {
		return t
	}
	if r := part.Raw(); len(r) > 0 {
		return string(r)
	}
	if d := part.Data(); d != nil {
		switch v := d.(type) {
		case string:
			return v
		default:
			if b, err := json.Marshal(v); err == nil {
				return string(b)
			}
		}
	}
	return ""
}
