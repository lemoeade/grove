# App, commands and windows

[← Architecture overview](../architecture.md)

The per-window `App` state machine, the command registry and shortcuts, multiple windows, startup and quitting, the settings and
About windows, versions and auto-update.

## App and the command registry

### App

`app.App` holds all the state of one window. The UI follows that state and changes it only through commands
(`a.Exec(id)`) or `App` methods. Background goroutines never access `App` directly; they hand their results to
`a.W.Update(func())` and the main thread applies them (see [Background work](#background-work)). The state is plain Go
fields, so `app` says when it may have changed: `Window.Changed` asks the UI to read it again once the current event is
done. `Exec`, `RunKey` and `a.W.Update` call it themselves. How the UI side of this protocol looks (beats, what a view
function takes, ui's own view state, `internal/uikit`) is in [ui.md](ui.md).

`App` is two parts, `type App struct{ W *Window; Ws *Workspace }`, and every use names the part it reads (`a.Ws.Repos`,
`a.W.Update`), so a field's lifetime shows at the call site. Nothing is promoted.

- `Window` holds what belongs to the window and survives a workspace switch: the window itself (`Win`, `Update`, `beat`,
  `HasMenu`, `StateDir`, `Windows`, `Slot`, `ownStore`), the renderer (`Rend`, `RenderOpen`), the process-wide part of
  state.json (`Shared`) and the window's layout (`Lay`) (see [Multiple windows](#multiple-windows) and
  [state.md](state.md)), what main hands the window (`Main MainHooks`: the Settings / About windows and their callbacks,
  `LogDir`, `LastCrash`), the system hooks tests replace (`Host Host`: `Trash`, `OpenURL`, `ShowPath`, `InFinder`,
  `OpenDialog`, `SaveDialog`, `Preview`, `Pointer`, `clock`), the Output panel (`Output`, `BottomTab`), the
  dialog stack (`dialogs`), the focus request (`focus`), the frame-phase queues (`after`, `ticked`), the save state
  (`save`: whether a `Flush` is queued and when the last one ran), terminal pane IDs (`lastPane`, unique across
  switches), ui's per-window view state (`View`, an `any` that `app` never looks into) and `Proc`. A new per-window
  field goes here.
- `Proc` (`*Process`, `app/process.go`) is the seam to the world outside the process: clipboard (`CopyText`,
  `ReadClipboard`, `CopyFiles`), `FetchImage`, `TermdStart` / `TermdLog`, `LSPOptions`, `LSPSampleMem`,
  `CleanOrphans` / `OrphanLogf` and `Updates`, plus the tunables: timeouts (`LSPTimeout`, `LSPEditTimeout`,
  `LSPSignatureTimeout`, `LSPActionGrace`, `FormatTimeout`, `LintTimeout`), delays (`LoadingDelay`, `QuickLoad`,
  `BigReloadGap`, `ExcludeDelay`, `AllOpenWait`, `RestoreGap`), caps (`TermHistCap`, `TermHistMax`, `MaxIndexSymbols`)
  and the replaceable lookups `LSPSpecs` / `LsFiles`; the language features' part of these is `langclient.Env`, embedded in
  `Process`. `app.System` is the real one (main fills `TermdLog`, `RestoreGap` and
  `Updates` before the first window); each window gets a copy when it is created. A test changes its own `a.W.Proc`, or
  `app.System` before it creates the App (the window registry builds the shared language server hub from `app.System`).
  Both test packages' `TestMain` start from `app.System.Offline()`: an in-process clipboard, no-op file copy, no network.
  The process's mutable state hangs off `Process.shared` (`*procState`, `app/procstate.go`), a pointer every copy
  shares, so what one window changes the others see: the keymap (`Proc.Keys()`, a `Keymap` that applies
  keybindings.json onto the command table), the local history stores, the Markdown image cache, the askpass server and
  its registry, the claimed terminal pids and the panes queued to claim one, the termd status, the
  hunk caches, the files copied in a file tree (`CopiedFiles` / `SetCopiedFiles`), how the text last copied in an editor was taken (`CopyCode` / `ReadCode`), the settings page another window asked for (`WantSettingsPage` / `TakeSettingsPage`), the open Settings
  window's view state (`SettingsViewSlot`, opaque to `app` like `Window.ViewSlot`) and the once-per-process launch log
  flag (`langclient.Env` keeps its own in the same way: the language server memory sample and the orphan sweep). `System` is the only package variable in `app` written after init
  (`pkg-vars-written/app` = 1); the command table is built in init and only has its keys applied by the keymap.
- Everything else is in `Workspace` and starts fresh on a switch: the repositories (`WsPath`, `WsRoots`, `Repos`,
  `Selected`), the repos added to / removed from this workspace (`Added`, `Hidden`) and the session it was opened with
  (`saved`), one state struct per module (next section), plus `Zen ZenMode`, `Quit QuitState` (the leave questions),
  `Net NetJobs` (Fetch / Pull all, remembered credentials, clones), the pending list requests (`listReqs`), the next toast
  (`saying`, see [Talking to the user](#talking-to-the-user)), the bottom panel's maximized flag (`BottomMax`) and `life` (ctx, watching, startup timing).
- `Repo` is the domain model in `internal/repo` (`app.Repo` is an alias of `repo.Repo`; no embedding): what was read
  (`Status`, `Branches`, `Tags`, `Extra`, `Tasks`, `Err`, `Loading` / `Loaded` / `LoadedAt`, `Plain`), `Wt` (worktrees:
  the list, the lazily computed info and its `core.Latest`, nested worktrees, the per-worktree watchers), `Ops` (the
  write-command queue: `Busy`, `Queue`, the running op) and the background bookkeeping (ctx, watcher, the last and the
  pending refresh reason, the file-tree hints, the task stamp). Its unexported fields are reached through small methods
  (`Ctx`, `Cancel`, `Gone`, `Running`, `Queued`, `Ops.Next` / `Finish`, `Wt.SyncWatches`, `Hints` / `TakeHints`,
  `BeginWatch` / `EndWatch` …); `repo` holds only data and methods that look at data, and imports neither `app`, `ui` nor
  mygo's ui (the [layer table](../architecture.md#layers)). How a repository is read, how its queue runs and how its watcher starts stay in `app`.
- What each module keeps per repository is an attachment on the `Repo` rather than a field (`repo.ExtKey[T]`, mirroring
  `docs.ExtKey`): `PanelOf(r)` (its Git panel section), `HistOf(r)` (its history), `TreeOf(r)` / `FilesOf(r)` (its file
  tree, the expanded flag, excluded files, the empty-directory scan), `TermsOf(r)` (its terminals) and `rebaseOf(r)` (the
  interactive rebase plan, which outlives the wizard). Attachments are created on first use and dropped with the
  repository. Settings (show worktrees / stashes in the Git panel) are read from `Window.Shared.Settings` where they are
  needed, not through the `Repo`.

The arch metric `app/big-structs` keeps `App`, `Window`, `Workspace`, `Repo`, every `app` / `repo` struct hanging directly off
them and every per-repository attachment at ≤ 25 fields; when one fills up, split it by owner rather than raising the limit. `app.Blank()` is an `App` with an empty
`Window` and `Workspace`, for tests that only need settings or the command table (a bare `&app.App{}` has nil parts).

### Modules

The features inside package `app` are modules: file groups (two of them packages of their own) listed in `internal/arch/modules.go` (`AppModules`). Each module's
methods hang on its own facade type, `type XMod struct{ a *App }`, which callers get from an accessor on `App`: `a.Ed().Save(d)`,
`a.Term().NewTerminal(r, dir)`, `a.Win().RequestFocus(app.FocusEditor)`. A module with state keeps it in one struct on `Workspace`
and/or in an attachment on each `Repo`, and only the module's own files touch its fields. Its own code reads the
workspace struct through the facade's `st()` accessor (`em.st().Docs`, `gm.st().Sel`), so the path `a.Ws.Editor` is written
once.

| Module | Facade | Files | State (where it hangs) |
|---|---|---|---|
| terminals | `Term()` `TermMod` | `terminals.go`, `termeditor.go`, `termhist.go`, `termd.go`, `termtext.go`, `agents.go`, `termcommands.go`, `tasks.go` | `Terminals` (`Workspace.Term`), `RepoTerms` (`TermsOf(r)`) |
| search | `Search()` `SearchMod` | `search.go`, `searchdoc.go`, `searchfollow.go`, `searchhits.go`, `places.go`, `searchrecent.go`, `replace.go`, `replacepreview.go`, `replaceundo.go`, `replacechanged.go`, `searchcommands.go` | `SearchState` (`Workspace.Search`) |
| history | `Hist()` `HistMod` | `history.go`, `histrows.go`, `histload.go`, `histfilter.go`, `histquery.go`, `histref.go`, `localhist.go`, `compare.go`, `blame.go`, `histcommands.go` | `HistPanel` (`Workspace.Hist`), `History` (`HistOf(r)`) |
| palette | `Palette()` `PaletteMod` | `palette.go`, `palettefind.go`, `palettemix.go`, `palettenames.go`, `palettepeek.go`, `palettequery.go`, `palettesym.go`, `palettecommands.go` | `PaletteState` (`Workspace.Palette`, including the outline cache `olCache`) |
| filetree | `Tree()` `TreeMod` | `tree.go`, `treeclip.go`, `treediff.go`, `treedrag.go`, `treeload.go`, `treecommands.go`, `chosen.go`, `dirtip.go`, `emptylazy.go`, `exclude.go`, `filecompare.go`, `fileops.go`, `fileundo.go` | `TreeState` (`Workspace.Tree`), `RepoTree` (`TreeOf(r)`) |
| gitpanel | `Git()` `GitMod` | `changes.go`, `gitchosen.go`, `untracked.go`, `wtstate.go`, `stash.go`, `stashing.go`, `commit.go`, `gitcommands.go` | `GitPanel` (`Workspace.Git`), `RepoPanel` (`PanelOf(r)`) |
| editors | `Ed()` `EdMod` | `tabs.go`, `docload.go`, `groups.go`, `tabswitch.go`, `openeditors.go`, `mirror.go`, `held.go`, `mdside.go`, `mdplace.go`, `peek.go`, `autosave.go`, `hotexit.go`, `editorconfig.go`, `cliwait.go`, `edsession.go`, `lastedit.go` | `EditorState` (`Workspace.Editor`) |
| repos | `Repos()` `ReposMod` | `repos.go`, `watch.go`, `repoload.go`, `ready.go`, `wtwatch.go`, `docstatus.go` | the `Repo` values themselves (`internal/repo`) |
| gitops | `Ops()` `OpsMod` | `ops.go`, `gitrefs.go`, `conflicts.go`, `conflictwhole.go`, `queue.go`, `ending.go`, `landed.go`, `putback.go`, `rebase.go`, `clone.go`, `gitdaily.go`, `submodules.go`, `askpass.go`, `gitwhy.go`, `ongoing.go`, `hunks.go`, `lines.go`, `changeops.go`, `diffedit.go`, `diffnav.go` | `Repo.Ops` (the write-command queue), `repoRebase` (`rebaseOf(r)`), `putBack` (`putBackOf(r)`), `wtMerge` (`wtMergeOf(r)`), `NetJobs` (`Workspace.Net`) |
| worktrees | `Wt()` `WtMod` | `worktrees.go` | `Repo.Wt` |
| workspaces | `Space()` `SpaceMod` | `workspaces.go`, `session.go`, `openarg.go`, `windows.go`, `recentws.go`, `emptyws.go`, `savews.go`, `allopen.go`, `updates.go`, `clitool.go` | the `Workspace` and the window registry, `QuitState` (`Workspace.Quit`), `SpaceState` (`Workspace.Space`) |
| settings | `Prefs()` `PrefsMod` | `settings.go`, `settingsfile.go`, `keybind.go` | `workspace.Settings` (state.json) |
| markdown | `MD()` `MDMod` | `markdown.go`, `mdimages.go`, `mdimagenet.go`, `render.go`, `image.go`, `links.go` | the renderer (`Window.Rend`) |
| window | `Win()` `WinMod` | `dialogs.go`, `focus.go`, `lists.go`, `zen.go`, `bottommax.go` | the dialog stack, focus request and list requests on `Window`, `ZenMode` (`Workspace.Zen`), `Workspace.BottomMax` |
| problems | `Probs()` `problems.Mod` | the package `internal/app/problems`, see [Modules as subpackages](#modules-as-subpackages) | `problems.State` (`Workspace.Probs`) |
| langclient | `LSP()` `langclient.Mod` | the package `internal/app/langclient`, see [Modules as subpackages](#modules-as-subpackages) | `langclient.State` (`Workspace.lsps`: registered documents, hover cache, workspace symbol index, completion words, snippets) |

What stays on `App` (the module accessors and the methods in the core files `app.go`, `feedback.go`, `menu.go`, `frame.go`,
`commands.go`, `bind.go`, `datadrop.go`, `splittree.go`, `process.go`, `procstate.go`, `paletteitem.go`, `rowcache.go`,
`debounce.go`, `memtrim.go`, `probhost.go`, `langhost.go`, `probcommands.go`, `lspcommands.go`, `filelog.go`,
`windowstate.go`, `chords.go`) is the composition core:
the command table and `Exec`, talking to the user (`Ask`, `AskDanger`, `Fail`, the `Say` methods),
the frame phases (`BeginFrame`, `EndFrame`, `AfterFrame`), `MarkDirty`, the menu bar, the binding accessors and the dialog
openers that span several modules. Reads that only look at
workspace state are methods on `Workspace` (`Current`, `WsName`, `AnyLoading`, `TotalBehind`, and the read accessors
`HistState()`, `SearchView()` …), so a view handed `wsp *app.Workspace` can ask them without the whole `App`.

- **Facades are handles, not state.** A facade holds only the `*App` and reads `a.Ws` / `a.W` on every call, so a facade
  value stays valid across a workspace switch; still, take it where it's used (`a.Ed().Save(d)`) rather than keeping it in
  a field. Its field is unexported, so a ui function that is handed a facade can call the module's methods but can't
  reach `App` state through it. `st()` is the same: it returns a pointer into the current `Workspace` and is called
  again each time.
- **Module to module, by calling the facade.** A module that needs another one calls its facade methods directly:
  `em.a.Term().CloseTermTab(t)` inside a facade method, `a.Term().CloseTermTab(t)` in free functions, methods of other
  types and command closures. The facade's method set is the module's interface; unexported methods are for other
  modules in the package, exported ones also for ui. Don't declare an interface per module used: it would have no
  second implementation, since tests run a whole `App`. A module that really needs a narrow seam becomes a package with
  a `Host`, see [Modules as subpackages](#modules-as-subpackages). A method lives on the module that owns the data (the
  file-to-repo lookup `repoOfPath` is a `Workspace` read; `ToggleArea` / `ToggleSidebarMode` are window layout and live
  on `WinMod`; saving and reopening the session's tabs is `EdMod.saveTabs` / `restoreTabs` in `edsession.go`; opening a
  batch of tree rows side by side or into a dropped-on group is `EdMod.openFilesSide` / `openFilesIn`).
- **A module's data stays its own.** Other modules call a module's facade methods, never its fields and never methods of
  its state types: saving and restoring a session goes through `GitMod.savePanel` / `restorePanel`,
  `TreeMod.saveRepoTree` / `restoreRepoTree` and `TermMod.restoreTerms` rather than `RepoPanel.save` / `restore` or
  `RepoTerms.restore`; the language features drive the palette they borrow with `PaletteMod.showDefs` / `openAsk` /
  `askBusy`: a `paletteAsk` holds what the palette shows (heading, rows, the busy one), so the palette never reads their
  `RenameAsk` / `ActionAsk`. Three arch metrics hold this at 0: `modules/cross-refs`
  counts references to a module's state fields from other `app` files (tests don't count);
  `modules/foreign-state-calls` counts a module's code calling a method or reading / writing a field of a type declared
  in another module's files (module state such as `RepoPanel` or `TreeState`, attachments, the structs inside them and
  values a module hands out; facades, composite literals and types declared in core files or other packages don't
  count; one count per selector); `modules/cross-refs` only sees the types in a module's `State` list, so
  `modules/unlisted-state` counts the structs declared in a module's files that hang on `Workspace` or on a repository
  but are missing from that list. A module's code is attributed by facade receiver first, then by file (`AppModules` in
  `internal/arch/modules.go`); files in no module are the composition core.
  Value types several modules share live in core files instead of in one module: `PaletteItem` / `PaletteKind`
  (`paletteitem.go`, built by the module whose things are listed, shown by the palette). A row says itself what Enter
  does, so the palette knows nothing about tasks, snippets or settings: it goes to a place (a file, a line), runs a command
  (`cmd`) or calls `run`, after closing unless `stay` is set. Helpers that need nothing from
  `App` move out to a package (`internal/shellrun`: running a formatter or linter command through the login shell and
  quoting for it; `files.Tilde`).
- **Per-document state** of a module is an attachment on the document rather than a `Doc` field (`docs.ExtKey[T]`):
  `BlameOf`, `FormatOf`, `lintOf`, `SnippetsOf` and `PopupsOf` (completion list and Hover / Signature Help tip).
- **Per-repository state** of a module is likewise an attachment on the `Repo` (`repo.ExtKey[T]`, `repo.Ext` creates it on
  first use, `repo.ExtIf` returns nil if it was never created): `PanelOf`, `HistOf`, `TreeOf` / `FilesOf`, `TermsOf`,
  `rebaseOf`. Declare a key function next to the state type (`func panelExtKey() repo.ExtKey[RepoPanel]`) and an
  accessor; `app/big-structs` measures every attachment type.
- **Commands** are registered from the module's own `*commands.go` file (`termKeyCommands`, `searchMenuCommands`,
  `treeKeyCommands`, `gitPanelKeyCommands`, ...); see [Command registry](#command-registry).
- **Frame and refresh hooks.** A module that needs work on every beat gets a call in `BeginFrame` (below); one that has
  to follow a repository refresh gets a step in `afterRefresh` (`app/watch.go`). `repoLoad.apply` (`app/repoload.go`) puts the new
  state into the `Repo` and calls `afterRefresh(r, refreshDelta)`, which runs the steps in a fixed order: language
  servers after a branch switch, the Git panel's stashes and the file tree's submodule states, the running rebase, the
  history selection, plain folder / repository changes, worktrees, ref history, the file tree increment, change marks,
  the repo's tabs, the Git panel selection.

Every file of `internal/app` belongs to exactly one module or is listed as a core file (`CoreFiles` in
`internal/arch/modules.go`); `TestAppFiles` fails on a file that is neither, and `TestModuleDoc` keeps the table above in
step with the code. Code in a core file is outside the module rules, so a file must not end up there by being forgotten.

A new module adds its entry to `AppModules` (name, facade type, files, state types; or its package), declares its facade type, accessor and
`st()` at the top of its first file, and puts its methods on the facade; ui tests read module state through `uitest` accessors (`TermTabs`, `TreeSel`,
`Docs`, ...), not fields.

#### Modules as subpackages

Two modules are real Go packages under `app` rather than file groups inside it: `internal/app/problems` (check commands and
language-server diagnostics, the Problems panel's state) and `internal/app/langclient` (the editor's language features). Both
are built the same way:

- The package imports neither `app` nor `ui` (the [layer table](../architecture.md#layers)). Everything it needs from the window comes through one interface,
  `Host`, made of small groups by purpose. A core file in `app` implements it (`probhost.go` with
  `probHost{a}`, `langhost.go` with `langHost{a}`) and hands out the facade: `func (a *App) LSP() langclient.Mod`. Like any
  facade, `Mod` holds only the host, and the host reads the state from `a.Ws` on every call, so it follows a workspace switch.
- What other modules and ui call is exported; the rest stays unexported, which the compiler now enforces instead of the module
  metrics. Other modules call its facade like any other (`a.LSP().SyncLSP(d)`, `a.Probs().SyncProblems(d)`). `AppModules`
  lists both with their package (`Pkg`), so `modules/foreign-state-calls` covers them, and the metrics that count things
  "in `app`" count in these packages too.
- Its commands (`probcommands.go`, `lspcommands.go`) stay in `app`, because commands are built by the core.
- Its tests use a fake host when they only need the module; tests that drive a whole window stay in `app` and go through the
  facade: `problems.Mod.SetLint` / `LintSet`, `langclient.Mod.Activity` (what it is waiting for and holding), `ServersOf` and
  `ApplyEdit` exist for them.

The host of `problems` has four groups: `Editors` (open tabs, opening at a line), `Servers` (servers attached to a
document, the login shell), `Space` (`ProblemState()`, repositories, settings, toast, whether the bottom bar shows the
Problems tab) and `Runner` (background `Scope`, `LintTimeout`, `Log`).

`langclient` is everything the editor knows about a language: completion, hover, Go to Definition, Find References, Rename
Symbol, Code Actions, formatting, Signature Help, symbols and snippets, with a language server or without one. It is one
package on purpose. The parts that work without a server aren't a separate layer: completion merges the server's items,
snippets and words into one list and replaces it when the server answers; Go to Definition, hover and references ask the
server and fall back to the name-based lookup; `Format` picks the server or a command. Splitting them would have turned those
calls into two more interfaces, each wider than any of the host's groups.

- The host groups are `Space` (`LSPState()`, the workspace's background `Scope`, repositories, their file lists, the other
  windows), `Process` (settings, the state folder, `Env`, the shared `Hub`), `Notices` (toast, Output, Finder), `Tabs`,
  `Opener`, `Saver` (writing files, local history, reporting a refactoring), `Palette` (the Command Palette it borrows to
  list symbols and definitions), `Places` (the references and implementations the sidebar's Search page lists) and `Problems()`, the five methods of `problems.Mod` that
  take a server's diagnostics.
- It doesn't know the palette's row type: it returns `langclient.Item`s and `PaletteMod.langRows` turns them into `PaletteItem`s.
  What a refactoring changed goes back as `[]Refactored`; the toast, the Output entries and the undo record are written by
  `reportRefactor` in `app`.
- `langclient.Env` holds its process seams and time limits (`LSPOptions`, `LSPSpecs`, `LSPTimeout`, `MaxIndexSymbols` …) and is
  embedded in `app.Process`, so tests still write `a.W.Proc.LSPTimeout = …`.

To move another module the same way: list what its code calls on `App`, `Window`, `Workspace` and other facades (that becomes the
host), move shared helpers that need nothing from `App` into a package of their own first (`shellrun`, `files.Tilde` and
`docs.ReadOutline` came out of these moves), keep its commands and the host in core files, and give its `AppModules` entry a
`Pkg`. The next candidates are much wider: `window` is called by 13 modules (and its `Dialog` type names other modules'
types) and `markdown` calls 6.

### Frame phases

The UI reads `app` state again in beats (see [ui.md](ui.md#when-a-beat-happens)), and each beat runs in fixed phases
(`app/frame.go`; `ui.View` hooks `BeginFrame` and `EndFrame` into the window, which also runs them once when its content is
built):

1. `a.BeginFrame()`: the menu bar (`SyncMenu`), auto-save (`AutoSaveTick`), the modules' per-beat resets (the file
   tree's and terminals' "has the keyboard" reports), the bottom panel's maximized flag (cleared while the bottom panel
   is hidden), then the sync of every editor tab on screen (the current tab of each editor group, none while the bottom
   panel is maximized): inline blame, problems, the language server (`SyncLSP`, `LSPTick`), snippets, word completion,
   the inline change card (`SyncPeek`), and the Diff's edit-in-place binding (`BindDiffEdit`). An open Command Palette
   updates its list last (`UpdatePalette`). The UI never calls these itself.
2. The beat: the UI's bindings read state again, and what came out different changes or rebuilds its elements.
3. `a.EndFrame()`: runs what was queued with `a.AfterFrame(func())` (changes that should wait until the UI has caught
   up: removing or moving a repository, "Reveal in File Tree" from a tab menu), follows the current file, and reports
   whether another beat is needed, including when the tabs shown differ from the ones `BeginFrame` synced (a tab
   switched in between gets its sync on the next beat).

Before `BeginFrame`, `ui.View` drops the view state of repositories and editor groups that are gone and fits the panels
to the window; during the beat it shows the pending toast (`TakeSaid`). A workspace switch drops what was queued with
`AfterFrame`: it was about the old workspace. Nothing here runs while the window is idle: without input,
background results or a timer there is no beat, and frames the widgets draw on their own (the caret, scrolling, terminal
output) don't make one.

The UI reports what `app` needs to know about the widgets through methods, never by writing fields: `PickGitRow`,
`PickTreeRow` and `PickSearchRow` (the row the user chose in a list), `NoteTreeFocus` (the file tree has the keyboard:
⌘N creates there, `FileTree` commands dispatch), `NoteHistFocus` (the history panel has it: ⌘F searches there),
`NoteTreeDrag` (a row is being dragged: the tree doesn't follow the
current file). Commands ask `TreeHasFocus`, `HistHasFocus` and `TermHasFocus` (set by `FocusPane`, which the UI calls for the terminal
pane that has the keyboard). The focus reports are repeated on every beat, because `BeginFrame` clears them. What only
the UI reads (scroll positions, folded groups, room left for the panels) stays in ui's own view state
(`ui/winstate.go`).

### Dialogs

Every modal dialog is a value on one stack (`Window.dialogs`, `app/dialogs.go`); each type implements `app.Dialog`. The
values are confirmations (`Ask` / `AskDanger` push a `*ConfirmReq`), error alerts (`Fail` pushes an `*Alert`, replacing an
open one about the same repository), "save before closing?" (`*CloseAsk`), the quit / switch questions (`*Leave`),
worktree (`*WorktreeDialog`), branch / tag / remote (`*RefDialog`, including New Branch `DlgNewBranch`) and clone (`*CloneDialog`) dialogs, and credential prompts
(`*CredReq`, queued: only the oldest is shown).

- An `OpenXxx` method fills an `XxxDialog` and pushes it (`a.Ops().OpenNewBranch`, `a.Ops().OpenClone`, `a.Ops().OpenNewTag`, ...).
  The stack's methods are on the window module: `a.Win().ShowDialog` pushes (moving a value already on the stack to the top), `Dismiss` removes, `Shown` tests, and `Top[T]` /
  `All[T]` find values by type. Accessors such as `Confirming`, `Alerting`, `CloseAsking`, `WtDlg`, `RefDlg`,
  `CloneDlg` and `Cred` return the open one or nil.
- The title is the question, and with several repositories it starts with the repository's name ("web: Switch to dev?"):
  `Workspace.InRepo` (`a.inRepo`) adds it, for every question and form about one repository. Sentences below the title don't
  repeat it. `TestConfirmInRepo` counts the functions that ask.
- The UI draws `a.Win().Dialogs()` bottom to top, each in `dialogFrame`. Esc, clicking the mask, Cancel or answering dismisses the
  value, so there are no separate "open" flags. Answers that change state are module methods (`Win().AnswerConfirm`, `Win().AnswerClose`,
  `Space().LeaveAnswer`, `Ops().AnswerCred`); a dialog's text fields bind through its `Inputs()`.
- The stack belongs to the window; switching workspaces keeps only alerts (the other dialogs ask about the old workspace).

Anything that loses data, changes a remote or rewrites history goes through `AskDanger`; `app/danger_test.go` counts those
call sites from the source. What can be undone asks without the red button and offers Undo afterwards: restoring or importing
settings, resetting shortcuts. Importing is red only when it brings commands that would run.

**Over the Settings window.** The Settings window has no state of its own in `app`; it tells the window it belongs to when the
user goes there and back (`Win().AtSettings`, from its focus). While they are there, `askSettings`, alerts about settings
(not a repository's, nor ones with a button into Output) and the sentence of `Say` are drawn by the Settings window
(`SettingsDialogs`, `TakeSaidAtSettings`) instead of the main one, which would have to come to the front for a question about
something you're doing elsewhere. A dialog stays where it was asked; closing Settings cancels its questions.

### Talking to the user

Everything `app` tells the user goes through `app/feedback.go`, by whether they have to stop and by how it went:

| Call | When | What it looks like |
|---|---|---|
| `Ask` / `AskDanger` | before a repository changes or something is lost | dialog; the action runs only on its button |
| `Say` | it worked, it started, or a plain note | toast |
| `SayNot` | nothing was done and nothing went wrong: not possible now (`XxxWhy`), nothing to do, stopped halfway for the user to go on, canceled | toast, muted info icon |
| `SayFailed` | it failed, nothing was lost and one sentence covers it (no answer from a language server) | toast, red icon |
| `Fail` | it failed and has to be read: writing a file, a Git command, saving settings | error alert with the raw text |

- `Offer(label, fn)` puts a button on the sentence just said ("Undo" after discarding lines or replacing in files, "Show
  Output" after a batch that partly failed). A toast with a button stays 8 s; `fn` does nothing once another workspace is open.
- `SayMore` appends to the sentence said in the same beat. A later `Say…` in one beat replaces an earlier one.
- The pending sentence (`Saying`) is unexported on `Workspace`; ui takes it with `TakeSaid` and draws it in `ui/saying.go`, the
  only place that adds toasts. The Host interface of `langclient` has the same four methods and `Offer`, that of `problems`
  the first three (no `SayMore`).
- Titles of failures read "X failed", from the command's name.
- An error alert replaces the previous one about the same repository (`Alert.repo`, nil for anything else). Alerts about
  different repositories queue up, and `Dialogs` shows the oldest: two commits whose hooks both failed are two alerts, one
  after the other.

**How a Git command ends** is decided in one place, `OpsMod.report` in `app/ending.go`, for queued commands, batches, clones and
commands typed in the palette: the Output entry first, then the toast or the alert, both starting with the repository's name when
the workspace has several (`inRepo`; you may be looking at another one by the time a push ends). A command that differs says how in
`Op.End(out, err) Ending`, and never logs or shows anything itself:

| Field of `Ending` | Meaning |
|---|---|
| `Stopped` | it stopped halfway (a conflict): say this instead of reporting a failure |
| `Action` / `Do` | the button of the message when it stopped or worked ("Open config.yaml") |
| `Mixed` | it worked, but something is left to deal with: `Done` is said the way `Stopped` is |
| `Done` / `Log` | the sentence for success, and the text for Output |
| `Err` | the error to show instead of Git's own |
| `Quiet` | the caller sums up (batches) or asks something next |
| `Output` | show the bottom panel's Output (`>git` in the palette) |
| `Again` | go back to the form that was filled in: the alert gets "Edit and Try Again" (clones) |
| `Next` | what follows however it ended (the next repository of a batch, "force it?") |

`TestEndOp` lists the cases, `TestSaying` the three kinds of toast.

### Focus requests

To give the keyboard to a particular widget, `app` doesn't touch the widget (it has no access to it). Instead it files a
request on the window (`app/focus.go`): `a.Win().RequestFocus(app.FocusEditor)` (also `FocusFiles`, `FocusGit`,
`FocusOutline`, `FocusHistory`, `FocusSearch`, `FocusReplace`), `a.Win().RequestTermFocus(tab)` (nil: the bottom panel's current terminal tab), or
`a.Win().RequestFocusOn(app.FocusReq{To: app.FocusCommit, Repo: r})` / `{To: app.FocusTermFind, Pane: p}` for one
repository's commit box or one pane's find bar. The UI function that builds the target passes it to `takeFocus`
(`ui/live.go`), which on every beat asks `a.Win().TakeFocus(...)` (`TakeTermFocus`, `TakeFocusOn`); that clears the
request and returns true, and the element gets the focus. `WantsFocus` peeks, `DropFocus` withdraws a request whose
target went away.

There is one request at a time: the keyboard can only be in one place, so a later request replaces an earlier one, and a
request for something not on screen can't linger and grab the keyboard later while something else was asked for. A
request for the editor waits while the tab is still loading; a tab that has no use for it (a Diff, a preview, a file that
can't be opened) leaves the keyboard on its group's card. `switchTo`
clears the request. A request nobody takes expires: at the end of a beat (`EndFrame` → `expireFocus`) one older than
`focusTTL` (5 s) is dropped, so a widget that appears minutes later (the bottom panel reopened, the sidebar switched
back to Files) doesn't grab the keyboard. It isn't dropped after a single beat because targets often appear a little
late (a file still loading, a terminal still starting, a sidebar page just switched).

### Bindings and list requests

Some values a widget edits are application state: a text input's string, a checkbox's bool, the rows chosen in a
list. The UI gets pointers to them from binding accessors (`app/bind.go` and the modules): `TreeSelection`, `ChangeSelection`, `SearchInputs`, `HistQueryInput`, `FilterInput`, `CommitMsgInput(r)`,
`PaletteInputs`, `PanelSize(app.PanelSidebar, def)`, `SettingsInput`, and per-dialog `Inputs()` (`CredReq`,
`CloneDialog`, `RefDialog`, `WorktreeDialog`), plus `Input()` on an inline edit (`TreeEdit`, `TermRename`) and
`FindInput()` for a terminal pane's find bar. The UI connects such a field to the widget's signal with `bound` /
`boundTo` (`ui/live.go`), which work in both directions; after the widget changed the value the UI calls the matching
"changed" method (`SearchEdited`, `HistQueryChanged`, `EditChanged`, `SettingsChanged`, `WtDirFollow`...). Every other
change is a named method (`Say`, `SetBottomTab`, `SetCommitMsg`, `CloseCommitBox`, `SelectSearchRow`,
`SelectPaletteRow`, `WtSetNewBranch`, `WtSetBase`, `Group.NoteSize`, ...). `internal/arch` counts direct assignments
from `ui` to fields of `app` types (`ui/state-writes`, any receiver, including `&x.F`); it is 0 and ratcheted.

Lists, inputs and scroll positions (the file tree, Git panel, history, search results, Command Palette, tab strips, ...)
belong to ui. When an action needs a list scrolled (reveal a file, select a commit, open the palette) or a ⇧-range
extended, it files a list request (`app/lists.go`): `a.Win().ListDo(app.ListFiles, app.ScrollIntoView, row)` (also
`ScrollStart`, `ScrollCenter`, `ExtendTo`). One slot per list, the later request wins; the UI's `listReqs`
(`ui/live.go`) takes it with `TakeListReq` on the next beat, so a request for a list that isn't on screen waits until it
is.

`app` never builds widgets: window shortcuts are a list the UI registers (`WindowKeys`), and Hover and Signature Help
bodies are data (`docs.Tip.Body` holds a `langclient.HoverTip` or `langclient.SigTip`) that the UI renders. `app`
imports mygo's `ui` package only for key / modifier types and plain data (key sets, fonts, decoded images).

### Background work

`internal/core` holds the async primitives, and `app` has no bare `go` statement (the arch metric `app/go-stmts` is 0):

- `core.Go(scope, work, apply)` runs `work(ctx)` in the background and calls `apply` on the main thread; `core.Do` is the
  same without a result. If the scope was cancelled by the time `work` returns, `apply` gets the zero value and `ctx.Err()`
  (so a "loading" flag can still be cleared) and `Do` skips its `then`.
- A `core.Scope` is a ctx plus the function that gets back to the main thread. `app` builds them with `wsScope(a)` (cancelled
  when the workspace closes), `repoScope(a, r)` (also cancelled when the repository is removed) and `keepScope(a)` (never
  cancelled: write commands that must still log and report, results that carry a connection to clean up). Take the scope on
  the main thread before starting; `scope.Alive()` checks it later.
- `core.Latest` is "only the last request counts": `core.GoLatest(&l, scope, work, apply)` drops results that a newer call
  replaced; code with its own callbacks uses `l.Next()` and `l.Is(n)`. `docs.Doc.Gen` is one (`Close` cancels it on every
  open document, so neither a closed window nor a workspace switch receives a late load), as is `files.Tree.Gen`.
- `core.Spawn` starts a goroutine that doesn't fit that one-trip shape: long-lived loops (watchers, polling, reading terminal
  output) that manage their own exit, and work that reports back several times, never reports back, or feeds a parent
  goroutine. Each such site says why in a comment.

### Switching workspaces

Switching workspaces (`switchTo`, `app/workspaces.go`) records terminal folders, flushes state.json, closes the old workspace
(`Close`: cancels its ctx and pending document loads, detaches from the language servers, stops watchers, searches,
terminals, agents and clones), builds a new `Workspace` with `newApp` in the same `Window` and swaps the pointer; nothing is
copied field by field. It carries over the Command Palette history (`Palette.History`) and the language server
hub of an `App` without a window registry (`HandOver`), dismisses every dialog except alerts, drops the focus request and
what was queued with `AfterFrame`, and starts the new workspace.

### Command registry

Every action is defined exactly once as a `Command` in the registry. `buildCommands` (`app/commands.go`) assembles the
table in a fixed order: the shared commands are written there, and each module contributes its own from its `*commands.go`
file (`termKeyCommands` / `termMenuCommands`, `lspEditorCommands`, `searchMenuCommands`, `paletteMenuCommands`,
`treeKeyCommands`, `gitPanelKeyCommands`, `problemsMenuCommands`, `localHistCommands`, ...), spliced in at their place in the
menus. The terminal's key commands come first so that, with the keyboard in a terminal, they win `RunKey` over global and
editor commands on the same key. A command has:

- The id (e.g. `view.sidebar`), the name `Title`, the menu `Group`, `Sub` for the submenu it is in there, and `Sep` for a
  separator above it. `Short` is its name where the menu already says what it acts on ("Discard Changes…" on a file's row for
  "Discard Changes to the Selected File…"); `MenuLabel(id)` is the one a menu writes
- The shortcut `Mods` / `Key` and the focus context it applies in, `Context`: global / editor / Diff / file tree / terminal /
  commit box / search results / Git panel
- `Enabled` (preconditions, such as whether there is a current repository), `Why` (the reason a Git operation can't run
  right now, `app/gitwhy.go`; a non-empty value also counts as disabled, the command palette shows it after the
  grayed-out command, and pressing its key shows it as a message), `Run`, `Checked`. The palette's list is
  only rebuilt when what it was made from (`paletteSeen`: input, file lists, …) changes, which leaves out availability, so `UpdatePalette`
  refreshes each command row's detail and gray state in place on every beat (`commandState`; the selection stays put),
  and Return re-checks `CanRun`
- `Tells`: with a `Why`, `Run` says it itself, in full and with a button that helps (what needs a language server); such a
  command also runs from its key and the palette while it can't do its work
- `Writes`: running it changes files, a repository or a remote, or stops or clears something; ⌘P never preselects such a
  command (see [Navigation and the Command Palette](editor.md#navigation-and-the-command-palette)). `commandState` writes the
  repository and branch a Git command acts on after its group ("Git · web · main"; without the repository when there is one)
- `Danger`: red in context and button menus. Exactly the commands whose `Run` asks through `AskDanger` every time
  (`TestCommandDanger`); a menu asks `IsDanger(id)` and never decides by itself
- `Section`: the second half of the command palette grouping (the "Fold" in "Editor · Fold"); `Hint`: the key shown in the command
  palette when `Key` is 0 (a default key the editor handles itself; displayed only, not registered)
- `Local`: has a `Run`, but the key isn't registered on the window; a UI element handles it itself (the editor's ⇧⌥F, the editor's
  built-in commands), and `Run` is there for the command palette
- `Palette`: a key command without a menu item (empty `Group`) that the command palette lists anyway (the terminal's Find and
  Clear)
- `Custom` / `Shadowed`: used by custom shortcuts, see below

Generated from the registry:

- **The menu bar** (`BuildMenu` in `app/menu.go`). `SyncMenu` compares `menuSignature` on every beat and rebuilds only
  when it changes; the signature covers checked states, the repository list, recent workspaces, terminal profiles, the
  UI language, the shortcuts' revision and whether a key is being recorded, plus the workspaces open in windows (for the
  Dock menu). The menu bar belongs to the whole app (`Process.SetMenus`, which is `mygo.App.SetMenu` and the Dock's), and
  only the frontmost window's `App` syncs it, together with the Dock icon's menu (`DockMenu`: recent workspaces not already
  open, then New Window); a menu item's Click finds the `App` from the window passed in (`Windows.For(win)`).
  - A rebuild replaces the whole menu bar, 2–25 ms on the main thread, so it happens only when it has to (`menuStale`): the
    signature changed, or the menu bar isn't the one this workspace built last. Each build takes the next number of
    `procState.menuBuilds` and the workspace remembers its own (`menuBar.build`), so another window coming to the front, or
    another workspace in the same window, rebuilds, and coming back to the front with nothing changed doesn't.
  - A window builds no menu bar until it has drawn its first frame (`menuWaits`; `Windows.Ready` asks for the beat that
    builds it), or for `Process.MenuWait` (1 s) at most: mygo draws the first frame of a hidden window too, the limit is
    there so the menu bar can't stay empty. The window shows first, and a launch with a folder doesn't build a menu bar
    for the empty workspace its first beat still has. `Windows.frames` holds the windows still waiting.
  - The menus are `Menus`: File, Edit, View, Go, Terminal, Git, Repositories, then macOS's Window, and Help. Edit starts with
    the system's items (Undo, Cut…) and Help with the system's search field, which finds every item of the menu bar by name.
  - **Gray and keys** (`itemState`) follow the current state without a rebuild: `syncItems` compares about 170 items (12 µs) on
    every beat and again in `EndFrame`, because the beat in which the keyboard leaves a terminal may be the last one for a while,
    and changes only the items that differ. An item is gray when `CanRun` says no, unless its command `Tells`.
  - **An item shows its key only while pressing it runs that item** (`keyInMenu`, `keyOwner`). The menu bar gets keys before
    whatever has the keyboard, and AppKit swallows the key of a gray item too (see
    [pitfalls](../pitfalls.md#keyboard-and-shortcuts)). So a gray item has no key, and a key several commands share is on the one
    it means right now: ⌘W on Close Terminal while the keyboard is in a terminal and on Close Tab elsewhere, ⌘\ on Split Right
    only in a terminal. In the Settings window the keys of the editor, the terminal and the history are on none (`inSettings`,
    whichever window Settings belongs to). Clicking an item runs it wherever the keyboard is.
  - **⌘W closes what is in front.** Settings and About have no tabs, and `Windows.For` hands their clicks to the workbench window
    behind them, so Close Tab and its key close the Settings or About window itself (`closesFront`). Close All Tabs and Close
    Saved Tabs do nothing there: they are gray while Settings is in front (`tabsInFront`), and their click is dropped for About,
    which doesn't report being in front (`tabsBehind`).
- **Window shortcuts**. The UI registers `WindowKeys` (the global, Diff and editor commands' keys, each once) on the
  window root. With a menu bar, the menu receives key presses first, so menu shortcuts take precedence over the editor's
  shortcuts for the same key; without one (tests, `WORKBENCH_PLAIN`), the window-root registration catches them. The
  same key can mean different commands in different contexts (⌥⌘F is Show Only Lines Around Changes in a Diff and Replace in a file tab;
  ⌘\ splits the terminal or the editor, whichever has the keyboard). A key pressed on an item of the menu bar goes through
  `RunKey(mods, key)`, which picks the first command, in registration order, that can currently run (`keyOwner`). `RunKey` only
  dispatches commands that have a `Run`: the global / Diff / editor ones without `Local` (`windowKey`), plus those for
  the terminal and file tree. The window root and the terminal use `PressKey`: when nothing can run and the key belongs to an
  item of the menu bar (`menuKey`), it says why if the command knows, and takes the key either way, so ⌥J doesn't type ∆ into a
  file outside a Diff and ⌃- doesn't reach the shell. The few of these keys the editor widget has a default for, such as ⇧⌘U, are
  taken from it (`editorBindings`).
- **Two-stroke keys** (`Command.Chord`, `app/chords.go`): ⌘K Z (Zen Mode), ⌘K ⌘W (Close All Tabs), ⌘K ⌘S (Keyboard Shortcuts) and
  the others that VS Code has. The editor and the Diff have chords of their own that start with ⌘K, so whichever has the keyboard
  records the first stroke, and nothing on the window records it a second time; the second stroke is offered to the window's commands
  first (`Style.Chord` → `EdMod.RunChord`, or `chordSecond` when the menu bar got the key), then to the editor's own. Elsewhere `RunKey`
  records it in `Window.kbd.chord`, and `windowChord` (`ui/view.go`) registers the second strokes while it waits. In a terminal ⌘K
  clears the screen and there are no chords. A command whose key you change has no chord any more (`hasChord`).
- **Tooltips**: `Tip(text, id)` appends the key in parentheses at the end of a sentence; `KeyText` / `KeyHint` give
  keys for use mid-sentence. The UI writes them when it builds an element; changing a shortcut changes
  `KeysRev`, which rebuilds the window's content.
- **`docs/shortcuts.md`** (generated by `TestShortcutDoc -update`).
- **The conflict check** `TestShortcutConflicts`: ids are unique, and within one dispatch domain a key belongs to at most one command.
- **The command palette** (`>`).

#### The editor's built-in commands

The editor's built-in actions (copy line, multiple cursors, folding, ...) are registered as commands too, with ids of the form
`editor.<mygo's English name>`, generated by `editorCommands` from `editorTable`. They leave `Key` at 0 and are `Local`: they
don't go into the menu bar or window shortcuts, and the editor handles their keys itself. The registry only uses them to generate
the command palette and the shortcut docs. `Run` is wrapped in `inEditorChecked`, which re-checks `Enabled` before running
(mygo's commands ignore read-only) and hands focus back to the editor afterwards. Commands that scan the whole text (Fold All and
the like) are disabled when the file exceeds `MaxWholeTextBytes` (1 MB).

#### Key-only commands

Commands without a `Run` only register a key; they go into neither the menu bar nor the command palette (empty `Group`).
The UI element in question handles the key by id itself, because the state it needs exists only in the UI (the conflict
block under the cursor, the text in the commit box, the selected row of a list). Currently these are:

- `merge.*` for merge conflicts
- `commit` for the commit box
- `search.replaceOne` / `search.dismiss` for search results
- `tree.*` for the file tree list (except `tree.duplicate`, see below)

They are registered from their module's command file (`treeKeyCommands`, `searchKeyCommands`, `gitPanelKeyCommands`),
except `merge.*`, which is written in `buildCommands`.

These file tree keys must not get a `Run`: `RunKey` dispatches file tree commands that have a `Run` on the window, and
the key would no longer reach the list. `tree.duplicate` (⌘D) has a `Run` on purpose: ⌘D is also the terminal's split, so
a press the menu bar did receive goes through `RunKey`, which lands on `tree.duplicate` when the keyboard is in the file
tree. `tree.undoKey` (⌘Z) only goes into the docs; the key is handled by ui's
`fileTree.keys`.

The Git panel's `changes.toggleStage` / `changes.discard` have a `Run` (for the command palette), but when the list has focus
the list handles the keys itself (`ui/gitbar.go`).

`TestShortcutConflicts` checks that everything with a `Group` has a `Run`; `TestRunlessCommandsHandled` checks that everything
without a `Run` has a key, isn't global, and has its id handled somewhere in `internal/ui`.

#### Plain folders

When the repository Git commands act on (`GitRepo()`, the one touched last) is a plain folder (not a Git repository), all
`git.*` commands are disabled, except those that don't look at it (refresh, cancel, Fetch All / Pull All / stop, and
Interactive Rebase, which goes by the commit selected in the history) and "Run Git Command…" (which can `git init`).

### Custom shortcuts

`app/keybind.go`. Keys the user has changed are stored in `keybindings.json` in the state folder:

- Only keys that differ from the defaults are recorded; an empty `key` removes the default key.
- Key notation is read by `ParseKeys` (both `cmd+shift+p` and `⌘⇧P` work). The file is parsed as JSON first, and if that fails,
  as JSONC with comments and trailing commas stripped (`workspace.StripJSONC`). Only the top level must be an array
  (`parseKeybindings`): an element that isn't `{"command": string, "key": string}` (say `"key": 1`) is kept as its compact
  raw JSON in `Keybinding.bad`, reported like any other unreadable entry, and written back verbatim when the settings page
  rewrites the file, so one bad entry neither drops the others nor blocks editing; Reset All removes it too.
- A command that was merged into another is listed in `oldIDs` (old id → the one that took over), so an entry written for it
  still applies; the file has the new id the next time Grove writes it.
- The keymap (`Keymap`, `Proc.Keys()`) recomputes everything from the default keys each time it applies the file (the
  defaults are recorded the first time, `saveDefaults`), so "reset" just means deleting that entry from the file. A
  command's `Mods` / `Key` are its effective keys, and menus, shortcuts and tooltips keep reading them from the
  registry. The command table is shared by the whole process.

**Conflicts** are computed per dispatch domain (`keyDomain` / `clash`): keys of the editor, the Diff tab and the history all belong to the
global domain, and two commands conflict only if they are in the same domain, in the same context (or one of them is global), and
on the same key. On a conflict the user's configuration wins: the original command loses its key and `Shadowed` records what
displaced it. When the key of an editor built-in command (`editor.*`) is changed, `editorKeys` generates a `text.Binding` for
ged's editors (`EditorBindings` / `DiffBindings` / `DiffEditBindings`) and removes mygo's original default key. Chords and `when`
conditions are not supported.

**Where keys are changed**:

- The "Shortcuts" page of the settings window. While recording a key, `SetKeyRecording` keeps the menu from taking keys.
  The recorder's state lives with the settings window, so closing the window mid-recording turns recording off
  (`OnClosed` in `cmd/workbench`), and a new `SettingsView` turns it off as well.
- Editing `keybindings.json` directly in the editor: it is reread on save (`keybindingsSaved`). Entries that can't be
  parsed are reported once and listed on the settings page (`Keymap.Errors`); when the whole file can't be read, the
  settings page stops writing to it so as not to overwrite the original.
- Editing it in another program: the file isn't watched, but the settings page rereads it before every change
  (`rereadKeybindings`), so what was added there is kept and takes effect then.
- The file is written atomically (`writeFileAtomic`).

## Multiple windows and lifecycle

### Multiple windows

`app/windows.go`. Each window has one workspace and one `App`; a workspace is open in at most one window, and opening it again
brings that window to the front. "The same workspace" is decided on disk (`Windows.Find`), so a path through a symlinked folder or in
another case counts too; a symlink to a workspace *file* is a workspace of its own, since its relative folders start elsewhere.

- `Windows` is the registry of open workbench windows (the settings and About windows don't count).
- New windows are 1440×880, at least 960×600, offset 24 pt from the previous one.
- Each window has a slot, `Slot`, which determines its `StateKey` (1 is `main`, 2 is `main-2`, ...; new windows reuse closed
  slots first). mygo remembers window positions by `StateKey`.
- All windows share one `workspace.Store`. What is tied to the process (settings, recent workspaces and files, commit
  messages, search and task history, app version, last clone directory) is `workspace.Shared`: every window's `Shared`
  points at the registry's one copy (`Windows.shared`), so a change in one window is seen by the others at once.
- In memory, state.json is split by lifetime: `Window.Shared` (process-wide, above), `Window.Lay` (`workspace.Panels`:
  the window's layout, replaced by the next workspace's own layout on a switch) and `Workspace.Added` / `Hidden` (the
  repos added to / removed from this workspace) plus `Workspace.saved` (the session it was opened with, which
  `restoreTabs` reopens). There is no in-memory `workspace.State` on `App`: `App.state()` assembles one for `Flush` and
  the test store. Changes call `MarkDirty`, which coalesces them into one `Flush` per turn of the main thread (see
  [state.md](state.md#when-it-is-written)).
- The language server manager is process-wide too: the registry holds one hub (`Windows.lspHub`) that every window uses.
- When the same repository is open in two windows, each has its own watcher and terminals. Renaming or moving a file in one
  window moves its tabs in every window (`EdMod.filesMoved`).

#### Paths handed in from outside

Command-line arguments, paths forwarded by a second instance, `open -a Grove`, and items dropped on the Dock icon (`OnOpenFiles`
can't tell these apart; those collected during a cold start are dispatched together in `Restored`) all go to `Route`:

- Workspace files go to `place`: if one is already open, bring its window forward; if the frontmost window has an empty
  workspace, open it there (of several at once only the first: opening is queued, so the check runs again when the next one's
  turn comes); otherwise open one new window each.
- Folders go to `routeDir`: if it's already some window's workspace, bring that window forward; if it is (or its git root is) a
  repository in some open window, bring that window forward, jump to that repository and, for a folder inside it, select the
  folder in the file tree (`showDir`); otherwise `place`.
- Files go to the `OpenArgs` of the window that has their repository (`homeOf`): the innermost repository when they are nested,
  the frontmost window when several have it. A file outside every open repository goes to the window that already shows it, or
  else to the frontmost one. The same file in two windows would be two buffers. Files handed in together can go to different
  windows; the window of the last one ends up in front.
- Nothing (Grove launched again without arguments): the window used last comes forward.

The `grove` command (`internal/cli`, `cmd/workbench/cli.go`) goes to `Hand`, which uses the same rules and adds the line and column, `--diff`
and `--wait`:

- What is installed is a script that runs `Grove cli …`. That process checks the arguments, makes paths absolute and packs them into one argument
  (`--cli=<JSON>`). The single instance lock can't be let go before a process ends and `--wait` has to stay, so a second process (`cli-send`) tries
  the lock: with a Grove running the request is handed over, without one Grove is started with it through `open`.
- `--wait` listens on a socket in a private folder; the window connects (`cli.Attach`) and `waitTick` (`cliwait.go`) looks on every beat whether
  the tabs are still open. When the last one is closed it answers `done`, and the command returns 0. A window closed with unsaved changes, or Grove
  gone, breaks the connection and the command returns 1, so Git drops the commit instead of using half a message.
- Install “grove” Command (`clitool.go`, `cli.Install`) writes to the first of `/usr/local/bin`, `/opt/homebrew/bin`, `~/.local/bin` and `~/bin`
  that is on the login shell's `PATH` and writable, else to `~/.local/bin`. A script of Grove's is updated in place, another program called
  `grove` is left alone.

Items dropped into a window (`OnFileDrop`) and "Open File…" skip `Route` and stay in that window (`OpenArgs`). How `OpenArg` treats folders:
a repository already in the workspace jumps to its section; one that isn't asks whether to add it (recorded only in the session,
the `.code-workspace` is not changed); in a window with an empty workspace, the folder is opened as the workspace.

**Files in an empty workspace** (`emptyws.go`). They have no session of their own, so each window keeps them in
`saveState.loose` and `Windows.list` writes them next to its `""` in `windows` (`loose` in [state.md](state.md)). On every beat
`syncAround` looks at the folder of the current file and, when it changed, asks Git in the background which repository it is
in; the sidebar then offers to open that repository (`AroundRepo`, `OpenAround`). Whatever workspace an empty window switches
to, the open files that lie in its repositories stay open (`keepOpen`); the others close, as with any switch.

**Recent workspaces** (`recentws.go`). `RecentWorkspaces` is the one list behind the empty window's page, the menus and Quick
Open. A workspace that isn't on disk stays in it with `Gone` set, since its disk may only be unplugged. Whether they are there
is looked up in the background at most every 2 seconds: a `stat` on a lost network volume can take long.

### Startup

`main` in `cmd/workbench/main.go`, in order (windows are built in `windows.go` next to it, the `WORKBENCH_*` switches for
measuring and debugging are in `debug.go`):

1. Record `app.Launched` (for startup timing). If the first argument is `termd` / `askpass` / `cli`, branch off as the terminal background
   process / credential helper / `grove` command and go no further.
2. Version: the version number compiled in by `mygo build` is written to `version.App`.
3. Single instance: `mygo.App.RequestSingleInstanceLock`. If it can't get the lock, it hands its arguments to the instance already
   running and exits. Instances with `WORKBENCH_STATE` set don't take the lock by default (tests and running several copies); set
   `WORKBENCH_SINGLE=1` to make them take it.
4. Logging (`Setup` in `internal/crash`): the log folder is `WORKBENCH_LOGS`, or mygo's `PathLogs` (`~/Library/Logs/Grove`) if
   unset.
   - The standard library `log` writes to `workbench.log`; at startup, if it's over 1 MB it is renamed to `workbench.old.log` and a
     fresh one is started.
   - `debug.SetCrashOutput` points to `crash-pending.log`; on the next startup, if it isn't empty it is renamed to
     `crash-<date>-<time>.log` and kept (at most 10), and `LastCrash` remembers it so it can be opened from the About window.
   - The terminal background process logs to `termd.log` in the same folder.
5. State folder: `WORKBENCH_STATE`, or mygo's user data folder if unset. `SetWindowStateStore(app.WindowStates(dir))` reads
   `window-state.json`; it must be set before `mygo.App.Run`.
6. `render.Register` registers the protocol for the Mermaid / math rendering page.
7. `OnOpenFiles` / `OnSecondInstance` receive paths handed in from outside: `deliver` deduplicates them (the same paths within 2
   seconds count once), holds them while the window isn't ready yet (or is still being restored), and otherwise hands them to
   `Route`.
8. `setupUpdates` (see [Auto-update](#auto-update)), then `i18n.Default("en")` (an unset language setting means English) and
   `SetLanguages(i18n.Locale())`.
9. `WhenReady`: `NewWindows`, `fonts.Remember` (below), the settings callbacks (theme, material, language, ...), `Windows.Restore` to reopen the
   windows that were open at the last quit (`windows`), then `Greet`. A workspace from the command line that can't be opened never
   ends the launch: the other windows (or, with none, the recent workspace or an empty one) open as usual and the error is shown
   with `Fail` on the front window once they are all open.

`Restore` opens windows one at a time from a queue: each window allocates several window-sized frame buffers when it starts, and
opening them all at once would stack up a memory peak. So the next window opens `Process.RestoreGap` (2.5 seconds, adjustable with
`WORKBENCH_RESTORE_GAP`) after the previous one has drawn its first frame (`OnReadyToShow` → `Ready`). There is no queue when only
one window is opened.

A window whose workspace isn't there any more isn't opened, and the front window says so once all are open (`sayMissed`). When
none of them can be opened, the most recent workspace that can is opened instead, and the message names both (`sayInstead`). What
couldn't be opened stays in, or is added to, the recent workspaces, so it can be opened again once its disk is back.

`Greet` (`app/openarg.go`) shows a one-line toast: if the app crashed last time, where the crash log is; on
first use, "Welcome to Grove …"; if the version changed (the last version is recorded in `appVersion`), "Updated to Grove …".

#### Startup time and memory

Startup time is logged (`app/ready.go`): once all repositories of the first window have been read, there is one `就绪` ("ready")
line per repository (with separate timings for status, tree, empty folders and history), and a final `全部就绪` ("all ready") line
measured from process start (`Launched`).

Until the first window is on screen nearly all of the time is mygo and AppKit: starting the application, creating the window,
ordering it in and drawing the first frame. Grove keeps its own work off that path:

- The monospace font isn't chosen again at every launch. Choosing it (`fonts.Mono`) lists the system's font families, and Core
  Text is asked about each one: 60–70 ms on the main thread with 270 families installed, and three times that on a background
  thread during launch, so starting it early in the background doesn't help. `fonts.Remember` takes the font chosen last time
  from state.json (`monoFont`), which `Mono` then returns without listing anything; one second later it chooses again in the
  background, and only if the answer differs (a font was installed or removed) it stores the new one and every window is
  redrawn with it. A first launch, or a state.json without `monoFont`, chooses on the spot as before. With `WORKBENCH_FONT` set
  nothing is listed or stored.
- A folder handed over at launch (`open -a Grove folder`) is routed without running `git` while no window has a repository
  open (`routeDir`): the repository root it would learn could match none.

`WORKBENCH_ALLOPEN=<search term>` (`app/allopen.go`) is the "all open" mode used for memory measurements: after the repositories
are read it opens two Diffs, runs one search, starts the current repository's terminal, then writes a log line.

Returning memory to the system (`app/memtrim.go`): an idle app allocates nothing, so nothing triggers Go's garbage
collector and the garbage of a search, a Git refresh or a closed tab stays in the footprint for up to two minutes. Every
beat arms one check `MemTrimDelay` (5 s) later. If beats are still coming fast (a drag, typing) it waits, at most 30 s;
then, if at least 12 MiB can be freed, `debug.FreeOSMemory()` runs once in the background. Background jobs don't have to
call it themselves: whatever they finish ends in a beat. `Process.MemTrim` is 0 (off) in tests. `cmd/workbench` also
sets the GC percent to 50 (unless `GOGC` is set), which keeps the heap's peak about 25 MB lower for a little more CPU.

### Closing windows and quitting

#### Closing a window

`OnClose` → `CanClose`: if there are unsaved files that can't be kept until next time
([Unsaved changes](editor.md#unsaved-changes)) or a git write command is running, it asks first (`RequestLeave`). Programs
still running in terminals don't trigger a question when closing a window or quitting; the terminals are simply closed. Only
switching workspaces asks about them (see the workspace section of [state.md](state.md)).

Once that's settled the window closes, and `OnClosed` → `Closed`:

1. `freeze` records the open windows (see [Quitting](#quitting) below).
2. Record terminal scrollback (`SaveTermHist`).
3. Save the session, close the window, and shut down this window's renderer.
4. `debug.FreeOSMemory()`.

#### Quitting

⌘Q, the Dock, shutdown: mygo first sends `OnBeforeQuit`, and if nothing blocks it, closes the windows one by one; if a window
blocks partway through, the windows already closed don't come back. So every quit confirmation is intercepted and handled in
`OnBeforeQuit` (`RequestQuit`): ask window by window, closing each one before asking the next, and quit once more when all are
closed. Canceling partway stops there, and windows already closed are not reopened. Switching the window being asked to
another workspace drops the quit the same way (`leaveDropped`).

- `freeze` records the open windows when quitting or closing the last window (including, during a restore, those not opened
  yet); as they are then closed one by one, `windows` is saved according to that record.
- `quitting` is the window currently being asked; `ending` means asking is done and the app is quitting, so nothing is
  intercepted any more, and closing the last window doesn't trigger another quit.

### Settings and About windows

Both are opened in `cmd/workbench/windows.go` (`auxWindows`):

- The settings window is 860×640 (at least 640×400), with `StateKey` `settings-sidebar`. The key changed with the sidebar
  layout so the size remembered under the old `settings` key (sized for the row of tabs, usually 640×480) isn't reused.
- The About window is 460×680, with `StateKey` `about`.
- Both are created `Hidden` and shown by `showOver`, which first moves them to the center of the workbench window that
  opened them (pushed back inside that display's work area, see `centerIn`). So `StateKey` only brings back the last size:
  the position is worked out again every time they open.

There is only one of each, belonging to the workbench window that opened it; when that workbench window closes, it
closes too (`closeOf`). The settings window shares the `App` of its workbench window (`Main.SettingsWin` lives
on the `Window`, so it is kept across workspace switches), so changes in the settings window also go through that
`App`'s methods. UI zoom, accent color and style apply to both windows as well (`setupWindow`, `ui/view.go`).

### Versions

`internal/version`:

- `App` is the version from `mygo.json`, compiled in via ldflags by `mygo build`; it is `dev` under `go run` and in tests.
- The first log line is `version.String()` (app version, mygo version, Go version, OS).
- `TestVersions` checks that the version in `mygo.json` has a `## v<version> ` section in the CHANGELOG, and that the mygo version
  in go.mod matches `MygoPinned`. `TestAppName` checks the name and bundle id in `mygo.json`.

### Auto-update

mygo's updater plugin (`plugins/updater/native`, with a native update window) is installed by `setupUpdates` in
`cmd/workbench/main.go` (before `SetLanguages`). The update feed and public key are under
`updates` in `mygo.json` (GitHub Releases of `lemoeade/grove`, Ed25519).

The UI doesn't reference the plugin directly: `Process.Updates` in `internal/app/updates.go` (`UpdateHooks`: whether updating is
possible, check, the two switches, last check, the version found) is filled in by main, and is nil in tests and under `go run`.

- "Check for Updates…" in the menu / command palette is the command `app.checkUpdates` (gray in both when `Updates` is nil),
  which opens the plugin's update window.
- The "Update" page of the settings window has two switches and a "Version" row; when the plugin's state changes
  (`updater.OnChange`), the settings window gets a beat (`ui.ChangedAll`).
- The switches are stored in the plugin's own `updater.json` (in the user data folder), not in state.json.
- Instances with `WORKBENCH_STATE` set turn off background checks (`DisableAutomaticChecks`), so no update window pops up and grabs
  the foreground during memory measurements and smoke tests.

For releasing, signing and keys, see [release.md](../release.md).
