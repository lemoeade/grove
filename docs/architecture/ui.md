# The UI layer

`internal/ui` draws every window from `app`'s state, once per frame. This page covers what a drawing function may read and
change, where view-only state lives, how ui reports facts back to `app`, the shared widget package `internal/uikit`, and the
checks that keep all of this in place. For `app`'s side of the protocol (frame phases, the dialog stack, focus requests,
modules) see [app.md](app.md).

## Reading and changing state

- ui reads state and changes it only through commands (`a.Exec(id)`) or named `App` methods. It never assigns to fields of
  `app` types: `internal/arch` counts every such write, including taking a field's address, through any pointer
  (`ui/state-writes`, gated at 0; `ARCH_DEBUG=1` lists them).
- Widgets that need a pointer to bind to (a text field, a list selection, a splitter) get it from the binding accessors in
  `app/bind.go`: `ListSel`, `PanelSize`, `SettingsInput`, `HistQueryInput`, each dialog's `Inputs()`, `EdNode.Share`,
  `ViewSlot`… Nothing else hands ui a pointer into `app` state for writing.
- Writes to `workspace` types (settings and layout) are counted separately (`ui/settings-writes`, gated at 0): ui never
  assigns to or takes the address of a field of `workspace.Settings`. Every single-value setting has a descriptor in the
  settings schema (`workspace/settings_schema.go`), looked up by its JSON key: `workspace.Choice(key)` (a closed list of
  values, or an open one such as font names), `Toggle` (switches stored inverted, `noXxx`, are flipped there, so `Get`
  is always "the switch is on"), `Number` (default, range and step; `Set` clamps and stores the default as zero) and `Text`.
  Each has `Get(s)` / `Set(s, v)`, and the setters tidy values the same way `Clamp` and the named methods do. The
  Settings window keeps only labels, descriptions, grouping and drawing: a row names its key
  (`sf.toggle(c, l, d, s, "noDiagrams", done)`), reads with the getter, writes with the setter, then calls `done`
  (`SettingsChanged`). The tables (web hosts, terminal profiles, formatters, linters, language servers) are edited
  through named indexed methods on `workspace.Settings` (`settings_edit.go`: `SetWebHost(i, …)`, `SetProfileName`,
  `SetFormatter(lang, cmd, hasDefault)`, `RemoveLinter`, `AddTermProfile`, `SetProfileEnv`, …). Text fields, which need a
  `*string` to bind to, bind to per-form drafts (`settingsForm.draft(key, v)`), reloaded from the getter each frame and
  saved through the setter on change. The terminal profiles' args and environment boxes keep their own text (splitting and
  re-joining while typing would eat spaces and quotes) together with the stored value it stands for (`profileEdit`), and
  re-read the stored value only when it no longer matches, as after Edit JSON… or Import Settings. The Settings window's own drawing state (search-hit flag, row padding, the control
  a row labels, drafts, the language server page's expanded rows and half-filled forms) is a `settingsForm` that
  `SettingsView` creates each time the window opens and hangs on `Process.SettingsViewSlot()`; its helpers (`field`,
  `toggle`, `choice`, `number`, `textSetting`, …) are methods on it.
  ui never assigns to
  fields of `docs` types (`ui/docs-writes`, gated at 0): it consumes one-shot requests and moves selections through named
  methods (`d.RestoreTop()`, `d.LineFound()`, `d.TakeHunkFocus()`, `Completions.Step`, the rebase plan's `Step` / `SelRef`).
  Its own per-tab view state is the `tabView` attachment, a ui type.

## What a drawing function takes

A drawing function takes the state it reads, not the whole `*app.App`:

- **State** comes as pointers or values: `set *workspace.Settings` (`a.W.Settings()`), `lay *workspace.Panels`
  (`a.W.Layout()`), `repos []*app.Repo`, and the module states through read accessors on `Window` / `Workspace`
  (`TreeState()`, `HistState()`, `PaletteView()`, `SearchView()`, `NetView()`, `GitView()`, `ProbView()`, `Hooks()`,
  `FromMain()`). The accessors return pointers so a view sees the current value every frame; writing through them is still
  counted by `ui/state-writes`. ui's own view state comes as `win *winState` / `ws *wsView` (below).
- **Actions** come as callbacks when there are one or two (`closeDoc func(d *docs.Doc)`, passed as the method value
  `a.Ed().CloseDoc`). With more, the function declares consumer interfaces right above itself, one per module it calls
  (`app` methods live on module facades, see [app.md](app.md#modules)), named after the function and the module, each at most
  eight methods:

  ```go
  // histSearchHistActs 是 histSearch 要历史模块做的事（app.HistMod 满足它）。
  type histSearchHistActs interface {
  	ClearHistQuery()
  	HistQueryChanged()
  	HistQueryErr() string
  	ReloadHistories()
  }

  // histSearchAppActs 是 histSearch 要应用做的事（*app.App 满足它）。
  type histSearchAppActs interface {
  	HistQueryInput() *string
  }

  // histSearchWinActs 是 histSearch 要窗口模块做的事（app.WinMod 满足它）。
  type histSearchWinActs interface {
  	TakeFocus(to app.FocusTarget) bool
  }

  func histSearch(hist *app.HistPanel, ws *wsView, actHist histSearchHistActs, actApp histSearchAppActs, actWin histSearchWinActs, c *wui.Context) { … }
  ```

  Callers pass the facades (`histSearch(a.Ws.HistState(), wsOf(a.W, a.Ws), a.Hist(), a, a.Win(), c)`); a caller that only has its
  own interfaces hands down the matching one. A facade's field is unexported, so a view handed `a.Hist()` can call history
  methods and nothing else.
- **Wider views** (rows, menus, panels whose call tree uses more than eight methods of one module) take that module's
  facade value instead of an interface: `actTree app.TreeMod`, `actOps app.OpsMod`. Window- and workspace-level state comes
  as `win *app.Window` and `wsp *app.Workspace` (read-only: `ui/state-writes` still counts writes through them), and the
  few `App` methods left (`Exec`, `Fail`, `ShowToast`, `AfterFrame`, `OpenNewBranch`, …) as one `<func>AppActs` interface of
  at most eight methods:

  ```go
  func treeRow(win *app.Window, wsp *app.Workspace, actApp treeRowAppActs, actEd app.EdMod, actGit app.GitMod,
  	actHist app.HistMod, actOps app.OpsMod, actRepos app.ReposMod, actSearch app.SearchMod, actTerm app.TermMod,
  	actTree app.TreeMod, actWin app.WinMod, actWt app.WtMod, row wui.ListRow, tr app.TreeRow, …) { … }
  ```

  The signature is the dependency list: a facade can't reach `App` or another module, so `treeRow` can't touch the
  terminal's or LSP's state unless its parameters say so. Parameters are ordered `win`, `wsp`, `actApp`, then facades by
  module name. A long list is the honest size of that view's coupling; don't fold it into an aggregate "environment" struct,
  which would only rename the dependency on everything.
- **Composition** functions keep `*app.App`, and there are at most ten (`ui/app-param-funcs`): `View`, `root`, `center`,
  `sidebar`, `rightBar`, `bottomBar`, `titleBar`, `statusBar`, `dialogs` and `SettingsView`. They pick the facades and state
  out of `a` for the views below them (`gitView(a.W, a.Ws, a, a.Ed(), a.Git(), …)`). `winOf(w *app.Window)` and
  `wsOf(w, wsp)` find ui's own view state from the window and workspace.

The rule is checked, not just written down. `ui/narrowable-app-funcs` counts ui functions that take `*app.App` although
everything they and the functions they hand `a` to use fits in eight methods and four pieces of state (`a.W.X` /
`a.Ws.X`, or a `winOf` / `wsOf` result). Facade methods count by name (`a.Ed().Save` is `Ed.Save`; the accessor itself is
free). A function that passes `a` or a facade into an interface parameter is charged with that interface's methods; one
that stores either or passes it outside ui counts as needing all of it. The metric is gated at 0. The
total number of ui functions that still take `*app.App` (`ui/app-param-funcs`) is a ratchet; it is 10, the composition
functions above, and a new view below them takes facades and state instead.

`winOf(a)` and `wsOf(a)` are the exceptions: they are how ui keys its own state to the window and to the workspace (next
section), so they take the `App`.

## View state

State that only ui reads (scroll positions, hover, list and input widget state, menus, tooltip timers, drag feedback,
measured heights) lives in ui, not in `app`:

- `winState` (`ui/winstate.go`) is per window, hung on the window as `a.W.View` (an `any` that `app` never looks into);
  `winOf(a)` returns it. Theme-keyed caches that must hand out stable pointers (Markdown preview themes) live here too, not in
  package variables (`pkg-vars-written/ui` = 0).
- `wsView` is per workspace and lives inside `winState`; `wsOf(a)` returns it and starts a fresh one when `a.Ws` changes,
  so switching workspaces drops the old view state with the old workspace. `prune` drops entries for repositories and
  editor groups that have gone away.
- Per-tab view state is a `tabView` attachment on the tab (`docs.Ext`), holding the ged views and their sync bookkeeping
  (see [editor.md](editor.md)).
- List widget state (`ListState`, `Handle`, `ScrollState`) is ui's. When `app` wants a list scrolled or a ⇧-range
  extended it files a list request (`ListDo`), which ui applies when it builds that list (`listReq` / `TakeListReq`).

## Reporting back to `app`

What ui learns while drawing (which Git row is hovered, whether the file tree has focus, where a drag is) goes to `app`
through named methods (`HoverGitRow`, `NoteTreeFocus`, `NoteTreeDrag`, …) during the frame. `app` reads these facts after
the frame (`EndFrame` / `AfterFrame`, see [app.md](app.md#frame-phases)). Keyboard hand-offs go the other way: `app` files
one focus request (`RequestFocus`), and the drawing function for that target takes it (`TakeFocus`) and calls `Focus(c)`.

Hover and Signature Help bodies are data (`docs.Tip.Body`), so `app` never builds widgets; ui renders them.

## `internal/uikit`

`uikit` holds ui's interaction state machines that need no widgets and no app state: Grove's own context menus
(`PopMenu`: items, placement, hit testing, submenu timing, filtering), the sidebar scroll-wheel glide (`SideScroll`) and
the file tree hover-tip timing (`TreeTip`). It is tested headless by feeding events. It imports mygo and leaf packages
(`keys`, `fuzzy`, `i18n`) only; importing `app`, `docs`, `workspace` or `ui` counts as a layering inversion in
`internal/arch` (gated at 0).

## Package layout

ui is one package, organized one file per area (see the directory table in [architecture.md](../architecture.md)).
A file group moves into its own package only when it makes no sideways calls into the rest of ui. Measured with
go/types:

| Group | Calls into other ui files (besides shared widgets) |
|---|---|
| History panel (`history.go`, `graph.go`) | 20 names: context menus, Git bar row helpers, local history views, per-workspace view state |
| Terminal / Output / Problems (`bottom.go`) | 14 names: context menus, Problems, tab strip helpers, view state |
| Command palette (`palette.go`) | 7 names: view state and list requests, file and symbol glyphs |
| Settings (`settings.go`, `lspsettings.go`, `keybind.go`) | 6 names (icons and two small helpers), plus about 40 shared widget names |

Only Settings comes close. Splitting it off would first mean turning the shared widget layer (`widgets.go`, `look.go`,
`accent.go`, `frost.go`, `dialogframe.go`, `icons.go`, about 1,700 lines that read `workspace.Settings`) into an exported
package, which every ui file would have to switch to. That would only fence off three files. What the split is meant to
achieve, a view that can't reach state it doesn't use, is already enforced function by function by the narrowing rule
above. So ui stays one package, plus `uikit` for widget-free state machines.

## Visual constants

Icon sizes, button hit areas, font sizes, corner radii and shadows come from the constants in `widgets.go` (see the
conventions in [AGENTS.md](../../AGENTS.md#conventions)). `TestIconSizes`, `TestButtonSizes` and `TestVisualConsts` scan
the sources of every ui package listed in `uiPackages` (`internal/ui`, `internal/uikit`) and fail on literal numbers.
`TestAccessLabels` draws the main window and the Settings window in their common states and fails on any icon button
without a label. A new region, overlay or window needs a step there.

## Tests

ui tests drive a windowless `App` and a mygo Tester through `internal/uitest`: open files, wait for conditions, read
document text, selections, readiness and module state through accessors instead of fields (`uitest.Settings`,
`TreeSel`, `TermTabs`, `Docs`, …). The accessors are grouped by area: `uitest.go` (the driver, waiting, text and
selection, window layout, module views), `repos.go` (the workspace's repos, their status, worktrees and op queue),
`history.go` (a repo's history: commits, selection, the expanded commit), `docs.go` (what a tab is, how far it has
loaded, its flags, scroll anchors, completion / hover popups and the rebase plan), `workspace.go` (toast, palette,
search, layout, terminals and their split trees, editor splits, the renderer), `rows.go` (fields of the records the
facades return: Git / tree / history rows, palette items, search rows, output entries, commands, language servers,
signature help, refactor previews) and `dialogs.go` (confirm / alert requests, dialog fields, the `Host` and `MainHooks`
seams a test replaces). The few writes that set up a scene directly (`SetStatus`, `SetExtra`, `SetBuf`, `FakeQueued`,
`FakeRenderer`, `OnShowPath`, `SetLogDir`, …) are named setters there too. `uitest/app-field-refs` and
`uitest/docs-field-refs` count direct field references from ui tests and are held at 0 (`ARCH_DEBUG=1` lists any new
hit): add a named accessor in the matching file instead.
