# Context menus and button menus

[← Architecture overview](../architecture.md) · [File tree](files.md)

All context menus and button menus across Grove — including the main window and the Settings / Shortcuts windows — use
mygo's native `PopoverMenus` presentation (`c.SetMenuPresentation(wui.PopoverMenus)` in `ui/view.go` and
`ui/settings.go`). The menu bar and Dock menu remain system menus.

## Why `PopoverMenus`

- System popup menus on macOS pin their top-left corner to the click point and collapse with scroll arrows near the bottom
  of the window instead of flipping upward (issue #6).
- `mygo@v0.11.1`'s `PopoverMenus` draws every `ContextMenu`, `Menu` and text editing menu in-window with automatic upward
  flipping, vertical scrolling when exceeding window height, submenu hover aiming (safety triangle), built-in
  type-to-select (`flagTypeSelect`), `Danger()` styling, `Shortcut(mods, key)` labels, `Checked(on)` checkmarks, hover
  `Tooltip(why)` on disabled items, and zero-allocation closed frames (`drawMenuWith`).
- Earlier Grove maintained a self-drawn menu engine (`uikit.PopMenu` + `ui/gmenu.go`) to cover gaps in older mygo
  versions; once `mygo@v0.11.1` gained these capabilities natively, all popup menus were unified on `PopoverMenus` and
  `uikit.PopMenu` was retired.

## Adapter: `ui/gmenu.go`

`ui/gmenu.go` is a thin adapter (~110 LOC) connecting the shared menu builders in `ui/menus.go` to `*wui.Menu`:

- `menu` / `menuItem` interfaces wrapped by `wuiMenu` / `wuiItem`.
- **Automatic separator tidying**: mygo's `Menu.Separator()` does not drop leading, trailing or consecutive separators, so
  `wuiMenu` tracks `hasItem` / `wantSep` (per menu and per submenu) and emits `m.Separator()` only between actual items.
- **`whyItem(m, label, why)`** calls `m.Item(label).Why(why)` → `wui.MenuItem.Disabled(true).Tooltip(why)` when `why != ""`.
- **`ctxMenu(el, build)`** attaches `el.ContextMenu(...)`; **`menuButton(b, build)`** attaches `b.Menu(...)`.

## Where menus are used

- **File tree** (`ui/sidebar.go`): `treeMenu` on the list's empty space, `rowMenu` / `treeRowMenu` on file, folder and
  repository rows, each segment of a compact folder (`chainName`), and pinned sticky-stack rows (`stickyDir` /
  `repoLine`). `fileList.MenuKeepsSelection = true` keeps existing multi-selection untouched on right-click; `Shift+F10` /
  `KeyContextMenu` is handled natively by mygo's `wui.List` (opening the selected row's menu below the row, or the list's
  blank-space menu otherwise).
- **Git sidebar** (`ui/gitbar.go`, `ui/worktrees.go`, `ui/queue.go`): section headers, branch button, change rows,
  untracked folder rows, stash and stash-file rows (`changeList.MenuKeepsSelection = true`), worktree rows and worktree
  actions, push button context menu, commit box and its hover/split "More" button (the Grove-style hover ▾ button uses
  `PopoverMenuButtonOptions{Open: moreOpen}` so moving the pointer into the menu doesn't unmount the button), and the git
  queue button.
- **Title bar & breadcrumbs** (`ui/titlebar.go`): workspace switcher, branch pill, push button right-click, ⋯ Git actions
  menu, and directory breadcrumbs (`dirMenu`, budgeted at `crumbMenuTotal` 4000 items because mygo builds submenus eagerly).
- **Editor & diff** (`ui/gedfile.go`, `ui/gedview.go`, `ged/menu.go`): `ged.ContextMenu.input` records `Spot` (and moves
  caret/selection if right-clicked outside selection, syncing via `Style.Changed`) or calls `KeySpot`/`SetSpot` on
  `Shift+F10` / `KeyContextMenu`, then returns `false` from `HandleInput` so mygo opens `el.ContextMenu(...)`.
- **Tabs, Open Editors, History, Local History, Blame, Search, Terminals, Status bar, Rebase, Clone, Settings**: all use
  `ctxMenu` / `menuButton` (or `.Menu` directly in Settings / Shortcuts / breadcrumbs).
- **Safe list mutations**: when a menu action runs inside `wui.List.Rows`, actions that mutate the list's backing slice
  (such as Search's dismiss/replace) defer through `do` (the post-list `later` closure), and `searchList.Key` uses a
  stable `searchRowKey` (file + match position/length) so re-searching closes stale menus cleanly when the original match
  disappears.

## Frosted glass (other overlays)

Menus use mygo's native `PopoverMenu` panel styling. Other Grove overlays — the command palette (`paletteBg`),
`dialogFrame` (`dialogBg`), the editor's hover tip `edTipCard` and completion list `edCompletionList` (`widgetBg`) — use
`frostFill(c, el, bg)` (`ui/frost.go`), which blurs what is drawn underneath via `glass.Blur{Radius: frostBlur}` and lays
`bg` at `frostAlpha()` on top when Reduce Transparency and Increase Contrast are off and opacity is below 100
(`Settings.Frost`, json `frostOpacity`, 50–100, default `DefaultFrost` 80).

## Menu-building functions: `ui/menus.go`

- Menu builders take the `menu` interface so they stay decoupled from `*wui.Menu` and are unit-testable with a lightweight
  stub.
- Disabled items explain why via `whyItem` (tooltip on hover in `PopoverMenu`, and `withWhy` for submenus or where inline
  labels are preferred).
- Destructive items (Move to Trash, discard, delete, force push, abort, hard reset, Remove from List) chain `Danger()`.
- File and folder menus have at most 14 top-level items (`fileMenu`), with less common ones under "More"
  (`fileMoreItems`); group order: open and view → stage → Finder and paths → copy and paste → rename, Move to Trash →
  More. `changeMenu` follows the same order.
