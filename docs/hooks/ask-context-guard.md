# ask-context-guard

English | [日本語](ask-context-guard.ja.md) · [Hooks](../../README.md#hooks)

**Default:** On for Claude Code only.

Works around a Claude Code bug where the explanation written right before `AskUserQuestion` does not appear on screen,
and only the question dialog is shown. Text written after a tool runs can come back as a one-line summary when the
model calls another tool in the same response
([anthropics/claude-code#108098](https://github.com/anthropics/claude-code/issues/108098),
[#96288](https://github.com/anthropics/claude-code/issues/96288)). The last text of a turn is not replaced this way.

The hook stops `AskUserQuestion` only when the response that calls it has no visible text. The agent is told to write
the explanation as the last text of the turn and end the turn. On `Stop`, the hook resumes the agent once and tells it
to ask with `AskUserQuestion` without writing more text. Questions in responses that already have visible text, and
questions from subagents, are not stopped.

The hook keeps one small state file per session in `~/.cache/hhx/ask-context-guard/` (under `$XDG_CACHE_HOME` when it
is set). A pending state left by an interrupted turn is ignored on a later turn.

Limits:

- The check reads Claude Code's session transcript, which has an undocumented format (one entry per content block).
  If the format changes, the hook may stop nothing.
- For a question asked from `REPL` (its call ID starts with `repl_`), the hook checks the last response in the
  transcript, but only if that response has `AskUserQuestion` in its `REPL` input and no later API request of the main
  conversation follows it.
- If the response that asks the question is not found in the transcript, the hook waits up to 3 seconds and then allows
  the question without checking it. This includes calls without `AskUserQuestion` in the `REPL` input, such as a
  question asked through a function defined in an earlier script.
- Each stopped question costs one extra round trip.
- The hook does not fix the bug itself.
- Codex has no `AskUserQuestion`, so the hook is not registered there.
