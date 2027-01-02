// Command statusline renders a status line for Claude Code and Codex CLI.
// Built against github.com/engineering-baseline/dev
// (project-types/cli-tool.md).
package main

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"syscall"

	"github.com/andygeiss/statusline/internal/codex"
	"github.com/andygeiss/statusline/internal/git"
	"github.com/andygeiss/statusline/internal/render"
	"github.com/andygeiss/statusline/internal/settings"
)

var errUsage = errors.New("usage error")

const usage = `usage: statusline [command]

  (no command)  read Claude Code's status JSON from stdin, print the line
  codex         serve the Codex CLI status line over stdio MCP
  install       point ~/.claude/settings.json at the installed binary
  uninstall     remove the statusLine entry install created
  version       print the version

install/uninstall flags:
  -claude-dir   Claude Code config dir (env STATUSLINE_CLAUDE_DIR, default ~/.claude)
  -force        install only: replace a statusLine entry owned by something else
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() { <-ctx.Done(); stop() }()
	err := run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	switch {
	case err == nil:
	case errors.Is(err, errUsage):
		os.Exit(2) // message already printed where the error was detected
	case errors.Is(err, context.Canceled):
		os.Exit(1) // interrupted by Ctrl-C/SIGTERM; nothing useful to print
	default:
		fmt.Fprintf(os.Stderr, "statusline: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return runRender(ctx, stdin, stdout)
	}
	switch args[0] {
	case "codex":
		fs := flag.NewFlagSet("codex", flag.ContinueOnError)
		fs.SetOutput(stderr)
		fs.Usage = func() { fmt.Fprintln(stderr, "usage: statusline codex") }
		if err := fs.Parse(args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return errUsage
		}
		if fs.NArg() != 0 {
			fs.Usage()
			return errUsage
		}
		return codex.Serve(ctx, stdin, stdout, homeDir(), version())
	case "install":
		return runInstall(args[1:], stderr)
	case "uninstall":
		return runUninstall(args[1:], stderr)
	case "version":
		fmt.Fprintln(stdout, version())
		return nil
	case "-h", "-help", "--help", "help":
		fmt.Fprint(stderr, usage)
		return nil
	default:
		fmt.Fprintf(stderr, "unknown command %q\n%s", args[0], usage)
		return errUsage
	}
}

// runRender is the mode Claude Code invokes: JSON in, one line out. The line
// deliberately carries ANSI colors — the consumer is Claude Code's terminal
// UI, which renders them (deviation from the baseline's no-ANSI rule,
// recorded in the README).
func runRender(ctx context.Context, stdin io.Reader, stdout io.Writer) error {
	// The stdin read is the one place the tool blocks (indefinitely, when
	// run by hand without a pipe), so it is the one place that must honor
	// ctx: the first Ctrl-C/SIGTERM exits instead of being swallowed. The
	// decode goroutine stops when the process exits right after.
	//
	// UnmarshalDecode, not UnmarshalRead: the decoder stops at the end of
	// the first value, while UnmarshalRead would read on to EOF — which a
	// caller that keeps the pipe open never sends.
	var in render.Input
	decoded := make(chan error, 1)
	go func() { decoded <- json.UnmarshalDecode(jsontext.NewDecoder(stdin), &in) }()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-decoded:
		if err != nil {
			return fmt.Errorf("decoding status JSON from stdin: %w", err)
		}
	}
	opts := render.Options{Home: homeDir()}
	if dir := in.Workspace.CurrentDir; dir != "" {
		opts.Branch = git.Branch(dir)
	}
	// Claude Code exports the terminal size; tput is unavailable here.
	if columns, err := strconv.Atoi(os.Getenv("COLUMNS")); err == nil {
		opts.Width = columns
	}
	fmt.Fprintln(stdout, render.Line(in, opts))
	return nil
}

func runInstall(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("install", flag.ContinueOnError)
	fs.SetOutput(stderr)
	claudeDir := fs.String("claude-dir", defaultClaudeDir(), "Claude Code config dir (env STATUSLINE_CLAUDE_DIR)")
	force := fs.Bool("force", false, "replace a statusLine entry owned by something else")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return errUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "install: unexpected argument %q (use -claude-dir)\n", fs.Arg(0))
		return errUsage
	}
	if err := settings.Install(*claudeDir, *force); err != nil {
		return err
	}
	fmt.Fprintf(stderr, "statusline registered in %s\n", filepath.Join(*claudeDir, "settings.json"))
	return nil
}

func runUninstall(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	fs.SetOutput(stderr)
	claudeDir := fs.String("claude-dir", defaultClaudeDir(), "Claude Code config dir (env STATUSLINE_CLAUDE_DIR)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return errUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "uninstall: unexpected argument %q (use -claude-dir)\n", fs.Arg(0))
		return errUsage
	}
	removed, err := settings.Uninstall(*claudeDir)
	if err != nil {
		return err
	}
	if removed {
		fmt.Fprintf(stderr, "statusline removed from %s\n", filepath.Join(*claudeDir, "settings.json"))
	} else {
		fmt.Fprintf(stderr, "no statusline entry of ours in %s; nothing to do\n", filepath.Join(*claudeDir, "settings.json"))
	}
	return nil
}

func defaultClaudeDir() string {
	return cmp.Or(os.Getenv("STATUSLINE_CLAUDE_DIR"), filepath.Join(homeDir(), ".claude"))
}

// homeDir returns "" on failure; callers treat that as "no ~ abbreviation".
func homeDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return home
}

func version() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	if v := info.Main.Version; v != "" && v != "(devel)" {
		return v
	}
	return "unknown"
}
