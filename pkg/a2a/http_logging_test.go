// Copyright 2026 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     https://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package a2a

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestLoggingTransport(t *testing.T) {
	for _, tc := range []struct {
		name    string
		level   slog.Level
		failure bool
	}{
		{"response", slog.LevelDebug, false},
		{"failure", slog.LevelDebug, true},
		{"debug disabled", slog.LevelInfo, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs strings.Builder
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: tc.level})))
			t.Cleanup(func() { slog.SetDefault(previous) })

			transportErr := errors.New("private-error")
			transport := loggingTransport{base: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				body, err := io.ReadAll(req.Body)
				if err != nil || string(body) != "private-request" {
					t.Errorf("request body = %q, err = %v", body, err)
				}
				if tc.failure {
					return nil, transportErr
				}
				return &http.Response{
					StatusCode: http.StatusTeapot,
					Header: http.Header{
						"X-Response-Trace": {"response-trace"},
						"Set-Cookie":       {"response-cookie-secret"},
					},
					Body: io.NopCloser(strings.NewReader("private-response")),
				}, nil
			})}
			req, err := http.NewRequest(http.MethodPost, "https://user:password@example.com/path?token=query-secret#fragment-secret", strings.NewReader("private-request"))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "header-secret")
			req.Header.Set("X-Api-Key", "api-secret")
			req.Header.Set("X-Request-Trace", "request-trace")
			resp, err := transport.RoundTrip(req)
			if tc.failure {
				if !errors.Is(err, transportErr) || resp != nil {
					t.Fatalf("RoundTrip() = %v, %v", resp, err)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				body, err := io.ReadAll(resp.Body)
				resp.Body.Close()
				if err != nil || string(body) != "private-response" {
					t.Errorf("response body = %q, err = %v", body, err)
				}
			}

			got := logs.String()
			if tc.level != slog.LevelDebug {
				if got != "" {
					t.Errorf("unexpected debug logs: %s", got)
				}
				return
			}
			for _, want := range []string{`msg="http request"`, "method=POST", "url=https://example.com/path", "duration="} {
				if !strings.Contains(got, want) {
					t.Errorf("log missing %q: %s", want, got)
				}
			}
			if !strings.Contains(got, `msg="http request body" method=POST url=https://example.com/path body=private-request complete=true`) {
				t.Errorf("log missing POST body: %s", got)
			}
			for _, want := range []string{"X-Request-Trace:[request-trace]", "Authorization:[[REDACTED]]", "X-Api-Key:[[REDACTED]]"} {
				if !strings.Contains(got, want) {
					t.Errorf("log missing header %q: %s", want, got)
				}
			}
			want := `msg="http response" method=POST url=https://example.com/path status=418`
			if tc.failure {
				want = `msg="http request failed"`
			}
			if !strings.Contains(got, want) {
				t.Errorf("log missing %q: %s", want, got)
			}
			if !tc.failure && !strings.Contains(got, `msg="http response body" method=POST url=https://example.com/path body=private-response complete=true`) {
				t.Errorf("log missing response body: %s", got)
			}
			if !tc.failure && (!strings.Contains(got, "X-Response-Trace:[response-trace]") || !strings.Contains(got, "Set-Cookie:[[REDACTED]]")) {
				t.Errorf("log missing response headers: %s", got)
			}
			for _, secret := range []string{"user", "password", "query-secret", "fragment-secret", "header-secret", "api-secret", "response-cookie-secret", "private-error"} {
				if strings.Contains(got, secret) {
					t.Errorf("log contains %q: %s", secret, got)
				}
			}
		})
	}
}

func TestLoggingTransportStreamsResponseAsRead(t *testing.T) {
	var logs strings.Builder
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })

	body := strings.NewReader("first second")
	transport := loggingTransport{base: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream; charset=utf-8"}},
			Body:       io.NopCloser(body),
		}, nil
	})}
	req, err := http.NewRequest(http.MethodGet, "https://example.com/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	if body.Len() != len("first second") || strings.Contains(logs.String(), "http response body") {
		t.Fatal("response was consumed before the caller read it")
	}
	chunk := make([]byte, len("first"))
	if _, err := io.ReadFull(resp.Body, chunk); err != nil {
		t.Fatal(err)
	}
	if string(chunk) != "first" || !strings.Contains(logs.String(), "body=first complete=false") {
		t.Errorf("stream chunk = %q, logs = %s", chunk, logs.String())
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(logs.String(), "second") {
		t.Errorf("logged unread response bytes: %s", logs.String())
	}
}
