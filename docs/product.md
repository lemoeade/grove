# Product scope

What Grove is for, who it is for, and what it deliberately doesn't do. Use it to decide whether a feature belongs in
Grove before deciding how to build it. The owner changes this page; a feature that needs it changed is a product
decision, not an implementation detail.

## In one sentence

Grove is a native macOS code editor for one person working across several repos at once: open them all in one window,
write code, see what changed and commit it, at under 100 MB idle.

## Who it is for

One developer on a Mac with Apple Silicon, with a workspace of a handful of repos (typically 2–10) that change
together. Some of that code may come from Claude Code or Codex running in a terminal; the files, the diff and the commit
are the same either way. Not teams sharing one window, not servers, not other platforms.

## Core jobs, in priority order

1. **Write code.** Open a file, change it, save it: `⌘P`, tabs and splits, multiple carets, find and replace, completion,
   outline, formatters and checks on save. It has to feel right on every keystroke, in small files and large ones.
2. **Find your way across repos.** The file tree, search and replace, Go to Definition and Find References cover every
   repo at once, by name without a language server and more precisely with one.
3. **See what changed and commit it.** The Git panel and file tree list every repo; diffs you can edit in place, staging
   by hunk or line, commit, blame, the history of one repo or of all of them.
4. **Land it safely.** Fetch / Pull / Push, merge, rebase, cherry-pick, Stash, conflicts, worktrees, with a confirmation
   before anything that loses data, changes a remote or rewrites history.
5. **Run things next to the code.** Terminals per repo, tasks, the Problems panel.

The editor comes first. A new install opens with the sidebar and the editor and nothing else: Git, history and terminals
are one shortcut away and stay the way you leave them. When two jobs want the same space, the file you are editing wins.

This order is the owner's decision of 2026-12-22. Before that, this page put reviewing what coding agents wrote first and
the editor last, and Grove told you when an agent was waiting for you.

## Principles

The three in the README (every repo visible at once, you decide when to make changes, no automatic uploads) plus the
resource budget: idle ≤ 100 MB, hard cap 300 MB for the Grove process, checked before every release
(`report.py gate`, see [testing.md](testing.md)). AGENTS.md turns them into engineering rules.

## Not doing

- **A platform.** No debugger, no plugin or extension system, no notebooks, no remote development. Grove is an editor
  with Git and terminals in it.
- **New Markdown / HTML rendering features for their own sake.** The preview is in maintenance mode: fix what real
  READMEs break, don't extend the CSS engine otherwise.
- **Watching over coding agents.** An agent is a program in a terminal: its tab says "Running" while it prints, and that is
  all. Grove doesn't guess whether an agent wants an answer, doesn't collect agents in one place, doesn't send
  notifications about them, and doesn't run, schedule or prompt them. The "Needs you" bar, the waiting mark on terminal
  tabs and worktrees and the notification were removed on 2026-12-22; don't bring them back in another form.
- **Accounts, servers, cloud sync, telemetry.** Grove only talks to a remote when you start a Git operation, and to
  GitHub Releases to check for updates.
- **Other platforms as first-class targets.** Grove is designed and tested for macOS on Apple Silicon. Linux and
  Windows (x86-64) builds ship with each release as previews: they get fixes when something breaks there, but a
  feature isn't held back or shaped for them.

## How to decide on a feature

A feature belongs in Grove when all of these hold:

1. It makes one of the core jobs better. The higher the job is on the list, the more that counts.
2. It works for every repo at once (no "current repo + switcher" views).
3. It writes only on an explicit user action, and asks before anything destructive.
4. It fits the memory budget with everything open, and the idle number doesn't move.
5. It stays out of the way while you edit: a new panel, bar, badge or default needs a better reason than being useful to
   someone.

If it fails 1, the answer is no even when it is cheap: every feature is code to keep working across mygo upgrades.

## Agent version control: shelved

On 2026-11-08 a larger direction was written down: Grove as an agent version control system on a jj kernel, with a
background service, MCP tools, hook recipes and a git shim, recording who wrote what, declared scopes, proofs and
decision records. That document (`docs/requirements.md`) is kept under the tag `archive/map-step1` and is not on main.

What is left of it on main: worktrees in the Git panel with their state (off by default), agent attribution and the Agent
commits filter in History, "Running" on terminal tabs. The jj kernel, the background service and the agent-facing
channels are not on the roadmap. Reopening them is the owner's call, and the
decision gets written here first, with a first step that is useful on its own.

## Open questions for the owner

- **Distribution.** Without an Apple Developer account builds can't be notarized, so a first launch is blocked by
  Gatekeeper and ad hoc builds lose granted permissions on every update. `release.yml` notarizes as soon as the
  `APPLE_*` secrets exist (see [release.md](release.md)).
- **Feedback.** With no telemetry by design, the only signal is what users choose to send. There is no in-app way to
  send feedback or attach a crash log yet.
