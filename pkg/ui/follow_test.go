package ui_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/a2aproject/a2a-go/v2/a2a"

	a2aclient "github.com/muncus/a2term/pkg/a2a"
	"github.com/muncus/a2term/pkg/agent"
	"github.com/muncus/a2term/pkg/ui"
)

// waitingClient is an agent which answers with a task which isn't finished, and says how it ends.
type waitingClient struct {
	a2uiTestClient
	streams bool
	// sent says how the agent was spoken to.
	sent []string
}

var (
	_ agent.Client   = (*waitingClient)(nil)
	_ agent.Streamer = (*waitingClient)(nil)
	_ agent.Follower = (*waitingClient)(nil)
)

func (c *waitingClient) SupportsStreaming() bool { return c.streams }

func (c *waitingClient) SendMessage(context.Context, string) ([]*a2a.Part, error) {
	c.sent = append(c.sent, "send")
	return []*a2a.Part{a2a.NewTextPart("Waiting for the user to approve")}, nil
}

func (c *waitingClient) StreamMessage(_ context.Context, _ string, onChunk func([]*a2a.Part, bool, error)) error {
	c.sent = append(c.sent, "stream")
	onChunk([]*a2a.Part{a2a.NewTextPart("Waiting for the user to approve")}, false, nil)
	onChunk([]*a2a.Part{a2a.NewTextPart("The request expired before the user decided")}, true, nil)
	return nil
}

func (c *waitingClient) CurrentSession() agent.SessionInfo {
	return agent.SessionInfo{TaskID: "task-1"}
}

func (c *waitingClient) Follow(_ context.Context, onUpdate func([]*a2a.Part, bool, error)) error {
	c.sent = append(c.sent, "follow")
	onUpdate([]*a2a.Part{a2a.NewTextPart("The request expired before the user decided")}, true, nil)
	return nil
}

// run does what Bubble Tea does with a command: it runs it, and gives what it returns to the model.
func run(m tea.Model, cmd tea.Cmd) tea.Model {
	for range 20 {
		if cmd == nil {
			return m
		}
		msg := cmd()
		if msg == nil {
			return m
		}
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, c := range batch {
				m = run(m, c)
			}
			return m
		}
		m, cmd = m.Update(msg)
	}
	return m
}

func chatOf(m tea.Model) string {
	var sb strings.Builder
	for _, item := range m.(ui.Model).Items() {
		sb.WriteString(item.Content + "\n")
	}
	return sb.String()
}

func TestAnAgentWhichStreamsIsSentTheMessageAsAStream(t *testing.T) {
	cli := &waitingClient{streams: true}
	m := ui.NewModel(ui.Config{Client: cli})

	got := run(m, m.SendForTest("ask"))

	if want := []string{"stream"}; strings.Join(cli.sent, ",") != strings.Join(want, ",") {
		t.Errorf("agent was spoken to with %v, want %v", cli.sent, want)
	}
	if text := chatOf(got); !strings.Contains(text, "expired before the user decided") {
		t.Errorf("chat doesn't say how the request ended:\n%s", text)
	}
	if got.(ui.Model).IsLoading() {
		t.Error("model is still loading after the stream ended")
	}
}

func TestStreamingCardSendsStreamingJSONRPCRequest(t *testing.T) {
	for _, terminalKind := range []string{"statusUpdate", "task"} {
		t.Run(terminalKind, func(t *testing.T) {
			methods := make(chan string, 1)
			var serverURL string
			mux := http.NewServeMux()
			mux.HandleFunc("/stream/.well-known/agent-card.json", func(w http.ResponseWriter, _ *http.Request) {
				card := a2a.AgentCard{
					Name:         "Streaming agent",
					Capabilities: a2a.AgentCapabilities{Streaming: true},
					SupportedInterfaces: []*a2a.AgentInterface{{
						URL: serverURL + "/stream/", ProtocolBinding: a2a.TransportProtocolJSONRPC, ProtocolVersion: a2a.Version,
					}},
				}
				if err := json.NewEncoder(w).Encode(card); err != nil {
					t.Error(err)
				}
			})
			mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					ID     any    `json:"id"`
					Method string `json:"method"`
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					return
				}
				methods <- req.Method
				w.Header().Set("Content-Type", "text/event-stream")
				results := []map[string]any{
					{"task": map[string]any{
						"id": "task-1", "contextId": "ctx-1",
						"status": map[string]any{"state": "TASK_STATE_WORKING"},
					}},
					{"artifactUpdate": map[string]any{
						"taskId": "task-1", "contextId": "ctx-1", "lastChunk": true,
						"artifact": map[string]any{
							"artifactId": "artifact-1", "parts": []map[string]any{{"data": map[string]any{"result": 1}}},
						},
					}},
					{"artifactUpdate": map[string]any{
						"taskId": "task-1", "contextId": "ctx-1", "lastChunk": true,
						"artifact": map[string]any{
							"artifactId": "artifact-2", "parts": []map[string]any{{"data": map[string]any{"result": 2}}},
						},
					}},
				}
				terminal := map[string]any{
					"contextId": "ctx-1", "status": map[string]any{"state": "TASK_STATE_COMPLETED"},
				}
				if terminalKind == "task" {
					terminal["id"] = "task-1"
				} else {
					terminal["taskId"] = "task-1"
				}
				results = append(results, map[string]any{terminalKind: terminal})
				for _, result := range results {
					data, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
					if err != nil {
						t.Error(err)
						return
					}
					fmt.Fprintf(w, "data: %s\n\n", data)
				}
			})
			server := httptest.NewServer(mux)
			defer server.Close()
			serverURL = server.URL

			client, err := a2aclient.NewClient(context.Background(), a2aclient.ClientOptions{AgentURL: server.URL + "/stream"})
			if err != nil {
				t.Fatal(err)
			}
			m := ui.NewModel(ui.Config{Client: client})
			got := run(m, m.SendForTest("ask"))

			select {
			case method := <-methods:
				if method != "SendStreamingMessage" {
					t.Errorf("JSON-RPC method = %q, want SendStreamingMessage", method)
				}
			default:
				t.Error("no JSON-RPC request received")
			}
			var results []string
			for _, item := range got.(ui.Model).Items() {
				if item.Kind == ui.KindAgentText {
					results = append(results, item.Content)
				}
			}
			if strings.Join(results, ",") != "1,2" {
				t.Errorf("streamed results = %v, want [1 2]", results)
			}
			if got.(ui.Model).IsLoading() {
				t.Error("model is still loading after task completion")
			}
			if session := client.CurrentSession(); session.TaskID != "" || session.ContextID != "ctx-1" {
				t.Errorf("session after task completion = %+v", session)
			}
		})
	}
}

func TestStreamingResultsAppearBeforeTheStreamEnds(t *testing.T) {
	release := make(chan struct{})
	var serverURL string
	mux := http.NewServeMux()
	mux.HandleFunc("/stream/.well-known/agent-card.json", func(w http.ResponseWriter, _ *http.Request) {
		card := a2a.AgentCard{
			Name: "Streaming agent", Capabilities: a2a.AgentCapabilities{Streaming: true},
			SupportedInterfaces: []*a2a.AgentInterface{{
				URL: serverURL + "/stream/", ProtocolBinding: a2a.TransportProtocolJSONRPC, ProtocolVersion: a2a.Version,
			}},
		}
		if err := json.NewEncoder(w).Encode(card); err != nil {
			t.Error(err)
		}
	})
	mux.HandleFunc("/stream/", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID any `json:"id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		writeEvent := func(result map[string]any) {
			data, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
			if err != nil {
				t.Error(err)
				return
			}
			fmt.Fprintf(w, "data: %s\n\n", data)
			w.(http.Flusher).Flush()
		}
		writeEvent(map[string]any{"task": map[string]any{
			"id": "task-1", "contextId": "ctx-1", "status": map[string]any{"state": "TASK_STATE_WORKING"},
		}})
		writeEvent(map[string]any{"artifactUpdate": map[string]any{
			"taskId": "task-1", "contextId": "ctx-1", "lastChunk": true,
			"artifact": map[string]any{"artifactId": "artifact-1", "parts": []map[string]any{{"data": map[string]any{"result": 1}}}},
		}})
		<-release
		writeEvent(map[string]any{"statusUpdate": map[string]any{
			"taskId": "task-1", "contextId": "ctx-1", "status": map[string]any{"state": "TASK_STATE_COMPLETED"},
		}})
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	released := false
	defer func() {
		if !released {
			close(release)
		}
	}()
	serverURL = server.URL

	client, err := a2aclient.NewClient(context.Background(), a2aclient.ClientOptions{AgentURL: server.URL + "/stream"})
	if err != nil {
		t.Fatal(err)
	}
	model := ui.NewModel(ui.Config{Client: client})
	cmd := model.SendForTest("ask")
	messages := make(chan tea.Msg, 1)
	go func() { messages <- cmd() }()
	select {
	case msg := <-messages:
		updated, next := model.Update(msg)
		if !strings.Contains(chatOf(updated), "\n1\n") {
			t.Errorf("first result not displayed before stream completion: %s", chatOf(updated))
		}
		close(release)
		released = true
		run(updated, next)
	case <-time.After(5 * time.Second):
		t.Fatal("first result was buffered until stream completion")
	}
}

func TestAnAgentWhichDoesntStreamIsFollowedAfterItsReply(t *testing.T) {
	cli := &waitingClient{streams: false}
	m := ui.NewModel(ui.Config{Client: cli})

	got := run(m, m.SendForTest("ask"))

	if want := []string{"send", "follow"}; strings.Join(cli.sent, ",") != strings.Join(want, ",") {
		t.Errorf("agent was spoken to with %v, want %v", cli.sent, want)
	}
	if text := chatOf(got); !strings.Contains(text, "expired before the user decided") {
		t.Errorf("chat doesn't say how the request ended:\n%s", text)
	}
}
