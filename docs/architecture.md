# Architecture

This is an overview of how Grove is structured: its layers, how they depend on each other, what each package is responsible
for, and the conventions to follow when changing code. Details of each subsystem live in topic files under
[`docs/architecture/`](architecture/); see [Subsystems](#subsystems) below. What changed in each release is recorded in
[`CHANGELOG.md`](../CHANGELOG.md) at the repository root.

## Layers

```
cmd/workbench ─► internal/ui ─► internal/app ─► logic packages internal/{repo, git, files, docs, workspace, search, globs,
(three windows,     (builds      (state machine,     fuzzy, watch, graph, outline, history, askpass, termd,
 single instance,    widgets,     command registry,  tasks, snippets, render, fonts, highlight,
                                                     textenc, langserver, lsp}
 logging, subcommand draws,       UI interaction     (build no widgets; docs, render, etc. use mygo types)
 entry points,       handles      state)
 auto-update wiring) events)
      │                  ├─► widget packages internal/{ged, gmd} (do their own layout, drawing and input; gmd uses css)
      │                  └─► types and pure functions of the logic packages (no IO), internal/{mdprep, appicon}
      └─► internal/{workspace, render, fonts, askpass, termd, version, crash, appicon}, mygo's ui (wiring)
                                internal/i18n (string catalog, used by every layer)
```

Dependencies point left to right, with no cycles (Go wouldn't allow them anyway).

### `ui` and `app`

- `ui` follows `app`'s state and calls its methods and commands; `app` does not import `ui`.
- Besides the widget packages (`ged`, `gmd`) and `uikit`, `ui` also imports `docs`, `git`, `workspace`, `files`,
  `search`, `outline`, `render`, `snippets`, `highlight`, `history`, `askpass`, `fonts`, `version`, `appicon`, `mdprep`,
  `lsp`, `langserver`, `shellrun`, `text` and `textenc` directly, but only for types, constants and pure functions
  (`git.Change`, the allowed values of `workspace.Settings`, `files.JoinPath`, the prompt kinds in `askpass`, ...).
  Reading and writing files and running git always go through `app` (there is no `exec` in `ui`, and its only `os.*`
  calls look at whether a Markdown link's target exists and shorten its path with `~`).
- The boundary between them is not "logic vs. UI" but "who builds widgets":
  - `app` builds no widgets, draws nothing and never touches `wui.Context`: window shortcuts are a list (`WindowKeys`) that
    `ui` registers, and hover / Signature Help tips carry data (`docs.Tip.Body`: `app.HoverTip`, `app.SigTip`) that `ui`
    renders.
  - The bridge from `app`'s plain state to signals (`uikit.Pulse`) and UI interaction helpers that know nothing of Grove
    live in `internal/uikit`, owned by `ui` and tested headless.
  - Shortcut labels (`⇧⌘P`, `Cmd+Shift+P`) come from the leaf package `internal/keys`, used by `app`'s command registry.
  - Still in `app`: the drop-target geometry for dragging tabs between editor groups (`DropSide` / `DropRect` in `groups.go`).
  - What `ui` reports about its widgets goes through methods (`HoverGitRow`, `NoteTreeFocus`, `NoteTreeDrag`, ...; see
    [app.md](architecture/app.md#frame-phases)), and what only `ui` reads stays in `ui`.
  - That is why `app` also imports mygo's `ui`, but only for key / modifier types and plain data (key sets, `Font`,
    decoded images); lists, inputs and scroll positions are `ui`'s, `app` asks for scrolls through list requests
    (`ListDo`), and widgets bind to app state only through binding accessors (`app/bind.go`).
- A view function takes the state it reads (`*workspace.Settings`, a module's state, `[]*app.Repo`, ui's own `*wsView`),
  module facades directly (`app.EdMod`, `app.WinMod`, `app.GitMod`, ...), and either callbacks or small interfaces
  (`internal/ui/acts.go` for common ones, at most eight methods each) for what's left on `*app.App`. The functions of one panel are methods of a
  struct holding what they share (`gitPanel`, `fileTree`, …). Only composition
  functions (whole panels, the root view, Settings) take `*app.App`. `internal/arch` checks this
  (`ui/narrowable-app-funcs` = 0, `ui/app-param-funcs` = 10); see [The UI layer](architecture/ui.md).

### Logic packages and widget packages

- The logic packages depend on each other only a little: `search` uses `files` / `git` / `globs` / `textenc`; `docs`
  uses `files` / `git` / `highlight` / `linediff` / `outline` / `text` / `textenc`; `files` uses `fuzzy` / `git`;
  `watch` uses `git`; `mdprep` uses `emoji`; `termd` and `askpass` use `peer`; `tasks` uses `files` / `shellrun`;
  `workspace` uses `langserver` / `shellrun`; `lsp` uses `langserver` / `linediff` / `shellrun`. None of them depend on
  `app` or `ui`.
- Shared pieces live in leaf packages so that peers don't import each other: `textenc` (encoding detection, decoding and
  encoding back) is used by both `docs` and `search`, so `search` doesn't import `docs`; `langserver` (the names of the
  built-in language servers and the rules for custom ones, standard library only) is used by `workspace` to clean settings
  and by `lsp` to build `Spec`s, so `workspace` doesn't import `lsp`. `internal/arch` counts these layering inversions and
  keeps them at zero.
- Any logic package may depend on the `i18n` leaf (user-facing messages such as git errors and encoding names are
  translated where they are produced); `i18n` imports nothing from Grove.
- "Logic package" means it builds no widgets, not that it never touches mygo:
  - `docs.Doc` holds the `text.Buffer` (Grove's buffer type in `internal/text`, wrapping mygo's), Grove's edit model and
    Grove's diff model (`docs.DiffModel`, aligned with `internal/linediff`). It imports no widget package (`ged`, `gmd`,
    mygo `ui`): widget state is hung on the tab as attachments (`docs.Ext`, see
    [editor.md](architecture/editor.md#per-tab-view-state)), and `app` reaches the views through the `Finder` /
    `EditorView` / `DiffView` interfaces;
  - `highlight` wraps mygo's language definitions (adds Vue, retunes Python);
  - `render` uses an invisible `mygo.WebView`;
  - `watch` wraps `mygo.WatchFiles`;
  - `termd` uses mygo's terminal plugin;
  - `fonts` registers fonts;
  - `outline` uses mygo's Markdown parser.
- The widget packages `ged` (editor and Diff) and `gmd` (Markdown preview) use only mygo's public text layout, drawing
  and input APIs and do their own layout, drawing and input handling. They know nothing of Grove's theme and import
  neither `app` nor `ui`. Styles are passed in by `ui`, which also keeps their state (ui's per-tab `edView` and the
  Markdown preview's attachment). `gmd` uses `css`, and `css` depends on no other package.

### `cmd/workbench`

Besides `app` / `ui`, it uses directly:

- `askpass` and `termd`: the same executable is also the entry point for these two subcommands;
- `render`: `render.Register` in `main.go` registers the WebView backend;
- `workspace`: callbacks from the settings window, materials;
- `fonts`, `crash` (logging), `version`, `appicon` (the icon in the update window);
- mygo's `ui` (`wui.View` mounts the UI of the three windows) and the updater plugin `plugins/updater` (see
  [auto-update in app.md](architecture/app.md#auto-update)).

### Threads and state

- `app.App` holds all the state of one window: `*Window` (survives a workspace switch) and `*Workspace` (replaced by
  one). The UI rereads that state whenever it may have changed (a beat, see
  [ui.md](architecture/ui.md#when-a-beat-happens)) and changes it only through commands (`a.Exec(id)`) or methods. Each
  module's methods hang on its facade (`a.Ed()`, `a.Term()`, `a.Win()`, ...); `App` itself keeps 63 (the accessors and
  the composition core: commands, confirmations, frame phases, saving state).
- Background work starts through `internal/core` (`core.Go` / `core.Do` / `core.GoLatest` for work that reports back
  once, `core.Spawn` for loops, work that reports back several times, fire-and-forget helpers and workers feeding a
  parent goroutine; each remaining `Spawn` that reports back says why next to it); `app` has no bare `go` statement
  (`TestRatchet` counts them). The scope says what the result belongs to: `repoScope(a, r)` (dropped once the
  repository is removed), `wsScope(a)` (dropped after a workspace switch or window close) or `keepScope(a)` (never
  dropped: confirmed write operations and their logs, connections a stale result must still close, process-wide caches).
- Background goroutines never touch `App`; they hand results to `a.W.Update(func())`, which applies them on the main thread.
  Grab `up := a.W.Update` before starting: switching workspaces (`switchTo`) swaps `a.Ws`, so on the way back you must also
  check that the original repository and document still exist: capture `wsScope(a)` / `repoScope(a, r)` and check `Alive()`
  (or let `core.Go` drop the result), and for documents check `d.Gen.Is(gen)`. "Only the last request counts" is a
  `core.Latest` field, never a hand-rolled `int` counter (`gen-fields` in `TestRatchet`).
- To give the keyboard to a particular widget, `app` files one focus request (`RequestFocus(target)`); the UI function
  that builds that widget takes it (`takeFocus`, which asks `TakeFocus(target)`) and focuses the element. Modals are
  items on the window's dialog stack (`ShowDialog` / `Dismiss`).
- State changes that must reach state.json call `MarkDirty`, which queues one `Flush` on the main loop however many times it is
  called before then; window close, workspace switch and quit flush directly.
- Inside `app`, each feature is a module: a group of files (or, for problems and the language features, a package under
  `internal/app/`) listed in `internal/arch/modules.go` with one state struct on
  `Workspace` and/or an attachment on each repository (`Workspace.Term`, `PanelOf(r)`, …) that only its own files touch; the rest of `app` goes
  through its methods. Each module registers its commands from its own file, and after a repository refresh the modules'
  hooks run in a fixed order (`afterRefresh` in `watch.go`).

For details (what is in `Window` and `Workspace`, modules, frame phases, dialogs, focus requests, the command registry,
multiple windows), see [App, commands and windows](architecture/app.md).

## Subsystems

| Document | Contents |
|---|---|
| [App, commands and windows](architecture/app.md) | `App` (`Window` / `Workspace`), modules, frame phases, the dialog stack, focus requests, `switchTo`; the command registry and the menus, shortcuts and palette generated from it; custom shortcuts; multiple windows, startup, closing windows and quitting, the settings and About windows, versions, auto-update |
| [The UI layer](architecture/ui.md) | How state reaches the screen (beats, reading state, when a window is rebuilt, lists), what a view function takes (state, callbacks, small consumer interfaces; composition keeps `*app.App`), ui's view state (`winState` / `wsView`), reporting back to `app`, `uikit`, why ui is one package, the source-scanning checks |
| [Workspaces, settings, sessions and the state file](architecture/state.md) | `.code-workspace` files and plain folders, `Settings`, per-workspace `Session`, the state folder, the state.json format and migrations |
| [Git](architecture/git.md) | All repositories visible at once, the Git sidebar, merged history; reads and refreshing, the write-command queue, credentials, conflicts, operations in progress, branches / tags / remotes, history, the commit graph, worktrees, submodules, interactive rebase, cloning, remote web pages, plain folders |
| [Diff and staging](architecture/staging.md) | Staging / unstaging / discarding by hunk and by line and how patches are assembled; the Diff tab drawn by ged and its headless model (`docs.DiffModel`, `internal/linediff`); the layers and view of the ged Diff, editing in place; the editor change bar (`docs.HunkTracker`) and peek card |
| [File watching and the file tree](architecture/files.md) | One watcher per repository and its two kinds of hints; the file tree model (`git ls-files`, incremental updates, lazily read ignored files, compact folders), interaction and appearance |
| [Context menus and button menus](architecture/menus.md) | Unified mygo `PopoverMenus` across every window, the thin `ui/gmenu.go` adapter (separator tidying, `whyItem`), `ged` context menu handoff, frosted glass for other overlays |
| [Editor, search and local history](architecture/editor.md) | Documents and tabs (`Doc` / shared Document, payloads, attachments), the edit model, large files, encodings, saving, formatting, outline and sticky scroll, navigation, editor groups; Grove's own editor widget `ged` (the single-pane editor used by every text tab, and the shared parts); cross-repository search and replace; local history |
| [Markdown rendering](architecture/markdown.md) | Preprocessing in `mdprep`, layout and drawing in `gmd`, cascading in `css`, emoji shortcodes, Mermaid and math (`render`), side-by-side preview and scroll sync |
| [Language servers](architecture/lsp.md) | Optional `gopls` / `typescript-language-server` / `clangd` / `rust-analyzer` / `ty` / `ruff` and custom servers added by extension in Settings, for Go to Definition, hover, diagnostics, completion, Signature Help, outline and workspace symbols, Find References, Rename Symbol, Code Actions and `lsp` formatting: the validated write path, refactor preview, undo and the `workspace/applyEdit` gate, one shared `lsp.Manager`, one process for every repository (one per repository for clangd and custom servers), `Resolve` precedence and the effective set, a primary server plus additional ones (ruff next to ty) on one file, cleanup of orphaned server processes, lifecycle, incremental document sync, watched files, progress, fallbacks and staleness rules, no network and no repository writes by the servers themselves, the settings page and status bar item, the fake server for tests |
| [Terminal](architecture/terminal.md) | Tabs and splits, tasks, agent status, saving scrollback, the termd background process |
| [Appearance, language and shortcuts](architecture/look.md) | Window backdrop, materials and colors, the app icon, Chinese and English, shortcut dispatch domains |

Other documents: [testing](testing.md), [releasing](release.md), [shortcut table](shortcuts.md), [terms](terms.md),
[pitfalls](mygo-pitfalls.md).

## Directories

| Directory | Responsibility |
|---|---|
| `cmd/workbench/` | Entry point. When the first argument is `askpass` / `termd` it hands off to `askpass.Main` / `termd.Main`; otherwise it parses arguments (the workspace path), moves old folders (`migrate.go`), loads fonts, wires up auto-update (`setupUpdates`), creates `app.Windows` and connects mygo's window callbacks to it (`NewWindow`, `OnClose` → `CanClose`, `OnClosed` → `Closed`, `OnFocus`, `OnBeforeQuit` → `RequestQuit`); also the single-instance lock and `deliver`, logs and crash logs, the settings and About windows, and the `WORKBENCH_*` environment variables |
| `internal/app/` | The state machine: workspaces and repositories, panel visibility, editor groups and tabs, the file tree, the Git sidebar, history, search, terminals, the git write-command queue, dialog state, the command registry and the menu bar generated from it, reading and writing state.json, the window registry, auto-update hooks (`updates.go`), and drag-and-drop geometry (see above). One `App` per window |
| `internal/repo/` | The repository domain model behind `app.Repo` (an alias): what was read (status, branches, tags, extra, tasks), worktrees (list, lazily computed info, nested worktrees, per-worktree watchers), the git write-command queue (`Op`, `OpQueue`), background bookkeeping (ctx, watcher, refresh reasons, file-tree hints), and per-repository attachments for `app`'s modules (`ExtKey[T]`, `Ext`, `ExtIf`). Data and methods that only look at data; reading, running the queue and watching stay in `app`. Imports neither `app`, `ui` nor mygo's ui |
| `internal/uikit/` | UI interaction helpers owned by `ui`: the bridge from `app` state to signals (`Pulse`) and the sidebar scroll-wheel steps (`SideScroll`) |
| `internal/keys/` | Shortcut labels: `Label` (`⇧⌘P`), `Accel` (`Cmd+Shift+P`, for the menu bar), `Name` (one key). Leaf package used by `app` |
| `internal/app/problems/` | The problems module, moved out of `app` into its own package: check commands (default and configured linters, running them, parsing `path:line:col: message`), language-server diagnostics (`FromLSP`, per-server sets, merging with check-command problems) and the Problems panel's state (`State`). It imports neither `app` nor `ui`; what it needs from the window comes through `problems.Host`, which `app/probhost.go` implements. See [app.md](architecture/app.md#modules-as-subpackages) |
| `internal/app/langclient/` | The language features of the editor, moved out of `app` into their own package: completion, hover, Go to Definition, Find References, Rename Symbol, Code Actions, formatting, Signature Help, symbols and snippets, asking a language server first and falling back to what works without one (names, words, external commands). It imports neither `app` nor `ui`; what it needs from the window comes through `langclient.Host`, which `app/langhost.go` implements. See [app.md](architecture/app.md#modules-as-subpackages) and [lsp.md](architecture/lsp.md) |
| `internal/shellrun/` | Runs a formatter or linter command through the login shell (`Run`: stdin, timeout, cancellation, missing command), and quotes arguments for it (`Quote`); `Off` (`"-"`) is the "turned off" command value. `SetProcGroup` / `HideConsole` set up every child process Grove starts (process group and cancellation; no console window on Windows) |
| `internal/core/` | Shared async primitives for `app`, independent of `App`: `Scope` (ctx + main-thread hop), `Go` / `Do` (background work that reports back unless its scope is cancelled), `Spawn` (long-lived loops), `Latest` / `GoLatest` (only the last request applies), `Running` (count for tests and logs) |
| `internal/ui/` | Pure UI, one file per area: `view.go` (overall layout, when a window is rebuilt), `live.go` (following `app` state: beats, `read`, `when`, `bound`, focus and list requests), `winstate.go` (ui's per-window and per-workspace view state, `winOf` / `wsOf`), `acts.go` (shared consumer interfaces), `titlebar.go`, `sidebar.go` (the sidebar's pages), `filetree.go` (the file tree; `treerow.go` its rows, `treesticky.go` the pinned ones, `treetip.go`, `treedrop.go`), `gitbar.go` (the Git panel: the list, change rows; `githeader.go` section headers and the in-progress banner, `commitbox.go`, `gitstash.go`, `worktrees.go` / `wtrows.go`), `rowparts.go` (pieces shared by the rows of the file tree, the Git panel and history), `search.go`, `outline.go`, `openeditors.go`, `tabs.go` (editor groups; `split.go`, `tabstrip.go`, `tabkind.go` what each kind of tab shows, `tabview.go` per-tab view state), `gedfile.go` / `edpopup.go` / `gedfind.go` (the editor: wiring, popups, find bar), `gedview.go` / `difftab.go` (Diffs), `mdpreview.go` and the other `md*.go` (Markdown preview), `history.go` / `histlist.go` / `graph.go` (right panel), `bottom.go` (terminal / output / problems), `statusbar.go` / `statusdoc.go` (status bar; the latter holds the items for the current tab and the language / indentation / line ending / encoding menus), `palette.go`, `dialogs.go` / `dialogframe.go`, `menus.go` / `gmenu.go` (context menus and their adapter), `settings.go` / `about.go` (the two small windows), `widgets.go` / `icons.go` / `fileicons.go` / `accent.go` / `look.go` / `frost.go` |
| `internal/workspace/` | `.code-workspace` parsing, the state.json schema and migration of old formats, `Settings` and its schema of single-value settings (`settings_schema.go`) and table edits (`settings_edit.go`), `Session` (per-workspace tabs, expanded folders, terminals, layout), the `Store` shared by all windows, the JSON form of settings (`settingsjson.go`), reading `files.exclude` |
| `internal/git/` | Invoking git. Reads: status (porcelain v2), both sides of a diff, log, branches / tags / remotes, blobs, ls-files, blame, worktrees, submodules. Writes: `RunOp` (non-interactive environment, timeouts, process groups). Hunk- and line-level patches (`hunk.go`), turning remote URLs into web pages (`web.go`), explanations of common errors (`explain.go`), detecting commands that need a terminal (`interactive.go`) |
| `internal/askpass/` | Both ends of credential prompts: `Main` / `Run` handle the `Grove askpass <prompt>` child process (connect to the socket, send one line of JSON, wait for the answer); `Listen` / `Server` / `Close` handle the app side; `CleanStale` cleans up folders left over from last time; `Classify` recognizes username, password and passphrase prompts |
| `internal/files/` | The file tree model: built from `git ls-files`, or with `Walk` for plain folders; expand / collapse, filtering, change markers, lazily read ignored files, symlinks, submodule rows, compact folders, incremental `Diff` / `Apply`, empty folders |
| `internal/docs/` | Open documents: the various `Kind`s, reading and writing (encodings through `textenc`), detecting external changes, large files, historical versions, both sides of a Diff, parsing conflict blocks, cleanup on save, line diffs (`LineEdits`), interactive rebase plans, cursor info |
| `internal/ged/` | Grove's own editor widget: the Diff (side by side, unified, inline editing) and the single-pane editor for file tabs; every Diff and text tab uses it; uses only mygo's public text layout, drawing and input APIs and knows nothing of Grove's theme or `internal/ui`. See [editor.md](architecture/editor.md) |
| `internal/linediff/` | The line diff, no UI: `Align` / `AlignTrim` (git's histogram algorithm with its indent heuristic, `histogram.go`, falling back to Myers where every line repeats; ignoring leading / trailing whitespace when asked), `FoldRows` (folding unchanged runs), `Words` / `Tokens` (word-level highlighting), `Hunks`, `Unified`. ged draws with it and `docs.DiffModel` / `docs.HunkTracker` compute hunks with it when nothing is drawn |
| `internal/highlight/` | The languages Grove knows: mygo's definitions plus Vue, with Python replaced by Grove's retuned tokenizer; `LanguageFor` / `LanguageNamed` / `Languages` are the only lookups the rest of Grove uses |
| `internal/search/` | The computation behind cross-repository full-text search and replace: candidates, workers, literal / whole word / regex, globs, encodings, the regexp2 fallback in `advanced.go`, `replace.go` |
| `internal/text/` | The seam between Grove and mygo's editor data types: its own `Buffer` and `Snapshot` (`buffer.go`: a pointer to / a copy of mygo's, every method forwarded, so `app` and `ui` never call mygo's methods), its own value types whose fields `app` and `ui` read (`types.go`: `Pos`, `Selection`, `Edit`, `DiffHunk`, `Diagnostic`, `Completion`, `Inlay`, `Binding` …, laid out exactly like mygo's so the forwarding converts them without copying; a compile-time conversion check keeps the layouts in step), aliases of the rest (`Change`, `Range`, `Language`, `Token`, `Highlighter`, `Snippet`, `FilePatch`, the integer kinds `Command`, `Severity`, `TokenKind` … and their constants; generated by `gen.go`, `go generate ./internal/text`), plus wrappers for the constructors and lookups (`NewBuffer`, `LanguageFor`, `ParseSnippet`, `ParsePatch` …). `app`, `ui`, `docs`, `highlight`, `gmd` use these through `text.`; mygo's editor widgets (`View`, `State`, `DiffState`, `DiffView`) are no longer used anywhere (`internal/arch` metric `mygo-widgets` is 0); code colors are ged's own `ged.Theme`. `app` and `ui` don't import mygo's `ui/editor` package at all (`mygo-editor/uses`, gate 0) |
| `internal/textenc/` | Text encodings: `Sniff` / `Decode` / `DecodeWith` detect the encoding (UTF-8, UTF-16 with or without BOM, GB18030, Big5, Shift-JIS, EUC-KR, EUC-JP, Windows-1252, ISO-8859-1) and decode to UTF-8 (borrowing the bytes without a copy when the caller owns them); `Encode` writes back in the original encoding. Used by `docs` (reading and writing files) and `search` (searching files) |
| `internal/globs/` | Path globs (`**` crosses folders, `*` and `?` don't, `{a,b}`, case-insensitive): `Set.Match` for search include / exclude, `Set.MatchRoot` for `files.exclude`, and a `Matcher` with a folder cache |
| `internal/fuzzy/` | Fuzzy matching for Quick Open and the command palette: matches the file name first and includes folders only when that fails; consecutive, word-start and full-file-name matches score higher, and match positions are returned to the UI for highlighting |
| `internal/watch/` | File watching: one `Watcher` per repository wrapping the HintsOnly mode of `mygo.WatchFiles`, reporting two kinds of hints, "the working tree changed" and "git changed" |
| `internal/graph/` | The lane algorithm for the commit graph; pure algorithm, touches neither git nor the UI |
| `internal/outline/` | Outline: parses Markdown headings and Go (`go/parser`); other languages are recognized by per-line regexes or brace nesting; computes the pinned lines for sticky scroll (`sticky.go`) |
| `internal/history/` | Local history storage: one folder per file, containing `index.json` and content files; when snapshots are taken and how restoring works lives in `app/localhist.go` |
| `internal/termd/` | The terminal background process: frame protocol (`proto.go`), `Server`, sessions (pty + shell + headless terminal), the app-side `client.go`, a home-grown pty (`pty_unix.go`), `Spawn` |
| `internal/peer/` | `Check`: is the process at the other end of a unix socket this user's (peer credentials on macOS / Linux, the process token on Windows); used by `termd` and `askpass` |
| `internal/lsp/` | Language-server client, no UI packages: JSON-RPC framing, the protocol subset, UTF-8 / UTF-16 positions, the login environment, process spawning in its own process group, `Server` (one process and its states) and `Manager` (shared by every window, keyed by server; lazy start, idle stop, crash backoff), the built-in `Specs`, custom servers (`CustomSpec`, `Resolve`), pid records and `CleanOrphans` for servers left behind by a killed Grove, incremental `didChange`, watched-file registrations and `$/progress`, `WorkspaceEdit` parsing, rename / code actions / formatting and the `EditCommands` allow-list with the `workspace/applyEdit` gate (it never changes a file itself); `lsptest/` is the fake server for tests. See [lsp.md](architecture/lsp.md) |
| `internal/safefile/` | `OpenNoFollow` (never follows a symbolic link, never blocks on a pipe) and `Replace` (a temporary file renamed over the old one, so a crash leaves the old one whole), standard library only; used by `git`, `history`, `workspace` and `lsp`. Files the user edits are written with `files.WriteAtomic`, which also keeps owner, extended attributes and hard links |
| `internal/langserver/` | The language-server catalog, standard library only: the built-in server names (`Builtins`) and the rules for custom servers (limits, validation, errors). `workspace` uses it to clean saved settings, `lsp` to build `Spec`s; `lsp`'s tests check that its `Specs` match `Builtins` |
| `internal/tasks/` | Reads task definitions at repository roots: package.json scripts, Makefile / justfile targets, common commands for Cargo.toml / go.mod; only reads files |
| `internal/snippets/` | Code snippets: the built-in ones (embedded) plus `snippets/*.json` in the state folder; `Expand` expands a VS Code snippet body into text and tab stops, `Session` handles jumping between tab stops with Tab / ⇧Tab |
| `internal/mdprep/` | Cleanup before Markdown goes to the preview: front matter; HTML containers that span blocks (`<details>`, `<div align>`, ...) become fenced code blocks with the info string `grove-region N`, with their content recorded in `Regions`; emoji shortcodes become characters (`emoji`). Only the opening and closing lines are replaced, so line numbers don't change |
| `internal/emoji/` | GitHub's emoji shortcode table (`gemoji.txt`, from github/gemoji): turns `:tada:` and `:+1:` into emoji characters, but not inside code blocks or inline code |
| `internal/gmd/` | Grove's own Markdown preview (parsing uses mygo's parser): block and inline layout, selection and copy, code blocks, tables, images; styled HTML blocks are drawn as grid / flex / boxes from the results of `internal/css` (`htmlrender.go`) |
| `internal/css/` | CSS: parsing colors, lengths, grid tracks, declarations and style sheets; selector matching, specificity-based cascading, inheritance, `var()`, the UA style sheet; callers wrap elements as `css.Element`, and it never touches the UI |
| `internal/render/` | Rendering Mermaid diagrams and math in the Markdown preview: `Renderer` (cache, queue, one goroutine) and `Backend`; `web.go` uses an invisible `mygo.WebView` as the backend |
| `internal/fonts/` | Choosing the monospace font for the editor / terminal and registering bundled fonts; `app` also uses it when rendering Markdown, so it doesn't live in `ui` |
| `internal/i18n/` | String catalog: `T` / `Tf` / `Tn` / `List`, `zh-CN.json` (collected from code by a test), `en.json`; `Set` / `Lang` / `Locale` |
| `internal/version/` | Version numbers: `App` (compiled in via ldflags by `mygo build`; `dev` under `go run` and in tests), `Mygo()`, `Go()`, `Platform()`, `String()` |
| `internal/crash/` | The log folder: `workbench.log` (rotated at 1 MB) and crash logs |
| `internal/appicon/` | Draws the app icon with a signed distance field (a steel-blue G-shaped git branch on a light rounded square); `-update` generates `assets/icon.png`, and the About and update windows use the same drawing code |
| `internal/testutil/` | Test helpers: temporary repositories (`TempRepo` / `NewRepo` / `ThreeRepos` / `SubmoduleRepo`), the background callback queue `Queue`, waiting by pumping frames, `Budget` / `Race`, `WaitTermReady` |
| `internal/uitest/` | Driver for UI tests: `Start` builds a windowless `App` + Tester with browser / Finder / clipboard stubbed out; `Wait*` helpers; state reads and writes that tests use instead of reaching into fields (`Text` / `Select` / `Cursor` / `Selected`, `AllLoaded` / `Idle` / `Ready`, `SetSettings`, window layout such as `SetBottomBar` / `SetFullDiff`), so refactors that move fields change only this package |
| `internal/arch/` | Architecture ratchet: loads the module with `go list -export` + go/types and measures structure (fields and methods of the big structs, `go` statements in app, ui writes to app/docs fields, mygo editor uses, layering inversions, ui tests' direct field references…); `TestRatchet` fails if any metric rises above `baseline.json` (see [Architecture ratchet](#architecture-ratchet)) |
| `tools/measure/` | Scripts for measuring memory and startup time, not shipped in the app: `measure.sh`, `report.py`, `longrun.sh`, `seed/`; on the Go side there is only `TestMeasureScripts` |
| `.github/workflows/` | `ci.yml`: vet, test and build the .app on pushes to main and on PRs (`-race` runs on manual trigger or weekly); `release.yml`: on a `v*` tag, build, sign and upload the update packages to a draft Release (see [release.md](release.md)); `claude.yml`: runs the Claude Agent SDK when `@claude` is mentioned in an issue / PR comment (`.github/claude/`) |

## Architecture ratchet

`internal/arch` loads the module with go/types and measures its structure; `TestRatchet` fails when a metric rises above
`internal/arch/baseline.json`, and asks for `go test ./internal/arch -run TestRatchet -update` when one drops. Fix a rise
by changing the structure, never by hiding it from the counter. Every metric's definition is in `internal/arch/metrics.go`;
`ARCH_DEBUG=1` lists the individual hits for most of them. A metric that names a type or function the source no longer has
(it was renamed or moved and `metrics.go` / `modules.go` weren't updated) measures 0, so `TestRatchet` fails for it
instead of reporting a drop that `-update` would pin; only a metric whose baseline is already 0 may lose its subject.

Held at 0 (a new hit is a design error):

- layering: `inversions` (docs → ged / gmd / mygo ui, search → docs, workspace → lsp, uikit → app / docs / workspace / ui,
  repo → app / ui / mygo ui, app/problems and app/langclient → app / ui);
- `ui/wide-param-funcs` (a ui function with more than eight parameters: what a panel's functions share goes into the
  region's struct, see [ui.md](architecture/ui.md#what-a-view-function-takes));
- ownership: `ui/state-writes` (ui writing `app` or `repo` fields), `ui/settings-writes` (ui writing `workspace` fields: the
  Settings window reads and writes each single-value setting through its descriptor in the `workspace` settings schema
  (`settings_schema.go`, by JSON key), and the tables through named indexed `workspace.Settings` methods such as
  `SetWebHost`, `SetProfileName`, `SetFormatter`, `RemoveLinter`), `modules/cross-refs` (an `app` file touching another module's
  state), `modules/unlisted-state` (module state missing from its `State` list in `internal/arch/modules.go`, which
  `modules/cross-refs` would not see), `app/big-structs` (structs on the `App` roots or attached to a repository with more than 25 fields), `app/embeds`, `app/struct-copy`;
- module coupling: `modules/foreign-calls` (a module's code calling another module's concrete facade),
  `modules/foreign-handles` (getting or naming another module's facade outside a deps accessor),
  `modules/foreign-state-calls` (a module's code calling a method or touching a field of a type declared in another
  module's files: its state, attachments, the structs inside them and the values it hands out),
  `modules/consumer-ifaces-over-8` (consumer interfaces with more than 8 methods) and `modules/consumer-ifaces-elsewhere`
  (consumer interfaces declared outside the caller module's files): modules use each other only through small interfaces
  they declare themselves (see [app.md](architecture/app.md#modules));
- UI narrowing: `ui/narrowable-app-funcs`;
- async: `app/go-stmts` (bare `go` in `app`), `gen-fields` (hand-rolled generation counters instead of `core.Latest`);
- editor: `mygo-widgets`, `mygo-editor/text-types` (`app` / `ui` / `docs` naming a mygo editor type that `internal/text`
  aliases; `internal/text` is type-checked for this, and the metric panics if it is not), `mygo-editor/buf-calls` (calls of mygo's `editor.Buffer` methods from
  `app` / `ui`: they call `text.Buffer`), `mygo-editor/uses` (any reference from `app` / `ui` to mygo's `ui/editor` package:
  they go through `internal/text` and `ged`), `docs/st-refs`, `env-fallbacks`, `ui/useGedEditor-conds`,
  `ui/resting-calls` (every text tab draws through ged's single-pane editor; no fallback paths).
- tests: `uitest/app-field-refs` / `uitest/docs-field-refs` (ui tests reading `app` / `repo` / `docs` fields directly
  instead of through `internal/uitest` accessors or the app facades).

Ratchets that are not at their floor and may only go down (`ui/docs-writes`, ui assigning to fields of `docs` types, is
now gated at 0: ui changes a tab through named methods such as `RestoreTop`, `SeekLine`, `TakeHunkFocus`):

| Metric | Value | What it is |
|---|---|---|
| `methods/app.App` | 63 | methods on `App`: the module accessors and the composition core; module methods are on their facades (see [app.md](architecture/app.md#modules)) |
| `ui/app-param-funcs` | 10 | ui functions taking `*app.App`: the ten composition functions; views below them take module facades and state (see [ui.md](architecture/ui.md)) |
| `kind-files` | 7 | files that use `docs.Kind`: one dispatch file per package (`app/tabs.go`, `ui/tabkind.go`) and the modules that own a kind (`filecompare`, `mdside`, `searchdoc`, `settingsfile`, `termeditor`); everything else asks `Doc` or the owner (see [editor.md](architecture/editor.md#documents-and-tabs)) |
| `docs/payload-files` | 10 | files that touch a per-kind payload: `docs` itself, the module that opens each kind, and ui's rebase wizard |
| `pkg-vars-written/app` / `ui` | 1 / 1 | package variables written after init: in `app` only `System` (process-wide state is on `Process`, see [app.md](architecture/app.md#app)); in `ui` only `hooks` (the open windows' connections to `app`, see [ui.md](architecture/ui.md#how-state-reaches-the-screen)). The Settings window's drawing state is a `settingsForm` per open window (on `Process.SettingsViewSlot`), test switches are fields of `winState` |

The field counts of `App`, `Window`, `Workspace`, `Repo` (`repo.Repo` behind the alias, 17), `docs.Doc` and the three `ged.Diff` layers, the methods of
`ged.Diff`, and the package-level
variables of `app`, `app/langclient` and `ui` (all of them, and the ones written after init) are ratcheted the same way.

## Development conventions

New code must follow these conventions:

- The UI only reads state; state changes go through commands (`a.Exec(id)`) or module methods (`a.Ed().Save(d)`). Background goroutines return to
  the main thread only through `a.W.Update`; grab `up := a.W.Update` before starting (`switchTo` swaps `a.Ws`).
- New `app` state belongs to a module: add it to that module's state struct (listed in `internal/arch/modules.go`) and give
  other files methods, not fields. New `app` methods go on the owning module's facade (`func (em EdMod) …`), not on `App`; a module calls another module only
  through a consumer interface of at most 8 methods declared in its own first file (`em.term().CloseTermTab(t)`). New ui functions take the state they read and a small interface for the methods they
  call (see [ui.md](architecture/ui.md)).
- Register new actions in `app/commands.go` first; menus, shortcuts, the palette, tooltips and the shortcut docs all come from
  there. After changing keys, run `TestShortcutDoc -update`.
- Git read commands run with `GIT_OPTIONAL_LOCKS=0 LC_ALL=C`; write commands are non-interactive, have timeouts and go through the
  per-repository queue (`RunOp`).
- Write to disk or change a repository only on an explicit user action: refreshing, watching, opening and switching never write.
  File writes go only through `WriteDoc` → `diskWrite`.
- Dangerous operations (discarding changes, force pushing, hard resetting, deleting branches, and so on) are confirmed via
  `AskDanger` with a red button. Overwriting the user's configuration (restoring default settings, importing settings, resetting
  all shortcuts) or unsaved changes (restoring from local history), and anything that can't be undone, count too. The full list is
  in `app/danger_test.go`. Confirmations that act on a whole repository (discard all, force push, reset, delete branch, drop
  stash, ...) wrap their title in `a.inRepo(r, …)`, which prefixes the repository name when the workspace has more than one
  repository (`TestConfirmInRepo` counts these in the source).
- Git commands in the menu bar and command palette act on the current repository: the menu bar has no other context, so the
  current repository follows the repository last clicked (`a.UseRepo`), and the confirmation names it (previous item). Buttons and
  context menus in the Git sidebar, file tree and history act on the repository of that row and switch the current repository to it.
- The main thread never runs git or walks folders. Synchronous disk reads are limited to three cases, each reading a single file
  with a size cap:
  - hover (`app/langclient/hover.go`; files that aren't open must be within `hoverMaxFile`, 1 MB, because the editor needs the result
    immediately);
  - "Mark as Resolved" on a conflict row (counts the conflict markers on disk);
  - replace and replace preview (capped at the search file-size limit; replacing is a write the user clicked, and open files must
    have their buffers changed on the main thread).

  All other disk reads go in a background goroutine.
- Dialogs use only `dialogFrame` from `ui/dialogframe.go` and its `dlgButton` / `dlgField` / `dlgInput` and friends, so they look
  the same. A new dialog is an `XxxDialog` struct that implements `app.Dialog`, opened by an `a.OpenXxx(…)` that fills it in
  and pushes it with `a.Win().ShowDialog` (`OpenNewBranch`); the UI draws it from `a.Win().Dialogs()` and closes it with `a.Win().Dismiss`
  (see [Dialogs](architecture/app.md#dialogs)). Don't add `Open` flags or other one-off slots.
- Switches that are on by default are stored inverted in settings (`noHoverDefinition`, `noStickyScroll`, `treeNoCompact`, ...;
  the zero value is the default, and `omitempty` keeps it out of the file). These are the key names users see in the settings
  document; flipping them to positive would break users' settings files and exported JSON, so they stay. Store new default-on
  switches the same way, and give them an inverted toggle in the settings schema (`invertedField` in
  `workspace/settings_schema.go`), so the Settings window shows them as a normal switch.
- Every clickable element's label (Label) must be unique within its window, for tests and accessibility: add the repository or
  position to duplicate names, following the existing patterns (`name (repo)`, `Tab x`, `Edit x`, `Branch x`, `Location repo/path`,
  `Open …`, `Command …`; the Chinese UI uses `名（仓库）`, `标签 x`, and so on).
- All UI strings go through `i18n.T` / `Tf` / `Tn` as literals; run `TestCatalog -update` to collect them into `zh-CN.json`, then
  fill in `en.json`.
- All repositories are visible at once: don't add a "current repository + switcher" style list.
- Keep memory in check: compute large lists on demand and read them in the background; freed memory goes back to the
  system by itself once the window is quiet (`app/memtrim.go`); shut down the render backend, termd and similar components when idle.
- When behavior changes, update the docs: features and shortcuts in the README, the unreleased section of `CHANGELOG.md`, and this
  file or the matching one under `docs/architecture/`.

For the full development conventions see [`AGENTS.md`](../AGENTS.md); for notes on using mygo see
[mygo-pitfalls.md](mygo-pitfalls.md); for how to test see [testing.md](testing.md).
