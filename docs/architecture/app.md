# App, commands and windows

[← Architecture overview](../architecture.md)

The per-window `App` state machine, the command registry and shortcuts, multiple windows, startup and quitting, the settings and
About windows, versions and auto-update.

## App and the command registry

### App

`app.App` holds all the state of one window. The UI reads that state every frame and changes it only through commands
(`a.Exec(id)`) or `App` methods. Background goroutines never access `App` directly; they hand their results to
`a.W.Update(func())` and the main thread applies them.

#### Focus requests

To give the keyboard to a particular widget, `app` doesn't touch the widget (it has no access to `Focus(c)`). Instead it
files a request on the window (`focus.go`): `a.RequestFocus(app.FocusEditor)` (also `FocusFiles`, `FocusHistory`,
`FocusSearch`, `FocusReplace`), `a.RequestTermFocus(tab)` (nil: the bottom panel's current terminal tab), or
`a.RequestFocusOn(app.FocusReq{To: app.FocusCommit, Repo: r})` / `{To: app.FocusTermFind, Pane: p}` for one repository's
commit box or one pane's find bar. The UI function that draws the target calls `a.TakeFocus(...)` (`TakeTermFocus`,
`TakeFocusOn`), which clears the request and returns true, then calls `Focus(c)`. `WantsFocus` peeks, `DropFocus` withdraws
a request whose target went away.

There is one request at a time: the keyboard can only be in one place, so a later request replaces an earlier one. (With
the old one-flag-per-target design, a request for something not drawn this frame, say the file tree while the sidebar showed
the Git panel, kept waiting and grabbed the keyboard whenever that thing showed up again.) A request for the editor waits
while the tab is still loading, and is dropped if the tab can't be opened. `switchTo` clears the request.

#### Frame phases

A frame runs in fixed phases, called by the composition root `ui.root` (`app/frame.go`):

1. `a.BeginFrame()`: the menu bar (`SyncMenu`), auto-save, then the per-frame sync of every editor tab about to be drawn
   (the current tab of each editor group, none while the bottom panel is maximized): inline blame, problems, the language
   server (`SyncLSP`, `LSPTick`), snippets, word completion, the inline change card (`SyncPeek`), and the Diff's edit-in-place
   binding (`BindDiffEdit`). The UI never calls these mid-tree.
2. Build the tree: the UI reads state and calls methods.
3. `a.EndFrame()`: runs what was queued with `a.AfterFrame(func())` during the frame (changes that would rebuild a list while
   it is being drawn: removing or moving a repository, "Reveal in File Tree" from a tab menu), follows the current file, and
   reports whether another frame is needed, including when the tabs drawn differ from the ones `BeginFrame` synced (a tab
   switched mid-frame gets its sync on the next frame).

While building the tree the UI reports what `app` needs to know about this frame through methods, never by writing fields:
`HoverGitRow` / `HoverFileRow` (the row under the pointer, to tell a click from keyboard movement), `NoteTreeFocus` (the file
tree has the keyboard: ⌘N creates there, `FileTree` commands dispatch), `NoteTreeDrag` (a row is being dragged: the tree
doesn't follow the current file). `app` reads them back with `FileHovered`, `TreeHasFocus`, `TreeDragged`, and `TermHasFocus`
(set when a terminal pane draws with the keyboard, through `FocusPane`). What only the UI reads about the previous frame (row
positions `treeSpans`, row heights, the sticky stack's yield state, drag cursor flags, the title bar) stays in `ui`'s own view
state (`ui/winstate.go`).

List and input-field widget state (`ListState`, `Handle`, `ScrollState` for the file tree, Git panel, history, search
results, Command Palette, tab strips, ...) belongs to `ui` as well (`wsOf(a).fileList`, `winOf(a).outList`, ...). When an
action needs a list scrolled (reveal a file, select a commit, open the palette) or a ⇧-range extended, it files a list
request (`lists.go`): `a.ListDo(app.ListFiles, app.ScrollIntoView, row)`. One slot per list, the later request wins; the UI
takes it with `TakeListReq` when it builds that list (scrolls before building, `ExtendTo` after), so a request for a list
not drawn waits until it is.

#### Bindings: the UI never assigns to `app` fields

Immediate-mode widgets need a stable address to edit every frame: a text input's string, a checkbox's bool, a list's
selected row. Those values are application state, so the UI gets their pointers from binding accessors (`app/bind.go`):
`ListSel(app.ListFiles, nil)`, `TreeSelection`, `ChangeSelection`, `SearchInputs`, `HistQueryInput`, `FilterInput`,
`CommitMsgInput(r)`, `PaletteInputs`, `PanelSize(app.PanelSidebar, def)`, `SettingsInput`, and per-dialog `Inputs()` /
`NameInput()` (`CredReq`, `CloneDialog`, `RefDialog`, `WorktreeDialog`, `BranchDialog`), plus `Input()` on an inline edit
(`TreeEdit`, `TermRename`, a terminal pane's find bar). After the widget changes the value the UI calls the matching
"changed" method (`SearchEdited`, `HistQueryChanged`, `EditChanged`, `SettingsChanged`, `WtDirFollow`...). Every other change
is a named method (`ShowToast`, `SetBottomTab`, `SetCommitMsg`, `CloseCommitBox`, `SelectSearchRow`, `SelectPaletteRow`,
`PinTreeSel`, `WtSetNewBranch`, `WtSetBase`, `NoteGroupSize`, ...). `internal/arch` counts direct assignments from `ui` to
fields of `app` types (`ui/state-writes`, any receiver, including `&x.F`); it is 0 and ratcheted. View-only state (multi-line
search editors, the palette's pointer tracking, which tab / terminal a group last showed, the started/focused lifecycle of an
inline input, the start page's focus row) lives in `ui`'s `wsView` (`repoView` / `groupView` per repo and editor group,
pruned each frame when the repo or group goes away). `BeginFrame` resets the bottom panel's maximized flag when the bottom
panel is hidden.

#### Dialogs

Every modal dialog is a value on one stack (`app/dialogs.go`): confirmations (`Ask` / `AskDanger` push a `*ConfirmReq`),
error alerts (`Fail` pushes an `*Alert`, replacing any open one), "save before closing?" (`*CloseAsk`), the quit / switch
questions (`*Leave`), New Branch, worktree, branch / tag / remote and clone dialogs, and credential prompts (`*CredReq`,
queued: only the oldest is shown). `ShowDialog` pushes, `Dismiss` removes, `Top[T]` / `All[T]` find them, and accessors such
as `Confirming`, `Alerting`, `BranchDlg`, `WtDlg`, `RefDlg`, `CloneDlg`, `Cred` return the open one or nil. The UI draws
`a.Dialogs()` bottom to top; Esc, clicking the mask, Cancel or answering dismisses the value, so there are no separate "open"
flags. Answers that change state are `App` methods (`AnswerConfirm`, `AnswerClose`, `LeaveAnswer`, `AnswerCred`). The stack
belongs to the window; switching workspaces keeps only alerts.

#### Switching workspaces

`App` is two parts, `type App struct{ W *Window; Ws *Workspace }`, and every use names the part it reads (`a.Ws.Repos`,
`a.W.Update`), so a field's lifetime shows at the call site (nothing is promoted; the arch metric `app/embeds` is 0). Switching workspaces (`switchTo`, `app/workspaces.go`) closes the old workspace (terminals, watchers,
running git commands, debounce timers), builds a new `Workspace` with `newApp` in the same `Window` and swaps the pointer.

- `Window` holds what belongs to the window and survives the switch: the window itself (`Win`, `Update`, `HasMenu`,
  `StateDir`, `Windows`, `Slot`, `ownStore`), the renderer (`Rend`, `RenderOpen`), what main hands the window
  (`Main MainHooks`: the settings / About windows and their callbacks, `LogDir`, `LastCrash`), the system hooks tests
  replace (`Host Host`: `Trash`, `OpenURL`, `ShowPath`, `InFinder`, `OpenDialog`, `SaveDialog`, `Preview`, `clock`,
  `fgJobs`), the output panel (`Output`, `BottomTab`) the dialog stack
  (`dialogs`; only alerts survive a switch), the frame-phase queues (`after`, `ticked`), and `Proc`. A new per-window field goes here.
- `Proc` (`*Process`, `app/process.go`) is the seam to the world outside the process: clipboard (`CopyText`,
  `ReadClipboard`, `CopyFiles`), `FetchImage`, `TermdStart` / `TermdLog`, `LSPOptions`, `LSPSampleMem`,
  `CleanOrphans` / `OrphanLogf` and `Updates`, plus the tunables: timeouts (`LSPTimeout`, `LSPEditTimeout`,
  `LSPSignatureTimeout`, `LSPActionGrace`, `FormatTimeout`, `LintTimeout`), delays (`LoadingDelay`, `QuickLoad`,
  `BigReloadGap`, `ExcludeDelay`, `AllOpenWait`, `RestoreGap`), caps (`TermHistCap`, `TermHistMax`, `MaxIndexSymbols`)
  and the replaceable lookups `LSPSpecs` / `LsFiles`. `app.System` is the real one (main fills `TermdLog` and `Updates` before
  the first window); each window gets a copy when it is created. A test changes its own `a.W.Proc`, or `app.System` before
  it creates the App (the LSP hub and termd are built from the first window's copy). Both test packages' `TestMain`
  start from `app.System.Offline()`: an in-process clipboard, no-op file copy, no network.
- Everything else is in `Workspace` and starts fresh. Its fields are grouped by owner: one state struct per module
  (`Editor`, `Tree`, `Git`, `Search`, `Palette`, `Hist`, `Term`, `Probs`, `lsps`), plus `Zen ZenMode`, `Quit QuitState`
  (the leave questions), `Net NetJobs` (Fetch / Pull all, remembered credentials, clones) and `life` (ctx, watching,
  startup timing). `Repo` is grouped the same way: `Panel` (its Git panel section), `Hist`, `Term`, `Wt` (worktrees), `Tree`
  (excluded files, empty-directory scan), `Ops` (the write-command queue) and `bg` (ctx, watcher, refresh bookkeeping).
  The arch metric `app/big-structs` keeps `App`, `Window`, `Workspace`, `Repo` and every struct hanging directly off them
  at ≤ 25 fields; when one fills up, split it by owner rather than raising the limit. `switchTo` still carries the command palette history
  (`Palette.History`) and the process-wide language server hub (`lsps.own`). `Close` cancels the old `Workspace`'s ctx.
- A background task saves `up := a.Update` before it starts, applies its result through `up`, and checks that what it
  belongs to is still alive: `wsScope(a)` / `repoScope(a, r)` (a `core.Scope`: workspace or repository ctx plus `a.W.Update`; `keepScope(a)` has no ctx)
  and `Alive()`, or `core.Go` / `core.GoLatest`, which drop the result themselves. For documents check `d.Gen.Is(gen)`
  (`docs.Doc.Gen` is a `core.Latest`; `switchTo` cancels it on every open document). Pane IDs (`lastPane`) live in `Window`
  so they stay unique across switches.
- `app.Blank()` is an `App` with an empty `Window` and `Workspace`, for tests that only need settings or the command table
  (a bare `&app.App{}` has nil parts).

### Command registry

Every action is defined exactly once in `app/commands.go` (`Command`):

- The id (e.g. `view.sidebar`), the name `Title`, the menu `Group`, and `Sep` for a separator above it
- The shortcut `Mods` / `Key` and the focus context it applies in, `Context`: global / editor / Diff / file tree / terminal /
  commit box / search results / Git sidebar
- `Enabled` (preconditions, such as whether there is a current repository), `Why` (the reason a Git operation can't run right now,
  `app/gitwhy.go`; a non-empty value also counts as disabled, the command palette shows it after the grayed-out command, and
  clicking it from the menu bar shows it as a message), `Run`, `Checked`
- `Section`: the second half of the command palette grouping (the "Fold" in "Editor · Fold"); `Hint`: the key shown in the command
  palette when `Key` is 0 (a default key the editor handles itself; displayed only, not registered)
- `Local`: has a `Run`, but the key isn't registered on the window; a UI element handles it itself (the editor's ⇧⌥F, the editor's
  built-in commands), and `Run` is there for the command palette
- `Custom` / `Shadowed`: used by custom shortcuts, see below

Generated from the registry:

- **The menu bar** (`BuildMenu` in `app/menu.go`). `SyncMenu` compares `menuSignature` every frame and rebuilds only when it
  changes; the signature covers checked states, the repository list, recent workspaces, terminal profiles, the UI language,
  `keyRev` and `KeyRecording`, plus the workspaces open in windows (for the Dock menu). The menu bar belongs to the whole app
  (`mygo.App.SetMenu`), and only the frontmost window's `App` syncs it, together with the Dock icon's menu (`DockMenu`:
  recent workspaces not already open, then New Window); a menu item's Click finds the `App` from the window passed in (`target(win)`). Menu items are never grayed out;
  clicking a command that can't run does nothing.
- **Window shortcuts**. With a menu bar, the menu receives key presses first, so menu shortcuts take precedence over the editor's
  shortcuts for the same key; without a menu bar (tests, `WORKBENCH_PLAIN`), the UI registers the same set (`WindowKeys`) on the window
  root. The same key can mean different commands in different contexts (⌥⌘F is Full-File Diff in a Diff and Replace in a file
  tab; ⌘D splits in the terminal and duplicates in the file tree). Both key presses and menu items go through `RunKey(mods, key)`,
  which picks the first command, in registration order, that can currently run. `RunKey` only dispatches commands that have a
  `Run`: the global / Diff / editor ones without `Local` (`windowKey`), plus those for the terminal and file tree.
- **Tooltips**: `Tip(text, id)` appends the key in parentheses at the end of a sentence; `KeyText` / `KeyHint` / `KeyList` give
  keys for use mid-sentence. They're computed every frame, so they follow shortcut changes immediately.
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

Commands without a `Run` only register a key; they go into neither the menu bar nor the command palette (empty `Group`). The UI
element in question handles the key by id itself, because the state it needs exists only in that frame's UI (the conflict block
under the cursor, the text in the commit box, the selected row of a list). Currently these are:

- `merge.*` for merge conflicts
- `commit` for the commit box
- `search.replaceOne` / `search.dismiss` for search results
- `tree.*` for the file tree list (except `tree.duplicate`, see below)

These file tree keys must not get a `Run`: `RunKey` dispatches file tree commands that have a `Run` on the window, and the key
would no longer reach the list. `tree.duplicate` (⌘D) has a `Run` on purpose: in the menu bar ⌘D is the terminal's split, so once
the menu receives the key press `RunKey` dispatches it, and when the keyboard is in the file tree it lands on `tree.duplicate`.
`tree.undoKey` (⌘Z) only goes into the docs; the key is handled by `treeCommands`.

The Git sidebar's `changes.toggleStage` / `changes.discard` have a `Run` (for the command palette), but when the list has focus
the list handles the keys itself (`ui/gitbar.go`).

`TestShortcutConflicts` checks that everything with a `Group` has a `Run`; `TestRunlessCommandsHandled` checks that everything
without a `Run` has a key, isn't global, and has its id handled somewhere in `internal/ui`.

#### Plain folders

When the current repository is a plain folder (not a Git repository), all `git.*` commands are disabled, except those that don't
look at the current repository (refresh, cancel, Fetch All / Pull All / stop) and "Run Git Command…" (which can `git init`).

### Custom shortcuts

`app/keybind.go`. Keys the user has changed are stored in `keybindings.json` in the state folder:

- Only keys that differ from the defaults are recorded; an empty `key` removes the default key.
- Key notation is read by `ParseKeys` (both `cmd+shift+p` and `⌘⇧P` work). The file is parsed as JSON first, and if that fails,
  as JSONC with comments and trailing commas stripped (`workspace.StripJSONC`).
- Every `applyKeybindings` recomputes from the default keys (`keyDefaults`), so "reset" just means deleting that entry from the
  file. A command's `Mods` / `Key` are its effective keys, and menus, shortcuts and tooltips keep reading them from the registry.
  The command table is shared by the whole process.

**Conflicts** are computed per dispatch domain (`keyDomain` / `clash`): keys of the editor and the Diff tab both belong to the
global domain, and two commands conflict only if they are in the same domain, in the same context (or one of them is global), and
on the same key. On a conflict the user's configuration wins: the original command loses its key and `Shadowed` records what
displaced it. When the key of an editor built-in command (`editor.*`) is changed, `editorKeys` generates an `editor.Binding` for
the editor (`EditorBindings` / `DiffBindings` / `DiffEditBindings`) and removes mygo's original default key. Chords and `when`
conditions are not supported.

**Where keys are changed**:

- The "Shortcuts" page of the settings window. While recording a key, `SetKeyRecording` keeps the menu from taking keys.
- Editing `keybindings.json` directly in the editor: it is reread on save (`keybindingsSaved`). Entries that can't be parsed are
  reported once (`keyToasted`) and listed on the settings page (`KeyErrors`); when the whole file can't be read (`keyBroken`), the
  settings page stops writing to it so as not to overwrite the original.
- The file is written atomically (`writeFileAtomic`).

## Multiple windows and lifecycle

### Multiple windows

`app/windows.go`. Each window has one workspace and one `App`; a workspace is open in at most one window, and opening it again
brings that window to the front.

- `Windows` is the registry of open workbench windows (the settings and About windows don't count).
- New windows are 1440×880, at least 960×600, offset 24 pt from the previous one.
- Each window has a slot, `Slot`, which determines its `StateKey` (1 is `main`, 2 is `main-2`, ...; new windows reuse closed
  slots first). mygo remembers window positions by `StateKey`.
- All windows share one `workspace.Store`. What is tied to the process (settings, recent workspaces and files, commit
  messages, search and task history, app version, last clone directory) is `workspace.Shared`: every window's `Shared`
  points at the registry's one copy (`Windows.shared`), so a change in one window is seen by the others at once.
- In memory, state.json is split by lifetime: `Window.Shared` (process-wide, above), `Window.Lay` (`workspace.Panels`: the
  window's layout, replaced by the next workspace's own layout on a switch) and `Workspace.Added` / `Hidden` (the repos
  added to / removed from this workspace) plus `Workspace.saved` (the session it was opened with, which `restoreTabs`
  reopens). There is no in-memory `workspace.State` on `App`: `App.state()` assembles one for `Flush` and the test store.
- When the same repository is open in two windows, each has its own watcher and terminals.

#### Paths handed in from outside

Command-line arguments, paths forwarded by a second instance, `open -a Grove`, and items dropped on the Dock icon (`OnOpenFile`
can't tell these apart; those collected during a cold start are dispatched together in `Restored`) all go to `Route`:

- Workspace files: open a new window (or bring it to the front if already open).
- Folders go to `routeDir`: if it's already some window's workspace, bring that window forward; if it is (or its git root is) a
  repository in some open window, bring that window forward and jump to that repository; if the frontmost window has an empty
  workspace, open it there; otherwise open one new window per folder.
- Files: handed to the frontmost window's `OpenArgs`.

Items dropped into a window (`OnFileDrop`) skip `Route` and go straight to that window's `OpenArgs`. How `OpenArg` treats folders:
a repository already in the workspace jumps to its section; one that isn't asks whether to add it (recorded only in the session,
the `.code-workspace` is not changed); in a window with an empty workspace, the folder is opened as the workspace.

### Startup

`main` in `cmd/workbench/main.go`, in order:

1. Record `app.Launched` (for startup timing). If the first argument is `termd` / `askpass`, branch off as the terminal background
   process / credential helper and go no further.
2. Version: the version number compiled in by `mygo build` is written to `version.App`.
3. Single instance: `mygo.App.RequestSingleInstanceLock`. If it can't get the lock, it hands its arguments to the instance already
   running and exits. Instances with `WORKBENCH_STATE` set don't take the lock by default (tests and running several copies); set
   `WORKBENCH_SINGLE=1` to make them take it.
4. `migrateDirs` in `cmd/workbench/migrate.go`: moves the state and log folders from the old name (Workbench) before the first call
   to `mygo.App.Path`.
5. Logging (`Setup` in `internal/crash`): the log folder is `WORKBENCH_LOGS`, or mygo's `PathLogs` (`~/Library/Logs/Grove`) if
   unset.
   - The standard library `log` writes to `workbench.log`; at startup, if it's over 1 MB it is renamed to `workbench.old.log` and a
     fresh one is started.
   - `debug.SetCrashOutput` points to `crash-pending.log`; on the next startup, if it isn't empty it is renamed to
     `crash-<date>-<time>.log` and kept (at most 10), and `LastCrash` remembers it so it can be opened from the About window.
   - The terminal background process logs to `termd.log` in the same folder.
6. State folder: `WORKBENCH_STATE`, or mygo's user data folder if unset. `SetWindowStateStore(app.WindowStates(dir))` reads
   `window-state.json`; it must be set before `mygo.App.Run`.
7. `render.Register` registers the protocol for the Mermaid / math rendering page.
8. `OnOpenFile` / `OnSecondInstance` receive paths handed in from outside: `deliver` deduplicates them (the same paths within 2
   seconds count once), holds them while the window isn't ready yet (or is still being restored), and otherwise hands them to
   `Route`.
9. `setupUpdates` (see [Auto-update](#auto-update)), then `SetLanguages(i18n.Locale())`.
10. `WhenReady`: load fonts, `NewWindows`, the settings callbacks (theme, material, language, ...), `Windows.Restore` to reopen the
    windows that were open at the last quit (`windows`), then `Greet`.

`Restore` opens windows one at a time from a queue: each window allocates several window-sized frame buffers when it starts, and
opening them all at once would stack up a memory peak. So the next window opens `Process.RestoreGap` (2.5 seconds, adjustable with
`WORKBENCH_RESTORE_GAP`) after the previous one has drawn its first frame (`OnReadyToShow` → `Ready`). There is no queue when only
one window is opened.

`Greet` (`app/openarg.go`) shows a one-line message in the status bar: if the app crashed last time, where the crash log is; on
first use, "Welcome to Grove …"; if the version changed (the last version is recorded in `appVersion`), "Updated to Grove …".

#### Startup time and memory

Startup time is logged (`app/ready.go`): once all repositories of the first window have been read, there is one `就绪` ("ready")
line per repository (with separate timings for status, tree, empty folders and history), and a final `全部就绪` ("all ready") line
measured from process start (`Launched`).

`WORKBENCH_ALLOPEN=<search term>` (`app/allopen.go`) is the "all open" mode used for memory measurements: after the repositories
are read it opens two Diffs, runs one search, starts the current repository's terminal, then writes a log line.

After large releases of memory, such as a search or closing a window, `debug.FreeOSMemory()` is called once to return memory to
the system.

### Closing windows and quitting

#### Closing a window

`OnClose` → `CanClose`: if there are unsaved files or a git write command is running, it asks first (`RequestLeave`). Programs
still running in terminals don't trigger a question when closing a window or quitting; the terminals are simply closed. Only
switching workspaces asks about them (see the workspace section of [state.md](state.md)).

Once that's settled the window closes, and `OnClosed` → `Closed`:

1. `freeze` records the open windows (see [Quitting](#quitting) below).
2. Record terminal folders (`NoteTermDirs`: read with `lsof` for shells that didn't report OSC 7) and terminal scrollback.
3. Save the session, close the window, and shut down this window's renderer.
4. `debug.FreeOSMemory()`.

#### Quitting

⌘Q, the Dock, shutdown: mygo first sends `OnBeforeQuit`, and if nothing blocks it, closes the windows one by one; if a window
blocks partway through, the windows already closed don't come back. So every quit confirmation is intercepted and handled in
`OnBeforeQuit` (`RequestQuit`): ask window by window, closing each one before asking the next, and quit once more when all are
closed. Canceling partway stops there, and windows already closed are not reopened.

- `freeze` records the open windows when quitting or closing the last window (including, during a restore, those not opened
  yet); as they are then closed one by one, `windows` is saved according to that record.
- `quitting` is the window currently being asked; `ending` means asking is done and the app is quitting, so nothing is
  intercepted any more, and closing the last window doesn't trigger another quit.

### Settings and About windows

Both are opened in `cmd/workbench/main.go`:

- The settings window is 860×640 (at least 640×400), with `StateKey` `settings-sidebar`. The key changed with the sidebar
  layout so the size remembered under the old `settings` key (sized for the row of tabs, usually 640×480) isn't reused.
- The About window is 460×640, with `StateKey` `about`.
- Both are created `Hidden` and shown by `showOver`, which first moves them to the center of the workbench window that
  opened them (pushed back inside that display's work area, see `centerIn`). So `StateKey` only brings back the last size:
  the position is worked out again every time they open.

There is only one of each, belonging to the workbench window that opened it; when that workbench window closes, it closes too
(`closeAux`). The settings window shares the `App` of its workbench window (`SettingsWin` is kept across workspace switches), so
changes in the settings window also go through that `App`'s methods. UI zoom, accent color and style are applied to both windows
every frame as well.

### Versions

`internal/version`:

- `App` is the version from `mygo.json`, compiled in via ldflags by `mygo build`; it is `dev` under `go run` and in tests.
- The first log line is `version.String()` (app version, mygo version, Go version, OS).
- `TestVersions` checks that the version in `mygo.json` has a `## v<version> ` section in the CHANGELOG, and that the mygo version
  in go.mod matches `MygoPinned`. `TestAppName` checks the name and bundle id in `mygo.json`.

### Auto-update

mygo's updater plugin (`plugins/updater/native`, with a native update window) is installed by `setupUpdates` in
`cmd/workbench/main.go` (before `SetLanguages`, with the icon from `appicon.Draw(256)`). The update feed and public key are under
`updates` in `mygo.json` (GitHub Releases of `lemoeade/grove`, Ed25519).

The UI doesn't reference the plugin directly: `Process.Updates` in `internal/app/updates.go` (`UpdateHooks`: whether updating is
possible, check, the two switches, last check, the version found) is filled in by main, and is nil in tests and under `go run`.

- "Check for Updates…" in the menu / command palette is the command `app.checkUpdates` (grayed out in the command palette when
  `Updates` is nil; the menu bar item is never grayed out but does nothing when clicked), which opens the plugin's update window.
- The "Update" page of the settings window has two switches and a "Version" row; when the plugin's state changes
  (`updater.OnChange`), the settings window is redrawn.
- The switches are stored in the plugin's own `updater.json` (in the user data folder), not in state.json.
- Instances with `WORKBENCH_STATE` set turn off background checks (`DisableAutomaticChecks`), so no update window pops up and grabs
  the foreground during memory measurements and smoke tests.

For releasing, signing and keys, see [release.md](../release.md).
