# Appearance and localization

[← Architecture overview](../architecture.md)

Visual styles (VS Code and Grove), window backdrops and frosted-glass overlays, accent colors and list selection, UI
zoom, the app icon, and Chinese / English localization. For custom shortcuts, see [app.md](app.md#custom-shortcuts).

## Window backdrop and colors

### Two styles

The visual style is `Settings.Look`, implemented in `ui/look.go`:

- The default `""` is **VS Code**: modeled on the Light 2026 / Dark 2026 themes from VS Code 1.147 on, with opaque flat
  surfaces. The three surface colors are `vsSide` (title bar, sidebar, status bar, terminal bar, right panel; `#F5F5F7` /
  `#1B1C1E`), `vsEditor` (editor groups and terminals; `#FFFFFF` / `#141517`) and `vsLine` (lines; `#E0E0E4` / `#303236`);
  body text is `#1E1E21` / `#D2D2D5`, secondary text `#5E5E63` / `#A0A0A6`. `vsActiveLine` is the line on the current tab
  and bottom panel title (black in light, the text color in dark), and `vsActivityLine` is the line on the view switcher. The accent color defaults to
  "Black"; "Blue" is VS Code's `#0069CC` / `#297AA0`.
- `grove` is **Grove**: rounded cards on the window backdrop; see
  [Grove style: window backdrop and cards](#grove-style-window-backdrop-and-cards) below.

**How switching works**: color helpers (`cardBg` / `windowBg` / `headerBg` / `cardLine` / `diffBase`) take only the
theme, not `App`. `followTheme` (`ui/accent.go`, called once when each window is built: main, Settings, About) watches
the style, accent color, overlay opacity and system preferences; when one changes it builds fresh light and dark themes,
runs `applyAccent` on both and hands them to mygo (`SetThemes`). The theme is part of `lookKey`, so windows rebuild
([ui.md](ui.md#when-the-window-is-rebuilt)) and colors are read once at build time:

- `setLook` stores the style in package-level `vsLook` (read by `vscode()`), stores overlay opacity in `frostPct`, and
  calls `highlight.SetDocComments`.
- `applyLook` (called by `applyAccent`) puts in the status colors for both styles (`applyTones`, see
  [Status colors](#status-colors)); for the VS Code style it also swaps text colors, line colors, `Surface` (input/dropdown
  backgrounds), `ScrollbarStyle`, and `Inverse` / `InverseText` (for light tooltips and notification bars).

### Status colors

Outside of code, color says two things: how the code changed, and what has stopped and needs a decision. The whole table is `ui/tones.go`,
shared by both styles:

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
  editor, a hovered row and a selected row, in both styles and themes.
- Danger buttons have their own fill (`dangerFill`), since the dark theme's `Danger` is a light red meant for text. For the
  same reason the accent color used as text, an icon or a thin line is `accentInk`: in the dark theme the default Black is a
  mid gray made for white text on top, and turns into the body color there.
- Code is not part of this: token colors, diagnostics' squiggles and the ours / theirs fills of a conflict stay as they are.

### VS Code style: layout, scrollbars, lists and code colors

- **Layout**: `card` has no rounded corners or shadow; `panelCard` (bottom panel, right panel) uses the sidebar color
  with no border; `center` gap is 0 (`vsLine` spans top of middle row and status bar); editor tabs draw `vsActiveLine`
  with no `focusBar`; bottom panel titles and icon-only `segTabsOf` use an active underline; the title bar's
  `branchButton` is flat and Quick Open mirrors the command center (`quickOpen`); secondary dialog buttons use
  `vsSecondary`; the window is always opaque (`vibrancy` in `cmd/workbench` skips system materials in VS Code style).
- **Scrollbars**: `vsScrollbar` is 10 wide, square, flush with both ends, transparent track, 25% gray thumb (40% hover,
  55% drag). The ged Diff overview ruler is 14 wide.
- **Sidebar and lists**: no horizontal padding (`sidePadX()`), square selection blocks (`sideRowRadius()` = 0), neutral
  gray `softFills` with no focus outline: the selected row is the same gray (`#E4E4E8` / `#34363A`) whether or not the list
  has the keyboard, and a 3 pt bar in the text color on its left says that it does, `vsGuide` indent guides (other levels at 40%) drawn over hover/selection
  without gaps (`TestVSTreeHoverGuides`), `vsSide` sticky stack, bold-only `hitText` matches, `sideTitle()` 11, and
  VS Code `symbolIcon.*` colors (`symbolColor`).
- **Code colors**: `vsCodeTheme` (Light+ / Dark+ token colors, 2026 UI colors) swapped in by `fullCodeTheme`
  (`ui/codetheme.go`); ged Diff uses the VS Code branch in `gedStyle` (`PlainNumbers` keeps changed line numbers
  uncolored); editor selection / matching brackets / find matches overlay `accentTint` (`#D4D4D4` in dark mode when the
  accent is gray); Python docstrings are strings in VS Code style and comments in Grove style (`highlight.SetDocComments`).

### Overlays, menus and tooltips

- **Tooltips**: in VS Code style, `applyLook`'s `Inverse` / `InverseText` swap makes tooltips and notification bars use
  the overlay background and body text color, with a `vsTipLine` border from `tipStyle`.
- **Popup menus**: across every window, context and button menus use mygo's native `PopoverMenus` (see
  [ui.md](ui.md#context-menus-and-button-menus)), following the active theme.
- **Frosted glass (`ui/frost.go`)**: non-menu overlays — the command palette (`paletteBg`), `dialogFrame` (`dialogBg`),
  and editor hover tips / completion list (`widgetBg`, `ui/edpopup.go` and `ui/lspcompl.go`) — use `frostFill(el, bg)`
  in both styles. When Reduce Transparency and Increase Contrast are off and opacity is below 100 (`Settings.Frost`, JSON
  `frostOpacity`, 50–100, default `DefaultFrost` 80), `frostMaterial` blurs what was drawn underneath via
  `glass.Blur{Radius: frostBlur}` and lays `bg` at `frostAlpha()` on top; otherwise it falls back to opaque `bg`.

### Sizes that follow the style

| | Grove | VS Code |
|---|---|---|
| Sidebar body font size `sideFont()` | 14 | 13 |
| Sidebar view title `sideTitle()` | 12 | 11 |
| Sidebar file row height `treeRowH()` | 24 | 22 |
| Sidebar group title / worktree row height `sideHeadH()` | 28 | 26 |
| Right panel history row height `histRowH()` | 30 | 22 |

Commit graph nodes are vertically centered in the row (`graphNodeY()`).

### One scale, one of each control

Everything else is the same in both styles and comes from a short list; a number or a second copy in a view fails a test.

- **Font sizes** (`ui/widgets.go`): `capFont` 11 (counts, times, shortcuts, status bar), `noteFont` 12 (notes, branches, group
  titles, search fields, banners), `bodyFont` 13 (body text, buttons, inputs), `titleFont` 14 (the sidebar in Grove style, the
  palette's input), `headFont` 20 (page titles). Editor, terminal and Markdown sizes are the user's settings.
- **Corner radii**: `tinyRadius` 3 (highlights inside a line), `ctlRadius` 6 (controls, rows), `cardRadius` 8, `dlgRadius` 12,
  `pillRadius` for capsules. `TestVisualConsts` fails on a literal in `FontSize(…)` or `Radius(…)`.
- **Text buttons, inputs, dropdowns** (`ui/controls.go`): `pushButton(label, kind)` (plain, primary, danger) and its two uses
  `dlgButton` and `bannerButton`; `linkButton` and the quieter `textButton`; `textField`, `textArea`, `searchBox`, `selectBox`,
  and `rowField` for renaming in a row. In a line of controls they are all `ctlHeight` 28 high, 22 in a bar, and an input shows
  its border without focus too (`fieldLine`).
- **Bars** (`ui/bars.go`): every strip across a panel is `barLook(tone, under)`, at least 28 high. The tone says what it is about:
  `barNote` (gray: read-only, a snapshot, how to use it), `barAlert` (amber: needs a decision, e.g. changed on disk, a merge
  stopped halfway, conflicts to resolve) and `barBad` (red: an error, can't be applied). Text on all three is body-colored. `noticeBar(tone, icon, message, actions)` is the usual one.
- **Rows** (`ui/accent.go`): lists get their hover and selection from `listLook`, rows outside a list from `plainRow`; both use
  `softFills`.
- **Waiting** (`ui/widgets.go`): `spinner(size)` with an icon size, `spinnerIn` in the place of an icon button (its neighbors stay
  put), `loading(what)` for an area with nothing in it yet.

`TestOneControl` scans the sources: `wui.Button`, `wui.TextInput`, `wui.Select`, `wui.Spinner`, `AddToast` and the like appear
only in the file that wraps them.

### Grove style: window backdrop and cards

`Settings.Backdrop` (Grove style only) has three options:

- **Soft** (default `""`): faint blurred patches drawn with `Painter.Shadow` on a solid background (`paintBackdrop`,
  top-left derived from the accent color via `blobColor`), independent of wallpaper.
- **Flat** (`flat`).
- **Translucent** (`vibrancy`, using `Settings.Material`, overridable via `WORKBENCH_MATERIAL`).

Each area is a rounded `card` separated by 6 pt `cardGap` drag handles (`resizer`). Before every beat and on window
resize, `fitPanels` (`ui/panelfit.go`) calls `workspace.Panels.Fit` to keep the editor area at least `mainMinW` ×
`mainMinH` by shrinking open side/bottom panels proportionally (below minimums only at extreme zoom, capping the editor
at half the window) and records handle limits in `winState.room`. The title bar is 38 pt (`barHeight`), `TitleBarHidden`,
laid out around `TrafficLights`.

### Accent color and list selection

Implemented in `ui/accent.go`:

- **Choices** (`workspace.AccentKeys`): Follow system (`system`), Black (`black`, default `DefaultAccent`, stored `""`;
  `#333333` light / `#5C5C61` dark with white text), Blue (`blue`, `#0069CC` / `#297AA0`), plus `forest`, `steel`, `ink`,
  `graphite`, `teal`, `indigo`. `applyAccent` sets `Accent`, hover/pressed shades (±8% / ±16%), text selection and focus
  ring opacity.
- **List selection**: faint tint by default (`listLook` / `softFills`), with a left bar while `FocusWithin` and neutral
  gray when unfocused; consecutive selected rows join into one block. `SolidSelection` switches to a solid accent block,
  and `listLook.on` + `onAccentText` / `onColor` switch foregrounds to `AccentText`.
- Keep decoration minimal: banners and hover fills use faint `quietFill` / `bannerFill` without borders.

### UI zoom

`Settings.Zoom` steps through `ZoomSteps` and applies via `c.SetZoom` on every window in `setupWindow` (main, Settings,
About). The terminal's font-size keys (`⌘=` `⇧⌘=` `⌘-` `⌘0`) are redirected to UI zoom (`termZoomKeyFor` in
`app/terminals.go`); terminal font size changes only in Settings.

## App icon

`internal/appicon` renders the icon via a signed distance field (`Draw(size)`), shared by the About window, update window
(`Draw(256)`) and `assets/icon.png` (1024×1024, regenerated with `go test ./internal/appicon -update` and verified by
`TestIconFile`).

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
