# Testing and acceptance

## Before committing

Run from the repo root:

```sh
GOTOOLCHAIN=auto go vet ./...
GOTOOLCHAIN=auto go test -count=1 ./...   # two to three minutes on an idle machine: internal/ui and internal/app take about two minutes each, in parallel
GOTOOLCHAIN=auto go test -race -timeout 30m ./...   # UI tests also run under -race; 10–15 minutes, nearly all internal/ui,
                                                    # so raise go test's default 10-minute per-package timeout
WORKBENCH_TEST_WS=<.code-workspace or directory> GOTOOLCHAIN=auto go test ./...   # adds the read-only tests against a real workspace (they skip when unset)
mkdir -p <dir> && WORKBENCH_SHOT=<dir> GOTOOLCHAIN=auto go test -run 'TestScreenshot|TestAboutView' -v ./internal/ui/   # screenshots; copy the ones to update into docs/screenshots/
GOTOOLCHAIN=auto go test -run TestCatalog ./internal/i18n/   # after changing UI text, first collect zh-CN.json with -update, then add translations to en.json
GOTOOLCHAIN=auto go test -run '^$' -bench . -benchtime 20x ./internal/search/ ./internal/fuzzy/   # search / fuzzy-match speed
GOTOOLCHAIN=auto go tool mygo build -skip-dmg -skip-notarize -sign -
WORKBENCH_STATE=<dir> WORKBENCH_LOGS=<dir> GOTOOLCHAIN=auto go tool mygo dev -background -sign -   # live reload: saving Go code rebuilds and relaunches "Grove Dev" (in .mygo/dev); -background makes it start in the background each time instead of coming to the front; Ctrl+C stops it. Always set WORKBENCH_STATE so your everyday state is left alone
open -n -g -a build/darwin-arm64/Grove.app --env WORKBENCH_STATE=<dir> --env WORKBENCH_LOGS=<dir>   # after 30 seconds, footprint -p <pid> --noCategories -f bytes, then kill only that pid
open -n -g -a build/darwin-arm64/Grove.app --env WORKBENCH_STATE=<dir> --env "WORKBENCH_ALLOPEN=async def"   # "everything open" memory (two diffs, search, the current repo's terminals all started)
open -n -a build/darwin-arm64/Grove.app --env WORKBENCH_STATE=<dir> --env WORKBENCH_FOCUS=editor   # memory with focus (editor or terminal; check with lsappinfo front that it is frontmost); add -g for without focus; --env WORKBENCH_CARET_REST=off to compare with a caret that never rests
```

**README screenshots** (light, gitbar, history-all, history-graph, split-editors, terminals, start-page) render the
English interface with English sample repos and the author "Alex Chen" (`shotEnglish` / `shotAuthor` in
`internal/ui/shot_test.go`). Only `light.png` (`TestScreenshot`) reads a real workspace: point `WORKBENCH_SHOT_WS` at
a workspace of `git clone file://…` copies with some uncommitted changes, make sure the clones aren't shallow (a
shallow clone shows a single "grafted" commit in History), and run with `ZDOTDIR=<dir>` whose `.zshrc` sets a plain
`PS1='%1~ %# '`, so the terminal doesn't show your own prompt.

For routine memory measurement use `tools/measure/measure.sh`; the method and rules are in the
[Single instance, real windows and measuring memory](../AGENTS.md#single-instance-real-windows-and-measuring-memory)
section of AGENTS.md.

Anything screenshots can't verify (system menus, native dialogs, vibrancy, input methods, native drag and drop,
shortcuts in a real window) needs manual testing; say in the PR what you tested and how.

After a behavior change, update README.md and README.zh-CN.md (features, shortcuts), the "## Unreleased" section of
`CHANGELOG.md`, `docs/architecture.md` or the matching page under `docs/architecture/`, and `docs/shortcuts.md`
(`go test -run TestShortcutDoc ./internal/app/ -update`). Record newly hit problems in
[mygo-pitfalls.md](mygo-pitfalls.md).

### Flaky tests

A test that sometimes fails and passes when rerun is a bug, in the test or in the code: CI doesn't rerun failed tests,
so fix it instead of retrying. The causes found so far:

- **Assuming an order that isn't fixed.** Processes, goroutines and watcher events started together finish in any
  order. `TestLSPCustomPerRepo` took `sp.Named("zzls")[0]` as the first repo's server, but the three servers start
  concurrently, so it sometimes asked another repo's server and waited out the full 15 s. Look things up by a key
  (the server's root, the file's path) rather than by position.
- **Checking right after an asynchronous step.** "The server is up" doesn't mean "didOpen arrived". Wait for the
  thing you check (`wait(…)`, from `testutil.Waiter`), not for an earlier step.
- **A key pressed while a command is still starting.** `TestListJSON` pressed ⌃C as soon as `sleep 30` showed as busy,
  but the shell hands the terminal to the child before the child has become `sleep`; until then the child still
  ignores SIGINT like the interactive shell, so the ⌃C was lost and the wait ran out (seen on the macOS runner). Press
  it again until the command stops.
- **A background result compared with newer state.** `TestDiffEditStageDiscard` sometimes found nothing to undo. This one
  was a bug in the app: the check for outside changes read the file's mtime after the first discard was saved, but got
  back to the main thread after the second, took the difference for another program's change and reloaded the file,
  which drops the undo history. When a result comes back, compare it with the state it started from, not only with the
  current one. To test such an order without relying on load, hold the result back by swapping `a.W.Update` while the
  work starts (`TestSyncAfterSave`).
- **Fixed time budgets.** Write timing assertions as `testutil.Budget(…)` (relaxed under `-race`), and make waits
  generous: a wait only costs time when it fails. When the budget is about how much work the code does, compare
  `testutil.CPUTime(t)` before and after instead of the clock: time spent waiting for a core on a busy machine isn't
  counted (`TestHistogramScatteredBalanced` took 1.9 s by the clock at a load of about 50, and 0.2 s otherwise).
- **Relying on a file being read within 40 ms.** Opening a tab waits up to `Process.QuickLoad` for the content and
  otherwise finishes in the background, so a test that uses the buffer right after `OpenFile` fails when the disk or CPU
  is busy. Wait until the tab has loaded, or, to test the immediate path itself, raise `a.W.Proc.QuickLoad`
  (`TestTreeClickNoBlank`). Setting the default to 0 and running the tests shows every test that relies on it.
- **A time limit of the app itself.** `TestTermTabs` found no folder for a terminal: closing a window gives `lsof` 500 ms
  to answer, because it waits on the main thread, and next to the other packages' tests that wasn't enough. Such limits
  are fields of `app.Process` that `Offline()` relaxes for every test (`CwdTimeout`).
- **A fake that records calls without a lock.** Moving to the Trash runs in the background, so a fake that appends to a
  slice races with the test reading it (`TestTreeMultiSelect`). Use `uitest.FakeTrash`, or put a mutex in the fake. To
  bring out races like this, run the suite under `-race` with a short sleep at the start of the goroutines in
  `internal/core`.
- **An interval that has run out before the test gets to it.** `TestBigReloadThrottle` expects a change right after a
  read to be put off until 600 ms after that read *started*, but under `-race` and load reading the 9 MB file alone
  took up to 2.4 s, so reloading at once was correct. Don't raise the interval: let the test set the moment it is
  counted from, as late as possible (there: when the background result gets back to the main thread).
- **A time budget hiding wasted work.** `TestSelectorNesting` takes 50 ms here under `-race` but went over its 300 ms
  budget on three nightly runs in a week: the CSS parser scanned the whole 200 KB selector over ten times before
  noticing it was nested too deep. Before raising a budget, profile the test; where you can, also assert the amount of
  work (bytes scanned, steps taken), which doesn't depend on the machine.
- **A time budget that no longer covers the work it was written for.** A test timed five frames of a
  3000-item list to make sure numbering an item doesn't count its siblings from the start. Numbering later moved from
  drawing to layout, which ran before the clock started: the test went over its budget on a busy machine, yet passed
  with the slow counting put back. Check the work itself, and put the old code back and see the test fail before trusting
  it.

To check a suspect, run it many times under load, e.g.
`GOTOOLCHAIN=auto go test -count=20 -run '^TestX$' ./internal/app/` while another package's tests run alongside. When
the full suite runs on a heavily loaded machine, the watch tests in `internal/watch` are the most sensitive; if one
fails, rerun it on its own first, and if it then passes, look for one of the causes above.

## How testing is split up

### Logic packages

`internal/app`, `git`, `files`, `docs`, `workspace`, `search`, `fuzzy`, `watch`, `i18n`, `testutil` and the other logic
packages are unit tested with temporary directories and temporary repos, and run under `-race`.

- The search acceptance criterion (100,000 lines < 1 s) is checked by `TestHundredThousandLines` in `internal/search`.
  Performance tests are `BenchmarkHundredThousandLines`, `BenchmarkWorkspace` (on the real workspace
  `WORKBENCH_TEST_WS` points to, read-only, skipped when unset) and `BenchmarkScorePath` in `internal/fuzzy`.
- The watch acceptance criterion (updates within 1 s of an external file change or commit) is checked by
  `TestWatchRepo` in `internal/watch` and `TestWatchFollowsExternalChanges` in `internal/app`. They cover external
  edits, new files, commits, switching branches and switching back, and measure the time from the change to the UI
  state being updated. The watch tests all use temporary repos in `t.TempDir()`; point `TMPDIR` at an external volume
  to run them again on another file system.
- Budgets for timing assertions are written as `testutil.Budget(…)` and relaxed automatically under `-race`.
- Table tests for the command registry are in `internal/app`: `TestShortcutConflicts` (shortcut conflicts, computed
  per dispatch context), `TestShortcutDoc` (`docs/shortcuts.md` matches the registry; after changing shortcuts, run it
  with `-update` to regenerate) and `TestMenuStructure`.
- `TestRatchet` in `internal/arch` measures the code's structure with go/types and fails if any metric is higher than
  `internal/arch/baseline.json` (struct sizes, `go` statements in app, ui writes to app/docs fields, mygo editor uses,
  layering inversions, ui tests' direct field references…). When a metric goes down, run it with `-update` to lock in
  the lower value; `-update` never raises one. Raising a value by hand needs a reason in the PR.
- `TestCatalog` in `internal/i18n` checks that `zh-CN.json` contains every Chinese string in the code, that `en.json`
  is complete, and that placeholders match.

### UI

`internal/ui` drives the whole window in memory with mygo's `Tester`, without opening a real window. The App + Tester
setup, the waiting helpers and the state accessors come from the driver `internal/uitest` (`newUI` / `newDriver` wrap
`uitest.Start`); the queue comes from `internal/testutil`. `Start` replaces every system seam on `a.W.Host`: the
browser, Finder and Quick Look do nothing, the open / save panels answer as if cancelled and Move to Trash fails, so a
test can't reach the real Trash or system panels by accident; a test that needs one installs a recording fake
(`uitest.FakeTrash`, `OnOpenDialog`, …).

- Read and change state through `uitest` rather than through fields: document text, caret and selection
  (`uitest.Text` / `Select` / `Cursor` / `Selected`), readiness (`AllLoaded` / `Idle` / `Ready`), settings
  (`SetSettings`), window layout (`SetBottomBar` / `SetRightBar` / `SetFullDiff` / `SetUnified` / `SetSidebarMode` …),
  repos and their status (`Repos` / `Status` / `Worktrees` / `Queued`, in `repos.go`), a repo's history (`Commits` /
  `HistReady` / `ExpandedCommit`, in `history.go`), a tab's state (`Rel` / `Kind` / `Loading` / `Buf`, in `docs.go`) and
  the palette, search and terminals (`PaletteItems` / `SearchDone` / `Term`, in `workspace.go`).
  `App` / `Repo` / `Doc` fields move; going through the driver keeps those moves out of the test files. If a test needs
  state the driver doesn't offer yet, add an accessor there.
- `uitest.Tester` wraps mygo's `Tester` (`tester.go`, `menu.go`):
  - `Frame()` first has the window read `app`'s state again (`Beat`), then draws until no more frames are requested, at
    most four. That lets a test change `app` directly and look at the result.
  - The input helpers (`Click`, `Key`, `Move`, `Scroll`…) don't beat. A real window reads `app` again only after input, a
    command or `a.W.Update`, so a callback that forgets to say it changed something (`act` in `ui/live.go`) fails a test
    that looks at the screen right after the input, before any `Frame()`.
  - `ClickAt` repeated at the same point is a double click, then a triple click; `Advance` half a second or more in
    between for separate clicks. `Advance(d)` runs what is due within d; it is the only way to wait for a timer.
  - `Find` returns the whole box of an element, clipped or scrolled out of sight or not. `Visible` returns the part that
    shows, false when there is none.
  - Menus are drawn in the window: `Menu()` lists the outermost open menu ("-" is a separator), `ChooseMenuItem(path...)`
    clicks through submenus and reports a disabled item as an error, `CloseMenu()` closes without choosing.
  - `newTester` makes one for a window or widget other than the workbench.
- UI tests also run under `-race`. For example, renaming changes document fields on the main thread, so a background
  file read has to copy those fields first; only UI tests cover races like this.
- Every entry point of a new feature (shortcut, title bar button, sidebar page, panel item, context menu, ⌘-click in
  the terminal) must actually be triggered by a Tester test.
- The Settings window uses a second Tester (`newTester(t, SettingsView(a), …)`) that shares one `App` with the main
  window.
- `newUI` draws the editor area's start page empty (`winOf(a.W).bareStart = true`): the start page lists file names and
  words like "Worktrees" that would collide with those in the sidebar and right panel (the Tester finds elements by text, and
  `HasText` matches substrings). Tests that need the start page set it back to `false` after `newUI` and restore it with
  `t.Cleanup`.
- For the English UI use `i18n.Set("en")` + `Tester.SetLocale(i18n.Locale())`; `TestEnglishUI` checks that the main
  window, context menus and the Command Palette contain no Chinese.
- Things to watch out for when writing Tester tests are in the "Testing and Tester" section of
  [mygo-pitfalls.md](mygo-pitfalls.md).

### Multiple repos

Behavior that involves "every repo visible at once" is tested with `testutil.ThreeRepos`: three temporary repos in one
workspace, with interleaved commit times, two with changes and one clean. Tests check that every repo is listed at
the same time, that a write operation in the second repo affects only that repo (comparing the other repos' HEAD and
status), that ⌘1–9 jumps to and switches the current repo, and the order and pills of the merged history.
New features must pass multi-repo tests.

### Real workspaces

Write operations are tested only on temporary repos created with `testutil.TempRepo` / `testutil.NewRepo`. Each kind is
built with git once per test process and written out from memory after that (`testutil/template.go`): git commands take
about 10 ms each, and building every repo from scratch took over a third of the suite's time. Tests that
read a real workspace (`TestStatusMatchesPorcelain`, `TestWorkbenchView`, `TestScreenshot`, `BenchmarkWorkspace`) are
read-only and only run when `WORKBENCH_TEST_WS=<.code-workspace or directory>` is set; otherwise they skip, so nothing
notices when a UI change breaks them: run them after changing the window's layout. Before and after a read-only smoke test,
`git status --porcelain=v2` / `git submodule status` / `HEAD` / `git stash list` must be identical.

### Caret and memory

- Measure real-window memory the way AGENTS.md describes: with a separate `WORKBENCH_STATE`, and with local clones of
  the workspace's repos as the test workspace. To rule out the shell's influence, use `/bin/cat` as the terminal shell.
  Measure without focus / with focus for 30 s / with focus for 90 s separately, recording `footprint` + `ps -o time`
  every 5 seconds and frame counts with `MYGO_FRAME_STATS=all`.
- Before a release, measure four scenarios: idle, everything open, editor focused for 90 s, terminal focused for 90 s.
  Check the launch peak separately with categorized footprint samples every 0.3 s. Don't turn on `WORKBENCH_CAPTURE`
  while measuring.

### Git

Tests involving write operations all use temporary repos; real repos are only used for read-only tests.

- **Hunk operations**: in `internal/git`, patches from `git.HunkPatch` are actually fed to `git apply` and checked
  against the index / working tree (start and end of file, no trailing newline, CRLF, special file names, touching only
  one of two hunks, the file changing again after the diff was read); in the UI, `TestHunkOps` is the hunk part of
  `TestGitOps` (stage / unstage / discard a hunk, J / K, ⌥J / ⌥K).
- **Line staging**: `TestLinesPatch` feeds patches from `LinesPatch` to `git apply --cached` / `git apply` (paired
  lines, extra lines, only the old side selected, no trailing newline), and `TestLinesEdits` checks the pairing rules;
  the UI's `TestLineStaging` selects lines with `DiffModel.SetSelectedLines`, stages / unstages / discards once each, and
  compares against `git diff --cached`.
- **blame**: `TestBlameParse` in `internal/git` runs a real `git blame --porcelain` (`--author` / `--date` pin the
  author and time zone, a rename with `git mv`, an uncommitted change to the last line); the UI's `TestBlameGutter`
  checks that the gutter updates on scroll, clicking selects the commit in the history, unsaved changes are shown
  faded, it rereads after save / commit, and the history version tab and closing behavior.
- **Submodules**: `testutil.SubmoduleRepo(t, name)` creates a library repo (two commits) and a main repo; in the main
  repo, `vendor/lib` is initialized and `vendor/lib 2` (a path with a space) is deinitialized.
  Cloning from a local path needs `protocol.file.allow=always`, enabled only in the test environment: `SubmoduleRepo`
  uses `-c` itself; UI tests initialize through the app's `RunOp`, so the test first sets
  `t.Setenv("GIT_CONFIG_COUNT", "1")`, `GIT_CONFIG_KEY_0=protocol.file.allow` and `GIT_CONFIG_VALUE_0=always`. The app
  itself never adds this config.
  `TestReadSubmodules` / `TestStatusSubField` check status reading and the diff description; `TestSubmodules` covers
  tree rows, adding as a repo, the repo menu, the pill, discarding and initializing.
- **Read-only behavior**: startup, refresh and opening tabs never run write commands.

### Web pages and clipboard

`uitest.Start` replaces `a.W.Host.OpenURL` with a function that opens nothing (a test that checks the address installs
one that records it with `uitest.OnOpenURL`), and tests use made-up remote URLs, so nothing touches the network.
Clipboard operations go through the window's `Process` (`a.W.Proc.CopyText` /
`ReadClipboard` / `CopyFiles`); both test packages' `TestMain` set `app.System = app.System.Offline()`, an in-process
clipboard, so the system clipboard is never touched. A test that checks what was copied replaces `a.W.Proc.CopyText`
(or `app.System.CopyText` before it creates the App).

### Terminal

- In UI tests the shell is `/bin/sh` (`setBar` writes it into state.json so the user's zsh config doesn't run); the
  initial state (bottom panel open or closed, `terms` in the session) has to be written before `newUI`.
- `readyPane` waits for the shell prompt; `typeLine` types a line and waits for output (`testutil.WaitTerm` /
  `WaitTermGone`).
- Starting on demand is checked with `a.Term().StartedPanes()` (the number of shells started and still running); sessions
  are checked through `sessions[…].terms` after `Flush`, calling `EvalSymlinks` before comparing directories.
- ⌘-click in the terminal uses `Tester.HoldModifiers(Cmd)` + `Move` vertically, finds link positions with
  `Terminal.HoveredLink()`, and checks opened URLs with `Tester.OpenedURLs()`.
- Measure memory the way AGENTS.md describes: with a real zsh, recording child processes' footprint separately; close
  the bottom panel of every repo, compare before and after starting on demand, and with `WORKBENCH_TERMS=all` measure
  3 × 2 without focus / with focus for 90 s.

### Terminal background process (termd)

- Tests in `internal/termd` start a `Server` inside the test process, with the socket at `SockPath(t.TempDir())`
  (when `t.TempDir()` is too long, it switches to a short path under `$TMPDIR` named after the directory), and
  `t.Cleanup` calls `Stop` and removes the socket and `.lock`.
- Only `TestSpawnDetached` actually starts a child process (the test binary re-enters `Main` with
  `WORKBENCH_TERMD_HELPER=1` and the `termd` argument), and shuts it down at the end.
- UI tests replace `app.System.TermdStart` with an in-process `Server`, and the `termDaemon` setting is written into
  state.json before `newUI`. `termKey` goes through `a.W.Update`, so after typing, use `wait(...)` until the queue has
  been processed; to type into the terminal again after ⇧⌘C, first do `a.Win().RequestTermFocus(nil); tt.Frame()`.
- **Smoke test** (real app and termd): use a separate `WORKBENCH_STATE` / `WORKBENCH_LOGS` so the instance has its own
  termd, and an app built with `mygo build -debug` (the release build ignores the two variables below).
  1. Launch the first time with `WORKBENCH_TERM_CMD='echo MARK-$$'`, wait for the prompt, then end the app with TERM;
     use `pgrep -f 'Grove.app/Contents/MacOS/Grove termd'` to confirm termd is still running and the shell is still its
     child.
  2. Launch a second time without that variable and confirm the screen still shows the same `MARK-<pid>` (take a look
     with a `WORKBENCH_CAPTURE` shot), and that termd.log has only 1 session.
  3. Finally `kill -TERM` this termd (it hangs up the shell and removes the socket); only end processes you started.
- **Measuring termd memory**: record the memory of the app, termd and its child shells separately (the shells are
  children of termd, not of the app); keep the window in the background and only use samples taken with front=other:

  ```bash
  A=…/Grove.app; P=$(pgrep -nf "$A/Contents/MacOS/Grove\$"); D=$(pgrep -f "$A/Contents/MacOS/Grove termd")
  footprint -p $P --noCategories -f bytes | grep phys_footprint; footprint -p $D --noCategories -f bytes | grep phys_footprint
  for k in $(pgrep -P $D); do footprint -p $k --noCategories -f bytes | grep phys_footprint; done; ps -o pid,ppid,rss,command -p $D
  ```

### Pre-release checks

- **Accessibility labels**: `TestAccessLabels` walks through a dozen or so states of the main window, every page of
  Settings and the About window, checking that buttons have names a screen reader can use. New regions / overlays /
  windows need drawing steps added to the test before they are covered. The check reads the accessibility tree
  (`Tester.Access()`), which holds every element that can be clicked or focused, so anything clickable needs a name.
  `TestAccessProbe` checks the check itself: of three controls it must report exactly the unnamed one.
- **Opening paths**: `TestOpenArgs` tests on temporary repos (in the workspace, outside the workspace, a plain
  directory, not found, another `.code-workspace`), and confirms after "Add Repository" that the contents of the
  `.code-workspace` are completely unchanged.
  Real single-instance and `open -a` testing needs two processes: use a separate `WORKBENCH_STATE` / `WORKBENCH_LOGS`
  plus `WORKBENCH_SINGLE=1`, check first with `pgrep -fl Grove` that no other instance is running (otherwise the
  arguments go to the running instance), and end only the processes you started, by pid.
- **Crash logs**: tests in `internal/crash` run in a temporary directory; on a real machine use `WORKBENCH_PANIC=1` +
  `WORKBENCH_LOGS=<temp dir>`, leaving `~/Library/Logs/Grove/` alone.
- **Versions**: `TestVersions` checks that CHANGELOG has a section for the version in `mygo.json` and that the mygo
  version matches the pinned one; the release steps are in [release.md](release.md).
- **Memory gate**: before tagging, measure the release build idle and "everything open" with `tools/measure/measure.sh`
  and run `python3 -I tools/measure/report.py gate <run dir>...`. It exits 0 when every run passes, 1 when one is over
  a line (any sample above 300 MB, or the idle run's stable median above 100 MB; decimal MB, slightly stricter than
  MiB), and 2 when a run can't be used (SKIPPED, REPO CHANGED, the app quit early, no stable samples), which means
  measure again rather than release. The "everything open" run is only held to the 300 MB cap. The `allopen.json` seed
  opens files in five repos (`@REPO0@`–`@REPO4@`), so that run needs a workspace with at least five repos, copied to
  the internal disk with ignored directories (`-w <copy>/five.code-workspace`).

## Acceptance criteria

The acceptance criteria are checked by the timing, memory and behavior tests above. Acceptance is complete only when
all tests pass and the necessary manual testing is done. Memory requirements: idle ≤ 100 MB, hard cap 300 MB.
