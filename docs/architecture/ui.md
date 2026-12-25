# The UI layer

`internal/ui` builds every window from `app`'s state and keeps it up to date. This page covers how a view is built and how
state reaches it afterwards, what a view function may read and change, where view-only state lives, how ui reports facts
back to `app`, the shared widget package `internal/uikit`, and the checks that keep all of this in place. For `app`'s side
of the protocol (frame phases, the dialog stack, focus requests, modules) see [app.md](app.md).

## How state reaches the screen

A view function runs **once**: it builds elements, and from then on only bindings run. `app`'s state is plain Go fields
that notify nobody, while mygo's bindings follow signals. The bridge between the two is `ui/live.go` on top of
`uikit.Pulse`: one `winHook` per window content (the main window, Settings, About), created by `live`, whose pulse
**beats** whenever app state may have changed. On a beat, everything read through the bridge is read again, and only what
comes out different changes an element.

### Reading

| Helper | For |
|---|---|
| `read(fn)` | one value (a `Memo`): a text, a color's condition, a size |
| `readList(fn)` | a list of values, for `wui.For` and `wui.List` |
| `when(cond, then, otherwise)` | something that is there or not |
| `remake(key, build)` | a small block that is rebuilt when the value read as its key changes |
| `look(fn)` | a style that depends on state |
| `bound(p, edited)` / `boundTo(get, set)` | a two-way signal for a text field, switch or select |
| `onBeat(fn)` | an action after each beat: give focus, scroll a list, follow the app's selection |

Rules:

- A read returns a **value that `==` can compare** (a string, a small struct), not a pointer into app state. A pointer
  stays the same when the fields behind it change, so the comparison says "unchanged" and the screen doesn't move. A
  pointer is fine as an identity (`*app.Repo` as a key) next to the values that are shown.
- State read outside a binding is read once, when the view is built. `if r.Loaded { … }` in a view function is a bug
  unless the surrounding block is remade when it changes; write `when(func() bool { return r.Loaded }, …)`.
- A block given to `remake` is thrown away and rebuilt: a text field's caret, an open menu or a half-finished click inside
  it is lost. Keep blocks small, keep such elements outside them, or bind only the text and color that change.
- What depends on the clock ("3 minutes ago", a spinner that only shows after a while) asks for its next beat with
  `wakeIn` while it is being read; the earliest request wins and whoever still waits asks again.

### When a beat happens

`winHook.changed` schedules one beat after the current event; calling it several times in an event still gives one. It is
called by:

- any input inside the window: `observe` on the window's root, and on the root of each overlay (dialogs, the completion
  list, hover cards). Click, key, text and menu handlers therefore change `app` directly and need nothing else;
- `a.W.Changed()`, which `app` calls after a command has run (the menu bar doesn't go through window input) and after
  every `a.W.Update` from a background goroutine;
- `act` / `act1` / `act2` around the callbacks `observe` doesn't see: pointer moves, scrolling, dragging, timers, focus
  changes. Such a handler that changes app state without the wrapper leaves the screen stale until something else causes a
  beat;
- `changedAll` for all windows at once: settings are shared, so a change in the Settings window reaches every window.

One beat is `BeginFrame` (app) → `Pulse.Beat` → bindings and lists update → `EndFrame` (app), which may ask for another
one; see [Frame phases](app.md#frame-phases). Frames that are drawn without a beat (caret blink, animations, scrolling,
terminal output) run neither. Work that really belongs to every drawn frame, such as ged's scroll glide, uses mygo's
`OnFrame` while it lasts.

### When the window is rebuilt

`View` builds `root` inside a `DynamicOn` over `rootKey`: the workspace, `lookKey` (theme, interface language, monospace
font, selection style, frosted glass), plain tree icons, and `app.KeysRev` (shortcuts). When one
of them changes, the whole content is built again. These change rarely and show up everywhere, which is why views use
`i18n.T`, `theme()` and `app.Tip` directly, without bindings. `Draw` callbacks take the theme from the painter
(`p.Theme()`). The Settings and About windows (`sideWindow`) are rebuilt on `lookKey` only.

A rebuild must not lose anything: state that has to survive it lives in `app`, in `winState` / `wsView` or on the tab
([View state](#view-state)), and the keyboard goes back to where it was. mygo gives the focus to the element in the same
place of the new content, so building twice from the same state has to produce the same tree (`TestRebuildKeepsFocus`);
Settings also remembers which control had it (`settingsForm.keep`).

What all three windows share is `setupWindow`: menus drawn in the window (see
[Context menus and button menus](#context-menus-and-button-menus)), the theme (`followTheme`), zoom, the tooltip style
and `observe` on the root.

### Lists

Long lists (file tree, Git panel, history, search results, palette) are `wui.List`s with a key per row. A row that keeps
its key and item keeps its element: it moves, and its hover, a click in progress and the widgets in it survive. So the
item is the row's identity plus what decides its **shape**, and what merely changes on a row (a count, a color, whether it
is expanded) is read by the row itself:

- The file tree's rows are keyed by `FileKey`; each row reads a comparable `treeRowVM` (`fileTree.rowVM`).
- The Git panel's items are `ChangeRow.Shape()`, the row without the parts that change all the time (`gitItems`).
- History rows are keyed by `HistKey` and look up where their commit is now (`readCommit`).

The selected row is a key on both sides, in the list and in `app` (`FileKey`, `ChangeKey`, `SearchKey`, `HistKey`):
never a row index, which means another row as soon as one above it comes or goes. `OnChange` hands the user's choice to
one method of the module (`PickTreeRow`, `PickGitRow`, `PickSearchRow`), an `onBeat` carries a selection the app moved to
the list, and a key whose row isn't there selects nothing. In the lists that select many, `followCursor` does both: their
cursor can move while the selected rows stay the same, and `OnChange` says nothing then. `app` asks where the row is now only when it needs to
(`TreeSelRow`, `GitSelRow`, `SelRow`). The Problems list keeps its selection in ui (`probView`): nothing in `app` asks
for it. The Command Palette is the exception, with an index: its rows only change when the query does. `listLook` (`accent.go`) colors rows for the active and inactive
list, see [look.md](look.md). `lookList` also leaves letters to an input inside a row (`fieldsType`): a labelled list would
otherwise take them to jump to a row.

## Reading and changing state

- ui reads state and changes it only through commands (`a.Exec(id)`) or named `App` / module methods. It never assigns to
  fields of `app` types: `internal/arch` counts every such write, including taking a field's address, through any pointer
  (`ui/state-writes`, gated at 0; `ARCH_DEBUG=1` lists them).
- Widgets that edit a field in place (a text field, a splitter) get a pointer to it from the binding
  accessors in `app/bind.go`: `PanelSize`, `SettingsInput`, `HistQueryInput`, each dialog's `Inputs()`,
  `EdNode.Share`, `ViewSlot`… `bound` turns such an accessor into the signal the widget binds to: it asks for the pointer
  each time, so it stays right when the field moves (another repository, another tab), and writes the user's edit through
  it. Nothing else hands ui a pointer into `app` state for writing.
- Writes to `workspace` types (settings and layout) are counted separately (`ui/settings-writes`, gated at 0): ui never
  assigns to or takes the address of a field of `workspace.Settings`. Every single-value setting has a descriptor in the
  settings schema (`workspace/settings_schema.go`), looked up by its JSON key: `workspace.Choice(key)` (a closed list of
  values, or an open one such as font names), `Toggle` (switches stored inverted, `noXxx`, are flipped there, so `Get`
  is always "the switch is on"), `Number` (default, range and step; `Set` clamps and stores the default as zero) and `Text`.
  Each has `Get(s)` / `Set(s, v)`, and the setters tidy values the same way `Clamp` and the named methods do. The
  descriptor is the one place a setting's key, name, allowed values and range are written: `Clamp` checks choices and
  numbers against it, and the name (`workspace.SettingLabel(key)`) is what both the Settings window and the import
  confirmation show.
- The Settings window is a table of `settingRow`s (`ui/settingsrows.go`: page, label, description, how to draw the
  control) made by `settingsTable` (`ui/settingsctl.go`): a row names its key
  (`t.toggle(page, "noDiagrams", desc)`), and `toggle`, `choice`, `number` and `text` take the label from the
  descriptor (`.as("Font")` shortens one that is qualified for the import list, such as "Editor font"), bind the control
  to it, then call `done` (`SettingsChanged`). The setter may store something else than was typed (trimmed,
  clamped); the control then shows the stored value. The tables (web hosts, terminal profiles, formatters, linters,
  language servers) are edited through named indexed methods on `workspace.Settings` (`settings_edit.go`:
  `SetWebHost(i, …)`, `SetProfileName`, `SetFormatter(lang, cmd, hasDefault)`, `RemoveLinter`, `AddTermProfile`,
  `SetProfileEnv`, …). The terminal profiles' args and environment boxes keep their own text (splitting and re-joining
  while typing would eat spaces and quotes), and take the stored value again only when it no longer matches what was
  typed (`settingsTable.joined`), as after Edit JSON… or Import Settings.
- The Settings window's own state (the page, the search text, scroll, which control has the keyboard, the language server
  page's expanded rows and half-filled forms) is a `settingsForm` that `SettingsView` creates each time the window opens
  and hangs on `Process.SettingsViewSlot()`; it survives a rebuild of the window.
- A search, and "Show Changed Only", pick settings out of every page (`ui/settingsfind.go`). What is picked is worked out once
  (`settingsFound`), and the title's total, the number behind each page's name and the results themselves all read that. A result
  stands under its page and block ("Editor › Save"; `settingsGroups` says where a block starts, `inBlocks` writes it on each
  row). A table with a row per language (`settingRow.Table`) is picked row by row, by language and command; the whole table shows
  only when its own name or the page's matches.
- ui never assigns to fields of `docs` types (`ui/docs-writes`, gated at 0): it consumes one-shot requests and moves
  selections through named methods (`d.RestoreTop()`, `d.LineFound()`, `d.TakeHunkFocus()`, `Completions.Step`, the rebase
  plan's `Step` / `SelRef`). Its own per-tab view state is attached to the tab as ui types.

## What a view function takes

A view function takes the state it reads, not the whole `*app.App`:

- **State** comes as pointers or values: `set *workspace.Settings` (`a.W.Settings()`), `lay *workspace.Panels`
  (`a.W.Layout()`), `repos []*app.Repo`, and the module states through read accessors on `Window` / `Workspace`
  (`HistState()`, `PaletteView()`, `SearchView()`, `NetView()`, `GitView()`, `Hooks()`,
  `FromMain()`). The accessors return pointers, so a binding that reads through them sees the current value on each beat;
  writing through them is still counted by `ui/state-writes`. State that can be replaced while the view stands (the current
  repository, the current tab) comes as a function (`current func() *app.Repo`). ui's own view state comes as
  `ws *wsView` (below).
- **Actions** come as callbacks when there are one or two (`closeDoc func(d *docs.Doc)`, passed as the method value
  `a.Ed().CloseDoc`), as concrete module facade values (`actHist app.HistMod`, `actWin app.WinMod`, `actTree app.TreeMod`, …)
  whose unexported `*App` field ensures a view can only call methods of the modules listed in its signature, and, for the
  few methods remaining on `*app.App` (`Exec`, `Fail`, `Say`, `AfterFrame`, `UseRepo`, …), as small
  interfaces of at most eight methods (shared ones live in `internal/ui/acts.go`):

  ```go
  type repoForActs interface {
  	RepoFor(root string) *app.Repo
  }

  func refDialog(wsp *app.Workspace, actOps app.OpsMod, actWin app.WinMod, actApp repoForActs, d *app.RefDialog) { … }
  ```

  Window- and workspace-level state comes as `win *app.Window` and `wsp *app.Workspace` (read-only: `ui/state-writes`
  still counts writes through them). Parameters are ordered `win`, `wsp`, `actApp`, then facades by module name.

- **Regions.** A panel made of many functions is a struct of the facades and state its functions use, and the functions are
  its methods, so nothing is handed down by hand. The composition function that places the region fills it in with a keyed
  literal; that literal is the region's dependency list:

  ```go
  p := &gitPanel{win: a.W, wsp: a.Ws, app: a, ed: a.Ed(), git: a.Git(), ops: a.Ops(), repos: a.Repos(), term: a.Term(),
  	focus: a.Win(), wt: a.Wt(), menus: mn}
  p.view()
  ```

  A facade can't reach `App` or another module, so the Git panel can't touch the language servers or the Command Palette
  unless the struct has a field for them. The regions are `titleItems`, `fileTree`, `searchPage`, `gitPanel`, `outlinePage`, `area` (the editor groups),
  `histPage`, `bottomPanel` and `termView` (one terminal tab, in the bottom bar or in an editor group). `ctxMenus` holds the
  context menus that several regions open; `root` builds it once and the regions keep it as `menus`. What only one row or
  one closure needs stays a parameter, and a function that needs one or two things stays a plain function. A function with
  more than eight parameters fails `ui/wide-param-funcs`. Don't make one struct for all of ui: it would only rename the
  dependency on everything.
- **Composition** functions keep `*app.App`, and there are at most ten (`ui/app-param-funcs`): `View`, `root`, `center`,
  `sidebar`, `rightBar`, `bottomBar`, `titleBar`, `statusBar`, `dialogs` and `SettingsView`. They pick the facades and state
  out of `a` for the views and regions below them. `winOf(w *app.Window)` and
  `wsOf(w, wsp)` find ui's own view state from the window and workspace.

The rule is checked, not just written down: `ui/app-param-funcs` counts the ui functions that take `*app.App`, and an
eleventh fails. A new view takes facades and state.

## View state

State that only ui reads lives in ui, not in `app`. Where exactly depends on how long it has to live:

- **As long as the element**: hover, pressed, a menu being open, a measured size. A variable or a signal in the function
  that builds it (`wui.NewSignal(false)`, `el.Size()`); it goes away with the element.
- **As long as the window**: `winState` (`ui/winstate.go`), hung on the window as `a.W.View` (an `any` that `app` never
  looks into); `winOf(w)` returns it. It holds the window's `winHook`, how far the panels may be dragged and the Output
  tab's scroll position.
- **As long as the workspace**: `wsView`, inside `winState`; `wsOf(w, wsp)` returns it and starts a fresh one when the
  workspace changes, so switching workspaces drops the old view state with the old workspace. It holds what must survive
  the sidebar being closed or the window being rebuilt: lists' scroll positions (`scroll(ListID)`), per repository
  (`repoView`) and per editor group (`groupView`), and the file tree's widget state. `prune` drops the entries of
  repositories and editor groups that have gone away.
- **As long as the tab**: attachments on the tab (`docs.Ext`): `tabView`, `edView` and the Markdown preview's (see
  [Per-tab view state](editor.md#per-tab-view-state)). Only the current tab of each editor group has elements, so anything
  that should survive switching tabs is here.

When `app` wants a list scrolled or a ⇧-range extended it files a list request (`ListDo`); `listReqs` carries it out on the
list on the next beat, or when the list is built if it isn't on screen yet.

## Reporting back to `app`

What ui learns and `app` needs (which row was picked and whether by click or by key, whether the file tree has focus,
where a drag is) goes to `app` through named methods (`PickGitRow`, `NoteTreeFocus`, `NoteTreeDrag`, …), from the event
handler or on a beat. `app` reads these facts in commands and at the end of the beat (`EndFrame` / `AfterFrame`, see
[app.md](app.md#frame-phases)). Keyboard hand-offs go the other way: `app` files one focus request (`RequestFocus`), and
`takeFocus`, which the view for that target put on its element, takes it on the next beat (`TakeFocus`) and focuses the
element. A target that isn't built yet takes the request when it is.

Hover and Signature Help bodies are data (`docs.Tip.Body`), so `app` never builds widgets; ui renders them.

## Context menus and button menus

All context menus and button menus across Grove — in the main, Settings and About windows — use mygo's native
`PopoverMenus` presentation (`SetMenuPresentation(wui.PopoverMenus)` in `setupWindow`, `ui/view.go`). The menu bar and
Dock menu remain system menus.

- **Why `PopoverMenus`**: macOS system popup menus pin their top-left corner to the click point and collapse with scroll
  arrows near the bottom of the window instead of flipping upward (issue #6). `PopoverMenus` handles upward flipping,
  vertical scrolling, submenu hover aiming, type-to-select, `Danger()` styling, `Shortcut(mods, key)` labels, checkmarks
  and disabled hover tooltips (`Tooltip(why)`). Each menu builds on open from live state and needs no bindings.
- **Adapter (`ui/gmenu.go`)**: connects the shared builders in `ui/menus.go` (which accept a stubbable `menu` interface
  for unit tests) to `*wui.Menu`:
  - `Do(fn)` wraps every item action so the window gets a beat after it runs.
  - Automatic separator tidying (`hasItem` / `wantSep`) drops leading, trailing and consecutive separators.
  - `cmdItem(m, id, why)` adds the item of a command: its name (`MenuLabel`), its key, red when it is `Danger`, and what it runs.
    `cmdItemAs` takes a name that says which one ("Pull origin/main"), `cmdItemFor` its own action on the thing that was clicked,
    and `cmdItemHere` leaves the key out where pressing it would act on something else. An item with the name of a command is
    never written out (`TestMenuItemsFromCommands`), and red only comes with a question (`TestMenuRed`).
  - `whyItem(m, label, why)` is an item that isn't a command; it sets `Disabled(true).Tooltip(why)` when `why != ""` (submenus
    use `withWhy`, in parentheses). What can't be used stays in the menu in gray and says why; what makes no sense for the thing
    that was clicked isn't there.
  - `Trailing(value)` writes a value in gray on the right: the upstream of a branch, the date of a tag. A menu is at most
    `menuMaxW` (480) wide, the longest sentence in one; mygo cuts a longer label but never a value, so the adapter cuts that to
    `menuTailW`. An item that is cut has its full text as the tooltip (`menuCut`), before the reason when it is gray.
  - `ctxMenu(el, build)` and `menuButton(b, build)` attach context and button menus. `MenuLook` gives them the look of what
    floats; `selectText(el, build)` makes text selectable and gives its menu the same look. The context menu of a text field
    keeps mygo's look. The list of a `selectBox` (`controls.go`) has the look of a menu too; with more than `selectAllMax` (50)
    options only those in view are drawn.
- **Where menus are wired**: file tree (`fileTree.blankMenu` / `rowMenu`, compact-folder segments, sticky rows, with
  `MenuKeepsSelection()`), the title of Open Editors, Git panel (headers, branches, changes, stashes, worktrees, commit box `▾` with
  `PopoverMenuButtonOptions{Open: open}` so the hover button stays mounted while open, queue button), title bar &
  breadcrumbs (`dirMenu` capped at `crumbMenuTotal` 4,000 items because submenus build eagerly; the file name has the
  tab's `tabMenu`), editor & diff (`ged.ContextMenu` records `Spot` / `KeySpot` before open; see
  [ged.md](ged.md#editing-keys-and-context-menu)), tabs, history, search, terminals, status bar (including what is
  running) and settings.
- **Stable row keys & menu size**: an open menu stays alive as long as its row element does (e.g. search rows key on
  `SearchKey` rather than slice index). `fileMenu` groups less common actions under `"More"`, which keeps a file's top
  level at 15 items at most and a folder's at 14, in a fixed order: open/view → stage → Finder/paths → copy/paste →
  rename/Trash → More.

For frosted glass on other overlays (command palette, dialogs, editor popups), see
[look.md](look.md#overlays-menus-and-tooltips).

## `internal/uikit`

`uikit` holds ui's helpers that need no app state: the bridge from `app`'s plain state to mygo's signals (`Pulse`,
`Read`, `ReadList`) and the sidebar lists' scroll-wheel steps (`SideScroll`). It imports mygo only; importing `app`,
`docs`, `workspace` or `ui` counts as a layering inversion in `internal/arch` (gated at 0).

## Package layout

ui is one package, organized one file per area (see the directory table in [architecture.md](../architecture.md)).
A file group moves into its own package only when it makes no sideways calls into the rest of ui, not counting the bridge
(`live.go`) and the shared widgets:

| Group | Uses from other ui files |
|---|---|
| History panel (`history.go`, `hist*.go`, `graph.go`, `localhist.go`) | context menus, change-row helpers, per-workspace view state |
| Terminal / Output tabs (`bottom.go`) | Problems, tab strip and split helpers, the find bar, view state |
| Command palette (`palette.go`) | file and symbol glyphs |
| Settings (`settings*.go`, `lspsettings.go`, `keybind.go`) | icons, `lookKey`, `setupWindow` and small helpers |

None is free of them. Splitting one off would first mean turning the bridge and the shared widget layer (`widgets.go`,
`look.go`, `tones.go`, `floats.go`, `controls.go`, `bars.go`, `accent.go`, `frost.go`, `dialogframe.go`, `icons.go`, `gmenu.go`, about 2,000 lines that read
`workspace.Settings`) into an exported package, which every ui file would have to switch to. What the split is meant to
achieve, a view that can't reach state it doesn't use, is already enforced function by function by the narrowing rule
above. So ui stays one package, plus `uikit`.

## Text fields

A field that only takes ASCII sets its keyboard kind: `Keyboard(wui.KeyboardASCII)` for names, commands and a
username, `KeyboardURL` for addresses, `KeyboardDecimal` for numbers. On macOS that starts the input method in its
alphanumeric mode, so a Chinese input method doesn't have to be switched off first, and the user's mode comes back when
the field loses focus. Fields that may hold any text (commit and tag messages, file names, searches) keep the default.
`TestASCIIFields` checks the branch, tag, remote and clone dialogs.

## Visual constants

Icon sizes, button hit areas, font sizes, corner radii and shadows come from the constants in `widgets.go`, and text buttons,
inputs, bars and rows from one function each ([look.md](look.md#one-scale-one-of-each-control), and the conventions in
[AGENTS.md](../../AGENTS.md#conventions)). `TestIconSizes`, `TestButtonSizes` and `TestVisualConsts` scan the sources of every
ui package listed in `uiPackages` (`internal/ui`, `internal/uikit`) and fail on literal numbers; `TestOneControl` fails on a
mygo control used directly where Grove has its own.
`TestAccessLabels` draws the main window and the Settings window in their common states and fails on any icon button
without a label. A new region, overlay or window needs a step there.

## Tests

ui tests drive a windowless `App` and a mygo Tester through `internal/uitest`: open files, wait for conditions, read
document text, selections, readiness and module state through accessors instead of fields (`uitest.Settings`,
`TreeSel`, `TermTabs`, `Docs`, …).

`uitest.Tester` wraps mygo's. Its `Frame` first causes a beat, because tests often change app state directly, which no
real window does. Clicks, keys and pointer moves don't: a test that looks at the screen right after an input fails when
the handler forgot to report the change (`act`). `Menu`, `ChooseMenuItem` and `CloseMenu` (`menu.go`) read and drive the
menus drawn in the window through the accessibility tree.

The accessors are grouped by area: `uitest.go` (the driver, waiting, text and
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
