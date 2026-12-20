package main

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/andygeiss/statusline/internal/settings"
)

func TestRun_CodexStatusline(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "HEAD"), []byte("ref: refs/heads/example\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cwd, err := json.Marshal(dir)
	if err != nil {
		t.Fatal(err)
	}
	read := jsontext.Value(`{"jsonrpc":"2.0","id":3,"method":"resources/read","params":{"uri":"ui://statusline/footer","_meta":{
  "com.openai/codex-statusline-state":{"thread":{
    "model":{"display_name":"GPT-6","reasoning_level":"high"},
    "workspace":{"cwd":` + string(cwd) + `},"usage":{"context":{"used_percentage":42}}
  },"account":{"rate_limits":[
    {"limit_id":"other","primary_limit":{"used_percent":99,"window_minutes":300}},
    {"limit_id":"codex","primary_limit":{"used_percent":85,"window_minutes":10080},"secondary_limit":{"used_percent":0,"window_minutes":300}}
  ]}}
}}}`)
	if err := read.Compact(); err != nil {
		t.Fatal(err)
	}
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":"tools","method":"tools/list"}`,
		string(read),
		`{"jsonrpc":"2.0","id":4,"method":"resources/read","params":{"uri":"ui://statusline/footer"}}`,
	}, "\n")
	var stdout, stderr bytes.Buffer
	if err := run(t.Context(), []string{"codex"}, strings.NewReader(input), &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if len(lines) != 4 || stderr.Len() != 0 {
		t.Fatalf("want four replies and empty stderr, got %q and %q", stdout.String(), stderr.String())
	}
	if !strings.Contains(lines[0], `"protocolVersion":"2025-06-18"`) ||
		!strings.Contains(lines[1], `"id":"tools"`) ||
		!strings.Contains(lines[1], `"resourceUri":"ui://statusline/footer"`) {
		t.Fatalf("invalid MCP discovery responses: %q", lines[:2])
	}
	var reply struct {
		Result struct {
			Contents []struct {
				URI      string `json:"uri"`
				MIMEType string `json:"mimeType"`
				Text     string `json:"text"`
			} `json:"contents"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[2]), &reply); err != nil {
		t.Fatal(err)
	}
	if len(reply.Result.Contents) != 1 {
		t.Fatalf("want one resource, got %s", lines[2])
	}
	resource := reply.Result.Contents[0]
	if resource.URI != "ui://statusline/footer" || resource.MIMEType != "application/json" {
		t.Fatalf("unexpected resource: %+v", resource)
	}
	var tree struct {
		Children []jsontext.Value `json:"children"`
	}
	if err := json.Unmarshal([]byte(resource.Text), &tree); err != nil {
		t.Fatal(err)
	}
	var fields []string
	for _, child := range tree.Children {
		if child.Kind() != '{' {
			continue
		}
		var node struct {
			Props struct {
				Color string `json:"color"`
			} `json:"props"`
			Children []string `json:"children"`
		}
		if err := json.Unmarshal(child, &node); err != nil {
			t.Fatal(err)
		}
		text := strings.Join(node.Children, "")
		if text != " │ " {
			fields = append(fields, node.Props.Color+" "+text)
		}
	}
	want := []string{"magenta GPT-6", "status-metadata high", "green ██░░░ 42%", "cyan ⎇ example", "green 5h 0%", "red 7d 85%"}
	if len(fields) == 0 || !strings.HasPrefix(fields[0], "blue ") || !slices.Equal(fields[1:], want) {
		t.Errorf("unexpected footer fields: %q", fields)
	}
	if !strings.Contains(lines[3], `"text":"null"`) {
		t.Errorf("missing snapshot should clear the footer: %s", lines[3])
	}
}

func TestRun_RenderHappyPath(t *testing.T) {
	t.Setenv("COLUMNS", "")               // a small exported COLUMNS would drop segments and fail the assertions
	dir, err := json.Marshal(t.TempDir()) // Marshal, not raw splice: Windows paths contain JSON escapes
	if err != nil {
		t.Fatal(err)
	}
	payload := `{
		"model": {"display_name": "Fable"},
		"workspace": {"current_dir": ` + string(dir) + `},
		"context_window": {"used_percentage": 8}
	}`
	var stdout, stderr bytes.Buffer
	if err := run(t.Context(), nil, strings.NewReader(payload), &stdout, &stderr); err != nil {
		t.Fatalf("run: %v (stderr: %s)", err, stderr.String())
	}
	line := stdout.String()
	if !strings.Contains(line, "Fable") || !strings.Contains(line, "8%") {
		t.Errorf("line %q missing model or context", line)
	}
	if !strings.HasSuffix(line, "\n") || strings.Count(line, "\n") != 1 {
		t.Errorf("stdout must be exactly one line, got %q", line)
	}
}

// The render mode blocks on stdin; the first Ctrl-C/SIGTERM cancels the
// context and must end the run (non-zero), not be swallowed.
func TestRun_RenderInterrupted(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	blocked, _ := io.Pipe() // a reader that never delivers, like a terminal without input
	var stdout, stderr bytes.Buffer
	done := make(chan error, 1)
	go func() { done <- run(ctx, nil, blocked, &stdout, &stderr) }()
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("run = %v, want context.Canceled", err)
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout must stay clean on interrupt, got %q", stdout.String())
	}
}

func TestRun_RenderRejectsBadJSON(t *testing.T) {
	var stdout, stderr bytes.Buffer
	err := run(t.Context(), nil, strings.NewReader("not json"), &stdout, &stderr)
	if err == nil {
		t.Fatal("run accepted invalid stdin")
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout must stay clean on failure, got %q", stdout.String())
	}
}

func TestRun_InstallUninstallRoundTrip(t *testing.T) {
	dir := t.TempDir()
	// Install refuses to register a command that doesn't exist.
	if err := os.WriteFile(settings.BinaryPath(dir), nil, 0o755); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer

	err := run(t.Context(), []string{"install", "-claude-dir", dir}, strings.NewReader(""), &stdout, &stderr)
	if err != nil {
		t.Fatalf("install: %v (stderr: %s)", err, stderr.String())
	}
	if stdout.Len() != 0 {
		t.Errorf("install wrote to stdout: %q", stdout.String())
	}
	data, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatalf("settings.json missing after install: %v", err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("settings.json invalid: %v", err)
	}
	if _, ok := cfg["statusLine"]; !ok {
		t.Fatalf("statusLine missing: %s", data)
	}

	err = run(t.Context(), []string{"uninstall", "-claude-dir", dir}, strings.NewReader(""), &stdout, &stderr)
	if err != nil {
		t.Fatalf("uninstall: %v (stderr: %s)", err, stderr.String())
	}
	data, _ = os.ReadFile(filepath.Join(dir, "settings.json"))
	if strings.Contains(string(data), "statusLine") {
		t.Errorf("statusLine still present after uninstall: %s", data)
	}
}

func TestRun_ClaudeDirEnvDefault(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("STATUSLINE_CLAUDE_DIR", dir)
	if err := os.WriteFile(settings.BinaryPath(dir), nil, 0o755); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if err := run(t.Context(), []string{"install"}, strings.NewReader(""), &stdout, &stderr); err != nil {
		t.Fatalf("install: %v (stderr: %s)", err, stderr.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "settings.json")); err != nil {
		t.Errorf("env-configured dir not used: %v", err)
	}
}

func TestRun_Version(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if err := run(t.Context(), []string{"version"}, strings.NewReader(""), &stdout, &stderr); err != nil {
		t.Fatalf("version: %v", err)
	}
	if strings.TrimSpace(stdout.String()) == "" {
		t.Error("version printed nothing")
	}
}

func TestRun_Help(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if err := run(t.Context(), []string{"-h"}, strings.NewReader(""), &stdout, &stderr); err != nil {
		t.Fatalf("-h: %v", err)
	}
	if !strings.Contains(stderr.String(), "usage:") {
		t.Errorf("usage not printed: %q", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Errorf("usage leaked to stdout: %q", stdout.String())
	}
}

func TestRun_UnknownCommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	err := run(t.Context(), []string{"bogus"}, strings.NewReader(""), &stdout, &stderr)
	if !errors.Is(err, errUsage) {
		t.Fatalf("run = %v, want errUsage", err)
	}
}

// A positional argument on install/uninstall is a usage error: silently
// operating on the default directory instead would edit the wrong file.
func TestRun_UnexpectedArgument(t *testing.T) {
	t.Setenv("STATUSLINE_CLAUDE_DIR", t.TempDir()) // hermetic: never near a real ~/.claude
	dir := t.TempDir()
	var stdout, stderr bytes.Buffer
	err := run(t.Context(), []string{"install", dir}, strings.NewReader(""), &stdout, &stderr)
	if !errors.Is(err, errUsage) {
		t.Fatalf("run = %v, want errUsage", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "settings.json")); err == nil {
		t.Error("install with a positional argument still wrote settings.json")
	}
}

func TestRun_BadFlag(t *testing.T) {
	var stdout, stderr bytes.Buffer
	err := run(t.Context(), []string{"install", "-bogus"}, strings.NewReader(""), &stdout, &stderr)
	if !errors.Is(err, errUsage) {
		t.Fatalf("run = %v, want errUsage", err)
	}
}
