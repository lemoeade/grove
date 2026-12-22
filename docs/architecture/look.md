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
| `activeLine` | black | body text | The line on the current tab, the bottom panel's current title and the view switcher |

Body text is `#1E1E21` / `#D2D2D5`, secondary text `#5E5E63` / `#A0A0A6`.

**How a change of theme reaches the views**: color helpers take only the theme, not `App`. `followTheme` (`ui/accent.go`,
called once when each window is built: main, Settings, About) watches the accent color, overlay opacity and system
preferences; when one changes it builds fresh light and dark themes, runs `applyAccent` on both and hands them to mygo
(`SetThemes`). The theme is part of `lookKey`, so windows rebuild ([ui.md](ui.md#when-the-window-is-rebuilt)) and colors
are read once at build time. `applyLook` (called by `applyAccent`) puts in the status colors (`applyTones`, see
[Status colors](#status-colors)) and swaps text colors, line colors, `Surface` (input/dropdown backgrounds),
`ScrollbarStyle`, and `Inverse` / `InverseText` (for light tooltips and notification bars).

### Status colors

Outside of code, color says two things: how the code changed, and what has stopped and needs a decision. The whole table is `ui/tones.go`:

| Color | Means | Drawn as |
|---|---|---|
| Amber | Stopped until you decide: a merge or rebase stopped halfway, conflicts, a file changed on disk and you have to choose | Only `alertBlock` (a filled block with words in it) and `barAlert` (a bar's tint under body-colored text); never as text or a small dot, which red-green color blindness can't tell from red |
| Blue (`modifiedColor`) | Modified, renamed | `M` / `R`, file names, the dot on a folder with changes |
| Green (`Success`) | Added, untracked | `A` / `?`, file names, `+12` |
| Red (`Danger`) | Deleted, failed | `D`, `−4`, error messages |
| Ink (body text) | Where you are | The bar on the selected row of the list with the keyboard, the current tab's line |
| Gray | Everything else: branches, paths, times, counts, "Running", "To review", "Ready to merge" | Text |

- A clean repository draws nothing, repositories have no colors (names are written out), and search matches are a gray
  background with bold text (`hitFill`).
- The theme's `Warning` isn't used: it is yellow too. `TestAmberOnlyAlerts` scans the sources for it and for amber outside
  `alertBlock` / `barAlert`. `TestToneContrast` holds every color used as text to 4.5:1 on the sidebar, the
  editor, a hovered row and a selected row, in both themes.
- Danger buttons have their own fill (`dangerFill`), since the dark theme's `Danger` is a light red meant for text. For the
  same reason the accent color used as text, an icon or a thin line is `accentInk`: in the dark theme the default Black is a
  mid gray made for white text on top, and turns into the body color there.
- Code is not part of this: token colors, diagnostics' squiggles and the ours / theirs fills of a conflict stay as they are.

### Layout, scrollbars, lists and code colors

- **Layout**: areas touch, and the handles that resize them (`resizer`, `grabW` 6 wide) lie across the line between them. The
  title bar is 38 pt (`barHeight`), `TitleBarHidden`, laid out around `TrafficLights`; its `branchButton` is flat and Quick
  Open mirrors the command center (`quickOpen`). Before every beat and on window resize, `fitPanels` (`ui/panelfit.go`)
  calls `workspace.Panels.Fit` to keep the editor area at least `mainMinW` × `mainMinH` by shrinking open side/bottom
  panels proportionally (below minimums only at extreme zoom, capping the editor at half the window) and records handle
  limits in `winState.room`.
- **Scrollbars**: `scrollbarLook` is 10 wide, square, flush with both ends, transparent track, 25% gray thumb (40% hover,
  55% drag). The ged Diff overview ruler is 14 wide.
- **Sidebar and lists**: rows run the full width with square selection blocks and `guideColor` indent guides (other levels at
  40%) drawn over hover/selection without gaps (`TestTreeHoverGuides`); what a filter matched is only bold (`hitText`), and
  outline symbols take VS Code's `symbolIcon.*` colors (`symbolColor`).
- **Code colors**: `fullCodeTheme` (`ui/codetheme.go`) has the Light+ / Dark+ token colors and the 2026 UI colors; changed
  line numbers in a Diff stay uncolored (`PlainNumbers`); editor selection / matching brackets / find matches overlay
  `accentTint` (`#D4D4D4` in dark mode when the accent is gray).

### Overlays, menus and tooltips

- **Tooltips**: `applyLook`'s `Inverse` / `InverseText` swap makes tooltips and notification bars use the overlay background
  and body text color, with a `tipLine` border from `tipStyle`.
- **Popup menus**: across every window, context and button menus use mygo's native `PopoverMenus` (see
  [ui.md](ui.md#context-menus-and-button-menus)), following the active theme.
- **Frosted glass (`ui/frost.go`)**: non-menu overlays — the command palette and `dialogFrame` (`dialogBg`), and editor
  hover tips / completion list (`widgetBg`, `ui/edpopup.go` and `ui/lspcompl.go`) — use `frostFill(el, bg)`. When Reduce
  Transparency and Increase Contrast are off and opacity is below 100 (`Settings.Frost`, JSON `frostOpacity`, 50–100,
  default `DefaultFrost` 80), `frostMaterial` blurs what was drawn underneath via `glass.Blur{Radius: frostBlur}` and lays
  `bg` at `frostAlpha()` on top; otherwise it falls back to opaque `bg`.

### One scale, one of each control

Sizes and controls come from a short list; a number or a second copy in a view fails a test.

- **Font sizes** (`ui/widgets.go`): `capFont` 11 (counts, times, shortcuts, status bar), `noteFont` 12 (notes, branches, group
  titles, search fields, banners), `bodyFont` 13 (body text, buttons, inputs), `titleFont` 14 (the palette's input), `headFont` 20 (page titles). Editor, terminal and Markdown sizes are the user's settings.
- **Row heights**: `treeRowH` 22 (file rows), `histRowH` 22 (history; commit graph nodes are vertically centered in it,
  `graphNodeY()`), `sideHeadH` 26 (group titles, worktree rows).
- **Corner radii**: `tinyRadius` 3 (highlights inside a line), `ctlRadius` 6 (controls, rows), `cardRadius` 8, `dlgRadius` 12,
  `pillRadius` for capsules. `TestVisualConsts` fails on a literal in `FontSize(…)` or `Radius(…)`.
- **Text buttons, inputs, dropdowns** (`ui/controls.go`): `pushButton(label, kind)` (plain, primary, danger) and its two uses
  `dlgButton` and `bannerButton`; `linkButton` and the quieter `textButton`; `textField`, `textArea`, `searchBox`, `selectBox`,
  and `rowField` for renaming in a row. In a line of controls they are all `ctlHeight` 28 high, 22 in a bar, and an input shows
  its border without focus too (`fieldLine`).
- **Bars** (`ui/bars.go`): every strip across a panel is `barLook(tone, under)`, at least 28 high. The tone says what it is about:
  `barNote` (gray: read-only, a snapshot, how to use it), `barAlert` (amber: needs a decision, e.g. changed on disk, a merge
  stopped halfway, conflicts to resolve) and `barBad` (red: an error, can't be applied). Text is body-colored on the
  last two and secondary on `barNote`. `noticeBar(tone, icon, message, actions)` is the usual one.
- **Rows** (`ui/accent.go`): lists get their hover and selection from `listLook`, rows outside a list from `plainRow`; both use
  `rowFills`.
- **Waiting** (`ui/widgets.go`): `spinner(size)` with an icon size, `spinnerIn` in the place of an icon button (its neighbors stay
  put), `loading(what)` for an area with nothing in it yet.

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
- Keep decoration minimal: banners and hover fills use faint `quietFill` / `bannerFill` without borders.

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
