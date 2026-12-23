# statusline — specification

**Job** — Anyone running Claude Code or Codex CLI sees one colored line of
session state. The same static binary shows directory, model, effort,
context, Git branch, and rate limits on both. Claude Code also shows session
diff size.

**Why** — Both tools can show session data in the footer. Claude Code calls a
command with JSON and displays its first line. Codex CLI reads a UI tree from
an MCP resource. The binary shares the layout and formatting across both.

**Guardrails** — The waivers and the dependency justification in the README's
*Baseline deviations* are the project's named decisions; anything not listed
there follows the baseline. Two constraints the baseline does not impose:
`settings.json` belongs to the user, and the installer preserves unrelated
settings. Claude Code receives one line of ANSI text. Codex CLI receives
JSON-RPC over stdio, with one message per line. The Codex provider uses
the current thread's MCP snapshot and reads the Git branch locally.

**Done means** — `checklists/cli-tool.md` walked, and `make ci` green on the
commit being pushed. Codex CLI can discover and read the statusline resource.
Installing into an existing settings file preserves unrelated entries,
including large integers. Uninstalling leaves a status line registered
by another tool alone.
