# Context menus and button menus

[← Architecture overview](../architecture.md) · [File tree](files.md)

All context menus and button menus across Grove — including the main window and the Settings / Shortcuts windows — use
mygo's native `PopoverMenus` presentation (`SetMenuPresentation(wui.PopoverMenus)` in `setupWindow`, `ui/view.go`). The
menu bar and Dock menu remain system menus.

## Why `PopoverMenus`

- System popup menus on macOS pin their top-left corner to the click point and collapse with scroll arrows near the bottom
  of the window instead of flipping upward (issue #6).
- `PopoverMenus` draws every `ContextMenu`, `Menu` and text editing menu in the window with automatic upward flipping,
  vertical scrolling when exceeding window height, submenu hover aiming (safety triangle), built-in type-to-select,
  `Danger()` styling, `Shortcut(mods, key)` labels, `Checked(on)` checkmarks and hover `Tooltip(why)` on disabled items.
- A menu is built when it opens, from the state at that moment, so its items need no bindings.

## Adapter: `ui/gmenu.go`

`ui/gmenu.go` is a thin adapter connecting the shared menu builders in `ui/menus.go` to `*wui.Menu`:

- `menu` / `menuItem` interfaces wrapped by `wuiMenu` / `wuiItem`.
- **Actions**: an item's action is given to `Do(fn)`. The adapter wraps it so the window gets a beat after it ran (see
  [ui.md](ui.md#when-a-beat-happens)); code that attaches a mygo menu directly has to do that itself.
- **Automatic separator tidying**: mygo's `Menu.Separator()` does not drop leading, trailing or consecutive separators, so
  `wuiMenu` tracks `hasItem` / `wantSep` (per menu and per submenu) and emits `m.Separator()` only between actual items.
- **`whyItem(m, label, why)`** calls `m.Item(label).Why(why)` → `wui.MenuItem.Disabled(true).Tooltip(why)` when `why != ""`.
- **`ctxMenu(el, build)`** attaches `el.ContextMenu(...)`; **`menuButton(b, build)`** attaches `b.Menu(...)`.
- **`shortcut(item, id)`** shows the keys a command has now on its item.

## Where menus are used

- **File tree** (`ui/filetree.go`, `ui/treerow.go`, `ui/treesticky.go`): `fileTree.blankMenu` on the list's empty space,
  `fileTree.rowMenu` on file, folder and repository rows, each segment of a compact folder (`chainName`), and pinned
  sticky-stack rows. The list's `MenuKeepsSelection()` keeps the existing multi-selection untouched on right-click;
  `Shift+F10` / `KeyContextMenu` is handled by mygo.
- **Git sidebar** (`ui/gitbar.go`, `ui/worktrees.go`, `ui/queue.go`): section headers, branch button, change rows,
  untracked folder rows, stash and stash-file rows (the list has `MenuKeepsSelection()` too), worktree rows and worktree
  actions, push button context menu, commit box and its hover/split "More" button (the Grove-style hover ▾ button uses
  `PopoverMenuButtonOptions{Open: open}`, a signal that keeps the button there while the pointer is in the menu), and
  the git queue button.
- **Title bar & breadcrumbs** (`ui/titlebar.go`): workspace switcher, branch pill, push button right-click, ⋯ Git actions
  menu, and directory breadcrumbs (`dirMenu`, budgeted at `crumbMenuTotal` 4000 items because mygo builds submenus eagerly).
- **Editor & diff** (`ui/gedfile.go`, `ui/gedview.go`, `ged/menu.go`): `ged.ContextMenu` records what the menu is about
  (`Spot`) before mygo opens the element's menu: on a right-click, seen through `ObserveInput` (`ged/mount.go`), where
  it also moves the caret / selection if the click is outside the selection, and on `Shift+F10` / `KeyContextMenu`
  (`KeySpot`, `SetSpot`). Over the scrollbar and minimap it says `None()`, and the builder adds no items, so no menu
  opens.
- **Tabs, Open Editors, History, Local History, Blame, Search, Terminals, Status bar, Rebase, Clone, Settings**: all use
  `ctxMenu` / `menuButton`.
- **Menus on list rows**: an open menu belongs to the row's element, so it stays open as long as the row does.
  Search results are therefore keyed by the match itself (`searchRowKey`: file, position and length), not by index:
  searching again keeps the menus of matches that are still there and closes those of matches that are gone.

## Frosted glass (other overlays)

Menus use mygo's native `PopoverMenu` panel styling. Other Grove overlays — the command palette (`paletteBg`),
`dialogFrame` (`dialogBg`), the editor's hover tips and completion list (`widgetBg`, `ui/edpopup.go` and
`ui/lspcompl.go`) — use `frostFill(el, bg)` (`ui/frost.go`), which blurs what is drawn underneath via
`glass.Blur{Radius: frostBlur}` and lays `bg` at `frostAlpha()` on top when Reduce Transparency and Increase Contrast
are off and opacity is below 100 (`Settings.Frost`, json `frostOpacity`, 50–100, default `DefaultFrost` 80).

## Menu-building functions: `ui/menus.go`

- Menu builders take the `menu` interface so they stay decoupled from `*wui.Menu` and are unit-testable with a lightweight
  stub.
- Disabled items explain why via `whyItem` (tooltip on hover in `PopoverMenu`, and `withWhy` for submenus or where inline
  labels are preferred).
- Destructive items (Move to Trash, discard, delete, force push, abort, hard reset, Remove from List) chain `Danger()`.
- File and folder menus have at most 14 top-level items (`fileMenu`), with less common ones under "More"
  (`fileMoreItems`); group order: open and view → stage → Finder and paths → copy and paste → rename, Move to Trash →
  More. `changeMenu` follows the same order.
