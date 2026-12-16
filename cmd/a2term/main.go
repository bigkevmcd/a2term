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

package main

import (
	"flag"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/muncus/a2term/pkg/tuilog"
	"github.com/muncus/a2term/pkg/ui"
)

var (
	version = "0.1.0"
)

func main() {
	agentFlag := flag.String("agent", "", "URL of the A2A agent endpoint (e.g. http://localhost:8080)")
	cardFlag := flag.String("card", "", "URL of the A2A Agent Card (e.g. http://localhost:8080/.well-known/agent-card.json)")
	authFlag := flag.String("auth", "", "Bearer token for authorization header")
	flag.StringVar(agentFlag, "a", "", "Short for --agent")
	flag.StringVar(cardFlag, "c", "", "Short for --card")
	oauthClientIDFlag := flag.String("oauth-client-id", "", "OAuth client ID used by /login (or A2A_OAUTH_CLIENT_ID)")
	oauthClientSecretFlag := flag.String("oauth-client-secret", "", "OAuth client secret used by /login (or A2A_OAUTH_CLIENT_SECRET)")
	oauthIssuerFlag := flag.String("oauth-issuer", "", "OAuth issuer URL for /login, discovered instead of using the agent card (or A2A_OAUTH_ISSUER)")
	oauthPortFlag := flag.Int("oauth-redirect-port", 0, "Fixed loopback port for the /login redirect, http://127.0.0.1:<port>/callback (default: random)")
	insecureFlag := flag.Bool("insecure", false, "Skip TLS certificate verification (for self-signed HTTPS servers)")
	flag.BoolVar(insecureFlag, "k", false, "Short for --insecure")
	timeoutFlag := flag.Duration("timeout", 2*time.Minute, "Timeout for agent actions (e.g. 2m, 120s)")
	flag.DurationVar(timeoutFlag, "t", 2*time.Minute, "Short for --timeout")
	logLevelFlag := flag.String("log-level", "info", "Minimum log level (debug, info, warn, error)")
	versionFlag := flag.Bool("version", false, "Print version and exit")
	flag.BoolVar(versionFlag, "v", false, "Short for --version")

	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "github.com/muncus/a2term - Terminal Client for A2A Agents with A2UI Rendering\n\n")
		fmt.Fprintf(os.Stderr, "Usage: github.com/muncus/a2term [options]\n\n")
		fmt.Fprintf(os.Stderr, "Options:\n")
		flag.PrintDefaults()
		fmt.Fprintf(os.Stderr, "\nEnvironment Variables:\n")
		fmt.Fprintf(os.Stderr, "  A2A_AGENT_URL    Default agent endpoint URL\n")
		fmt.Fprintf(os.Stderr, "  A2A_CARD_URL     Default agent card URL\n")
		fmt.Fprintf(os.Stderr, "  A2A_AUTH_TOKEN   Default bearer auth token\n")
		fmt.Fprintf(os.Stderr, "  A2A_INSECURE     Skip TLS verification if true (e.g. 1, true)\n")
	}

	flag.Parse()

	if *versionFlag {
		fmt.Printf("github.com/muncus/a2term v%s\n", version)
		os.Exit(0)
	}

	agentURL := *agentFlag
	if agentURL == "" {
		agentURL = os.Getenv("A2A_AGENT_URL")
	}

	cardURL := *cardFlag
	if cardURL == "" {
		cardURL = os.Getenv("A2A_CARD_URL")
	}

	authToken := *authFlag
	if authToken == "" {
		authToken = os.Getenv("A2A_AUTH_TOKEN")
	}

	oauthClientID := *oauthClientIDFlag
	if oauthClientID == "" {
		oauthClientID = os.Getenv("A2A_OAUTH_CLIENT_ID")
	}
	oauthClientSecret := *oauthClientSecretFlag
	if oauthClientSecret == "" {
		oauthClientSecret = os.Getenv("A2A_OAUTH_CLIENT_SECRET")
	}

	oauthIssuer := *oauthIssuerFlag
	if oauthIssuer == "" {
		oauthIssuer = os.Getenv("A2A_OAUTH_ISSUER")
	}
	oauthPort := *oauthPortFlag
	if oauthPort == 0 {
		oauthPort, _ = strconv.Atoi(os.Getenv("A2A_OAUTH_REDIRECT_PORT"))
	}
	oauthListenAddr := ""
	if oauthPort != 0 {
		oauthListenAddr = fmt.Sprintf("127.0.0.1:%d", oauthPort)
	}

	insecure := *insecureFlag
	if !insecure {
		insecure, _ = strconv.ParseBool(os.Getenv("A2A_INSECURE"))
	}

	var minLevel slog.Level
	switch strings.ToLower(*logLevelFlag) {
	case "debug":
		minLevel = slog.LevelDebug
	case "warn", "warning":
		minLevel = slog.LevelWarn
	case "error":
		minLevel = slog.LevelError
	default:
		minLevel = slog.LevelInfo
	}

	cfg := ui.Config{
		AgentURL:  agentURL,
		CardURL:   cardURL,
		AuthToken: authToken,
		Insecure:  insecure,

		OAuthClientID:     oauthClientID,
		OAuthClientSecret: oauthClientSecret,
		OAuthListenAddr:   oauthListenAddr,
		OAuthIssuer:       oauthIssuer,
		Timeout:           *timeoutFlag,
	}

	model := ui.NewModel(cfg)
	p := tea.NewProgram(model)

	// Route slog logs directly into Bubble Tea program
	tuiLogger := tuilog.NewHandler(p.Send, tuilog.Options{
		Level: minLevel,
	})
	slog.SetDefault(slog.New(tuiLogger))

	if _, err := p.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "Error running github.com/muncus/a2term: %v\n", err)
		os.Exit(1)
	}
}
