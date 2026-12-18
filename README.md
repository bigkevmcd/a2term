# a2term

`a2term` is a terminal client built in Go that communicates with AI agents over the [A2A (Agent-to-Agent) Protocol](https://github.com/a2aproject/a2a-go) and renders interactive [A2UI](https://github.com/tmc/a2ui) elements directly in the terminal using [Bubble Tea](https://github.com/charmbracelet/bubbletea) and [a2tea](https://github.com/joestump-agent/a2tea).

[Check out the Demo](demo.gif)

## Features

- **A2A Protocol Communication**: Connects to remote A2A agents via Agent Card resolution (`.well-known/agent-card.json`) or direct JSON-RPC endpoints.
- **A2UI Rendering**: [A2UI](http://a2ui.org) surfaces are automatically
    rendered in their own tab, separate from the agent chat.
- **Full Keyboard Navigation & Focus**:
  - `Tab` / `Shift+Tab`: Cycle app tabs; on a focused surface, cycle its controls instead.
  - `F1`–`F3`, `Alt+1`–`Alt+3`, or `Shift+Left` / `Shift+Right`: Switch app tabs, including while a surface is focused.
  - `Ctrl+F`: Focus the next surface.
  - `Esc`: Dismiss modals or return focus to chat input.
  - `Enter`: Send message or activate focused button / submit form.
  - `PgUp` / `PgDn`: Scroll chat message viewport.
- **Bidirectional Event Dispatch**: User interactions on A2UI components (e.g. clicking a button, choosing options, submitting inputs) are automatically captured and sent back to the agent as action events with context values over A2A.
- **Modern Terminal UI**: Built with Bubble Tea v2, Bubbles v2, and Lipgloss v2.
- **Structured Results**: A data part's top-level `result` value appears in the
  chat; the complete structured data remains available in the Logs tab.
- **JSON Responses**: Parts marked `application/json` are displayed as indented
  JSON in chat; incomplete or invalid JSON is shown as received.

## Installation & Build

Ensure you have Go 1.24+ installed.

`go install github.com/muncus/a2term/cmd/a2term@latest`

or

```bash
# Clone and build
git clone https://github.com/muncus/a2term.git
cd a2term
go build -o a2term ./cmd/a2term
```

## Usage

### Connecting to an A2A Agent

Connect using the agent's base URL (a2term will resolve the Agent Card at `/.well-known/agent-card.json`):

```bash
./a2term --agent http://localhost:8080
```

For an agent hosted under a path, include that path in the base URL:

```bash
./a2term --agent http://localhost:8080/stream
```

Or connect directly with a specific Agent Card URL:

```bash
./a2term --card http://localhost:8080/.well-known/agent-card.json
```

Supply a bearer token for authentication:

```bash
./a2term --agent http://localhost:8080 --auth secret-token
```

You can also set environment variables:

```bash
export A2A_AGENT_URL=http://localhost:8080
export A2A_AUTH_TOKEN=secret-token
./a2term
```

Use `--log-level debug` to show outgoing HTTP request and response metadata in
the Logs tab, including the method, URL (without credentials or query string),
status, time to response headers, POST request bodies, and response bodies.
Bodies are logged as they are read, potentially in chunks; `complete=true`
marks the end of a body. Request and response headers are included, with
common credential, cookie, token, API key, and secret headers redacted.
Other headers and bodies may contain sensitive data. Separately, agent
responses are logged in full at info level and may also contain sensitive data.

### Slash Commands

While in the chat interface, you can run commands:

- `/help`: Display commands and keybinding shortcuts.
- `/clear`: Clear conversation history.
- `/reset`: Reset current task and context IDs.
- `/agent <url>`: Connect or switch to an agent endpoint.
- `/card`: Display a formatted summary of the current agent's resolved Agent Card.
- `/card <url>`: Resolve and connect using an Agent Card URL.
- `/auth <token>`: Set or update bearer authorization token.
- `/quit` or `/exit`: Exit the application.

## Architecture

- [`pkg/a2a`](file:///Users/muncus/projects/a2term/pkg/a2a): A2A client wrapper managing agent card discovery, sessions (`TaskID`, `ContextID`), message sending, streaming, and action event payloads.
- [`pkg/a2ui`](file:///Users/muncus/projects/a2term/pkg/a2ui): A2UI scanning, rendering bridge (`a2tea`), styling, and event extraction.
- [`pkg/ui`](file:///Users/muncus/projects/a2term/pkg/ui): Bubble Tea v2 application model, views, keyboard routing, and viewport management.
- [`cmd/a2term`](file:///Users/muncus/projects/a2term/cmd/a2term): Main entry point with CLI flag parsing.

## Testing

Run tests across all packages:

```bash
go test -v ./...
```
