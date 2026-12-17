# Language servers

[← Architecture overview](../architecture.md)

Optional language-server support: six built-in servers (`gopls`, `typescript-language-server`, `clangd`, `rust-analyzer`,
`ty`, `ruff`, see [Servers](#servers)) plus custom servers the user adds in Settings (see [Custom servers](#custom-servers)).
They give Go to Definition, hover, diagnostics, completion, Signature Help, the outline and workspace symbols and Find
References; the write operations (Rename Symbol, Code Actions and formatting) go through validation, a preview and undo
(see [Write operations](#write-operations)). One file can be served by a primary server plus additional ones, as `ruff
server` runs alongside `ty` (see [Primary and additional servers](#primary-and-additional-servers)), and processes left
behind by a killed Grove are cleaned up (see [Orphaned processes](#orphaned-processes)). The name-based lookup of [editor.md](editor.md#go-to-definition-completion-hover-find-references)
stays the fallback whenever a server is off, missing, not ready, wrong or slow. Everything is off by default, and with every
server off Grove behaves exactly as without this support. A server's edits change files only after an explicit user action
(F2 and Return, choosing a code action, Apply in the preview, Format Document or a save with `lsp` formatting), and a server's
`WorkspaceEdit` never touches a file outside the workspace's repositories.

## Packages

| Package | Contents |
|---|---|
| `internal/lsp/` | The client: the standard library and small UI-free packages such as `linediff` and `shellrun` only (no `app`, `ui` or mygo UI packages). `jsonrpc.go`: Content-Length framing, `Conn` (calls with context, `$/cancelRequest` on timeout, 16 MB message cap). `proto.go`: the hand-written protocol subset. `pos.go`: `Text` (a byte-offset view that `editor.Snapshot` satisfies) and UTF-8 / UTF-16 position conversion. `diff.go`: the incremental `didChange` range. `requests.go` / `results.go`: completion, resolve, signature help, document / workspace symbols and references, and their results reduced to plain types. `watch.go`: watched-file registrations and `FilesChanged` / `ReloadRoot`. `progress.go`: `$/progress`. `env.go`: the login environment and `LookPath`. `proc.go`: `Spawner` / `ExecSpawner` (direct exec, own process group; `EarlyExitError` for a server that quits during start-up, with the first stderr line). `orphan.go`: the per-process pid records and `CleanOrphans`. `server.go`: one server process and its state machine. `manager.go`: `Manager`, which shares processes between windows. `spec.go`: the built-in `Specs` (with each server's `EditCommands` allow-list), `Custom` / `CustomSpec` / `ValidateCustom` for custom servers, and `Resolve`. `edits.go`: `WorkspaceEdit` parsing (both `changes` and `documentChanges`, resource operations reported but never applied) and `ResolveEdits`. `write.go`: prepareRename, rename, code actions and resolve, formatting, `ExecuteCommand` and the `workspace/applyEdit` gate. The package only asks and parses; it never changes a file or a buffer |
| `internal/lsp/lsptest/` | A fake language server for tests (in-process `Spawner`, or the test binary re-executed as a real process), a fake `Env` and a manual `Clock` |
| `internal/app/langclient/` | The editor's language features, with or without a server (see [app.md](app.md#modules-as-subpackages)); the rows below are its server side. `mod.go` is the `Host` it needs from the window, `env.go` the process seams and time limits (`Env`, embedded in `app.Process`) |
| `internal/app/langclient/lsp.go` / `lspsync.go` | Wiring into Grove: the shared `Hub`, settings, status, commands (`lsp.go`); document sync, definition, hover, diagnostics (`lspsync.go`) |
| `internal/app/langclient/lspmem.go` | `LSPSetCommand` and `LSPMemory` (process-group memory for the settings page) |
| `internal/app/langclient/lspcustom.go` | Adding, editing and removing custom servers (`LSPAddCustom`, `LSPEditCustom`, `LSPRemoveCustom`, `LSPCustomErrorText`) |
| `internal/app/langclient/lsporphan.go` | Runs `lsp.CleanOrphans` once per process and holds back the first spawn until it is done |
| `internal/app/langclient/lspcomplete.go` | Completion: merging, incomplete lists, accepting, resolve; `LSPTick`, run before every beat for the tabs on screen |
| `internal/app/langclient/lspsig.go` | Signature Help (`editor.signatureHelp`, ⇧⌘Space) |
| `internal/app/langclient/lspsym.go` | The server's outline, workspace symbols in ⌘T, Find References |
| `internal/app/langclient/lspwatch.go` | Telling servers about files changed on disk |
| `internal/app/langclient/lspedit.go` | The single path that applies a server's `WorkspaceEdit`: validation, the refactor preview's plan, Apply, server-sent `workspace/applyEdit` |
| `internal/app/langclient/lsprename.go` / `lspaction.go` / `lspformat.go` | Rename Symbol (F2), Code Actions (⌘.), formatting when a language's formatter is `lsp` |
| `internal/ui/lspstatus.go` | The status bar item and its menu |
| `internal/ui/lspsettings.go` | The Settings → Language Servers page |
| `internal/ui/lspcompl.go` | ged's completion rows for server items and the documentation panel |
| `internal/ui/lspsig.go` | ged's Signature Help card |
| `internal/ui/refactor.go` | The refactor preview tab: its bar, the file list grouped by repository, the diff |

## Ownership and the multi-repository model

There is one `lsp.Manager` per Grove process, held by `app.Windows` and shared by every window (an `App` without a registry,
as in tests, makes its own). Each window is a subscriber (`Manager.Subscribe`, owner = the workspace's `*langclient.State`): it registers the documents it
has open and gets diagnostics and state changes back through callbacks, which it forwards to its main thread with the
`a.W.Update` captured at subscription time. Results that come back after the window switched workspaces are dropped
(each request captures `wsScope(a)`, and the old `Workspace`'s ctx is cancelled on every switch).

Servers are shared by key (spec name, command, extra environment). `gopls`, `typescript-language-server`, `rust-analyzer`
and `ty` set `Folders`, so one process serves every repository root in every window: the workspace folders are the
union of the roots the windows registered, and roots are added and removed with `workspace/didChangeWorkspaceFolders` as
repositories are opened, removed or a window closes (`LSPDropRoot`, `LSPDetach`). A server that announces workspace
folders but not change notifications is restarted to take a new root. A server that doesn't announce workspace folders at
all (`typescript-language-server` 6.1.0) only reads `rootUri`, which is the first root and doesn't change, so it isn't
restarted: files under the new root simply go to the same process (tsserver finds each file's project by its nearest
`tsconfig.json` anyway). `clangd` and every custom server don't:
they get one process per root, started only in roots where a matching file is actually open (clangd doesn't announce
workspace folders, and a custom server isn't assumed to support them). The settings page lists one line per process.
When no window wants a per-root server any more (its repository was removed from every window that had it, or those
windows closed: `DropRoot` / `Detach` leave it with no documents and no folders), the Manager stops it and drops it from
its table, so the settings page loses that line; opening a file under that root again creates a new `Server`.
This follows the first principle in AGENTS.md: every repository is served at once and there is no "current repository" for
language servers. Worktrees are separate roots, so a server loads each open worktree separately and memory grows with the
number of open worktrees; the settings page says so.

### Primary and additional servers

A file has at most one **primary** server and any number of **additional** servers. The primary is the one
`lsp.Resolve` picks (see [Resolve precedence](#resolve-precedence)); an additional server is a built-in whose spec has
`Extra` set (only `ruff` today). An additional server never owns a file: `Resolve` and `SpecFor` skip it, so it never
decides which server a file belongs to and never takes an extension from anyone. `lsp.Extras(specs, path, lang)` lists
every enabled additional server whose `Langs` include the editor's language and whose `LangIDs` cover the extension, and
each attaches whether or not there is a primary, and whatever
the primary is (a built-in or a custom server). Only built-ins can be additional; custom servers are always primary
candidates and there is no setting to change that.

On the app side a document's registration (`lspReg`) holds the primary (`srv`, possibly nil) and `extras` (`lspSide`: server
and spec); `servers()` lists them primary first. What goes where:

| Request | Goes to |
|---|---|
| `didOpen`, `didChange`, `didSave`, `didClose` | every attached server |
| Watched files | every running server on that root whose registered globs match, as before (`Manager.FilesChanged`) |
| Diagnostics | every server publishes its own; stored per server and cleared per server (see [Diagnostics](#diagnostics)) |
| Code Actions | primary and additional servers at once, merged primary first (see [Code Actions](#code-actions)) |
| `lsp` formatting | the first attached server that can format, primary first (see [Formatting with `lsp`](#formatting-with-lsp)) |
| Definition, hover, completion, Signature Help, outline, workspace symbols, references, rename, progress in the status bar | primary only |

When only additional servers are attached (ty off, ruff on), primary-only features fall back as if there were no server
(name-based lookup); Code Actions and formatting still use ruff, and Rename Symbol says "ruff doesn't support renaming".

## Lifecycle

- **Lazy start.** Nothing starts at launch. `Manager.Ensure` starts a server the first time a visible tab of its language
  is synced (see below). States: `idle` → `starting` → `ready`, plus `failed`, `disabled`, `missing` and `stopped`.
- **Environment.** Apps started from the Dock get launchd's minimal `PATH`, so the client runs the login shell once
  (`$SHELL -lc`, or the Shell setting) and parses `env -0` after a marker, ignoring whatever rc files print. The result is
  cached for 10 minutes (`EnvTTL`). The executable is resolved with `LookPath` against that `PATH` and exec'd directly, never
  through a shell. Not found → `missing` (logged once per run in the Output tab with the install command: `Hub.noted`),
  and the client doesn't look again until Restart, which also clears the environment cache so a freshly installed server
  is found. The app keeps the "Not found" status in `Hub.missing` (so an idle server still shows it) and clears it on
  Restart, when the server's spec changes (`Hub.apply`) and when the server reaches any state other than `idle` /
  `missing`; the once-per-run log flag stays.
  The login shell runs without holding the cache lock: concurrent callers wait for the one running (or for their own
  deadline), and `Reset` returns at once and only makes the running result stale, so Restart never waits for a slow rc file.
  A changed Shell setting reaches the shared `Manager` the next time a window uses it (`lspHub` → `Manager.SetShell`,
  which drops the cache like `Reset`): servers started or restarted after that are looked up on the new shell's `PATH`.
- **Start-up.** Getting the environment, spawning and `initialize` share one deadline (`InitTimeout`, 30 s). The client offers
  UTF-8 and UTF-16 positions and uses whatever the server picks.
- **Idle stop.** When a server has had no registered document for the idle time (Settings → Language Servers, default 10
  minutes, 1–240), it is shut down; the next file of that language starts it again.
- **Crashes.** An unexpected exit is retried with backoff (1, 2, 4, 8 s) while documents are registered. Five crashes within
  five minutes → `disabled` until Restart.
- **Bad frames.** A header with a bad or missing `Content-Length`, a body shorter than its length, a message over the 16 MB
  cap or a body that isn't JSON is a `FrameError`: the stream can't be resynchronized, so `Conn` closes with it,
  `watchConn` kills the process and it counts as a crash (backoff restart, the error shown with the status). Lines before
  a header (a shell profile printing to stdout, a server's log line) aren't frames and are still skipped, even when such a
  line happens to contain `Content-Length:`: a valid `Content-Length` that follows replaces the bad one. A body that is
  JSON but has a field of the wrong type (`"method": 5`, an `error` that is a string) is still in step: it is logged and
  dropped alone, and a reply whose `error` can't be read fails its request.
- **Closed streams.** A connection that ends without a bad frame (EOF on stdout, a write to a closed stdin) usually means
  the process is exiting, and `watch` handles that. If the process is still running a second later (it or a wrapper
  closed the protocol pipes), `watchConn` kills it and it counts as a crash too, with the closed connection as the
  reason, instead of staying "Running" while every request fails.
- **Stopping.** `shutdown` → `exit` → `SIGKILL` of the whole process group within `StopTimeout` (1 s), so child processes
  such as `tsserver` go too. Stop (status bar menu, settings page, Command Palette "Stop All Language Servers") keeps a server
  stopped until Restart. On quit, `Windows` calls `StopAll` once.
- **Early exit.** A server that exits before answering `initialize` (a wrong flag in a changed command, a rustup proxy
  without the component installed) fails with `EarlyExitError`, which carries the exit status and the first non-empty
  stderr line. The settings page shows it as "Exited right after starting (exit status 1): *line*"; crashes and failed
  initialization are shown as "Quit unexpectedly: …" / "Initialization failed: …" (`lspStatusErr`, translated, without the
  package's internal prefix).
- **Settings changes.** `SettingsChanged` copies settings to every window and calls `LSPCheckSettings`. The first window to see
  a change applies it to the shared Manager (`Hub.apply`), which hands the Manager the new effective set with
  `SetSpecs` (see [The effective set](#the-effective-set)): servers that left the set are stopped; servers that joined it
  are restarted (clearing `stopped` / `missing` and the environment cache); the idle time is updated. Each window then
  resyncs (`lspResync`): registrations held by a server that left the set are closed and its problems cleared, and every
  other registration is decided again on the next beat, so already-open files move to the server that now handles them.

## Servers

| Server | Command (built-in) | Settings and environment | Processes | `EditCommands` | Verified against the real server |
|---|---|---|---|---|---|
| `gopls` | `gopls` | `GOPROXY=off`, `GOFLAGS=-mod=readonly`, `GOTOOLCHAIN=local`; no links in hover, vulncheck off, every code lens off, `node_modules` skipped | One shared | none (every code action carries its edit, or gets it from resolve) | Yes, gopls 0.21.1 (`TestRealGopls`) |
| `typescript-language-server` | `typescript-language-server --stdio` | automatic type acquisition off, `tsserver` capped at 1536 MB, logging off, no `--allowLocalPluginLoads` | One shared (it doesn't announce workspace folders) | `_typescript.applyRefactoring` | Yes, typescript-language-server 6.1.0 with TypeScript 6.0.3 on Node 22.23.5 (`TestRealTSServer`); it doesn't work with TypeScript 7 |
| `clangd` | `clangd --background-index=false --log=error` | no background index (nothing written to `.cache/clangd`), no `--query-driver` (no compiler named in `compile_commands.json` is run) | One per root | `clangd.applyTweak` | Yes, Apple clangd 21 (`TestRealClangd`) |
| `rust-analyzer` | `rust-analyzer` | `CARGO_NET_OFFLINE=true`, `RUSTUP_AUTO_INSTALL=0`, and `RUSTC_WRAPPER=`, `RUSTC_WORKSPACE_WRAPPER=`, `RUSTC=rustc` (they override a repository's `.cargo/config.toml`); `cargo.extraEnv` `CARGO_NET_OFFLINE`; build scripts, proc macros, check on save and cache priming off | One shared | none (code actions carry their edit after resolve) | Yes, rust-analyzer 1.90.0 with cargo 1.90.0 through rustup 1.28.2 (`TestRealRustAnalyzer`) |
| `ty` | `ty server` | initialization options `untrustedWorkspace: true`, `diagnosticMode: openFilesOnly`; no settings | One shared | none (its only command is `ty.printDebugInformation`) | Yes, ty 0.0.112 (`TestRealTy`) |
| `ruff` (additional) | `ruff server --untrusted-workspace` | no initialization options, except `{"settings": {"showSyntaxErrors": false}}` while the built-in `ty` is the primary for `.py` (`RuffNoSyntaxErrors`); `.py`, `.pyi`, `.pyw` → `python` | One shared | none (quick fixes carry their edit; Fix All and Organize Imports get it from resolve) | Yes, ruff 0.17.6 (`TestRealRuff`) |

The language each built-in serves follows mygo's language names (`Spec.Langs`); file ownership follows the extension table
(`Spec.LangIDs`). mygo has no Objective-C language, so `.m` / `.mm` count as "C++" in the editor while clangd still gets
`objective-c` / `objective-cpp` as the languageId. Each built-in's install command is shown when it isn't found
(`xcode-select --install`, `rustup component add rust-analyzer`, `npm install -g typescript-language-server typescript@6`,
`uv tool install ty@latest`, `uv tool install ruff@latest` …); Grove never runs it.

### Findings from real clangd

`TestRealClangd` (with `WORKBENCH_LSP_REAL=1`; two C projects in `t.TempDir()`, one with `compile_flags.txt` and one
without, `HOME` pointed at a temporary directory; edits are only checked in memory) found:

- It is ready about 50 ms after spawning, with one process per root.
- It accepts the offered `utf-8` position encoding; ranges on a line with CJK text and an emoji come out right.
- Quick fixes (fix-its) carry their edit directly; Grove never needs `clangd.applyFix`.
- Refactors (tweaks such as "Extract subexpression to variable" or "Swap operands") come as a bare `clangd.applyTweak`
  command; executing it makes clangd send exactly one `workspace/applyEdit`, which goes through the gate like any other.
- Without a background index, rename only reaches open files: a declaration in a header that isn't open isn't edited.
  Find References likewise sees open files and the headers they include.
- Formatting works without a `.clang-format` file.
- Nothing is written into the repositories; in particular there is no `.cache` directory.

### Findings from real rust-analyzer 1.90.0

`TestRealRustAnalyzer` (with `WORKBENCH_LSP_REAL=1`; three crates in `t.TempDir()`: one with a `Cargo.lock`, one whose
`Cargo.lock` is stale and which has a path dependency on the third, which has no `Cargo.lock`; `HOME`, `CARGO_HOME` and
`XDG_*` point at a temporary directory and `RUSTUP_HOME` at the real `~/.rustup`, whose timestamps and `~/.cargo`'s are
compared before and after; edits are only checked in memory) found:

- The process is ready in about 150–250 ms and the first diagnostics arrive after 3–8 s (cargo runs first). One process
  serves the three roots; it accepts didChangeWorkspaceFolders.
- It accepts the offered `utf-8` position encoding; the native diagnostic E0107 ("expected 1 argument, found 0") has the
  right range on a line with CJK text and an emoji. Type mismatches (an experimental diagnostic) aren't reported.
- Definition into a file that isn't open and across the path dependency, hover with the doc comment, completion with
  resolve, signature help, document and workspace symbols (across roots), references and rename all work. Rename returns
  `TextDocumentEdit`s with versions for open files and without for closed ones.
- References and rename miss a use inside `println!`'s arguments (`helper(3)` stays unchanged). This was seen with an empty
  `CARGO_HOME`, where the sysroot's `cargo metadata` fails offline and rust-analyzer falls back to `--no-deps`; `std`'s
  macros still resolve (hover on `println!` works). The rename preview shows what will change.
- Code actions (Extract into variable / function, Replace qualified path with use, Inline macro …) come without an edit and
  get it from `codeAction/resolve`, without a command. None of its commands is executed.
- Formatting runs rustfmt and gives the expected text.
- cargo calls, logged through a wrapper: `cargo metadata … --lockfile-path <temp>/Cargo.lock -Zunstable-options` (so the
  repository's `Cargo.lock` is never written, even when stale, and none is created), then the sysroot's metadata, then
  `cargo rustc -- --print cfg` and `--print target-spec-json`; the sequence runs three times at startup.
  `cargo.metadataExtraArgs` doesn't exist in this version (it was dropped from the settings), and `cargo.extraArgs` isn't
  passed to `cargo metadata`, so `--locked` can't be added.
- Nothing is written into the repositories (no `target/`), into the real `~/.cargo` or `~/.rustup`.

Trust experiments (deterministic, kept in the test as `realRATrust`):

- A repository `.cargo/config.toml` with `[build] rustc-wrapper = "tools/wrap.sh"` makes cargo run the wrapper (for
  `rustc -vV` and `--print` calls) when the three variables aren't set; so does `[build] rustc = "tools/rustc.sh"`. With
  the built-in `RUSTC_WRAPPER=`, `RUSTC_WORKSPACE_WRAPPER=`, `RUSTC=rustc`, neither runs and analysis still works.
- Checked by hand, not kept as a test: a `rust-toolchain.toml` with `[toolchain] path = "tc"` (relative) is refused by
  rustup ("invalid path toolchain"), but an absolute `path` makes the rustup proxy run `<path>/bin/rust-analyzer`, a
  program the repository chooses. A `channel` that isn't installed fails with "toolchain … is not installed" and, with
  `RUSTUP_AUTO_INSTALL=0`, nothing is downloaded and `~/.rustup` is unchanged.
- Not tried: other cargo configuration that can run programs (`[target.<triple>] runner` or `linker`, `[alias]`,
  `[env]`, credential providers). rust-analyzer doesn't build or run, so most shouldn't apply, but this isn't verified.

### Findings from real typescript-language-server 6.1.0

`TestRealTSServer` (with `WORKBENCH_LSP_REAL=1`; `HOME`, `XDG_*` and the npm cache in a temporary directory). The functional
part needs a TypeScript package with `lib/tsserver.js` in `WORKBENCH_LSP_TYPESCRIPT`, which the test links as the first
root's `node_modules/typescript`; it ran against TypeScript 6.0.3:

- TypeScript 7 (7.0.2 was tried as the global package) is native and has no `lib/tsserver.js`; typescript-language-server
  6.1.0 then fails to initialize ("Could not find a valid TypeScript installation"). It looks for TypeScript in the
  `tsserver.path` initialization option, then in `node_modules/typescript` under `rootUri` only (the first root), then
  next to itself. That's why the install hint is `npm install -g typescript-language-server typescript@6`.
- Ready in about 300–550 ms. It doesn't announce workspace folders, so the client no longer restarts it when a root is
  added (see [Ownership](#ownership-and-the-multi-repository-model)); files under roots added later get diagnostics from
  the same process.
- No position encoding is negotiated (UTF-16); diagnostic 2322 has the right range on a line with CJK text and an emoji.
- Right after startup, tsls answers from a `partialSemantic` tsserver that only knows open files: a rename started then
  only edited the open file once. After the project loaded (diagnostics arrived), rename at the declaration edits both
  files, closed ones without a version. A rename started at an import alias renames only the alias (`helper as twice`).
- Definition through an import, hover, completion (with resolve), signature help, document symbols and references work.
  Workspace symbols only search the project of the most recently opened file: with `util.ts` in the first root opened last
  its symbols are found and `other.ts` (another root, open) isn't; after reopening `other.ts` it's the other way round.
- Refactors (Extract to constant / function, Move to a new file …) carry only `_typescript.applyRefactoring`; executing
  one makes it send one `workspace/applyEdit` with the edit for the current file, which goes through the gate. Other
  commands (`_typescript.organizeImports`, `_typescript.applyCodeActionCommand` …) aren't executed.
- Formatting works (`export function helper(x: number): number { return x * 2 }`).
- Nothing is written into the repositories or `HOME` (no `.log` files); the server and its two tsserver children exit
  on stop.

Trust experiment (deterministic, kept in the test as `realTSWorkspaceTS`, needs only typescript-language-server and Node):
a repository with a fake `node_modules/typescript` (`package.json` version 5.4.0 and a `lib/tsserver.js` that records its
arguments) gets that file **run by node**, twice (the semantic and the `partialSemantic` server), as soon as a `.ts` file
is opened. Grove can't prevent this without giving `tsserver.path` (which would ignore every repository's own TypeScript
version), so the settings page says to turn it on only for trusted repositories.

### Findings from real ty 0.0.112

`TestRealTy` (with `WORKBENCH_LSP_REAL=1`; three projects in `t.TempDir()`, `HOME` and `XDG_*` in a temporary directory,
`VIRTUAL_ENV`, `CONDA_PREFIX`, `PYTHONHOME`, `PYTHONPATH` and `UV_PROJECT_ENVIRONMENT` unset, and marker scripts named
`python`, `python3` and `uv` first on `PATH`) found:

- Ready in about 50 ms, one process for the three roots, with didChangeWorkspaceFolders; it accepts `utf-8`; diagnostics
  are pushed (`invalid-assignment` with the right range after CJK text and an emoji).
- Global options are read flat from `initializationOptions` (`untrustedWorkspace`, `diagnosticMode`); one invalid value
  (for example `experimental.useUv: true` instead of `"off"`, `"scripts"` or `"on"`) makes it drop the whole object with
  "Failed to deserialize initialization options", so the test checks that line is absent. Per-folder settings come from
  `workspace/configuration` section `ty`, where Grove answers `null`; it doesn't handle didChangeConfiguration.
- Definition into a closed file, hover with the docstring, completion, signature help, document and workspace symbols
  (across roots), references and rename (open and closed files) work. The quick fix "Ignore 'invalid-assignment' for this
  line" carries its edit; there's no codeAction resolve and its only command is `ty.printDebugInformation`.
- It has no formatting: with only ty, `lsp` as Python's formatter gives "ty doesn't support formatting". By default Python
  formatting and checks stay with the ruff command line (Settings → Formatting): `ruff format - || black -q -` and
  `ruff check --output-format concise {file}`. With `ruff` turned on, `lsp` formatting goes to `ruff server`, and the
  built-in `ruff check` linter is skipped for the files it serves (see [Findings from real ruff](#findings-from-real-ruff-0176)).
- Nothing is written into the repositories.

Trust experiments (deterministic, kept in the test as `realTyTrust`): a project with `.venv/pyvenv.cfg`,
`.venv/bin/python` and `python3` marker scripts, and `[tool.ty.environment] python = ".venv"` in `pyproject.toml`. ty
finds the environment by reading `pyvenv.cfg` and `site-packages` and runs none of the markers, neither the venv's
interpreter nor `python` / `python3` / `uv` on `PATH`, with `untrustedWorkspace` true (built-in) or false, with
`experimental.useUv: "on"` while untrusted, and with `"scripts"` while trusted. Only trusted with `useUv: "on"` runs the
`uv` on `PATH` (the positive control, showing the markers would catch it).

### ruff 0.17.6 on the command line

Checked by hand in a temporary directory: `ruff check --output-format concise <absolute path>`, run in the repository root
as Grove does, prints `pkg/b.py:1:8: F401 [*] …` relative to the root and `…: invalid-syntax: …` for syntax errors, then
summary lines that aren't problems; `TestParseProblemsRuff` pins this output. It exits 1 when it finds problems. `ruff
check` writes a `.ruff_cache` directory (with a `.gitignore` of `*`) in the project root; Grove runs it only on save when
"Lint on save" is on or on an explicit check. `ruff format -` formats stdin to stdout; on a syntax error it fails and the
`|| black -q -` fallback runs (failing too when black isn't installed), so nothing is formatted.

### Findings from real ruff 0.17.6

`TestRealRuff` (with `WORKBENCH_LSP_REAL=1`; three projects in `t.TempDir()`, `HOME` and `XDG_*` in a temporary directory,
`VIRTUAL_ENV`, `CONDA_PREFIX` and `RUFF_CACHE_DIR` unset, and marker scripts named `python`, `python3` and `uv` first on
`PATH`; edits are only checked in memory) found:

- One process serves the three roots, with didChangeWorkspaceFolders; it accepts `utf-8`, asks for
  incremental sync and doesn't want `didSave`.
- Diagnostics are pushed (Grove doesn't declare pull diagnostics) with source `Ruff`; the range of E702 after CJK text and an
  emoji is right (3:19 in bytes), `# noqa` and a `pyproject.toml` `select` are honoured, and the diagnostics follow an
  in-memory change.
- Code actions: quick fixes (including "Disable for this line", which adds `# noqa`) carry their edit;
  `source.fixAll.ruff` and `source.organizeImports.ruff` need `codeAction/resolve` and carry their edit after it. None
  carries a command. The commands it declares (`ruff.applyAutofix`, `ruff.applyFormat`, `ruff.applyOrganizeImports`,
  `ruff.printDebugInformation`) are never executed: `EditCommands` is empty.
- Formatting works; on a file with syntax errors it returns no edits and no error (Grove says the file is already
  formatted).
- Hover only exists on rule codes in `# noqa` comments; it has no definition, completion, symbols, references or rename.
  Grove asks only the primary for those, so ruff's hover is never shown.
- `showSyntaxErrors: false` under `initializationOptions.settings` is honoured. With the built-in specs for both, ty and ruff
  report the same syntax error with the same range and message (`realRuffWithTy`), which is why Grove turns ruff's
  syntax errors off while ty is the primary.
- Nothing is written into the repositories (no `.ruff_cache`) or `HOME`; the process exits on stop.

Trust experiments (deterministic, kept in the test as `realRuffTrust`; each case gets a fresh project with marker scripts at
`uv`, `.venv/bin/uv` and `.venv/bin/python` in the root, plus `python`, `python3` and `uv` on `PATH`, opens a file, waits for
diagnostics and formats once). The only external program ruff runs is `uv`, when the experimental `format.backend = "uv"` is
set:

- Built-in (`--untrusted-workspace`): nothing runs.
- Untrusted with `format.backend = "uv"` in the client settings: nothing runs; ruff logs that the workspace is untrusted
  and formats with its internal formatter.
- Trusted, with `backend = "uv"` in the repository's `pyproject.toml` or `ruff.toml`: a parse error, so that root's
  configuration isn't used; nothing runs and the internal formatter formats.
- Trusted with `format.backend = "uv"` in the client settings (the positive control): the `uv` on `PATH` runs.

The repository's own `uv` and `.venv` binaries never ran. Grove never sends `format.backend`.

## Custom servers

A custom server is an entry in `languageServers` with `extensions` (and optionally `languageId`), added under Settings →
Language Servers → Add Language Server… (`LSPAddCustom`), edited in place (`LSPEditCustom`, renaming allowed) or removed
(`LSPRemoveCustom`, no confirmation: it changes a setting and loses no data, like removing a web style host, a terminal
profile or a formatter row; the danger list stays unchanged). `lsp.CustomSpec` turns it into a `Spec`:

- `Name`: up to 64 characters, no control characters, not a built-in name (case-insensitive), unique among custom servers.
- `Cmd`: the command split on whitespace, never through a shell (no `~`, `$VAR`, quotes or globs); a program containing `/`
  must be an absolute path, otherwise it is looked up on the login shell's `PATH`.
- `LangIDs`: each extension (starting with a dot, one dot only, no separators or spaces, at most 16 bytes, at most 32 of
  them) maps to `languageId`, or to the extension without its dot when that is empty.
- `Folders: false` (one process per root), no `Env`, `InitOptions`, `Settings` or `Install`, and an empty `EditCommands`, so
  none of its commands is ever executed; its rename, code-action and formatting edits go through the same validation,
  preview and undo as a built-in's.

Invalid entries in `state.json` are dropped by `Settings.Clamp`; the add form refuses them with the reason
(`LSPCustomErrorText`, e.g. "Enter at least one extension, like .zig").

### Resolve precedence

`lsp.Resolve(specs, path)` picks the server for a file from the effective set: custom servers first (if several handle the
extension, the smallest name wins), then the built-ins in table order. A custom server can therefore take over an extension
from a built-in (`.h` from clangd, or `.go` from gopls). Additional servers (`Spec.Extra`) take no part in this;
they attach next to whichever server wins (see [Primary and additional servers](#primary-and-additional-servers)). The built-in's expanded row on the settings page lists what it
lost ("Taken over by other servers: .h → zz"), or says that everything was taken and it won't be used even when on.

### The effective set

The effective set (`lspSpecSet`) is every built-in that is on, with the user's command when one is set, plus every valid
custom server that is on. `ruff`'s spec depends on the rest of the set (its syntax errors are off while the built-in
`ty` is the primary for `.py`), so turning ty on or off restarts ruff. The choice follows the setting, not ty's state:
while ty is on but missing, failed or still starting, no server reports syntax errors in Python files (the status bar
shows "ty not found"; turning ty off brings ruff's syntax errors back). `Manager.SetSpecs` replaces the Manager's set: every existing `Server` whose spec isn't exactly
equal to one in the new set (removed, turned off, or changed in any field: command, extensions, languageId …) is stopped,
its diagnostics cleared, and dropped from the table, so it no longer shows in `Status` and Restart can't reach it; servers
whose spec is unchanged keep running. After that, `Ensure` only creates servers for specs in the set (a caller that hasn't
caught up gets a stopped `Server` that never starts). Windows then resync (see [Lifecycle](#lifecycle)): a file opened
before a custom server was added moves to it on the next beat, and moves back to the built-in when the custom server is
removed.

### Only from user state

Custom servers and command overrides come only from the user's own `state.json`, from the settings window, or from a
settings JSON the user edits or imports. A `.code-workspace` file or anything inside a repository can't define or change
them (`TestWorkspaceCannotDefineServers`, `TestLSPWorkspaceFileCannotDefine`): opening someone else's repository must never
make Grove run a program that repository chose. The add form says so in its own words: Grove runs the command as written
whenever a matching file is open in any repository, and can't stop the server from going online or writing files.

## Orphaned processes

When Grove is killed (`kill -9`, a crash in cgo) it can't stop its servers, and launchd adopts them. Every server process
Grove spawns gets a record in `<state>/lsp/<pid>.json` (pid, start time, executable; `Options.PidDir`), written atomically
and removed once the process has exited and been reaped. On the next launch, the first Manager in the process runs
`CleanOrphans` once in the background, and spawning waits for it (at most 5 s). It kills only processes that meet all of
these: still running, parent is pid 1, start time equal to the record's, and executable equal to the record's. When the
process group id equals the pid (`ExecSpawner` uses `Setpgid`), the whole group goes: `SIGTERM`, then `SIGKILL` after
500 ms. Records whose process is gone, whose start time or executable doesn't match (the pid was reused) or that can't be
parsed are deleted without touching any process; records whose process still has a live parent (another running Grove's
server) are kept. Process facts come from `/bin/ps` (no cgo).

Limits: `ps`'s `comm` is `argv[0]` on macOS, which a process can change, and is only the bare name when the server was found
on `PATH`; `lstart` has one-second resolution, so a pid reused within the same second by the same program, also adopted by
launchd, would be mistaken (practically never). Grandchildren that start their own session or process group aren't in the
group and survive. `<state>` is `WORKBENCH_STATE` when set, otherwise Grove's state directory; tests and screenshots pass
no state directory and record nothing, and the orphan tests only kill processes they started themselves.

## Document sync

`SyncLSP` runs before every beat (`BeginFrame`, see [app.md](app.md)) next to `SyncProblems`, for visible tabs only, and
its fast path compares only the buffer pointer, version and path. The first time a tab qualifies it calls `Ensure` +
`didOpen`. Edits are debounced 200 ms by the Manager, then sent as one `didChange`:

- **Incremental.** When the server asks for incremental sync (`textDocumentSync.change` = 2), the change is one range: whatever lies between the common prefix and the common suffix of the text last sent for that URI
  and the new text (`lsp.Diff`). The comparison walks both snapshots with `Chunks`, the leaves of mygo's rope; leaves shared
  by the two versions are the same string and compare equal without reading their bytes, so a one-character edit in a 2 MB
  file reads only a leaf or two. It runs while the message is encoded on the connection's write goroutine, never on the
  main thread.
- **Full text** is sent instead when the server wants full sync, or when the text last sent belongs to another holder of
  the same file (two windows with the file open each register their own buffer; the server gets the text of whichever
  changed or asked last), so the server's copy and the base of the diff can never disagree.
- **Nothing** is sent to a server that doesn't ask for it: with `change` 0 (or no `textDocumentSync` at all) there is no
  `didChange`, and without `openClose` no `didOpen` / `didClose` either. Such a server works from what it was given at open or
  from the disk, so Grove doesn't let it format a buffer (its edits would land in text it hasn't seen); its other edits go
  through the version and "unsaved changes" checks of [Write operations](#write-operations).

Every server attached to the document (primary and additional) gets its own `didOpen`, `didChange`, `didSave` and
`didClose`; each keeps its own copy and diff base, so one server's sync mode doesn't affect the other's. When an
additional server is turned on or off, open files attach to it or detach from it on the next beat (`didOpen` /
`didClose` to that server only), without touching the primary.

Positions in an open document refer to the text Grove sent: no BOM. A file that isn't open is read from disk by the
server, so its positions (a definition, a reference, an edit) refer to the bytes there. When such a file starts with a
BOM, gopls, clangd and ty count it in the columns of the first line and tsserver doesn't (measured against the versions
below); `lsp.TrimBOM` takes it out again, treating other servers like the first three. A lone `\r` is a line break
there, as it is for the protocol and in Grove's buffers (which turn every line ending into `\n`).

Saving flushes pending changes and sends `didSave` if the server asked for it. Closing
the last tab holding a buffer, or the buffer being replaced on reload, sends `didClose` (`LSPRelease`, plus `lspSweep` at most
once a second for preview tabs that were pushed out). Documents are registered per `*editor.Buffer`, so two tabs on one
buffer are one document.

Not handed to a server: files whose encoding loses characters (lossy / broken), non-UTF-8 files, large files and hex view,
local-history snapshots, files over 2 MB, and buffers without a path. Positions are converted against the snapshot that was
sent, so a reply always maps onto the text the server actually saw.

## Features

### Go to Definition

`GoToDefinition` (`app/langclient/definition.go`) asks the server first when the document's server is ready (`lspDefinition`), with
`Process.LSPTimeout` (1.5 s).

- **Staleness.** The reply is used only if the workspace generation, the request sequence (a newer request wins), the tab, its
  buffer and version, the caret, and the repository are all unchanged; otherwise it is dropped silently. For a ⌘-click the
  caret may be either where it was when the request went out or at the clicked offset: the click itself moves the caret
  there, and that isn't the user moving on.
- **Fallback.** Server not ready, an error, an empty result or a timeout → the name-based lookup (`goToDefinitionByName`).
- **Results.** Up to 50 locations. Files open in a tab are read from their buffer, so unsaved edits count; other files are
  read from disk (not over 2 MB). One location opens directly; several open the Command Palette at `#name`, listed
  this file → same repository → other repositories → outside the workspace.
- **Outside the workspace.** A location in no repository (the Go module cache, the standard library, type declarations) opens
  hard read-only (`docs.Doc.Locked` and `St.ReadOnly`) with a toast, and the status bar shows "Read-only · outside the
  workspace". The tab is still synced, so Go to Definition and hover work from it. A tab that was already open is left as
  it was.

### Hover

`LSPHover` (`app/langclient/lsp.go`) keeps a cache of 16 replies keyed by buffer, version, the start of the word and the document's
registration (a rename that changes the language keeps the buffer version but registers the file anew, so the old server's
reply isn't reused).

- With ged's editor (`edHover`, `ui/gedfile.go`), the name-based hover shows at once. When the server's reply arrives it
  replaces the card in place, but only if the same word is still wanted, the tab and its version are unchanged, and the
  card is still the one that was opened.
- The reply's Markdown is reduced to the first code block (the declaration, in the editor font) plus plain text (links,
  emphasis and headings removed), capped at 4 KB, with the server name as the source.
- Show Definition on Hover off (`NoHoverDef`), server not ready, or not on an identifier → no request. Errors and timeouts
  aren't cached and fall back to the name-based hover.

### Diagnostics

`textDocument/publishDiagnostics` becomes problems in the existing Problems panel (`lspDiagnostics`). The `Source` is the
server name, which the panel draws at the end of the row (`ui/problems.go`).

- Problems are stored per repository and server (`lintSet{root, "lsp:"+name}`), next to those from check commands. Files
  outside every repository are kept with an empty root. A server with one process per root stores a file's problems under
  the root of the process that published them (`Diagnostics.Root`, `lspDiagHome`), so with nested roots (a repository and a
  worktree inside it) they are cleared with that process and with that root; a shared server (and a file outside the
  process's root) uses the repository containing the file. A publish for a file under no repository in the list, which
  this window doesn't have open as an outside file (it was queued before its repository was removed), is dropped rather
  than stored as an outside-the-workspace row. A file with two servers (ty and ruff) shows both servers'
  problems, each labeled with its server; `ProblemList` doesn't merge servers' problems with each other, and identical rows
  are ordered by source so they don't swap between frames.
- **The default linter.** While `ruff` is attached to a file and not failed or missing, the built-in default Python linter
  (`ruff check`) isn't run for it (`LintByLSP`): saving starts no job, an explicit check says the ruff language server
  is already checking the file, and problems the command left for that file earlier are dropped (`LSPDropCoveredLint`). A
  linter command the user typed for Python in Settings still runs as usual.
- Limits: 1000 per file (Manager), 10,000 per server. At the server's limit the file that just published wins:
  `State.evict` drops whole files of that server, last by repository then path first, until its rows fit, and touches
  the dropped files so their editors clear the squiggles; the publishing file is cut only when it alone is over the limit.
  Severity maps 1–4 to error / warning / info / hint.
- Positions are converted with the text the server diagnosed, in the background (`problems.FromLSP`, on the
  snapshot carried by the publish), so the main thread only stores the rows. For an open buffer, `LSPAnchor` records them
  as that server's anchor at that version and `SyncProblems` carries them along later edits (`docs.MoveDiagnostics`);
  files the server read from disk use line numbers as given. A publish identical to the rows already stored for that file
  (servers republish after every change) doesn't bump the panel's version, so the list isn't deduplicated and sorted
  again; only that file's editor is told to take the new anchor (`sameFile`, `touchFile`).
- **Anchors per source.** Each open buffer keeps one anchor per problem source (a check command's language, each
  `lsp:<server>`): the problems, the text version they were placed on and their ranges. A publish replaces only its own
  server's anchor, and `SyncProblems` moves each anchor from its own version to the current text, so a linter's
  problems stay on the lines the linter ran on when a server publishes after edits.
- **Merging.** `saidBy` hides a check-command problem when a server reports the same message on the same line of the same
  file (case and whitespace ignored, or one message containing the other, at least 8 bytes, to cover prefixes like `vet: `).
- **Staleness.** A server's problems are cleared when it stops, restarts, fails, is disabled or goes missing, and when its
  language is turned off. For a server with one process per root (clangd, custom servers), only that process's root is
  cleared: the process started for files outside every repository has root `""` and clears only those files' problems
  (`Status.Shared` says whether `""` means every root). Diagnostics that arrive after the server was turned off are dropped. Clearing is per server: ruff
  crashing or being turned off leaves ty's problems alone, and the other way round.

### Completion

`app/langclient/lspcomplete.go`. The name-based completion (`Complete` in `app/langclient/wordcomplete.go`) still offers snippets and words at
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
  after the caret it asked to replace; for an `InsertReplaceEdit` the replace range, so accepting in the middle of a word
  leaves no old suffix) and its `additionalTextEdits` (such as adding an import) go into one `Buf.Edit`, so
  one ⌘Z undoes both. Only the buffer in memory changes; nothing is saved. Additional edits written against the text of the
  request are moved to the current text, and those overlapping the word being typed are dropped. A snippet item is
  expanded by Grove's snippet engine (`snippets.Expand`) and starts a tab-stop session. Snippets and words are inserted as
  before.
- **Resolve.** On every beat the popups (`edPopups.beat`) call `ResolveCompletion` for the selected item (cheap): if a
  server item has no documentation and the server supports `completionItem/resolve`, it is asked once, and the
  documentation (and detail, if given) lands in the list item. gopls has no resolve, so its documentation comes with the
  list. A timeout lets the next selection ask again.
- **Late imports.** Grove asks servers to put `additionalTextEdits` in the list (`resolveSupport` names only documentation and
  detail), but typescript-language-server gives an auto-import only with the resolve. An item accepted before that reply
  (it is asked for then, if it wasn't yet) gets those edits when the reply comes (`lateEdits`), as an undo step of their own:
  only edits before the inserted name, and only if everything up to and including that name is as it was right after
  accepting, so undoing the completion or editing above it cancels them. A tab-stop session ends then.
- **Staleness.** Any edit other than typing (undo, paste, a change elsewhere) and the caret leaving the word drop a pending
  reply and the merged items; if ged's list is showing the merged server items, it is closed too (accepting one would
  otherwise take the generic insert path and lose the item's additional edits and snippet). Esc on ged's list (`CancelCompletion`) keeps a late reply from reopening it.
- **The list** (`edPopups` in `ui/edpopup.go`, rows in `ui/lspcompl.go`): each server item has a kind mark coloured with
  the code theme's token colours (ƒ function, m method, f field, v variable, C class, T type, I interface, E enum, π
  constant, k keyword, pk module); snippets keep `{}` and words `ab`. The label is in the editor font, deprecated items
  are struck through, and the detail is right-aligned and cut with an ellipsis. The selected server item gets a
  documentation panel ("Documentation from gopls": detail in the editor font, then the documentation as plain text) to
  the right of the list, else to the left, else above or below it at the list's width; where none fits it is hidden. The
  panel never moves or resizes the list, also when documentation arrives later. The list itself narrows and takes fewer
  rows to stay inside the editor.

### Signature Help

`app/langclient/lspsig.go`, the command `editor.signatureHelp` (⇧⌘Space).

- **Opening.** The command opens it by hand (greyed out with the reason when the server is off, not ready or doesn't support
  it: `SignatureWhy`); typing one of the server's trigger characters (gopls: `(` and `,`) opens it automatically.
  `callOpen` finds the call's `(` by scanning back at most 8 KB for an unmatched `(`, stopping at `{`, `}` or `;` on the same
  level (strings and comments aren't recognized; a wrong guess costs one request that comes back empty).
- **Auto-pairing.** Typing `(` also inserts `)` after the caret, so `LSPTick` sees two characters added but the caret
  moved by one. It counts one or two closing brackets or quotes right after the caret as part of the typing, so the `(`
  still triggers.
- **While open**, typing and moving the caret within the call ask again (retrigger), following the active parameter.
- **Closing.** Esc, the caret leaving the call (its `(` changes), any edit other than typing, or another tip replacing
  it.
- **Drawing.** It is the tab's tip (`app.PopupsOf(d).Tip`) with `Keyboard` set (moving the pointer away doesn't close
  it), built by `edSigCard` and placed by `sigRect` (`ui/lspsig.go`): the signature in the editor font with the active
  parameter in bold and the accent colour (the function token colour when the accent is grey), "1 of 2" when there are
  overloads, then the parameter's and the signature's documentation in muted text (at most 8 lines each), at most 560
  wide with wrapping. It sits above the caret line and never covers it; when the completion list is open it goes above
  or below both, and in an editor too short for that it hides until the list closes. It is never taller than the room on
  the side it sits on (the signature stays at the top, the documentation is clipped), and it hides when that room can't
  hold even the signature line. `app` files the tip as data (`Popups.ShowTip`, body `app.SigTip`).

### Outline and workspace symbols

`app/langclient/lspsym.go`.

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
reply is dropped if the workspace changed or references were asked again; if the tab or its content changed (the positions
may no longer match), it is dropped with a toast saying so. Only the caret moving doesn't matter: the reply is about the name
under the caret when ⇧F12 was pressed, and it's listed as usual.

### Watched files

gopls learns about files created, deleted or changed outside the editor (a branch switch, `git pull`, generated code)
only through `workspace/didChangeWatchedFiles`. Servers register glob patterns with `client/registerCapability`;
`lsp/watch.go` records them, and `Server.FilesChanged` sends only paths that match a registration, under a root that is one
of the server's folders. More than 5000 matching changes at once (`MaxWatchedChanges`) → `ReloadRoot` instead.

How Grove finds the changes (`app/langclient/lspwatch.go`): nothing at all happens unless a ready server that registered watchers
has the repository as a folder (no stat, no goroutine).

- `watchChanged` calls `LSPFilesChanged` with the watcher's change before `RefreshRepo` replaces the file tree. If the file
  tree is loaded, its paths are copied as the "old" set.
- A background goroutine walks the changed directories (the whole repository for a full change or when no directories are
  given). Hidden directories (including `.git`) and `node_modules` are skipped. A regular file modified within the last 5
  seconds (`lspRecentScan`, covering the watcher's 300 ms coalescing plus queueing) is **Changed** if the old tree had it and
  **Created** if not; without a loaded tree every recent file counts as Changed.
- Deletes are reported only when the tree was loaded: an old path under the walked directories that wasn't seen and no
  longer exists on disk is **Deleted**.
- A moved file keeps its modification time, so the walk can't tell it from one that was there all along. Once the file list
  has been read again, `LSPFilesListed` reports the paths it gained, other than recently modified ones, as **Created**.
- More than 50,000 entries walked (`lspScanMax`) → `ReloadRoot`.
- A branch switch (`RefreshRepo` reads a different branch name) → `ReloadRoot` straight away, since too many files changed.

`ReloadRoot` makes a shared server that supports folder changes drop the folder and add it back; any other server is
restarted.

### Progress

`lsp/progress.go` accepts `window/workDoneProgress/create` and follows `$/progress` begin / report / end per token. The
most recently updated running item becomes one line, "title: message (n%)" (whitespace collapsed, at most 80
characters), in `Status.Progress`; `Changed` fires at most every 250 ms, since gopls sends dozens of reports a second
while loading a large workspace. A report for a token that hasn't begun or has already ended is ignored, since no end
would follow to clear it; a token whose end never comes stays until the process stops. The status bar item shows a
spinner while a ready server reports progress; the progress line is in its tooltip and accessibility label ("Language
server: gopls (Ready): Setting up workspace: Loading packages..."), and the spinner sits in a slot of fixed width, so
the name doesn't move as progress comes and goes. The settings page's status line adds it too.

## Write operations

Rename Symbol (`editor.rename`, F2), Code Actions (`editor.codeAction`, ⌘.) and formatting through the server.
Both commands are in the command registry with a `Why` (no code file, read-only file, "No language server is on for this
file type", "gopls isn't ready", the server doesn't support it), so the Command Palette greys them out with the reason;
the editor context menu lists them after Find References only when a server is on for the file's language
(`HasLSP`), so with every server off the menu is unchanged. F2 in the file tree is still the file rename: the
tree handles the key first.

### The single apply path

Every server edit, whether from a rename, a code action or a server-sent `workspace/applyEdit`, goes through
`applyWorkspaceEdit` (`app/langclient/lspedit.go`). `internal/lsp` hands it a parsed `WorkspaceEdit`: files sorted by path, each either
an open document (byte offsets against the exact buffer text and version the server saw, found again by the version in
`documentChanges` or the version sent with the request) or a file the server read from disk (LSP positions, converted later
with `ResolveEdits`). `planEdit` then checks **every** file before anything changes; if one fails, the whole edit is refused
and the toast names the file and the reason (for example Didn't apply “Rename a → b”: repo/path: …). It refuses:

- any create, rename or delete operation (`ResourceOps`; Grove never applies them);
- a path that isn't an absolute local path, isn't inside one of the workspace's repositories, or has a `.git` component;
- a file that no longer exists, or a symlink whose target (`filepath.EvalSymlinks`) leaves the repository's real root;
- the same file twice (after resolving symlinks);
- for a document the server has open: one not open in this window (another window's, or a closed tab), a tab now showing a
  different file, a read-only tab, or a buffer whose version moved on after the server computed the edit;
- for a file open in this window but not sent to the server: a read-only tab, unsaved changes (the server computed against
  disk), or a buffer older than the file on disk;
- for a file that isn't open: one modified and unsaved in another window, not a regular file, over 2 MB (`lspMaxBytes`),
  without the owner's write bit, binary, in an encoding that wouldn't round-trip, or not UTF-8 (with or without BOM).
  "Open" goes by the file, not the path (`tabsOn`, `os.SameFile`): a tab opened through a symlink, or a path from the
  server in another case on a case-insensitive disk, is the same file;
- edits that overlap or run past the end of the text;
- files that aren't open adding up to more than `Env.MaxRefactorBytes` (64 MB).

For a file that isn't open, the plan keeps only its original bytes and the resolved edits: the decoded text, the text after
the edit and the bytes to write are computed again when the preview shows that file (`texts`) and when Apply writes it
(`output`).

When the edit touches exactly one file and that file is open in this window, it is applied directly as one `Buf.Edit` (one
undo step, not saved) with a toast ("Rename a → b: 2 changes (not saved; ⌘Z to undo)"). Anything else (an unopened file,
or more than one file) opens the refactor preview.

### Refactor preview

A `docs.RefactorPreview` tab (`ui/refactor.go`), one per window, pinned, in memory and read-only; a new edit replaces the
previous preview, which counts as cancelled. It shows:

- a bar with the title ("Rename Shared → Common", a code action's title), the counts ("5 changes · 4 files · 3
  repositories") and what Apply will do ("On Apply: 2 open files change in the editor (not saved; ⌘Z to undo), 2 files are
  written to disk (kept in local history; can be undone). Nothing changes until then."), with Cancel and Apply (primary)
  on the right, or below the text when the bar is narrower than 560 DIP;
- a file list grouped by repository in workspace order (every repository the edit touches is listed), each heading with
  the repository's number of changes, collapsible by clicking it or with ← / →; file rows have the file-type icon, the
  directory, the number of changes and a tag for where the change lands ("Editor" or "Disk"). ↑ / ↓ move between files and
  Return moves the keyboard to the diff;
- the selected file's diff ("Now ↔ After refactor"), using the Diff tab's settings (side by side / unified, full file).

On narrow windows the list shrinks from 260 to 120 DIP, drops the directory and then the counts, and the tags become
icons. Closing the tab or Cancel discards the plan (`RefactorClosed` → `cancelRefactor`; a server-sent edit is answered
`applied: false`). While open, `RefactorWhy` is checked on every beat: if an open file's buffer changed, the bar
switches to the warning style with "Can't apply" and the reason, and Apply is disabled.

**Apply** (`ApplyRefactor`) re-checks everything first (`recheck`): the repository is still in the list; an open file is still
the same tab, buffer and version and still editable; an unopened file isn't now open with unsaved changes (here or in another
window), still exists as a regular file with the same permissions, resolves to the same real path, and its bytes still have
the SHA-256 recorded when the preview was built. If anything changed, nothing is applied; the preview stays with the reason
in its bar and Apply disabled. Otherwise:

- open files: their buffer gets the edits as one undo step, not saved;
- unopened files: written atomically (`files.WriteAtomicNoSync`) in their original encoding (BOM kept) and line endings, with the original
  permissions; local history records the copy on disk before the write if it hasn't yet, and a "Refactor" entry
  (`history.WhyRefactor`) after it (`HistMod.recorded`);
- each repository gets one line in the Output panel listing its files, and repositories whose files were written are
  refreshed (`WhyFileOp`);
- the written files' previous bytes go to "Undo Last Replace or Refactor…" (`search.undoReplace`, `app/replaceundo.go`),
  which now records whichever of a replace or a refactor came last, labelled accordingly ("Undo last refactor" in the
  search summary line, "Undo the last refactor?" when asked). As for replace, it keeps at most 20 MB of original files
  (`MaxUndoReplace`; above that the toast says the disk part can't be undone), restores only files still byte-identical to
  what was written, records local history again for the restored copy, and leaves open files to ⌘Z.

There is no `AskDanger`: Apply in the preview is the explicit confirmation, open files are undone with ⌘Z and written files
with Undo Last Replace or Refactor or local history, the same rule as the search page's Replace (also not on the danger
list).

**Partial write failure.** Validation and the re-check make a failed write unlikely, but `os.WriteFile` can still fail
(an immutable file, a full disk). Files are processed in list order and nothing is rolled back: buffers already edited
stay edited, files already written stay written, and the first failed write stops the rest. The preview closes, the
Output panel marks the failing repository's entry as failed, the toast counts the files that were changed, an alert "The
refactor didn't finish writing" names the failed file with its error and up to ten of the files after it as not applied, a
server-sent edit is answered `applied: false` with that list, and undo covers exactly the files that were written
(`TestRefactorPartialWrite`).

### Rename Symbol

`RenameSymbol` (`app/langclient/lsprename.go`) sends `textDocument/prepareRename` when the server supports it (with the usual
`Process.LSPTimeout`, 1.5 s). The range it returns must be exactly the identifier under the caret (`identAt`): gopls answers on
some keywords with a placeholder range such as `func()`, which is rejected as "There's no name at the cursor". `null`
means "This can't be renamed"; `{defaultBehavior: true}` takes the identifier around the caret. Without prepareRename
support, the identifier under the caret is used. If the tab, its text or the caret changed while waiting, the reply is dropped silently.

The new name is asked in the Command Palette's rename mode: a heading "Rename `Shared` · gopls", the old name prefilled and
selected, and one item "Rename to …". While the name is empty or unchanged the item is greyed out with "The new name is
empty" / "Same as the current name", and Return does nothing and leaves the palette open. Return sends `textDocument/rename`
(`Process.LSPEditTimeout`, 10 s); if the buffer changed while the name was being typed, nothing is sent. The result goes through
`applyWorkspaceEdit`, so an edit computed against an older version is refused there.

### Code Actions

`CodeAction` (`app/langclient/lspaction.go`) asks `textDocument/codeAction` for the caret or the selection, with the overlapping
diagnostics as context. The list is shown in the Command Palette's code-action mode, filtered by typing:

- actions that only carry a command not in the server's allow-list, and actions that do nothing, are left out;
- preferred actions come first (marked "Preferred"), then Quick Fix, Refactor, Source Action and other kinds, each in the
  server's order, with the group on the right;
- disabled actions (and ones whose edit failed to parse) stay in the list, greyed out with the reason; choosing one only
  shows the reason;
- an action that needs `codeAction/resolve` keeps the palette open with a spinner on its row while resolving; Esc or
  another ⌘. abandons it.

With several servers on the file (primary plus additional), `CodeAction` asks all ready servers that support code actions
at once, each with its own `Process.LSPEditTimeout`. Once the first answer with actions is in, the others get at most
`Process.LSPActionGrace` (1.5 s) more; a slow or failing server doesn't hold up or drop the others. The lists are merged with the
primary's actions first, each row naming its server (" · ruff") when more than one server contributed, and the palette title
lists the servers asked ("ty, ruff"). Each action remembers its server (`lspAction.srv`), so resolve, `ExecuteCommand`, the
allow-list and the `workspace/applyEdit` gate all use the server it came from. When every server fails, the toast lists each
server's error.

A chosen action applies its edit through `applyWorkspaceEdit`; if it also has a command, the command runs only after the
edit was applied (or reported as not run if it isn't allowed). An allowed command alone goes to `ExecuteCommand`.

`Spec.EditCommands` is the per-server allow-list of commands that only produce edits:

- `gopls`: empty. All its code actions carry an edit or get one from resolve, so none of its commands is ever sent
  (`ExecuteCommand` returns `ErrCommandNotAllowed` without writing anything to the server).
- `typescript-language-server`: `_typescript.applyRefactoring`, the command its refactors (Extract Function / Constant
  and similar) carry instead of an edit; the server then sends the edit back with `workspace/applyEdit`. The name comes
  from the server's source; it hasn't been verified against a real server, since none was installed.
- `ruff`: empty (see [Findings from real ruff](#findings-from-real-ruff-0176)).

### The `workspace/applyEdit` gate

Servers may still not edit on their own. `Server.ExecuteCommand` opens a one-shot token before sending an allowed command;
the first `workspace/applyEdit` from the **same server process** within `EditTokenTTL` (10 s) consumes it and is handed to
the window that ran the command (`Sub.ApplyEdit` → `lspApplyEdit`), and only while that window is waiting for the command.
The wait is counted per server (`cmdBy`): while ruff's command runs, an unsolicited `workspace/applyEdit`
from ty is still refused. Everything else is answered `applied: false` at once: no token, an expired or used token, a restarted process,
no subscriber, an unparsable edit. The token records the `wire` version at the moment the command is sent, and the
applyEdit is resolved against it like a rename's reply: an edit without versions (`changes`) applies to the text the server
had when it ran the command, so typing while it works makes the edit stale (refused) instead of landing at wrong offsets.
The handed-over request goes through `applyWorkspaceEdit`, so it may open the preview;
the server gets the real answer (applied, cancelled, or the reason it was refused) and gives up after `ApplyEditTimeout`
(2 minutes), which the command's own timeout allows for.

### Formatting with `lsp`

Writing `lsp` as a language's formatter (Settings → Formatting, `Settings.Formatters`, `app.FormatLSP`) makes Format
Document and Format on save ask `textDocument/formatting` with the file's indentation (`lspFormat`, `Process.FormatTimeout`). The
edits are applied as one undo step only if the buffer is still the same version. The request goes to the first attached
server that supports formatting, primary first (with ty and ruff on a Python file that is ruff, since ty doesn't format);
only when none does is the reason "*names* doesn't support formatting" ("ty, ruff doesn't support formatting"). The
`formatters` defaults are unchanged: Python still uses the ruff command line unless the user writes `lsp`. There is no fallback: if the server is off,
not ready, doesn't support formatting, fails or times out, nothing is formatted, no command runs instead, and the reason is
shown (once per file on save). Format on save still saves in every case. Range and on-type formatting aren't supported.

### Findings from real gopls 0.21.1

`TestRealGopls` (with `WORKBENCH_LSP_REAL=1`) also covers the write operations, with every edit only checked in memory:

- prepareRename gives the identifier's range; rename across two open files returns both as open documents.
- A cross-module rename (module `repoc` using `repoa/lib` through a `replace`) only reaches the dependent module when it is
  started from the dependent; started from the declaration in `repoa/lib`, gopls only edits `repoa`.
- Refactors such as extract and inline come without an edit and get it from `codeAction/resolve`.
- Its code actions' commands are all refused by the empty allow-list; none is executed.
- Organize imports (`source.organizeImports`) drops an unused import; formatting gives the same text as `gofmt`.

## No network, no repository writes by servers

The spec environments and settings keep servers from fetching anything or writing to repositories themselves (their edits
only reach files through [Write operations](#write-operations)):

- `gopls`: `GOPROXY=off` (no module downloads), `GOFLAGS=-mod=readonly` (go.mod / go.sum untouched), `GOTOOLCHAIN=local` (no
  toolchain downloads); settings turn off links in hover, vulncheck and every code lens (their commands would run `go mod
  tidy`, `go get` or tests), and skip `node_modules`.
- `typescript-language-server`: automatic type acquisition is off (no `@types` downloads), `tsserver` is capped at 1536 MB
  with logging off, and `--allowLocalPluginLoads` isn't passed, so plugins in the repository aren't loaded.
- Server-to-client requests that would act on the user's behalf are refused: `workspace/applyEdit` is answered "not
  applied" except right after an allowed command (see [the gate](#the-workspaceapplyedit-gate)), `window/showDocument`
  "not shown", and `window/showMessageRequest` gets no choice (so gopls's telemetry prompt is never answered). The client
  sends `workspace/executeCommand` only for commands in the server's `EditCommands` (none for gopls).
- `clangd`, `rust-analyzer`, `ty` and `ruff`: see the table in [Servers](#servers). Custom servers get nothing: no
  environment, no settings, and no commands executed.
- Servers may still write caches in the user cache directory (`~/Library/Caches/gopls`); the settings page says so.

What repositories can still make servers run, from the experiments above (versions as listed there) and, where marked,
from design only:

- `typescript-language-server` (observed): it runs the first root's `node_modules/typescript/lib/tsserver.js` with node,
  that is code from the repository. Its description on the settings page says to turn it on only for repositories you
  trust.
- `rust-analyzer` (observed): it runs cargo as soon as a project opens. The `rustc` and `rustc-wrapper` a repository's
  `.cargo/config.toml` names are blocked by environment variables; an absolute toolchain `path` in `rust-toolchain.toml`
  makes the rustup proxy run a program the repository chooses. Other cargo configuration wasn't tried. Same advice on the
  settings page.
- `ty` (observed): in untrusted mode it ran neither the virtual environment's interpreter nor `uv`; its description says
  so, with the version-specific wording "observed".
- `ruff` (observed): with `--untrusted-workspace` it ran neither the repository's `uv` / `.venv` binaries nor `uv` on
  `PATH`, and a format backend written in repository configuration is a parse error; its description says the uv format
  backend isn't enabled.
- `clangd` reads `compile_commands.json` / `compile_flags.txt` and `.clangd` files from the repository; without
  `--query-driver` it doesn't run the compilers they name, but a `.clangd` file can still change the flags it parses with.
- A custom server runs whatever command the user typed, as written; Grove applies no restrictions beyond not executing its
  commands and gating its edits.

## Settings

Stored in `state.json` (see [state.md](state.md)): `languageServers` (keyed by built-in server name: `on`, and `command` to
replace the built-in command, split on whitespace, first word is the executable; or keyed by a custom server's name, with
`extensions` and optionally `languageId`, see [Custom servers](#custom-servers)) and `languageServerIdleMinutes`.
`Settings.Clamp` drops invalid entries and returns a new map; code that changes the map always replaces it with a clone,
because the settings struct is shared between windows.
Formatting through a server isn't a setting here: it is the value `lsp` in the existing `formatters` map (Settings →
Formatting, see [Formatting with `lsp`](#formatting-with-lsp)), so the state format doesn't change.

Settings → Language Servers (`ui/lspsettings.go`, its own sidebar page, separate from Interface language) is a compact list.
Each server is one row: a chevron, the name, what it serves (languages for a built-in, extensions for a custom server), a
short state on the right (Off / Waiting for a file / Starting… / Running / "Running · N processes" / Stopped / Error / Disabled /
Not found) and an on / off switch. Clicking the row ("Expand *name*") opens its details below it:

- the description (for the built-ins: features, limits, install source and, for typescript-language-server and
  rust-analyzer, the trust caution; for ty, what its untrusted mode was observed to avoid; for ruff, that it runs
  alongside ty, what it adds and what stays with ty, the skipped default linter and its untrusted mode);
- for a built-in, a command field whose placeholder is the built-in command. It is saved on Return or when the field
  loses focus (`LSPSetCommand`), never while typing, so a half-typed command is never started. Its text lives in the
  settings form (`lspPageState.cmds`), not in the field, so it outlives it: when a field that was being typed in goes
  away (another page, a collapsed row, a search), its text is saved on that beat (`flushCmds`), and closing the Settings
  window saves it too (`ui.SettingsClosed`, from the window's `OnClosed`). For a custom server, the Name / Extensions /
  languageId / Command fields with Revert, Remove and Save (Save is enabled only after a change);
- a status line: off / on, not started yet (it starts when a tab shows a file it serves, and names those files) / starting / "Running · PID · memory · N folders", followed by the
  server's progress while it reports any (cut with an ellipsis, full text on hover) / stopped / the error, including the
  early-exit stderr line. When the command is missing, it shows the install command with a Copy button (Grove never
  installs anything). Stop and Restart sit at its right;
- the extensions taken over by custom servers, if any;
- for a server with one process per root, one line per process: PID, repository, memory, state and progress.

The six built-ins come first (ruff last), then the "Custom Servers" group with the custom servers and, at its bottom,
the "Add Language Server…" button next to a one-line explanation. The button opens the add form in place (Name,
Extensions, languageId, Command, the trust note, Cancel and Add, and the refusal reason on the left of the buttons); a
successful Add closes the form, so the new row appears right above the button without scrolling. Below come the idle
time and a note about caches, downloads and worktrees. Memory is sampled off the main thread by `LSPMemory`, every 5 s
and only while a server's details are open: one `ps -A -o pgid=,rss=` summed over each server's process group (servers
are spawned with `Setpgid`, so the group id is the server's pid). The settings search box finds the page, the server
names and their descriptions.

## Status bar and commands

The status bar item (`ui/lspstatus.go`, before the current tab's items) shows only when a server (built-in or custom,
picked with `Resolve`) or an additional server covers the current tab and that server is on. The text is the server name
(several joined with ", ": "ty, ruff"), with a spinner while starting or while it reports progress (see
[Progress](#progress)) and an amber dot after a failure. "Not found", disabled and stopped are shown fainter. Its
accessibility label carries the state ("Language server: gopls (Ready)"), and the tooltip adds the PID, folders, the
error or the install command. Clicking opens a Grove menu: Restart *name*, Stop *name* (both act on every server of the
file: "Restart ty, ruff"), Show Language Server Log, Language Server Settings… (opens the settings window on the new
page via `OpenSettingsPage`, which leaves the page name on `Process` for the settings window to take).

The command registry (`app/commands.go`) has, for the Command Palette only and without shortcuts: Restart Language Servers,
Stop All Language Servers, Show Language Server Log (each server's stderr tail in the Output tab), and one toggle per built-in
server (Enable Go / TypeScript / C/C++ / Rust / Python / ruff Language Server); custom servers are toggled on the settings page. The tests in `internal/app` count these; the danger list is unchanged (none of them lose data). Rename Symbol… (F2) and
Code Actions… (⌘.) are editor commands with shortcuts (see [Write operations](#write-operations)); they aren't on the danger
list either, because their edits are confirmed in the preview and can be undone.

## Testing

Tests never need `gopls`, `node`, the network, the login shell or anything under `~/Library`:

- `internal/ui`'s `TestMain` installs `app.System.LSPOptions` with a spawner that always fails and an `Env` whose `PATH` is empty, so
  no UI test can start a real server or run the login shell. Tests that want a server call `uiFakeLSP` (in-process
  `lsptest.Spawner`, plus an `Env` whose `PATH` holds empty executables named after the servers, so a name left out is
  "missing").
- The fake server answers `initialize` with hover / definition / full sync / workspace folders, records `didOpen` /
  `didChange`, publishes a diagnostic for every line containing `BAD`, resolves `func <word>` in open and `Index`ed texts,
  and has modes `slow`, `crash`, `garbage` (prints junk lines and never replies, which also shows the starting → failed path); `Raw` writes bytes
  straight to the client to test bad frames, `nofolders` (no
  workspace folders at all: not restarted for a new root) and `nofolderchanges` (workspace folders without change
  notifications: restarted for a new root).
- `internal/lsp` covers framing, positions, the login environment, the Manager (sharing, idle stop, backoff, crash limit,
  folder changes) with the manual clock, and real process groups with the test binary re-executed as the fake.
- `internal/lsp/real_test.go` is the smoke test against the real `gopls` (`TestRealGopls`) and the real login shell
  (`TestRealLoginEnv`); both skip unless `WORKBENCH_LSP_REAL=1`. It writes two modules in `t.TempDir()`, points `HOME`,
  `GOPATH` and `GOCACHE` at a temporary directory so caches stay off the machine, and checks: one process for both roots,
  a type error reported and cleared after an in-memory change, ranges on a line with CJK text, definition in another file
  and in the standard library, hover without `pkg.go.dev` links, shutdown within the limit, and that nothing was written
  into the repositories. Run it after changing `internal/lsp` or upgrading `gopls`.
- `internal/app/lsp_test.go` uses `testutil.ThreeRepos`: one process for all repositories, definition across
  repositories, fallback and staleness, hover, diagnostics, detach and workspace switch, excluded files, toggling, and
  the cost of a `SyncLSP` that finds nothing changed. `internal/app/lspfeat_test.go` covers the editor features the same way:
  merging, incomplete lists, accepting with additional edits as one undo step, snippets, resolve, Signature Help
  (including the auto-paired `)`), the server outline, ⌘T merging, references and their fallback, watched files and
  progress.
- The tests in `internal/app` drive a whole window and look at what the user would see, at `langclient.Mod`'s facade
  (`Activity`, `ServersOf`) and at what the fake server received. What only needs the module is tested next to it with a fake
  `Host` (`internal/app/langclient/host_test.go`): the symbol index, word completion, merging and ordering of items and edits,
  which repository a diagnostic belongs to, released caches.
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
- Write operations: the fake server (`lsptest/write.go`) supports prepareRename and rename over open and `Index`ed texts, code
  actions of every shape (with an edit, needing resolve, carrying only the allowed command `fake.applyEdit`, a bare
  disallowed command `fake.run`, disabled), formatting, and `fake.applyEdit`, which sends a `workspace/applyEdit` back.
  `internal/lsp/edits_test.go` and `write_test.go` cover parsing, version matching, multi-root rename, the allow-list and
  the gate (token expiry, cancellation, process binding, malformed edits). `internal/app/lspedit_test.go` uses
  `testutil.ThreeRepos`: a rename across three repositories (preview, Apply, CRLF kept, local history, undo), cancel and
  stale previews, every refusal, single-buffer edits, the code-action list, commands applied or cancelled, unsolicited
  applyEdit, rename edge cases, disabled reasons and `lsp` formatting; `lspedit_darwin_test.go` makes a write fail midway
  with an immutable file. `internal/ui/refactor_test.go` covers the preview's bar, list, keys and narrow layouts, the
  rename input, the code-action list and its busy row, and the context menu. `TestAccessLabels` draws the preview
  (appliable and refused), the rename input and the code-action list; `TestScreenshotLSPWrite` writes their screenshots
  plus the undo link and the settings help.
- Custom servers and processes: `internal/lsp/spec_test.go` covers the new built-in specs, `CustomSpec` validation, `Resolve`, a custom
  server on three repositories (one process each), missing and early-exit servers (including a rustup proxy without the
  component) and pid records with real and fake processes; `orphan_test.go` covers `ps` parsing and `CleanOrphans` (kill
  conditions, reused pids, a process that ignores `SIGTERM`) on processes the test starts itself.
  `internal/app/lspcustom_test.go` uses `testutil.ThreeRepos`: custom servers per repository, invalid entries, a custom
  server taking `.go`, clangd per repository, early exit, settings shared between windows, all servers off, a workspace
  file that tries to define a server, open files moving to a custom server and back when it is removed, orphan cleanup
  running once, fresh per-process memory and the translated error text. `internal/workspace/langserver_test.go` covers
  `Clamp`, the JSON import and `TestWorkspaceCannotDefineServers`. `internal/ui/lspsettings_test.go` drives the add
  form, edit, revert and remove; `TestAccessLabels` draws the list collapsed, a built-in and a custom server expanded,
  and the add form with a refusal; `TestScreenshotLSPSettings` writes the page's screenshots (collapsed and expanded in
  both languages and themes, not found, taken over, a custom server on three repositories, the add form with an error,
  an early exit). `internal/lsp/real_clangd_test.go` is `TestRealClangd` (see [Findings from real
  clangd](#findings-from-real-clangd)). `internal/app/langclient/lspleftover_test.go` checks that a `pyright` entry left in
  `state.json` by a development build loads, is kept as written, and starts nothing.
- Real servers, all skipped unless `WORKBENCH_LSP_REAL=1` and skipped when the binary isn't on `PATH`:
  `TestRealRustAnalyzer` (`real_ra_test.go`), `TestRealTSServer` (`real_ts_test.go`; its functional part also needs
  `WORKBENCH_LSP_TYPESCRIPT=<typescript package with lib/tsserver.js>`, otherwise only the trust experiment runs) and
  `TestRealTy` (`real_ty_test.go`) and `TestRealRuff` (`real_ruff_test.go`), with helpers in `real_helpers_test.go`. Each uses three roots in `t.TempDir()`, the
  built-in spec through the `Manager`, `HOME` / caches in temporary directories, and checks that the repositories are byte
  for byte unchanged (`realSnap` also catches new empty directories) and that the processes exit on stop. Run them after
  changing `internal/lsp`, a built-in spec or upgrading a server, and update the findings above.
- Additional servers: `internal/lsp/spec_test.go` also covers the `ruff` spec, `Extras` and `Resolve` skipping additional servers.
  `internal/app/lspextra_test.go` uses `testutil.ThreeRepos` with the fake server under the names `ty` and `ruff`: both
  servers receiving open, change, save and close; diagnostics merged and cleared independently (one turned off, one
  crashing); code actions merged, resolved and executed per server, with the applyEdit gate per server, a slow server
  within the grace time, and failures; `lsp` formatting picking the capable server; toggling ruff attaching and detaching
  open files and its syntax-error setting following ty; a custom primary plus ruff, and ruff alone; the default-linter
  skip with a user-typed linter still running; Restart / Stop on both; and idle stop per server.
  `internal/app/langclient/lspleftover_test.go` checks that leftover custom entries named `ruff` / `Ruff` start only the built-in.
  `internal/ui/lsp_test.go` has `TestLSPStatusTwoServers`; `TestAccessLabels` draws the two-server status item and its
  menu; `TestScreenshotLSPSettings` adds a ty + ruff window with the Problems panel and the expanded ruff row.
  `TestRealRuff` (`real_ruff_test.go`) is the real-server smoke test.
- `tools/measure` reports language-server processes in separate columns (`lsp_procs`, `lsp_rss_bytes`); the 100 / 300 MB
  limits apply to the Grove process only.

## Phases

| Phase | Contents | State |
|---|---|---|
| 1 | Go to Definition, hover, diagnostics; lifecycle, settings page, status bar item | Done |
| 2 | Completion, Signature Help, outline and workspace symbols, Find References; incremental sync, watched files, progress | Done |
| 3 | Writes: Rename Symbol, Code Actions and `lsp` formatting, behind validation, a preview and undo; `workspace/applyEdit` only right after an allowed command | Done |
| 4 | clangd, rust-analyzer and ty, each with settings meant to keep it off the network and out of the repository, all checked against the real servers (as is typescript-language-server); custom servers by extension; cleaning up orphaned server processes; the compact settings list | Done |
| 5 | Primary plus additional servers on one file: `ruff server` alongside ty (sync to both, merged diagnostics and code actions, formatting by the capable server, default linter skipped), checked against real ruff | Done |

Not done yet: edits that create, rename or delete files (refused as a whole), server commands outside `EditCommands`, range
and on-type formatting, background indexing for clangd, and a way to keep typescript-language-server from running a
repository's own TypeScript; primary-only features (hover and the rest) from additional servers, and custom servers as
additional servers. Grove never installs a server.
