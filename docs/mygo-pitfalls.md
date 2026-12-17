# Pitfalls

This document records problems we ran into while building Grove and the conventions we settled on. Most are about mygo's behavior
(as of the version pinned in go.mod); some concern git, macOS and the Go standard library. Each entry first describes the symptom or
convention, then how we handle it. After a mygo upgrade some entries may no longer apply, so confirm on the new version before changing code.

Add new problems to the matching section. If a similar entry already exists, update it instead of adding a duplicate.

## How views follow state

- A view function runs once; afterwards only bindings change elements. `app` keeps plain fields that tell nobody when
  they change, so a view reads them through the helpers in `ui/live.go` (`read`, `readList`, `look`, `when`, `remake`),
  which read again on every beat of the window's `uikit.Pulse`. A plain `if` or a field read directly in a view is
  frozen at the value it had when the view was made.
- What a binding reads must be a comparable **value**, never a pointer into `app` state: a pointer whose fields changed
  compares equal, and the view stays stale. A list row is a comparable struct holding all the row shows.
- Clicks, keys, typing and menu items inside a window or an overlay beat by themselves (`observe` on their root).
  Pointer moves, hover, scrolling, drag and drop, focus changes and timers don't: wrap a callback that changes `app` in
  `act` / `act1` / `act2`. A new overlay root needs `observe`.
- `Window.Invalidate` draws again but reruns no view. After changing state from outside a window (a setting, news from
  the updater) call `ui.ChangedAll()`, or go through `a.W.Update`.
- Calling `changed()` from an `onBeat` callback loops forever when nothing else breaks the cycle: the beat it posts runs
  the callback again (two tests hung this way). An `onBeat` must reach a fixed point, asking for another beat only when
  it changed something, or wait for layout instead.
- `remake` (and `DynamicOn`) throws the block away: text fields, open menus and half-done clicks inside it go too. Keep
  the block small and let text and colors follow with `read` / `look`.
- `DynamicOn` builds the new subtree **before** it cleans up the old one, so a registration both make (a map entry, a
  pointer to "the current one") must be removed only if it is still one's own: the old one's cleanup would otherwise
  delete the new one's (`popup.show` in `ui/edpopup.go`). `OnCleanup` of a parent runs after its children's.
- `wui.For` and `wui.List` make a row anew when the item under the same key changes. What changes often inside a row
  (counts, a spinner) belongs in a binding of the row, with that field left out of the item (`ChangeRow.Shape`), or a
  button is replaced between press and release and its open menu closes.
- `theme()` is read once per build, as are `vscode()` and `i18n.T`: changing the look, light / dark, accent, language or
  shortcuts rebuilds the whole window (`rootKey`). In a `Draw`, use `p.Theme()`. mygo gives the focus to the element
  in the same place of the new tree (with a text field's caret, selection and undo history), so the two builds must make
  the same tree; `TestRebuildKeepsFocus` checks it. Open menus close.
- Signals can't be written from a `Draw` or a `Placer`: `Post` the write.

## Layout and drawing

- `Grow(1)` has a flex basis of 0: put `Spacer()` next to text that also has Grow and the two split the space evenly, so
  the text gets cut off with an ellipsis. When the text should fill the space, give Grow to the text only.
- `wui.SplitPercent` takes 0–100; `wui.Split` / `SplitVertical` take DIPs.
- `Row` centers its children vertically by default. To make children fill the row height (dividers, a whole-row click
  area), add `style.Align(style.Stretch)` to the Row.
- In a row with `style.Align(style.Start)` an icon still sits in the middle: `Icon` sets `AlignSelf(Center)` itself.
  Give the icon its own `style.AlignSelf(style.Start)` (`errorsBox` in `ui/keybind.go`).
- `TextInput` has a minimum size of 80 × 28 that beats a smaller `Width` / `Height`; shrink it with `style.MinWidth(0)`
  / `style.MinHeight(0)`. `TextInputBase` has none.
- Several shrinkable pieces on one line (such as breadcrumbs):
  - Left alone, all the pieces shrink to ellipses together. Text with `Ellipsis` shows "…" as soon as it is squeezed by a fraction of a DIP.
  - Making them all `NoShrink(true)` overflows instead and draws over the neighboring elements.
  - You have to compute the fit from the available width yourself: `crumbFit` gets the row's width from `row.Size()` and
    measures the text with `wui.ShapeText`.
- `Size()` / `Bounds()` / `LayoutBounds()` tell what the last layout gave, and zero for an element that hasn't been laid
  out or is gone. Bind to `Size()` rather than reading `Bounds()` while building.
- The scrollbar width is the theme's `ScrollbarWidth`, one value for the whole window; it can't be set per element. The
  horizontal scrollbar is drawn inside the bottom edge of the scroll container. The tab strip's workaround
  (`scrollStrip`): the scroll container is `stripHidden` taller than the clipped box around it, so the scrollbar lands
  in the clipped-off part; it then draws its own 2 pt thin bar from the `ScrollState`.
- A `style.Color{R: …}` literal counts as **unset** (the flag is unexported) and is ignored: make colors with
  `style.RGB` / `RGBA` / `Hex`. `style.Transparent` counts as set. `TestColorsAreSet` guards it.
- A color of `style.Palette` follows the theme, and `Mix` / `Over` on it compute with black. Take the color from
  `theme()` for those; `Alpha` works on both.
- Colors of a selected list row:
  - A text field inside a selected row (new file / rename in the file tree) needs an explicit `TextColor`, otherwise it
    inherits the selected row's color and the text becomes hard to read.
  - The default selection style is a faint background with the text color unchanged; only with solid selection
    (`SolidSelection`) turned on in the settings is it an accent-colored background. To decide whether something is "on
    the accent color" (text and icons switch to `AccentText`), always use `lk.on(row)` with `onAccentText`, never
    `row.Selected` directly. Accent-colored text buttons in a row use `textButtonOn(label, tip, on, fn)`, otherwise with
    solid selection the text is the same color as the background.
  - Tests that check "selected turns `AccentText`" must set `a.W.Shared.Settings.SolidSelection = true` first.
  - `List.SelectionColor` discards an earlier `RowStyle`, and a second `RowStyle` replaces the first: call `RowStyle`
    last, once (`lookList` in `ui/accent.go`).
  - `style.Hover` applies to selected rows too: a hover background shows over the selection unless `style.Checked` sets
    the background as well.
- State styles win in this order, whatever order they are written in: group hover / pressed, `FocusWithin`, `Hover`,
  `Pressed`, `Focused`, `FocusVisible`, `Disabled`, `Checked`, `Invalid` (the last wins).
- Every attribute of a `Spans` run must be constant: a function, signal or memo in a run's `Style` panics. Make the
  whole `Spans` value the binding.
- Give a subtree other theme colors with `wui.Themed` (cards do, through `themeWithBg`). The themes of the window are
  set in `followTheme`, which all three kinds of window call.
- Keep visual decoration down (see the notes at the top of `ui/accent.go`): the accent color is reserved for "current / focused / can drop here" and for category palettes. New badges, pills, banners and text buttons use
  `quietFill` / `bannerFill` with the body or secondary text color.
- The gaps between panels are our own drag bars (`resizer`, and `splitDivider` for split groups), which draw `gapLine`
  on hover.
- A border takes up layout space: content moves in by the border width. A border added only on hover or highlight makes
  the text jump by 1 pt, which looks like a font change. For a border that exists only in some states, draw it with
  `Draw` (no layout space), or just change the background instead (that is what the highlighted item in Grove's menus
  does). `Shadow` is drawn only outside, and the gaps are only 6 pt, so keep the blur small.
- On Metal only the innermost clip has rounded corners: a full-bleed child with its own clip shows square corners inside
  a rounded card, so the tab strip rounds its own corner (`scrollStrip`). Headless screenshots don't show the problem.
- Draw large blurry color blobs with `Painter.Shadow`, not a blur:
  - Blurring an element takes a whole offscreen layer bitmap, several MB for the full window.
  - `Shadow(r, …)` normally draws only outside r, but when r has zero width or height the whole blurred shape is drawn. Give a line segment (width w−h, height 0) a spread of h/2 plus some margin
    and you get a rounded ellipse blob; sigma is half the blur.
  - Opaque elements covering the window background (the Git sidebar's sticky section headers) must `underBackdrop`: draw
    the same blobs again, `Clip`ped to themselves, using whole-window coordinates (`Draw` inside a scrolling list also
    gets window coordinates). `TestBackdrop` measures the seams.
- `Draw` runs as the element paints:
  - It isn't reactive. After something it read has changed, call `Repaint` (or have a binding change the element).
  - It isn't called for an element scrolled or clipped out of sight, so don't count on it for anything but painting.
  - `Painter.Image` draws an SVG's `currentColor` black; only an `Image` or `Icon` element passes the text color on. Put
    the color in yourself (`inkOf` in `ui/mdrender.go`).
- Title bar and traffic lights:
  - `TrafficLightPosition` is an integer Point (the top-left corner of the close button), and the traffic lights are 14
    pt tall: the title bar height must be even (38) for them to sit exactly centered (`ui.TrafficLights`).
  - When text is vertically centered in a Row, the center of its ink sits 0.5–0.75 pt lower than an icon's. Text on the same line as icons, such as in the title bar and tab strip, is shifted up with `textNudge` (`TestTitleBarAlign` checks the error stays within ±0.5 pt).
- `Tooltip` defaults to above the element and goes up whenever there is room, so tips for elements right below the title
  bar cover the traffic lights. Use `tooltip(el, s)`: when the element's `Bounds().Y` is between `barHeight` and
  `tipBelowY` it moves the tip below, looking the same as `Tooltip`.
- Draw dashed lines with `Path.Dash(0, segment length)`. `Path` line caps are round by default: a 1.5-wide line extends 0.75 past each end, leaving only 0.5 of a 2-wide gap. Pair it with `Cap(wui.ButtCap)`.
- mygo ignores trailing spaces when measuring text width: `Text(" / ")` renders as "a /b". To leave space on both sides,
  use `"/"` plus the Row's `Gap` (or `PaddingX`), not spaces in the text.
- `style.Color.Alpha` multiplies the existing alpha instead of setting it: `t.Text.Alpha(0.62).Alpha(0.16)` has an alpha
  of 0.1. When a background block's color is derived from a shape's color and the shape already has alpha, the block
  gets fainter too.
- UI zoom is per window: `SetZoom` only affects its own window. `setupWindow` (`ui/view.go`) sets it for the workbench,
  Settings and About, along with the in-window menus; a new kind of window must call it too, otherwise it stays at 100%.
  The terminal view gets keys first (it has its own ⇧⌘= to change the terminal font size); `termZoomKeyFor` in `termKey`
  intercepts these keys and hands them to UI zoom.
- `Painter.Scale()` doesn't include UI zoom. To render a bitmap at screen pixels (`ui/mdrender.go`), the factor is
  `p.Scale() * ZoomFactor()`; multiply by only one and the image goes blurry after ⌘=, or isn't sharp enough on a Retina
  display. Before the first draw the screen isn't known yet, so use 2 for now; `SeenScale` records the actual value when
  drawing.
- `ui.Image` sets its own `Width` and `Height`: for `AspectRatio` to apply, also set `Height(Auto)`.
- Dialogs use only `dialogFrame` (`ui/dialogframe.go`), never mygo's own dialogs:
  - Buttons use `dlgButton` (normal / primary / danger, all the same height), fields use `dlgField` + `dlgInput`, and command previews use `dlgCommand`.
  - Confirmations that lose data, change remotes or rewrite history use `a.AskDanger` (red); `app/danger_test.go` scans the source for the call sites, so add the function name there for each new one. Other confirmations use `a.Ask`.
  - The bottom row of buttons is built first (`style.Reverse(true)`): the hint "⏎ Delete Branch" uses the same words as
    the button, so finding by name (`Find` / `mustClick`) must hit the button first.
- The accessibility tree holds every element that can be clicked or focused, so a clickable element without a name fails
  `accessCheck`. An area that only takes a pointer gesture with another way to do the same (double-click on the blank
  part of the bottom bar's header) gets `.Role(wui.RoleNone)`. A `Tooltip` alone doesn't put an element in the tree:
  give it a role, or put the text where a screen reader gets it.

- Widgets we draw ourselves (`internal/ged`):
  - The view function runs once: `ged.View(d, style)` builds the element and its handlers, and afterwards everything
    goes through `Diff.Refresh` (take a new `Style`, run the rest timers, place, repaint). Input through the view
    refreshes by itself. Code that changes a `Diff` from outside (a command, a reload, a setting) must call `Refresh`,
    or nothing is redrawn.
  - What is laid over the code (completion list, peek card, the blame column) follows `Style.Placed`, which runs once
    ged has placed its lines, not a scroll position read while building: ged also scrolls by itself (the caret jumping
    out of view, drag-selecting at an edge, soft wrap measuring new line heights).
  - ged takes the scale of the display in its Draw (`p.Scale()`), and the line height is rounded by it, so the first
    frame posts a second refresh. Since mygo 1.0.0-beta.13 `Context.Scale` gives it while building too.
  - `Painter.Line` only draws horizontal and vertical lines. When the two points differ in both x and y it draws the top
    or left edge of their bounding box; for diagonals (hatching) use `StrokePolyline`, one segment per line. Each
    diagonal `StrokePolyline` allocates: the hatching of a side-by-side Diff costs about 370 allocations a frame.
  - The colors in a layout from `ShapeRichText` are fixed at shaping time. If you keep layouts for reuse, invalidate all
    of them when switching between light and dark (the theme) or changing fonts, or dark mode still shows light-mode
    text.
  - Text positions (`Caret`, `IndexAt`, `Selection`, `TextInputState`) are rune indices, not bytes and
    not UTF-16 units: convert byte ranges first.
  - `ui.ShapeText` returns a type of an internal package, so it can't be named in a struct field. `ged/shape.go` stores
    it behind an interface and gets the type back by inference from the `Painter` methods.
  - `OnPointer` hears moves only while pressed. Moves of the unpressed pointer come to the `PointerCursor` method of a
    `TextClient`. `ui.InputEvent` has no scroll distance and no pointer moves; ged has an `InputEvent` of its own.
  - A right-click doesn't reach `OnPointer` when the element or one around it has a `ContextMenu`: the menu opens first.
    What the menu acts on (`Spot`, or `KeySpot` / `SetSpot` on ⇧F10) is recorded in `ObserveInput`, which runs before.
    The press can't be swallowed either; `ContextMenu.None` tells the caller to add no items.
  - `ShapeRichText` wraps once given a width, and line k's top is k × (the shaped line spacing). That spacing isn't
    necessarily Grove's own line height `lh`, so for drawing, hit testing and caret placement convert to a line index
    and multiply by `lh` (`caretRow` in `ged/wrap.go`), otherwise the error grows with every wrapped line.
  - ⇧⌘G is the global "Git Sidebar" command (`view.git`, in the menu), so it never reaches "Find Previous" in the Diff: ged's find bar uses ⇧↩, and the menu has no Find Previous item.

## Lists, clicks and dragging

- **mygo keeps the callbacks of `DragFrom`, `DropTarget` and the like after their element is gone**, until another
  element takes its place in the node table. Whatever they capture stays in memory with them: one closed tab kept its
  document, and through it the repository and the workspace. Wrap callbacks that capture a document, tab, pane or
  repository in `scoped1` / `scoped2`, and start drags with `dragFrom` (`ui/live.go`): they drop the closure when the
  element is cleaned up. `TestClosedFreed` checks with weak pointers that closed things are really collected.
- For a mouse wheel (not precise), mygo counts one line as 40 DIP, and macOS acceleration sends several lines per event.
  The easing is front-loaded (one 40 notch moves 11.5 in the first frame, 400 moves 115), so a list with 24-high rows
  looks jerky; the sidebar's lists do their own easing (`uikit.SideScroll`). `Tester.Wheel` sends this kind of wheel
  scroll; `Tester.Scroll` sends trackpad scrolls.
- **`OnScroll` on a `List` replaces the list's own scrolling**, touchpad included. Put it on an element around the list;
  it hears the wheel first (`uikit.SideScroll.Attach`).
- `ScrollTo` / `ScrollIntoView` take effect after the next layout: `ScrollState.Y` read right after the call is still
  the old one.
- To layer something over a list's rows (the sticky header stack), use a `Placer` and call its element's `Relayout` from
  the list's `Keep` callback, which runs at each layout (`ui/treesticky.go`), or it lags the rows by a frame.
- A context menu or drawn menu doesn't follow Grove's state while it is open: it runs its build function again only when
  a signal read in it with `Get` changes, and Grove's builders read plain `app` fields. So an item can be chosen when it
  no longer applies, and what it runs must check again itself. A menu closes when the element it belongs to goes away,
  so rows need a stable key for the item itself (e.g. `searchRowKey` in `ui/search.go`, not the slice index).
- Closing a menu first gives the focus back to the element that had it, then runs the chosen item, and the focus
  watchers (`Watch` on `FocusWithin`) run after both. A watcher that reacts to "the focus came back" therefore overrides
  what the item just did, such as moving the tab to another group; `groupCard` in `ui/tabs.go` remembers who had the
  focus (`held`) and leaves a pending `FocusEditor` request alone.
- Hover-only menu buttons (like the Grove-style commit box's ▾ button) must stay mounted while their menu is open:
  moving the pointer into the menu un-hovers the parent container, and mygo closes a drawn menu when its button goes
  away. Give the menu a signal with `PopoverMenuButtonOptions{Open: open}` and show the button while hovered or `open`.
- mygo's `Menu.Separator()` does not strip leading, trailing or consecutive separators: build menus through `ctxMenu` /
  `menuButton` (`ui/gmenu.go`), whose `wuiMenu` tidies them.
- A child inside a row that has `OnClick` / `OnPointer` / `DragFrom` takes the press, and the list no longer selects.
  Handlers for the whole row go on the row's own element (`row.Element()`), where they run **as well as** the list's:
  the row's press handler first (the selection is still the old one), then the list's `OnChange` on press (with
  `DragSelect`), then `OnClick` on release, with the new selection.
  - So "click the already-selected row to toggle it" also fires for the very click that selected it: a worktree row
    expanded on press and collapsed again on release. Remember on press whether the row was chosen before
    (`treePress.chosen` in `ui/filetree.go`) or that this press changed the selection (`gitPress.chose` in
    `ui/gitbar.go`). Headless `ClickAt` sends press and release apart too, so a test sees it; assert the state after a
    single click, not only after a double click (the second toggle hides the first).
  - The second press of a double click fires `OnActivate` on press, and `OnClick` comes again on release. Note the
    former and skip the latter (`treePress.twice`), or double-clicking opens and then acts as a click.
  - In a title row the toggle goes on `OnClick` only (`titleClick` in `ui/histlist.go`).
- `OnActivate` is both a double click and Return. To tell them apart, or a mouse click from keyboard selection in
  `OnChange`, record the kind of the last input with `ObserveInput` on the list (`gitPress.keys`). The hovered row is
  not enough: a pointer resting on a row while ↑↓ moves the selection onto it looks like a click (the search results
  used to fold a file row that way).
- A List doesn't fire `OnChange` when you click a row that is already the only selected one, with or without modifiers;
  the row's `OnClick` does come. Consequently "click again to go back" can't rely on `OnChange`: a single click / ↑↓ on
  a worktree row shows its history (`viewWorktree`, without switching), Return / a double click opens it in the
  workspace, and going back is the "Show Branch History" menu item or the pill's × (`ClearRefHistory` also releases
  `Git.wt`).
- The list's own Return matches modifiers exactly, so ⌥Return isn't treated as a plain Return; it needs its own
  key handler (`tree.openSide`).
- `list.Header` rows stick to the top and are never selected by clicks or arrow keys (nor by ⇧-ranges, ⌘A or type-ahead
  since mygo 1.0.0-beta.13); give them a background yourself (otherwise rows below show through while scrolling). The
  selection follows the key when row indices change.
- Two items with the same key in a `List`: the second silently disappears, without a panic or a message. When an item
  may be listed more than once, put what tells the two apart in the key.
- `RowLabel` isn't reactive: it is read when the row is placed. When the name changes without the item changing, set the
  items again.
- mygo's list has no API to set the ⇧ selection anchor, and knows nothing of the rows the app chooses itself
  (`chooseOnly`, `ClearTreeSel`); its anchor is still the row it last handled itself (which may be collapsed out of
  sight, so a ⇧-click selects just one row). So these places record `Tree.anchor` (`treeAnchor`, with `own` set), and
  `OnChange` calls `TreeListChanged(mods)`: without ⇧ it clears `own`; with ⇧ and `own` set it reselects from the app's
  anchor via `extendFrom`. Other places should also change the selection through `chooseOnly`.
- The file tree's and the Git sidebar's lists have `MenuKeepsSelection` on: without it, right-clicking a row first acts
  as a click (changes the selection and previews that row). Menus use `MenuRows(row)` / `MenuChanges(row)` to decide
  whether to act on the whole selection or only that row; right-clicking an unselected row leaves the selection alone.
- The Git sidebar's cursor `Workspace.Git.Sel` and its selection set `Git.Chosen` must be updated together. The list
  takes both (`Select` and `SelectMany(ChangeSelection())`), so on clicks and arrow keys mygo changes both; when the app
  moves the row itself (following the current tab, skipping group headers, Esc collapsing a multi-selection) it goes
  through `chooseGit(rows, i)`. If only `Git.Sel` changes, the highlight, which Diffs Return opens (`ChosenChanges`) and
  whether a right-click counts as multi-selection (`MenuChanges`) all still follow the old row. Tests select rows
  programmatically with `pickGit(a, i)`.
- `OnShortcut` on a list receives keys that a text field inside a row doesn't take, Esc among them, so a list shortcut
  also fires while the user types in the commit box or a name field. Keys of the list itself go through `listKey`
  (`ui/gitbar.go`) or a check that the list itself has focus (`Focused()`, not `FocusWithin()`) and needs them: the Git
  sidebar's Esc requires more than one chosen row.
- Don't change the repository list in the middle of an event that still holds rows: menu items and drop handlers that
  move or remove a repository queue it with `a.AfterFrame(func(){ … })`, which `EndFrame` runs after the beat.
  `TreeRows()` rebuilds in place: in a row callback, don't change the tree and then keep using the rows you're holding.
- A list's `RowLabel` is used both for keyboard type-to-find and as the name the screen reader reads. Type-to-find
  strips the leading dot (`Row.FindLabel`), so VoiceOver doesn't read the dot either; making the two differ has to wait
  until mygo separates them. mygo's type-to-find only recognizes A–Z, 0–9 and space, so Chinese names can't be matched;
  don't work around it in the app.
- `repoMenu(…, r, tree)`: only when `tree` is true does it include the file-tree-only items (Collapse Other
  Repositories, Expand Changed Folders, Paste); the repository menus of the Git sidebar and the history right pane pass
  false.
- In-app value drag and drop (`DragFrom` / `OnDrop` with a typed function): the innermost element under the pointer that
  takes the value's type handles it, and the ones outside it hear nothing. One element can take several types, with an
  `OnDrop` each.
  - Once a drag starts, the press is canceled: no `OnClick` follows.
  - The cursor during a drag is that of the innermost element under the pointer, so a `Text` inside a target overrides
    the target's `CursorCopy` / `CursorNotAllowed`. To show one cursor over a whole area, cover it with a box while
    dragging (`dropRows` in `ui/tabs.go`).
  - The points of `OnDragMove` and `OnDrop` are window coordinates: convert with `WindowToLocal` (`dropTabs`) or compare
    with `Bounds()`.
  - Nothing is sent while the pointer is still, so opening a folder after a pause uses `c.After(app.TreeDwell, …)`,
    canceled when the drag leaves (`ui/treedrop.go`).
- In native drag and drop (`OnDataDrop`), format-based targets also consume file drops. The hit chain goes inside out,
  and a target matching a pasteboard format consumes the whole drop, which no longer falls back to `OnFileDrop` / the
  window's own. Files dragged from Finder may also carry the file names as text on the pasteboard, and a target that
  only accepts `Text` takes them as a piece of text. So:
  - The editor's and terminal's `DataDrop` also accept `FileList`, and handle drops containing files as files (`OpenArgs` / `ShellFiles`).
  - `transfer.Drop` has no drop location, so the editor can only insert at the cursor.
- mygo's `terminal.View` registers its own `OnFileDrop`, which pastes paths backslash-escaped without a trailing space.
  Grove registers a format target (`DataDrop`, including `FileList`) on the pane's outer frame to catch the drop first;
  `ShellFiles` pastes single-quoted paths, the same format as dragging rows from the file tree (`app.PastePaths`). A
  split pane whose shell has exited registers `ExitedDrop`, which accepts only files (opened by the window's rules);
  without it, files from Finder would land in the view's own handler and be written into a terminal with no shell, with
  nothing to show for it.
- In a real window, a file tree row has to be clicked to select it before dragging (pressing and dragging an unselected row is drag selection). Synthesize drags with CGEvent: press → several drags → release (a small Swift program is enough;
  coordinates are pt from the window's top-left corner, and before each event confirm the frontmost process is Grove); pause 1 second between two actions so they aren't taken as a double click.
- A grayed-out button explains why in its tooltip with `withWhy` (`app.CommitWhy`). `Disabled(true)` still shows the
  tooltip and keeps the click, but also takes the button out of the Tab order, so the commit button and `iconAction`
  stay enabled, are drawn with `toolOff` and ignore the click. A button without an `OnClick` passes the press on to a
  clickable parent (a Git sidebar section header collapses / expands on click): a gray one keeps its handler and does
  nothing in it (`syncButton`).

## Keyboard and shortcuts

- Every key goes first to the focused element's `OnKey` (the terminal, a list, an editor), then outward through the
  elements around it, then to `OverlayShortcut` and Escape's closing of the layer on top, and only then to window
  shortcuts (`wui.Shortcut`). So an element that takes a key hides the shortcut: a focused terminal takes every key
  without ⌘, and a letter typed with ⌥ in a text field or an editor is left to the text (∆, Ω) and never reaches
  `wui.Shortcut`. The window's root therefore runs ⌥ shortcuts itself from its `OnKey` (`altKeys` in `ui/view.go`),
  which hears what the focused element didn't take.
- Modifier keys pressed alone, Caps Lock, F13 and other unnamed keys are also delivered to `OnKey` / `ObserveInput`,
  with both `Key` and `Physical` set to `KeyUnknown` and only `Code` (`CodeShiftLeft` etc.) filled in. Code that picks
  keys with a `switch` is unaffected; places that react to "any key pressed" (the key-recording card) must filter these
  out first with `unnamedKey` from `ui/keybind.go`, or when you press ⌘K the ⌘ that arrives first marks the recording
  card "This key can't be used". In the Tester, simulate a lone modifier press with `CodeDown(mods, wui.CodeSuperLeft)`.
- Menu shortcuts receive keys before the editor (mygo doesn't override performKeyEquivalent on darwin): with the editor
  focused, ⌘K still opens the `>git ` palette, and none of the editor's ⌘K chords (⌘K ⌘0 etc.) reach the editor. Only
  where there is no menu bar (tests) does the editor get keys first, so ⌘K chords working in tests doesn't mean they
  work in a real window.
- Window shortcuts in the menu bar override the editor's own binding for the same key: ⇧⌘G (Find Previous) goes to the
  Git sidebar, ⇧⌘H (Replace) goes to the search page's replace (replace within the current file is ⌥⌘F), and ⇧⌘\ goes to
  `view.openInOtherGroup` (the editor's `MoveToBracket` still has ⌃M). `TestShortcutConflicts` only knows the commands
  in the registry, not the editor's own keys, so before adding a window-level shortcut check the keymap in mygo's
  `ui/editor` (which ged follows), and for any binding that gets overridden, change `docs/shortcuts.md` to the remaining
  key.
- The same key can be different commands on different tabs (⌥⌘F: full-file diff on a Diff tab, replace on a file tab).
  Keys and menu items both go through `a.RunKey(mods, key)`, which finds the first currently runnable command in
  registration order; don't `Exec` a specific id directly from a menu item or a shortcut.
- Menu shortcuts take keys before the terminal. For a key that is both a window shortcut and needed by the terminal (⌘W,
  ⌘K), the only way is to add a command with `Context: Terminal` to the registry, ordered before the global one, so
  `RunKey` handles the terminal command first. Keys that only make sense in the terminal (⌘D, ⇧⌘[) shouldn't be
  registered as window shortcuts; handle them in the terminal's `Options.OnKey`.
- Shortcut conflicts are computed per dispatch domain (`keyDomain` / `clash` in `app/keybind.go`): the window (global, Diff tab, editor), the terminal, the file tree, the commit box and the search results are each a dispatch domain,
  and the same key being a different command in two of them isn't a conflict; within the window it's a conflict only if the contexts are the same or one of them is global. A new place that handles its own keys (a list, a text field) needs its own `Context` and an entry in `keyDomain`.
- In this app ⌘1–9 jump to the nth repository's section in the Git sidebar (`TestJumpRepo`), not to the nth tab. Tests
  switch tabs with `a.Ed().SelectDoc(i)`.
- In a real window ⌘C / ⌘V / ⌘X / ⌘A / ⌘Z arrive from the menu bar's Edit menu, not as key presses: the focused element
  gets an `InputCommand` (`copy` / `paste` / `selectAll`), and only when it isn't an editor does mygo turn the command
  back into the key for `OnKey` and shortcuts.
  - The Edit menu's item is enabled only when the focused element takes the command or a *shortcut* is registered for
    its key; a key handled in `OnKey` alone leaves the item gray.
  - `tt.Command("copy")` tests this path; `tt.Key(Cmd, KeyC)` tests the key press, which only matters in tests.
  - Keys that have a menu bar item (⌘D is the terminal's "Split Right") are received by the menu and dispatched by
    `RunKey`; `RunKey` also considers commands with `Context: FileTree` and a `Run` (when `a.Tree().TreeHasFocus()`).
- An ⌥ shortcut in the editor may type an extra character: a key that `OnKey` of a `TextClient` took still brings its
  text (⇧⌥F is "Ï") to `InsertText`. ged drops that one insert, and clears the flag in a `Post`, or a candidate picked
  later with the mouse would be lost (`dropText` in `ged/mount.go`). For ⌥-only keys in the editor, mark the command
  `Local` (not registered on the window) and take the key in `docKeys` (`ui/merge.go`). The Tester doesn't send that
  text on its own; simulate it in tests with a following `tt.Type("Ï")`.
- A box that must tell ⏎ from ⇧⏎ uses `OnTextKey` and its `k.Mods`, which is from that key press. A box that grows from
  one line to several is two elements: `growField` (`ui/search.go`) swaps `SearchField` for `TextArea` and carries the
  focus and the caret over.
- A text field's `OnSubmit` also runs for the ⏎ that a held key repeats. Fields that a ⏎ in a menu or the palette opens
  (dialogs, the palette's own next step, inline renames) go through `skipHeldReturn` (`ui/widgets.go`; `dlgInput` does
  it), or holding that ⏎ a moment too long submits them too. The dialogs' buttons and `Enter` check for repeats
  themselves (`ui/dialogframe.go`).
- An element has only one `OnTextKey`; a handler set later replaces the earlier one. `growField` distinguishes ⏎ / ⇧⏎ /
  ⌥⏎ all in one handler per box. Don't attach another one to the same box elsewhere.
- Window-level Esc (zen mode, `ZenEsc`) only gets the presses nobody else uses: the editor clearing its selection, the
  find bar and dialogs all get Esc first. Don't handle Esc in an `OnKey` near the root's focus chain, which would come
  before the layers.
- After clicking a toolbar button, keyboard focus moves to the button (a plain clickable `Box` doesn't take it), so the
  next `=` `-` `0` lands on the button and the canvas never sees it. The image toolbar gives the focus back after each
  click (`focus` of `imgCanvas`). The same goes for any other place where "keys should follow a button click";
  `KeepFocus()` on the bar does it when nothing in it needs the keyboard.
- `menuSignature` must include the keymap's `rev` and `recording` (`app/menu.go`): the menu bar is rebuilt only when the
  signature changes. If changed shortcuts (`Keymap.apply` increments `rev`) or active key recording (the menu bar shows
  no keys while recording) aren't part of the signature, the menu keeps showing the old shortcuts.
- Read keys from the registry, don't hard-code them: context menu items use `shortcut(it, id)`, keys an element handles itself use `onKey` / `app.KeyOf(id)` (`ui/keybind.go`), and keys in help text use `app.Find(id).Keys()`.
  With hard-coded `wui.Modifiers` + key, once the user rebinds a key the menu labels no longer match the shortcut that actually responds. After changing commands run `go test -run TestShortcutDoc ./internal/app/ -update`.
- Don't hard-code keys in tooltip text either (`app/commands.go`):
  - For keys in parentheses at the end of a sentence use `app.Tip(text, id)` (no parentheses when there's no key; full-width parentheses in Chinese, half-width in English).
  - For keys mid-sentence use `app.KeyHint(id, sentence with key, sentence without key, args…)`, writing both as complete literals (the i18n catalog only collects literals); the keyless sentence names the command instead, never leaving an empty pair of parentheses.
  - To list the keys of several commands use `app.KeyList`. `KeyText` panics on an id that doesn't exist, so a mistyped id fails the tests.
  - Leave as literals: text that names only modifiers ("⌥-click", "⇧Return"), keys that lists and text fields handle themselves, and the editor's own undo.
- Changing a global shortcut means also updating: the places in tests that press that key (e.g. `ui/terms_test.go`), keys missing from `keyNames` (⌃⇧` needs `KeyBackquote`),
  `docs/shortcuts.md` (`TestShortcutDoc -update`), and the keys written in README.md / README.zh-CN.md. Search for every reference before making the change.

## Editor

- ged receives text as a `TextClient` (`ged/mount.go`: `InsertText`, `Compose`, `Command`, `TextInputState`), which
  engages the input method while it is focused. `Compose`'s caret is a rune index, and empty text means composition
  ended; the Edit menu's (`RoleEditMenu`) cut, paste, undo and redo arrive as `Command`. Keys that ged takes in view
  mode (J, space) must be let through while editing, or typing them does nothing.
- Every `editor.Buffer.Edit` is one undo step: mygo's logic for merging consecutive typing into one step (`editTyping`) isn't exported, and only its own editor view can use it.
  ged records how many `Edit`s each group merged and calls `Undo` that many times on undo (`ged/edit.go`); if the buffer was changed elsewhere (version mismatch) it stops undoing by group.
- A focused mygo `editor.View` keeps drawing: it schedules a frame every 500 ms to blink the caret, with no switch to
  turn it off, and frame memory is only released after 2 seconds without new frames, so it costs an extra 100–200 MB and
  continuous CPU. This is one reason every text tab and Diff is drawn by ged (whose caret doesn't blink); don't bring
  `editor.View` back.
- `Buffer.Modified()`, whenever the current text and the saved text aren't the same rope (edited, even if undone back to
  identical), compares the whole of both, which takes time for big files. Anything that asks on every beat (tab dot,
  status bar, menus) goes through `Doc.Modified`, which caches by buffer pointer, `Version()` and save count.
  `Buffer.MarkSaved()` doesn't change `Version()`, so Grove calls it only through `Doc.markSaved` (which also
  invalidates the cache); never call `d.Buf.MarkSaved()` directly.
- Problems reported by checks go only through `Doc.SetDiagnostics` (`app/problems/problems.go`), which ged draws as
  squiggles (`Style.Squiggles`) and hover text; no dots are drawn in the gutter. Conflict blocks are colored by ged's
  `Style.LineFill`, recomputed on every beat from `Doc.ConflictBlocks` (cached by `Buf.Version()`), so they never point
  at stale lines.
- The version in `SetDiagnostics(version, ds)` is the text version ds was computed against; the editor moves the positions to the present along the edit history after that version. If the buffer doesn't have that history (reloaded, version mismatch) it sets nothing and reports no error.
  So (`SyncProblems`): first clear with `SetDiagnostics(cur, nil)`, then set with the recorded version; if `Diagnostics()` is still empty afterwards, recompute against the current text and set with the current version.
  Positions are computed against the text and version at the moment the command ran (`snapOf` takes the snapshot on save / manual check), not against the current text when the result comes back.
- Extra keys for a text tab go through ged's `Style.Keys` (`docKeys`, chained with `mergeKeys` / `searchDocKeys`), which
  sees keys, text and presses before ged handles them. Returning true consumes the key event (⌃⌥1 doesn't also insert a
  character); handle only `InputKeyDown`, and compare keys against the command registry with `keyIs` (which falls back
  to `Physical` when `Key` is `KeyUnknown`). These local commands (`Run` is nil) aren't window shortcuts and don't
  appear in the palette. In the Tester `tt.Key(wui.Ctrl|wui.Alt, wui.Key2)` reaches them; whether an input method
  swallows ⌃⌥ keys in a real window needs manual testing.
- `editor.NewBuffer` can be built in the background: it only builds the rope and doesn't touch the UI, and `Buffer`
  methods are safe to call from any goroutine. Buffers for big files are built in `ReadFile`, and the main thread just
  swaps the pointer. When ged is given another buffer (`SetBuffer`), selections, folds, find and scroll start over; save
  what should survive (caret, `ScrollY`) first and restore it after the swap (`docs.setText`).
- `Buffer.Reset` records the entire old text in the undo log (mygo keeps 256 entries), so every reload of a several-MB file keeps another copy of the old text. Big-file reloads don't use Reset; they swap in a new buffer built in the background.
- ged's single-pane editor doesn't reserve a block of height between two lines for the caller to draw in, so the change peek card (`ui/peek.go`) is layered over the code, covering a few lines below the hunk,
  rather than inserted between lines as in VS Code.
- Don't go back to mygo's `editor.DiffView`: its background of changed lines never reaches VS Code's intensity, and its
  fold bar doesn't say where the gap starts, so it can't show the enclosing function. ged's fold rows carry `Old` / `N`,
  and `ged.ChangeAfter` gives the first changed line after a fold; don't look up the enclosing function from the first
  visible line after a gap: that is often the previous function's `}`. Replacing the Diff editor with a WebView (Monaco,
  CodeMirror) is not an option either: one WKWebView with its WebContent and GPU processes takes 200–300 MB (see
  `render.IdleClose`), over the memory limit.
- `Buffer` records each line's own line ending, and `Modified` compares line endings too; `SetLineEnding` doesn't bump
  the content version, so anything caching `Modified` by version (`textModified` in `docs/docs.go`) must invalidate the
  cache itself when the line ending changes.
- `Loading` isn't set on reload: reloading a tab that already has a buffer doesn't clear it. In tests, wait for a reload by checking the content (`strings.HasSuffix(d.Buf.String(), …)`) or `Gen`, not `!d.Loading`.
- `unsafe.String` is only for byte data the caller owns exclusively: `textenc.DecodeWith(data, …, owned=true, …)` borrows the UTF-8 `data` as a string without copying, and the caller must never modify `data` afterwards
  (fine for what `ReadFile` read or what `git.Blob` returned). For bytes passed in by others use `Decode` (which copies); `TestSameBaseHash` checks this convention.
- Editor commands in the command palette must check `Enabled` themselves inside `Run` (`inEditorChecked`), not rely on
  the palette's disabled state alone; `Exec`, custom shortcuts and menus all go through `Run`. Read-only tabs got edited
  this way once; ged and `Doc.Exec` check it now, but the rule stays.
- Editor commands that process the whole text compute on the main thread: Fold All / Fold Level N / Fold Recursively
  compute every fold range, and Select All Occurrences and splitting into one cursor per line scan the entire document.
  On a 64 MB file Fold All hadn't finished after five minutes and splitting cursors took 18.7 s, so the command table
  marks these `whole`, disabled above `MaxWholeTextBytes` (1 MB). Before adding a command to the table, try it once on a
  64 MB file.
- The blame column lies over a box that only reserves its width, and places its rows from what ged reports after it has
  placed its own lines (`placed` in `ui/gedfile.go`, which sets the tab's `geom` signal): a scroll position read while
  building is stale, because ged still scrolls by itself afterwards.
- Outline names kept long-term need `strings.Clone` (`app/langclient/symindex.go`): `Name` / `Detail` found by per-line regexes are substrings of the whole document, and storing them in the index without copying keeps the entire file's text in memory.
  The index detects file list changes by the slice identity of `files.Tree.Paths` (`samePaths`): `Paths` is only ever replaced wholesale; don't `append` to or modify it in place.
- Mirror tabs share one `*docs.Document` (`app/mirror.go`, `docs.Mirror`): put state that belongs to the file (anything read from disk or derived from the text) on `Document`, and state that belongs to one tab (caret, scroll, folds, find, preview) on `Doc`.
  A field put on the wrong side either silently diverges between mirrors or leaks one tab's view into the other. Caches derived from the text key on the buffer pointer and version, not a flag, because a reload swaps `Buf` under every mirror at once. The unsaved count, the quit list and watcher reloads only consider the original (`Copy == 0`); don't count twice.
- File tabs write to disk only via `WriteDoc` → `diskWrite` (`app/localhist.go`): Save, Save All, save on quit, auto save, save after formatting and Convert to UTF-8 all go through it,
  and local history (recording "On disk before save" before writing and "Save" after) and reloading keybindings.json depend on it. When adding a new save entry point for file tabs, don't call `os.WriteFile` directly, or it bypasses local history;
  other disk writes in the app (rename / move, restore, `>restore`) call `LocalHist()` themselves to record.
- Saving the settings document doesn't write to disk: `docs.SettingsDoc` is an editable in-memory document, and `Save` / `WriteDoc` hand it to `applySettingsDoc`. When adding a save entry point, keep it out of the file write path (it has no `Abs`).
  When settings change elsewhere (the settings window, ⌘=, import), `syncSettingsDocs` in `SettingsChanged` replaces settings documents that haven't been edited and leaves edited ones alone.
- `Doc`'s edit model (`docs/model.go`) has no view: `Selections` / `GoTo` / `Select` / `Insert` work on the buffer alone, but `Doc.Exec` runs only Undo / Redo / Select All, and `VisibleLines` / `TopLine` / `ScrollTo` (`docs/edit.go`) return nothing or do nothing until ged has drawn the tab (`Doc.UsingEd`).
  Headless tests that need editor commands (multi-cursor, line commands, folding) draw the tab and go through ged (`ui/gedfile_test.go`).
- When testing ged's file editor the keyboard doesn't land on the editor by itself: after `OpenFile` call
  `a.Win().RequestFocus(app.FocusEditor)` and wait for `d.EditorView().Focused()` before typing (`openGedFile`).

## Terminal and termd

- The first line of `main` in `cmd/workbench` dispatches termd: `Grove termd <sock> <log>` is the terminal background process, and `if len(os.Args) > 1 && os.Args[1] == "termd"`
  must come before argument parsing, the single-instance lock, font loading and opening windows. Don't put anything in front of it: the background process must not open windows or grab the single-instance lock.
- The terminal's `Options.OpenLink` is called on the main thread outside the terminal lock, so it may call `Terminal.Dir()`; when it returns false, URLs go to the system browser and paths do nothing.
- The terminal's cursor blink (`terminal.Options.NoBlink`) is fixed at `terminal.New` and can't be changed while running (only font, theme, copy on select and minimum contrast can), so the "Cursor blink" setting only applies to new terminals.
- mygo's terminal doesn't expose the shell's process ID, and on macOS `ps -E` can't see other processes' environments. The only way to get the PID is to find the app's child processes and claim them in launch order;
  when closing a pane that hasn't claimed one yet, wait for `Term.Done()` (up to 300 ms), or its shell may be claimed by the next split pane.
- While a just-started shell hasn't claimed its PID, `TermPane.Job()` is `"?"` (treated as "a command may be running"). Tests must wait for `Job() == ""` before switching workspaces or closing the terminal.
  In an empty workspace, an open bottom panel starts a shell in `~`, and switching workspaces then asks "Close terminals?": UI tests of the empty workspace call `termState(t, false)` before `newUI` (the first frame decides whether to start a shell).
- The terminal's `Text()` strips trailing spaces from each line: when waiting for a prompt don't wait for `"$ "`; wait for something without trailing space, like `"\nname $"`.
- A pane attached to termd (`ResizeByConn`) calls `Term.Resize` only when it receives `resized`: resizing just sends the new size to termd (`Conn.ResizePixels`), and the screen is laid out at the size termd reports back.
  If the local side calls `Resize` first, the next mirror frame is still laid out at termd's old size and lines come out garbled. `attachPane` sets `conn.OnResized = term.Resize`; don't call it anywhere else.
- Mirror frames don't carry OSC 7: a `terminal.Mirror` frame contains only the screen and scrollback, termd sends the directory reported by the shell separately (`OnDir`), and the window's `Term.Dir()` is empty for background panes.
  To get the directory use `shellDir()` (`Term.Dir()` first, then `rdir` sent by termd); for a shell that never reported one, termd reads the cwd by PID.
- Don't `ClearScreen` locally in a background pane: ⌘K is handed to termd to clear (`conn.Clear`, which `OnClear` also routes to); a local clear gets drawn back by the next mirror frame. In full-screen programs termd replies `N` (don't clear).
- An instance with `WORKBENCH_STATE` set has its own termd: the socket follows the state directory (`termd.SockPath(StateDir)`), so it never attaches to the sessions of the Grove you use every day.
  When done, `kill -TERM` only your own termd (`pgrep -f '<your own .app>/Contents/MacOS/Grove termd'`); don't kill any other.
  The socket is 0600 and the protocol is unauthenticated: any process that can connect to the socket can send input to the shells, so never put it in a directory others can read.
- Restoring the previous output must happen before the shell's first output (`app/termhist.go`): the sequence from `Terminal.History()` ends with the cursor on the line below it, and `startLocal` `Feed`s it right after creating the terminal.
  Too late (the shell has read its rc files and printed the prompt) and it lands on top of the prompt or between two lines. Split panes attached to termd don't restore this output, because mirror frames carry their own scrollback; if the connection fails and falls back to local, it is still restored.
- Exited sessions in termd are managed from both ends: on the termd side, a session whose shell exited and that no window is attached to is removed after `Server.Linger` (reattaching cancels that; the `session.linger` generation won't match);
  on the window side, closing the window or switching workspaces `Kill`s exited panes directly (panes taken over by another window, `lost`, are only disconnected), and `sessionTerms` records only sessions that haven't exited.
  When changing one side, check the other: rely only on termd and the next window may first connect to a session about to be removed; rely only on the window and sessions left behind by a crashed window are never cleaned up.
- Don't rely on the bell alone to learn that an agent is waiting: Claude Code (2.1.322) picks its notification channel by `TERM_PROGRAM` and prints nothing in a terminal it doesn't know, Grove included. `AgentWaiting` therefore also counts an agent that worked and then went quiet.
- The terminal's search runs a piece at a time as frames are drawn, and tells nobody else how far it has got: the count
  in the find bar comes only through `Options.OnSearch` (`app/terminals.go`), which has to pass the news on
  (`a.W.Update`), or the bar shows the numbers of a moment ago.

## Windows, tabs and lifecycle

- The focus inside a window stays where it is when another app comes to the front, and the window keeps drawing frames. "The user is looking at this" needs `Window.IsFocused()` as well (`TermMod.inFront`).
- `Notification.Show` blocks until the system has the notification, and the first one waits for the user to answer macOS's permission prompt: call it only in the background. It may return nil although the user just chose not to allow
  notifications (macOS 27.2 accepts the request and shows nothing), so `ErrNotificationsDenied` is a hint, not a reliable check. Permission belongs to the bundle id: a test instance started with `WORKBENCH_STATE` asks, and gets the answer, for the Grove you use every day.
- `mygo.Dialog.Open` blocks; run it in a goroutine and send the result back to the main thread via `update`. Each call can pick either files or folders, not both, which is why "Open Folder…" and "Open Workspace File…" are two items.
- `Ask` can show only one confirmation at a time: when several things need confirming at once, combine them into one question (several repositories not in the list, in `OpenArgs`); don't call `Ask` back to back, or the later one replaces the earlier one.
- Document fields a background goroutine needs (`Abs`, `Rel`, `Root`, `Change`…) are copied to local variables before `go func`: a rename (`Doc.Moved`) changes them on the main thread,
  and reading `d.Abs` directly in the goroutine triggers a `-race` data race report.
- A `Run` in the `Commands` registry that references a function which uses `Commands` causes an initialization cycle; fill those in `init()`.
- Switching workspaces swaps `a.Ws` (`switchTo`); `a.W` stays:
  - Background goroutines, `time.AfterFunc` and terminal callbacks (`OnTitle` / `OnExit`…) still don't read `App`: take `up := a.W.Update` / `up, win := a.W.Update, a.W.Win`
    on the main thread and pass them in, then `core.Spawn(func() { …; up(func() { … }) })` (or `core.Go`). Timers in `cmd/workbench` use `win.Update`. Menu Clicks and key callbacks already run on the main thread.
  - New per-window fields go into `Window`; fields in `Workspace` start fresh. A timer or callback that holds a pointer into the old `Workspace` (a `debounce`) keeps seeing the old one,
    so stop it in `Close`; one that reads through `a` sees the new one, so it needs a liveness check: capture `ws := wsScope(a)` and check `ws.Alive()` (the old `Workspace`'s ctx is cancelled in `Close`), plus `Doc.Gen.Is(gen)` for a document.
- Always save through `a.store()` (the registry's `Store`), never `workspace.SaveState` directly, or you overwrite other windows' sessions.
- Don't keep UI state in package-level variables: several windows take turns on the main thread, so package-level
  variables get changed by each in turn (e.g. with one window full screen and one not). Put it on the window (state only
  `ui` reads goes in `ui.winState`, reached with `winOf(win)`, e.g. `room`; the part tied to the current workspace
  through `wsOf(win, wsp)`), or on the tab's view state when it belongs to one tab (ui's `tabView`); only process-wide
  things (settings, language, theme) are global.
- The list a strip of tabs shows is read again on every beat (`readList`), so `GroupDocs` and `TermTabs` are free to
  change in place. Code that loops over `a.Ws.Editor.Docs` / `a.Term().TermTabs(r)` and closes or moves tabs on the way
  still iterates over `slices.Clone(…)`.
- With split editor groups, `a.Ws.Editor.Docs` holds only the tabs of the currently focused group; other groups' tabs
  are in `Group.docs`, and `swapTo` exchanges them when switching groups. Code that changes "the current tab" keeps
  using `a.Ws.Editor.Docs` / `a.Ws.Editor.Sel`; anything that needs all tabs (sessions, asking about unsaved changes
  before closing a window, finding an already open file, updating Diff tabs when Git status changes) uses
  `a.Ed().AllDocs()`, with `GroupOf` / `locate` to find which group. Tests inspect groups with `a.Ed().Groups()` +
  `a.Ed().GroupDocs(g)`.
- Which group has the keyboard with split groups: `groupCard` watches its card's `FocusWithin` and calls `FocusGroup`
  when it becomes true; don't set the current group from `FocusWithin` on every beat (right after the program switched
  groups, before the keyboard has moved, it would switch back). Programmatic group switches go through `toGroup`, which
  requests `FocusEditor`: that group's editor takes the keyboard on the next beat, and when its content doesn't take any
  (a preview, an image) the card itself does, so the keyboard at least leaves the old group.
- A `FocusEditor` request means "give the keyboard to the current tab of the group that has the keyboard", and it keeps
  waiting while that tab is still loading (`Loading`), for at most `focusTTL`. There is only one pending request, so a
  later `RequestFocus(app.FocusFiles)` replaces it; but a group switch made with `toGroup` files a new `FocusEditor`
  request. If a test ⌥-clicks to open a file and, before it finishes loading, switches groups programmatically and then
  gives the file tree the keyboard, check which request is the last one. In tests, switch groups before giving the file
  tree the keyboard: first wait for that file's `Buf != nil`, or do what a user would and click that group's editor
  (`mustClick(t, tt, "编辑 x")`).
- `SplitNode` trees change in place (`Cut` is `*n = *sibling`): a binding that compares node pointers sees no change.
  `drawSplitNode` keys each node on its contents (`splitShape`), and takes the two children from that key, not from the
  node, which may have changed by then.
- A session's `Tabs` are stored in tree order (top-left to bottom-right, left to right within a group), not opening order; `Layout` leaves record indices into this order.
- Tabs in a session that aren't files must also write an absolute `path`: `State.clamp` deletes tabs whose `path` isn't absolute, which shifts every later `active` and `layout` index.
  Diff / historical version tabs write the repository root as `path`; `restoreTabs` sees a directory, skips it and leaves an empty slot so the indices still line up. Any new kind added later should do the same.
- Read-only generated tabs (search editor, replace preview) aren't saved in sessions and aren't in ⇧⌘T: `sessionTab` is an allowlist, so new Kinds aren't recorded by default; `closed` in `RemoveDoc` is a denylist, so new Kinds must be added to it explicitly.
  Content generated in the background checks `d.Gen.Is(gen)` before going back to the main thread (the tab may have been rewritten or closed), and closing a tab cancels its running search with `searchSrcOf(d).stop()`.
- mygo has one menu bar for the whole app (`mygo.App.SetMenu`): with several windows, only the frontmost `App` rebuilds it in `SyncMenu` (`Windows.Focus` clears `menuSig`), and the other windows never touch it.
  A menu item's `Click(item, win)` goes to `a.target(win)` (the workbench window in front at click time); don't use the `a` that built the menu directly inside Click.
  The Tester has no menu bar (`HasMenu` is false), so this can only be tested by `TestWindowsRouting` calling Click directly.
- Quit confirmation belongs in `OnBeforeQuit`: mygo sends `OnBeforeQuit` first, then closes windows one by one, stopping at whichever window's `OnClose` blocks it, but windows already closed don't come back.
  So everything that needs asking on ⌘Q lives in `Windows.RequestQuit`: block the quit, ask one by one, then `Quit()` itself when done (`ending` set to true lets this one through); another ⌘Q while asking (`quitting` is not nil)
  only brings the window being confirmed to the front. There is no `OnWindowAllClosed`; `Windows.Closed` quits by itself when the last window closes.
- `Window.OnReadyToShow` fires only once (when the window finishes its first frame); handlers registered after that never fire. The restore queue advances on it: in main's `NewWindow` hook, register
  `win.OnReadyToShow(func() { wins.Ready(a) })` right away. A window closed before finishing its first frame never gets it, so `Windows.Closed` calls `Ready` on its behalf. Tests have no real windows and call `w.Ready(a)` directly.
- The `Process.RestoreGap` timer must go back to the main thread: `time.AfterFunc` runs on another goroutine, so when it fires it only does `mygo.RunOnMain(fn)`, and `fn` (`Windows.next`) reads and writes the registry on the main thread.
  `Windows.Later` is this hook; tests replace it with a stub that records the call to run it manually.
- `mygo.App.SetWindowStateStore` must be called before Run: mygo reads the window position once when it creates the first window with a `StateKey` (that's the only read); setting it later only changes where it writes.
  So main decides `stateDir` (`WORKBENCH_STATE` or PathUserData) and sets `app.WindowStates` before `WhenReady`; `App.Path` is usable before Run.
- `mygo.App.Path` creates an empty directory the first time it's called, so `migrateDirs` (`cmd/workbench/migrate.go`, which renames the old Workbench state and log directories to Grove) must run before it.
  Nothing is moved when the executable name isn't Grove (`go run`). `WORKBENCH_STATE` skips only the state folder and
  `WORKBENCH_LOGS` only the log folder: a run with just one of them still creates the other real folder, and skipping its
  migration then would leave the old one behind for good. Migration is tried only in a test's temporary HOME (`TestMigrateDirs` sets `HOME`),
  never against the real `~/Library/Application Support/`. For why `cmd/workbench` isn't renamed, see `AGENTS.md`.

## Git

- On Windows, Grove.exe is a GUI program without a console, so every console program it starts (`git`, language servers) gets a console window of its own unless told otherwise: opening a workspace flashed dozens of them.
  Commands go through `shellrun.SetProcGroup`, or call `shellrun.HideConsole` when they don't need a process group; `TestNoConsoleWindow` fails on an `exec.Command` that does neither.
- `git.Run` can return output together with an error. Check `err` to decide whether it failed; don't judge by whether the output is empty.
- Resolve symlinks when comparing paths: `git worktree list`, `git rev-parse --show-toplevel` and `AddRepoDir` return real paths (the `/var/…` of `t.TempDir()` comes back as `/private/var/…`),
  while paths stored in the workspace or built by hand may not be. To decide "already open", nesting inside a repo, where a branch is checked out, or whether a submodule has been added, always use `git.SamePath` / `git.Under`, never `==` or `strings.HasPrefix`.
- `git log --follow` combined with `--grep` / `--author` drops the commits before a rename: when searching a file's history, read the whole range (`git.MaxFollowSearch`) and filter in Go.
- `git log --follow --skip=N` skips N commits it *walked*, including the ones that don't touch the file, so the second page repeats commits of the first. Read from the top with `-n` and slice (`git.Log`).
- `git log --skip=N` costs a walk over everything before N, plus a full walk for `--date-order`: list the hashes once and read the pages by hash (`git.LogNext`).
- The commit graph needs `git log --date-order`: the default chronological order puts a parent before its child when commit times are out of order (rebases, a skewed clock), and since `internal/graph` only computes forward, the lines break.
  `--date-order` guarantees every parent comes after all its children while other commits stay sorted by time; on a 5-repo workspace, reading 200 commits costs an extra 0.02–0.05 s.
  With a search term, or when viewing a file's history, only some commits are read, so no graph is computed (`History.Graph` stays empty).
- When lanes merge, `graph.Lanes.Next` goes back and modifies the `Row.Edges` it returned last time (same backing array): `History.Graph` appends the returned Row directly. Don't copy or sort Edges before passing in the next commit,
  or the previous row loses its curved lines. When paging, keep feeding commits into the same `Lanes` object (`TestPaging` checks that paged results match processing everything at once).
- `graph.Lanes.Reserve` only has an effect before the first `Next` (it does nothing once `active` is non-empty); don't Reserve again on every page when paging. `History.next.lanes` is reset to its zero value in `reset` and immediately Reserved;
  the HEAD hash must be read by the background job's own `rev-parse`, not taken from `Extra.Head` (status and history are re-read concurrently, so it may be stale).
- Clicking a commit that is already expanded does not collapse it (`OnHistSelected` only expands): to collapse in a test, click a different row.
- The watcher must let `.git/worktrees/<name>` through: each linked worktree's `HEAD`, `index` and `locked` live in that directory. Without it, an external `worktree add / remove` or a branch switch inside a worktree
  never reaches the main repository as a change notification (`TestWatchWorktreeAdded`). Anything one level deeper (`logs/` and so on) is still ignored,
  except `reftable/`, where such repositories keep their refs.
- Paths after `--` are pathspecs, not file names: `[id]` also matches `i`, and a leading `:` is magic. Give git a file's path with `--literal-pathspecs` (`onPaths` in `app`; `TestGlobCharsInPaths`, `TestLogPathLiteral`).
  The index version of a file is `:0:path` (`indexSpec`): in `:path`, a name starting with `1:` reads as a conflict stage.
- git treats ignored files as expendable: `git switch`, `git merge` and `git reset --hard` replace an ignored `.env` without a word when the target has one.
  Switching passes `--no-overwrite-ignore` (`switchArgs`, `TestSwitchKeepsIgnored`), a hard reset names the files in its question (`TestHardResetOverUntracked`); `git merge` only honours the flag for fast-forwards,
  so merging, rebasing, cherry-picking and reverting look for such files first (`keepsIgnored`, `TestMergeKeepsIgnored`). `git pull` fetches and merges in one go, with no moment to look, so Grove runs the two halves itself (`pullOp`, `git.AfterFetch`, `TestPullKeepsIgnored`).
- The user's git config changes what `git log` prints: `log.showSignature` puts lines before the hash, `i18n.logOutputEncoding` changes the encoding. `git.Run` overrides them (`readConfig`); add to that list when parsing something new.
- `git worktree prune --dry-run -v` writes what it would prune to stderr: `git.Run` only takes stdout, which is empty, so `PruneList` uses `RunOp` (combined output).
  Always pass `--porcelain -z` to `worktree list` (paths can contain spaces and newlines), and skip unknown keys when parsing (future git versions will add more).
- Don't run commands unconditionally when reading worktrees: for a regular repository, first check whether `<common dir>/worktrees` exists (`Extra.CommonDir`); if it doesn't, there are no worktrees. Change counts and ahead / behind are only computed while the Worktrees block is expanded
  (a repository with 45 linked worktrees means 90 git commands, about 1 s).
- When a conflict is resolved to exactly what HEAD has, nothing is staged after `git add`: tests must not assume Staged == 1 (only taking "theirs" gives you that). When a merge is stopped halfway and every conflict has been marked resolved,
  `Repo.MergeReady()` keeps the commit box able to commit (git allows such merge commits); cherry-pick and rebase cannot.
- Git write commands that can stop (merge, rebase, cherry-pick, revert, `rebase --continue` / `--skip`) don't necessarily fail when they exit non-zero: finishing one step and stopping at the next conflict exits with 1.
  - The banner's continue / skip goes through `app.runStep` (with its own `Op.done`); `CONFLICT (` in the output means "stopped at the next conflict". Don't use `RunOpThen`'s then — it doesn't run on non-zero exit.
  - Starting such an operation goes through `stopOp` (`app/gitdaily.go`): if the output contains `CONFLICT (`, or the repository is still in an ongoing operation (cherry-picking an empty commit), hand it to the conflict banner with a one-line notice instead of the default failure dialog.
  - "Already in HEAD" (`inHead`) only walks parents through the history the right panel has loaded; anything not loaded counts as not in HEAD.
  - In git 2.54, cherry-pick / revert sequences leave no `sequencer/done`, only `sequencer/todo` (whose first line is the stopped commit), so the banner only says how many more are queued.
  - `git merge --skip` does not exist; `cherry-pick --continue` fails when the resolution is empty ("is now empty"), and `rebase --continue` silently drops an empty commit.
- `git rebase -i` returns 0 when it stops at an edit: `err == nil` in `o.done` after an interactive rebase does not mean the rebase is over. Check `git.ReadOngoing(gitDir) == git.Rebasing` first (on conflicts it exits non-zero; check this first anyway).
  - Commands on `exec` lines in the todo go through `sh`, so wrap paths with `shellQuote` (single quotes; an embedded single quote is written as "close quote, `\'`, reopen quote").
  - `GIT_SEQUENCE_EDITOR` is passed to that one command only, through `Op.env` / `git.RunOpKeep` (appended after the default environment; a later value with the same name overrides the default). Never set it in the process environment.
  - The todo and message files can't be deleted while the rebase is stopped (later exec lines still read them). Delete them only when the rebase ends (`followRebase` sees `Ongoing` leave `Rebasing`, then confirms once more with `ReadOngoing`).
- Renames / copies in `--numstat -z` are not in one segment: a normal entry is `added\tdeleted\tpath\0`; for a rename
  the path field is empty and is followed by two more segments, `oldpath\0newpath\0`. Binary files show `-` / `-` for
  added / deleted. `parseDiffTree` (`git/difftree.go`) reads `--raw` and `--numstat` from one command: first a status entry
  per file, then a numstat entry per file. Don't split
  the whole output on `\t`, and don't assume one entry per segment.
- Untracked files from `stash -u` live in the stash's third parent: comparing the stash commit itself (the working tree) with `^1` (HEAD at stash time) gives the changed files, but untracked ones aren't there.
  When `^3` exists, compare it with the empty tree (`diff-tree --root`); those files' `Change.Commit` is the hash of `^3` (the old side is empty when opening the Diff).
  Read the parents with `log -1 --format=%P`; don't build `stash@{n}^3` (a stash made without `-u` has no third parent and that errors).
- `git restore` does nothing to submodules: discarding a submodule entry (gitlink) is `git submodule update -- <path>` (check out the commit the parent repository records),
  and there is only something to discard when the checked-out commit changed (`Change.Sub` contains `C`). Changes or untracked files inside belong to the submodule itself; tell the user to handle them inside the submodule.
  The commit a submodule records is not in the parent repository, so `cat-file` / `show <commit>:<path>` can't read it: to tell whether something is a submodule, check for mode `160000` in `ls-tree -z <commit> -- <path>`.
- `git add -N` puts an empty entry in the index, so `git restore` on such a file empties it. Status shows it as `.A`, but also as the new name of an unstaged rename (`.R`, after a plain `mv`) or copy (`.C`, with `status.renames=copies`),
  and a repository added that way as a submodule (`.A S...`), which `git rm` refuses. `discardWayOf` (`app/ops.go`) tells them apart (`TestDiscardIntentToAdd`, `TestDiscardUnstagedRename`).
- Line-level staging always applies patches forward: unstaging / discarding doesn't use `git apply -R`; instead it writes a "change it back" patch against the new side and applies that forward (the pairing rules of `linesEdits` are in [architecture/staging.md](architecture/staging.md)).
  For a file ending in a newline, the Diff view shows one extra empty line at the end; selecting it doesn't count as a changed line.
- `git ls-files -s` prints tracked and untracked files differently: with `--others`, tracked files are `mode sha stage\tpath` and untracked files are just the path (git records nothing about them).
  Mode `120000` is a symlink; a link to a directory is also listed as a file. When reading the whole tree, don't `Lstat` each entry to detect links (50,000 files); call `Readlink` only on the much smaller `Links` + `Others` (`files.ReadLinks`).
- `git ls-files --others --ignored --exclude-standard --directory` lists an untracked directory containing only ignored files as `sub/` (the directory itself isn't ignored):
  `files.Tree.Done` treats everything ending in `/` as a wholly ignored directory, and expanding it reads the disk one level at a time with `ReadLazy`.
- Exit code 1 from `git check-ignore` means "none of them is ignored", not an error (`git.CheckIgnore`); `--no-index` makes tracked paths follow the rules too. It understands parent directories and `dir/` rules,
  so asking about the bare empty-directory path is enough; no need to append `/`. When it can't answer (not a repository, canceled), show none of the empty directories — better to show too few.
- Untracked directory rows don't go into `OpenDiffs` (`app/gitchosen.go`): a `Change.Dir` row is only a collapsed directory, and opening it shows a single explanatory line. Skip it in a multi-selection; to pick the files inside, expand it and select them.
- `Status.DirFiles` is filled in later in the background (`app/untracked.go`): after reading status, the same goroutine runs `git.ListUntrackedDirs` and waits at most 50 ms; if that's not enough, it posts the status first and fills in the listing when done.
  A directory not yet listed has no key in `DirFiles` (draw "Loading…"); don't treat "no key" as "the directory is empty". The same directory reuses the previous listing first (`keepDirs`).
- Git dialogs of the "one name + one or two fields" kind go into `app.RefDialog` (`app/gitrefs.go` + `ui/gitrefs.go`): for a new kind, add a `RefDlgKind` and give its title / description / button /
  command preview / `run` in `refDialog`. Duplicate names and characters git doesn't allow are checked by `refNameErr`; don't add another `Open` field. To split a remote branch name into remote and branch, use `splitRemote` (it matches existing remotes; don't `strings.Cut` at the first `/`).
  Push / delete tags with `TagRemote`.
- askpass (the dialog shown when a write command needs credentials):
  - The `GIT_ASKPASS` script for write commands execs `os.Executable()`, which in tests is the test binary. Test packages that run write commands (`RunOp` / clone) must branch into askpass mode in `TestMain`,
    with the three lines from `app/askpass_test.go`; otherwise, as soon as git asks for credentials, the whole test suite runs again and hangs.
  - The script and socket live in `os.TempDir()`, and their paths must be quoted: git starts askpass with `sh -c`, so a path with a space breaks it; macOS unix socket paths can't exceed 104 bytes.
    `~/Library/Application Support` violates both, so don't move them into the state directory; quote the exec path in the script with `shellQuote`.
  - Add the credential variables only to the write command's `cmd.Env`, never with `os.Setenv`: terminals (termd, in-process shells) inherit the app's environment, and git in the terminal would start popping the dialog too.
- git's English messages change between versions, even under `LC_ALL=C`: git 2.55 reworded what it prints when `--autostash` can't put the changes back, and the exit code is 0 either way. macOS ships an older git than
  Homebrew (and than the CI runners), so a match that works here can miss there. When there's no exit code or plumbing command to ask instead, check the string in git's source for the old and the new version, match both, and test both texts (`TestAutostashKept`).
- Wrap user-facing error explanations you write yourself in `humanErr`: `Fail` runs `git.Explain` over the raw error text, and a message of your own such as "A lock file was left behind after canceling" contains `index.lock`, so unwrapped it would be "explained" as something else.

## File tree and file system

- Temp directories live under `/var`, but `lsof` reports the resolved directory (`/private/var/folders/…`): `EvalSymlinks` both sides when comparing with the repository root.
- Copied-in directories (dragged from Finder) are copied recursively by our own code (`copyIn` / `copyDir` / `copyNode`: `Lstat`, links rewritten as-is with `Readlink` + `Symlink`, relative links stay relative). Don't switch back to `os.CopyFS`:
  it errors on symlinks, and it gives files 0o666 plus only the source's executable bits, dropping every other permission bit. Single-file copies (`copyIn`) keep permission bits as they are.
- Incremental file tree refreshes only modify the tree on the main thread (`app/treediff.go`):
  - The background `treeDiff.run` only reads the tree root captured at `startTreeDiff`; changes go back to the main thread in `applyTreeDiff` and then `Tree.Apply`. If `Gen` has changed by then (the whole tree was re-read or is being re-read), they are dropped in favor of the full read.
  - The background job touches nothing owned by the main thread: the snapshot's `Links` is a `maps.Clone` copy (`Apply` modifies `t.Links` on the main thread), and `Diff` must not call `filePaths()` (it writes each directory's path cache on the main thread).
  - `Tree.Paths` may only be replaced wholesale with a new slice; ⌘P / search may be holding the old one.
  - Deleting the last file in a directory makes `Tree.Apply` remove the directory too. To keep the now-empty directory, record it in `Extra` with `AddEmpty` before `Apply`.
  - To count `git ls-files` calls in tests, swap `a.W.Proc.LsFiles`. When a test replaces a file with a link, `os.Remove` it first: `os.WriteFile` onto a link writes to the file it points to.
- File names with accents may be stored decomposed on disk (`e` + U+0301), and `os.ReadDir` and FSEvents report them that way, while
  git on macOS reports them composed (`core.precomposeunicode`), and so do the file tree and tabs. Both open the same file, so nothing
  fails; comparing the names does. `files.Tree.Diff` matches them up, files it adds get the name git prints, a change in a folder spelled
  decomposed reads the whole tree, and paths coming from outside (terminal, Finder, arguments) go through `linkRepo` / `relOnDisk`.
- Ignored directory rows sort after regular directories and before files; follow this when writing expected orders in tests.
- Finding empty directories (`files.FindEmpty`): `find -empty` descends into submodules and nested repositories, and `-name .git -prune` alone isn't enough; empty directories inside nested repositories must be filtered out by repository path (`dropNested`),
  or they show up in the outer repository's file tree. Only leaf empty directories are listed (a parent with an empty subdirectory isn't empty); a directory containing only `.DS_Store` doesn't count as empty. Repositories above `files.MaxEmptyScan` (20,000 files) aren't scanned.
- The file tree header buttons are only built while the pointer is in the sidebar or the sidebar has keyboard focus. The
  Tester's pointer isn't in the sidebar by default, so before clicking "New File…", "Add Repository…" and the like, a
  test must `tt.Move` into the sidebar (or call `a.Win().RequestFocus(app.FocusFiles)`) and then `Frame()` twice
  (`Hovered` looks at the previous frame's pointer).
- Filtering:
  - Score against paths with their original case. `fuzzy` lowercases when comparing, but word starts (uppercase letters before lowercasing) need the original; don't `ToLower` before matching (`TreeSide` would lose its bonus).
  - Files at the repository root have `name` 0: the file tree uses `MatchPath` / `ScorePath` (which treat 0 as "the whole string is the name"); `Match` treats 0 as "no name" and is meant for the command palette.
  - Don't keep every match: with 50,000 files, typing `t` matches nearly all of them, and building a `Row` for each, recording matched characters and sorting costs several MB and tens of milliseconds. `Tree.Match` yields only path and score;
    the caller keeps the best in a 500-entry heap (`topHits`) and computes matched characters with `HitRow` only for the rows displayed. Scoring uses the non-allocating `ScorePath`.
- Outline: Go uses `go/parser.ParseFile`, which on syntax errors still returns the part of the AST it parsed (not nil); list it anyway rather than discarding it because `err != nil`.
  The outline is only computed when the sidebar is in outline mode or the command palette is in `@` mode (`Doc.Outline` reuses the last result while the buffer version is unchanged); don't compute it for every tab on every frame.

## Encoding and search

- `search.Match`'s `Len` only reaches the end of the line; `Span` is the whole match: for a multi-line regex (`a\nb`), `Len` is shorter than `Span`. Use `Len` for selecting and highlighting, and `Span` for replacing and checking the match is still in place;
  don't slice content with `Col + Len`.
- The GB18030 decoder accepts many double-byte combinations: Shift-JIS and EUC-KR files also "decode" as GB18030 (no replacement characters, just mojibake), so `pickCJK` can't rely on decoding success alone; it must also choose by character proportions.
  The thresholds are in `internal/textenc/textenc.go`, tuned on a corpus: samples are the first 64 KB; Shift-JIS looks at the share of full-width kana, EUC-KR at the share of Hangul and common syllables, Big5 at the share of second bytes falling in 40–7E,
  and BOM-less UTF-16 at one side having many NULs while the other has almost none. Conversely, Big5 codes that land in GB18030's user-defined area decode to replacement characters, so a Big5 file decoded as GB18030 is `Broken`.
  - Shift-JIS is counted by full-width kana only (`isKana` only accepts U+3040–U+30FF): half-width katakana (single bytes A1–DF) are lead bytes of double-byte sequences in GB18030, and decoding them that way doesn't yield kana either.
  - Run `TestDetectCJK` / `TestDetectCorpus` / `TestDetectUTF16NoBOM` before changing thresholds. Kanji-heavy Japanese and very short Big5 being detected as GB18030 is known; don't add rules for them that would misdetect Chinese.
  - Detection skips candidates that can't win: in `pickFrom(data, true)`, once GB18030 decodes, `cannotWin` looks only at bytes (`big5Low`; `kanaMost` / `hangulMost` are upper bounds on `share` when decoding succeeds)
    to know which candidates can't win and skips decoding them (10 KB of Chinese went from 99 µs to 34 µs). Run `TestPickSkip` and `TestKanaHangulMost` before changing thresholds, `score`, or the order of `cjk`.
- Not every GB18030 byte sequence round-trips: a lone 0x80 decodes to €, and € encodes back as A2 E3. So whether a GB18030 file is editable is decided in the background by `Encode`-ing it back and comparing byte by byte (`decode`'s `check`);
  files that differ are `Doc.Lossy` and read-only. In tests, use 0x80 to build a file that "can't be saved back as-is". `Encode` returning nil means the encoding can't represent some character; `write` reports an error and doesn't write.
- Whether a legacy encoding is editable is decided by `Lossy` / `Broken`, not by the encoding name (`Writable`): GB18030 / Big5 / Shift-JIS / EUC-KR / EUC-JP / Windows-1252 / ISO-8859-1 are editable if they round-trip;
  BOM-less UTF-16 stays read-only. To test the read-only bar, use a sample that doesn't round-trip (a lone 0x80 at the end); don't treat ordinary Big5 as read-only.
- `Settings` contains a map (`Formatters`), so compare two settings values in tests with `reflect.DeepEqual`, not `==`.
- Search works on decoded text, so coordinates are buffer coordinates:
  - `search.readText` first checks `utf8.Valid` (no extra allocation for UTF-8); only if that fails does it call `textenc.Sniff` (the same detection used when opening files). The decoded string is borrowed as a read-only `[]byte` via `unsafe` and dropped after searching;
    `Match.Enc` records the encoding. Unrecognized files are searched as raw bytes, with U+FFFD in the preview.
  - Replace: for open documents, `Plan` on `Buf.String()` → `Buf.Edit` (clean documents are encoded back with `d.Enc` and written to disk); for unopened files, replace only if `docs.Decode` says editable, then write back with `Encode` (nil reports "can't encode back to %s" and doesn't write).
  - If a tab's encoding was changed manually and differs from what search detected, `Plan`'s check fails and the result counts as stale. Details in "Search and replace" in [architecture/editor.md](architecture/editor.md).
- When results follow changes, only "files that changed" are replaced (`app/searchfollow.go`): don't re-run the whole search to follow the disk, and don't touch files whose `ver` hasn't changed. While "Replace all?" is being asked, `ver` decides whether the results are stale;
  bumping versions for no reason turns the user's click on "Replace" into "the search results changed, so nothing was replaced". Any new path that changes results (replace, undo replace, following updates) goes through `splice`, preserving (repository order, path) order.
- regexp2 (`search/advanced.go`):
  - Get positions through the string API: `FindRunesMatch` gives rune indexes; only `FindStringMatch` gives byte positions (`bytesString` borrows the `[]byte` without copying; don't modify it until you're done).
  - `MatchTimeout` applies to a single match call, not the whole file: a timeout skips that file (`Result.TimedOut`).
  - Group numbers only follow order of appearance, like RE2, with `OptionMaintainCaptureOrder()`; `$1` is expanded with `expandTemplate` (`TestExpandTemplate` checks it against `regexp.Expand`).
  - Only switch to regexp2 when RE2 can't compile the pattern and `advancedSyntax` recognizes one of the supported constructs; don't send ordinary regexes to the backtracking engine (slow, and it can time out).
- External commands that rewrite text go through `formatDoc` (`app/langclient/format.go`): they run in the background, and the result is applied back on the main thread only if `Buf` and `Version()` are both unchanged, in one step with `docs.LineEdits`.
  Empty output is treated as failure so the file isn't wiped; on timeout the whole process group is killed (`Setpgid` + `Kill(-pid)`).

## Copy and i18n

- The app defaults to English, but only in the shipped binary: the settings `lang` value `""` means "not chosen" and resolves through `i18n.Default`, which `cmd/workbench` sets to `"en"`; `"zh"` / `"en"` are explicit choices. State files written before format version 5 get `"zh"` on load so existing users stay on Chinese. Inside tests nobody calls `i18n.Default`, so `i18n.Set("")` is still Chinese (the source language) and test assertions stay in Chinese.
- All UI copy goes through `i18n.T("中文")` / `i18n.Tf("…%s…", x)`; never concatenate translated fragments (English word order differs).
- `TestCatalog` only collects literals containing Chinese characters. Format strings without Chinese, like `"%s：%s"` or `"，"`, don't go into `zh-CN.json`, so the English UI keeps the full-width punctuation.
  To join pieces, use a format with Chinese in it (`"已暂存：%s"`), or a separator that works in both languages such as `" · "`. "Git", shortcuts and the like never go into the table.
- `TestCatalog` forbids indexed placeholders (`%[2]s`): the English translation must keep the same argument order as the Chinese, and its sentence is shaped to fit.
- Each Chinese string maps to exactly one English translation. "变基", "还原", "拣选" and "合并" are operation names in the copy table (lowercase rebase / revert / cherry-pick / merge in English, used in banners and queue labels);
  buttons that need a capitalized label get their own Chinese string ("开始变基" → "Start Rebase", "还原提交" → "Revert Commit"). Don't change the English of the operation names.
- Reasons for disabled menu items use `ui.withWhy` (full-width Chinese parentheses, or ` (…)` in English, by `i18n.Lang()`); the reason itself goes through `i18n.T`. Shortcut parentheses in tooltips use `app.Tip`; don't build them yourself.
- To get mygo's built-in strings (find bar, go to line, DiffView folded lines, SearchField) in Chinese, `import _ "github.com/egoist/mygo/locales/zh-Hans"`
  and call `mygo.App.SetLanguages(i18n.Locale())` (in `cmd/workbench`; `OnSettings` calls it again when the language changes). Tests use `Tester.SetLocale(i18n.Locale())` (already set in `newUI`),
  so mygo text that tests look for follows the current language, which is Chinese by default in tests.
- When `wui.SearchField` has no `Placeholder`, the placeholder is a localized "Search". Still put what the field is for in its Tooltip / Label.
- Tests that change the language must `t.Cleanup(func() { i18n.Set("") })`, or later tests keep running in English.
- For copy whose format depends on "today", compute test expectations with the same function: `LocalStamp` (`app/localhist.go`) gives `14:32` for today, `11-01 14:32` for other days this year, and includes the year for earlier years.
  A test that hard-codes a timestamp on some day and also hard-codes `"14:32"` fails once the clock passes midnight. For all copy that depends on the actual time (`LocalStamp`, relative times), always build the expected value with the same function.

## Memory and performance

- The Go heap doesn't shrink right away once the app goes idle: after a burst of short-lived allocations (search reading tens of thousands of files), an idle app has no new allocations to trip the GC threshold, so the garbage waits for Go's forced GC every 2 minutes,
  and meanwhile it all counts toward the footprint (~23 MiB extra in "all open"). Don't sprinkle `debug.FreeOSMemory()` over background jobs: that was tried, and the calls got lost in later
  changes. `app/memtrim.go` does it in one place, a few seconds after the last frame.
- Memory the Go heap has given back often still counts toward the footprint, so what matters is the heap's **peak**. Go
  returns pages with `madvise(MADV_FREE_REUSABLE)`. Measured on macOS 27.2.1 (2026-12-16, Apple silicon), that usually
  leaves `phys_footprint` where it was and sometimes lowers it, with the same program and the same sizes; we don't know
  what decides it. `munmap`, or mapping over the region, lowered it every time. With a 48-megapixel photo open, one
  launch went from 187 to 94 MB when `app/memtrim.go` ran, and the next stayed at 159 MB. Later allocations reuse those
  pages. Compare `runtime.MemStats` (`HeapAlloc`, `HeapReleased`) with `footprint` before looking for a leak, measure
  more than once, and avoid large temporary buffers.
- Don't call `Bitmap.ReleasePixels` on an image that stays on screen. 2 s after the last frame (0.5 s when covered) mygo
  drops its textures, so the next frame decodes the image again on the main thread: 0.1–0.5 s for a photo, every time the
  window wakes up. Keep a scaled copy instead (`ui/bitmaps.go`).
- Each window drawing at the same moment costs 3 drawables plus the driver's frame memory, and only drops to 1 drawable
  2 s after its last frame. Measured with three maximized 1920×992 windows at 2x: 87 MB of drawables per window while it
  draws, ~110 MB of driver memory across them, so working in all three within 2 s of each other goes over 400 MB, while
  quiet it is ~215 MB. mygo fixes the number of buffers at 3 and says why in its source; Grove can't lower it.
- The startup peak (two hundred-plus MiB in the first few seconds) is mygo's Metal renderer drawables and has nothing to do with app data (at the peak the Go heap is the same as when idle); don't attribute it to app data when investigating.
  Broken down by category with `footprint -p PID --sample 0.1 -f bytes`: right after a maximized window opens there are 3 IOSurface drawables totaling ~87 MiB, plus ~55 of graphics unmapped, and it takes about 2.5 s after the first frame to drop back to 1 drawable.
  Every window opened adds another set of both, so windows opened closer together than ~2.5 s stack their peaks. That's why `Process.RestoreGap` defaults to 2.5 s; don't just shorten it. Before changing it, re-measure the startup peak of two windows this way
  (`TestRestoreGapDefault` checks the default).
- Frame memory: mygo only releases window-sized frame memory after 2 seconds without a new frame. A blinking caret, animations, or any component that keeps requesting frames in the background holds on to it, so measure memory both focused and unfocused.
- When a window is completely covered by other windows, mygo stops producing frames (`holdFrame`) and only draws the first one, so idle memory is abnormally low (around 63 MiB). Numbers measured this way can't be compared directly with others;
  measure with a fixed window position (see the single instance / real windows / memory measurement section of `AGENTS.md`).

## Markdown preview rendering

- A WebView can only be created in a Content window, and it isn't visible unless an element is placed (`internal/render`): a `win.NewWebView` with no `ui.WebView` element attached is just a page running in the background, which is exactly what rendering needs.
  The page's protocol (`wbrender://`) must be registered with `mygo.Protocol.Handle` before any window is created (`render.Register()` in main); register it later and WebKit won't recognize it.
  `Page.EvalContext` can be called from a background goroutine, and the renderer goroutine relies on that; don't wait on it from the UI thread.
- A tainted canvas can't export PNG: when an SVG containing `foreignObject` (which mermaid's default `htmlLabels: true` produces) is drawn to a canvas, `toDataURL` throws a SecurityError.
  Mermaid in `page.html` must use `htmlLabels: false` (including `flowchart.htmlLabels`); don't turn it back on when changing the mermaid config.
- MathJax errors are `TexError` (not `Error`, so `EvalError` only shows `[object Object]`); wrap them in an `Error` before throwing (MathJax 4 uses `tex.formatError`). Its SVG bbox hugs the glyphs, so leave padding around it, or the result gets clipped.
- MathJax 4 switches like `options.enableEnrichment` / `enableSpeech` are overridden by the menu's default settings: unless `enrich`, `speech` and `braille` are turned off in `options.menuOptions.settings`,
  it still loads `sre/speech-worker.js`, and since the render page doesn't have that file, it waits until it times out.
- MathJax 4 line-breaks inline formulas by default, so a long inline formula is split into several `<svg>`s and `querySelector("svg")` only gets the first piece (wrong width). Use `svg.linebreaks.inline: false`.
- MathJax 4's fonts aren't all in `tex-svg.js`: bold, calligraphic, double-struck and so on are loaded on demand from `[fonts]/mathjax-newcm-font/svg/dynamic/*.js`, by default from a CDN;
  `\ce{}` needs mhchem's font extension. `loader.paths.fonts` points to the local `mathjax/fonts`, and everything used must be bundled (`TestAssetsPresent` checks a few).
- mygo's `ui.ParseSVG` doesn't draw `<text>`, `<image>`, `<marker>`, `<pattern>` or `filter`; it doesn't error on them,
  it just leaves them blank. In MathJax's SVG, characters missing from the font are `<text>`, so the render page checks
  first (`vectorOK`) and renders anything containing these as PNG. mygo draws path-only SVGs very well, and
  `currentColor` is the text color when an `Image` / `Icon` element draws it (black from `Painter.Image`).
- In mermaid.js 11 without HTML labels (`htmlLabels: false`), text in mindmap circle nodes (`((root))`) is laid out from the center to the right, so half of it spills outside the circle (white text on a light background disappears):
  the render page's `polish` adds `text-anchor="middle"` to that text. Mermaid's config has no node corner radius either, so `polish` also changes `rx` / `ry`.
- The rendering scripts are stored as `.gz` in the embed (16 MB → 5 MB). `mygo.FileServer` doesn't decompress them, so `web.go`'s `assetHandler` decompresses them itself and calls `http.ServeContent` (the type comes from the name without `.gz`).
- `internal/gmd` makes a view once. Each block keeps a `blockRow` with its signals; a new source re-parses, matches rows
  by `blockKey` (shifted by the length of the edit) and changes only what differs.
  - After changing a plain field of `Options`, or when a hook (`Image`, `InlineMath`, `Block`) would answer differently,
    call `Options.Refresh`. `CodeLinkVer` and `ImageVer` can read a signal instead and are followed by themselves. An
    inline formula that isn't ready the first time is laid out as source text until then: `ui/mdblocks.go` watches the
    renderer's `Gen()` (in `mdRend`) and refreshes whenever a batch is ready.
  - A nested `ShareSelection` view that a hook makes later (the body of a `<details>` as it opens) must be made through
    `gmd.Later`, or "Copy as Markdown" leaves it out.
  - `parser.ExtDollarMath` isn't in `parser.Default`; OR it in yourself to recognize `$…$`.
- Jumping to a line or heading takes several frames: the preview is a list of segments, and a segment out of view isn't
  laid out, so its blocks have no position yet. `seekLine` / `seekHeading` (`ui/mdpreview.go`) scroll the list to the
  segment and try again once it is laid out, giving up after `mdSeekTries`. The last section can't scroll to the top,
  only to the bottom of the scroll range: tests must pad more than a screenful of text after the target, or it looks
  like "it didn't scroll".
- `ShapeText` with a width can't measure min-content: when a word doesn't fit, mygo's text layout breaks it mid-word, so
  measuring at 1pt width gives the width of a single character, not the longest word. Computing a table column's minimum
  width (`minContent` in `gmd/table.go`) splits at spaces, hyphens and every CJK character, and measures only the
  longest few pieces.
- A percentage or `Fill` width inside an `Overflow(ScrollX)` box has nothing to resolve against: children are laid out
  with infinite width, so `MaxWidth`, `Grow` and shrinking never apply. For "as wide as the viewport when it fits,
  scroll only when it doesn't", turn `Overflow(ScrollX)` on only when it doesn't fit, deciding from the `Size()` of an
  element whose width doesn't depend on that (`table` in `gmd/table.go`).
- After a side-by-side preview is dragged into the source file's group, the source editor is no longer laid out and
  ged's `TopLine` stays at the last drawn frame; once the preview pushes a line to it (`ScrollToFrac` only takes effect
  when drawn), if the next frame arrives after the quiet period, the preview thinks the editor scrolled and pulls itself
  back. Check `a.Ed().EditorShown` before following the editor's scrolling.
- In segmented Markdown, each segment is an independent `parser.Document`: the last block of a segment has `b.Next == doc.Len()`, and computing a line range "to the end of the document" sweeps in every later line;
  clamp it to the first line of the next segment.

## Testing and Tester

How testing is divided up and how to measure is in [testing.md](testing.md). This section lists things to watch for when writing tests.

Driving and frames:

- `ui.NewTester` draws the first frame as soon as it's created, using the values already in state.json (or `Default`, with all three areas open, if there are none). For a test to start from a state like "bottom bar closed",
  write state.json before `newUI` (`termState` / `setBar` in `terms_test.go`); changing `a.W.Shared` / `a.W.Lay` after creation is too late, since the first frame has already started the terminal.
- Use `uitest.Tester`, not `wui.Tester`, for anything that shows `app` state: its `Frame()` first runs `Beat` (the
  window reads `app` again), then draws until no more frames are requested, at most four. `newUI`, `newDriver` and
  `newTester` set `Beat` up. The input helpers (`Click`, `Key`, `Move`…) deliberately don't beat: in a real window
  nothing would, so a handler that forgot `act` shows in a test that looks at the screen right after the input. Don't
  put a `Frame()` in between to make such a test pass.
- The Tester advances frame by frame: each `Frame()` of mygo's moves the clock by 16 ms, and `tt.Advance(d)` runs the
  frames and timers due within d. Time-based things (the preview re-lays out 150 ms after typing stops, tooltips,
  animations) need an `Advance` past the interval; a few `Frame()`s don't get there.
- `a.W.Update` in a loop on the test goroutine blocks: the queue that stands in for the main thread
  (`testutil.NewQueue`) holds 256 callbacks and is drained only by the test itself (`wait`, `Drain`).
- State changed through `a.W.Update` inside a callback is seen only after the queue is drained: `wait` for it,
  `tt.Frame()` alone isn't enough.
- An `Element` stays valid while it is mounted: keep it and read its `Bounds()` later. One that was replaced reports
  zero bounds rather than failing, so a measurement of 0 usually means the block was remade.
- Two `ClickAt` at the same point are a double click, three a triple click: between two separate clicks on the same row
  call `tt.Advance(time.Second)`. (mygo's own `Tester.ClickAt` always sends single clicks; the count is kept in
  `uitest`.) In an `ObserveInput` handler the release (`InputPointerUp`) has no click count in the Tester, though a real
  window sends one; `OnPointer` has it on both press and release.
- After `a.Ask`, call `tt.Frame()` before looking for the confirmation text: the dialog is built on the next beat.
- An open dialog takes the Tester's keys: while an alert / a confirmation is open (`a.Win().Alerting()` /
  `a.Win().Confirming()`), `tt.Key` doesn't reach what's underneath. After closing it (`Dismiss`, `Cancel` or clicking a
  button), `tt.Frame()` once before sending keys.
- Toasts: `a.Ws.Toast` is emptied on the next beat and handed to mygo. UI tests check notices with `tt.HasText`; only
  tests in the app package compare `a.Ws.Toast` directly.
- `app.New` only reads state and doesn't reopen the last tabs; in a real window `Start` is called by `Windows.Open` (`app/windows.go`). When testing session round-trips, call `a.Start()` yourself after recreating the App,
  or the tab list is empty and looks like an unsaved session.
- The settings window is a second `mygo.Window` sharing one `App` with the main window; tests use a second
  `newTester(t, SettingsView(a), …)`, and after changing settings the main window's Tester needs one `Frame()` to see
  it.
- `view.files` (⇧⌘E) toggles the sidebar, so calling it while the sidebar already shows Files closes the sidebar. To
  make sure Files is open in a test, use `a.Ed().ShowSidebar(workspace.ModeFiles)` + `a.Tree().EnsureFiles(r)`.
- `mygo.App.SetMenu` can't be called under `go test`. Menus inside the window are drawn, and mygo's own `Tester.Menu` /
  `ChooseMenuItem` know only system menus: use `uitest`'s `Menu()`, `ChooseMenuItem(path...)` (submenus too) and
  `CloseMenu()`, which work on the accessibility tree. `Menu()` doesn't say what is disabled; select the item with
  `ChooseMenuItem`, confirm the error contains "disabled", then call `CloseMenu()`.

Finding elements:

- Tester `Label`s / text must not be duplicated, or `tt.Click` may hit the wrong one: tab rows use `"标签 "+name` ("Tab %s"), editors use `"编辑 "+name` ("Edit %s").
- `Find` prefers what is in a layer on top (a dialog, a menu), then goes in tree order (title bar → sidebar → main area
  → bottom bar → right panel → status bar); when the same text appears in two places, locate it by a unique Label.
- `Find` and `Texts` include elements scrolled out of sight or clipped, and `Find` returns the whole box even when part
  of it is cut off. To assert that something is visible, or to click inside what shows, use `Visible` (the unclipped
  part, false when there is none).
- `tt.Click` / `tt.RightClick(text)` click the center of the element found. When a Markdown paragraph contains only a link, `Find("link text")` matches the whole paragraph spanning the column,
  whose center falls on the blank space right of the link, so the click misses (and the context menu is the selection's, not the link's). In tests, put the link in the middle of a sentence (`去看[另一篇](other.md)吧`).
- `Find` requires the whole text to be exactly equal; `HasText` is a substring match. Use `Find` for composed text like "2 stashes" or short text like "demo/docs" on the scope chip;
  result rows carry the path in their Label ("Result file demo/docs/b.md"), and `HasText` would match those.
- A `Text` with a `.Label` is found by either, and `HasText` matches both. A `Spans` run is found (`Find`, `Click`) only
  by its `Label`, not its text.
- For rows with a Label (tree rows, history rows), `Find` returns the whole row's rectangle (tree rows start at x=4),
  not the span of the name. To measure positions, pin X with text that appears only once (a short hash); `Find(title).Y`
  is the row's top; to measure names and icons, scan pixels with `inkRuns`. `Find` rectangles are in DIPs; `Image()`
  pixels must be multiplied by the `SetScale` factor.
- `wui.Toggle` (the pill switch) is a toggle button in the accessibility tree (`wui.RoleToggleButton`, pressed = on),
  not a switch: search `accessTree` for that role.
- `TestAccessLabels` reads the accessibility tree through `Tester.Access()`; `TestAccessProbe` checks the check itself
  (of three controls it must report exactly the unnamed one). The bits for "disabled" and "press" (`accessDisabled`,
  `accessPress`) copy values of mygo's internal `platform` package: compare them when upgrading mygo.

Pixel measurement:

- The soft background is a gradient, so two pixels a few pt apart naturally differ by 1 or 2. All color comparisons (guide lines, hover fills, text ink) use `inkDist` with a tolerance, never `==`.
- Colored fills don't count as ink: a fill differs from the background by only 30–80, so `inkRuns` (threshold 90) only picks up the letters / icons on top. To measure fills, use `inkRunsOver(…, 20)` and scan only the stretch before the name (with too low a threshold, indent guides also register as fills).
  To measure the file tree's colored badges, first set `a.W.Shared.Settings.TreeIconsPlain = true` + `SettingsChanged()` + `Frame()` twice.
- Pixel-measuring tests (`TestCardGeometry`) need `Backdrop: "flat"` and dark mode (solid background, no shadows) to be clean; the soft color blobs bleed into gaps. The Tester isn't translucent by default, so the root is the window background color, and the default soft backdrop is drawn in every UI test.
- With Tester `SetVibrancy(true)`, the material area is transparent pixels (same as `WORKBENCH_CAPTURE`). Screenshot tests use `writeMaterialShot` to lay down a synthetic frosted glass, which is only an approximation; how a real window looks through it must be tested by hand.
- System menus and the traffic lights aren't in `tt.Image()` / `WORKBENCH_CAPTURE`; Grove's context menus and button
  menus are, since they are drawn in the window.
- Every menu in the window (context menus, button menus, text edit menus) is drawn by mygo because `setupWindow` sets
  `SetMenuPresentation(wui.PopoverMenus)`. Don't go back to system menus: near the bottom of the window macOS truncates
  them (issue #6), as mygo's darwin backend pops them with `popUpMenuPositioningItem:atLocation:inView:`, which pins the
  top-left corner at the click point, so AppKit collapses the menu with scroll arrows instead of flipping it upward.
- Panels drawn inside the window get frosting from a material (`frostFill` in `ui/frost.go`) made with `plugins/glass`:
  `glass.Blur{Radius}` only blurs and adds no tint, and `Material` replaces `Background`, so the tint must either be a
  separate semi-transparent child layer or (the current approach, `frostMaterial` in `ui/frost.go`) a custom `Material`:
  in `PaintMaterial`, call `glass.Blur.PaintMaterial` first, then `p.FillRadii` to lay the tint over it. The child-layer
  approach gets squeezed in panels with `Gap` / `Padding` (dialogs, the command palette), taking up a gap's worth of
  space; `glass.Glass{}` is the macOS 26 style glass with a bright edge. It blurs the elements drawn beneath it in this
  frame, not the desktop behind the window (that's the window's `Vibrancy`). With "Reduce transparency" on, `glass.Blur`
  draws itself as the theme's `Background`, so Grove checks `c.Preferences()` itself (`canFrost`) and falls back to an
  opaque `Background(bg)`. The headless Tester can draw it (glass has a CPU implementation), and it has been compared
  against Metal offscreen rendering: corner radii and colors match.
- `Tester.Click` / `RightClick` click, among the elements with that label, the first one that takes clicks and can be
  reached at its middle, and report an error otherwise. A list row's name (`RowLabel`) is on the list's cell, while the
  click belongs to the row inside; the history right panel's title row has its name "History" on the whole row, with the
  search box in the middle. Click such rows with `clickRow` / `rightClickRow` / `mustClickRow` / `mustRightClickRow`
  from `clickrow_test.go` (they find the cell by name and click the center of what is visible); use `Click` for
  everything else, keeping its check.
- The Tester rasterizes only when `tt.Image()` is called, so `tt.Frame()` measures building and layout, not drawing.
  Background work runs in real time while the Tester draws frames back to back: 1800 frames finish in under a second. So
  don't count frames when measuring time: `TestMeasureBigFile` measures wall-clock time (it stops only after both 1800
  frames and 30 s have passed); "done in N frames" is only meaningful against a real 60 Hz window.

Terminal, search, watching:

- Calling `tt.Type` right after the terminal starts makes the shell echo it as a line of "typeahead" before the prompt appears: wait for the prompt first (`testutil.WaitTermReady`), then type.
- Testing ⌘-click on links in the terminal: `tt.HoldModifiers(wui.Cmd)` + `tt.Move` sweeping vertically; `Terminal.HoveredLink()` gives the link and its rectangle relative to the view; then `tt.ClickAtWith(wui.Cmd, x, y)`.
  Check URLs with `tt.OpenedURLs()` (recorded only, not actually opened).
- In tests the termd socket lives in `t.TempDir()`: `termd.Server` runs in the test process with `Listen` / `Serve`, with `t.Cleanup(srv.Stop)`. macOS unix socket paths are limited to 104 bytes,
  and `t.TempDir()` is long, so use `SockPath(t.TempDir())` (which switches to a short path under `$TMPDIR` when too long), and delete the `.lock` too in `t.Cleanup`.
  UI tests replace `app.System.TermdStart` (don't actually start a child process); only `TestSpawnDetached` starts a real child process, and it shuts it down at the end.
- After typing, wait for search content, not just `Done`: typing is debounced by 150 ms, during which `Done && !Running` still reflects the previous search, so `wait` passes immediately.
  Wait until the result count and `Preview` contain the term (`searched` in `searchbits_test.go`).
- Before testing "should not fire", wait for a probe to fire first (`probe` in the `internal/watch` tests): FSEvents delivers in order, but events from creating a repository, committing or switching branches can arrive hundreds of milliseconds late under load,
  and simply waiting a while lets them fall into the "should not fire" window. Change a file that will fire, wait until it does (everything before it has arrived), then wait quietly.
- Assertions like "didn't do an extra pass" must guard against other watchers butting in: a `git status` run inside a worktree incidentally rewrites `.git/worktrees/<name>/index`, and a late Git change on the main repository's watcher triggers a full recomputation.
  Before asserting "only that one was recomputed / the count didn't change", wait until things settle (all repositories idle, no full recomputation in progress) before recording the baseline; if you hit interference, retry a few times with fresh input and assert that the path was taken at least once (`app/wtwatch_test.go`).

Don't disturb the development machine:

- Tests never call `copyText` or any clipboard action; those change the test machine's system clipboard. Web pages go through `a.W.Host.OpenURL` and Finder / opening folders through `a.W.Host.ShowPath`; replace them with functions that only record
  (`newUI` sets both to no-ops by default).
- `git log` / `git diff` run in tests and screenshots need `--no-pager`: git in the terminal opens less, and the screen sticks at `(END)`.
- Submodules from local paths in tests need `protocol.file.allow=always` (since git 2.38, cloning submodules from local paths is disallowed by default). `testutil.SubmoduleRepo` passes its own `-c`;
  initialization that goes through the app's `RunOp` must first `t.Setenv("GIT_CONFIG_COUNT", "1")` plus `GIT_CONFIG_KEY_0` / `GIT_CONFIG_VALUE_0` in tests. The app itself doesn't add this config.
- Tests don't run real lint / format tools: go vet, tsc and cargo write GOCACHE / `target/`, are slow, and may not be installed. Always use a one-line shell command (`printf '…'; exit 1`)
  or a fake script written into `t.TempDir()` (when a screenshot needs a realistic command name, write `#!/bin/sh` scripts named go / tsc), set `Settings.Shell` to `/bin/sh`, and shorten `Process.LintTimeout` when testing timeouts.

Real windows and native drag and drop:

- The Tester can't do native drag and drop: a drop of data only exists inside an AppKit dragging session, so tests call
  `App.DropOnDoc` / `DropOnTerm` directly. Try the UI layer in a built .app: a small Swift `NSDraggingSource` window as
  the drag source (text / file URL / file URL + file-name text, the last mimicking Finder), with CGEvent press → drag →
  release. These scripts aren't in the repository. Don't drive Finder with AppleScript: it times out (-1712) and may pop
  up authorization dialogs.
- With unsaved tabs, TERM doesn't make the app quit: the app is asking whether to save, the process stays alive, and the next real-window test may hand its arguments to that instance. For an instance you started, first confirm `WORKBENCH_STATE` is a temp directory, then `kill -9` its own pid;
  never kill by process name, or you may hit the Grove in daily use.
- A freshly ad hoc–signed build hangs when reading a removable volume: macOS requires an authorization the first time each newly signed app reads a removable volume (an external drive and the like), and with nobody to approve it, the app blocks in `open()` (visible with `sample`)
  and the window never appears. When measuring memory or running throwaway builds, point the workspace at a clone on the internal disk, not at repositories on an external volume.

Miscellaneous:

- Create `TestScreenshot`'s output directory first.
- Don't write two consecutive single quotes in comments: gofmt turns `''` into a curly quote (`'\''` becomes `'\”`).
- Before creating a test file, check whether one with the same name exists: shell redirection (`cat > …_test.go`) silently overwrites an existing test. Write new files with the editor tool's "create" (which errors if the file exists), or `ls` first.
- In zsh, `echo ====` errors (a leading `=` triggers filename expansion); quote it.
