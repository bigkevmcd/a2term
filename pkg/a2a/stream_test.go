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
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/google/go-cmp/cmp"

	a2aclient "github.com/muncus/a2term/pkg/a2a"
)

func TestStreamMessageAccumulatesAppendedArtifactText(t *testing.T) {
	server, _ := streamingAgent(t,
		taskEvent("TASK_STATE_WORKING"),
		artifactTextEvent("Hel", false, false),
		artifactTextEvent("lo", true, false),
		artifactTextEvent("", true, true),
		statusEvent("TASK_STATE_COMPLETED"),
	)
	client := connectedClient(t, server.URL)

	got := streamedChunks(t, client)

	want := []chunk{{Text: "Hel"}, {Text: "Hello"}, {Final: true}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("chunks mismatch (-want +got):\n%s", diff)
	}
}

func TestStreamMessageStartsAgainWhenAnArtifactIsNotAppended(t *testing.T) {
	server, _ := streamingAgent(t,
		artifactTextEvent("first", false, false),
		artifactTextEvent("second", false, false),
		statusEvent("TASK_STATE_COMPLETED"),
	)
	client := connectedClient(t, server.URL)

	got := streamedChunks(t, client)

	want := []chunk{{Text: "first"}, {Text: "second"}, {Final: true}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("chunks mismatch (-want +got):\n%s", diff)
	}
}

func TestStreamMessageStartsANewTaskAfterTheLastOneCompleted(t *testing.T) {
	server, messages := streamingAgent(t,
		taskEvent("TASK_STATE_WORKING"),
		artifactTextEvent("done", false, true),
		statusEvent("TASK_STATE_COMPLETED"),
	)
	client := connectedClient(t, server.URL)

	streamedChunks(t, client)
	streamedChunks(t, client)

	sent := messages()
	if len(sent) != 2 {
		t.Fatalf("expected two requests, got %d", len(sent))
	}
	if id, ok := sent[1]["taskId"]; ok {
		t.Errorf("the second message continued the completed task %v", id)
	}
	if sent[1]["contextId"] != "ctx-1" {
		t.Errorf("expected the second message to stay in context ctx-1, got %v", sent[1]["contextId"])
	}
}

func TestStreamMessageContinuesATaskWhichIsWaitingForInput(t *testing.T) {
	server, messages := streamingAgent(t,
		taskEvent("TASK_STATE_WORKING"),
		statusEvent("TASK_STATE_INPUT_REQUIRED"),
	)
	client := connectedClient(t, server.URL)

	streamedChunks(t, client)
	streamedChunks(t, client)

	sent := messages()
	if len(sent) != 2 {
		t.Fatalf("expected two requests, got %d", len(sent))
	}
	if sent[1]["taskId"] != "task-1" {
		t.Errorf("expected the reply to answer task-1, got %v", sent[1]["taskId"])
	}
}

func TestStreamMessageDoesNotContinueATaskWhoseStreamEndedWhileWorking(t *testing.T) {
	server, messages := streamingAgent(t,
		taskEvent("TASK_STATE_WORKING"),
		artifactTextEvent("part of an answer", false, false),
	)
	client := connectedClient(t, server.URL)

	streamedChunks(t, client)
	streamedChunks(t, client)

	sent := messages()
	if len(sent) != 2 {
		t.Fatalf("expected two requests, got %d", len(sent))
	}
	if id, ok := sent[1]["taskId"]; ok {
		t.Errorf("the second message joined task %v, whose stream had ended", id)
	}
}

func TestCancelTaskAsksTheAgentToCancelIt(t *testing.T) {
	var mu sync.Mutex
	var requests []map[string]any
	server := jsonRPCAgent(t, func(req map[string]any) any {
		mu.Lock()
		defer mu.Unlock()
		requests = append(requests, req)
		return map[string]any{"task": map[string]any{
			"id": "task-1", "contextId": "ctx-1", "status": map[string]any{"state": "TASK_STATE_CANCELED"},
		}}
	})
	client := connectedClient(t, server.URL)

	if err := client.CancelTask(t.Context(), "task-1"); err != nil {
		t.Fatalf("CancelTask failed: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(requests) != 1 {
		t.Fatalf("expected one request, got %d", len(requests))
	}
	if requests[0]["method"] != "CancelTask" {
		t.Errorf("expected a CancelTask request, got %v", requests[0]["method"])
	}
	if id := requests[0]["params"].(map[string]any)["id"]; id != "task-1" {
		t.Errorf("expected task-1 to be cancelled, got %v", id)
	}
}

func TestStreamMessageKeepsTheMediaTypeOfArtifactText(t *testing.T) {
	event := artifactTextEvent("# Title", false, false)
	event["artifactUpdate"].(map[string]any)["artifact"].(map[string]any)["parts"] = []map[string]any{
		{"text": "# Title", "mediaType": "text/markdown"},
	}
	server, _ := streamingAgent(t, event, statusEvent("TASK_STATE_COMPLETED"))
	client := connectedClient(t, server.URL)

	var got []string
	err := client.StreamMessage(t.Context(), "hi", func(parts []*a2a.Part, _ bool, _ error) {
		for _, part := range parts {
			got = append(got, part.MediaType)
		}
	})
	if err != nil {
		t.Fatalf("StreamMessage failed: %v", err)
	}

	if diff := cmp.Diff([]string{"text/markdown"}, got); diff != "" {
		t.Errorf("media types mismatch (-want +got):\n%s", diff)
	}
}

type chunk struct {
	Text  string
	Final bool
}

// streamedChunks streams a message and returns what the client reported, with text parts joined.
func streamedChunks(t *testing.T, client *a2aclient.Client) []chunk {
	t.Helper()
	var got []chunk
	err := client.StreamMessage(t.Context(), "hi", func(parts []*a2a.Part, isFinal bool, err error) {
		if err != nil {
			t.Errorf("unexpected error: %v", err)
			return
		}
		got = append(got, chunk{Text: a2aclient.ExtractPartsText(parts), Final: isFinal})
	})
	if err != nil {
		t.Fatalf("StreamMessage failed: %v", err)
	}
	return got
}

func taskEvent(state string) map[string]any {
	return map[string]any{"task": map[string]any{
		"id": "task-1", "contextId": "ctx-1", "status": map[string]any{"state": state},
	}}
}

func statusEvent(state string) map[string]any {
	return map[string]any{"statusUpdate": map[string]any{
		"taskId": "task-1", "contextId": "ctx-1", "status": map[string]any{"state": state},
	}}
}

func artifactTextEvent(text string, appendToArtifact, last bool) map[string]any {
	parts := []map[string]any{}
	if text != "" {
		parts = append(parts, map[string]any{"text": text})
	}
	return map[string]any{"artifactUpdate": map[string]any{
		"taskId": "task-1", "contextId": "ctx-1", "append": appendToArtifact, "lastChunk": last,
		"artifact": map[string]any{"artifactId": "answer", "parts": parts},
	}}
}

// streamingAgent serves a streaming JSON-RPC agent which answers any request with the given events. It
// returns the message of each request it has received, in order.
func streamingAgent(t *testing.T, events ...map[string]any) (*httptest.Server, func() []map[string]any) {
	t.Helper()
	var mu sync.Mutex
	var messages []map[string]any
	var serverURL string
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/agent-card.json", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(a2a.AgentCard{
			Name:         "Streaming Agent",
			Capabilities: a2a.AgentCapabilities{Streaming: true},
			SupportedInterfaces: []*a2a.AgentInterface{{
				URL: serverURL, ProtocolBinding: a2a.TransportProtocolJSONRPC, ProtocolVersion: a2a.Version,
			}},
		})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     any `json:"id"`
			Params struct {
				Message map[string]any `json:"message"`
			} `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		messages = append(messages, req.Params.Message)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		for _, event := range events {
			data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": event})
			_, _ = fmt.Fprintf(w, "data: %s\n\n", data)
			w.(http.Flusher).Flush()
		}
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	serverURL = server.URL
	return server, func() []map[string]any {
		mu.Lock()
		defer mu.Unlock()
		return append([]map[string]any(nil), messages...)
	}
}

// jsonRPCAgent serves a JSON-RPC agent which answers each request with what respond returns as its result.
func jsonRPCAgent(t *testing.T, respond func(request map[string]any) any) *httptest.Server {
	t.Helper()
	var serverURL string
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/agent-card.json", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(a2a.AgentCard{
			Name: "JSON-RPC Agent",
			SupportedInterfaces: []*a2a.AgentInterface{{
				URL: serverURL, ProtocolBinding: a2a.TransportProtocolJSONRPC, ProtocolVersion: a2a.Version,
			}},
		})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req["id"], "result": respond(req)})
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	serverURL = server.URL
	return server
}
