# Testing and acceptance

## Before committing

Run the standard verification commands from the repo root (full build, live-reload, screenshot, benchmark and
`WORKBENCH_*` flags live in [AGENTS.md](../AGENTS.md#commands)):

```sh
GOTOOLCHAIN=auto go vet ./...
GOTOOLCHAIN=auto go test -count=1 ./...               # ~2–3 min on an idle machine
GOTOOLCHAIN=auto go test -race -timeout 30m ./...     # ~10–15 min (mostly internal/ui; raises default 10m cap)
tools/test.sh [ui|app|rest|all] [-race]               # the same tests, internal/ui and internal/app split over processes
GOTOOLCHAIN=auto go test -run TestCatalog ./internal/i18n/      # after UI copy edits: lists what en.json is missing or has extra
GOTOOLCHAIN=auto go test -run TestShortcutDoc ./internal/app/   # run with -update after shortcut edits
```

`tools/test.sh` runs every test once, like `go test -count=1 ./...`, but several processes at a time (`JOBS`, 4 by
default). It prints one line per part that passed and the whole output of one that didn't.

Set `WORKBENCH_TEST_WS=<.code-workspace or directory>` to include the read-only real-workspace tests.

Tests that only run on request are skipped by all of the above, so nothing notices when they break. Run them after a
change that could reach them: the screenshot tests with `WORKBENCH_SHOT=<dir>` (every `TestScreenshot…` in
`internal/ui`, about 300 pictures), the measurements with `WORKBENCH_MEASURE=1 go test -run TestMeasure ./internal/...`
(`TestMeasureIncremental` builds a large repository and takes half a minute), and the real language servers with
`WORKBENCH_LSP_REAL=1`.

**README screenshots** (light, gitbar, history-all, history-graph, split-editors, terminals, start-page) render the
English interface with English sample repos and the author "Alex Chen" (`shotEnglish` / `shotAuthor` in
`internal/ui/shot_test.go`). Only `light.png` (`TestScreenshot`) reads a real workspace: point `WORKBENCH_SHOT_WS` at
a workspace of `git clone file://…` copies with some uncommitted changes, make sure the clones aren't shallow (a
shallow clone shows a single "grafted" commit in History), and run with `ZDOTDIR=<dir>` whose `.zshrc` sets a plain
`PS1='%1~ %# '`, so the terminal doesn't show your own prompt.

For routine memory measurement use `tools/measure/measure.sh`; the method and rules are in the
[Single instance, real windows and measuring memory](../AGENTS.md#single-instance-real-windows-and-measuring-memory)
section of AGENTS.md.

Anything screenshots can't verify (system menus, native dialogs, input methods, native drag and drop,
shortcuts in a real window) needs manual testing; say in the PR what you tested and how.

After a behavior change, update README.md and README.zh-CN.md (features, shortcuts), the "## Unreleased" section of
`CHANGELOG.md`, `docs/architecture.md` or the matching page under `docs/architecture/`, and `docs/shortcuts.md`
(`go test -run TestShortcutDoc ./internal/app/ -update`). Record newly hit problems in
[pitfalls.md](pitfalls.md).

### Flaky tests

A test that sometimes fails and passes when rerun is a bug, in the test or in the code: CI doesn't rerun failed tests,
so fix it instead of retrying. The causes found so far:

- **Assuming an order that isn't fixed.** Processes, goroutines and watcher events started together finish in any
  order. `TestLSPCustomPerRepo` took `sp.Named("zzls")[0]` as the first repo's server, but the three servers start
  concurrently, so it sometimes asked another repo's server and waited out the full 15 s. Look things up by a key
  (the server's root, the file's path) rather than by position.
- **Checking right after an asynchronous step.** "The server is up" doesn't mean "didOpen arrived". Wait for the
  thing you check (`wait(…)`, from `testutil.Waiter`), not for an earlier step. `TestTermTabs` recorded each shell's
  folder as soon as the prompts were up, but folders are read by pid and a background step looked the pid up: at a load
  of 46 the second tab's wasn't known yet and its folder came out empty. Wait for `p.Job() == ""` first.
- **A fake that says "received" before it has changed anything.** The fake language server (`internal/lsp/lsptest`)
  counted a notification first and applied it afterwards, and tests waited for the count and then read the text.
  `TestDocumentSync` read the text from before the change at a load of 45; with a 30 ms pause between the two steps
  `TestWatchedFilesOverflowReloads` failed too. A fake that tests wait on changes its state and what it reports about it
  under one lock (`Server.commit`), so the wait can't end in between.
- **A key pressed while a command is still starting.** `TestListJSON` pressed ⌃C as soon as `sleep 30` showed as busy,
  but the shell hands the terminal to the child before the child has become `sleep`; until then the child still
  ignores SIGINT like the interactive shell, so the ⌃C was lost and the wait ran out (seen on the macOS runner). Press
  it again until the command stops. It also failed every time when the tests themselves were started with SIGINT ignored
  (a background job of a script, `nohup`): Go leaves an ignored signal ignored and children inherit that, so `TestMain`
  in `internal/termd` catches SIGINT in that case.
- **A background result compared with newer state.** `TestDiffEditStageDiscard` sometimes found nothing to undo. This one
  was a bug in the app: the check for outside changes read the file's mtime after the first discard was saved, but got
  back to the main thread after the second, took the difference for another program's change and reloaded the file,
  which drops the undo history. When a result comes back, compare it with the state it started from, not only with the
  current one. To test such an order without relying on load, hold the result back by swapping `a.W.Update` while the
  work starts (`TestSyncAfterSave`).
- **Fixed time budgets.** Write timing assertions as `testutil.Budget(…)` (relaxed under `-race`), and make waits
  generous: a wait only costs time when it fails. When the budget is about how much work the code does, compare
  `testutil.CPUTime(t)` before and after instead of the clock: time spent waiting for a core on a busy machine isn't
  counted (`TestHistogramScatteredBalanced` took 1.9 s by the clock at a load of about 50, and 0.2 s otherwise;
  `TestInlineHTMLTagsLinear`, 10 ms of work, took 306 ms on the CI runner). The clock is for what waits: a process, a
  timeout, a reply. Work spread over every core needs CPU time most of all: `TestMeasureEncodings` compares two searches,
  and by the clock the ratio was between 4 and 13 on a busy machine, by CPU time 2.1 to 2.2.
- **The test's own setup inside the timed span.** `TestSlowLoadAfterDelay` allows the main thread 540 ms to come back
  from opening a file whose read is held, and once took 894 ms. The clock started before the arguments of the call were
  evaluated, and one of them ran `git rev-parse` in a subprocess: 250–385 ms at a load of 16, while the open itself took
  40–57 ms. Start the clock after everything the test does for itself, so that the span holds only what the budget is
  about.
- **A signal sent to a shell that has just forked.** A test of `shellrun.KillGroup` sent `SIGTERM` to the group of
  `sh -c "trap 'exit 0' TERM; sleep 300 & echo \$!; wait"` as soon as it had read the pid, and waited out the whole
  grace: the `sleep` was still between `fork` and `exec`, where a signal the shell traps is noted and then dropped
  (40 of 40 runs; see "Git" in [pitfalls.md](pitfalls.md)). A test that needs `SIGTERM` to be enough starts no
  long-lived child (`trap 'exit 0' TERM; while :; do sleep 0.05; done`); one about children uses `SIGKILL`, or ignores
  the signal on purpose (`trap '' TERM` is inherited).
- **Reading a process right after starting it.** `TestCleanOrphans` asked once for the program of a shell it had
  just started and got none instead of `/bin/sh`: a process's arguments can't be read for a moment. Reading them straight after `Start` returned failed 5 times in 3000 (and 3 more times they weren't the new
  program's yet), and a child a shell has forked is still the shell until it execs. Wait until the answer is what the test
  expects instead of asserting on the first answer.
- **A process the command left behind.** `git commit` (and `merge`, `fetch`, `rebase` …) finishes by starting
  `git maintenance run --auto --detach`, which carries on after the command has returned: it outlived `git commit` in
  292 of 300 runs here, by up to 0.8 ms, and removes `.git/objects/maintenance.lock` on its way out. `testutil` reads a
  repository it has just built in order to copy it for later tests; it listed that file and then failed to read it
  (`lstat …/maintenance.lock: no such file or directory`, on three CI runs, in whichever test built a repository
  first). Repositories from `testutil` carry `maintenance.auto=false` in their config, so neither the test's git nor
  the app's starts it (`TestNoBackgroundGit`); a repository a test makes itself (`git clone`, `git init --bare`) still
  does. A shell does the same: zsh saves its history when its terminal has closed, to `$ZDOTDIR/.zsh_history` on macOS
  (`/etc/zshrc` sets `HISTFILE`), so `TestTermZshReportsDir`, which points `ZDOTDIR` at a temporary directory, once
  ended with `TempDir RemoveAll cleanup: … directory not empty`. Its directory now holds a `.zshrc` that unsets
  `HISTFILE`.
- **The app still writing when the test ends.** Renaming or moving a file moves its local history in the background, and
  `a.Close` doesn't wait for it. `TestMoveFolderWithNestedRepo` ended right after its last move and failed on CI with
  the same `directory not empty`, for `history` in its state directory (1 of 360 runs here). `newTestApp` and
  `uitest.Start` now wait for the queued moves before the temporary directories go (`testutil.Settle`).
- **A write error taken for the end of a connection.** This one was a bug in the app. `TestNewAbandonedBeforeHello`
  attached to a terminal session and closed it at once. termd was still writing the first frame, got an error because
  the window had already closed its end, and closed the socket before reading the `kill` the window had written just
  before, so the session stayed. With a long scrollback the first frame takes seconds, and the session was left every
  time (`TestKillBeforeFirstFrame`). When a write fails, what the other side sent before closing may still be unread:
  stop writing and let the reader get to the end.
- **Relying on a file being read within 40 ms.** Opening a tab waits up to `Process.QuickLoad` for the content and
  otherwise finishes in the background, so a test that uses the buffer right after `OpenFile` fails when the disk or CPU
  is busy. Wait until the tab has loaded, or, to test the immediate path itself, raise `a.W.Proc.QuickLoad`
  (`TestTreeClickNoBlank`). Setting the default to 0 and running the tests shows every test that relies on it.
- **The other side isn't waiting yet.** This one was a bug in the app too. `TestTreeClickNoBlank` waited out its whole
  30 s and found the file still loading: the background read had finished before the main thread got to the `select` that
  takes the result, a send with a `default` found nobody there, and the result went into the queue behind the very wait
  it should have ended. Users saw a blank frame after 40 ms. When a hand-over falls back to another way, only the
  receiver leaving may trigger that, not its being late: it closes a channel when it goes. `testing/synctest` puts the
  two sides in either order without sleeping (`TestQuickLoadReadBeforeWait`).
- **A time limit of the app itself.** `TestTermTabs` found no folder for a terminal: closing a window gave `lsof` 500 ms
  to answer, because it waited on the main thread, and next to the other packages' tests that wasn't enough. (Folders are
  read from the kernel now, without a limit.) Make such limits fields of `app.Process`, so that `Offline()` can relax them for
  every test.
- **A shortened limit left on for the next step.** `TestRefreshTimesOut` sets `RepoReadTimeout` to 300 ms so that a hung
  git is given up on quickly, and then read the repository once more, with git working again, under the same 300 ms;
  `TestRunStream` ran its last three commands under the 800 ms "no progress" limit it had set for the step before. On a
  busy machine the healthy steps ran past those limits. A test that shortens a limit puts it back before the steps that
  aren't about it.
- **Comparing pictures while something else moves.** `TestTipsSwitchInPlace` compares the first frame of a tooltip with one
  five frames later, over the whole window. The history panel was still loading at a load of 57, so its spinner had turned
  in between and every pair differed. Hide or finish whatever moves by itself before comparing; to see whether that is the
  cause, slow the read down for one run (a `time.Sleep` in `git.Log` made it fail every time).
- **Standing in for a restart by clearing the old object.** `TestTaskLeavesBackgroundShells` made a terminal look like one
  from a reopened window by detaching it and emptying its fields, then attached the same `TermPane` again. When the old
  connection had not gone yet, termd told it that the session was taken over; that callback checks the pane's generation,
  which the test had reset to the same number, so it cleared the session of the new connection. In the app a reopened
  window has new panes. Build a new object, as the real path does.
- **A request that waits behind work the test started.** `termd.List` takes every session's lock and gives up after
  5 s, and a session holds its lock while it draws the first frame with the whole scrollback: 80 ms for 50,000 lines,
  1.4 s under `-race`, over 5 s under `-race` on a busy machine. `TestKillBeforeFirstFrame` and
  `TestAttachLongScrollback` then failed with `i/o timeout`. `mustList` asks again when the request timed out, and the
  package's waits take `testutil.Budget`.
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
- **Waiting for something to be gone while the list it is in is being read again.** `!hasFile(r, "a.txt")` is true for
  every file until the new list is there, so the wait ended too early and the next check found other files missing. Wait
  with `goneFile`, which also asks that the list has been read.
- **The developer's own shell configuration.** `TestTerminalLinks` waited 15 s for a prompt that never came: its zsh read
  the real `~/.zshrc`, whose completions and plugins take half a second on an idle machine and far longer on a busy one.
  `TestMain` in `internal/ui` and `internal/app` goes through `testutil.Run`, which points `ZDOTDIR` at an empty
  configuration (one set from outside is kept). A test that needs its own `.zshrc` sets `ZDOTDIR` itself (`zshState`).
- **Shortening a package variable that goroutines of earlier tests still read.** `TestConnWriteFailed` set `sendTimeout`
  in `internal/termd` to 300 ms; a connection left by an earlier test read it from its own goroutine (`writer`, `drain`)
  when its `Read` started, and `-race` reported a data race in one full run at a load of 100. A value that
  background goroutines read belongs to the thing they serve: each `Conn` takes its two timeouts when it is made
  (`newConn`), the defaults are constants, and a test shortens them on its own connection before the goroutines start.
  The server's hooks in that package (`handshakeTimeout`, `clientWriteTimeout`, `killGroup`…) are still package
  variables; they have not been reported, their servers are stopped and waited for when a test ends.

To check a suspect, run it many times under load, e.g.
`GOTOOLCHAIN=auto go test -count=20 -run '^TestX$' ./internal/app/` while another package's tests run alongside. When
the full suite runs on a heavily loaded machine, the watch tests in `internal/watch` are the most sensitive; if one
fails, rerun it on its own first, and if it then passes, look for one of the causes above.

## How testing is split up

### Running at the same time

- **`internal/ui` and `internal/app` can't use `t.Parallel()`.** mygo keeps one signal graph per process, so two tests at
  once either panic ("Testers of two tests ran at once") or race. `tools/test.sh` splits them over processes
  instead, locally and on CI.
- **`internal/git` does use it.** Nearly all of its time is spent waiting for git. Start a new test there with
  `t.Parallel()` unless it changes the environment (`t.Setenv`, `testutil.HoldGit`) or a package variable, or checks how
  long something takes. A test without it runs alone, before the parallel ones continue.

### Helpers

Look in `internal/testutil` before writing a helper: files (`ReadFile`, `Exists`, `RealPath`, `Script`, `Encode`),
repositories (`TempRepo`, `NewRepo`, `ThreeRepos`, `SubmoduleRepo`, `ConflictRepo`), long histories in one git process
(`ManyCommits`, `CommitsAt`), workspace files (`Workspace`, `NamedWorkspace`) and memory (`HeapMB`). A helper that two
packages need goes there; one that only UI tests need goes into `internal/ui/helpers_test.go` or `internal/uitest`. A
test that only takes screenshots starts with `dir := shotDir(t)`, which skips it when `WORKBENCH_SHOT` is unset.

On macOS `/usr/bin/git` is a wrapper that looks up the real git on every start, about 13 ms of CPU each time. Importing
`testutil` puts the real one first on the test process's `PATH` (`testutil/gitpath.go`), for the test's own git and the
app's.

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
- Tests that need Unix process APIs (`syscall.Kill`, `Setpgid`, process groups) go into `*_unix_test.go`
  files with `//go:build unix`, so `GOOS=windows GOARCH=amd64 go vet ./...` (run by CI) still compiles every
  test package; on macOS the same tests run as before.
- Table tests for the command registry are in `internal/app`: `TestShortcutConflicts` (shortcut conflicts, computed
  per dispatch context), `TestShortcutDoc` (`docs/shortcuts.md` matches the registry; after changing shortcuts, run it
  with `-update` to regenerate) and `TestMenuStructure`.
- `TestRatchet` in `internal/arch` measures the code's structure with go/types and fails if any metric is higher than
  `internal/arch/baseline.json` (struct sizes, `go` statements in app, ui writes to app/docs fields, imports against
  the layer table, ui tests' direct field references…). When a metric goes down, run it with `-update` to lock in
  the lower value; `-update` never raises one. Raising a value by hand needs a reason in the PR. The field and method
  counts of the big structs are only reported (`-v`), not compared. It type-checks the test files from source but asks
  `go list` only for the packages themselves: with `-test` every package is compiled a second time together with its
  tests, which is most of what the arch tests would then wait for.
- `TestCatalog` in `internal/i18n` collects every Chinese string in the code and checks that `en.json` has exactly
  those keys (it lists what is missing or extra), that every translation is filled in, and that placeholders match.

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
  `HistReady` / `OpenCommits`, in `history.go`), a tab's state (`Rel` / `Kind` / `Loading` / `Buf`, in `docs.go`) and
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
- `newUI` opens the right and bottom panels unless the test wrote its own state.json (the app itself first opens with only
  the sidebar and the editor, see `TestFirstLaunchLayout`), and draws the editor area's start page empty
  (`winOf(a.W).bareStart = true`): the start page lists file names and command names that would collide with those in the
  sidebar and the title bar (the Tester finds elements by text, and `HasText` matches substrings). Tests that need the
  start page set it back to `false` after `newUI` and restore it with `t.Cleanup`.
- For the English UI use `i18n.Set("en")` + `Tester.SetLocale(i18n.Locale())` (with `t.Cleanup(func() { i18n.Set("") })`);
  `TestEnglishUI` checks that the main window, context menus and the Command Palette contain no Chinese.

#### Tester gotchas

- **Initial state**: `ui.NewTester` draws the first frame immediately on creation, using whatever is already in
  `state.json`. To start with a closed bottom bar or `/bin/sh`, write `state.json` *before* `newUI` (`termState` /
  `setBar`); changing `a.W.Shared` / `a.W.Lay` afterwards is too late. When testing session tab restoration with a raw
  `app.New`, call `a.Start()` explicitly.
- **Queue and dialogs**: `testutil.NewQueue` holds 256 callbacks and drains only via `wait` / `Drain`, so never loop on
  `a.W.Update` on the test goroutine. After `a.Ask` or closing a dialog (`Dismiss` / `Cancel` / click), run `tt.Frame()`
  once before looking for dialog text or sending keys underneath. Check toasts with `tt.HasText` in UI tests (a beat
  empties `a.Said()`; only `app` tests read it directly).
- **Finding and clicking elements**:
  - `Find` requires exact text and searches top-most overlays first; `HasText` matches substrings. `Spans` runs match
    only by `Label`, not text; `wui.Toggle` appears as `wui.RoleToggleButton` in `accessTree`.
  - `Click` hits the element's center: a standalone link paragraph in Markdown spans the whole column, so clicking its
    center misses the link — wrap test links mid-sentence (e.g. `去看[另一篇](other.md)吧`).
  - For list cells whose `RowLabel` sits on the outer cell while an inner row or search field handles clicks, use
    `clickRow` / `rightClickRow` / `mustClickRow` / `mustRightClickRow` (`clickrow_test.go`).
  - `tt.Type` hands text straight to the focused input. A real window presses the key first and types only if no element
    took it: use `tt.TypeKeys` for inputs inside a list row or a panel that handles keys.
  - `view.files` (`⇧⌘E`) toggles the sidebar; to guarantee Files is open, call `a.Ed().ShowSidebar(workspace.ModeFiles)`
    + `a.Tree().EnsureFiles(r)`.
- **Pixels, timers and real windows**:
  - `tt.Frame()` runs layout only; `tt.Image()` rasterizes. Don't count `Tester` frames as wall-clock time (1,800 frames
    finish in < 1 s). Compare colors with `inkDist` tolerance (text is anti-aliased) and use `inkRunsOver(…, 20)`
    for faint fills.
  - Wait for a probe event (`probe`) before asserting "watcher should not fire", and wait for search result text rather
    than `Done` alone (150 ms debounce). Don't run real `go vet` / `tsc` / `cargo` in tests — use tiny shell commands or
    temp scripts with `Settings.Shell = "/bin/sh"`.
  - Native AppKit drag sessions cannot run in `Tester`; test `App.DropOnDoc` / `DropOnTerm` directly. On real windows,
    with **Keep unsaved changes when quitting** off, unsaved tabs block `SIGTERM` (confirm temp `WORKBENCH_STATE`, then `kill -9` only your own PID), and ad hoc builds
    hang on unapproved removable volumes (use an internal-disk clone).
- Other non-obvious mygo / Git / macOS traps live in [pitfalls.md](pitfalls.md).

### Random comparisons

State that can be computed in two ways, or must survive a round trip, gets a test that does random things and compares.
These found bugs that fixed cases and reading had missed several times over:

| Test | Random steps | Compared with |
|---|---|---|
| `TestTreeDiffRandom` (`app`) | files, folders and links written, removed, renamed | the incremental tree with a full read |
| `TestSessionRandom` (`app`) | tabs opened, split, dragged, mirrored, reopened with an encoding | tabs before saving with those after reopening |
| `TestStageRandomLines` (`app`), `TestPatchRandom` (`git`) | texts with mixed line breaks | staged hunks and lines with `git apply` and the buffer |
| `TestRandomCommands` (`ged`) | editor commands, typing with everything it adds, pasting, dragging text | the widget with the buffer after every step, the text after undoing all of it with the original, after redoing with the end |

- Derive everything from a seed in the subtest's name, and print the list of steps on a failure.
- Check what must hold after every step (one tab in one group, no empty group), not only the final comparison.
- Keep a few seeds that finish in about 2 seconds. While working on that code, run some hundred more, split over
  processes; count the seeds that passed instead of reading only the last line.
- Leave a difference that is deliberate out of the steps, with a comment that says why.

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

Follow the measurement rules in
[AGENTS.md](../AGENTS.md#single-instance-real-windows-and-measuring-memory) (separate `WORKBENCH_STATE`, internal-disk
local clones, fixed `window-state.json`, no `WORKBENCH_CAPTURE`; use `/bin/cat` as the shell to isolate shell memory):

- Measure without focus, with focus for 30 s, and with focus for 90 s separately, sampling `footprint` + `ps -o time`
  every 5 s with `MYGO_FRAME_STATS=all`.
- Before a release, measure four scenarios (idle and everything open, which the memory gate under
  [Pre-release checks](#pre-release-checks) judges, plus editor focused 90 s and terminal focused 90 s) and the launch
  peak with categorized `footprint` samples every 0.3 s.

### Git

Tests involving write operations all use temporary repos; real repos are only used for read-only tests.

- **Hunk operations**: in `internal/git`, patches from `git.Patch` are actually fed to `git apply` and checked
  against the index / working tree (start and end of file, no trailing newline, CRLF, special file names, touching only
  one of two hunks, the file changing again after the diff was read); in the UI, `TestHunkOps` is the hunk part of
  `TestGitOps` (stage / unstage / discard a hunk, J / K, ⌥J / ⌥K).
- **Line staging**: `TestLinesEdits` checks the pairing rules (paired lines, extra lines, only the old side selected),
  `TestPatchRandom` applies patches between random texts with `git apply`, and `TestStageRandomLines` stages random texts
  hunk by hunk and checks that lines, whole hunks and discarding in the buffer agree, with all three line breaks mixed;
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
  windows need drawing steps added to the test before they are covered. The check reads what screen
  readers get (`Tester.AccessAll()`), which lists every element that can be clicked or focused, so anything clickable needs
  a name.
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
