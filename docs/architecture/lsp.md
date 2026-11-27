# Language servers

[← Architecture overview](../architecture.md)

Optional language-server support for `gopls` and `typescript-language-server`. Phase 1 brought Go to Definition, hover and
diagnostics; phase 2 added completion, Signature Help, the outline and workspace symbols, Find References, incremental sync,
watched files and progress. The name-based lookup of [editor.md](editor.md#go-to-definition-completion-hover-find-references)
stays the fallback whenever a server is off, missing, not ready, wrong or slow. Everything is off by default, and with every
server off Grove behaves exactly as without this support. Everything is still read-only: nothing a server says changes a
file on disk.

## Packages

| Package | Contents |
|---|---|
| `internal/lsp/` | The client, standard library only (no `app`, `ui` or mygo UI packages). `jsonrpc.go`: Content-Length framing, `Conn` (calls with context, `$/cancelRequest` on timeout, 16 MB message cap). `proto.go`: the hand-written protocol subset. `pos.go`: `Text` (a byte-offset view that `editor.Snapshot` satisfies) and UTF-8 / UTF-16 position conversion. `diff.go`: the incremental `didChange` range. `requests.go` / `results.go`: completion, resolve, signature help, document / workspace symbols and references, and their results reduced to plain types. `watch.go`: watched-file registrations and `FilesChanged` / `ReloadRoot`. `progress.go`: `$/progress`. `env.go`: the login environment and `LookPath`. `proc.go`: `Spawner` / `ExecSpawner` (direct exec, own process group). `server.go`: one server process and its state machine. `manager.go`: `Manager`, which shares processes between windows. `spec.go`: the built-in `Specs` |
| `internal/lsp/lsptest/` | A fake language server for tests (in-process `Spawner`, or the test binary re-executed as a real process), a fake `Env` and a manual `Clock` |
| `internal/app/lsp.go` | Wiring into Grove: settings, document sync, definition, hover, diagnostics, status, commands |
| `internal/app/lspmem.go` | `LSPSetCommand` and `LSPMemory` (process-group memory for the settings page) |
| `internal/app/lspcomplete.go` | Completion: merging, incomplete lists, accepting, resolve; `LSPTick`, run every frame for the current tab |
| `internal/app/lspsig.go` | Signature Help (`editor.signatureHelp`, ⇧⌘Space) |
| `internal/app/lspsym.go` | The server's outline, workspace symbols in ⌘T, Find References |
| `internal/app/lspwatch.go` | Telling servers about files changed on disk |
| `internal/ui/lspstatus.go` | The status bar item and its menu |
| `internal/ui/lspsettings.go` | The Settings → Language Servers page |
| `internal/ui/lspcompl.go` | ged's completion rows for server items and the documentation panel |
| `internal/ui/lspsig.go` | ged's Signature Help card, and the lower half of mygo's hover tip for it |

## Ownership and the multi-repository model

There is one `lsp.Manager` per Grove process, held by `app.Windows` and shared by every window (an `App` without a registry,
as in tests, makes its own). Each window is a subscriber (`Manager.Subscribe`, owner = `*App`): it registers the documents it
has open and gets diagnostics and state changes back through callbacks, which it forwards to its main thread with the
`a.Update` captured at subscription time. Results that come back after the window switched workspaces are dropped
(`lsps.gen` goes up on every switch).

Servers are shared by key (spec name, command, extra environment). Both built-in specs set `Folders`, so one process serves
every repository root in every window: the workspace folders are the union of the roots the windows registered, and roots
are added and removed with `workspace/didChangeWorkspaceFolders` as repositories are opened, removed or a window closes
(`lspDropRoot`, `lspDetach`). A spec without `Folders` gets one process per root (only used by tests that measure that case).
This follows the first principle in AGENTS.md: every repository is served at once and there is no "current repository" for
language servers. Worktrees are separate roots, so a server loads each open worktree separately and memory grows with the
number of open worktrees; the settings page says so.

## Lifecycle

- **Lazy start.** Nothing starts at launch. `Manager.Ensure` starts a server the first time a visible tab of its language
  is synced (see below). States: `idle` → `starting` → `ready`, plus `failed`, `disabled`, `missing` and `stopped`.
- **Environment.** Apps started from the Dock get launchd's minimal `PATH`, so the client runs the login shell once
  (`$SHELL -lc`, or the Shell setting) and parses `env -0` after a marker, ignoring whatever rc files print. The result is
  cached for 10 minutes (`EnvTTL`). The executable is resolved with `LookPath` against that `PATH` and exec'd directly, never
  through a shell. Not found → `missing` (logged once per run in the Output tab with the install command), and the client
  doesn't look again until Restart, which also clears the environment cache so a freshly installed server is found.
- **Start-up.** Getting the environment, spawning and `initialize` share one deadline (`InitTimeout`, 30 s). The client offers
  UTF-8 and UTF-16 positions and uses whatever the server picks.
- **Idle stop.** When a server has had no registered document for the idle time (Settings → Language Servers, default 10
  minutes, 1–240), it is shut down; the next file of that language starts it again.
- **Crashes.** An unexpected exit is retried with backoff (1, 2, 4 … 60 s) while documents are registered. Five crashes within
  five minutes → `disabled` until Restart.
- **Stopping.** `shutdown` → `exit` → `SIGKILL` of the whole process group within `StopTimeout` (1 s), so child processes
  such as `tsserver` go too. Stop (status bar menu, settings page, Command Palette "Stop All Language Servers") keeps a server
  stopped until Restart. On quit, `Windows` calls `StopAll` once.
- **Settings changes.** `SettingsChanged` copies settings to every window and calls `lspCheckSettings`. The first window to see
  a change applies it to the shared Manager (`lspHub.apply`): servers turned off are stopped, servers turned on are restarted
  (clearing `stopped` / `missing`), and the idle time is updated. Each window then resyncs: a language turned off loses its
  registrations and problems; a changed command makes the window re-register everything, so the next frame starts a server
  with the new command and the old process idles out.

## Document sync

`SyncLSP` runs every frame next to `SyncProblems`, for visible tabs only, and its fast path compares only the buffer pointer
and version. The first time a tab qualifies it calls `Ensure` + `didOpen`. Edits are debounced 200 ms by the Manager, then
sent as one `didChange`:

- **Incremental.** When the server asks for incremental sync (`textDocumentSync.change` = 2), the change is one range: whatever lies between the common prefix and the common suffix of the text last sent for that URI
  and the new text (`lsp.Diff`). The comparison walks both snapshots with `Chunks`, the leaves of mygo's rope; leaves shared
  by the two versions are the same string and compare equal without reading their bytes, so a one-character edit in a 2 MB
  file reads only a leaf or two. It runs while the message is encoded on the connection's write goroutine, never on the
  main thread.
- **Full text** is sent instead when the server wants full sync, or when the text last sent belongs to another holder of
  the same file (two windows with the file open each register their own buffer; the server gets the text of whichever
  changed or asked last), so the server's copy and the base of the diff can never disagree.

Saving flushes pending changes and sends `didSave` if the server asked for it. Closing
the last tab holding a buffer, or the buffer being replaced on reload, sends `didClose` (`lspRelease`, plus `lspSweep` at most
once a second for preview tabs that were pushed out). Documents are registered per `*editor.Buffer`, so two tabs on one
buffer are one document.

Not handed to a server: files whose encoding loses characters (lossy / broken), non-UTF-8 files, large files and hex view,
local-history snapshots, files over 2 MB, and buffers without a path. Positions are converted against the snapshot that was
sent, so a reply always maps onto the text the server actually saw.

## Features

### Go to Definition

`GoToDefinition` (`app/definition.go`) asks the server first when the document's server is ready (`lspDefinition`), with
`LSPTimeout` (1.5 s).

- **Staleness.** The reply is used only if the workspace generation, the request sequence (a newer request wins), the tab, its
  buffer and version, the caret, and the repository are all unchanged; otherwise it is dropped silently.
- **Fallback.** Server not ready, an error, an empty result or a timeout → the name-based lookup (`goToDefinitionByName`).
- **Results.** Up to 50 locations. Files open in a tab are re-mapped against the buffer, so unsaved edits count; other files
  are read from disk (not over 2 MB). One location opens directly; several open the Command Palette at `#name`, listed
  this file → same repository → other repositories → outside the workspace.
- **Outside the workspace.** A location in no repository (the Go module cache, the standard library, type declarations) opens
  hard read-only (`docs.Doc.Locked` and `St.ReadOnly`) with a toast, and the status bar shows "Read-only · outside the
  workspace". The tab is still synced, so Go to Definition and hover work from it. A tab that was already open is left as
  it was.

### Hover

`LSPHover` (`app/lsp.go`) keeps a cache of 16 replies keyed by buffer, version and the start of the word.

- With ged's editor (`edHover`, `ui/gedfile.go`), the name-based hover shows at once. When the server's reply arrives it
  replaces the card in place, but only if the same word is still wanted, the tab and its version are unchanged, and the
  card is still the one that was opened. With mygo's editor (`WORKBENCH_GED_EDITOR=off`, `ui/hover.go`) hovers must be
  answered synchronously, so only a cached reply is used and the request warms the cache for the next hover.
- The reply's Markdown is reduced to the first code block (the declaration, in the editor font) plus plain text (links,
  emphasis and headings removed), capped at 4 KB, with the server name as the source.
- Show Definition on Hover off (`NoHoverDef`), server not ready, or not on an identifier → no request. Errors and timeouts
  aren't cached and fall back to the name-based hover.

### Diagnostics

`textDocument/publishDiagnostics` becomes problems in the existing Problems panel (`lspDiagnostics`). The `Source` is the
server name, which the panel draws at the end of the row (`ui/problems.go`).

- Problems are stored per repository and server (`lintSet{root, "lsp:"+name}`), next to those from check commands. Files
  outside every repository are kept with an empty root.
- Limits: 1000 per file (Manager), 10,000 per server. Severity maps 1–4 to error / warning / info / hint.
- Positions are converted with the text the server diagnosed. For an open buffer, the anchors are recorded at that version
  and the editor carries them along later edits; files the server read from disk use line numbers as given.
- **Merging.** `dedupeLSP` hides a check-command problem when a server reports the same message on the same line of the same
  file (case and whitespace ignored, or one message containing the other, at least 8 bytes, to cover prefixes like `vet: `).
- **Staleness.** A server's problems are cleared when it stops, restarts, fails, is disabled or goes missing, and when its
  language is turned off. Diagnostics that arrive after the server was turned off are dropped.

### Completion

`app/lspcomplete.go`. The name-based completion (`Complete` in `app/wordcomplete.go`) still offers snippets and words at
once; when the file's server is ready and supports completion, `lspComplete` asks it at the same time.

- **When it asks.** Whenever the name-based list is requested, and also with an empty prefix right after one of the
  server's trigger characters (gopls's `.`). With Suggest While Typing off (`NoWordComplete`) only an explicit ⌃Space asks.
- **Merging.** A reply within `LSPCompleteTimeout` (800 ms) replaces the list with the merged one, but only if the start of
  the word is unchanged, nothing but typing happened in between (one caret, every change at the caret), and, on ged, the list
  is still open. Order: the server's items sorted by `sortText` (then label), then snippets, then words whose label the server
  didn't already give; at most 200 items (`lspComplMax`). Errors and timeouts leave the snippets and words in place.
- **Incomplete lists.** When the server marks the list incomplete (gopls always does), every further identifier character
  asks again with trigger kind 3 (`LSPTick` → `lspComplTick`), as long as the list is still open at the same start.
- **Accepting** (ged: Return, Tab or a click; `AcceptCompletion`): the server's main edit (its replace range, including text
  after the caret it asked to replace) and its `additionalTextEdits` (such as adding an import) go into one `Buf.Edit`, so
  one ⌘Z undoes both. Only the buffer in memory changes; nothing is saved. Additional edits written against the text of the
  request are moved to the current text, and those overlapping the word being typed are dropped. A snippet item is
  expanded by Grove's snippet engine (`snippets.Expand`) and starts a tab-stop session. Snippets and words are inserted as
  before.
- **Resolve.** ged calls `ResolveCompletion` for the selected item every frame (cheap): if a server item has no
  documentation and the server supports `completionItem/resolve`, it is asked once, and the documentation (and detail, if
  given) lands in the list item. gopls has no resolve, so its documentation comes with the list. A timeout lets the next
  selection ask again.
- **Staleness.** Any edit other than typing (undo, paste, a change elsewhere) and the caret leaving the word drop a pending
  reply and the merged items. Esc on ged's list (`CancelCompletion`) keeps a late reply from reopening it.
- **The list** (ged, `ui/lspcompl.go`): each server item has a kind mark coloured with the code theme's token colours (ƒ
  function, m method, f field, v variable, C class, T type, I interface, E enum, π constant, k keyword, pk module); snippets
  keep `{}` and words `ab`. The label is in the editor font, deprecated items are struck through, and the detail is
  right-aligned and cut with an ellipsis. The selected server item gets a documentation panel ("Documentation from gopls":
  detail in the editor font, then the documentation as plain text) to the right of the list, else to the left, else above or
  below it at the list's width; where none fits it isn't drawn. The panel never moves or resizes the list, also when
  documentation arrives later. The list itself narrows and takes fewer rows to stay inside the editor.

### Signature Help

`app/lspsig.go`, the command `editor.signatureHelp` (⇧⌘Space).

- **Opening.** The command opens it by hand (greyed out with the reason when the server is off, not ready or doesn't support
  it: `SignatureWhy`); typing one of the server's trigger characters (gopls: `(` and `,`) opens it automatically.
  `callOpen` finds the call's `(` by scanning back at most 8 KB for an unmatched `(`, stopping at `{`, `}` or `;` on the same
  level (strings and comments aren't recognized; a wrong guess costs one request that comes back empty).
- **Auto-pairing.** Typing `(` also inserts `)` after the caret, so the frame sees two characters added but the caret moved
  by one. `LSPTick` counts one or two closing brackets or quotes right after the caret as part of the typing, so the `(`
  still triggers.
- **While open**, typing and moving the caret within the call ask again (retrigger), following the active parameter.
- **Closing.** Esc, the caret leaving the call (its `(` changes), any edit other than typing, or another tip replacing it on
  ged.
- **Drawing.** ged shows it as `d.EdTip` with `Keyboard` set (moving the pointer away doesn't close it), drawn by
  `edSigCard` (`ui/lspsig.go`): the signature in the editor font with the active parameter in bold and the accent colour (the
  function token colour when the accent is grey), "1 of 2" when there are overloads, then the parameter's and the
  signature's documentation in muted text (at most 8 lines), at most 560 wide with wrapping. It sits above the caret line and
  never covers it; when the completion list is open it goes above or below both, and in an editor too short for that it
  hides until the list closes. mygo's editor uses `State.ShowHover`: mygo draws the signature as the tip's code line and
  `signatureBody` draws the rest.

### Outline and workspace symbols

`app/lspsym.go`.

- **Outline.** While the file's server is ready and supports document symbols, `lspOutlineTick` asks for them once per
  buffer version and hands the tree to `Doc.SetServerOutline`, so the Outline view, ⌃⇧O, sticky scroll and breadcrumbs use
  it. While typing, the previous server tree stays until the new one arrives (no switching back and forth between the two
  kinds); before the first answer, after an error or timeout (not asked again until the next edit), and once the server
  stops, the parsed outline is used. Go methods, which gopls gives as `(*T).M` next to the type, are moved under their type
  as in the parsed outline, with the receiver as detail.
- **⌘T (`#`).** The name-based index results come first as before. After the input rests `LSPSymbolDelay` (150 ms), the
  servers are asked (those this window registered documents with, plus running servers of enabled languages on the open
  repositories); their results are appended, deduplicated by (file, line), with the server's kind icon and the container
  (the Go package) as secondary text. Locations in a repository read `repo/path:line`; others read `~/…:line`, with the
  middle of a long path dropped, and open read-only. Changing the input drops a pending request.

### Find References

`FindReferences` (⇧F12) asks the server first (`lspReferences`, `LSPRefTimeout` 5 s). Up to 1000 locations, one per
(file, line); open files are read from their buffer (unsaved edits count), others from disk in the background (not over
2 MB). They are listed in the Command Palette at `#name`: this file, the same repository, other repositories, outside the
workspace, then by position. The note under the input says how many and from which server ("3 references · gopls").
Server not ready or without references support → the name-based search in the sidebar, as before. An error, an empty answer
or a timeout → the same search, with a toast saying the server returned no references and these are text matches. A
reply is dropped if the workspace, the tab, its content or the caret changed.

### Watched files

gopls learns about files created, deleted or changed outside the editor (a branch switch, `git pull`, generated code)
only through `workspace/didChangeWatchedFiles`. Servers register glob patterns with `client/registerCapability`;
`lsp/watch.go` records them, and `Server.FilesChanged` sends only paths that match a registration, under a root that is one
of the server's folders. More than 5000 matching changes at once (`MaxWatchedChanges`) → `ReloadRoot` instead.

How Grove finds the changes (`app/lspwatch.go`): nothing at all happens unless a ready server that registered watchers
has the repository as a folder (no stat, no goroutine).

- `watchChanged` calls `lspFilesChanged` with the watcher's change before `RefreshRepo` replaces the file tree. If the file
  tree is loaded, its paths are copied as the "old" set.
- A background goroutine walks the changed directories (the whole repository for a full change or when no directories are
  given). Hidden directories (including `.git`) and `node_modules` are skipped. A regular file modified within the last 5
  seconds (`lspRecentScan`, covering the watcher's 300 ms coalescing plus queueing) is **Changed** if the old tree had it and
  **Created** if not; without a loaded tree every recent file counts as Changed.
- Deletes are reported only when the tree was loaded: an old path under the walked directories that wasn't seen and no
  longer exists on disk is **Deleted**.
- More than 50,000 entries walked (`lspScanMax`) → `ReloadRoot`.
- A branch switch (`RefreshRepo` reads a different branch name) → `ReloadRoot` straight away, since too many files changed.

`ReloadRoot` makes a shared server that supports folder changes drop the folder and add it back; any other server is
restarted.

### Progress

`lsp/progress.go` accepts `window/workDoneProgress/create` and follows `$/progress` begin / report / end per token. The most
recently updated running item becomes one line, "title: message (n%)" (whitespace collapsed, at most 80 characters), in
`Status.Progress`; `Changed` fires at most every 250 ms, since gopls sends dozens of reports a second while loading a large
workspace. The status bar item shows a spinner while a ready server reports progress; the progress line is in its tooltip
and accessibility label ("Language server: gopls (Ready): Setting up workspace: Loading packages..."), and the spinner sits
in a slot of fixed width, so the name doesn't move as progress comes and goes. The settings page's status line adds it
too.

### Limits with mygo's editor

With `WORKBENCH_GED_EDITOR=off` the same App code runs, but mygo's editor exposes less, so:

- The list is ordered by mygo's own fuzzy score, not the server's `sortText`; the kind icons are mygo's ten, the detail
  follows the label instead of being right-aligned, and there are no deprecated or server marks.
- Grove can't tell whether the list is still open, so a late server reply can reopen a list closed with Esc.
- No lazy documentation: mygo shows `Documentation` beside the list only when it came with the list (no resolve).
- mygo inserts the accepted item itself; `lspMygoAccepted` recognizes it afterwards and applies the `additionalTextEdits`
  as a second undo step.
- When accepting adds only one identifier character, it looks exactly like typing, so it isn't recognized and the
  additional edits aren't applied.
- The Signature Help tip is mygo's hover (`State.ShowHover`): mygo closes it on typing, clicks and Esc and Grove can't hide
  it from code, so it reopens with the next reply; the signature line itself has no highlighted parameter (the active
  parameter is shown below it).
- Triggers mygo doesn't know (it only reacts to `.` `:` `>`) are handled by `lspComplTick`, which requests completion for
  it.

## No network, no repository writes

The spec environments and settings keep servers from fetching anything or writing to repositories:

- `gopls`: `GOPROXY=off` (no module downloads), `GOFLAGS=-mod=readonly` (go.mod / go.sum untouched), `GOTOOLCHAIN=local` (no
  toolchain downloads); settings turn off links in hover, vulncheck and every code lens (their commands would run `go mod
  tidy`, `go get` or tests), and skip `node_modules`.
- `typescript-language-server`: automatic type acquisition is off (no `@types` downloads), `tsserver` is capped at 1536 MB
  with logging off, and `--allowLocalPluginLoads` isn't passed, so plugins in the repository aren't loaded.
- Server-to-client requests that would act on the user's behalf are refused: `workspace/applyEdit` is answered "not
  applied", `window/showDocument` "not shown", and `window/showMessageRequest` gets no choice (so gopls's telemetry prompt is
  never answered). The client never sends `workspace/executeCommand`.
- Servers may still write caches in the user cache directory (`~/Library/Caches/gopls`); the settings page says so.

## Settings

Stored in `state.json` (see [state.md](state.md)): `languageServers` (keyed by built-in server name: `on`, and `command` to
replace the built-in command, split on whitespace, first word is the executable) and `languageServerIdleMinutes`.
`Settings.Clamp` drops invalid entries and returns a new map; code that changes the map always replaces it with a clone,
because the settings struct is shared between windows. Only built-in names are used; custom servers aren't supported yet.

Settings → Language Servers (`ui/lspsettings.go`, its own sidebar page, separate from Interface language) has one block per
built-in server:

- an on / off switch;
- a command field whose placeholder is the built-in command. It is saved on Return or when the field loses focus
  (`LSPSetCommand`), never while typing, so a half-typed command is never started;
- a status line: off / on (starts with the first file) / starting / "Running · PID · memory · N folders", followed by the
  server's progress while it reports any (cut with an ellipsis, full text on hover) / stopped / error.
  When the command is missing, it shows the install command with a Copy button (Grove never installs anything);
- Stop and Restart buttons.

Below the blocks are the idle time and a note about caches, downloads and worktrees. Memory is sampled off the main thread
by `LSPMemory`, every 5 s and only while the page is drawn: one `ps -A -o pgid=,rss=` summed over each server's process
group (servers are spawned with `Setpgid`, so the group id is the server's pid). The settings search box finds the page, the
server names and their descriptions.

## Status bar and commands

The status bar item (`ui/lspstatus.go`, before the current tab's items) shows only when a built-in server covers the
current tab's language and that server is on. The text is the server name, with a spinner while starting or while it
reports progress (see [Progress](#progress)) and an amber dot after a failure. "Not found", disabled and stopped are drawn fainter. Its accessibility label carries the state
("Language server: gopls (Ready)"), and the tooltip adds the PID, folders, the error or the install command. Clicking opens a
Grove menu: Restart *name*, Stop *name*, Show Language Server Log, Language Server Settings… (opens the settings window on the new page via
`OpenSettingsPage`).

The command registry (`app/commands.go`) has, for the Command Palette only and without shortcuts: Restart Language Servers,
Stop All Language Servers, Show Language Server Log (each server's stderr tail in the Output tab), and one toggle per built-in
server. The tests in `internal/app` count these; the danger list is unchanged (none of them lose data).

## Testing

Tests never need `gopls`, `node`, the network, the login shell or anything under `~/Library`:

- `internal/ui`'s `TestMain` installs `app.LSPOptions` with a spawner that always fails and an `Env` whose `PATH` is empty, so
  no UI test can start a real server or run the login shell. Tests that want a server call `uiFakeLSP` (in-process
  `lsptest.Spawner`, plus an `Env` whose `PATH` holds empty executables named after the servers, so a name left out is
  "missing").
- The fake server answers `initialize` with hover / definition / full sync / workspace folders, records `didOpen` /
  `didChange`, publishes a diagnostic for every line containing `BAD`, resolves `func <word>` in open and `Index`ed texts,
  and has modes `slow`, `crash`, `garbage` (never replies, which also shows the starting → failed path) and `nofolders`.
- `internal/lsp` covers framing, positions, the login environment, the Manager (sharing, idle stop, backoff, crash limit,
  folder changes) with the manual clock, and real process groups with the test binary re-executed as the fake.
- `internal/lsp/real_test.go` is the smoke test against the real `gopls` (`TestRealGopls`) and the real login shell
  (`TestRealLoginEnv`); both skip unless `WORKBENCH_LSP_REAL=1`. It writes two modules in `t.TempDir()`, points `HOME`,
  `GOPATH` and `GOCACHE` at a temporary directory so caches stay off the machine, and checks: one process for both roots,
  a type error reported and cleared after an in-memory change, ranges on a line with CJK text, definition in another file
  and in the standard library, hover without `pkg.go.dev` links, shutdown within the limit, and that nothing was written
  into the repositories. Run it after changing `internal/lsp` or upgrading `gopls`.
- `internal/app/lsp_test.go` uses `testutil.ThreeRepos`: one process for all repositories, definition across repositories,
  fallback and staleness, hover, diagnostics, detach and workspace switch, excluded files, toggling, and the per-frame cost
  of `SyncLSP`. `internal/app/lspfeat_test.go` covers phase 2 the same way: merging, incomplete lists, accepting with
  additional edits as one undo step, snippets, resolve, Signature Help (including the auto-paired `)`), the server outline,
  ⌘T merging, references and their fallback, watched files and progress.
- The fake server also gives completions (`Completions`, with `resolve` documentation), signature help built from the
  `func` declarations it knows (`Overloads` adds a second signature), document and workspace symbols, references, and can
  create and report progress (`CreateProgress`, `Progress`).
- `internal/ui/lsp_test.go`: status item states and menu actions, the settings page (toggle, command saved on Return,
  missing with install command and Copy, Stop / Restart, idle time, search), the in-place hover replacement in ged's editor,
  and the read-only tab opened for a definition outside every repository. `internal/ui/lspview_test.go` checks ged's
  completion list and documentation panel (the list doesn't move when documentation arrives, nothing overlaps or leaves the
  editor on narrow and short windows, no change with servers off), the Signature Help card's placement, and the status item
  with progress. `TestAccessLabels` draws the status item, its menu, the settings page, the completion list with its
  documentation panel and the Signature Help card, and the status item with progress. `TestScreenshotLSP` and
  `TestScreenshotLSPEditor` write screenshots (with `WORKBENCH_SHOT`): completion, Signature Help, both together, narrow
  and short editors, progress, references and ⌘T, in both languages and both themes.
- `tools/measure` reports language-server processes in separate columns (`lsp_procs`, `lsp_rss_bytes`); the 100 / 300 MB
  limits apply to the Grove process only.

## Phases

| Phase | Contents | State |
|---|---|---|
| 1 | Go to Definition, hover, diagnostics; lifecycle, settings page, status bar item | Done |
| 2 | Completion, Signature Help, outline and workspace symbols, Find References; incremental sync, watched files, progress | Done |
| 3 | Writes: rename, code actions and formatting through the server, behind a preview and undo; `workspace/applyEdit` only right after a user action | Planned |
| 4 | More servers (rust-analyzer, clangd and others, each with settings that keep it off the network and out of the repository), cleaning up orphaned server processes, user-defined languages and extensions | Planned |

Until then there is no rename, server-side formatting or code actions; `workspace/applyEdit` is always refused; only the two
built-in servers exist, and Grove never installs one.
