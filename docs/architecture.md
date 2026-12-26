# Architecture

This is an overview of how Grove is structured: its layers, how they depend on each other, what each package is responsible
for, and the conventions to follow when changing code. Details of each subsystem live in topic files under
[`docs/architecture/`](architecture/); see [Subsystems](#subsystems) below. What changed in each release is recorded in
[`CHANGELOG.md`](../CHANGELOG.md) at the repository root.

## Layers

Every package belongs to exactly one layer, and a layer says which layers it may import. The table is generated from
`internal/arch/layers.go`, which is the only place this is written down: `TestRatchet` (metric `layers`, held at 0) checks
every import against it, and a package that isn't listed fails the test, so where a new package goes is decided when it
is added. Packages of one layer may import each other.

<!-- layers:begin (generated from internal/arch/layers.go: go test ./internal/arch -run TestLayerDoc -update) -->
| Layer | Packages | May import | Builds widgets |
|---|---|---|---|
| **test** | Test helpers and tools. Only tests import them.<br>`arch`, `lsp/lsptest`, `testutil`, `uitest`, `tools/measure`, `tools/release` | leaf, logic, widget, app, ui, test | yes |
| **main** | The entry point: single instance, subcommands, windows, updates.<br>`cmd/workbench` | leaf, logic, app, ui | yes |
| **ui** | Views: built once, they read app state on every beat and change it only through commands and facade methods.<br>`ui` | leaf, logic, widget, app | yes |
| **app** | The state machine of one window: state, commands and module facades. Builds no widgets and draws nothing.<br>`app`, `app/langclient`, `app/problems` | leaf, logic | no |
| **widget** | Grove's own widgets on mygo's public API (editor / diff, Markdown preview, small interaction helpers). They take plain data and know nothing of app state.<br>`ged`, `gmd`, `uikit` | leaf | yes |
| **logic** | Domain logic: Git, files, documents, search, language servers, terminals in the background, settings and state. No widgets, no window.<br>`askpass`, `backup`, `cli`, `docs`, `editorconfig`, `files`, `git`, `history`, `lsp`, `mdprep`, `outline`, `render`, `repo`, `search`, `snippets`, `tasks`, `termd`, `watch`, `workspace` | leaf | no |
| **leaf** | Small seams and pure helpers that know nothing of Grove's domain: the standard library, each other and (where listed) a mygo data type.<br>`appicon`, `core`, `crash`, `css`, `emoji`, `fonts`, `fuzzy`, `globs`, `graph`, `highlight`, `i18n`, `keys`, `langserver`, `linediff`, `peer`, `procs`, `safefile`, `shellrun`, `text`, `textenc`, `version`, `words` | — | no |

mygo packages that a package in a layer without widgets may import (for data types only; a package not listed imports none):

| Package | mygo packages |
|---|---|
| `app` | `mygo`, `mygo/plugins/terminal`, `mygo/style`, `mygo/transfer`, `mygo/ui` |
| `fonts` | `mygo`, `mygo/ui` |
| `keys` | `mygo/ui` |
| `mdprep` | `mygo/ui/markdown/parser` |
| `outline` | `mygo/ui/markdown/parser` |
| `render` | `mygo`, `mygo/protocol`, `mygo/ui` |
| `termd` | `mygo`, `mygo/plugins/terminal` |
| `text` | `mygo/ui`, `mygo/ui/editor` |
| `watch` | `mygo` |

Kept apart although the layers would allow it:

- `app/langclient` does not import `app`
- `app/problems` does not import `app`
- `search` does not import `docs`
- `ui` does not import `mygo/ui/editor`
- `workspace` does not import `lsp`
<!-- layers:end -->

The same check looks at types, not only imports: a package in a layer that doesn't build widgets may use mygo's `ui`
for data (keys, bitmaps, fonts, `Set`, `Menu`), and a use of `Element`, any `…Element` type, `Context` or a function
returning one of them is reported.

Why the layers are cut this way:

- **Change locality.** A change should stay inside the layer (and the module) that owns the fact it changes. Over the
  last 600 commits a fix touched one file in one package at the median and five files in two packages at the 90th
  percentile; a feature touched seven files in three packages at the median: its logic package, its `app` module and its
  view. A change that needs more layers than that is a sign that a fact is written down twice.
- **One direction.** State lives in `logic` and `app`; `ui` and the widgets read it. Nothing below `ui` knows how
  anything is drawn, and nothing in `widget` knows what a repository or a workspace is, so either side can be replaced
  without the other (`ged` and `gmd` were, when mygo's editor widgets were dropped).
- **Shared pieces go down, not sideways.** When two packages of one layer need the same thing it moves to `leaf`
  (`textenc`: encoding detection and the binary check, for `docs`, `search` and `git`; `langserver`: the names of the
  built-in language servers, for `workspace` and `lsp`) instead of one importing the other; the pairs kept apart that
  way are listed under the table.

### `ui` and `app`

- `ui` follows `app`'s state and calls its methods and commands; `app` does not import `ui`.
- `ui` imports logic packages directly too, but only for types, constants and pure functions (`git.Change`, the
  allowed values of `workspace.Settings`, `files.JoinPath`, the prompt kinds in `askpass`, ...). Reading and writing
  files and running git always go through `app` (there is no `exec` in `ui`, and its only `os.*` calls look at whether a
  Markdown link's target exists and shorten its path with `~`).
- The boundary between them is not "logic vs. UI" but "who builds widgets":
  - `app` builds no widgets, draws nothing and never touches `wui.Context`: window shortcuts are a list (`WindowKeys`) that
    `ui` registers, and hover / Signature Help tips carry data (`docs.Tip.Body`: `langclient.HoverTip`,
    `langclient.SigTip`) that `ui` renders.
  - The bridge from `app`'s plain state to signals (`uikit.Pulse`) and UI interaction helpers that know nothing of Grove
    live in `internal/uikit`, owned by `ui` and tested headless.
  - Shortcut labels (`⇧⌘P`, `Cmd+Shift+P`) come from the leaf package `internal/keys`, used by `app`'s command registry.
  - Still in `app`: the drop-target geometry for dragging tabs between editor groups (`DropSide` / `DropRect` in `groups.go`).
  - What `ui` reports about its widgets goes through methods (`PickGitRow`, `NoteTreeFocus`, `NoteTreeDrag`, ...; see
    [app.md](architecture/app.md#frame-phases)), and what only `ui` reads stays in `ui`.
  - That is why `app` also imports mygo's `ui`, but only for key / modifier types and plain data (key sets, `Font`,
    decoded images); lists, inputs and scroll positions are `ui`'s, `app` asks for scrolls through list requests
    (`ListDo`), and widgets bind to app state only through binding accessors (`app/bind.go`).
- A view function takes the state it reads (`*workspace.Settings`, a module's state, `[]*app.Repo`, ui's own `*wsView`),
  module facades directly (`app.EdMod`, `app.WinMod`, `app.GitMod`, ...), and either callbacks or small interfaces
  (`internal/ui/acts.go` for common ones, at most eight methods each) for what's left on `*app.App`. The functions of one panel are methods of a
  struct holding what they share (`gitPanel`, `fileTree`, …). Only composition
  functions (whole panels, the root view, Settings) take `*app.App`. `internal/arch` checks this
  (`ui/app-param-funcs` = 10); see [The UI layer](architecture/ui.md).

### Logic packages and widget packages

- Any logic package may depend on the `i18n` leaf (user-facing messages such as git errors and encoding names are
  translated where they are produced); `i18n` imports nothing from Grove.
- "Logic package" means it builds no widgets, not that it never touches mygo:
  - `docs.Doc` holds the `text.Buffer` (Grove's buffer type in `internal/text`, wrapping mygo's), Grove's edit model and
    Grove's diff model (`docs.DiffModel`, aligned with `internal/linediff`). It imports no widget package (`ged`, `gmd`,
    mygo `ui`): widget state is hung on the tab as attachments (`docs.Ext`, see
    [editor.md](architecture/editor.md#per-tab-view-state)), and `app` reaches the views through the `Finder` /
    `EditorView` / `DiffView` interfaces;
  - `highlight` (a leaf) wraps mygo's language definitions through `internal/text` (adds Vue, retunes Python);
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

- `askpass`, `termd` and `cli`: the same executable is also the entry point for these subcommands;
- `render`: `render.Register` in `main.go` registers the WebView backend;
- `workspace`: callbacks from the settings window;
- `crash` (logging), `version`, `i18n`;
- mygo's `ui` (`wui.View` mounts the UI of the three windows) and the updater plugin `plugins/updater` (see
  [auto-update in app.md](architecture/app.md#auto-update)).

### Threads and state

- `app.App` holds all the state of one window: `*Window` (survives a workspace switch) and `*Workspace` (replaced by
  one). The UI rereads that state whenever it may have changed (a beat, see
  [ui.md](architecture/ui.md#when-a-beat-happens)) and changes it only through commands (`a.Exec(id)`) or methods. Each
  module's methods hang on its facade (`a.Ed()`, `a.Term()`, `a.Win()`, ...); `App` itself keeps 69 (the accessors and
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
- The main thread never runs git or walks folders, except when a folder is opened or added: one `git rev-parse` for its
  root and, for a workspace folder that isn't in a repository, one directory listing (`workspaceRoots`). Repository files
  are read on it only where the answer is needed at once, each with a size limit: the hover declaration lookup
  (`app/langclient/hover.go`, `hoverMaxFile` 1 MB), the replace preview (the search file-size limit) and checking a
  refactoring's edits (`planDisk`, `lspMaxBytes` 2 MB per file). Other reads run in background goroutines, among them
  the files Replace changes and the conflict markers "Mark as Resolved" counts in a file that isn't open.

For details (what is in `Window` and `Workspace`, modules, frame phases, dialogs, focus requests, the command registry,
multiple windows), see [App, commands and windows](architecture/app.md).

## Subsystems

| Document | Contents |
|---|---|
| [App, commands and windows](architecture/app.md) | `App` (`Window` / `Workspace`), modules and subpackages, frame phases, the dialog stack, focus requests, `switchTo`; the command registry, menus, shortcuts and palette; custom shortcuts; multiple windows, startup, closing and quitting, Settings / About windows, versions, auto-update |
| [The UI layer](architecture/ui.md) | How state reaches the screen (beats, reading state, when a window is rebuilt, lists), what a view function takes (state, callbacks, small consumer interfaces; composition keeps `*app.App`), view state (`winState` / `wsView`), context and button menus (`PopoverMenus`, `ui/gmenu.go`), reporting back to `app`, `uikit`, package layout and UI tests |
| [Workspaces, settings, sessions and the state file](architecture/state.md) | `.code-workspace` files and plain folders, `Settings`, per-workspace `Session`, the state folder, the `state.json` schema and migrations |
| [Git](architecture/git.md) | All repositories visible at once, the Git panel, merged history; reads and refreshing, the write-command queue, credentials, conflicts, operations in progress, branches / tags / remotes, history, blame, the commit graph, worktrees, submodules, interactive rebase, cloning, remote web pages, plain folders |
| [Diff and staging](architecture/staging.md) | Diff tabs and `docs.DiffModel`; staging / unstaging / discarding by hunk and by line and patch assembly; seamless in-place diff editing (`EditDoc` / `LiveDocs`); the editor change bar (`docs.HunkTracker`) and peek card |
| [Editor and diff widget](architecture/ged.md) | The `internal/text` seam, `internal/linediff` alignment / folding / word diff, `ged.Diff`'s three layers and components (serving both Diff tabs and single-pane text tabs), UI configuration and edit-model sync, rendering / scrolling / wrapping, editing / multi-caret / folding / find / context menu |
| [File watching and the file tree](architecture/files.md) | One watcher per repository and its two kinds of hints; the file tree model (`git ls-files`, incremental updates, lazily read ignored files, compact folders), interaction, Open Editors and appearance |
| [Editor, search and local history](architecture/editor.md) | Documents and tabs (`Doc` / shared `Document`, payloads, attachments, decoded images), file sizes, encodings, atomic saving, formatting and linting, outline and sticky scroll, navigation and Command Palette, editor groups, cross-repository search and replace, local history |
| [Markdown rendering](architecture/markdown.md) | Preprocessing in `mdprep` and `emoji`, layout and drawing in `gmd`, cascading in `css`, Mermaid and MathJax (`render`), side-by-side preview and scroll sync |
| [Language features and language servers](architecture/lsp.md) | `internal/app/langclient` and `internal/lsp`: built-in servers (`gopls`, `typescript-language-server`, `clangd`, `rust-analyzer`, `ty`, `ruff`) and trust boundaries, custom servers, primary + additional servers, orphan cleanup, lifecycle and document sync, editor features and name-based fallbacks, validated write operations / refactor preview / `workspace/applyEdit` gate, settings and status bar |
| [Terminal](architecture/terminal.md) | Tabs and splits, tasks, agent status, saving scrollback, the `termd` background process |
| [Appearance and localization](architecture/look.md) | The look of the window, frosted-glass overlays (`ui/frost.go`), accent colors and list selection, UI zoom, the app icon, Chinese and English localization |

Other documents: [product scope](product.md), [testing](testing.md), [releasing](release.md), [shortcut table](shortcuts.md),
[terms](terms.md), [pitfalls](pitfalls.md).

## Directories

| Directory | Responsibility |
|---|---|
| `cmd/workbench/` | Entry point. When the first argument is `askpass` / `termd` / `cli` it hands off to `askpass.Main` / `termd.Main` / `cli.Main`; otherwise it parses arguments (the workspace path), wires up auto-update (`setupUpdates`), creates `app.Windows` and connects mygo's window callbacks to it (`NewWindow`, `OnClose` → `CanClose`, `OnClosed` → `Closed`, `OnFocus`, `OnBeforeQuit` → `RequestQuit`); also the single-instance lock and `deliver`, logs and crash logs, the settings and About windows, and the `WORKBENCH_*` environment variables |
| `internal/app/` | The state machine: workspaces and repositories, panel visibility, editor groups and tabs, the file tree, the Git sidebar, history, search, terminals, the git write-command queue, dialog state, the command registry and the menu bar generated from it, reading and writing state.json, the window registry, auto-update hooks (`updates.go`), and drag-and-drop geometry (see above). One `App` per window |
| `internal/repo/` | The repository domain model behind `app.Repo` (an alias): what was read (status, branches, tags, extra, tasks), worktrees (list, lazily computed info, nested worktrees, per-worktree watchers), the git write-command queue (`Op`, `OpQueue`), background bookkeeping (ctx, watcher, refresh reasons, file-tree hints), and per-repository attachments for `app`'s modules (`ExtKey[T]`, `Ext`, `ExtIf`). Data and methods that only look at data; reading, running the queue and watching stay in `app`. Imports neither `app`, `ui` nor mygo's ui |
| `internal/uikit/` | UI interaction helpers owned by `ui`: the bridge from `app` state to signals (`Pulse`) and the sidebar scroll-wheel steps (`SideScroll`) |
| `internal/keys/` | Shortcut labels: `Label` (`⇧⌘P`), `Accel` (`Cmd+Shift+P`, for the menu bar), `Name` (one key). Leaf package used by `app` |
| `internal/app/problems/` | The problems module, moved out of `app` into its own package: check commands (default and configured linters, running them, parsing `path:line:col: message`), language-server diagnostics (`FromLSP`, per-server sets, merging with check-command problems) and the Problems panel's state (`State`). It imports neither `app` nor `ui`; what it needs from the window comes through `problems.Host`, which `app/probhost.go` implements. See [app.md](architecture/app.md#modules-as-subpackages) |
| `internal/app/langclient/` | The language features of the editor, moved out of `app` into their own package: completion, hover, Go to Definition, Find References, Rename Symbol, Code Actions, formatting, Signature Help, symbols and snippets, asking a language server first and falling back to what works without one (names, words, external commands). It imports neither `app` nor `ui`; what it needs from the window comes through `langclient.Host`, which `app/langhost.go` implements. See [app.md](architecture/app.md#modules-as-subpackages) and [lsp.md](architecture/lsp.md) |
| `internal/shellrun/` | Runs a formatter or linter command through the login shell (`Run`: stdin, timeout, cancellation, missing command), and quotes arguments for it (`Quote`); `Off` (`"-"`) is the "turned off" command value. What every child process needs is defined here once, for Git, language servers and terminals alike: which shell to use when none is set (`Default`: `$SHELL`, else `System`), a process group or session of its own that is ended as a whole on cancellation (`SetProcGroup` / `SetProcSession`, `KillGroup` / `SignalGroup`), output kept up to a limit while the command runs on (`Capped`), and no console window on Windows (`HideConsole`) |
| `internal/core/` | Shared async primitives for `app`, independent of `App`: `Scope` (ctx + main-thread hop), `Go` / `Do` (background work that reports back unless its scope is cancelled), `Spawn` (long-lived loops), `Latest` / `GoLatest` (only the last request applies) |
| `internal/ui/` | Pure UI, one file per area: `view.go` (overall layout, when a window is rebuilt), `panelfit.go`, `live.go` (following `app` state: beats, `read`, `when`, `bound`, focus and list requests), `winstate.go` (per-window and per-workspace view state, `winOf` / `wsOf`), `acts.go` (shared consumer interfaces), `titlebar.go`, `sidebar.go`, `pagetools.go`, `filetree.go` (`treerow.go`, `treesticky.go`, `treetip.go`, `treedrop.go`), `gitbar.go` (`githeader.go`, `ongoing.go`, `commitbox.go`, `gitstash.go`, `worktrees.go`, `wtrows.go`, `queue.go`, `submodules.go`), `rowparts.go`, `search.go`, `searchpin.go`, `outline.go`, `openeditors.go`, `tabs.go` (`split.go`, `tabstrip.go`, `tabkind.go`, `tabparts.go`, `tabview.go`, `edview.go`, `startpage.go`, `strip.go`), `gedfile.go` / `edpopup.go` / `edcompl.go` / `gedfind.go` / `hover.go` / `merge.go` / `peek.go` / `blame.go` / `doc.go` / `docbars.go` / `codetheme.go`, `gedview.go` / `difftab.go` / `diffnames.go` / `diffstyle.go` / `hunkbar.go`, `lspcompl.go` / `lspsig.go` / `lspstatus.go` / `lspsettings.go` / `refactor.go`, `mdpreview.go` and the other `md*.go`, `history.go` / `hist*.go` / `graph.go` / `localhist.go`, `bottom.go` / `problems.go` / `agents.go`, `statusbar.go` / `statusdoc.go`, `palette.go`, `dialogs.go` / `dialogframe.go` / `askpass.go` / `clone.go` / `gitrefs.go` / `rebase.go`, `menus.go` / `gmenu.go`, `settings.go` / `settingsrows.go` / `settingsctl.go` / `settingsfind.go` / `keybind.go` / `about.go`, `widgets.go` / `controls.go` / `bars.go` / `saying.go` / `icons.go` / `fileicons.go` / `accent.go` / `tones.go` / `look.go` / `frost.go` / `image.go` / `bitmaps.go` |
| `internal/workspace/` | `.code-workspace` parsing, the state.json schema and migration of old formats, `Settings` and its schema of single-value settings (`settings_schema.go`) and table edits (`settings_edit.go`), `Session` (per-workspace tabs, expanded folders, terminals, layout), the `Store` shared by all windows, the JSON form of settings (`settingsjson.go`), reading `files.exclude` |
| `internal/git/` | Invoking git. Reads: status (porcelain v2), both sides of a diff, log, branches / tags / remotes, blobs, ls-files, blame, worktrees, submodules. Writes: `RunOp` (non-interactive environment, timeouts, process groups). Hunk- and line-level patches (`hunk.go`), turning remote URLs into web pages (`web.go`), explanations of common errors (`explain.go`), detecting commands that need a terminal (`interactive.go`) |
| `internal/askpass/` | Both ends of credential prompts: `Main` / `Run` handle the `Grove askpass <prompt>` child process (connect to the socket, send one line of JSON, wait for the answer); `Listen` / `Server` / `Close` handle the app side; `CleanStale` cleans up folders left over from last time; `Classify` recognizes username, password and passphrase prompts |
| `internal/files/` | The file tree model: built from `git ls-files`, or with `Walk` for plain folders; expand / collapse, filtering, change markers, lazily read ignored files, symlinks, submodule rows, compact folders, incremental `Diff` / `Apply`, empty folders |
| `internal/cli/` | The `grove` command: arguments, `--wait` (both ends of its socket), the script and where it is installed |
| `internal/docs/` | Open documents: the various `Kind`s, reading and writing (encodings through `textenc`), detecting external changes, large files, historical versions, both sides of a Diff, parsing conflict blocks, cleanup on save, line diffs (`LineEdits`), interactive rebase plans, cursor info |
| `internal/ged/` | Grove's own editor widget: the Diff (side by side, unified, inline editing) and the single-pane editor for file tabs; every Diff and text tab uses it; uses only mygo's public text layout, drawing and input APIs and knows nothing of Grove's theme or `internal/ui`. See [ged.md](architecture/ged.md) |
| `internal/linediff/` | The line diff, no UI: `Align` / `AlignTrim` (git's histogram algorithm with its indent heuristic, `histogram.go`, falling back to Myers where every line repeats; ignoring leading / trailing whitespace when asked), `PairRows` (which lines of a change face each other), `FoldRows` (folding unchanged runs), `Words` / `Tokens` (word-level highlighting), `Hunks`, `Unified`. ged draws with it and `docs.DiffModel` / `docs.HunkTracker` compute hunks with it when nothing is drawn |
| `internal/words/` | Where a word starts and ends in the editor: names, runs of punctuation, blanks, and Chinese / Japanese / Korean text cut by macOS's own tokenizer (`cut_darwin.go`, CFStringTokenizer; one character per word elsewhere); `PartStart` / `PartEnd` step through the parts of a name, `Hump` is the one rule for camel case. What the Diff marks as changed is `linediff.Tokens`, finer on purpose |
| `internal/highlight/` | The languages Grove knows: mygo's definitions plus Vue, with Python replaced by Grove's retuned tokenizer; `LanguageFor` / `LanguageNamed` / `Languages` are the only lookups the rest of Grove uses |
| `internal/search/` | The computation behind cross-repository full-text search and replace: candidates, workers, literal / whole word / regex, globs, encodings, the regexp2 fallback in `advanced.go`, `replace.go` |
| `internal/text/` | The seam between Grove and mygo's editor data types: its own `Buffer` and `Snapshot` (`buffer.go`: a pointer to / a copy of mygo's, every method forwarded, so `app` and `ui` never call mygo's methods), what changed between two versions of a buffer (`since.go`: `Snapshot.Since`), its own value types whose fields `app` and `ui` read (`types.go`: `Pos`, `Selection`, `Edit`, `DiffHunk`, `Diagnostic`, `Completion`, `Inlay`, `Binding` …, laid out exactly like mygo's so the forwarding converts them without copying; a compile-time conversion check keeps the layouts in step), aliases of the rest (`Language`, `Token`, `Tokenizer`, `Snippet`, the integer kinds `Command`, `Severity`, `TokenKind` … and their constants; generated by `gen.go` from its `types` list, `go generate ./internal/text`), plus wrappers for the constructors and lookups (`NewBuffer`, `LanguageFor`, `LanguageNamed`, `CommandNamed` …). `app`, `ui`, `docs`, `highlight`, `gmd` use these through `text.`; mygo's editor widgets (`View`, `State`, `DiffState`, `DiffView`) are no longer used anywhere; code colors are ged's own `ged.Theme`. `app` and `ui` don't import mygo's `ui/editor` package at all (the layer table in `internal/arch`) |
| `internal/textenc/` | Text encodings: `Sniff` / `Decode` / `DecodeWith` detect the encoding (UTF-8, UTF-16 with or without BOM, GB18030, Big5, Shift-JIS, EUC-KR; EUC-JP, Windows-1252 and ISO-8859-1 only when chosen by hand) and decode to UTF-8 (borrowing the bytes without a copy when the caller owns them); `Encode` writes back in the original encoding. Used by `docs` (reading and writing files) and `search` (searching files). `lines.go` is the one definition of a UTF-8 BOM (`BOM`, `BOMLen`), of a line break (`LF`: `\r\n`, a lone `\r` and `\n`, as the editor buffer reads text) and of the line ending a file uses (`LineEnding`: the one most lines have, the first line's on a tie, as the buffer's `LineEnding`, which the status bar shows; line breaks put into a file that isn't open take it); tests in `internal/text` hold them to mygo's buffer, and tests in `search` and `lsp` hold the readers that keep byte positions (`Matcher.breaks` / `lf`, `contentText`) to `LF`. `TestOneDefinition` fails on a BOM literal or a hand-written `\r\n` / `\r` → `\n` normalisation elsewhere |
| `internal/globs/` | Path globs (`**` crosses folders, `*` and `?` don't, `{a,b}`, case-insensitive): `Set.Match` for search include / exclude, `Set.MatchRoot` for `files.exclude`, and a `Matcher` with a folder cache |
| `internal/fuzzy/` | Fuzzy matching for Quick Open and the command palette: matches the file name first and includes folders only when that fails; consecutive, word-start and full-file-name matches score higher, and match positions are returned to the UI for highlighting. `Words` is the stricter whole-word match for commands and repositories in Quick Open |
| `internal/watch/` | File watching: one `Watcher` per repository wrapping the HintsOnly mode of `mygo.WatchFiles`, reporting two kinds of hints, "the working tree changed" and "git changed" |
| `internal/graph/` | The lane algorithm for the commit graph; pure algorithm, touches neither git nor the UI |
| `internal/outline/` | Outline: parses Markdown headings and Go (`go/parser`); other languages are recognized by per-line regexes or brace nesting; computes the pinned lines for sticky scroll (`sticky.go`) |
| `internal/backup/` | Copies of unsaved text, one file per workspace and path; when they are written and put back lives in `app/hotexit.go` |
| `internal/editorconfig/` | Reads `.editorconfig` files into the rules for one file |
| `internal/history/` | Local history storage: one folder per file, containing `index.json` and content files; when snapshots are taken and how restoring works lives in `app/localhist.go` |
| `internal/termd/` | The terminal background process: frame protocol (`proto.go`), `Server`, sessions (pty + shell + headless terminal), the app-side `client.go`, a home-grown pty (`pty_unix.go`), `Spawn` |
| `internal/peer/` | `Check`: is the process at the other end of a unix socket this user's (peer credentials on macOS / Linux, the process token on Windows); used by `termd` and `askpass` |
| `internal/lsp/` | Language-server client, no UI packages: JSON-RPC framing, the protocol subset, UTF-8 / UTF-16 positions, the login environment, process spawning in its own process group, `Server` (one process and its states) and `Manager` (shared by every window, keyed by server; lazy start, idle stop, crash backoff), the built-in `Specs`, custom servers (`CustomSpec`, `Resolve`), pid records and `CleanOrphans` for servers left behind by a killed Grove, incremental `didChange`, watched-file registrations and `$/progress`, `WorkspaceEdit` parsing, rename / code actions / formatting and the `EditCommands` allow-list with the `workspace/applyEdit` gate (it never changes a file itself); `lsptest/` is the fake server for tests. See [lsp.md](architecture/lsp.md) |
| `internal/procs/` | Asks the kernel about other processes, without starting `ps` or `lsof`: what a shell runs in the foreground (`Job`), parent, process group and start time (`Get`), command line (`Args`), current folder (`Cwd`), memory of a process group (`Memory`), whether a pid still exists (`Alive`), and which process is the shell of a terminal just started (`Shells`); used by the terminals, `lsp`, `langclient` and `askpass` |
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
| `internal/i18n/` | String catalog: `T` / `Tf` / `Tn` / `List`, `en.json` (its keys are the Chinese strings in code, checked against the code by a test); `Set` / `Lang` / `Locale` |
| `internal/version/` | Version numbers: `App` (compiled in via ldflags by `mygo build`; `dev` under `go run` and in tests), `Mygo()`, `Go()`, `Platform()`, `String()` |
| `internal/crash/` | The log folder: `workbench.log` (rotated at 1 MB) and crash logs |
| `internal/appicon/` | Draws the app icon with a signed distance field (a steel-blue G-shaped git branch on a light rounded square); `-update` generates `assets/icon.png`, and the About window uses the same drawing code |
| `internal/testutil/` | Test helpers: temporary repositories (`TempRepo` / `NewRepo` / `ThreeRepos` / `SubmoduleRepo`), the background callback queue `Queue`, waiting by pumping frames, `Budget` / `Race`, `WaitTermReady`, small file helpers; puts the real git first on `PATH` on macOS |
| `internal/uitest/` | Driver for UI tests: `Start` builds a windowless `App` + Tester with browser / Finder / clipboard stubbed out; `Wait*` helpers; state reads and writes that tests use instead of reaching into fields (`Text` / `Select` / `Cursor` / `Selected`, `AllLoaded` / `Idle` / `Ready`, `SetSettings`, window layout such as `SetBottomBar` / `SetFullDiff`), so refactors that move fields change only this package |
| `internal/arch/` | Architecture ratchet: loads the module with `go list -export` + go/types and measures structure (`go` statements in app, ui writes to app/docs fields, ui tests' direct field references…) and checks every import against the layer table in `layers.go`; `TestRatchet` fails if any metric rises above `baseline.json`, and reports the sizes of the big structs (see [Architecture ratchet](#architecture-ratchet)) |
| `tools/measure/` | Scripts for measuring memory and startup time, not shipped in the app: `measure.sh`, `report.py`, `longrun.sh`, `seed/`; on the Go side there is only `TestMeasureScripts` |
| `tools/release/` | Checks the files of a release (names, checksums, update manifests, signatures) before `release.yml` creates the draft: `go run ./tools/release <directory>` |
| `.github/workflows/` | `ci.yml`: vet, test and build the .app on pushes to any branch and on PRs, except that a push to main skips a commit that already passed (`-race` runs nightly on main or on manual trigger); `rerun.yml`: reruns the jobs that GitHub had no macOS machine for; `release.yml`: on a `v*` tag, waits for CI, builds, signs and checks the files and puts them in a draft Release (see [release.md](release.md)); `claude.yml`: runs the Claude Agent SDK when `@claude` is mentioned in an issue / PR comment (`.github/claude/`) |

## Architecture ratchet

`internal/arch` loads the module with go/types and measures its structure; `TestRatchet` fails when a metric rises above
`internal/arch/baseline.json`, and asks for `go test ./internal/arch -run TestRatchet -update` when one drops. Fix a rise
by changing the structure, never by hiding it from the counter. Every metric's definition is in `internal/arch/metrics.go`;
`ARCH_DEBUG=1` lists the individual hits for most of them. A metric that names a type or function the source no longer has
(it was renamed or moved and `metrics.go` / `modules.go` weren't updated) measures 0, so `TestRatchet` fails for it
instead of reporting a drop that `-update` would pin; only a metric whose baseline is already 0 may lose its subject.

Held at 0 (a new hit is a design error):

- layering: `layers` (anything against the layer table in `internal/arch/layers.go`: a package that isn't listed, an
  import of a layer the table doesn't allow, a pair kept apart, a mygo package that isn't listed, a widget built in a
  layer that builds none; see [Layers](#layers));
- `ui/wide-param-funcs` (a ui function with more than eight parameters: what a panel's functions share goes into the
  region's struct, see [ui.md](architecture/ui.md#what-a-view-function-takes));
- ownership: `ui/state-writes` (ui writing `app` or `repo` fields), `ui/settings-writes` (ui writing `workspace` fields: the
  Settings window reads and writes each single-value setting through its descriptor in the `workspace` settings schema
  (`settings_schema.go`, by JSON key), and the tables through named indexed `workspace.Settings` methods such as
  `SetWebHost`, `SetProfileName`, `SetFormatter`, `RemoveLinter`), `ui/docs-writes` (ui assigning to fields of `docs`
  types: it changes a tab through named methods such as `RestoreTop`, `SeekLine`, `TakeHunkFocus`), `app/big-structs`
  (structs on the `App` roots or attached to a repository with more than 25 fields);
- module data: `modules/cross-refs` (an `app` file touching the fields of another module's state),
  `modules/foreign-state-calls` (a module's code calling a method or touching a field of a type declared in another
  module's files: its state, attachments, the structs inside them and the values it hands out) and
  `modules/unlisted-state` (module state missing from its `State` list in `internal/arch/modules.go`, which
  `modules/cross-refs` would not see). Modules call each other's facade methods directly; what stays private is their
  data (see [app.md](architecture/app.md#modules));
- async: `app/go-stmts` (bare `go` in `app`), `gen-fields` (hand-rolled generation counters instead of `core.Latest`);
- tests: `uitest/app-field-refs` / `uitest/docs-field-refs` (ui tests reading `app` / `repo` / `docs` fields directly
  instead of through `internal/uitest` accessors or the app facades).

A metric stays only while it guards something the compiler can't and that could still go wrong; counters for finished
migrations and totals that only measure size are removed (a number that may never rise gets changes shaped to fit it,
without saying anything about structure).

Ratchets that are not at their floor and may only go down:

| Metric | Value | What it is |
|---|---|---|
| `ui/app-param-funcs` | 10 | ui functions taking `*app.App`: the ten composition functions; views below them take module facades and state (see [ui.md](architecture/ui.md)) |
| `kind-files` | 7 | files that use `docs.Kind`: one dispatch file per package (`app/tabs.go`, `ui/tabkind.go`) and the modules that own a kind (`filecompare`, `mdside`, `searchdoc`, `settingsfile`, `termeditor`); everything else asks `Doc` or the owner (see [editor.md](architecture/editor.md#documents-and-tabs)) |
| `docs/payload-files` | 10 | files that touch a per-kind payload: `docs` itself, the module that opens each kind, and ui's rebase wizard |
| `pkg-vars-written/app` / `ui` | 1 / 1 | package variables written after init: in `app` only `System` (process-wide state is on `Process`, see [app.md](architecture/app.md#app)); in `ui` only `hooks` (the open windows' connections to `app`, see [ui.md](architecture/ui.md#how-state-reaches-the-screen)). The Settings window's drawing state is a `settingsForm` per open window (on `Process.SettingsViewSlot`), test switches are fields of `winState` |

Where new state and methods go is in the recipes of [AGENTS.md](../AGENTS.md#recipes): a module's state struct, a tab
attachment, a module facade.

## Development conventions

Engineering rules, recipes for common changes (new actions, dialogs, async work, focus, per-tab state, per-beat work,
`app` methods/state, `ui` views), visual constants, and memory-measurement rules live in [`AGENTS.md`](../AGENTS.md).
For non-obvious mygo, Git, macOS and encoding traps see [pitfalls.md](pitfalls.md); for testing and acceptance criteria
see [testing.md](testing.md).
