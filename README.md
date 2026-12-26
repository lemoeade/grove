# Grove

English · [中文](README.zh-CN.md)

Grove is a native code editor for macOS that opens all your repos in one window. Write code, search and jump across every
repo, and commit without leaving the editor. The file tree and Git panel always show every repo in your workspace, and
commit history and terminals are a shortcut away.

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

### Workspace and file tree

- Open a `.code-workspace` file or a folder, and save the repositories in the list as a `.code-workspace` file, with multiple
  windows and recent workspaces on the Dock icon menu.
- Grove first opens with just the sidebar and the editor. `⌥⌘B` opens the history panel, `⌘J` the terminals, and each
  workspace keeps the layout you leave it in.
- With no tabs open, the editor area shows a keyboard-navigable start page (`↑↓ ⏎`): Quick Open, Search and New File with
  their shortcuts, recently opened files, and changed files across all repos. A window without a workspace lists your
  recent workspaces instead, and so does Quick Open (`⌘P`) there; `⌘⏎` opens one in a new window.
- Multi-select and drag files across repos in the file tree, undo the last file operation (`⌘Z`), and press `Space` to
  peek with macOS Quick Look (images and PDFs included).

### Editor, Markdown and search

- Made for typing: `⌥←` / `⌥→` stop at words, also in Chinese, `⌃⌥←` / `⌃⌥→` at the parts of a name. Return continues comments
  and Markdown lists, `>` closes a tag, and a pasted block fits the indentation at the caret; one `⌘Z` takes back only what was
  added. `⌘C` / `⌘X` without a selection take the whole line, and selected text can be dragged.
- Several carets with `⌥`-click, `⌥⇧`-drag for a block, or `⌘D` for the next occurrence. **Go to Last Edit Location** in the Go
  menu returns to where you last changed something.
- Drag tabs to an edge (or press `⌘\` / `⌥⌘\`) to split the editor area, and `⌃⌘\` to open a mirror tab of the same
  file. Replaced preview tabs reopen where you left off.
- A project's `.editorconfig` sets indentation, trailing whitespace, the final newline and line endings.
- One box for everything: `⌘P` finds files, commands and repositories by name, in English or Chinese. Git commands say
  which repo and branch they act on, and a command that changes something is never preselected, so Return can't push by
  accident. `⇧⌘P` lists commands and settings only, the ones you used last first. `:` and `@` show the line or symbol in the
  editor while you choose, and `?` lists every way to search.
- Search and replace across all repos (`⇧⌘F` / `⇧⌘H`) or in one file (`⌘F` / `⌥⌘F`), with match case, whole word,
  regular expressions and a replacement that can keep the case. Results are marked in the open file, `F4` / `⇧F4` step
  through them from the editor, and a replace can be previewed file by file and undone. Use `⌘T` for workspace symbols, `⇧⌘[` / `⇧⌘]` for adjacent tabs,
  and `⌃Tab` for the previously used tab.
- Includes an outline, sticky scroll, snippets, automatic indentation matching ("Match the file"), legacy encodings
  (GB18030, Big5, Shift-JIS, EUC-KR, UTF-16…), a filterable language switcher in the status bar, and formatters (`gofmt`,
  `prettier`, or `lsp`) and check commands (`go vet`, `eslint`, `ruff`) on save.
- **Name-based navigation** (works with no language server): `⌘`-click or `F12` goes to a definition across all repos,
  hovering shows its declaration and comment, `⇧F12` lists references in the sidebar next to your search, and typing
  suggests words from open files and the symbol index (`⌃Space` to trigger).
- **Markdown preview** (`⇧⌘V` keeps your place both ways; `⌥⇧⌘V` for a synced side-by-side preview with caret tracking,
  double-click back to source, heading `🔗` link copy and optional lock): renders Mermaid diagrams, vector MathJax
  formulas, front matter, emoji shortcodes (`:tada:`), remote badges, and styled HTML (`<style>` / `style=` grid, flex,
  tables, `<details>`, `<picture>`).

### Language servers (optional)

- Off by default under **Settings → Language Servers** (Grove never installs servers). Built-in support covers `gopls`
  (Go), `typescript-language-server` (TypeScript / JavaScript), `clangd` (C, C++, Objective-C), `rust-analyzer` (Rust),
  `ty` (Python) and `ruff` (Python linting), plus **Add Language Server…** for custom servers by file extension.
- `ruff` runs as an additional server alongside `ty` (or a custom Python server): both stay synced, the Problems panel
  lists diagnostics labeled by server, `⌘.` Code Actions merges fixes from both, and the status bar shows `"ty, ruff"`.
- When ready, language servers answer Go to Definition, hover, completions (with kind, type, docs and auto-imports in
  one undo step), Signature Help (`⇧⌘Space`, or typing `(` / `,`; `↑` / `↓` switch overloads), outline, `⌘T` workspace
  symbols and Find References (`⇧F12`, with the definition marked), falling back to name-based lookup when off, starting
  or slow. **Go to Implementation** (`⌘F12`) and **Go to Type Definition** need a server, and hovering a problem offers
  **Quick Fix…**. Definitions outside the workspace open read-only; files changed on disk (branch switch, `git pull`) are
  forwarded to the server.
- **Rename Symbol** (`F2`) opens a box right under the name, **Code Actions** (`⌘.`) a menu at the caret (type to filter
  it). Both apply single-file edits directly in the open editor (`⌘Z` to undo) and open a multi-repo **refactor
  preview** for wider changes — nothing changes until you click **Apply**, and a rename can be recalculated there when
  files changed in the meantime. Open files update in the editor without saving; other files are written atomically to
  disk, recorded in local history and restorable via **Undo Last Replace or Refactor…**. Setting a language's formatter to
  `lsp` under Settings → Format & Lint formats through its server.
- One shared server process serves every repo (`clangd` and custom servers run one process per repo). The status bar
  shows the active server, loading progress, and a menu to restart, stop or view its log.

### Git review and staging

- Every repo appears in the Git panel; Pull and Push buttons with the number of commits show up on the ones that have
  something to pull or push (with a single repo, only in the title bar). The status bar has a summary across all repos
  (click to open the Git panel) and names the Git command that is running, with its queue and a button to cancel it.
  Untracked files share the "Changes" group with unstaged changes.
- **Editable diffs**: click into the right side of an unstaged, untracked or conflicted diff and type directly (`⌘S`
  saves, `J` / `K` or `⌘F8` / `⇧⌘F8` go from change to change and on to the next file, `⌥Z` toggles soft wrap,
  collapsed-lines bars show the enclosing function). A diff that has no room for two columns is shown unified until you
  pick a layout (`⌃⌘L`). Stage, unstage or discard by hunk or by selected lines (`⌘K ⌥⌘S`, `⌘K ⌘N`, `⌘K ⌘R`), or act
  on selected change rows from the keyboard (`Space` stages / unstages, `⌘⌫` discards).
- **Commit box**: sits at the top of each repo as a single input line; once you type a message, the Commit button shows
  how many files it will commit (when nothing is staged, it commits all changes including untracked files), with `▾` for
  Commit and Push, Amend Last Commit and Undo Last Commit.
- **Stash** (Git menu) takes a message and leaves out new files if you like. Select files in the Git panel and right-click
  to stash only those. Pop Stash asks which one when there are several, and dropping one can be undone right away.
- Resolve merge conflicts in the editor: while a merge or rebase is stopped, one button at the top of the repo, and in the
  tab you are working in, always does the next step (open the file, next conflict, mark as resolved, continue). Conflicts
  name the branch each side comes from, images and deleted files included. After rewriting commits you had pushed, Force
  Push is offered where Pull and Push were, and asks first. Run merge, rebase (including interactive rebase),
  cherry-pick, worktree and submodule operations from the UI. Worktrees and stashes are listed below the changes in the Git
  panel once you turn them on, in the View menu or under Settings → Git (Stash and Pop Stash work either way).
- In large repos with tens of thousands of files or commits, **Optimize Repository…** (Git menu) writes Git's commit
  graph and untracked cache to speed up status and history without changing files, commits or settings.
- Disabled Git actions explain why in their tooltips, and button tooltips show the `git` command they run.

### Commit history, blame and local history

- The right panel shows a commit graph for the current repo or an **All Repositories** timeline merged by time, grouped
  into sticky date sections (Today, Yesterday, This week, Last week, This month, earlier months).
- Click a commit to expand it inline (several can stay open at once) for its full message, metadata and changed files.
  Commits co-authored by coding agents via `Co-Authored-By` show the agent name. The **Display** menu in the header has
  **Agent Commits Only**, **All Branches** and the graph.
- Rest the pointer on a commit for its full title, author, time and branches. `⌘F` in the panel, or **Search History** in the
  Go menu, finds commits by message, author or hash. Older commits load as you scroll.
- **Blame**: the end of the caret line shows the line's author and time (hover for the commit card, click to locate it in
  history), the status bar does too if you turn that on, and `⌃⌘B` opens the full blame column.
- **Unsaved changes** survive quitting, switching workspaces and crashes: they are back in their tabs next time, still unsaved.
- **Local history**: every save keeps a snapshot. **View File History** interleaves a file's Git commits and saved
  snapshots by time, and deleted files can be recovered from the Command Palette.

### Terminals

- Built on Ghostty's `libghostty-vt`. Each repo has its own terminal tabs with split panes, `⌘`-click file and URL
  links, and saved layout and scrollback when the window closes. Right-click a pane to copy, paste, find, split, open
  its output in a tab or close it.
- A tab is named after the command running in it, unless you name it yourself. When a shell ends with an error, its output
  stays, with **Restart** and **Close** below it.
- The bottom panel holds Problems, Output and the terminals. **Bottom Panel on the Right** in its **More** menu puts it
  beside the editor.
- An optional background process (`termd`, under Settings → Terminal) keeps terminal shells running after you close the
  window and reattaches when you reopen the workspace.

### Worktrees and coding agents

- With worktrees shown in the Git panel, each linked worktree has a row with its state (running, to review, ready to
  merge, has changes, idle, merged, folder gone). New worktrees can start from remote branches too.
- Expand a worktree to see everything it adds over the main branch — committed and uncommitted changes together — review
  it file by file (`⌥J` / `⌥K`), or merge it into main.
- Terminal tabs running agents such as `claude` or `codex` (more commands can be added in Settings) say “Running” in gray
  while the agent is working, also for agents that kept running in the background while Grove was closed.

### Appearance and language

- English (default) and Chinese UI (Settings → Language → Interface language; installs from before English became the
  default keep Chinese).
- Light and dark themes, UI zoom (`⌘=` / `⌘-` / `⌘0`), and customizable
  shortcuts (Settings → Shortcuts).
- Settings are searchable, mark what you changed, and restore one setting at a time; restoring or importing all of them can
  be undone. They can also be edited as JSON.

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

Press `⌘O` to open a folder, or choose File → Open Workspace File… for a `.code-workspace` file. **Install “grove” Command**
in the app menu puts `grove` on your `PATH`: `grove .` opens a folder, `grove main.go:12:5` a file at a line and
column in the window that has its repository, `grove --diff a b` compares two files, and `… | grove -` opens what another command prints.
To write commit messages in Grove, run `git config --global core.editor "grove --wait"`. `open -a Grove <path>` works without installing anything.
`⌘1–9` jumps to the repo with that number, `` ⌃` `` shows the terminal and hides it again, `⌘J` shows or hides the bottom panel, and `⇧⌘J` maximizes the bottom panel over
the editor area (press it again, or double-click the blank part of the panel's header, to restore).
See [docs/shortcuts.md](docs/shortcuts.md) for the full shortcut list.

Settings and sessions are saved in `~/Library/Application Support/Grove/`, logs in `~/Library/Logs/Grove/`.

## Known limitations

- **Language server trust**: servers run against repository files and configuration — `typescript-language-server`
  executes `node_modules/typescript/lib/tsserver.js` from the first repository, `rust-analyzer` runs `cargo` (and an
  absolute `path` in `rust-toolchain.toml` can make `rustup` run a program chosen by the repository), and custom servers
  run their command as written. Enable language servers only for repositories you trust. Custom servers come only from
  your own settings, never from a `.code-workspace` file or a repository.
- **Per-server constraints** (verified against `gopls` 0.21.1, Apple `clangd` 21, `typescript-language-server` 6.1.0
  with TypeScript 6.0.3, `rust-analyzer` 1.90.0, `ty` 0.0.112 and `ruff` 0.17.6):
  - `typescript-language-server` requires TypeScript 6 or earlier (TypeScript 7 has no `tsserver.js`), and its workspace
    symbols search only the project of the most recently opened file.
  - `clangd` runs without a background index, so Find References and Rename Symbol only see open files.
  - `rust-analyzer` rename can miss uses inside macro calls such as `println!` (visible in the refactor preview).
  - `ty` doesn't format; Python formatting uses the `ruff` command line or `ruff server` when `lsp` is set. `ruff` is
    an additional server (only built-ins can be additional): it adds diagnostics, Code Actions and formatting, skips the
    built-in `ruff check` linter on files it serves (user-configured linter commands still run), and leaves hover (no
    `noqa` hover), Go to Definition, completions, rename and (while `ty` is on) syntax errors to `ty`.
- **Server edit boundaries**: edits that create, rename or delete files are refused; server commands run only from a
  short allow-list (none for `gopls`, `rust-analyzer`, `ty`, `ruff` or custom servers); there is no range or on-type
  formatting.
- **Without a language server**: navigation and completion work by name without understanding types or scopes, so
  identically named symbols mix together. Rename Symbol, Code Actions and `lsp` formatting require a language server; press
  their shortcut without one and Grove says which it needs, with a button to enable it.
- **Platform and plugins**: designed and tested for macOS on Apple Silicon (macOS 13+); Linux and Windows builds are
  previews. No plugin system.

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
