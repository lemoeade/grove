# Grove

English · [中文](README.zh-CN.md)

Grove is a multi-repo workbench for macOS. Browse files, edit code, review Git changes and commit history, and use
terminals in one window. The file tree and Git panel show every repo in your workspace, so you can review their
changes together.

Grove is written in Go, with a native UI drawn by [mygo](https://github.com/egoist/mygo). With five repos open, it uses
about 79 MiB of memory when idle.

![Grove](docs/screenshots/light.png)

## Three principles

- **Every repo visible at once**: the file tree and Git panel list all repos at the same time. Search, history and
  terminals are organized by repo too.
- **You decide when to make changes**: automatic refreshes only run read-only Git commands (with
  `GIT_OPTIONAL_LOCKS=0`, so the index is never touched). Staging, committing, pushing and other write operations only
  run when you trigger them, and operations that could lose data ask for confirmation first.
- **No automatic uploads**: Grove only connects to a remote when you start a Git operation such as fetch, pull, push
  or clone.

## Features

| | |
| --- | --- |
| ![Git panel](docs/screenshots/gitbar.png) | ![Commit graph](docs/screenshots/history-graph.png) |
| ![Split editors](docs/screenshots/split-editors.png) | ![Terminals](docs/screenshots/terminals.png) |
| ![Start page](docs/screenshots/start-page.png) | ![History of all repos](docs/screenshots/history-all.png) |

- **Workspace**: open a `.code-workspace` file or a folder, with support for multiple windows; right-click the Dock
  icon to open a recent workspace in a new window. Each repo gets a color,
  used in the file tree, the Git panel, terminal tabs and the merged history to show which repo something belongs to.
  With nothing open, the editor area shows a start page: changed files across all repos, recently opened files and
  other worktrees, which you can open with ↑↓ ⏎. Select and drag files across repos in the file tree, undo the last
  file operation, and press Space for a peek with the system Quick Look (images and PDFs included).
- **Editor**: drag a tab to an edge to split the editor. Includes an outline, sticky scroll, snippets and Markdown
  preview. The preview renders Mermaid diagrams and MathJax math (colored to match the theme, formulas drawn as
  vectors), front matter, the HTML READMEs commonly use and remote badges; HTML with `<style>` / `style=` is drawn with
  its grid, flex, backgrounds and borders like VS Code does. ⌥⇧⌘V opens a preview to the side: it and the editor
  scroll together, the block with the caret is marked, double-clicking jumps back to that source line, and it follows
  you to other Markdown tabs unless locked. Emoji shortcodes like :tada: work, and the 🔗 left of each heading copies
  its link.
  ⌘-click or F12 goes to a definition by name (searching every repo, with a list to pick from when there are several),
  resting the pointer on a name shows its declaration and comment, ⇧F12 finds references in every repo, and typing
  suggests words from the file, open files and the symbol index (⌃Space to ask).
  Encodings such as GB18030 and Big5 are supported. Click the language in the status bar to switch it; type in the
  menu to filter. On save, Grove can run formatters like gofmt and prettier and checks like go vet and eslint. A file
  replaced in the preview tab reopens where you left it.
- **Git**: stage by hunk or by line; click into an unstaged diff and type (⌘S writes the file back, ⌘F8 / ⇧⌘F8 jump
  between changes); the collapsed-lines bars say which function or section the changes below are in; ⌥Z soft-wraps a diff;
  resolve conflicts in the editor; and view a commit graph for one repo or the history of all repos merged by time.
  Merge, rebase (including interactive rebase), cherry-pick, stash, worktree and submodule operations are all
  available in the UI. Each repo's header in the Git panel has its own Pull and Push buttons and shows ahead / behind
  commit counts. In a repo with tens of thousands of files or commits, "Optimize Repository…" in the Git menu makes refreshing
  and the history faster by writing Git's own caches; it changes no files, commits or settings.
  In each repo the commit box sits at the top. Normally it is a single input line; the Commit button (a paper plane,
  whose tooltip says how many files it will commit) appears once you have typed a message. With nothing staged it
  commits all changes, untracked files included, and its ▾ holds Commit and Push, Amend last commit and Undo Last
  Commit. Change rows show the same file icon as the file tree, with M / A / D at the end of the row; when space runs
  out the path shrinks first. Untracked files share the "Changes" group with unstaged changes, and group buttons
  appear on hover. Worktrees and stashes are hidden by default: turn on "Show worktrees in the Git panel" / "Show
  stashes in the Git panel" under Settings → Git (Stash and Pop Stash work either way).
  With worktrees shown, each worktree is an agent's desk: one row in the Git panel with a single status mark (waiting
  for you, running, stopped with uncommitted changes, ready to merge, has changes, idle, merged). Expand it to see what
  it adds over the main branch, including what isn't committed yet, review it file by file (⌥J / ⌥K), or merge it into main. A collapsed worktree group shows the most urgent mark on the right of its header.
  The "Needs you" bar at the top of the sidebar lists worktrees across all repos that are waiting for you, have
  uncommitted changes from an agent that stopped, or are ready to merge, and previous / next jump between them. The left of the status bar sums up every repo (how many have changes,
  how many need a push, which one is mid-merge); click it to open the Git panel.
  Git actions that are greyed out say why ("Push (in sync with origin)", "Remove Worktree (the main worktree can't be
  removed)"), and button tooltips show the git command they run.
  The commit history in the right panel shows one commit per line, grouped into Today / Yesterday / This week / Last
  week / This month / earlier months (the group header sticks to the top while scrolling). Clicking a commit expands
  it in place, VS Code style, showing the full title, author, time, branches, message body and changed files indented
  below it; click it again to collapse it, and several commits can stay open at once. Commits a coding agent (Claude, Codex, Copilot…) co-authored through Co-Authored-By show its name there,
  and the filter button in the panel header (All branches, Agent commits only) can narrow the list to just those
  commits. In a narrow panel each row
  keeps room for the title: the time shows only the weekday in This week / Last week, branch labels show the last part
  of the name, and long folder paths of the expanded commit drop their middle (`.agents/…/app-foo`).
  Hovering (or selecting with the keyboard) a changed file shows Open File, Discard Changes and Stage / Unstage
  buttons; with the list focused, Space stages / unstages and ⌘⌫ discards, acting on all selected rows.
- **Terminals**: built on Ghostty's libghostty-vt. Each repo has its own set of terminals, with split panes. Layout
  and output are saved when you close the window. When an agent such as claude or codex runs in a terminal, its tab
  shows whether it is waiting for you (an amber dot: it worked for a while and stopped, rang the bell or sent a
  notification; gone once you switch in) or running (a spinner). When the window isn't in front you also get a macOS
  notification; click it to go to that terminal, or turn it off in Settings → Terminal. More agent commands can be
  added in Settings.
- **Search and navigation**: search and replace across repos. ⌘P finds files, ⇧⌘P opens the Command Palette and ⌘T
  jumps to a symbol; ⇧⌘[ / ⇧⌘] switch to the previous / next tab, and ⌃Tab goes back to the last used tab.
- **Language servers** (optional, off by default): turn on `gopls` (Go), `typescript-language-server` (TypeScript /
  JavaScript), `clangd` (C, C++, Objective-C), `rust-analyzer` (Rust), `ty` (Python) or `ruff` (Python linting) under
  Settings → Language Servers, or add a custom server for other file extensions with Add Language Server…; each row
  expands to show its command, state and processes. `ruff` runs alongside `ty` (or a custom server for `.py`) on the
  same Python files: both get the file, the Problems panel lists both servers' diagnostics labeled by server, Code
  Actions (⌘.) merges their fixes, and the status bar shows "ty, ruff". Go to Definition, hover, completions, Find References (⇧F12)
  and the outline then ask the server first (falling back to the name-based lookup when it's missing, starting or
  slow), and its diagnostics show in the Problems panel. Completions put the server's items first, with their kind,
  type and documentation; accepting one can add the import too, in one undo step. Typing `(` or `,` in a call, or ⇧⌘Space,
  shows Signature Help with the current parameter highlighted. ⌘T adds the server's symbols, references are listed with
  "N references · gopls", and files changed on disk (a branch switch, `git pull`) are passed on to the server. One
  process serves every repo (clangd and custom servers run one per repo); a definition outside the workspace opens
  read-only. The status bar shows the server for
  the current file, with a spinner while it's loading, and Restart, Stop and its log in its menu. Rename Symbol (F2)
  and Code Actions (⌘.) ask the server for edits, also from the editor's context menu: an edit that touches only one
  open file is applied in the editor (⌘Z undoes it), anything wider opens a refactor preview that lists every changed
  file by repo with its diff, and nothing changes until you click Apply. Open files change in the editor without being saved; other
  files are written to disk, kept in local history and restored by "Undo Last Replace or Refactor". Entering `lsp` as a
  language's formatter under Settings → Formatting lets the server format it. Grove doesn't install servers.
- **Who changed what, and when**: the end of the line with the caret and the status bar show its author and time
  (hover or click for the commit), ⌃⌘B shows them for every line, and View File History lists a file's commits and saved versions by time.
- **Local history**: every save keeps a snapshot, so you can recover content you changed or deleted by mistake.
- **Other**: English and Chinese UI, light and dark themes, and customizable shortcuts. The UI is in English by
  default; choose Chinese under Settings → Language → Interface language (installs from before English became the
  default keep Chinese).

## Installing

Requires a Mac with Apple Silicon running macOS 13 or later. Run this in Terminal:

```bash
curl -fsSL https://github.com/lemoeade/grove/releases/latest/download/install.sh | sh
```

It downloads the latest version, verifies its signature, installs it in the Applications folder (or `~/Applications`
if you can't write there) and opens it. To uninstall:
`curl -fsSL https://github.com/lemoeade/grove/releases/latest/download/install.sh | sh -s -- --uninstall` (your settings
and data are kept).

You can also download the DMG from [Releases](https://github.com/lemoeade/grove/releases/latest) and drag Grove into
Applications. Grove isn't notarized by Apple yet, so macOS blocks it the first time you open it: go to System Settings →
Privacy & Security and click "Open Anyway" at the bottom of the page, or run
`xattr -dr com.apple.quarantine /Applications/Grove.app` in Terminal. You only need to do this once.

Once installed, Grove checks for updates once a day and, when a new version is out, shows what changed and lets you
decide whether to install it. Use Grove → Check for Updates… to check right away. Settings → Update turns automatic
checks off, or automatic download and install on.

### Linux and Windows (preview)

Each release also has builds for Linux and Windows on x86-64. They are previews: Grove is made and tested on macOS, so
expect rough edges, and please report what breaks.

- **Linux** needs GTK 3 and WebKitGTK. The `install.sh` command above installs Grove in `~/.local`, where it updates
  itself; the `.deb` and `.rpm` packages on the [Releases](https://github.com/lemoeade/grove/releases/latest) page
  install it in `/opt/grove` instead.
- **Windows**: run `grove-setup-<version>-amd64.exe` from the Releases page, or this in PowerShell:
  `irm https://github.com/lemoeade/grove/releases/latest/download/install.ps1 | iex`. The installer isn't signed yet,
  so SmartScreen warns the first time (More info → Run anyway).

## Building

You can also build Grove yourself:

```bash
git clone https://github.com/lemoeade/grove.git
cd grove
GOTOOLCHAIN=auto go tool mygo build -skip-dmg -skip-notarize -sign -
open build/darwin-arm64/Grove.app
```

mygo is declared in `go.mod` and doesn't need a separate installation. If your Go is older than required,
`GOTOOLCHAIN=auto` downloads the right version. See [docs/release.md](docs/release.md) for the release workflow,
auto-updates, signing and DMG packaging.

## Usage

Press ⌘O to open a folder or a `.code-workspace` file, or run `open -a Grove <path>` from the command line.
⌘1–9 jumps to the repo with that number, ⌘J shows or hides the terminal, and ⇧⌘J maximizes the bottom panel over the
editor area (press it again, or double-click the blank part of the panel's header, to restore).
See [docs/shortcuts.md](docs/shortcuts.md) for the full shortcut list.

Settings and sessions are saved in `~/Library/Application Support/Grove/`, logs in `~/Library/Logs/Grove/`.

## Known limitations

- Language servers are off by default and Grove never installs them. The built-ins were checked against the real
  servers (gopls 0.21.1, Apple clangd 21, typescript-language-server 6.1.0 with TypeScript 6.0.3, rust-analyzer 1.90.0,
  ty 0.0.112, ruff 0.17.6). A server runs with the repository's files and config: `typescript-language-server` runs the
  TypeScript in the first repository's `node_modules` (code from the repository), `rust-analyzer` runs cargo, and a
  repository's `rust-toolchain.toml` can make rustup run a program it chooses; a custom server runs its command as
  written. Turn them on only for repositories you trust. `typescript-language-server` needs TypeScript 6 or earlier (TypeScript 7 has no
  `tsserver.js`), and its workspace symbols only search the project of the most recently opened file. `ty` doesn't
  format: Python formatting uses the ruff command line (Settings → Formatting), or `ruff server` when it is on and the
  setting says `lsp`. `ruff` is an additional server: it only adds diagnostics, Code Actions and formatting, while hover,
  Go to Definition, completions, rename and the rest still come from `ty` (ruff's own hover on `noqa` codes isn't
  shown); while it serves a file, the built-in `ruff check` linter doesn't run for that file (a linter command you set
  yourself still does), and while `ty` is on it leaves syntax errors to `ty`. Only built-ins can be additional servers. clangd has no background
  index, so its Find References and rename only see open files; rust-analyzer's rename can miss uses inside macro calls
  such as `println!`, which the refactor preview shows. Custom servers come only from your own settings, never from a
  workspace file or a repository. Without a server, lookups work by name (outline, symbol index and text search),
  without understanding types or scopes, so identically named symbols get mixed together. Rename Symbol, Code Actions
  and `lsp` formatting need a server. Edits that create, rename or delete files are refused, server commands run only
  from a short allow-list (none for `gopls` or custom servers), and there is no range or on-type formatting.
- Made and tested for macOS on Apple Silicon; the Linux and Windows builds are previews. No plugin system.

## Development

```bash
GOTOOLCHAIN=auto go vet ./...
GOTOOLCHAIN=auto go test ./...
```

UI tests render in memory without opening a window; tests that write only use temporary repos. Read
[AGENTS.md](AGENTS.md) before changing code. Other documentation is in [docs/](docs/), and version changes are listed in
[CHANGELOG.md](CHANGELOG.md).

## Thanks

[mygo](https://github.com/egoist/mygo), egoist's [godiff](https://github.com/egoist/godiff) and
[kero](https://github.com/egoist/kero), libghostty-vt from [Ghostty](https://ghostty.org),
[JetBrains Mono](https://www.jetbrains.com/lp/mono/), [Mermaid](https://mermaid.js.org)
and [MathJax](https://www.mathjax.org). Other third-party components and their licenses are in
[resources/licenses/](resources/licenses/).

## License

[MIT](LICENSE)
