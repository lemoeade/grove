# Product scope

What Grove is for, who it is for, and what it deliberately doesn't do. Use it to decide whether a feature belongs in
Grove before deciding how to build it. The owner changes this page; a feature that needs it changed is a product
decision, not an implementation detail.

## In one sentence

Grove is a native macOS window for one person working across several repos at once, often with coding agents writing
in parallel: see every repo's changes, review them, decide, and commit, at under 100 MB idle.

## Who it is for

One developer on a Mac with Apple Silicon, with a workspace of a handful of repos (typically 2–10) that change
together, and often a few Claude Code / Codex sessions running in terminals and worktrees. Not teams sharing one
window, not servers, not other platforms.

## Core jobs, in priority order

1. **See what changed, everywhere.** The Git panel and file tree list every repo; the start page, the status bar
   summary and the "Needs you" bar say where to look next.
2. **Review and decide.** Diffs (side by side / unified, edit in place), staging by hunk or line, worktree review and
   merge, the merged history of all repos, who wrote a commit (agent Co-Authored-By).
3. **Land it safely.** Commit, Fetch / Pull / Push, merge, rebase, cherry-pick, Stash, conflicts, with a confirmation
   before anything that loses data, changes a remote or rewrites history.
4. **Run things next to the code.** Terminals per repo, with an agent's state (waiting for you / running) on its tab.
5. **Fix what you just reviewed.** An editor good enough to make the fix in place: find, multiple carets, outline,
   optional language servers, formatters and checks on save.

Job 5 serves jobs 1–3. The editor and the Markdown preview exist so you don't have to leave Grove to fix or read what
you are reviewing, not to compete with a general-purpose editor.

## Principles

The three in the README (every repo visible at once, you decide when to make changes, no automatic uploads) plus the
resource budget: idle ≤ 100 MB, hard cap 300 MB for the Grove process, checked before every release
(`report.py gate`, see [testing.md](testing.md)). AGENTS.md turns them into engineering rules.

## Not doing

- **A general-purpose IDE.** No debugger, no plugin or extension system, no notebooks, no remote development. New
  editor features need to answer "does this help review or fix a change?".
- **New Markdown / HTML rendering features for their own sake.** The preview is in maintenance mode: fix what real
  READMEs break, don't extend the CSS engine otherwise.
- **An agent harness or orchestrator.** Grove shows what agents did and lets you decide; it doesn't run, schedule or
  prompt them.
- **Accounts, servers, cloud sync, telemetry.** Grove only talks to a remote when you start a Git operation, and to
  GitHub Releases to check for updates.
- **Other platforms as first-class targets.** Grove is designed and tested for macOS on Apple Silicon. Linux and
  Windows (x86-64) builds ship with each release as previews: they get fixes when something breaks there, but a
  feature isn't held back or shaped for them.

## How to decide on a feature

A feature belongs in Grove when all of these hold:

1. It makes one of jobs 1–4 better, or it is part of job 5 for fixes that come out of review.
2. It works for every repo at once (no "current repo + switcher" views).
3. It writes only on an explicit user action, and asks before anything destructive.
4. It fits the memory budget with everything open, and the idle number doesn't move.

If it fails 1, the answer is no even when it is cheap: every feature is code to keep working across mygo upgrades.

## Agent version control: shelved

On 2026-11-08 a larger direction was written down: Grove as an agent version control system on a jj kernel, with a
background service, MCP tools, hook recipes and a git shim, recording who wrote what, declared scopes, proofs and
decision records. That document (`docs/requirements.md`) is kept under the tag `archive/map-step1` and is not on main.

The parts that serve the current jobs landed: worktrees as agents' desks with one status mark each, the "Needs you"
bar, agent attribution and the Agent commits filter in History, agent state on terminal tabs. The jj kernel, the
background service and the agent-facing channels are not on the roadmap. Reopening them is the owner's call, and the
decision gets written here first, with a first step that is useful on its own.

## Open questions for the owner

- **Distribution.** Without an Apple Developer account builds can't be notarized, so a first launch is blocked by
  Gatekeeper and ad hoc builds lose granted permissions on every update. `release.yml` notarizes as soon as the
  `APPLE_*` secrets exist (see [release.md](release.md)).
- **Feedback.** With no telemetry by design, the only signal is what users choose to send. There is no in-app way to
  send feedback or attach a crash log yet.
