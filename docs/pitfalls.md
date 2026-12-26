# Pitfalls

Non-obvious traps encountered while building Grove: mygo behaviors (pinned in `go.mod`), Git edge cases, macOS quirks,
text encodings and Go runtime behavior. Architecture and UI-binding rules live in [docs/architecture/](architecture/);
headless testing rules and `uitest.Tester` gotchas live in [testing.md](testing.md).

After a mygo upgrade, re-verify any entry before changing code. Add new traps to the matching section and update
existing entries rather than duplicating them.

## Reactive views and signals

For how views read `app` state through `ui/live.go`, see [architecture/ui.md](architecture/ui.md). Non-obvious mygo
traps:

- Calling `changed()` from an `onBeat` callback loops forever unless it reaches a fixed point (the posted beat runs
  `onBeat` again). Request another beat only when something actually changed, or wait for layout.
- `DynamicOn` builds the new subtree **before** running `OnCleanup` on the old one. Any shared registration (map entry,
  "current popup" pointer) must check that it is still removing its own entry (`popup.show` in `ui/edpopup.go`), or the
  old subtree's cleanup deletes the new one's. A parent's `OnCleanup` runs after its children's.
- Every attribute of a `Spans` run must be constant: passing a function, signal or memo inside a run's `Style` panics.
  Bind the entire `Spans` value instead.
- Signals cannot be written from a `Draw` or `Placer` callback: defer writes with `Post`.

## Layout and drawing

- `Grow(1)` has a flex basis of 0: placing `Spacer()` next to `Grow(1)` text splits space 50/50 and ellipsizes the text.
  Put `Grow(1)` only on the text when it should fill the row.
- `wui.SplitPercent` takes `0–100`; `wui.Split` / `SplitVertical` take DIPs.
- `Row` centers children vertically by default (use `style.Align(style.Stretch)` for full-height dividers/hit areas).
  `Icon` sets `AlignSelf(Center)` itself, overriding `Row`'s `Align(Start)` unless overridden with
  `style.AlignSelf(style.Start)` (`errorsBox` in `ui/keybind.go`).
- `TextInput` enforces an 80 × 28 minimum size that beats smaller `Width` / `Height`; override with `style.MinWidth(0)`
  / `style.MinHeight(0)` (or use `TextInputBase`).
- Multiple shrinkable texts on one line (breadcrumbs): `Ellipsis` truncates on any fractional squeeze while
  `NoShrink(true)` overflows neighbors. Measure against `row.Size()` using `wui.ShapeText` (`crumbFit`).
- A row without `MinWidth` is never narrower than its children's minimums, which is what keeps the two halves of the title bar
  apart. Two things break the sum: `ButtonBase` doesn't shrink unless told to (`Shrink(1)`), and text with `SingleLine`
  counts as zero wide even in a `NoShrink` parent. A count that must stay readable uses `NoWrap` (`syncButton`), a name
  that may be cut gets a `MinWidth` of its own (`nameLine`).
- **A scrollbar takes every press on its whole track**, not only on the thumb, before anything under it: a button at the end of a
  row that lies partly under the bar is drawn normally but can't be clicked there, and only once the list is long enough to
  scroll. A test with three rows doesn't see it. Buttons at the end of a row go through `rowTools` / `endTools` / `hotActions`
  with the list's `listLook`, which keeps them clear of the bar; a list built by hand tells it with `lk.scrolls(state)`
  (`TestRowButtonsClearOfBar`).
- `Size()` / `Bounds()` / `LayoutBounds()` reflect the previous layout and return zero before layout or after unmount;
  bind to `Size()` rather than reading `Bounds()` during build.
- Scrollbar width is a single window-theme setting (`ScrollbarWidth`) and horizontal scrollbars paint inside the bottom
  edge of scroll containers, kept at the visible bottom even when an outer box clips the container (since beta.14), so
  making the container taller than its clip no longer hides the bar. `scrollStrip` turns it off with `Scrollbars(false)`
  (wheel and `ScrollIntoView` still work) and draws a 2 pt indicator from `ScrollState` (`TestTabStripScroll`).
- A `style.Color{R: …}` struct literal has its unexported `set` flag false and is silently ignored: construct colors
  with `style.RGB` / `RGBA` / `Hex` (or `style.Transparent`). `TestColorsAreSet` guards this.
- `Mix` / `Over` on a `style.Palette` color compute against black; read resolved colors from `theme()` first (`Alpha`
  works on both, and **multiplies** existing alpha rather than replacing it).
- Selected list rows:
  - A text input inside a selected row needs an explicit `TextColor`, or it inherits the row's foreground.
  - `List.SelectionColor` clears an earlier `RowStyle`, and a second `RowStyle` replaces the first: call `RowStyle` once,
    last (`lookList`). On a `Tree` either one also drops the row style that `Prefix` depends on: a tree with its own look
    is a `TreeBase` (`outlineTree`).
  - `style.Hover` paints over selected rows unless `style.Checked` sets the background too. State precedence (last wins,
    regardless of call order): group hover/pressed, `FocusWithin`, `Hover`, `Pressed`, `Focused`, `FocusVisible`,
    `Disabled`, `Checked`, `Invalid`.
- Adding a border on hover shifts layout by 1 pt; draw stateful borders in `Draw` or swap background fill instead.
- On Metal only the innermost clip supports rounded corners: a full-bleed child with its own clip shows square corners
  inside a rounded parent. Headless screenshots do not reproduce this.
- Blur elements allocate full offscreen layer bitmaps (several MB): only for overlays that come and go (`ui/frost.go`).
- `Draw` is non-reactive (call `Repaint` when state changes) and never runs when clipped off screen. `Painter.Image`
  paints an SVG's `currentColor` black (unlike `Image` / `Icon` elements); substitute color explicitly (`inkOf`).
- Title bar height must be even (`38`) for 14 pt integer-positioned `TrafficLights` to center cleanly; text next to
  icons shifts up by `textNudge` (`TestTitleBarAlign` checks ±0.5 pt). Use `tooltip(el, s)` near the top edge so tips
  flip below instead of covering traffic lights.
- Don't place a popup by its own measured size (`Size()` / `LayoutBounds()` in a `Pose`): both are 0 in the first frame, so
  it's drawn once in the wrong place and then jumps. Moving between elements with a tooltip shows a new one at once, so it
  flashes on every move. Let the layout do it: `TooltipPlacement` (`treeTip`), or a zero-height box whose content hangs out
  below (`tooltip`). `Find` and the accessibility tree give the settled position; only comparing frames shows it
  (`TestTipsSwitchInPlace`).
- `Path.Dash(0, seg)` uses round caps by default (extending half stroke width into gaps); pair with `Cap(wui.ButtCap)`.
- mygo ignores trailing spaces when measuring text width (`Text(" / ")` renders `"a /b"`); use `Gap` / `PaddingX`.
- `SetZoom` is per window: every window type must call `setupWindow` (`ui/view.go`), or it stays at 100%.
- Clickable elements without an accessible name fail `TestAccessLabels` (`accessCheck`); mark gesture-only areas that
  have another entry point with `.Role(wui.RoleNone)`. A bare `Tooltip` does not register an element in the access tree, and
  one that repeats the element's name gives no `Description`, which would be read twice: look for it in `Name`.
- The names mygo gives its own widgets follow the locale: `terminal.View` is "终端" in the tests, like the tab above it. They find
  it with `termRect` / `termFocused`.
- Custom-drawn widgets (`internal/ged`):
  - `Painter.Line` draws only horizontal/vertical lines; use `StrokePolyline` for diagonals (45° diff hatching costs
    ~370 allocs/frame).
  - `ShapeRichText` bakes colors at shaping time: invalidate cached layouts on theme or font change.
  - `TextClient` positions (`Caret`, `IndexAt`, `Selection`, `TextInputState`) are **rune** indices, not bytes or UTF-16.
  - `ui.ShapeText` / `ShapeRichText` return a `*wui.TextLayout` (named since beta.13; `ged/shape.go` keeps one per line).
    Layouts are cached and shared: read them, never change them.
  - `OnPointer` hears moves only while pressed; unpressed hover moves arrive on `TextClient.PointerCursor`.
  - Right-clicks on an element with a `ContextMenu` open the menu before `OnPointer`; record `Spot` in `ObserveInput`
    (and return `ContextMenu.None()` over scrollbars/minimap so the builder emits zero items).
  - Wrapped `ShapeRichText` line spacing may differ from `ged`'s `lh`: convert to line index × `lh` (`caretRow`).

## Lists, clicks and dragging

- Non-precise mouse-wheel events report 40 DIP per line with front-loaded easing that looks jerky on 24 pt rows; sidebar
  lists use `uikit.SideScroll.Attach` on a wrapper element (`OnScroll` directly on `List` disables trackpad scrolling).
- `ScrollTo` / `ScrollIntoView` apply on the next layout (`ScrollState.Y` is unchanged immediately after calling).
  `ScrollIntoView` computes its target from the layout that is on screen: called right after a width or a name changed, it
  scrolls to where the element used to be. React to a measured `Size()` instead (the strip of tabs follows its current tab
  that way).
  Overlaying sticky headers on a list requires calling `Relayout` from `List.Keep`, or headers lag by a frame.
- Closing a popup menu restores focus to the previous element *before* running the chosen item, and `FocusWithin`
  watchers run after both — guard focus watchers against undoing a menu action (`held` in `ui/tabs.go`). Hover-only
  menu buttons must pass `PopoverMenuButtonOptions{Open: open}` so moving into the menu doesn't unmount the button and
  close the menu.
- A `Selectable` around a `List` selects only what is laid out. Selected text that is scrolled out of view leaves the
  selection, and once none is left the selection doesn't take `⌘C` any more. What must outlast scrolling, such as Select
  All in a preview drawn in chunks, is remembered beside it (`mdCopy` in `ui/mdcopy.go`).
- `OnClick` / `OnPointer` / `DragFrom` on a child inside a list row steals presses from list selection. Put whole-row
  handlers on `row.Element()`, which runs **alongside** the list: row press (old selection) → list `OnChange` (new
  selection) → row `OnClick` on release. Record whether the row was already selected on press (`treePress.chosen`,
  `gitPress.chose`) to avoid expanding on press and immediately collapsing on release; record `OnActivate` on the second
  press of a double click (`treePress.twice`) so `OnClick` doesn't also fire on release.
- Only the innermost `OnPointerMove` under the pointer hears a move, and `terminal.View` takes it for itself: an outer box
  only learns that the pointer came in or left. To know where it is over a terminal, put a layer on top whose hit test
  looks at the position and always answers "not me" (`nearTop` in `ui/bottom.go`), and set the signal in a `Post`.
- `OnActivate` fires for both double click and Return: distinguish mouse vs keyboard via `ObserveInput` (`gitPress.keys`),
  never via hovered row (a resting pointer during `↑`/`↓` looks like a click). Clicking the sole already-selected row
  does not fire `OnChange` (only `OnClick`).
- A list with `SelectMany` fires `OnChange` when the selected rows change, not when only its cursor moves: `⌘`-click a row
  on and off again, then click or arrow back to the row that is still selected. Writing the app's row back to the list on
  the next beat then undoes the move. `followCursor` (`ui/live.go`) watches the cursor too.
- Duplicate keys in a `wui.List` silently drop the second item with no error. `RowLabel` is non-reactive (read at
  placement; replace items to update it) and backs both VoiceOver and A–Z/0–9/Space type-to-find.
- mygo's `List` has no API to set its `⇧`-range anchor when `app` moves selection programmatically: `setTreeSel`
  records `treeAnchor`, and `PickTreeRow(key, mods)` extends from it on `⇧`-click. In the Git panel, update
  `Workspace.Git.Sel` and `Git.Chosen` together via `selectGit`.
- Keep a list's selection as the row's key, in `app` too. As an index it has to be moved by hand each time the rows are
  rebuilt, and where that was forgotten (search results after a file changed on disk) `⌫` and `⌘↩` acted on another match.
- `OnShortcut` on a list hears keys unhandled by child text inputs (including `Esc` inside the commit box or rename
  input): guard list keys with `Focused()` (not `FocusWithin()`).
- Never mutate the repository list inside a row callback that holds `TreeRows()` — defer via `a.AfterFrame`.
- In-app `DragFrom` / `OnDrop`: coordinates in `OnDragMove`/`OnDrop` are window coordinates (`WindowToLocal`); inner
  `Text` elements override the drop target's cursor unless covered by a drag overlay (`dropRows`); hover-to-expand uses
  `c.After(app.TreeDwell, …)` since no move events fire while stationary.
- Native `OnDataDrop`: matching any pasteboard format consumes the whole drop (preventing `OnFileDrop`), and Finder file
  drags also carry filenames as `Text`. Editor and terminal `DataDrop` therefore accept `FileList` too. `terminal.View`
  has its own `OnFileDrop` (backslash-escaped); Grove intercepts on an outer frame (`ShellFiles` single-quotes) and uses
  `ExitedDrop` on exited panes so dropped files open in the window rather than writing into a dead pane.
- An element removed while it is pressed gets neither `PointerRelease` nor `PointerCancel` (mygo just forgets the press),
  and the release goes to whatever is under the pointer then. State that outlives the element must not wait for the
  release: a `ged.Diff` is kept per tab while its element is rebuilt on every tab switch, so `ged.View` ends any press
  left over from the previous element (`unhook` in `ged/mount.go`: selecting, line picking, scrollbar, minimap and
  divider drags). It does so in `View`, not in the old element's cleanup: a `DynamicOn` rebuild builds the new content
  before it cleans up the old.
- `Disabled(true)` removes buttons from Tab order; grayed buttons that keep Tab order and tooltips stay enabled, draw
  with `toolOff`, and no-op in `OnClick` (keeping `OnClick` also stops clicks bubbling to a collapsible section header).

## Keyboard and shortcuts

- Key dispatch order: focused element `OnKey` → ancestors → `OverlayShortcut` / `Esc` → window `wui.Shortcut`. Because
  editors and inputs consume `⌥` + letter for accented characters before `wui.Shortcut`, the root's `OnKey` (`altKeys`
  in `ui/view.go`) handles `⌥` shortcuts that the focused element didn't take.
- On macOS a key that any element takes types nothing: the text comes only from keys nobody took. A list with `RowLabel`
  takes letters, digits and Space to jump to a row, also those that bubble up from an input inside a row, so the commit
  box, renaming in the file tree and the rebase messages accepted no text (input methods included). `fieldsType`
  (`ui/accent.go`, called by `lookList`) makes lists step aside while the keyboard is inside a row. `tt.Type` inserts text
  without pressing keys and doesn't notice; test an input that sits inside a list with `tt.TypeKeys`.
- Lone modifiers, Caps Lock and F13 arrive in `OnKey` / `ObserveInput` with `Key == KeyUnknown` and `Physical ==
  KeyUnknown` (only `Code` set); filter with `unnamedKey` in key-recording UIs.
- On macOS, menu bar shortcuts intercept keys before the editor and terminal (`performKeyEquivalent` isn't overridden), so
  an editor binding whose first stroke is in the menu never arrives in real windows (even though it works in headless tests
  without a menu bar): `⇧⌘U` and `⇧⌘H` shadow editor bindings that way. The second stroke of a chord has the same
  problem (`⌘0` of `⌘K ⌘0` reaches "Actual Size"), so `RunKey` first offers every key to an editor that waits for one
  (`Doc.ChordKey`). The other way round, a chord of the window (`⌘K ⌘W`) has to be asked for before the editor's own second
  strokes and before the menu item that has `⌘W` (`chordSecond`). Items with a system role (Quit `⌘Q`, Hide `⌘H`, Cut `⌘X`…) never reach `RunKey`, so no chord may end in
  their keys: `⌘K ⌘Q` would quit. Keys needed by a focused terminal (`⌘W`, `⇧⌘[`) must be registered in the command registry with
  `Context: Terminal` *before* the global command so `RunKey` dispatches them first; `⌘K` and `⌘D`, which the window doesn't
  bind, reach their commands through `Options.OnKey`.
- A mygo `MenuItem` can't show a key without registering it, and the menu then takes that key even when the focused element has
  its own use for it. A key that means something else outside the terminal (`⌘\`, `⇧⌘D`) may only be in the menu while the
  keyboard is in a terminal, and has to be gone by the end of the frame in which the keyboard leaves: `syncTermKeys` calls
  `MenuItem.SetAccelerator` on the live items. Headless tests have no menu bar; check in a real window.
- On macOS `⌃`-click is a secondary press: `OnClick` doesn't fire while `⌃` is held, `OnPressInside` / `OnPressOutside` do.
  In the Tester, `ClickAt` / `RightClickAt` undo `HoldModifiers`; use `PressButton` / `ReleaseButton` to click with a
  modifier held.
- In real windows, `⌘C` / `⌘V` / `⌘X` / `⌘A` / `⌘Z` arrive via the Edit menu as `InputCommand` (enabled only if the
  focused element handles the command or a shortcut is registered), not `OnKey`. Test with `tt.Command("copy")`.
- An `⌥` shortcut consumed in a `TextClient`'s `OnKey` (`⇧⌥F`) still delivers its composed character (`"Ï"`) to
  `InsertText`: `ged` suppresses that one insert and clears `dropText` via `Post`.
- A focused element that is removed gets no `OnFocus(false)`, and its `TextClient` no `EndComposition` (mygo only
  blurs elements that are still there; the platform drops the marked text without telling the content). `ged.View`
  therefore clears a composition left over from the previous element (`unhook` in `ged/mount.go`); left in the `Diff`,
  it is drawn at the caret and `mount.onKey` hands every unmodified key to an input method that is no longer composing.
- `OnFocus(true)` also fires when the keyboard comes back by itself: an overlay closes, or a theme change rebuilds the
  window. It doesn't mean the user picked this element. The commit box used it to select its repository and undid a
  `⌘1`–`⌘9` made in between; use `OnPressInside` for that.
- When an element that holds the keyboard is replaced by one of another kind, or its panel closes, nothing has the
  keyboard and typing goes nowhere. Ask `FocusWithin()` in a `Watch` registered before the swap, then hand the keyboard on
  in a `Post`: `keepKeyboard` (`ui/tabs.go`) for an editor group, `keyboardBack` (`ui/view.go`) for the panels, the `Watch` on the
  page in `ui/sidebar.go` for the pages of the sidebar.
- A list takes the rows that are gone apart in the next frame's layout, not when its items change: right after the change the
  old row still has the keyboard, and a `Post` from there sees nothing wrong. Watch the list's `FocusWithin` going false
  instead and compare with when the items last changed (`keepInList` in `ui/gitbar.go`: the button of a row that a commit
  removed).
- `OnSubmit` fires on held-Return key repeats (`skipHeldReturn` prevents confirming a newly opened dialog/input); an
  element has only one `OnTextKey` slot (later calls overwrite earlier ones).
- Clicking a toolbar button moves focus onto the button so subsequent canvas keys (`=`, `-`, `0`) miss the canvas; set
  `KeepFocus()` on non-focusable toolbars or restore focus after click.
- Never hard-code shortcuts in tooltips or menus: use `cmdItem(m, id, why)`, `onKey` / `app.KeyOf(id)`, `app.Tip`,
  `app.KeyHint` (both branches as complete literals for `TestCatalog`), and include keymap `rev` and
  `recording` in `menuSignature`.
- A gray item of the menu bar still takes its key: AppKit's `performKeyEquivalent:` returns true for a disabled item with a
  matching key equivalent, so whatever has the keyboard never sees it. Take the key off an item that is gray (`itemState` in
  `app/menu.go`). The key then arrives at the focused widget first, whose own default for it runs: give it up there
  (`editorBindings`). Headless tests have no menu bar, so none of this shows in them.

## Editor

- Never revert from `internal/ged`: mygo's `editor.View` blinks its caret every 500 ms for 30 s after each key, caret
  move or focus, with no option to turn that off, and while frames keep coming mygo doesn't release window-sized frame
  memory (100–200 MB and steady CPU); a WebView editor (Monaco/CodeMirror) costs 200–300 MB.
- `Buffer.Edit` always starts an undo step. `Buffer.EditJoined` adds to the last one, but mygo doesn't check whose step that
  is: compare the buffer's version with the one your own edit left before joining (`ged/undo.go`, `lateEdits`).
- `Buffer.Modified()` compares whole ropes whenever edited and undone back to identical; always ask `Doc.Modified`
  (cached by buffer pointer, version and save count). Neither `Buffer.MarkSaved()` nor `SetLineEnding()` bumps
  `Version()` — always go through `Doc.markSaved` / `Doc.SetEOL`.
- To carry a position from one version of a buffer to a later one, keep the `text.Snapshot` it belongs to and ask
  `now.Since(then)` (`text/since.go`); don't compare the two texts yourself. A comparison only finds the one span between the
  first and the last difference, so trimming trailing spaces in two places moved everything between them.
- `docs.MoveDiagnostics` drops diagnostics that lie inside a piece replaced since they were computed; when none of a
  source's are left, `SyncProblems` recomputes their positions against the current text.
- `editor.NewBuffer` is safe on background goroutines, whereas `Buffer.Reset` leaves the whole text of every version in
  the buffer's 256-entry change log (retaining multiple copies of multi-MB files). Big-file reloads build a fresh buffer
  in the background and swap pointers (`docs.setText` saves/restores caret and `ScrollY`). Files up to 8 MB reload
  through `Reset`, and the log can't be trimmed from outside: an unedited tab on a 1 MB file that another program kept
  rewriting held on to 100 MB after 100 reloads and 150–250 MB from then on. `docs.setText` counts the bytes it has
  `Reset` into a buffer (`Document.resets`) and builds a new buffer instead once they would pass `resetMax` (8 MB);
  selections follow as they do across a `Reset`. Other callers of `Reset` (`SetSearchText`, `SetTermText`,
  `SetSettingsText`) run on a user action, not on every change on disk.
- Whole-file commands (`FoldAll`, `SelectAllMatches`, `SplitSelectionIntoLines`) run on the main thread and stall on
  64 MB files; mark them `whole` so they disable above `MaxWholeTextBytes` (1 MB).
- `Loading` is not set on reload of an already-loaded tab (tests wait on content or `Gen`, not `!d.Loading`).
- `unsafe.String` in `textenc.DecodeWith(…, owned=true)` requires exclusive ownership of the byte slice (never mutate
  afterwards; use `Decode` for shared slices). Outline names kept in the symbol index (`app/langclient/symindex.go`)
  must be copied out (`symEntries`) or they pin entire file buffers in memory. `files.Tree.Paths` is replaced wholesale,
  never appended in place.
- `Doc`'s headless edit model supports `Selections` / `GoTo` / `Select` / `Insert`, but `Doc.Run` runs only Undo /
  Redo / Select All until `ged` is mounted (`Doc.UsingEd`).

## Terminal and termd

- The very first lines of `main` in `cmd/workbench/main.go` must dispatch `termd` and `askpass` before argument parsing,
  single-instance locking or window creation.
- `terminal.Options.OpenLink` runs on the main thread outside the terminal lock (safe to call `Terminal.Dir()`).
  `terminal.Options.NoBlink` is fixed at `terminal.New` and affects only new terminals.
- mygo's terminal doesn't expose shell PIDs, and starts the shells of terminals laid out in the same frame in any order:
  handing out child PIDs in launch order mixed up two panes in 14 of 40 tries. Start one shell, find out which process it is,
  then start the next (`procs.Shells`). Until it is known `TermPane.Job()` returns `"?"` (busy); tests wait for `Job() == ""`
  before closing/switching.
- `Terminal.Text()` strips trailing spaces from lines: wait for `"\nname $"` rather than `"$ "`.
- In `termd` (`ResizeByConn`), never call local `Term.Resize` before receiving `resized` from `termd` (mirror frames
  would render at the old geometry); never call local `ClearScreen` (use `conn.Clear`); read cwd via `shellDir()` because
  mirror frames omit OSC 7.
- Replaying saved scrollback (`Feed` in `app/terminals.go`) must run before the shell's first prompt output, or it
  overwrites the prompt.
- Exited `termd` sessions are coordinated from both sides (`Server.Linger` on `termd`, explicit `Kill` of exited panes
  on window close/switch); changing only one side either leaks sessions on crashes or reconnects to dying sessions.
- A failed write to a window doesn't end its connection in `termd` (`client.writeLoop`): the window may have written a
  frame (`kill`) and closed, and closing the socket on that error throws away what hasn't been read yet, which leaves
  the session and its shell running with nobody attached. `termd` stops writing and lets `stream` read to the end (for
  at most `clientWriteTimeout` more); only a write that timed out, to a window that doesn't read, closes at once.
  The window does the same (`Conn.writer`): closing on a failed write lost the `kicked` termd had sent just before
  closing, the pane showed a broken connection and kept the session id, and closing that pane closed the session
  another window had just attached.
- A shell's exit code doesn't say whether it ended well: a plain `exit` or `⌃D` returns the status of the command before it. A
  new shell often starts with 1, because the last line of macOS's `/etc/zshrc` and `/etc/bashrc` looks for a file only Apple's
  Terminal has (`/etc/zshrc_$TERM_PROGRAM`); startup files of your own can hide that, so it passes on one machine and fails on
  CI. Use `typedExit` / `TermPane.eof`, and have tests run `false` before they type `exit`.
- Terminal search runs incrementally across frames and reports progress only via `Options.OnSearch` (which must forward
  via `a.W.Update`).

## Windows, tabs and lifecycle

- `mygo.Dialog.Open` blocks: always call it in a background goroutine.
- Copy `Doc` path fields (`Abs`, `Rel`, `Root`, `Change`) into local variables before starting background goroutines:
  `Doc.Moved` mutates them on the main thread and triggers `-race`.
- Referencing `Commands` inside a command `Run` function causes an init cycle; wire those in `init()`.
- `SplitNode.Cut` mutates nodes in place (`*n = *sibling`), so bindings keying on `*SplitNode` pointers miss changes
  (`drawSplitNode` keys on value `splitShape`).
- `OnBeforeQuit` must coordinate multi-window quit prompts before closing any window (if `OnClose` cancels on window 2,
  window 1 stays closed).
- `Window.OnReadyToShow` fires once (register immediately on creation; `Closed` calls `shown` if closed before first
  frame). The menu bar waits for it too (`menuWaits`), for a second at most (`Process.MenuWait`). `OnFocus` is no
  substitute: a window can become key before its first frame. `SetWindowStateStore` must run before the first window
  with a `StateKey` is created. `mygo.App.Path` creates missing directories immediately.

## Git

- On Windows, every `exec.Command` spawns a console window unless configured with `shellrun.SetProcGroup` or
  `shellrun.HideConsole` (`TestNoConsoleWindow` enforces this).
- Which shell to use when none is set, signalling a process group and keeping only the start of a child's output are
  written once, in `internal/shellrun` (`Default` / `System`, `KillGroup` / `SignalGroup`, `Capped`).
  `TestOneDefinition` there fails when a system shell's path, or a negated pid at a `kill`, is written anywhere else.
  `SignalGroup` refuses pids below 2: `kill(0)` signals Grove's own process group and `kill(-1)` every process it may
  signal.
- A process group still exists while a member that has exited hasn't been waited for: `kill(-pgid, 0)` succeeds on a
  zombie. Waiting for a group to be gone (`KillGroup` with a grace) only ends early while something is in `Wait`, as
  `exec.Cmd` is.
- `SIGTERM` to a process group can miss a child of a shell that traps `SIGTERM`: between `fork` and `exec` the child
  still has the shell's handler, which only notes the signal, and `exec` then drops the note. Under macOS's `/bin/sh`,
  `trap 'exit 0' TERM; sleep 300 & echo $!; wait` signalled as soon as the pid was printed left the `sleep` alive in
  40 of 40 runs (0 of 40 without the trap). Ending a group for certain takes the `SIGKILL` after the grace.
- `git.Run` can return both output and an error: always inspect `err`, not whether output is empty.
- Always compare repo/worktree paths with `git.SamePath` / `git.Under` (resolving `/var` → `/private/var` and case).
- `git log --follow` drops pre-rename commits when combined with `--grep` / `--author` (filter in Go via
  `MaxFollowSearch`), and `--follow --skip=N` counts walked commits rather than matched ones (read from top and slice).
  Plain `git log --skip=N --date-order` re-walks the full history every page (list hashes once and page via `git.LogNext`).
- The commit graph requires `--date-order` (chronological order breaks forward-only lanes on rebases/clock skew).
  `graph.Lanes.Next` mutates the previous `Row.Edges` backing array on merges (don't copy/sort `Edges` prematurely), and
  `Reserve` works only before the first `Next` (reading HEAD inside the same background job).
- Check `<common dir>/worktrees` before running `git worktree list --porcelain -z` (skip unknown porcelain keys), and
  compute per-worktree status / ahead-behind (`WtInfo`) only while `wtTracked` (Worktrees expanded, or collapsed while the
  group header shows a state) to avoid ~90 git commands on idle multi-worktree repos.
- The watcher must allow `.git/worktrees/<name>` (and `reftable/`) through so external worktree adds/switches reach the
  main repo, while ignoring deeper paths like `logs/`.
- A watcher hint for `.` (an entry at the top of the repository changed) replaces every other hint of its batch, the
  ones under `.git` included, so whether git changed is then read off a fingerprint of the git directory
  (`gitStamper`). The fingerprint must see everything the ignore rules let through: every directory under `refs/`
  (`feature/x` and `origin/main` live one level below `refs/heads` and `refs/remotes`), `worktrees/<name>` and its
  `reftable`, not just the first level.
- Arguments after `--` are pathspecs (`[id]` matches `i`, leading `:` is magic): always pass `--literal-pathspecs`
  (`onPaths`). Address index entries as `:0:path` (`indexSpec`), because `:1:foo` parses as conflict stage 1.
- Git silently overwrites ignored files (`.env`) on switch, merge, pull and hard reset: switch uses
  `--no-overwrite-ignore`, hard reset lists overwrites, merge/rebase/cherry-pick/revert pre-check (`keepsIgnored`), and
  `pullOp` splits fetch + check + merge/rebase (`git.AfterFetch`).
- User Git config alters what `git log` lists and prints (`log.showSignature`, `i18n.logOutputEncoding`, `log.decorate`,
  `log.showRoot`, `log.follow`); override in `git.Run`'s `readConfig`. To look for more, run the tests with
  `GIT_CONFIG_GLOBAL` pointing at a file that changes everything (and `-count=1`: go test caches past that variable).
- Git's English messages also drift across versions even under `LC_ALL=C` (e.g. `--autostash` wording in Git 2.55 vs
  Apple Git): test both texts (`TestAutostashKept`).
- `git reset` without a path ends a merge, cherry-pick or revert that is waiting for its commit (it deletes
  `MERGE_HEAD`): to unstage everything, reset the pathspec `:/` instead (`OpsMod.UnstageAll`).
- `git worktree prune --dry-run -v` prints to stderr (use `RunOp` combined output, not `git.Run`).
- Resolving a conflict to match HEAD stages nothing (`Staged == 0`); `app.MergeReady` still allows committing a merge.
  Multi-step ops (`merge`, `rebase`, `cherry-pick`, `revert`, `--continue`, `--skip`) exit non-zero when stopping on the
  next conflict, while `git rebase -i` exits **0** when stopping at an `edit`: read what is in progress from the repository
  (`Op.Halted`), not from the exit code or the output, and keep the todo / message files until `Rebasing` ends.
- `rebase-merge/msgnum` and `end` count `exec` lines too; count the commits in `done` and `git-rebase-todo` yourself.
- `MERGE_MSG` of a pull names a URL and the branch over there ("Merge branch 'main' of …"). For `origin/main`, ask
  `for-each-ref --points-at` which remote branches are at that commit, and leave `origin/HEAD` out.
- When uncommitted changes conflict on their way back (`--autostash`, `git stash pop`), Git exits 0 or 1, nothing is in
  progress, `git status` lists unmerged files, and the stash is kept. There is nothing to continue or abort.
- `git cherry-pick --continue` refuses an empty commit, so a pick that is already there can only be skipped.
- `git commit`, `merge`, `fetch`, `rebase` … start `git maintenance run --auto --detach` when they finish, and the
  detached process is still in the repository after the command has returned (it removes
  `.git/objects/maintenance.lock`). Listing a directory right after such a command can list a file that is gone by the
  time it is read. Temporary repositories from `testutil` turn it off in their config (`maintenance.auto=false`).
- `--numstat -z` emits `added\tdeleted\t\0oldpath\0newpath\0` for renames (`parseDiffTree` parses `--raw` + `--numstat`
  together). Untracked files from `stash -u` live in parent `^3` (inspect `%P` first; never construct `stash@{n}^3`
  blindly).
- `git restore` ignores submodules (gitlink mode `160000` in `ls-tree`): use `git submodule update -- <path>` only when
  `Change.Sub` contains `C`.
- `git add -N` creates an empty index entry (`.A`, or `.R` / `.C` on unstaged rename/copy) that `git restore` would
  empty: `discardWayOf` distinguishes them. One such entry also makes every `git stash push`, `pop` and `apply` fail ("not
  uptodate. Cannot merge."), whichever files they are about: take the names out of the index first (`dropNames`), and put
  them back after (`backNames`).
- `git stash push -- <path>` doesn't know a path that is gone from the index (a staged deletion, the old name of a staged
  rename), and by then it has already stored half a stash: unstage those paths first. With nothing to stash it exits 0, so
  compare `refs/stash` before and after. Changes inside a submodule are never stashed.
- `git worktree add -b new origin/main` makes `new` track `origin/main` (`branch.autoSetupMerge`), and a push would go
  there: pass `--no-track` when the remote branch is only the starting point.
- `git worktree remove` refuses a worktree with an initialized submodule unless forced, also when it is clean; a locked one
  needs `--force` twice. Forced, it checks nothing and deletes the submodules' own repositories
  (`.git/worktrees/<name>/modules`) with their unpushed commits and stashes: look into them first (`git/wtsubs.go`). Files in
  the folder of an uninitialized submodule don't show in `git status`, and are deleted without a word even unforced.
- A submodule's repository has `core.worktree` in its config, and every git command in there fails once that folder is gone
  ("cannot chdir"): pass `--git-dir=. --work-tree=.`.
- `git ls-files -s --others` mixes `mode sha stage\tpath` (tracked) with bare paths (untracked); `Readlink` only
  `Links` + `Others`, never all 50,000 entries. `git ls-files --ignored --directory` lists untracked dirs holding only
  ignored files with trailing `/`. `git check-ignore` exits 1 when *none* are ignored (not an error).
- `askpass`: test packages running `RunOp` / clone must handle askpass mode in `TestMain` or git credential prompts
  re-exec the test binary recursively. Keep the script/socket in `os.TempDir()` (quoted with `shellQuote`, under macOS's
  104-byte `sun_path` limit, never in `Application Support`) and pass `GIT_ASKPASS` only in write-op `cmd.Env`.
- Wrap self-written error text in `humanErr` before `Fail`, or `git.Explain` will match substrings like `index.lock`
  inside your message and replace it.
- A hook that starts something in the background without redirecting its output (`ctags -R . &` in `post-commit`) leaves
  the pipe to Git open after Git has exited. `exec.Cmd` then returns `exec.ErrWaitDelay` for a command that succeeded; reading
  `StderrPipe` to its end before `Wait` hangs until that process ends. Give `Cmd` a writer, let `Run` do the waiting, and
  ask `shellrun.Succeeded(err)`, never `err == nil`. A process that is just being started elsewhere can hold the pipe
  too: until its `exec` finishes it has a copy of every descriptor, and macOS checks new binaries for seconds there.

## File tree and file system

- Temp dirs live under `/var` while the system reports a process's folder as `/private/var`: `EvalSymlinks` both sides before comparing.
- Copy dragged folders with `copyIn` / `copyDir` / `copyNode` (preserving symlinks and exact mode bits after umask),
  never `os.CopyFS` (which fails on symlinks and strips non-exec permissions).
- Incremental tree refresh (`app/treediff.go`): background `treeDiff.run` must not touch the main thread's tree (it
  reads the copy from `files.Tree.Snapshot`); deleting the last file removes the directory unless `AddEmpty` records it
  first; when replacing a file with a symlink in tests, `os.Remove` first (`os.WriteFile` writes through symlinks).
- macOS FSEvents and `os.ReadDir` report decomposed Unicode (NFD), while Git reports composed (NFC) via
  `core.precomposeunicode`: `files.Tree.Diff`, `linkRepo` and `fuzzy` normalize comparisons.
- `files.FindEmpty` descends into submodules and nested repos (`dropNested` filters them); ignored directories sort after
  regular directories and before files.
- `fuzzy` needs original case for word-start bonuses (don't `ToLower` before scoring); file tree uses `MatchPath` /
  `ScorePath` (`name == 0` means root file) and keeps only the top 500 in a heap (`topHits`).
- `go/parser.ParseFile` returns a usable partial AST even when `err != nil`: keep it for outlines.

## Encoding and search

- `search.Match.Len` stops at end-of-line while `Span` covers the full multi-line match: use `Len` for display and
  `Span` for replacement/verification.
- `pickCJK` (`internal/textenc/textenc.go`) cannot rely on GB18030 decoding alone (Shift-JIS and EUC-KR decode as
  mojibake without U+FFFD): it scores full-width kana (`U+3040–U+30FF` only), Hangul and Big5 byte distributions, and
  skips losing candidates (`cannotWin`). Run `TestDetectCJK`, `TestDetectCorpus`, `TestDetectUTF16NoBOM`, `TestPickSkip`
  and `TestKanaHangulMost` before tuning thresholds.
- Ask `textenc` what a BOM, a line break and a file's line ending are (`BOM` / `BOMLen`, `LF`, `LineEnding`) instead of
  writing it out: a lone `\r` is a line break (the editor buffer and the LSP specification both say so), and line
  breaks put into a file that isn't open take the ending most of its lines have, not `\r\n` because one line has it.
  Copies of these rules drifted apart before (a lone `\r` dropped from language server edits, CR-only files given `\n`
  by Replace All). Read a file that isn't open with `docs.DiskText`, which gives the text its buffer would have
  (the hover of a declaration in a GBK file used to show its comment as raw bytes). `LineEnding` is not what the editor
  gives a new line: the buffer follows the line being split, which is the same thing only where a file's lines end alike
  (`TestNewBreaksInUniformFile`).
- Not all valid GB18030 sequences round-trip (`0x80` → `€` → `A2 E3`): editability is checked by re-encoding
  (`Lossy` / `Writable`), not by encoding name; BOM-less UTF-16 stays read-only.
- `search/advanced.go` (`regexp2`): use `FindStringMatch` (not `FindRunesMatch`) for byte offsets, set
  `OptionMaintainCaptureOrder()` to match RE2 group numbering, and route only RE2-incompatible advanced syntax to
  `regexp2` (backtracking can hit `MatchTimeout`).
- Go's `regexp` is linear per match, not per file: `FindAllIndex` with `x[\s\S]*y|x` on a file of `x` is quadratic and
  can't be interrupted. `search.eachRE` walks matches through `ReplaceAllFunc` and leaves by `panic` when the file's
  time is up. Restarting a search in the middle of a text changes what `^`, `\b`, `\B` and `\A` see; a line start is
  the one place where the first three see the same as at the start of the text (`resumeAt`).
- `snippets.parse` recurses once per nested placeholder, and a goroutine stack overflow can't be recovered: a completion
  item with 700,000 nested `${1:` ended the process. Nesting stops at `maxNest` (100).
- `Settings` contains maps (`Formatters`, etc.): compare with `reflect.DeepEqual`, not `==`.
- Search result updates (`app/searchfollow.go`) must only bump `ver` on changed files (unnecessary bumps invalidate
  in-flight `"Replace all?"` confirmations) and keep `(repo order, path)` order via `splice`.

## Copy and i18n

- `TestCatalog` collects only string literals containing Chinese characters: punctuation/format strings without Chinese
  (`"%s：%s"`) bypass the catalog and leak full-width punctuation into English. Indexed placeholders (`%[2]s`) are
  forbidden so English keeps the Chinese argument order.
- Each Chinese string has one English translation: lowercase operation names (`"变基"` → `"rebase"`) and capitalized
  button labels (`"开始变基"` → `"Start Rebase"`) must use distinct Chinese keys.
- Use `ui.withWhy` for disabled reasons and `app.Tip` for shortcut parentheses; never assemble localized parentheses by
  hand. Tests switching language must restore `i18n.Set("")` in `t.Cleanup`.
- Compute time-dependent expectations (`LocalStamp`, relative times) using the same helper function so tests don't fail
  across midnight.

## Memory and performance

- Idle Go apps don't trigger GC until the 2-minute forced GC, leaving burst garbage in `phys_footprint`; `app/memtrim.go`
  runs `debug.FreeOSMemory()` centrally 5 s after beats settle rather than sprinkling calls across jobs.
- **Heap peak matters more than post-GC size**: Go releases pages with `madvise(MADV_FREE_REUSABLE)`, which on macOS
  (observed on macOS 27.2.1, Apple Silicon) often leaves `phys_footprint` unchanged even after `FreeOSMemory()` (whereas
  `munmap` lowers it reliably). Compare `runtime.MemStats` (`HeapAlloc`, `HeapReleased`) with `footprint`, measure
  multiple runs, and avoid large temporary buffers (`docs.ShrinkPhoto` avoids 195–390 MB intermediate RGBA buffers).
- Never call `Bitmap.ReleasePixels` on visible images: mygo drops GPU textures after 2 s idle (0.5 s when covered),
  forcing 0.1–0.5 s main-thread re-decodes on wake. Keep scaled bitmaps (`ui/bitmaps.go`).
- `ui.FontFamilies()` asks Core Text about every installed family: 60–70 ms on the main thread with 270 families, and over
  200 ms on a background thread while the app is launching (measured; it runs on slower cores and competes with the launch),
  so "list them early in a goroutine" makes the first window later, not sooner. `fonts.Remember` uses the font chosen at the
  last launch (`monoFont` in state.json) and checks it a second after the window is up.
- A font registered from memory is read in place for as long as the app runs, so bytes from `os.ReadFile` stay in Go's heap:
  5 MB for the two bundled faces, about 7 MiB of `phys_footprint` with the collector's headroom. `fonts.Load` maps the files
  read-only instead (`fileData`); file-backed pages aren't counted, and `runtime.Pinner` leaves a pointer outside the heap
  alone.
- Replacing the menu bar (`mygo.App.SetMenu`) is not free: 2–5 ms on the main thread, and up to 26 ms right after the
  window first shows (measured over six launches). Forcing a rebuild on every `OnFocus` meant three builds per launch and
  one every time the user came back from another app. Rebuild when the signature changes or another window built the menu
  bar last (`menuStale`), and change single items in place (`syncItems`).
- Each active window holds 3 Metal drawables (~87 MB at 1920×992 @2×) plus driver memory, dropping to 1 drawable only
  after 2 s without a frame (covered windows draw nothing and drop to ~63 MiB, invalidating idle comparisons). Startup
  peaks (~200+ MiB) are drawables, not Go heap, which is why multi-window restore spaces windows by `Process.RestoreGap`
  (2.5 s, `TestRestoreGapDefault`).

## Markdown preview rendering

- Register the `wbrender://` protocol (`render.Register()`) before creating any window, and create the headless
  `mygo.WebView` without mounting a `ui.WebView` element. Call `Page.EvalContext` only from background goroutines.
- Mermaid must use `htmlLabels: false` (including `flowchart.htmlLabels`): `foreignObject` taints `<canvas>` and makes
  `toDataURL` throw `SecurityError`. With `htmlLabels: false`, Mermaid 11 and 12 lay out mindmap circular root text
  (`((root))`) rightward from center; `polish` in `internal/render/assets/page.js` re-centers it
  (`text-anchor="middle"`).
- MathJax 4: wrap `TexError` in `Error` (`tex.formatError`) so `EvalError` isn't `[object Object]`; pad SVG bboxes;
  disable `enrich`, `speech` and `braille` inside `options.menuOptions.settings` (top-level flags are overridden and try
  to fetch missing `sre/speech-worker.js`); set `svg.linebreaks.inline: false`; bundle dynamic font chunks under
  `mathjax/fonts` (`TestAssetsPresent`).
- `ui.ParseSVG` draws `<text>`, markers and `<image>`s holding a `data:image/svg+xml` URL (shields.io's logos), but
  leaves out patterns, filters, `<textPath>` and any other `<image>` (a PNG data URL, an external file) without failing:
  such an SVG draws natively with parts missing instead of falling back to WebKit. `internal/render/svg_test.go` keeps a
  badge with an embedded logo in view across mygo upgrades.
- Embedded `.js.gz` scripts (18 MB → 5.6 MB) are decompressed manually in `web.go`'s `assetHandler` (`mygo.FileServer`
  does not gunzip).
- In `internal/gmd`: call `Options.Refresh` after mutating plain `Options` fields or hooks; wrap lazily created
  `ShareSelection` subviews (`<details>` bodies) in `gmd.Later` or `"Copy as Markdown"` omits them; OR in
  `parser.ExtDollarMath` explicitly; clamp chunk last-block ranges to the next chunk's first line; enable
  `Overflow(ScrollX)` on tables only when content exceeds viewport width (inside `ScrollX`, `Fill` / `MaxWidth` resolve
  against infinite width); compute min-content by splitting at spaces/hyphens/CJK (`ShapeText` at 1 pt breaks mid-word);
  guard side-preview scroll sync with `a.Ed().EditorShown` so a hidden editor doesn't pull the preview back.
- **A full-width mark pulls what follows it closer when it comes from a fallback font.** Core Text tightens the text
  after "：" or "，", but mygo lays out the background of the next span without that, so the text of a code chip sat at the
  left edge of its own background, with the room left over on the right. Turning kerning off on the mark doesn't help: `FontFeatures` only
  works on a whole paragraph, a span drops it. Writing the mark in the Han font itself, instead of leaving it to the
  fallback, gives both the same width (`loosen` in `spans.go`, `TestCodeChipEven`).
