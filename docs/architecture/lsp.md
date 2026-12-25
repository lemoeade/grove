# Language features and language servers

[← Architecture overview](../architecture.md) · [Editor, search and local history](editor.md)

Optional language-server support (`internal/lsp`, `internal/langserver`, `internal/app/langclient`): six built-in
servers (`gopls`, `typescript-language-server`, `clangd`, `rust-analyzer`, `ty`, `ruff`) plus custom servers added by
extension in Settings. They power Go to Definition, hover, diagnostics, completion, Signature Help, outline and
workspace symbols, Find References, Rename Symbol, Code Actions and `lsp` formatting. One file can have a primary server
plus additional servers (such as `ruff server` alongside `ty`), and orphaned processes left behind by a killed Grove are
cleaned up on next launch. Everything is off by default; when no server is enabled or ready, navigation, hover,
completion and references fall back to the name-based lookup in [editor.md](editor.md#go-to-definition-completion-hover-find-references).
Server edits change files only after an explicit user action and never touch files outside the workspace's repositories.

## Packages

| Package / file | Contents |
|---|---|
| `internal/langserver/` | Leaf catalog (stdlib only): built-in server names (`Builtins`) and custom-server validation rules, shared by `workspace` and `lsp` |
| `internal/lsp/` | UI-free client: `jsonrpc.go` (Content-Length framing, `Conn`, `$/cancelRequest`, 16 MB cap), `proto.go`, `capabilities.json` (what Grove tells a server it can do, sent as it is), `pos.go` (UTF-8/UTF-16 positions over `text.Snapshot`), `diff.go` (incremental `didChange`), `requests.go` / `results.go`, `watch.go` (watched-file globs and `ReloadRoot`), `progress.go` (`$/progress`), `env.go` (login-shell `PATH`), `proc.go` (direct `exec`, own process group, `EarlyExitError`), `orphan.go` (`CleanOrphans`), `server.go`, `manager.go`, `spec.go` (`Specs`, `CustomSpec`, `Resolve`, `Extras`), `edits.go` (`WorkspaceEdit` parsing and `ResolveEdits`), `write.go` (rename, code actions, formatting, `ExecuteCommand` and the `workspace/applyEdit` gate). Never modifies files or buffers itself |
| `internal/lsp/lsptest/` | Fake language server (`fake.go`, `features.go`, `write.go`), fake `Env` and manual `Clock` for tests |
| `internal/app/langclient/` | Editor language features with or without a server (subpackage via `Host` in `app/langhost.go`, see [app.md](app.md#modules-as-subpackages)): `mod.go`, `env.go` (`Env` embedded in `app.Process`), `lsp.go` / `lspsync.go` (shared `Hub`, settings, document sync, definition, hover, diagnostics), `lspmem.go` (`LSPSetCommand`, `LSPMemory`), `lspcustom.go`, `lsporphan.go`, `lspcomplete.go` (`LSPTick`), `lspwhy.go` (why nothing can answer), `lspsig.go`, `lspsym.go`, `lspwatch.go`, `lspedit.go` (validated `WorkspaceEdit` path & refactor preview), `lsprename.go` / `lspaction.go` / `lspformat.go`, plus name-based `definition.go`, `hover.go`, `references.go`, `wordcomplete.go`, `symindex.go`, `snippets.go`, `format.go` |
| `internal/ui/` | `lspstatus.go` (status bar item & menu), `lspsettings.go` (Settings → Language Servers), `lspcompl.go` (completion rows & docs panel), `lspsig.go` (Signature Help card), `refactor.go` (refactor preview tab) |

## Ownership and the multi-repository model

One `lsp.Manager` per Grove process is held by `app.Windows` (`Windows.lspHub`) and shared across every window. Each
window subscribes (`Manager.Subscribe`, keyed by `*langclient.State`), registers its open documents and receives
diagnostics and status updates via the `a.W.Update` captured at subscription time (stale results after a workspace
switch are dropped via `wsScope(a)`).

A request goes through `ask` (`langclient/lspsync.go`): one `core.Latest` per kind of question, so asking again (or
switching the workspace) cancels the earlier one on the server too, and one timeout. What the answer's positions point into
is a `docs.Stamp`, taken when asking: `Same()` says whether the tab still holds that text. Hover and formatting take no
`Latest`: hover answers are cached per word, and a format must always report back.

Servers are keyed by `(spec name, command, extra env)`. Following the first principle (every repository visible at once),
`gopls`, `typescript-language-server`, `rust-analyzer`, `ty` and `ruff` set `Folders` so one process serves every
repository root across open windows, adding/removing roots via `workspace/didChangeWorkspaceFolders` (`LSPDropRoot`,
`LSPDetach`). A server advertising workspace folders without change notifications is restarted on a new root; one not
advertising workspace folders at all (`typescript-language-server` 6.1.0) keeps running and locates each file's project
by nearest `tsconfig.json`. `clangd` and all custom servers run one process per root, started only where a matching file
is open and stopped/dropped once no window needs that root. Linked worktrees are separate roots, so each open worktree
loads separately.

### Primary and additional servers

A file has at most one **primary** server (picked by `lsp.Resolve`) and any number of **additional** servers (built-ins
with `Spec.Extra`, currently only `ruff`, returned by `lsp.Extras`). Additional servers never own a file or take
extensions from another server; they attach alongside any built-in or custom primary (or alone). Only built-ins can be
additional.

A document's `lspReg` tracks `srv` (primary, possibly nil) and `extras` (`[]lspSide`):

| Operation | Dispatched to |
|---|---|
| `didOpen`, `didChange`, `didSave`, `didClose`, watched files | every attached server (each keeps its own sync mode & diff base) |
| Diagnostics | every server independently, stored and cleared per server |
| Code Actions | all ready attached servers concurrently, merged primary first |
| `lsp` formatting | first attached server that supports formatting, primary first |
| Definition, hover, completion, Signature Help, outline, workspace symbols, references, rename, status progress | primary only (falls back to name-based lookup when only additional servers are attached) |

## Lifecycle

- **Lazy start**: nothing starts at launch; `Manager.Ensure` starts a server the first time a visible tab of its
  language syncs. States: `idle` → `starting` → `ready`, plus `failed`, `disabled`, `missing`, `stopped`.
- **Login environment**: apps launched from the Dock get launchd's minimal `PATH`, so `env.go` runs the login shell
  (`Settings.Shell`, else `shellrun.Default`, with `-lc`; in a session of its own, so an rc file that reads the terminal
  can't stop it) once (cached for `EnvTTL` 10 min, unlocked while running) and resolves the
  executable with `LookPath` and direct `exec` (never through a shell). Missing binaries enter `missing` (`Hub.missing`)
  until Restart or a changed command, and are logged with their install hint once per run. A changed Shell setting only
  applies to servers started or restarted afterwards.
- **Startup, idle stop and crash backoff**: env lookup, spawn and `initialize` share `InitTimeout` (30 s), negotiating
  UTF-8 or UTF-16 positions. Idle servers with no open documents shut down after `languageServerIdleMinutes` (default
  10 min, range 1–240). Unexpected exits retry with backoff (1, 2, 4, 8 s); 5 crashes in 5 minutes mark the server
  `disabled` until Restart.
- **Framing and closed streams**: malformed `Content-Length`, truncated bodies, messages over 16 MB or non-JSON bodies
  raise `FrameError` and kill/restart the server; stray stdout lines before headers are skipped, while valid JSON with
  bad field types is logged and dropped without killing the connection. If a server closes its pipes while staying alive,
  `watchConn` kills it after 1 s so it counts as a crash.
- **Stopping and early exit**: `shutdown` → `exit` → `SIGKILL` of the process group within `StopTimeout` (1 s). Quitting
  before `initialize` returns `EarlyExitError` carrying the exit code and first stderr line (`lspStatusErr` translates it
  for the UI).
- **Settings updates**: `SettingsChanged` → `LSPCheckSettings` applies the new effective spec set via `Manager.SetSpecs`
  (stopping removed/changed servers, restarting newly enabled ones) and each window resyncs open tabs on the next beat.

## Built-in servers and trust boundaries

All built-in specs configure servers to avoid network access and repository writes; Grove also refuses server-initiated
`window/showDocument` and `window/showMessageRequest` (suppressing telemetry prompts) and rejects `workspace/applyEdit`
outside the explicit gate below. Servers may still write user caches (e.g. `~/Library/Caches/gopls`).

| Server | Built-in command | Isolation & settings | Processes | `EditCommands` | Verified version (`WORKBENCH_LSP_REAL=1`) |
|---|---|---|---|---|---|
| `gopls` | `gopls` | `GOPROXY=off`, `GOFLAGS=-mod=readonly`, `GOTOOLCHAIN=local`; hover links, vulncheck and code lenses off; `node_modules` skipped | Shared | none | `gopls` 0.21.1 (`TestRealGopls`) |
| `typescript-language-server` | `typescript-language-server --stdio` | ATA off, `tsserver` capped at 1536 MB, logging off, no `--allowLocalPluginLoads` | Shared (no workspaceFolders) | `_typescript.applyRefactoring` | `tsls` 6.1.0 + TS 6.0.3 (`TestRealTSServer`) |
| `clangd` | `clangd --background-index=false --log=error` | No `.cache/clangd` writes, no `--query-driver` | Per root | `clangd.applyTweak` | Apple `clangd` 21 (`TestRealClangd`) |
| `rust-analyzer` | `rust-analyzer` | `CARGO_NET_OFFLINE=true`, `RUSTUP_AUTO_INSTALL=0`, `RUSTC_WRAPPER=`, `RUSTC_WORKSPACE_WRAPPER=`, `RUSTC=rustc`; build scripts, proc macros, check-on-save and cache priming off | Shared | none | `rust-analyzer` 1.90.0 (`TestRealRustAnalyzer`) |
| `ty` | `ty server` | `initializationOptions`: `untrustedWorkspace: true`, `diagnosticMode: openFilesOnly` | Shared | none | `ty` 0.0.112 (`TestRealTy`) |
| `ruff` (additional) | `ruff server --untrusted-workspace` | `showSyntaxErrors: false` while built-in `ty` is primary for `.py` (`RuffNoSyntaxErrors`) | Shared | none | `ruff` 0.17.6 (`TestRealRuff`) |

Observed server behaviors and remaining trust caveats (enable servers only for trusted repositories):

- **`gopls`**: negotiates UTF-8; all code actions supply edits directly or via `codeAction/resolve`; cross-module rename
  over a `replace` reaches the dependent module only when initiated from that dependent module.
- **`typescript-language-server`**: requires TypeScript ≤ 6 (TypeScript 7 has no `lib/tsserver.js`); uses UTF-16;
  workspace symbols search only the project of the most recently opened file; right after startup, `partialSemantic`
  mode sees only open files until full project load completes; refactors use `_typescript.applyRefactoring` →
  `workspace/applyEdit`. **Trust caveat (observed)**: executes `<first root>/node_modules/typescript/lib/tsserver.js`
  under Node as soon as a `.ts` file opens (repository code).
- **`clangd`**: negotiates UTF-8 (`.m` / `.mm` map to `objective-c` / `objective-cpp` even though the editor labels them
  C++); fix-its carry edits directly, tweaks use `clangd.applyTweak`; without a background index, Find References only
  sees open files and the headers they include, and rename only edits open files (not a declaration in an unopened
  header). Reads `.clangd` and `compile_commands.json` flags without running compilers.
- **`rust-analyzer`**: negotiates UTF-8; runs `cargo metadata --lockfile-path <temp>/Cargo.lock -Zunstable-options` so
  repository `Cargo.lock` and `target/` are untouched; code actions resolve edits without commands; references/rename can
  miss calls inside macros like `println!`. **Trust caveat**: env vars block `.cargo/config.toml` `rustc`/`rustc-wrapper`,
  but an absolute `path` in `rust-toolchain.toml` can make `rustup` execute a repo-chosen binary (other cargo config keys
  such as `runner`/`linker` were not tested).
- **`ty`**: negotiates UTF-8; flat `initializationOptions` (any invalid key drops the whole object); does not support
  formatting (Python formatting uses CLI `ruff` or `ruff server` when `lsp` is set). **Trust (observed)**: in untrusted
  mode, reads `.venv/pyvenv.cfg` and `site-packages` directly without running Python or `uv`.
- **`ruff`**: negotiates UTF-8; pushes diagnostics (`Ruff`), resolves `fixAll` / `organizeImports` edits without running
  commands, formats (returning no edits on syntax errors), and omits syntax errors while `ty` is primary so errors aren't
  duplicated. **Trust (observed)**: `--untrusted-workspace` blocks `uv` execution even if `format.backend = "uv"` is set;
  note that CLI `ruff check` (used only on explicit check / lint-on-save when `ruff server` isn't serving the file) does
  write `.ruff_cache`.
- **Custom servers**: run their configured command verbatim with no sandbox, no env overrides, and empty `EditCommands`.

## Custom servers

Configured under Settings → Language Servers → Add Language Server… (`LSPAddCustom`, `LSPEditCustom`,
`LSPRemoveCustom`; removal needs no confirmation). `langserver` / `lsp.CustomSpec` validates: unique non-builtin `Name`
(≤ 64 chars), whitespace-split `Cmd` (direct exec, no shell expansion; paths with `/` must be absolute), 1–32 dot-prefixed
`Extensions` (≤ 16 bytes each) mapped to `languageId` (defaulting to extension without dot), `Folders: false` (one
process per root), and empty `EditCommands`.

- **Resolve precedence**: `lsp.Resolve` checks custom servers first (smallest name wins on ties), then built-ins in
  table order. A custom server can take extensions from a built-in (shown under "Taken over by other servers").
  Additional servers (`Spec.Extra`) never participate in `Resolve`.
- **The effective set**: `lspSpecSet` collects enabled built-ins (including `ruff`'s `ty`-dependent syntax-error option)
  and valid enabled custom servers. `Manager.SetSpecs` stops any server whose spec changed or left the set and keeps
  unchanged ones running; windows resync open tabs on the next beat.
- **User state only**: custom servers and command overrides come strictly from user `state.json` / Settings — never from
  `.code-workspace` files or repositories (`TestWorkspaceCannotDefineServers`).

## Orphaned processes

If Grove is killed (`SIGKILL` / crash), spawned servers are recorded atomically in `<state>/lsp/<pid>.json` (pid, start
time, executable) and removed on clean exit. On next startup, `CleanOrphans` runs once in the background (first spawn
waits up to 5 s) and kills (`SIGTERM` then `SIGKILL` after 500 ms on the process group) only processes that are still
running, have PPID 1, lead a process group of their own, and match both the start time and `argv[0]`. Reused PIDs or
servers with a live Grove parent are left alone.

## Document sync

`SyncLSP` runs in `BeginFrame` for visible tabs (fast path checks buffer pointer, version and path). Qualifying tabs
(UTF-8, writable, ≤ 2 MB, not hex / big / local-history) send `didOpen`, debounced 200 ms `didChange`, `didSave` (when
requested), and `didClose` (`LSPRelease` / `lspSweep` when the last tab on a buffer closes or reloads):

- **Incremental vs full**: servers requesting incremental sync (`change == 2`) get a single minimal range (`lsp.Diff`
  walking rope `Chunks` on the connection's write goroutine) unless another window's buffer was the last one sent for
  that URI (in which case full text is sent). Servers with `change == 0` get no `didChange` (and no `didOpen` either
  without `openClose`) and cannot format open buffers.
- **BOM and CR on disk**: open buffers strip BOM and normalize line endings to `\n`. For unopened files read from disk by
  servers, `lsp.TrimBOM` adjusts first-line columns for servers that count the BOM (`gopls`, `clangd`, `ty`, and custom
  servers; `tsserver` already excludes it), and bare `\r` counts as a line break.

## Features

### Go to Definition

`GoToDefinition` (`app/langclient/definition.go`) queries the ready primary server (`Process.LSPTimeout` 1.5 s), falling
back to name-based lookup on error, timeout or empty result. Stale replies (changed workspace, sequence, tab, buffer
version, repo or caret — allowing the click offset on `⌘`-click) are dropped. Up to 50 locations open directly (if 1) or
in the Command Palette sorted by this file → same repo → other repos → outside workspace. Locations outside all
workspace repos open hard read-only (`"Read-only · outside the workspace"`), while still syncing for further navigation.

### Hover

`LSPHover` caches 16 replies keyed by `(buffer, version, word start, registration, Server.News)`. `News` goes up whenever
what the server knows may have changed (any document or watched file it was told about, its state, the end of a progress
report such as indexing), since the answer can come from another file than the one hovered. `edHover` shows name-based hover
immediately and replaces it in place when the server replies (Markdown reduced to first code block + ≤ 4 KB plain text),
if the same word, tab version and card are still active.

### Diagnostics

`textDocument/publishDiagnostics` maps to the Problems panel (`lintSet{root, "lsp:"+name}`, up to 1,000/file and
10,000/server with oldest-file eviction; once a server reaches the cap its files are kept in eviction order in
`State.order`, so each further report pops from that list instead of sorting all of them again). Per-root servers store
problems under their process root so nested worktrees clear cleanly when stopped or removed. A diagnostic that can't be decoded
is dropped by itself (`decodePublish`); the others of that file are kept, and the log says how many were skipped.

- **Background conversion & anchors**: `problems.FromLSP` converts positions off the main thread against the diagnosed
  snapshot; open buffers keep one anchor per source (`LSPAnchor`: the snapshot and the positions in it) so edits move each
  source's squiggles independently (`docs.MoveDiagnostics` with `Snapshot.Since`). Unchanged republishes skip panel re-sorting.
- **Merging & default linter skip**: `saidBy` suppresses duplicate check-command rows matching a server diagnostic on the
  same line. While `ruff` is active on a Python file, the built-in default `ruff check` linter is skipped
  (`LintByLSP`, dropping prior default rows via `LSPDropCoveredLint`), while user-configured linters still run.
- **Staleness**: stopping, restarting, failing or disabling a server clears only that server's problems (per root for
  per-root servers).

### Completion

`lspComplete` queries the ready primary alongside instant snippet/word completion (also on trigger characters like `.`;
with `NoWordComplete`, only on `⌃Space`). Replies within `LSPCompleteTimeout` (800 ms) merge server items (`sortText`
order) ahead of snippets and remaining words (≤ 200 items) if only typing occurred at the same word start. Incomplete lists
re-query on subsequent characters (`LSPTick`).

- **Accepting & resolve**: `AcceptCompletion` applies main edit (replace range for `InsertReplaceEdit`) plus
  `additionalTextEdits` (auto-imports) in one `Buf.Edit` undo step, expanding snippet tab stops via `snippets.Expand`.
  `ResolveCompletion` fetches documentation/details on beat for the selected item (`ui/lspcompl.go` places the doc panel
  without shifting the list). For servers that deliver auto-imports only via resolve (`typescript-language-server`),
  `lateEdits` applies edits before the inserted identifier if the preceding text is untouched, in the completion's own undo
  step unless something was edited since.

### Signature Help

`editor.signatureHelp` (`⇧⌘Space`, `app/langclient/lspsig.go`) or typing trigger characters (`(`, `,`, accounting for
auto-paired `)`) scans back ≤ 8 KB for the enclosing `(` (`callOpen`) and displays a `Keyboard` tip (`sigCard` in
`ui/lspsig.go`, highlighting the active parameter). With several overloads the card says `1/2`, and `↑` / `↓` go through
them (`StepSignature`, asked from `edWire.intercept` after the completion list, which has these keys first); the picked one
stays while you type on in the same call. Retriggers while moving within the call; closes on `Esc`, leaving the call or
non-typing edits.

### Outline and workspace symbols

`lspOutlineTick` fetches document symbols once per buffer version (`Doc.SetServerOutline`, nesting Go `(*T).M` methods
under their type), keeping the last server tree while typing and falling back to `internal/outline` when unavailable.
`⌘T` (`#`) shows name-based index matches immediately and appends deduplicated server workspace symbols after
`LSPSymbolDelay` (150 ms).

### Implementation, type definition and references

`Server.Locate` asks for a definition, an implementation or a type definition; `lspLocate` runs the three the same way (one
place opens; several implementations are listed in the sidebar's Search page, several definitions in the Command Palette).
Only a definition falls back to names; `F12` with the caret on no name says so (`GoToDefinitionHere`), a `⌘`-click there stays quiet. Go to
Implementation (`⌘F12`) and Go to Type Definition need a server, and say so when it finds nothing.

`FindReferences` (`⇧F12`, `LSPRefTimeout` 5 s) lists up to 1,000 server references in the sidebar's Search page, with the
server's name in the line above them, and falls back to searching by name there (with a toast on empty/error/timeout). See
[References and implementations in the Search page](editor.md#references-and-implementations-in-the-search-page).

### When no server can answer

Rename Symbol, Code Actions, Go to Implementation, Go to Type Definition and Signature Help have nothing to fall back to.
`lspwhy.go` works out why one of them can't run (`lack`) and words it twice: short after the dimmed command in the Command
Palette and the context menu (`XxxWhy`: "gopls is turned off"), and in full when its key is pressed or it is picked (`sayLack`:
"Rename needs gopls, which is turned off"), with the button that helps. That is **Enable** for a server that is off, **Copy Install
Command** for one that isn't on this Mac and **Restart** for one that failed or was stopped; one that is starting only says so. A
language no built-in server handles (`lspCouldUse` looks at every known server, on or off) says that too. The commands have `Tells`
set, so `Run` does the telling and `RunKey` runs them for a key that would otherwise do nothing.

After **Enable** (`State.wants`), a program that can't be found is reported at once instead of at the next key press. Once the
install command has been copied, the next press looks for the program again (`LSPRestart`).


### Watched files

When a ready server registered watched-file globs (`client/registerCapability`), `LSPFilesChanged` walks changed
directories in the background (skipping dot directories and `node_modules`) to classify `Created` / `Changed` /
`Deleted` files, `LSPFilesListed` catches moved files whose mtime didn't change, and branch switches or > 5,000 changes
(> 50,000 walked) trigger `ReloadRoot` (drop+re-add workspace folder, or restart).

### Progress

`lsp/progress.go` tracks `$/progress` tokens and formats the newest active item (≤ 80 chars, throttled to 250 ms) into
`Status.Progress`, driving the fixed-width spinner and tooltip in the status bar and settings page.

## Write operations

Rename Symbol (`editor.rename`, `F2`), Code Actions (`editor.codeAction`, `⌘.`) and `lsp` formatting are gated behind
explicit user actions.

### The single apply path (`app/langclient/lspedit.go`)

Every `WorkspaceEdit` (from rename, code actions or server-sent `workspace/applyEdit`) passes through
`applyWorkspaceEdit` → `planEdit`, which validates **every** file before changing anything (any error rejects the whole
edit with a toast):

- Refuses all `ResourceOps` (create / rename / delete), non-local or outside-workspace paths, `.git` paths, missing files,
  symlinks escaping the repo root, duplicate files (after `EvalSymlinks`), overlapping / out-of-range edits, and
  unopened files totaling > `Env.MaxRefactorBytes` (64 MB).
- Matches open tabs by `os.SameFile` (catching symlinks and alternate case): requires open tabs to be writable and at the
  exact version the server saw (or unmodified and current on disk if not synced to the server). Unopened files must be
  regular, writable, UTF-8, ≤ 2 MB, not dirty in another window, and round-trip cleanly.
- Single open-file edits apply directly as one `Buf.Edit` (unsaved, `⌘Z` undoes). Wider edits open the refactor preview.

### Refactor preview

`docs.RefactorPreview` (`ui/refactor.go`): one pinned read-only tab per window showing the summary bar, repository-grouped
file list (files open in a tab carry the `Editor` tag; the others are written to disk) and selected file diff
(`"Now ↔ After refactor"`). It opens at the file the action started in (`openRefactor`), or the first one when that file
isn't part of it. That nothing has changed yet is said once, in the bar (`RefactorEffect`: a full sentence, or a short one
with only the counts when the bar is too narrow for it on one line); there is no toast.

`RefactorWhy` checks the open files on every beat, and `recheck` marks each file that no longer matches (`refactorFile.stale`),
so the list shows which ones changed, not just the first. A rename can then be worked out again in place:
**Recalculate** (`RedoRefactor`) follows the name through the edits made since (`renameRedo.now`), asks the server once more
and refills the same tab. It is refused, and the preview stays as it is, when the old name is no longer there, its tab was
closed or the server says no. A code action can't be repeated that way, because its edit belongs to the text it was offered
for; its reason says to choose it again.

Clicking **Apply** (`ApplyRefactor`) re-verifies every tab version, path, permission and unopened-file SHA-256 (`recheck`).
Open files update in memory (unsaved); unopened files write atomically (`files.WriteAtomicNoSync`) keeping encoding, BOM
and line endings (line breaks in the new text, `\n`, `\r\n` or a lone `\r`, take the file's line ending,
`textenc.LineEnding`: the one most of its lines have; in open buffers they become `\n` and the buffer gives each the
ending of the line it splits),
record local history (`history.WhyRefactor`), log to Output, refresh repos (`WhyFileOp`), and put original bytes (≤ 20 MB)
on the undo stack of `"Undo Last Replace or Refactor…"` (`app/replaceundo.go`). If a disk write fails mid-apply, earlier edits remain,
subsequent files stop, an alert names the failed and skipped files, and undo covers only what was written.

### Rename Symbol

`RenameSymbol` (`app/langclient/lsprename.go`) runs `prepareRename` (1.5 s timeout, rejecting ranges that don't match
`identAt`), opens the rename box under the name (`EditBox`, see
[editor.md](editor.md#rename-and-code-actions-at-the-caret)), then sends `textDocument/rename` (`LSPEditTimeout` 10 s) into
`applyWorkspaceEdit`. A name that is empty, has a space in it or starts with a digit isn't sent. When the server refuses, the
box stays with the name in it and the server's reason under it.

### Code Actions

`CodeAction` (`app/langclient/lspaction.go`) queries all ready attached servers concurrently (waiting up to
`LSPActionGrace` 1.5 s after the first non-empty response) and lists the actions in a menu at the caret, grouped into
Quick Fix, Refactor, Source Action and Other, each group's preferred ones first (with the server's name when several
answered). Disallowed command-only actions are omitted; disabled actions stay visible with their reason; an action that
needs `codeAction/resolve` is resolved once it is picked, with the menu open and its row busy.

`Spec.EditCommands` is the strict per-server allow-list of edit-producing commands:

- `typescript-language-server`: `_typescript.applyRefactoring` (verified against `tsls` 6.1.0 + TS 6.0.3).
- `clangd`: `clangd.applyTweak` (verified against Apple `clangd` 21).
- `gopls`, `rust-analyzer`, `ty`, `ruff`, and all custom servers: empty (edits come directly or via `codeAction/resolve`).

### The `workspace/applyEdit` gate

`Server.ExecuteCommand` opens a one-shot token (`EditTokenTTL` 10 s) bound to that server process, the invoking window
(`cmdBy`) and the wire document version. Only the first matching `workspace/applyEdit` consumes it and routes into
`applyWorkspaceEdit` (replying with the real outcome within `ApplyEditTimeout` 2 min); unsolicited, expired, cross-server
or stale edits are refused immediately with `applied: false`.

### Formatting with `lsp`

Setting a language's formatter to `lsp` (`app.FormatLSP`, `lspFormat`) sends `textDocument/formatting` with the file's
indentation to the first attached server that supports formatting (primary first, e.g. `ruff` when paired with `ty`),
applying edits as one undo step if the buffer version is unchanged. A file that only an editable diff holds (no tab of its
own) isn't synced otherwise: it is opened in the server for this one request and closed right after. There is no fallback
to external commands (Format on save still saves).

## Settings and status bar

- **Settings → Language Servers** (`ui/lspsettings.go`): lists the six built-ins followed by Custom Servers and `"Add
  Language Server…"`. A row's short state is empty while the server is off or has no file to serve
  (`lspShortState`). Expanding a row shows its trust note first (`lspWarns`), what differs from the other servers
  (`lspDescs`; what they all do is written once at the bottom of the page), command override (saved on Return, blur or window
  close via `lspPageState.cmds` — never mid-typing), status line with progress / PID / 5-second background RSS
  (`LSPMemory`: `procs.Memory` of its process group) / install command + Copy when missing, taken-over extensions, and per-root
  process rows. Stop is there only while a process runs, Restart once it has been started, or when the command is missing.
- **Status bar & commands** (`ui/lspstatus.go`, `app/lspcommands.go`): appears when an enabled server covers the current
  tab (`"ty, ruff"` when multiple attach), with spinner on startup/progress, red dot on failure, tooltip details, and
  menu for Restart / Stop / Show Language Server Log / Language Server Settings…. Palette commands cover Restart All,
  Stop All, Show Log and per-built-in toggles.

## Testing

Tests never touch real language servers, the network or the login shell by default (`internal/ui`'s `TestMain` installs a
failing spawner and empty `PATH`):

- **Client unit tests (`internal/lsp`, `internal/lsp/lsptest`)**: framing, UTF-8/UTF-16 positions, login env, Manager
  lifecycle/sharing/backoff/idle-stop with a manual clock, `CustomSpec`/`Resolve`/`Extras`, `WorkspaceEdit` parsing,
  allow-list and `workspace/applyEdit` gate, and real-process orphan cleanup (`orphan_test.go`).
- **Module tests (`internal/app/langclient/host_test.go`)**: symbol index, word completion, merging, diagnostic routing
  and cache cleanup against a fake `Host`.
- **Multi-repo & UI integration tests (`internal/app/lsp*_test.go`, `internal/ui/lsp*_test.go`, `refactor_test.go`)**:
  `testutil.ThreeRepos` coverage of primary + additional servers (`ty` + `ruff`), custom per-repo servers, refactor
  preview / partial write failure / undo, `TestAccessLabels`, and `WORKBENCH_SHOT` screenshots (`TestScreenshotLSP*`).
- **Real-server smoke & trust tests (`WORKBENCH_LSP_REAL=1`)**: `TestRealGopls`, `TestRealClangd`,
  `TestRealRustAnalyzer`, `TestRealTSServer` (needs `WORKBENCH_LSP_TYPESCRIPT` for functional checks; trust check runs
  without it), `TestRealTy`, `TestRealRuff` and `TestRealLoginEnv` in `internal/lsp/`. All run in temporary `HOME`/cache
  directories, assert zero repository modifications and clean process exit. Run after changing `internal/lsp`, a built-in
  spec or upgrading a server.
- **Memory accounting**: `tools/measure` reports child language servers separately (`lsp_procs`, `lsp_rss_bytes`); Grove's
  100 / 300 MB budget applies to the Grove process only.

## Deliberate boundaries

Not supported: `WorkspaceEdit` resource operations (create / rename / delete files — refused as a whole), server commands
outside `EditCommands`, range or on-type formatting, background indexing in `clangd`, preventing `tsls` from loading a
repository's `node_modules/typescript`, primary-only features on additional servers, custom additional servers, or
installing language servers automatically.
