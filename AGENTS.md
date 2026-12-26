# Contributing guide (for humans and coding agents)

Grove is a native macOS code editor for several repos at once, written in pure Go on
[mygo](https://github.com/egoist/mygo): file tree + editor + per-repo Git + terminals, with the editor first
([docs/product.md](docs/product.md)). A workspace can be a `.code-workspace` file or a plain directory (the
directories in it don't have to be Git repos); the first launch starts with an empty workspace.

Language conventions:

- Docs are written in English. [README.md](README.md) is English and [README.zh-CN.md](README.zh-CN.md) is the Chinese
  copy: whenever README.md changes, update README.zh-CN.md to match.
- Code comments stay in Chinese (the existing convention).
- UI strings in code are written as Chinese source strings via `i18n.T("中文")` / `i18n.Tf(…)`; the English text lives in
  `internal/i18n/en.json` (keys are the Chinese source strings). The UI defaults to English: an unset `lang` setting resolves
  through `i18n.Default`, which `cmd/workbench` sets to `"en"`. Tests never call it, so inside tests `i18n.Set("")` is still
  Chinese and assertions stay in Chinese.

Docs:

- [README.md](README.md) / [README.zh-CN.md](README.zh-CN.md): user-facing overview (English / Chinese)
- [docs/README.md](docs/README.md): index of engineering and product docs
- [docs/product.md](docs/product.md): product scope (core jobs, non-goals, how to decide on a feature); read it before
  adding a feature
- [docs/architecture.md](docs/architecture.md): architecture overview (layers, packages, ratchets); per-subsystem
  details are in [docs/architecture/](docs/architecture/)
- [docs/testing.md](docs/testing.md): how testing is split up, flaky-test patterns, Tester gotchas and pre-release checks
- [docs/release.md](docs/release.md): versioning, builds, DMG, signing and notarization, CI
- [docs/shortcuts.md](docs/shortcuts.md): shortcut table (generated from the command registry; don't edit by hand)
- [docs/pitfalls.md](docs/pitfalls.md): pitfalls we've hit (mygo, git, macOS, encoding); read the relevant section
  before touching UI, lists, keyboard handling or terminals
- [docs/terms.md](docs/terms.md): glossary of UI terms (English ↔ Chinese)
- [CHANGELOG.md](CHANGELOG.md): what changed in each version

## Must follow

0. **Every repo visible at once** (the first principle): the file tree and the Git panel always list every repo in the
   workspace, one section / one root node per repo; no "current repo + switcher" views. The "current repo"
   (`Current()`) only decides the terminal and the right history panel (its "current repo" page); whichever repo you
   click something in, or jump to with ⌘1–9, becomes the current repo. Git commands in the menu bar / Command Palette
   and the branch pill in the title bar act on the repo touched last (`GitRepo()`), where switching to one of its tabs
   counts as touching it too; confirmation titles for actions on a whole repo name it via
   `a.inRepo`. A new feature tested on only one repo doesn't count (use `testutil.ThreeRepos`). A workspace with a single
   repo (`Workspace.OneRepo()`) shows its name and branch once, in the title bar: no section head in the Git panel, no
   repository row in the file tree.
1. **The app writes only on explicit user action**: write operations such as commit, stage, discard, save, push and
   adding / removing worktrees run only after the user clicks a button / menu item or presses a shortcut. Anything that
   loses data, changes a remote or rewrites history asks for confirmation first (`a.AskDanger`; the list is counted
   from source by `app/danger_test.go`). Startup, refresh, opening tabs and file watching never run write commands.
2. **Tests never write to real repos**:
   - Tests of write operations always run on temporary repos created with `git init` in `t.TempDir()`:
     `TempRepo` / `NewRepo` / `ThreeRepos` / `SubmoduleRepo` in `internal/testutil`.
   - Tests that read a real workspace (`TestStatusMatchesPorcelain`, `TestWorkbenchView`, `TestScreenshot`,
     `BenchmarkWorkspace`, etc.) are read-only (status / diff / log / screenshots) and only run when
     `WORKBENCH_TEST_WS=<.code-workspace or directory>` is set; otherwise they skip.
   - During development, only run read commands against your own real repos too. For worktrees, only run
     `worktree list` / `status` / `rev-list` / `log`: never create, remove, lock or `prune`. To measure a repo with many
     worktrees, `git clone file://…` it into a temporary directory and run `worktree add` on the copy.
   - Tests don't touch anything else on the dev machine either: the clipboard (`TestMain` starts from `app.System.Offline()`; a test that checks what was copied replaces `a.W.Proc.CopyText`),
     the browser and Finder (`a.W.Host.OpenURL` / `ShowPath` / `InFinder` / `Trash` are replaced with versions that record instead of opening; ui tests reach them through `uitest.Host(a)`),
     `~/Library/Application Support/Grove/`, `~/Library/Logs/Grove/`, and a running Grove instance and its termd (see
     "Single instance" below).
3. **mygo is pinned to the version in go.mod**. Before upgrading, run the full test suite (including `-race`).
   `TestAccessLabels` checks what `Tester.AccessAll()` returns: an element without a role or a name is in there only because
   it can be clicked or focused, so it counts as unnamed. `TestAccessProbe` checks the check itself (exactly the one
   unnamed control is reported). `TestVersions` checks that the compiled-in mygo version matches
   go.mod. Never run `go get -u` in CI.
4. **Look at the UI through screenshots**: coding agents usually lack Screen Recording / Accessibility permissions, so
   they inspect the UI through headless Tester screenshots (`WORKBENCH_SHOT`) and `WORKBENCH_CAPTURE`. Things that can't
   be captured (system menus, native dialogs, input methods, native drag and drop) must be called out in the
   PR as needing manual testing. Real windows steal focus and the keyboard: on a machine someone else is using, prefer
   headless tests, and if you really need a window, launch it in the background with `open -g -n --env …`.
5. **Quality bar**:
   - `gofmt` clean; `go vet` clean; `go test ./...` and `go test -race -timeout 30m ./...` all pass (UI tests also
     run under `-race`; `internal/ui` alone takes over ten minutes there, past the default 10-minute timeout).
   - Every icon button has a `Label` / `Tooltip`. `TestAccessLabels` in `internal/ui` checks this automatically; new
     regions, overlays and windows need a step in it that draws them, or they go unchecked.
   - No shortcut conflicts (`TestShortcutConflicts`, computed per dispatch context).
   - Idle memory ≤ 100 MB, hard cap 300 MB.
   - All UI text goes through `i18n.T("中文")` / `i18n.Tf(…)`; after changing UI text, run `TestCatalog`; it lists
     what `en.json` is missing or has extra.
   - Terminology follows the UI: English UI strings in `internal/i18n/en.json` are the source of truth for README,
     CHANGELOG and docs; [docs/terms.md](docs/terms.md) is the bilingual glossary (English ↔ Chinese).
6. **state.json stays backward compatible**: `~/Library/Application Support/Grove/state.json` carries a format version
   (`workspace.Version`); files in older formats, back to format 4 (written by the first public release, v0.1.0), are read
   as usual and migrated step by step to the current format; older, never-released formats still load without an error,
   with what isn't understood taking defaults (see [docs/architecture/state.md](docs/architecture/state.md)). When
   adding a field, old files must still load (missing fields take defaults); extend `TestStateMigration` /
   `TestStateSessions` accordingly, and `TestStateDocKeys` requires the example in state.md to show every new key.
7. **Behavior changes update the docs**: README.md and README.zh-CN.md (features, shortcuts), the "## Unreleased"
   section of `CHANGELOG.md`, `docs/architecture.md` or the matching page under `docs/architecture/`, and
   `docs/shortcuts.md` (generated, see the commands below); new pitfalls go into `docs/pitfalls.md`.

## Commands

Run from the repo root. go.mod may require a newer Go than the one installed locally, so every command carries
`GOTOOLCHAIN=auto`.

```sh
GOTOOLCHAIN=auto go vet ./...
GOTOOLCHAIN=auto go test ./...
GOTOOLCHAIN=auto go test -race -timeout 30m ./...                      # 10–15 minutes, nearly all internal/ui; without -timeout it
                                                                   # hits go test's default 10-minute limit per package and fails
tools/test.sh [ui|app|rest|all] [-race]                            # every test once, ui and app split over processes (JOBS, default 4): faster; CI runs it too
WORKBENCH_TEST_WS=<.code-workspace or directory> GOTOOLCHAIN=auto go test ./...   # also runs the read-only tests against a real workspace
mkdir -p <dir> && WORKBENCH_SHOT=<dir> GOTOOLCHAIN=auto go test -run 'TestScreenshot|TestAboutView' -v ./internal/ui/
GOTOOLCHAIN=auto go test -run '^$' -bench . -benchtime 20x ./internal/search/ ./internal/fuzzy/   # search / fuzzy-match speed
GOTOOLCHAIN=auto go test -run TestShortcutDoc ./internal/app/ -update   # regenerate docs/shortcuts.md after changing commands / shortcuts
GOTOOLCHAIN=auto go test -run TestCatalog ./internal/i18n/              # after changing UI text: it lists what en.json is missing or has extra;
                                                                   # add / remove those entries by hand
GOTOOLCHAIN=auto go test ./internal/appicon -update                     # regenerate assets/icon.png after changing how the icon is drawn
GOTOOLCHAIN=auto go tool mygo build -skip-dmg -skip-notarize -sign -    # produces build/darwin-arm64/Grove.app (ad hoc signed)
open -g -n build/darwin-arm64/Grove.app --env WORKBENCH_STATE=<temp dir> --env WORKBENCH_LOGS=<temp dir>
WORKBENCH_STATE=<temp dir> WORKBENCH_LOGS=<temp dir> GOTOOLCHAIN=auto go tool mygo dev -background -sign -   # live reload: rebuilds and relaunches on Go changes;
                                                                   # "Grove Dev" (in .mygo/dev) starts in the background without coming to the front; Ctrl+C stops it
footprint -p <pid> --noCategories -f bytes                         # measure after 30 seconds; afterwards kill only the pid you started
```

### Environment variables

All of these are for development, testing and memory measurement; users don't need them.
`WORKBENCH_PANIC`, `WORKBENCH_CAPTURE` and `WORKBENCH_TERM_CMD` only work in a development build: `mygo dev`, `go run`, or
`mygo build -debug` with the other flags as usual.

```sh
WORKBENCH_TEST_WS=<.code-workspace or directory>   # real workspace for read-only tests and screenshots; those tests skip when unset
WORKBENCH_SHOT=<dir>                         # screenshot tests write PNGs here (create the directory first)
WORKBENCH_SHOT_WS=<workspace>                # take screenshots of a different workspace (when your real workspaces are all clean, use a clone with changes)
WORKBENCH_SHOT_RENDER=<dir>                  # replay Mermaid / math in screenshots from real WebKit results recorded in this directory
WORKBENCH_MEASURE=1                          # run the large-file timing tests (TestMeasureBigFile, etc.), skipped normally
WORKBENCH_LSP_REAL=1                         # run the smoke tests against the real gopls, clangd, rust-analyzer, typescript-language-server, ty, ruff and login shell (TestRealGopls, TestRealClangd, TestRealRustAnalyzer, TestRealTSServer, TestRealTy, TestRealRuff, TestRealLoginEnv in internal/lsp); each skips when its server isn't on PATH; repos and caches stay in temp dirs
WORKBENCH_LSP_TYPESCRIPT=<dir>               # a typescript package with lib/tsserver.js (TypeScript 6 or earlier) for TestRealTSServer's functional part; without it only its trust experiment runs
WORKBENCH_WORKSPACE=<path>                   # open this workspace at launch
WORKBENCH_STATE=<dir>                        # use state.json / window-state.json / termd from that directory instead of the default; also skips the single-instance lock and background update checks
WORKBENCH_LOGS=<dir>                         # write logs and crash logs here instead of ~/Library/Logs/Grove
WORKBENCH_SINGLE=1                           # take the single-instance lock even with WORKBENCH_STATE set (only for testing single instance itself)
WORKBENCH_PANIC=1                            # panic in a background goroutine 3 seconds after launch (tests crash logs)
WORKBENCH_CAPTURE=<file.png>                 # save the window contents as a PNG 5 seconds after launch (don't use while measuring memory)
WORKBENCH_CAPTURE_AFTER=2s                   # change how long after launch to capture
WORKBENCH_FOCUS=editor|terminal              # give keyboard focus to the editor / terminal at launch (to measure memory with focus)
WORKBENCH_TERMS=all                          # start every terminal at launch (to measure n repos × m terminals)
WORKBENCH_TERM_CMD='echo MARK-$$'            # type this line once the first terminal of the first repo shows a prompt (termd smoke test)
WORKBENCH_ALLOPEN='async def'                # "everything open": once repos are loaded, open two diffs, search the sidebar for this text, start the current repo's terminals
WORKBENCH_PLAIN=1                            # the system's plain title bar; for comparing memory
WORKBENCH_FONT=<font family>                 # monospace font for terminals / editors ("monospace" is the system default)
WORKBENCH_SECOND=<workspace>  WORKBENCH_SECOND_CLOSE=30s   # open a second window at launch; close it after this long (to check memory is returned)
WORKBENCH_RESTORE_GAP=600ms                  # when restoring several windows, wait this long after one draws its first frame before opening the next (default 2.5s)
MYGO_FRAME_STATS=all                         # write mygo frame stats to the log (count frames while measuring memory)
```

`WORKBENCH_TERMD_HELPER` and `WORKBENCH_ASKPASS_SOCK` / `WORKBENCH_ASKPASS_ID` are passed internally between processes;
don't set them by hand.

**Why "workbench" is everywhere**: the project used to be called Workbench. The rename to Grove only changed the
user-visible names (the name and bundle id in `mygo.json`, the window title, About, `TERM_PROGRAM`, temp file
prefixes). `cmd/workbench`, the `WORKBENCH_*` environment variables, the log file name `workbench.log` (read by smoke
tests and `tools/measure`) and the `"workbench"` key in exported settings JSON were deliberately left alone; don't
rename them in passing. `cmd/workbench` matters most: the directory name becomes the executable name under `go run`,
and mygo uses it as the state directory name. Renamed to `grove`, it would share
`~/Library/Application Support/Grove/` with the installed Grove on case-insensitive APFS.

## Commits

Commit messages follow [Conventional Commits 1.0](https://www.conventionalcommits.org/en/v1.0.0/), in English:

```text
type(scope): summary

Body explaining why.
```

- Types: `feat`, `fix`, `perf`, `refactor`, `docs`, `test`, `build`, `ci`, `chore`, `style`, `revert`.
- Scopes name the area touched, e.g. `ui`, `editor`, `diff`, `git`, `terminal`, `markdown`, `i18n`, `release`, `deps`,
  `app`, `tree`, `search`, `settings`…
- Summary in the imperative mood ("add", not "added"), at most 72 characters; the body explains why the change was made.
- Breaking changes are marked with `!` after the type/scope (`feat(app)!: …`) or a `BREAKING CHANGE:` footer.
- Release commits are `chore(release): vX.Y.Z`.

Landing on main: commits are pushed straight to main, and CI runs on every push, main included. Nothing on GitHub
holds back a red commit (the ruleset on main only blocks force pushes and deleting it), so the quality bar above is
checked locally before pushing, and a red `CI ok` on main is fixed by the next push (details in the CI section of
[docs/release.md](docs/release.md)). A test that fails on CI and passes on rerun is a flaky test to fix (see
"Flaky tests" in [docs/testing.md](docs/testing.md)), not something to retry.

## Conventions

**Timed acceptance tests** (watching catches up within 1 s, searching 100,000 lines < 1 s) write their budgets as
`testutil.Budget(time.Second)`: under `-race` the budget is relaxed 3× (`testutil.Race` is set by the build tags in
`race.go` / `norace.go`), otherwise it stays as written. Write new timing assertions the same way; when the budget is
about how much work the code does, compare `testutil.CPUTime(t)` before and after instead of the clock (see
[Flaky tests](docs/testing.md#flaky-tests)).

**Icons and icon buttons**: icon sizes only use the three constants in `widgets.go`: `iconInline` (11, small marks that
follow text), `iconRow` (13, list rows, tabs, input fields) and `iconTool` (16, icon buttons); large icons in the middle
of empty states use `iconEmpty`. Pass the constant, as in `wui.Icon(ic).Style(style.FontSize(iconRow))`: `TestIconSizes`
scans the source and fails if that `FontSize` is given a number. Icon buttons use `toolButton(ic, tip, disabled, fn)` /
`iconButton(ic, tip, fn)` (`toolSize`, 28 square), `rowButton(ic, label, tip, fn)` (20) and
`toggleButton(ic, tip, on, fn)` (`panelToggle` for a panel of the window: its icon fills, no gray); hand-built buttons get their look from `toolStyle(on)`, and their hover fill is
`gray(t, grayHover)`, not `SurfaceHover`. Button hit areas (side length of the square) only come from the sizes in `widgets.go`:
new buttons use `toolSize` (28; title bar, panel headers) or `rowToolSize` (20; inside list rows and input fields). The
other sizes are reserved for a few existing spots: `midToolSize` 24 (the buttons of a sidebar page, Pull / Push in Git
section headers, the expanded commit card, Review / Merge of an expanded worktree), `smallToolSize` 22 (worktree rows),
and `closeSize` 18 (the × on tabs); use them only to line up with what's next to them. In the status bar everything is a
`statusItem`, as tall as the bar. `TestButtonSizes` fails if `squareButton` / `iconActionSize` or a square `Width` / `Height` on `ButtonBase` / `ToggleBase` is given a number.

**Colors** have names; a view never writes one down or thins one with `.Alpha(…)` (`TestColorsInPlace`). Text and icons use
`Palette.Text` / `Palette.TextMuted` / `faintInk` / `faintIcon` / `offInk`, gray fills are `gray(t, grayRow…grayNow)`, changes are
`Success` / `Danger` / `modifiedColor` with `changeLine` / `changeWord` as fills, amber only comes from `alertBlock` / `barAlert`,
and the accent color as text, line or tint is `accentInk`. What floats is made with `floatLook(el, floatTip | floatPanel |
floatDialog)` (`ui/floats.go`), which brings the edge, radius, shadow and frost; what lies on content uses `shadowLow`. The
tables are in [docs/architecture/look.md](docs/architecture/look.md#surfaces-colors-and-controls).

**Font sizes and corner radii** have five and four steps in `widgets.go`: `capFont` 11, `noteFont` 12, `bodyFont` 13,
`titleFont` 14, `headFont` 20; `tinyRadius` 3, `ctlRadius` 6, `cardRadius` 8, `dlgRadius` 12, plus `pillRadius`. Sidebar text
is `bodyFont`. `TestVisualConsts` fails on a literal number.

**Heights, spacing and weights**: a row, bar or header is `barHeight` 38, `headerHeight` 32, `stripHeight` 28, `sideHeadH` 26 or
`treeRowH` 22; gaps and padding are 2, 4, 6, 8, 12, 16 or 24; weights 400, 500 or 600. In the sidebar, an arrow starts at
`sideArrowX`, the text or icon after it at `sideRowX`, a line of text without an arrow at `sideTextX`, and one level in is
`treeStep`; what you see ends `sidePadR` from the right edge (`rowTools` for buttons at the end of a row). `TestSideLines`
measures them on screenshots. `TestSpaceSteps` fails on other numbers: an exception needs a named constant that says why.

**Buttons of a sidebar page** are in the row of the four tabs, never in a title row of their own: add a `pageTool` to the
page's `pageTools()` (`ui/pagetools.go`). They are always drawn; what doesn't fit goes into "More", from the right. Buttons of
a row or a group title show only while the pointer is on it (`hotActions`).

**One of each control.** Text buttons, inputs and dropdowns come from `ui/controls.go` (`pushButton`, `dlgButton`,
`bannerButton`, `linkButton`, `textButton`, `textField`, `textArea`, `searchBox`, `boxedField` for an input with small buttons
inside, `selectBox`, `checkBox`, `switchBox`, `rowField`), strips across a panel from `ui/bars.go` (`noticeBar`, or `barLook` with a tone) with
their actions as words (`linkAction`, `markedAction`), rows outside a list from `plainRow`, spinners from `spinner` /
`spinnerIn` / `loading`, empty areas from `message` / `messageBad`, counts and branch names from `pill` / `chipLook`, lines added and
deleted from `plusMinus`. `TestOneControl` fails when a view uses the mygo control directly. If a control doesn't fit,
change it there for everyone.

**Telling the user something** goes through `app/feedback.go`: `Say` (it worked), `SayNot` (nothing was done, and why),
`SayFailed` (it failed, one sentence covers it), `Fail` (it failed and has to be read), `Ask` / `AskDanger` (before it
happens), and `Offer` for a button on a toast, such as Undo. A Git command never logs or reports its own result: `Op.End`
says what differs and `report` in `app/ending.go` does the rest (see
[Talking to the user](docs/architecture/app.md#talking-to-the-user)).

**One definition.** A rule several packages need is written once, in the lowest package that can hold it, and a
`TestOneDefinition` there (`testutil.OneDefinition`) scans the source and fails when another package writes its own: line
breaks and the BOM (`internal/textenc`), the default shell and signalling a process group (`internal/shellrun`), asking about other
processes (`internal/procs`), running `git`, reading conflicts and finding the `.git` directory (`internal/git`), and writing where a file is, with the
repository's name only when there are several (`repo.Path`, `repo.Dir`). When you find a rule written twice, unify it and add
a line to that test, so the second copy can't come back.

**Two ways to one state.** State that is updated in steps but could also be computed afresh (the incremental file tree), or
that has to survive a round trip (the session), gets a test that takes random steps and compares the two, see "Random
comparisons" in [docs/testing.md](docs/testing.md#random-comparisons).

**New actions** are registered as a `Command` first (menus, shortcuts, hover tooltips and `docs/shortcuts.md` all come
from the registry), then the UI calls them. "A new action" under [Recipes](#recipes) says which file it goes in.

**Menu items.** The item of a command is `cmdItem(m, id, why)` (`cmdItemAs` / `cmdItemFor` / `cmdItemHere`, `ui/gmenu.go`): its
name, key and red come from the command, never from the view (`TestMenuItemsFromCommands`). Anything else is `whyItem` or
`m.Item`. Red is only for what asks through `AskDanger` (`TestMenuRed`). What can't be done now is gray with the reason, what makes
no sense for the thing that was clicked is left out. The order is what a click does, other ways to open it, what changes it,
where it is (Finder, Copy Path, Copy Relative Path, GitHub), and what loses data last in its group.

## Recipes

How the common changes are put together. Pages under [docs/architecture/](docs/architecture/) explain why; `internal/arch`
(`TestRatchet`) catches most departures from these.

**A new action.** Add a `Command` (ID, Chinese `Title`, `Group`, optional `Mods` / `Key`, `Enabled`, `Run`) to the list
returned by the owning module's `xxxCommands()` function in that module's file (`blameCommands` in `histcommands.go`,
`termMenuCommands` in `termcommands.go`, …), or to `buildCommands` in `commands.go` for general menu items; the position in
`buildCommands` is the position in the menu, `Sub` puts it in a submenu, `Short` is its name where the menu already says what it
acts on, and `Danger` makes it red. Its item in the menu bar is gray, and has no key, while `Enabled` or `Why` says no, on every
beat: both only look at state that is already there. `Run` calls a module method (`a.Hist().ToggleBlame()`), and the UI calls
`a.Exec(id)`. If it writes,
it runs only from that command; if it loses data, changes a remote or rewrites history, `Run` goes through `a.AskDanger`.
Then run `TestShortcutConflicts`, `TestShortcutDoc -update` and `TestCatalog` (it lists what `en.json` is missing or
has extra) and fill in `en.json`.

**A new setting.** Three edits: the field in `workspace.Settings` (JSON key in the tag), one entry in the settings schema
(`workspace/settings_schema.go`: key, Chinese name, allowed values or range, accessor) and one row in
`ui/settingsrows.go` (`t.toggle(page, "key", "description")`). Loading (`Clamp`), the settings file, import / export and
the name shown in the import confirmation follow the schema; don't repeat values or names anywhere else. Add a line to
`SettingsChanged` (`app/settings.go`) only if something must happen when it changes. Then `TestCatalog` (it lists what
`en.json` is missing or has extra), `en.json` and the state.json example in `docs/architecture/state.md`.

**A dialog.** Define a struct in `app` for its state, give it the `dialog()` marker in `dialogs.go`, push it with
`a.Win().ShowDialog(d)` and close it with `a.Win().Dismiss(d)` (cancel, Esc, clicking the scrim, done). There is no
"open" flag: `dialogs` in `ui/dialogs.go` builds a dialog once when it enters `a.Win().Dialogs()` and removes it when it
leaves, so add a case for the new type there. Text fields bind with `bound(…)` to the dialog's `Inputs()` accessor in
`bind.go`. Decide in `switchTo` whether it survives a workspace switch (only alerts do).

**Async work.** No bare `go` in `app` (`app/go-stmts` = 0). Use `core.Go(scope, work, apply)` (or `core.Do` without a
result): `work` runs in the background with a context, `apply` runs on the main thread. Pick the scope by what the result
belongs to: `repoScope(a, r)` (dropped when the repo is removed), `wsScope(a)` (dropped on a workspace switch) or
`keepScope(a)`. When only the latest request counts (search, completion, previews), keep a `core.Latest` in the module's
state and use `core.GoLatest`; don't hand-roll generation counters (`gen-fields` = 0). Long-lived loops (watchers, readers)
use `core.Spawn`.

**Giving a widget the keyboard.** In `app`: `a.Win().RequestFocus(FocusX)` (or `RequestFocusOn` / `RequestTermFocus` for
a particular repo, pane or terminal tab). Where that widget is built:
`takeFocus(el, func() bool { return act.TakeFocus(app.FocusX) })` (`act` is the `app.WinMod` from `a.Win()`, through the
view's consumer interface). A new target is a new `FocusTarget` constant in `focus.go`. There is one request per window; a
later request replaces an earlier one. Whatever removes or swaps an element that may hold the keyboard hands it on
(`keepKeyboard`, `keyboardBack`), and `OnFocus` is not "the user picked this": the keyboard also comes back by itself
(see "Keyboard and shortcuts" in [docs/pitfalls.md](docs/pitfalls.md#keyboard-and-shortcuts)).

**Per-tab state.** State a module keeps per tab hangs on the tab as an attachment, not as a `docs.Doc` field (a `Doc`
field is shared by every module): declare a key function
`func xxxExtKey() docs.ExtKey[XxxState] { return docs.ExtKey[XxxState]{Name: "app.xxx"} }` and read it with `docs.Ext(d,
xxxExtKey())` (created on first use) or `docs.ExtIf` (nil if never created). Set `Path: true` when the state depends on
the file's path, so a rename rebuilds it. ui's view state for a tab is the `tabView` attachment.

**Per-beat work.** A window reads `app` again on every beat: after input, a command or `a.W.Update`. Something every
shown editor tab needs kept in sync then (diagnostics, LSP, inline blame…) goes into the sync list in `BeginFrame`
(`frame.go`), which runs before the views read, never into a view. Something that must wait until they have caught up
(removing the repository whose menu is running) is queued with `a.AfterFrame(fn)`; `EndFrame` runs it and asks for
another beat. What a module must do after a repository has been read goes into `afterRefresh` in `watch.go`, in the
order given there.

**A new `app` method.** It goes on the facade of the module whose state it reads or writes (`func (em EdMod) Xxx()` in
an editors file; callers write `a.Ed().Xxx()`), not on `App`. A module calls another module's facade methods directly (`em.a.Term().Xxx()` inside a facade method,
`a.Term().Xxx()` in free functions and command closures) and reads its own workspace state through its `st()` accessor
(`em.st().Docs`, not `em.a.Ws.Editor.Docs`). What it may not do is reach into another module's data: fields of its state
structs (`modules/cross-refs`), or methods and fields of any type declared in another module's files
(`modules/foreign-state-calls`, so `PanelOf(r).save()` from the workspaces module is a `GitMod` method). Both are held
at 0. A new file in `internal/app` is added to its module's `Files` in `internal/arch/modules.go` (or to `CoreFiles` if
it really is composition code) and to the table in `docs/architecture/app.md`; `TestAppFiles` / `TestModuleDoc` fail
until it is. A new module is an entry in `AppModules` (name, facade, files, state) plus a `type XxxMod struct{ a *App
}`, its accessor and its `st()` at the top of the module's first file.

**New `app` state.** It belongs to a module (listed in `internal/arch/modules.go`): add it to that module's state struct
on `Workspace` or `Repo`, and give other files facade methods rather than fields (`modules/cross-refs` = 0). Session state
reaches state.json on its own (`saveTick` at the end of a beat, at most every 2 s); a change another window or process
must see at once calls `a.MarkDirty()`, which queues a single `Flush`.

**A new ui view.** Pass it the state it reads (`a.W.Settings()`, a module's read accessor, `winOf(win)` / `wsOf(win, wsp)`),
concrete module facade values (`actEd app.EdMod`, `actTree app.TreeMod`, `actWin app.WinMod`, …), and either callbacks
or one small interface (`xxxAppActs`, or a shared interface in `internal/ui/acts.go`) for what's left on `*app.App`,
each at most 8 methods. When several functions of a panel need the same ones, they become methods of the region's struct
(`gitPanel`, `fileTree`, `histPage`, `area`, `bottomPanel`…), which the composition function fills in with a keyed literal;
no ui function takes more than 8 parameters (`ui/wide-param-funcs` = 0). A view function runs once: show `app` state through `read` / `readList` / `look` / `when`,
rebuild a small block with `remake`, and wrap callbacks for pointer moves, scrolling, drag and drop and timers in `act`
(`ui/live.go`). Wider views also take `win *app.Window` / `wsp *app.Workspace` for window and workspace state. Only the
ten composition functions (`View`, `root`, `center`, `sidebar`, `rightBar`, `bottomBar`, `titleBar`, `statusBar`,
`dialogs`, `SettingsView`) take `*app.App` (`ui/app-param-funcs` = 10). View-only state
is a signal or variable in the function that builds the element (hover, a half-done press), or, when it must outlive the
element (scroll positions), goes into `winState` / `wsView` in `ui/winstate.go`; never into `app`. See
[docs/architecture/ui.md](docs/architecture/ui.md). A new region, overlay or window also needs a step in
`TestAccessLabels`.

## Single instance, real windows and measuring memory

**Single instance**: a Grove launched without `WORKBENCH_STATE` takes the single-instance lock; if one is already
running (say, the one you use every day), it hands its arguments over and exits. So manual testing and memory
measurement always use `WORKBENCH_STATE=<temp dir>` (such an instance skips the lock, leaves the default state.json
alone and has its own termd), and `WORKBENCH_LOGS=<temp dir>` for logs. Add `WORKBENCH_SINGLE=1` only when testing
single instance itself, and first check with `pgrep -fl Grove` that no other instance is running. Only kill pids you
started; never kill by name.

**Measure memory** with `tools/measure/`: `measure.sh <label> <Grove.app>` builds a `WORKBENCH_STATE` from a seed
(`seed/idle.json` / `allopen.json`), copies `seed/window-state.json` (fixed 1440×880), and launches once via
`open -g -n --env …` with `WORKBENCH_LOGS` and `MYGO_FRAME_STATS=all`. It records the footprint and child shells every
few seconds, sends TERM once it has run long enough, and `report.py` prints the summary. Don't run the binary directly:
the app would come to the front and steal the keyboard. `longrun.sh` is the 8 h long run, best started yourself in a
terminal.

The 100 MB idle / 300 MB hard limits apply to the Grove process itself (its `phys_footprint`). Language servers run as
separate child processes and are reported on their own: `samples.csv` has `lsp_procs` / `lsp_rss_bytes` columns (every
other descendant of Grove that isn't a terminal shell, something under one, or termd), and `report.py` prints them as a
separate line and table column. They don't count toward Grove's limits.

Rules built into the scripts; don't work around them:

- Start only once the machine's input idle time (`HIDIdleTime`) is ≥ 60 s; if not, check again every 20 s for up to
  45 min, then write `SKIPPED`.
- Once launched, send no events to the window ("everything open" is set up with `WORKBENCH_ALLOPEN`, not by
  clicking).
- Record `git status --porcelain=v2 --branch` for every repo before and after measuring; if they differ, report
  `REPO CHANGED`.
- Changes of the frontmost app go into `front.txt`; stretches where the measured Grove (by pid) was frontmost are
  listed separately in the summary and not counted. If another smoke test / measurement is running, wait for it to
  finish first (it competes for CPU, and when it quits the system hands the front to some other window).
- The workspace points at a copy on the internal disk (a freshly built ad hoc-signed app hangs reading removable
  volumes, see [Tester gotchas](docs/testing.md#tester-gotchas)), and the copy includes ignored directories (whether
  `node_modules` is there changes empty directories and search counts).
- Machine load affects launch time: `meta.txt` has `uptime` from before launch and after measuring; check the load
  before comparing times.

Follow the same rules when measuring by hand:

- Don't turn on `WORKBENCH_CAPTURE` (it adds an extra window bitmap).
- The measured instance may become frontmost midway (someone clicked its window, or the frontmost app was killed and
  the system activated the next one). Once frontmost, anything that keeps drawing (the pointer over it, the blinking
  caret of a text field) makes frame counts rise and memory jump into the two hundreds. Check `front=` and frame counts
  in the log, and only use samples with `front=other` and unchanged frame counts.
- Measure both with and without focus. The editor's caret doesn't blink, nor does the terminal's unless "Cursor blink"
  is on, because each blink is a frame and mygo only releases window-sized frame memory after 2 seconds without a new
  one: if something draws again while focused, measuring only without focus misses one or two hundred MB.
- Window position (`window-state.json`) lives in the `WORKBENCH_STATE` directory. A new directory doesn't have one, so
  the window opens at the default position; measured in the background, it may be fully covered by the frontmost app's
  window, mygo then stops drawing frames, and idle memory drops to about 63 MiB, which isn't comparable with other
  numbers. Use `tools/measure/seed/window-state.json`.

## Directory layout

Every package belongs to one layer (`leaf` → `logic` → `widget` / `app` → `ui` → `main`, plus `test`), and a layer says
which layers it may import and whether it builds widgets. The table is `internal/arch/layers.go`; it generates the one in
[docs/architecture.md](docs/architecture.md#layers), and `TestRatchet` checks every import against it. **A new package**
goes into `Layers` there first (then `go test ./internal/arch -run TestLayerDoc -update`); if two packages of one layer
need the same thing, move it down to a leaf rather than importing sideways. For what each package does, see
[docs/architecture.md](docs/architecture.md#directories).

- `cmd/workbench`: entry point, single instance, subcommand dispatch (`termd`, `askpass`, `cli`), window wiring and auto-updates
- `internal/app`: per-window state machine (`Window` / `Workspace`), module facades, command registry and `app.Windows`;
  `internal/app/problems` and `internal/app/langclient` are subpackages reaching `app` only through their `Host` interfaces
- `internal/repo`: repository domain model (`app.Repo` alias), worktrees, op queue and per-repo attachments
- `internal/ui` (+ `internal/uikit`): pure UI built once and updated on beats via `ui/live.go`; never imports write IO or
  mutates `app`/`docs`/`workspace` fields directly
- `internal/ged`, `internal/gmd` (+ `internal/css`): Grove's own editor/diff widget and Markdown preview widget, using
  only mygo's public layout/drawing/input APIs
- Leaf packages (`internal/core`, `text`, `textenc`, `shellrun`, `procs`, `safefile`, `langserver`, `keys`, `peer`, `emoji`,
  `i18n`, `css`, `fuzzy`, `globs`, `graph`, `highlight`, `linediff`, `words`, `fonts`, `version`, `crash`, `appicon`) and
  logic packages (`git`, `files`, `docs`, `backup`, `cli`, `editorconfig`, `search`, `watch`, `workspace`, `outline`, `mdprep`, `history`, `termd`,
  `askpass`, `tasks`, `snippets`, `render`, `lsp`, `repo`): build no widgets and never depend on `app` or `ui`
- `internal/arch` (structural ratchet tests), `internal/testutil` & `internal/uitest` (test helpers and UI driver),
  `tools/measure` (memory measurement scripts), `tools/release` (checks the files of a release), `tools/test.sh` (the whole
  suite, split over processes), `resources/` (bundled fonts and licenses) and `assets/icon.png`
