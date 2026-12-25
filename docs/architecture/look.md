# Appearance and localization

[← Architecture overview](../architecture.md)

The look of the window, frosted-glass overlays, accent colors and list selection, UI zoom, the app icon, and Chinese / English localization. For custom shortcuts, see [app.md](app.md#custom-shortcuts).

## Surfaces, colors and controls

### One look

Grove has one look, modeled on the Light 2026 / Dark 2026 themes from VS Code 1.147 on: opaque flat surfaces that touch,
with lines between them. There used to be a second one (rounded cards on a window backdrop, optionally translucent); every
helper had two branches and every change had to be judged twice, so it was removed. Keys it left in state.json (`look`,
`backdrop`, `material`) are ignored on load.

The surface colors are in `ui/look.go`:

| | Light | Dark | Used for |
|---|---|---|---|
| `sideBg` | `#F5F5F7` | `#1B1C1E` | Title bar, sidebar, status bar, right panel, header of the bottom panel |
| `editorBg` | `#FFFFFF` | `#141517` | Editor groups and terminals |
| `lineColor` | `#E0E0E4` | `#303236` | Lines between areas |
| `overlayBg` | `#FAFAFD` | `#202122` | Everything that floats: tooltips, popups, dialogs, the Command Palette |
| `floatLine` | `#E0E0E4` | `#44464B` | The edge of what floats; the dark one is a step brighter, as a shadow hardly shows on near-black |
| `activeLine` | black | body text | The line that marks the current one: on **top** of an editor tab, at the **bottom** of the sidebar's view switcher and of the bottom panel's titles |

There is no number for a color outside the files that define them: `TestColorsInPlace` allows color literals and
`.Alpha(…)` only in `tones.go`, `look.go`, `accent.go`, `floats.go`, `codetheme.go` and `fileicons.go`. A view takes a
name from the lists below.

**Text and icons** have five levels:

| | Light | Dark | Used for |
|---|---|---|---|
| `Palette.Text` | `#1E1E21` | `#D2D2D5` | What you read |
| `Palette.TextMuted` | `#5E5E63` | `#A0A0A6` | What stands next to it: branches, folders, notes |
| `faintInk` | `#69696E` | `#93939A` | Still read, but last: times, hashes, placeholders, shortcuts. Not in rows that can be selected, where the gray behind it takes the contrast away; those use the secondary color (`mutedText`) |
| `faintIcon` | `#808086` | `#7A7A81` | Not read: the `›` in a path, fold arrows, the large icon of an empty area |
| `offInk` | `#A0A0A6` | `#5E5E64` | What can't be clicked |

`TestToneContrast` and `TestLayerContrast` hold the readable ones to 4.5:1 on every surface they are used on.

**Gray fills** have five steps, `gray(t, step)`, black in the light theme and white (4/3 as strong) in the dark one:

| Step | | Used for |
|---|---|---|
| `grayRow` | 4% | A hovered row, notes, a group of settings, a disabled button |
| `grayHover` | 6% | A hovered button, the groove of a segmented control, inline code |
| `grayOn` | 8% | A switched-on toggle, chips, secondary buttons |
| `grayPress` | 12% | A pressed button, a search match |
| `grayNow` | 16% | A switched-on toggle being pressed, the current search match |

**How a change of theme reaches the views**: color helpers take only the theme, not `App`. `followTheme` (`ui/accent.go`,
called once when each window is built: main, Settings, About) watches the accent color, overlay opacity and system
preferences; when one changes it builds fresh light and dark themes, runs `applyAccent` on both and hands them to mygo
(`SetThemes`). The theme is part of `lookKey`, so windows rebuild ([ui.md](ui.md#when-the-window-is-rebuilt)) and colors
are read once at build time. `applyLook` (called by `applyAccent`) puts in the status colors (`applyTones`, see
[Status colors](#status-colors)) and swaps text colors, line colors, `Surface` (input/dropdown backgrounds),
`ScrollbarStyle`, and `Inverse` / `InverseText` (for light tooltips and notification bars).

### Status colors

Color says two things: how the code changed, and what has stopped and needs a decision. The whole table is `ui/tones.go`:

| Color | Means | Drawn as |
|---|---|---|
| Amber | Stopped until you decide: a merge or rebase stopped halfway, conflicts, a file changed on disk and you have to choose | Only `alertBlock` (a filled block with words in it) and `barAlert` (a bar's tint under body-colored text); never as text or a small dot, which red-green color blindness can't tell from red |
| Blue (`modifiedColor`, `#1F5FA8` / `#7DB0E8`) | Modified, renamed; theirs in a conflict | `M` / `R`, file names, the dot on a folder with changes, the bar next to a line number |
| Green (`Success`, `#146B34` / `#5DBB7B`) | Added, untracked; ours in a conflict | `A` / `?`, file names, `+12`, added lines |
| Red (`Danger`, `#B3261E` / `#F5857B`) | Deleted, failed | `D`, `−4`, deleted lines, error messages |
| Ink (body text) | Where you are | The bar on the selected row of the list with the keyboard, the current tab's line |
| Gray | Everything else: branches, paths, times, counts, "Running", "To review", "Ready to merge" | Text |

- A clean repository draws nothing, repositories have no colors (names are written out), and search matches are a gray
  background (`grayPress`) with bold text.
- **Diffs and the marks beside the code use the same three colors** as the letters in the file tree: the bars next to the line
  numbers, the minimap and scroll bar, both kinds of diff, inline changes and conflicts. A changed line is filled with
  `changeLine` (12% light, 14% dark), the words that changed in it with `changeWord` on top (18% / 24%), so the three weigh the
  same. The common ancestor of a conflict is gray.
- In the file tree, in the Git panel and on the start page the name of a changed file has its color too (`statusName`; the setting
  `treeNoStatusColors` turns both off). In history every row is a change, so only the letter and the counts are colored.
- The theme's `Warning` isn't used: it is yellow too. `TestAmberOnlyAlerts` scans the sources for it and for amber outside
  `alertBlock` / `barAlert`. `TestToneContrast` holds every color used as text to 4.5:1 on the sidebar, the
  editor, a hovered row and a selected row, in both themes.
- Danger buttons have their own fill (`dangerFill`), since the dark theme's `Danger` is a light red meant for text. For the
  same reason the accent color used as text, an icon or a thin line is `accentInk`: in the dark theme the default Black is a
  mid gray made for white text on top, and turns into the body color there.
- Token colors and diagnostics' squiggles are not part of this: they stay the Light+ / Dark+ ones (`ui/codetheme.go`), and so
  do the terminal's sixteen colors. The Markdown preview takes its colors from here (`mdColors`): code blocks have the
  editor's token colors, the fills are gray steps, and the note / tip / caution boxes are the blue, green and red above. Its
  links are `accentInk` and always underlined, as the default Black is the color of the text around them.

### Layout, scrollbars, lists and code colors

- **Layout**: areas touch, and the handles that resize them (`resizer`, `grabW` 6 wide) lie across the line between
  them. The title bar says where you are (workspace, path, branch), the status bar what is going on (changes, problems,
  running Git commands, the file's own facts); nothing is written in both. The title bar is 38 pt (`barHeight`),
  `TitleBarHidden`, laid out around `TrafficLights`; its branch button (`headButton`) is flat and Quick Open mirrors
  the command center (`quickOpen`). What it holds depends on the window's width alone (`titleFit`): buttons go first
  and names last, the path gives up directories, then the repository, and only then shortens the file name in the
  middle (`crumbFit`, `fitName`). `TestTitleBarFits` measures it at every zoom step. Everything you can click there is
  `toolSize` high (`titleButton`, `toolStyle`), an icon on its own is `iconTool`, one beside text `iconRow`, a chevron
  `iconInline`; the workspace's name is `bodyFont`, the rest `noteFont`. Gray only ever means the pointer is there: an
  open panel has its part of the icon filled (`panelToggle`). While another window or app has the keyboard the whole
  bar is drawn at `offWindow` (`Context.WindowActive`). Everything in the status bar is a `statusItem`: as tall as the
  bar, `capFont`, regular weight in gray; what can be clicked gets the same gray under the pointer, what can't doesn't
  react, and only what waits for you (unsaved, conflicts, half a chord) is heavier (`statusUrgent`). Things that come
  and go are on the left of things that are always there (`TestStatusBarItems`). Before every beat and on window
  resize, `fitPanels` (`ui/panelfit.go`) calls `workspace.Panels.Fit` to keep the editor area at least `mainMinW` ×
  `mainMinH` by shrinking open side/bottom panels proportionally (below minimums only at extreme zoom, capping the
  editor at half the window) and records handle limits in `winState.room`.
- **Scrollbars**: `scrollbarLook` is 10 wide, square, flush with both ends, transparent track, 25% gray thumb (40% hover,
  55% drag). The ged Diff overview ruler is 14 wide.
- **Sidebar and lists**: rows run the full width with square selection blocks and `guideColor` indent guides (other levels at
  40%) drawn over hover/selection without gaps (`TestTreeHoverGuides`); what a filter matched is only bold (`hitText`), and
  outline symbols take VS Code's `symbolIcon.*` colors (`symbolColor`).
- **Code colors**: `fullCodeTheme` (`ui/codetheme.go`) has the Light+ / Dark+ token colors and the 2026 UI colors; changed
  line numbers in a Diff stay uncolored (`PlainNumbers`); editor selection / matching brackets / find matches overlay
  `accentTint` (`#D4D4D4` in dark mode when the accent is gray).

### Overlays, menus and tooltips

Everything that floats has one look, `floatLook(el, kind)` in `ui/floats.go`: `overlayBg`, a 1 pt `floatLine` edge, a corner
radius and a shadow. The kind only says how big it is:

| Kind | Radius | Used for |
|---|---|---|
| `floatTip` | 6 | Tooltips (`tipStyle`, always opaque) |
| `floatPanel` | 8 | Menus, completions, signature help, hover, the rename box, the Code Actions menu and inline changes, the card of a commit, the find bar, notifications |
| `floatDialog` | 12 | Dialogs, the Command Palette, the ⌃Tab list |

- What lies directly on content (sticky rows, the × of a split) has no edge, only `shadowLow`. Shadows are written nowhere
  else (`TestOwnedLooks`), and the layer under a dialog is `scrimColor`.
- **Tooltips**: `applyLook` sets `Inverse` / `InverseText` to the overlay background and body text, so tooltips and
  notifications aren't inverted blocks.
- **Popup menus**: across every window, context and button menus use mygo's native `PopoverMenus` (see
  [ui.md](ui.md#context-menus-and-button-menus)). `MenuLook` gives them, their submenus and the terminal's menu the look of
  a `floatPanel` (`menuLook` in `floats.go`) and separators in `floatLine`; a menu only takes a style, so it isn't frosted. No
  menu is wider than `menuMaxW`. The list of a `selectBox` looks the same: `ui.SelectNamed` has no way in, so it is put together
  from `ui.SelectBase`. The context menu of a text field keeps mygo's look, for want of a way in. In a menu, red is for
  what asks in red (`AskDanger`), nothing else. The menu bar, the Dock menu and dialogs of the system are drawn by macOS.
- **Frosted glass (`ui/frost.go`)**: `floatLook` puts the background in with `frostFill(el, bg)`. When Reduce
  Transparency and Increase Contrast are off and opacity is below 100 (`Settings.Frost`, JSON `frostOpacity`, 50–100,
  default `DefaultFrost` 80), `frostMaterial` blurs what was drawn underneath via `glass.Blur{Radius: frostBlur}` and lays
  `bg` at `frostAlpha()` on top; otherwise it falls back to opaque `bg`.

### Dialogs

`dialogFrame` (`ui/dialogframe.go`) draws every one, so they only differ in what they say:

- **Two widths**: `dlgWidth` 420, and `dlgWide` 480 where Git's own words, a long path or an address has to fit.
- **The title is the question**, with the repository in front when there are several. English titles are in sentence case
  ("New branch"), like the sentences around them; buttons and menu items stay in title case.
- **Red is for what can't be got back** (`dlgDanger`: lost data, a changed remote, rewritten history: exactly what goes
  through `AskDanger`) and for something that failed (`dlgError`). Asking whether to save, or before closing a terminal
  that is busy, is a gray question mark.
- **The top edge stays where it opened.** Its height is measured once, on opening; an error under a field or a command
  that takes a second line only makes the dialog grow downward.
- **The command preview** (`dlgCommand`) is there from the start, with `…` for what isn't filled in or can't be used yet. It
  takes up to two lines, then gives up its middle; the tooltip has all of it.
- **Paths** are written with `~`, and a field too narrow for one (`pathField`) shows its end until you type in it.
- **What you copy has a block of its own** with Copy in it (`dlgOutput`: Git's error, a command to run in a terminal), or a
  button in the footer when it is one line among others (`dlgFacts`, the host's fingerprint). The dialog stays open.
- **Keys**: `⏎` is drawn on the button it presses, `Esc` is in Cancel's tooltip.

`TestDialogsFit` opens each of them in the smallest window, in both languages, with one repository and with several, and
measures: nothing leaves the panel, no buttons overlap or wrap, the top edge holds while typing.

### Settings

What a page of the Settings window looks like (how it is put together is in [state.md](state.md#the-settings-window)):

- **One column.** A page is at most `setPageW` 720 wide and starts at the left, so a name and its control stay together in
  a wide window. Every dropdown, field and number is `settingCtlW` 240 wide and shares both edges; switches end on the same
  line. `TestSettingsColumn` measures every page at three widths, in both languages.
- **Blocks.** Rows sit in cards with a thin line between them. A page with several blocks titles each of them, a page with
  one titles none (`settingsGroups`, `TestSettingsGroups`).
- **Units are in the field**, gray, after the number (`13 pt`, `10 MB`), not in the setting's name.
- **A setting that is a list** (terminal profiles, web hosts) has its description on a full line, one row per entry and the
  button that adds one at the end (`settingField.list`). What most entries leave empty is behind "More", and written in
  gray under the row once it is filled in.
- **A description says what the name doesn't**: what it affects, when it applies, the default where that isn't visible. One
  sentence without a period; how it works inside goes into these pages, not into the window.
- **A long table starts with what you use**: the formatter and linter tables show the languages of the workspace and those you
  changed, the others behind "%d more languages" (`toolTable`, `others`). What is running code of a repository is said first and
  in full ink (`lspWarns`).
- **What you changed is marked**: a short bar (`settingField.mark`) in the card's left padding, gray, because it says "not the
  default", not "look here". "Restore Default" is on the line of the name, gray too, and only while the pointer is on the row
  or the keyboard on the button (`resetButton`). A table marks and restores each of its rows by itself.
- **On is the primary color**: `switchBox` and `checkBox` fill with it, light with a dark knob or tick in the dark theme
  under the Black accent, like the primary button.

### One scale, one of each control

Sizes and controls come from a short list; a number or a second copy in a view fails a test.

- **Font sizes** (`ui/widgets.go`): `capFont` 11 (counts, times, shortcuts, status bar), `noteFont` 12 (notes, branches, group
  titles, search fields, banners), `bodyFont` 13 (body text, buttons, inputs), `titleFont` 14 (the palette's input), `headFont` 20 (page titles). Editor, terminal and Markdown sizes are the user's settings.
- **Heights** come in five steps: `barHeight` 38 (title bar), `headerHeight` 32 (every panel header: the sidebar's row of
  tabs, tab strips, the history and bottom panels), `stripHeight` 28 (bars, toolbars of a tab, rows of the Command Palette and
  the settings navigation, a repository in the file tree and the Git panel), `sideHeadH` 26 (group titles, worktree rows) and `treeRowH` / `histRowH` / `statusHeight` 22 (rows, the status bar; commit graph nodes are centered in it,
  `graphNodeY()`).
- **Lines of the sidebar**, the same on all four pages. A row is an arrow in a 16 square, a gap of 6 and the text. The
  outermost arrow starts at `sideArrowX` 6, so its text, and the icon of a row without an arrow, are at `sideRowX` 28. One level
  further in is `treeStep` 10 (`treeIndent(level)`: the file tree, the outline, the groups under a repository in the Git panel);
  in the Git panel the rows of a group start under its title. A line of text without an arrow (the search summary, a note) starts
  at `sideTextX` 12, which is where the drawn arrow is; boxes are 8 from both sides. Arrows are `iconRow`, file icons `iconTool`.
  On the right everything you see (text, a count's pill, the icon in a button) ends at `sidePadR` 8: a button is wider than its
  icon, so `rowTools` / `endTools` let it stick out. Once the list scrolls, its scrollbar lies over the end of the rows and takes
  the clicks there: `rowTools`, `endTools` and `hotActions` take the row's `listLook` and move the buttons to the left of the bar
  (`listLook.room`, `TestRowButtonsClearOfBar`); counts and letters stay where they are. `TestSideLines` measures the ink on screenshots of each page, with one
  repository and with two.
- **The panels' edges**: two areas are always separated by one 1 pt line, and what you drag (`grabW` 6) lies over it instead of
  beside it, so rows and their fill reach the line. The strips of the sidebar, the history panel and a bottom panel on the right
  lie over the panel; the one above the bottom panel is centered on the line, so it doesn't cover the buttons of the header.
  No panel paints a background of its own (`panelCard`): the line under the title bar shows through, also above a maximized
  bottom panel, and meets the lines beside the panel. Between the halves of a split `drawSplitNode` draws the line
  (`splitLine`, terminals) or lets the borders of the two editor groups lie on each other (`splitCards`). In a split terminal
  the pane the buttons act on has a line on top, `activeLine` with the keyboard and `offInk` without, like the current tab of
  an editor group. `TestPanelLines` counts the pixels.
- **The history panel** uses the sidebar's lines: text starts at `sideTextX` without a graph and at `sideRowX` beside a graph of
  one lane, whose dots are where the sidebar's arrows are; everything ends `sidePadR` from the right. `TestHistLines` measures it.
  Four more rules hold for it. The title says where you are looking ("History", the repository when there are several) and
  doesn't change with the filters. A pill is something you can take away, and what a pill says is written nowhere else. An
  entry is one `treeRowH` line, a commit, a saved version or a file alike; the rest is on the card that opens on hover, or
  under the row once it is expanded. Nothing stays put under the list: what there is to say about it is its last row.
- **Spacing** is 2, 4, 6, 8, 12, 16 or 24, and **weights** are 400, 500 and 600. Something else (a point to line up the ink, a
  margin computed from the window) gets a named constant that says why, next to where it's used. `TestSpaceSteps` fails on
  any other number, and on a row height written as one.
- **Corner radii**: `tinyRadius` 3 (highlights inside a line), `ctlRadius` 6 (controls, rows), `cardRadius` 8, `dlgRadius` 12,
  `pillRadius` for capsules. `TestVisualConsts` fails on a literal in `FontSize(…)` or `Radius(…)`.
- **Text buttons, inputs, dropdowns** (`ui/controls.go`): `pushButton(label, kind)` (plain, primary, danger) and its two uses
  `dlgButton` and `bannerButton`; `linkButton` and the quieter `textButton`; `textField`, `textArea`, `searchBox`, `selectBox`, `checkBox`, `switchBox`,
  `boxedField` for an input with small buttons inside its right end (the search box and the find bar with their three toggles, the replacement and
  "Replace All"), and `rowField` for renaming in a row. In a line of controls they are all `ctlHeight` 28 high, 22 in a bar, and an input shows
  its border without focus too (`fieldLine`). A disabled button of any kind is `buttonOff`: a 4% fill, a thin line, faint text.
- **Chips** (`pill`, `chipLook`): a count or a word, and labels with an icon (a branch, a tag, a filter), 18 high, `grayOn`,
  `capFont`. Anything else is plain text; only what has stopped gets a block (`alertBlock`).
- **An empty area** (`message` / `messageBad`): a large faint icon, a title, one line that says what to do, and buttons if there
  is something to press. An empty workspace says so once, in the middle of the window, on a page built like the start page
  (`emptyPage`): the ways to open something with their shortcuts, then the recent workspaces, gray where the disk doesn't have
  them. The pages of the sidebar and the history panel only say that no folder is open yet (`emptySide`).
- **Bars** (`ui/bars.go`): every strip across a panel is `barLook(tone, under)`, at least 28 high. The tone says what it is about:
  `barNote` (gray: read-only, a snapshot, how to use it), `barAlert` (amber: needs a decision, e.g. changed on disk, a merge
  stopped halfway, conflicts to resolve) and `barBad` (red: an error, can't be applied). Text is body-colored on the
  last two and secondary on `barNote`. `noticeBar(tone, icon, message, actions)` is the usual one.
- **What a bar does is written out** (`ui/widgets.go`): `linkAction(label, tip, why, fn)` is a word that can be pressed,
  grayed with its reason while it can't; `markedAction` puts a dot in the color of a side before it (Accept Ours green, Accept
  Theirs blue). At most one `bannerButton` in the primary kind, for what finishes the job (mark as resolved, replace in this
  file). Icons stay for what has one meaning everywhere: previous, next, close. The conflict bar, the bars of documents
  (`ui/docbars.go`) and the change card all do this.
- **A bar is one line.** What doesn't fit goes into "More" at its right (`barItems` in `ui/bars.go`), in the order the bar gives:
  the action that is the next step never does.
- **Lines added and deleted** are written by `plusMinus`: `+12 −3`, added first, in `Success` and `Danger`.
- **Buttons in the sidebar** (`ui/pagetools.go`): what acts on a whole page is a `pageTool` in the row of the four tabs, always
  drawn, `midToolSize` 24, at least `pageTabsGap` 8 after the last tab. The ones that don't fit move into a "More" menu from
  the right (`pageToolSlots`); a `rare` one is always there. What acts on a row, a group or a repository shows at the end of
  that row while the pointer is on it (`hotActions`), `rowToolSize` 20, in place of the count.
- **Rows** (`ui/accent.go`): lists get their hover and selection from `listLook`, rows outside a list from `plainRow`; both use
  `rowFills`.
- **Waiting** (`ui/widgets.go`): `spinner(size)` with an icon size, `spinnerIn` in the place of an icon button (its neighbors stay
  put), `loading(what)` for an area with nothing in it yet.

- **File icons** are colored by category (`fileGlyph`), without a background in lists; `fileTile` adds a light tile of the same
  color where there is only one of them, on a tab and in the title bar path.

`TestOneControl` scans the sources: `wui.Button`, `wui.TextInput`, `wui.Select`, `wui.Spinner`, `AddToast` and the like appear
only in the file that wraps them.

### Accent color and list selection

Implemented in `ui/accent.go`:

- **Choices** (`workspace.AccentKeys`): Follow system (`system`), Black (`black`, default `DefaultAccent`, stored `""`;
  `#333333` light / `#5C5C61` dark with white text), Blue (`blue`, `#0069CC` / `#297AA0`), plus `forest`, `steel`, `ink`,
  `graphite`, `teal`, `indigo`. `applyAccent` sets `Accent`, hover/pressed shades (±8% / ±16%), text selection and focus
  ring opacity.
- **List selection**: a neutral gray by default (`listLook` / `rowFills`; `#E4E4E8` / `#34363A`), the same whether or not the
  list has the keyboard; a 3 pt bar in the text color on its left says that it does. Consecutive selected rows join into one
  block. `SolidSelection` switches to a solid accent block, and `listLook.on` + `onAccentText` / `onColor` switch
  foregrounds to `AccentText`.
- Lists in a panel run from edge to edge, so their selection is square; lists inside something that floats, and the settings
  navigation, keep a margin and have rounded, inset ones (`listLook.inset`).
- Keep decoration minimal: banners and hover fills are gray steps without borders.

### UI zoom

`Settings.Zoom` steps through `ZoomSteps` and applies via `c.SetZoom` on every window in `setupWindow` (main, Settings,
About). The terminal's font-size keys (`⌘=` `⇧⌘=` `⌘-` `⌘0`) are redirected to UI zoom (`termZoomKeyFor` in
`app/terminals.go`); terminal font size changes only in Settings.

## App icon

`internal/appicon` renders the icon via a signed distance field (`Draw(size)`), shared by the About window (`Draw(256)`)
and `assets/icon.png` (1024×1024, regenerated with `go test ./internal/appicon -update` and verified by `TestIconFile`).

## Language and accessibility

All UI strings go through `internal/i18n`:

- `T` / `Tf` / `Tn` (count-aware English plurals via `|1`, `|1|`, `||1`, `|1|1` variants in `PluralKeys`) / `List`, plus
  locale-aware punctuation (`Colon`, `Comma`, `Paren`).
- Source strings in code are Chinese literals and the keys of `en.json`, which supplies English translations;
  `TestCatalog` collects the strings from code and lists what `en.json` is missing or has extra.
- `Settings.Lang` (`zh`, `en`, or `""` falling back to `i18n.Default`, set to `"en"` in `cmd/workbench`) switches both
  `i18n.Set` and mygo's locale (`SetLanguages(i18n.Locale())`).
- Every icon button requires a `Label` / `Tooltip`, enforced across window states by `TestAccessLabels` (see
  [AGENTS.md](../../AGENTS.md)).
