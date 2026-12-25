# Git

[← Architecture overview](../architecture.md)

The Git panel and merged history that show every repository at once; how git commands run (read-only, the write queue,
credentials); and branches, history, the commit graph, worktrees, submodules and more. Diff tabs and hunk / line staging
live in [staging.md](staging.md).

## All repositories visible at once

This is Grove's first principle: the file tree, Git panel, search and history all list every repository in the workspace
at the same time; there is no "current repository + switcher" view. New features must follow it too — don't add a list
that shows only the current repository.

The "current repository" (`Current()`) still exists, but it is used in only a few places: where a new terminal opens and
the "Current repository" page of the right-panel history. Clicking in the file tree or Git panel updates it (`UseRepo` /
`SelectRepo`); ⌘1–⌘9 jump to the nth repository (`JumpRepo`). Switching tabs doesn't: the bottom panel would jump to
another repository's terminals, starting shells on the way.

Git commands that act on one repository (menu bar, shortcuts, Command Palette, `>git …`) and the branch pill and sync
buttons in the title bar use `GitRepo()`: the repository touched last, where moving to one of its tabs counts as touching
it. `UseRepo` sets it, and so does `followDoc`, which runs in `syncChangeSel` (every way of changing the current tab ends
there). Pushing with a file of beta open must push beta, even if alpha was clicked last. When the target isn't the
repository in the breadcrumb, the branch pill starts with its name. `git.rebaseInteractive` is the exception: it acts on
the commit selected in the history panel.

The branch pill (`headButton` in `ui/titlebar.go`) is one button for every state. What it is on comes from `Repo.HeadName()`:
the branch, the branch being rebased while a rebase is under way, or "Detached HEAD · <short hash>" (`git.DetachedName`);
`Status.Branch` keeps Git's "(detached …)" and is never shown. A stopped operation adds its word (`Ongoing.Badge()`),
which never gives way; in a window below the widest step of `titleFit` the icon and Pull / Push go instead (`roomyFor`). A
repository that couldn't be read is "Failed to load" in red with `badMenu` (the reason, Retry, Copy Error, a terminal), a
plain folder "No Git" with `plainMenu` (`git init`, `OpsMod.InitRepo`).

The left side of the status bar doesn't show the current repository; it shows a summary of all of them (`reposSummary`):
how many repositories, how many have changes / need pushing, which one is merging, and read failures in red. Hovering shows
one line per repository, clicking opens the Git panel. With a single repository it shows that repository's own changes
under the Git panel's names ("Staged 1 · Changes 3"); a stopped operation is left to the title bar then, and a read failure
is "Failed to load" without a count.

### Git panel

Code: `app/changes.go` (`GitRows` and the row model), `ui/gitbar.go` (the list and change rows), `ui/githeader.go` (section headers), `ui/ongoing.go` (the banner and its buttons), `ui/commitbox.go`, `ui/gitstash.go`,
`ui/stashdlg.go`, `ui/worktrees.go` / `ui/wtrows.go` (drawing).

#### Row layout

`GitRows` arranges all repositories into one table. It is asked several times a beat, so the rows are kept in a `rowCache`
(`app/rowcache.go`) together with the list of what they were built from (`rowsDeps`). While nothing in that list has
changed, callers get the same slice back, and the ui's lists take that as "nothing to redo": whatever decides which rows
there are must be in the list. The history panel's rows (`HistRows`, `AllHistRows`) are kept the same way.

Each repository is a section; from top to bottom (a workspace with a single repository has no section header, see
[One repository](#one-repository)):

1. The section header (`RowRepo`, sticky)
2. The banner for an operation in progress (`RowOngoing`)
3. The commit box (`RowCommit`, above the changes, so you don't have to scroll to the end of the section when there are many files)
4. Each group's title and its changes (Conflicts / Staged / Changes), plus note rows
5. The worktree group (only when "Show worktrees in the Git panel" is on in Settings; collapsed by default)
6. The stash group (only when "Show stashes in the Git panel" is on in Settings; collapsed by default)

What is in the way of the next commit comes first; worktrees and stashes are lists to look something up in, so they
never push the changes down. Their headers show name and count just like the Staged / Changes groups (all are drawn by
`foldHeader`), and a list that couldn't be read says so in a row under its header, also while the group is collapsed. A
repository whose working tree is clean has no note row and nothing on its header: no check, no count.

#### One repository

`Workspace.OneRepo()` is the repository when the workspace has exactly one, nil otherwise. Its name and branch are in the
title bar, so nothing below repeats them:

- `GitRows` leaves the `RowRepo` row out and `GitOpen` is always true (there would be nothing to click to open it again). Its
  rows start one level further left (`gitPanel.from`), the empty area below them has the repository's menu, and a failed read
  shows in a strip above the list (`oneRepoBad`, on the file tree's page too). A clean repository gets a note row, "No
  uncommitted changes", also when worktrees or stashes are listed below it.
- The history header has no All Repositories button and no name.
- The file tree has no repository row; see [File tree](files.md#special-rows).
- The page's buttons (`gitPanel.pageTools`) are down to Refresh: Collapse All, Fetch All and Pull All act on several repositories.
- A file's place is written without the repository: `repo.Path` (`repository/path`) and `repo.Dir` (`repository · folder`) in
  `internal/repo/place.go` are the only code that joins the two, and leave the name out when it is the workspace's only
  repository. Quick Open, search results and the search editor, Problems, definitions, hovers, symbols, the start page and
  the output of a replace all go through them. A result from a repository removed since keeps its name.
- Terminal tabs (`TermMod.Label`) and tasks don't carry the name, and the refactor preview has no repository rows.

A second repository brings all of it back: the views follow `OneRepo` through `remake` / `when`.

Section folding is `PanelOf(r).Fold`:

- `FoldAuto`: expanded when there are changes, collapsed to one line when clean. Repositories with worktrees (while
  worktrees are shown) or with a merge / rebase stopped halfway are also expanded, so the worktree block and the banner are visible.
- `FoldOpen` / `FoldClosed`: once the user clicks the arrow, their choice wins; it is saved in the session's `git`.

#### Show worktrees / stashes toggles

The two toggles are `Settings.ShowWorktrees` / `ShowStashes` (the zero value is off, so old state.json files need no
migration), in Settings and as "Show Worktree List" / "Show Stash List" in the View menu and the Command Palette
(`view.worktrees`, `view.stashes`; turning one on where there is nothing to list says so). `Repo` (`internal/repo`) knows
nothing of settings: the places that need the toggles read them from the window's `Window.Shared.Settings`.

`GitMod.WtListed(r)` decides whether a section has the worktree group: the setting is on, the repository has linked worktrees
(or they couldn't be read), and it isn't itself a linked worktree whose main repository is open in the workspace too, since
that section lists the same worktrees already. Where it is false:

- `GitRows` emits no worktree block, `GitOpen`'s auto-expand ignores `HasWorktrees`, and the header draws no worktree count;
- `WtShown` / `wtTracked` are both false (no `WtInfo` is computed, no folders are watched; the session's `WtOpen` is
  kept, so the group is as it was once the main repository is removed).

When a toggle changes, `SettingsChanged` → each window's `syncShownGroups` finishes up: turning it off collapses `WtExp`,
runs `clearRefHistories`, drops `WtInfo`, and stops watching via `syncWtWatch`; turning it on recomputes from `WtOpen` and
reattaches the watchers. Both run `syncChangeSel`, clearing a selection that sat on a row that no longer exists.

With stashes off, `appendStashes` simply emits no rows and the header draws no stash count; `r.Extra.Stashes` is still read,
and `git.stash` / `git.stashPop` still work.

#### Change groups and change rows

Untracked files and unstaged changes share the "Changes" group (`groupKind`, `groupTitle`):

- Order follows `Status.Changes` (tracked first, untracked after them), and the count is the sum of both; when there are
  only untracked files the group is still called "Changes".
- Each row keeps its own `Change.Kind` (letter, color, discard, stage and folder expansion work as before).
- The group header's + is `StageUnstaged`: with no conflicts it is a path-less `git add -A` (passing paths would exceed
  macOS's command-line length limit with tens of thousands of changed files), or `git add -u` when no untracked file is
  listed (`addAll`: with `status.showUntrackedFiles=no`, `-A` would add files nobody saw); with conflicts it passes paths,
  `git add -A -- …`, never a path-less `add -A` / `-u` (that would stage the conflicted files too, which marks them resolved).
- Staging whole files (a row, the selected rows, the group's +, Stage All) and "Commit all N files" first save the files
  they stage that have unsaved edits (`savedFirst`): `git add` reads the disk, so it would stage the text from before the
  edits, and a conflict resolved in the editor but not saved would go in with its markers. Only files listed as not staged
  are saved, as Save All on quit does (trailing spaces and final newline by the settings, no formatter); an unsaved file
  the list doesn't show stays unsaved. If another program has changed the file, it asks before overwriting; when the
  answer is no, or a file can't be saved, nothing is staged or committed. A file deleted on disk is staged as deleted, not
  written back.
- The group header's discard leaves untracked files alone; it is hidden when the group is entirely untracked files. It
  restores exactly the files listed when it asked (`pathOp`): a plain `git restore .` would also drop edits made while
  the question was open, and fails as a whole when a file has conflicts.
- A new file added with `git add -N` (`Change.IntentToAdd`) has only its name in the index, so `git restore` would empty
  it. Discarding one treats it like an untracked file: the question says delete, and `git rm -f` removes file and entry;
  the group header's discard leaves it alone and says so.
- The new name of an unstaged rename (`mv`, then `git add -N`) has only its name in the index too. Discarding the rename,
  alone, in a selection or with the group, restores the old name and removes the new one (`discardWayOf` says how each
  change is discarded).

Selected files can be stashed on their own from their context menu (`CanStash`, see [Stashes](#stashes)); conflicted files
and submodules can't, and the greyed item says why.

Change rows, files in a stash and files in a commit are all rendered the same way (`changeLabel`): the file tree's file
icon on the left, the status letter (`codeLetter`) at the end of the row; for files in a commit it sits to the right of the
line counts; on a hovered change row the letter gives way to the buttons. When space is short the path shrinks first; the
file name is truncated only if it is longer than the whole row.

The buttons on group titles (`groupRow`) appear only when the pointer is over them (or the title is selected and the
list has the keyboard, `rowHot`); right-click (`groupMenu`) offers the same actions.

#### Section header

The section header (`ui/githeader.go`), left to right: the fold arrow, the repository name, the
branch button, the linked-worktree marker, and one amber block (`alertBlock`): the operation in progress, or "conflicts" when
the header is collapsed, nothing is in progress and files conflict (after popping a stash, say). When collapsed, also the
stash count / worktree count. On the right, depending on the situation: the queue button / a reading spinner / a ! for a
read failure / "Not a Git repository" / the change count (a clean repository shows nothing), and finally this repository's
pull / push buttons, when there is something to pull or push (`syncPair`).

The reading spinner (here, in the panel header and Repositories header in place of the refresh button, and the status
bar's "Refreshing…") goes through `showReading` (`ui/widgets.go`) / `anyReading` (`ui/gitbar.go`): a refresh only counts
as reading once it has run for `readWait` (400 ms, from `Repo.LoadStart()`, set by `BeginLoad`), or at once when the
repository has never been read or the refresh was `WhyManual`; until then `showReading` asks for a beat at the moment
the wait is over (`wakeIn`). Every git operation refreshes, and so does the watcher right after it; most take tens of
milliseconds, and showing the spinner at once made the header's right side jump between spinner and count (moving Pull /
Push).

The pull / push buttons are `syncPair` in `ui/sync.go`, in the title bar and in section headers: Pull is there
when the repository is behind (`canPull`), Push when it is ahead or the remote doesn't have its branch yet (`canPush`),
each with the number of commits after the icon, and both stay, spinning, while `Pulling(r)` / `Pushing(r)` is running or
queued. Clicking goes through `OpsMod.Pull` / `Push`; there is no separate set of git calls. "Doesn't have it yet" is a
branch without an upstream (pushed with `-u`), or one whose upstream is configured but missing on the remote as of the
last fetch (`UpstreamMissing`: the first commit in a clone of an empty repository, or a branch deleted on the remote),
for which Git reports no ahead / behind at all. The panel header's Pull All appears by the same rule (`TotalBehind`),
and the title bar's Fetch only when the repository has a remote.

Once commits that were pushed have been rewritten (rebased, amended, reset), neither pulling nor pushing is right, and one
button, "Force Push…", stands in for the pair (`syncState.canForce`; it asks, like the menu item). `app.Rewrote` decides:
nothing is stopped, there are commits on both sides, and the remote branch as last fetched is a commit this branch itself
once stood on (`Extra.Rewrote`, read from the reflog of the branch by `git.Rewrote`). What someone else pushed was never the
tip of this branch, so then the pair stays; so it does when the branch pushes somewhere other than its upstream.
`TestRewroteRandom` compares the rule with a record of every commit the branch ever had.

#### Selection, multi-select and inline buttons

A row's identity is `ChangeRow.Key()` (repository + row kind + change kind + path). The list selects by key (`Select`,
and `SelectMany` over the `ui.Set` in `Git.Chosen`), and so does the app (`Workspace.Git.Sel`): rows can come, go and move
(a refresh, a repository added, removed or moved, worktrees shown) and Stage and Discard still never act on whatever took
its place; `GitSelRow` finds where it is now, -1 when the row is gone. `PickGitRow(key, how)` is the one way in for
the user's choice, and `how` says whether it was the keyboard, a click, a double click or Return (`GitPick`): arrow
keys skip rows that can't be selected, a click on one doesn't move the selection. A selection the app moved goes to the
list on the next beat. A row that has no tab of its own (a worktree, a stash, an untracked folder) is `held` together with
the tab that was open then: the selection stays there until another tab is opened.

- Multi-select operations (`StageChanges` / `UnstageChanges` / `DiscardChanges` / `OpenDiffs`) are first grouped by
  repository (`byRepo`), then queued in each repository's own queue; opening more than 20 Diffs at once asks for confirmation first.
  Unstaging a staged rename passes both paths (`Unstage` adds `Change.Orig`), or the deletion of the old path would stay staged.
- The inline buttons that appear on a hovered change row (or the selected row when the list has the keyboard, `rowHot`;
  `changeActions` / `stageActions` in `ui/gitbar.go`) use `MenuChanges`, with the same convention as the context menu
  (`actOn` in `app/chosen.go`): if the row under the pointer is part of a multi-selection of two or more rows, the
  action applies to all selected rows; otherwise only to that row. Stash and worktree rows show theirs at the same times.
- The arrow keys also stop on group titles (`keyStop`; a click on a title only folds it, `canStop`), so every group can be
  opened without the mouse. ← and → are `FoldGitRow`, as in the file tree: → opens the selected title, worktree, stash or
  untracked folder, ← closes it, and on a row that is closed or can't be opened ← goes to the row it belongs to
  (`rowDepth`).
- When the list has focus, Space / ⌘⌫ are `changes.toggleStage` / `changes.discard` (context `GitList`; the list handles
  the keys itself, `gitKeys`, and they are also available in the Command Palette), acting on `KeyChanges`.
- The list's `OnActivate` covers both Return and a double click, told apart by the last input the list saw (`gitPress`).
  Return is `PickEnter`; a double click (`PickPin`) opens the file in a pinned tab or opens the
  worktree in the workspace. Of the two only Return expands / collapses the selected title, worktree, stash or untracked
  folder, so it works even with the pointer resting on that row (a click on the row toggles it itself).
- When staging / unstaging / discarding will move the selected row away, `markGitAfter` first records where the selection
  goes: the next unselected row of the same group in any repository, else the row itself in its new group, else the
  nearest row. After the status is reread, if `syncChangeSel` can't follow the current tab, the selection lands there.
  If the main area was showing the diff of that row, it shows the new one (`showChange`), so the diff and the selection
  never point at different files; a tab switched to in the meantime stays, and so does everything when a whole group is
  staged (`stayAfter`).

#### Commit box

There is one per repository (`PanelOf(r).CommitOpen` / `CommitMsg`), below the section header (and the banner) and above
the change groups. Committing, amending the last commit and the commit message history live in `app/commit.go`.

- When it is expanded (`CommitShown`): there are staged changes, a message has been written, an amend is in progress, or
  the user opened the commit box. While a merge or rebase is stopped, staged changes alone don't expand it and its folded
  row isn't there either: the banner has the button that goes on, and "Write a Message…" there opens the box.
- `ShowCommit` scrolls the section header to the top (`ScrollStart`) so the sticky header doesn't cover it. ⌘↩
  commits the box that has the keyboard.
- The box is a row of the list, so its text, focus and input-method state survive whatever the other rows do (`gitItems`
  replaces a row only when its `ChangeRow.Shape()` changes).
- One box does it all (`commitRow`): an input with a thin border and a full-width "✓ Commit …" split button
  (`commitSplitButton`) always below it. The button spells out the consequence: "Commit N files", "Commit all N files" when
  nothing is staged, or "Amend Commit"; clicking it with no message runs `OpenCommit`. Any unusual explanation goes on a line
  below the button (`commitHint`).
- The button's ▾ and the box's context menu are the same menu (`commitBoxMenu`): Commit and Push (`CommitPush`, which
  ignores the auto-push setting; when it can't push, `CommitPushWhy` gives the reason), Amend Last Commit, Undo Last
  Commit.
- When committing isn't possible (`CommitWhy`), the button is drawn gray and clicking it doesn't commit, but `Disabled` is
  not used (mygo's `Disabled` suppresses the tooltip); the tooltip gives the reason (`CommitWhy`).
- The last 30 commit messages (`MaxCommitMsgs`, shared by all repositories) are stored in `Shared.CommitMsgs`; ↑↓ cycles
  through them when the box is empty.

"Commit all N files" (`CommitsAll`): runs `git add -A` first and then commits, including untracked files; if the add
fails, nothing is committed. This path isn't taken when there are conflicts or an operation in progress. If a git command
is running / queued in the repository, or its status is being read, the commit is held off (a toast asks you to click
again in a moment) so that other files don't get committed along with it.

When amending, if the last commit has already been pushed (`HeadPushed`), `AskDanger` asks first: amending means a force push.

#### Banner and other buttons

- The in-progress banner's (`ongoingRow`) buttons are small and labeled (`bannerButton`), always in one row: what doesn't fit
  goes into "More" (`barItems` in `ui/bars.go`), Write a Message… first, never the next step. Only the next step can have the
  accent background (see [Operations in progress](#operations-in-progress)).
- The row under an expanded worktree (`wtSummaryRow`) shows "N commits · N files" and +/−.
- Actions in the other panels (the conflict bar, the Diff line-selection bar and hunk buttons, search's Replace All, the
  rebase wizard, the terminal's exit overlay) all use the same `iconAction` (`ui/widgets.go`): icon only, its screen-reader
  name is the text the button used to carry; when `why` is non-empty it is drawn gray, the reason goes in the tooltip, and clicking does nothing.

### Merged history

Besides the "Current repository" page, the right-panel history has an "All Repositories" page (`Window.Lay.HistAll`,
drawn by `histPage.allRepos` in `ui/histall.go`).

- `AllHistRows` does a k-way merge of each repository's page of commits by author time (`%at`). Repositories load at
  different rates, so it only merges down to the time every repository has reached (the horizon). Near the end of the list
  `LoadMoreAllHistory` loads another page, only for the repositories whose loaded commits are nearly all in the list
  (`allHistLow`): one with a few commits a year isn't read again for every page of a busy one.
- At the top are the repositories with changes, one row each: its name, "Uncommitted changes" and how many, like the first
  row of a single repository's history. There is no heading above them.
- The selection is `Workspace.Hist.AllSel`.
- The All Repositories page draws no commit graph: every commit row writes its repository's name in gray before the
  time (`repoLabel`, cut at `repoLabelMax`). Repositories have no colors: wherever one has to be told from another, its
  name is written out.

## Reads and refresh

All read-only commands carry `GIT_OPTIONAL_LOCKS=0 LC_ALL=C`: the former keeps `git status` from refreshing the index, so
it doesn't fight over the lock with git operations in a terminal; the latter pins the output language so it can be parsed.

Every git process Grove starts (reads, writes, `check-ignore`) drops the variables `git rev-parse --local-env-vars` lists
(`GIT_DIR`, `GIT_WORK_TREE`, `GIT_INDEX_FILE`, ...; `git/env.go`) from the inherited environment: launched from a git hook
or a shell that sets them, every repository's commands would otherwise act on that one repository, whatever `cmd.Dir` is.
`internal/testutil` strips the same list for the git it runs on temporary repositories.

A repository's status is `git status --porcelain=v2 -z --branch` plus `git.Extra`:

- The operation in progress (`Ongoing`) and its progress (`Progress`)
- HEAD, and `HeadRoot` (HEAD has no parent)
- Unpushed commits (`git.UnpushedN`: `rev-list --date-order -n 201 HEAD --not --remotes`, kept to the newest `MaxUnpushed` 200;
  `UnpushedCut` says there were more). The history of the current branch uses the same order, and since a pushed commit's
  ancestors are all pushed, the unpushed commits among its first k rows are the first few of that list: when the loaded
  history is longer than 200 rows, `LoadHistory` lists as many as it has read (`History.unpushed`), and `HistMod.Unpushed`
  / `Pushed` answer from both, so the "Unpushed" marker and "Open on the web" are right for every loaded row. HEAD is always
  the first listed, so `HeadPushed` is exact; the interactive rebase range (a straight line from HEAD, at most 100
  commits) is too.
- Stashes: the newest 50 (`MaxStashes`), how many older ones there are (`StashMore`), and why they couldn't be read (`StashErr`)
- The list of remotes, and the web page of `origin` (or of the first remote when there is no `origin`)
- `GitDir` / `CommonDir` / `Linked` (whether it is a linked worktree)
- Submodules (`Subs`, at most 200)

A diff reads both sides with `LoadDiffContent` (`MaxDiffBytes` 2 MB per side; image diffs 8 MB). Working-tree files are
read by `readWorkFile`: it `lstat`s first, returns a symbolic link's target text (what Git stores for mode 120000) rather
than following it, refuses anything that isn't a regular file (FIFO, device, directory → `errNotRegular`, shown as a
`Note`), and opens with `O_NOFOLLOW | O_NONBLOCK`, checks the opened file again and reads at most the limit + 1 bytes, so a
file swapped for a FIFO or a link to `/dev/zero` can't hang or exhaust memory. Blobs from the index or a commit are read
through `readBlob`; one over the limit is marked `TooLarge` without being loaded whole. When both sides have the same bytes
the change is somewhere else, so only then the file modes are read as well (`fileModes`: `diff-files`, `diff-index` or
`diff-tree --raw`).

`readBlob` (`git/catfile.go`) asks a `git cat-file --batch` process that stays open for 20 seconds after its last use:
starting git takes 20 ms or more, a question to an open process well under 1 ms. At most two idle ones are kept per repository.
Before the index is read again its file is checked, and the process replaced if it may hold an older copy. While a write
command runs, no process is kept for the repository or any worktree sharing its objects (`BeginBlobWrite`): an open pack
file can't be deleted on Windows. Their working directory is the system's temporary one, so they never hold a repository's
folder. When such a process can't be started or breaks off, a single `git cat-file blob` answers instead, with git's own
error message. The same goes for a repository whose folder, `.git` or git directory belongs to another user: the open
process is started with `--git-dir`, which skips git's own ownership check (`safe.directory`).

The old side of an unstaged change is the index entry of `OldName` (`:<old path>`), which differs from the path for a
rename git reports in the working tree (`git mv` then edit, a rename recorded with `git add -N`).

Refreshing has exactly one entry point: `RefreshRepo(r, why)` in `app/watch.go`. One read is a `repoLoad`
(`app/repoload.go`): `planLoad` decides on the main thread what to read, `read` runs in the background, `apply` puts the
result into the `Repo`.

- `why` is one of `WhyManual` / `WhyOpen` / `WhyOp` / `WhySave` / `WhyFileOp` / `WhyWatchGit` / `WhyWatchFiles` /
  `WhyFocus`, recorded in `Repo.LastWhy()` for logs and tests.
- It reads the status, branches and file tree (when needed) in the background, then swaps them all in together on the
  main thread.
- Once the new state is in `Repo`, `afterRefresh(r, refreshDelta)` lets each module catch up, in a fixed order written out
  in one function: language servers reload on a branch switch → the Git panel drops vanished stashes and the file tree
  takes the new submodule states → an in-progress rebase is followed → the history selection stays on its row → folder ↔
  repository switch → worktrees → ref history → the file tree's incremental diff → change marks → this repo's tabs
  (`syncDocs`) → the Git panel selection. New follow-ups go into that function at the right step, not into the read
  callback.
- When only working-tree files changed (`filesOnly`), history and `git.Extra` are not reread; the path hints from the
  watcher and from saves let the file tree update only the affected spots.
- When something in `.git` changed, the history shown is reread only if a reference moved: `git.RefStamp` fingerprints
  HEAD, every branch / tag / remote branch, the config and the shallow boundary from the files themselves, and
  `reloadHistory` compares it with the one taken before the last read. Staging, or a `git status` that rewrites the index,
  leaves it alone, so `git log` doesn't run; without a commit-graph (Optimize Repository writes one) it walks every commit for
  `--date-order` and is the slowest command of a refresh. ⌘R always rereads, and so does a search (its dates can be relative to today).
- A refresh request that arrives during a read is recorded in `r.again`, and one more read runs after the current one
  finishes; reads never run concurrently.
- The git reads of one refresh (status, branches, tags, `git.Extra`, worktrees) share a deadline,
  `Process.RepoReadTimeout` (2 minutes). A git that never returns (a stuck removable or network volume, a hung hook or
  fsmonitor) is killed, the refresh ends with an error on the repository (the "!" pill in the Git panel) and clears
  `Loading`, so later refreshes run again. Every git command started by `git.runTo` also has `WaitDelay` set to 1 s, so
  a killed git whose child process still holds the output pipe doesn't keep the read waiting. If git itself exited with
  0 and only stderr is still held, the read is good; if stdout is, the output may have been cut, so the command runs
  once more (`errCut`).
- When the window comes back to the foreground, `RefreshOnFocus` rereads only the repositories without a watcher (errored,
  folder gone, never started), at most once per 3 seconds; watched repositories aren't reread.

Every Git process starts in `internal/git`: reads through `git.Run` / `RunCtx` (`readConfig` overrides the user settings
that change output, `readEnv` keeps messages in English and takes no optional locks), writes through `RunOp`.
`TestOneDefinition` there fails when another package runs `git` itself, parses `ls-files -u` instead of calling
`git.Unmerged`, or looks up the `.git` directory instead of calling `git.GitDirsCtx`. A read that fails keeps Git's exit
code, because 1 often means "none" rather than an error (`answeredNo`). Output with paths in it is read with `-z`; `git blame`
has no such form and quotes unusual names (`unquotePath`). Its lines are Git's, which end only at a `\n` byte, so
`shownLines` maps them to the editor's (a lone CR ends a line too, UTF-16 is decoded first), and `--no-textconv` keeps
them those of the file.

## Write commands and the queue

Write commands go through `git.RunOp`: non-interactive (`GIT_TERMINAL_PROMPT=0`, `GIT_EDITOR` /
`GIT_SEQUENCE_EDITOR` replaced with `true`, the pager replaced with `cat`), a 2-minute timeout by default, run in their own
process group; on cancel the whole group gets SIGTERM, then SIGKILL. A command that exited with 0 succeeded
(`shellrun.Succeeded`), even if a process its hook left in the background still holds the output pipe, or the cancel came
too late to stop it. Messages are handed over in UTF-8, so `newOp` overrides `i18n.commitEncoding`.

Each repository has one queue (`app/queue.go`); `OpsMod.RunOp` enqueues into it, and only one command runs at a time.

An `Op` can carry a `Check` that runs in the background when the op reaches the front of the queue, just before the
command; if it fails, the command doesn't run and the op fails with its message. It re-checks what may have changed
between the confirmation and the run: stash pop / drop (`stashCheck`) verify `stash@{n}` still points at the stash's
hash, and interactive rebase (`rebaseCheck`) verifies HEAD is still the wizard's and nothing is in progress. Amend, undo
and reset verify HEAD is the commit that was shown (`verifyHead`), a hard reset also that no tracked file has changes the
question didn't count (`noNewChanges`), and Force Push that the remote branch hasn't moved since (a fetch in between would
satisfy `--force-with-lease`). Force Push also spells out the branch and where it goes (`Branch.Push`, git's `%(push)`),
the same as in its question: a bare `git push` would follow `push.default=matching`, `remote.*.push` or
`remote.pushDefault` and overwrite other branches too, or push to another remote than the upstream's. Deleting a remote
branch passes the commit whose count the question showed as the lease, so a push by someone else since the last fetch
keeps the branch. Staging verifies there are no conflicts that weren't there when it was clicked (`noNewConflicts`):
behind a pull that stops on one, `git add` would mark it resolved, markers included. Stash apply uses the stash's hash
instead of `stash@{n}`, so a shifted list can't make it apply another stash.

File paths go after `onPaths`, which adds `--literal-pathspecs`: otherwise `app/[id]/page.tsx` is a wildcard that also
matches `app/i/page.tsx`. Ten thousand selected files don't fit on a command line (macOS allows 1 MB, arguments and
environment together): `pathOp` then feeds them to `add`, `restore`, `reset` and `rm` over stdin
(`--pathspec-from-file`), and commands that can't read them from there (`clean`, `ls-files`) run in batches
(`git.ArgBatches`).

- What is running is on the left of the status bar, after the summary and the problems (`runStatus` in `ui/queue.go`): the
  progress of Fetch All / Pull All, then one item per repository with a command running, `GitRepo()` first, named unless it's
  the only repository, with how many wait behind it. At most two things are written out (one below `statusFull`); the rest
  are one item that opens the Git panel. The Git panel's section headers have a spinning queue button. A click on either
  opens the queue menu: `CancelOp` (also the item's ×) cancels the running command and `Dequeue` removes one that hasn't
  started. The title bar has none: Pull and Push spin there while they run and are gray while they wait (`PullWaits`).
- After a cancel, Grove checks for leftover lock files such as `index.lock` (`git.StaleLocks`) and only warns about them,
  never deletes them, since another git process may be running.
- "Fetch All / Pull All" is a `Batch`: repositories are processed one after another in Git panel order, a failure in one
  doesn't affect the rest, the status bar shows progress (`batchLine`), and `StopBatch` cancels the running one and skips the rest.
- Pull defaults to `--ff-only`; Settings can switch it to rebase or merge (`PullArgs`). When both sides have new commits
  that can't work, so after the fetch Grove asks which way to pull this once, Pull with Rebase or Pull with Merge
  (`pullOrAsk`, `askDiverged`), instead of showing Git's refusal. If the reason is that pushed commits were rewritten, the
  question says so. Pull All asks nothing: it counts such a repository as failed and skips the rewritten ones. Rebase runs as
  `pull --rebase --autostash`, because without it git refuses whenever anything is uncommitted, even unrelated files.
- A pull is one `Op` that runs two commands (`pullOp`): `git fetch`, then `Op.Rest` (`git.AfterFetch`) looks at what came in and
  names the rest. `git pull` goes straight on to merging and silently replaces an ignored file (`.env`) when the other side
  added one with that name; in between, Grove checks for such files and stops. Usually the rest is `git merge` or `git rebase`
  onto `@{upstream}`, so there is no second round trip. What only `git pull` takes care of goes back to `git pull` itself: no
  commit yet, an upstream that is gone on the remote (merging the old remote branch would say "Already up to date"), an upstream
  without a remote-tracking branch, and the options `pull.ff=false`, `pull.autostash` and `submodule.recurse`. The output
  panel and the reflog say `git pull`.
- Optimize Repository (`OpsMod.Optimize`, `git.Optimize`) writes two of Git's own caches, because the two slowest commands
  of a refresh are `git status` and, in the history, `git log --date-order`: a commit-graph with changed paths, and the
  untracked cache in the index. One `git -c core.untrackedCache=true status` is enough for the second: Git keeps the cache in the
  index from then on, also through commits, switches, stashes and rebases, so no Git setting is changed. Grove's own reads run
  with `GIT_OPTIONAL_LOCKS=0` and use it without ever writing it. It relies on the modification time of directories, which
  some disks don't update, so `dirTimes` tries that first; and a clone without trees (`--filter=tree:0`) gets a commit-graph without
  changed paths, which would fetch the trees one by one. The operation has no time limit (`Op.Slow`), only Cancel.
- When `--autostash` can't put the changes back cleanly (pull, rebase onto, interactive rebase), git still exits with 0,
  leaves conflict markers in the files and keeps the original changes as a stash. `landed` looks for that in the output
  (`autostashKept`, which knows the wording from before and since git 2.55) and says both in one message with a button that
  opens the first file; Pull All names those repositories once at the end (`Batch.Kept`).
- Popping or applying a stash that conflicts ends the same way (`putStash` in `app/putback.go`): that isn't an operation in
  progress, there is nothing to continue. What was never committed isn't staged by it either. Git leaves the files that did
  merge in the index, so Grove takes those out again, except new files and what was staged before; and marking a conflict as
  resolved resets the file in the index (`settleArgs`) instead of adding it. After the last conflict the message says that
  the stash is still there, with a button to drop it (asks), unless it was applied, which keeps it anyway.

Long tasks with continuous output (like clone) use `RunStream` + `Keep`: `readChunks` reads output in chunks and calls
`Touch` on progress to reset the timeout clock, so a task only times out once it stops making progress.

On failure, `git.Explain` recognizes common errors (rejected, authentication failed, merge conflict, etc.) and gives a
short explanation; the last few lines of git's raw output go into the dialog's details section (`Alert.Detail`), with Copy
next to them, and its Show Output button opens the bottom panel at the full text. When the error isn't one of those, the
raw lines are all there is. What is said when a command succeeds, fails, stops on a
conflict or is canceled is decided in one place; see [Talking to the user](app.md#talking-to-the-user).

Git commands that need a terminal (`git.NeedsTerminal`: `-i`, `-p`, `commit` without `-m` and the like), when typed in the
Command Palette's `>git`, aren't run in the background; a terminal opens to run them instead (`runGitInTerm`).

## Credentials

When git needs a username, password or SSH passphrase, Grove shows a credentials dialog. The code is in `internal/askpass`
(the inter-process layer) and `app/askpass.go` (the dialog).

- It starts lazily, just before the first command that talks to a remote runs: it creates a 0700 folder
  `grove-askpass-<pid>-<random>` under `os.TempDir()` with a 0600 socket and a 0700 script whose content is just
  `exec Grove askpass "$@"`. `Listen` first runs `CleanStale` to remove the folders left behind by processes that have
  exited. On Windows there is no script: `GIT_ASKPASS` is Grove itself (`HelperArgs`). A connection from another user's
  process is refused (`internal/peer`).
- Only commands that may talk to a remote (`opNeedsAskpass`: fetch, pull, push, submodule…, and cloning) carry
  `GIT_ASKPASS` / `SSH_ASKPASS` / `SSH_ASKPASS_REQUIRE=force` pointing at it, plus `WORKBENCH_ASKPASS_SOCK` /
  `WORKBENCH_ASKPASS_ID`. Read commands don't, so a refresh never pops up a dialog; local writes (commit, merge, switch)
  don't either, so a hook can't pop one up or get at cached credentials.
- The `Grove askpass <prompt>` child process (`askpass.Main`) connects to the socket, sends one line of JSON (the prompt
  and the value of `WORKBENCH_ASKPASS_ID`), waits for the answer and writes it to standard output.
- The app finds the matching window and command by id (`askRegister` / `askDone`), `Classify` recognizes the kind of
  prompt (four kinds), and the prompt becomes a `CredReq` dialog (`OpsMod.Cred`); once the user answers, `AnswerCred`
  replies. Canceling shows a "Canceled" toast. Answers never go into the log.
- For the first connection to a host, `Classify` also takes the address, the key type and the fingerprint out of ssh's text,
  one line each in the dialog. Whatever else ssh says there (the key is known under another name, DNS has no matching
  record) is quoted below them, and a text without a fingerprint line is quoted whole: nothing is left out silently.
- While the dialog is open, the command's timeout clock is paused (`Keep`'s `Hold` / `Release`).
- In the HTTPS username dialog you can fill in the password at the same time: the password is kept in memory
  (`credPass`, `credKeep` = 2 minutes) and used once, so the password prompt that follows doesn't show a dialog.
- The tests' `TestMain` also recognizes askpass mode, so the test binary can serve as the askpass script's entry point too.

## Conflicts and three-way merge

Conflict markers are parsed by `docs/conflicts.go`: `ParseConflicts`, plus the `Doc` method `ConflictBlocks` (cached by
`Buf.Version`); `Resolved` computes the replacement text and range after resolving one block, and `ResolvedAll` the
edits for every block at once (it finds where each line starts once; `Resolved` does that on every call, so calling it
per block is quadratic).

`ResolveConflict` / `ResolveAll` in `app/conflicts.go` only change the buffer: keep ours, theirs, or both. "Ours" in the
UI means the user's own work, which isn't always the upper half of a block (Git's "ours", HEAD): a rebase replays your
commits onto the upstream, so your commit is the lower half, and so are the changes of a stash being put back
(`MineBelow`). `mineTake` translates the UI's choice to halves, and `docs.Take` only knows halves. Taking one side of
every block at once doesn't ask: it is one ⌘Z, and the message has an Undo for as long as the text hasn't changed since. Only
`MarkResolved` runs a git write command: it saves the file first, then runs `git add`; if the file still contains conflict markers, it asks first.
For a conflicted file that isn't open (`MarkResolvedPath`, the ✓ on a Git panel row) the file on disk is read and its
markers counted in the background before asking or staging.

- Conflicted files are in the Git panel's "Conflicts" group (`Change{Kind: Conflict}`); a single click opens them in the
  editor at the first conflict (`OpenConflict`, falling back to opening a Diff if the file is gone), and the conflicts are
  resolved there. The caret of a tab already in front stays where it is.
- The context menu can open two kinds of Diff: HEAD vs. the working tree, or "both sides" (`Code: 'S'`, where
  `git ls-files -u` finds `:2:`, HEAD's side, and `:3:`, the incoming one; not called ours / theirs, see `MineBelow`).
- In a file tab, `ui/merge.go` colors the conflict blocks from the parse result through ged's `Style.LineFill`
  (`conflictFill`, green for ours and a red bar on each `<<<<<<<` line) and writes whose side it is after both marker lines
  ("Ours · paging"; `conflictSidesOf`, in place of a problem or blame on those lines). The actions are on the conflict bar
  (`mergeBar`), written out, with a dot in the color of the side they keep. It is always one line (`barItems`); Accept All
  goes into More first, and isn't there for a single conflict.
- What was in a file is remembered on its tab (`conflictSeen`, for one stop of the operation: `syncConflicts` starts over
  when the step or HEAD changes): how many conflicts are resolved, and that the file was in conflict. So the bar stays after
  Mark Resolved (`ConflictDone`) and holds the next step, the same `OngoingStep` as the banner's: open the next file, then
  continue. Saving and staging say nothing of their own there, and don't open the next change's Diff.
- **Conflicts without markers** (`app/conflictwhole.go`, `ui/mergewhole.go`) have the same bar, also above an image, a file
  too big to edit and a Diff. `WholeOf` says which kind it is: which sides have the file comes from the status letters
  (`Change.Sides`, HEAD's side first), the rest is read from disk and from the index in the background (`lookWhole`). A file
  that one side deleted has Keep (`git add`) and Delete… (`git rm`, asks): neither is the default, so neither is black, and
  the banner's button is Keep while the file is in front. An image or binary has Accept Ours / Theirs, which puts that side's
  version in the working tree and marks nothing; you can go back and forth and look before Mark as Resolved. The version in
  use is known by its hash (`git.ReadConflict`), not remembered.
- Accept Ours / Theirs for a whole file is in the context menu of every conflicted file (`takeItems`). It asks first only if
  the file is no longer what Git left there: one of the two versions, the merge with markers (`AUTO_MERGE`), or the common
  ancestor (`ConflictCopies.Touched`). The file stays a conflict; when it isn't in front, the message has a button that marks
  it.
- Shortcuts (`mergeKeys`): ⌃⌥1 / 2 / 3 accept ours / theirs / both; ⌥F7 / ⌥⇧F7 or ⌃⌥↓ / ↑ jump to the next / previous conflict.

## Operations in progress

When a merge, rebase, cherry-pick or revert stops halfway (`git/state.go` recognizes only these four), the top of the
repository's section shows a banner (`RowOngoing`) with progress (`ReadProgress`). A rebase counts commits
(`todoProgress`): the `exec` lines Grove adds for changed messages would otherwise make step 2 of 4 read 3 of 6.
The title names what comes in ("Merge paging", or the commit message when Grove can't tell which branch it is), and
`OngoingWhere` where it goes: "into main", "topic → main". A pull writes the remote branch, `origin/main`, also when Git's
own message only has the URL, and a rebase within the branch's own history writes just the branch (`Progress.From`, `Onto`).
`OngoingNote` says why it stands still: files in conflict, stopped at `edit` or `break` (`Progress.Stop`), an `exec` that
failed, or nothing left of the commit (`OngoingEmpty`).

The buttons are the next step, Write a Message… (once nothing conflicts), Skip and Abort (`app/ongoing.go`). The banner and
the bar of the rebase tab draw the same ones (`stopButtons` in `ui/ongoing.go`), and the conflict bar has "Mark as Resolved".
When two of them show the same step only one is black (`PrimaryStep`): the one in the tab you are looking at.

- The next step is one button whose label follows what is left to do (`OpsMod.OngoingStep`, `stopButtons.step` in
  `ui/ongoing.go`): "Open <file>" goes to the first conflict of a conflicted file, "Next Conflict" to the next one in
  the open file, "Mark as Resolved" saves and stages the open file once it has no conflicts, and "Continue" appears when no
  file conflicts any more. The button stays in place, so a conflict can be worked through by pressing it again. Because the
  label changes under the pointer, the second press of a double click never runs Mark as Resolved or Continue.
- Marking a file as resolved asks first whenever Git can't tell that it was resolved (`askResolved` in `app/conflicts.go`).
  Files the editor doesn't hold as text (too big, binary) and files that aren't open are read from disk, whatever their size
  (`docs.CountConflicts`): if conflict markers are left, the question says how many. A submodule and a file that both sides
  changed but the working tree doesn't have also get a question, which says what staging will keep. The other conflicts
  without markers are settled on the conflict bar, where you can see what you get, so marking them doesn't ask.
- Skip and Abort go through `AskDanger` first; a merge has no Skip. A cherry-pick or revert whose changes are all there
  already can't be continued: Git refuses the empty commit. Its next step is Skip, which then has nothing to lose and doesn't
  ask. Both run only if the operation is still stopped at
  the commit it was stopped at when asked (`stillStopped`): a terminal may have finished it and started another one.
- What stopped is read from the repository, not from Git's output: a command with `Op.Halts` leaves an `Op.Halted` (what is
  in progress, which step, which files conflict) when it ends with something stopped (`readHalt` in `app/queue.go`), in the
  same queue slot, so the message never describes the state before. `OpsMod.halted` turns it into one sentence and one button,
  "Open <file>", "Show Output" or "Skip", for a merge, rebase, pull, cherry-pick, revert, Continue and Skip alike. With the
  tab of that rebase in front there is no message: its bar says the same.
- What finished is told by its result, "paging merged into main", "topic rebased onto main", in the same words whether it ran
  through at once or stopped on the way (`landing` in `app/landed.go`). A rebase that leaves the branch different from what
  was pushed adds a "Force Push…" button.
- Abort throws away unsaved edits too when Git puts those files back, so the question names them; afterwards their tabs are
  read again from disk. Unsaved edits in files the operation didn't touch stay.

Everyday operations are in `app/gitdaily.go`: `Merge`, `RebaseOnto`, `CherryPick`, `Revert`, `ResetTo` (soft / mixed /
hard; the question for hard also names the untracked files it would overwrite, `git.ResetOverwrites`), `UndoCommit` (soft-resets one commit and puts its message back in the commit box),
`PushForce` (`--force-with-lease`), `Sync` (pull, then push). When one stops on a conflict it hands off to the banner
(`stopOp`, `haltOp`). `inHead` tells whether a commit is on the current branch; the set reachable from HEAD through the loaded history is
kept on `History` (`reach`) and recomputed only when HEAD or the loaded history changes, so the branch menu asking it for
every branch doesn't walk the history each time.

### Why an action is unavailable

All in `app/gitwhy.go`: one `XxxWhy` per kind of Git operation (`FetchWhy`, `PullWhy`, `PushWhy`, `PushForceWhy`,
`SyncWhy`, `StageAllWhy`, `StashWhy`, `RefWhy` / `MergeWhy` / `RebaseOntoWhy`, `SwitchWhy`, `DeleteBranchWhy`,
`RemoveWorktreeWhy`, `UndoWhy`, `PickWhy`, `ResetWhy`, `RebaseWhy`…). An empty string means the action is allowed;
otherwise exactly one reason is reported, in a fixed "most fundamental first" order. They are used in:

- Menus: `cmdItem` / `whyItem` disable the item and put the reason in its hover tooltip (`PopoverMenus`); submenus have it in
  parentheses (`withWhy`);
- Buttons: in the tooltip (`syncOf`);
- The command registry's `Command.Why`: for the Command Palette (shown after the grayed-out command) and the menu bar (the item is gray, pressing its key shows
  the reason);
- The action itself checks again at the start (`a.Ops().Blocked(XxxWhy(…))`: if non-empty, show a toast and don't run), so a
  state change while a menu is open can't make it go ahead anyway.

Auto-push after commit, and the push half of sync after pulling, use the unchecked `pushNow` (the status hasn't been refreshed at that point).

## Branches, tags, remotes

`app/gitrefs.go`: `RefDialog` is one dialog with six uses (`RefDlgKind`: new branch, rename branch, new tag, delete tag, rename
remote, add remote), with a live preview of the command to run at the bottom; `RefNameErr` (and `BranchNameErr`, which New Branch, Rename Branch and New Worktree share: it also catches `feat` next to an existing `feat/x`) checks for duplicate names and follows `git check-ref-format`: no spaces, control characters or `~^:?*[\`, no `..`, `//` or `@{`, no leading `-` or `/`, no trailing `/` or `.`, and no part between slashes starting with `.` or ending in `.lock`, so the reason is under the field and the button stays grey for names git would reject.

- Before deleting a branch, Grove counts in the background how many commits aren't merged and then asks; deleting a
  remote branch uses `splitRemote` to split off the remote name.
- `TagRemote` figures out which remote a tag should be pushed to.
- Tags and remotes are read in `git/refs.go`.

The right-panel history can show a tag's or a worktree's history instead of HEAD's (`HistOf(r).At.Kind`).

## History

### Reading and searching

`git.LogQuery` builds the log arguments: search terms, all branches, path, commits by agents. The right panel's search box is parsed by `ParseHistQuery`:

- `key:value`: `author:` / `作者:`, `path:` / `路径:` (leading and trailing `/` dropped; `path:/` is the whole repository, `.`), `after:` / `since:` / `之后:`, `before:` / `until:` / `之前:`;
- `/regex/`;
- Dates are handed to git's own date parser (`git.ResolveDate`), so things like `2.weeks.ago` work.

File history uses `--follow`; git can't combine `--follow` with search terms, so in that case up to `MaxFollowSearch`
(5000) commits are read and filtered in Go (`followLog`).

A page (`LogPage`) is 200 commits. The next page is read when fewer than `histNear` rows are left below the ones on screen
(`histPage.readOn`); the last row says "Loading older commits…" (`tailRow`) while there are more, and nothing is written
at the end of the history. `git log --skip=N` walks the whole history again for every page, so `git.LogNext` lists the hashes in order once (`LogOrder`, up to 100 pages at a time) and reads each
page's commits by hash (`--no-walk=unsorted --stdin`). `History.next` keeps the order for the following page; reading
from the top drops it. If a reference moved since the first page was read (`RefStamp`; the refresh may not have arrived
yet), counting on from the last commit would repeat or skip some, so the pages read so far are read again together with
the next one. A search is read from the top again for every page (`searchLog`), and a file's history lists its order
from the top, because with `--follow` `--skip` counts the commits walked, not the ones shown. A refresh after the
repository changed reads the same view again with as many pages as were loaded (rounded up to whole pages), so pages
read by scrolling and a selected commit on them survive staging or committing; changing the search, filter or
ref reads only the first page. "Agent Commits Only" is part of the query (`LogQuery.Agent`): git looks for the trailers in
the whole history with `agentGrep`, which lets through a little more than `AgentOf`, and what it finds is checked with
`AgentOf`.

With no rows at all the list gives way to a note in the middle (`histPage.noRows`): "No matching commits" with a button that
clears what is in the way (the search first, then the filters), or "No commits yet". When git fails, its message comes with
"Try Again".

### Commit details, comparison, stashes

- The file list in commit details is `diffTreeFiles`: one `diff-tree --raw --numstat` gives both the statuses and the
  added / removed line counts, so renames are detected only once.
- Comparing two commits is in `app/compare.go` (`docs.Key.Parent` records which one is on the left). The compare
  section's title toggles like a commit title: a click (`histPage.titleClick`) toggles it, the second click of a double
  click doesn't, and Return toggles it wherever the pointer is.
- Stashes (`app/stash.go`) can be expanded to show their files (untracked files of a `-u` stash are in `^3`). Several can
  be open per repo: `PanelOf(r).StashOpen` is a set of stash hashes and `PanelOf(r).StashFiles` caches the files read per hash (a
  stash's content never changes, so collapsing keeps it; `syncStashOpen` drops both for stashes that are gone). Open
  without cached files means still loading; the "Loading…" note's row key includes the stash hash so two
  loading stashes don't collide.
  `ApplyStashFiles` uses `restore --source` to take just a few files, and asks first if those files have changes in the working tree or would overwrite an untracked or ignored one.
  The rest about stashes is under [Stashes](#stashes).

### List rows

The right panel is built in `ui/history.go` (header, search box, filter pills). Its two pages share `histPage`
(`ui/histlist.go`), with All Repositories' own rows in `ui/histall.go`, a commit's row and details in `ui/histcommit.go`,
dates in `ui/histwhen.go` and local history in `ui/localhist.go`. There is one row per commit.

- Every row of the panel is an `app.HistKey` (`app/histrows.go`): kind, repository, hash, path, and the time of a local
  history entry. The current repository, All Repositories and local history build their rows from the same sources
  (`histSource`, merged by time in `mergeHist`) and show them in the same list. A row is what it stands for, not where it
  is: when a refresh adds commits on top, the existing rows keep their elements and move, and what can change on a row
  (branch labels, the unpushed arrow, whether it is expanded, its part of the graph) is a binding that looks up where the
  commit is now (`readCommit`).
- What is selected is a key too (`History.Sel`, `HistPanel.AllSel`, `HistPanel.LocalSel`), so nothing has to move it when
  rows come and go. A row that isn't listed at the moment (a search hides it) is simply not highlighted and is selected
  again when it returns. Only code that takes a row away for good says where the selection goes (`moveSel`: folding a
  commit or a comparison puts it on the title). Only the user's own pick acts on a row (`HistMod.Pick`).
- "Today", "3 minutes ago" and the like follow the clock: `today` and `agoNow` ask for a beat when their text is next due to change.

- Date headers are separate list rows (`HistDay`). Grouping is `app.Bucket`:
  Today, Yesterday, This week (starting Monday), Last week, This month, then one group per month for anything older; the
  text is `groupLabel`, and the time of a row (`rowWhen`) changes format with the group. Headers use the
  list's `Header`: pinned to the top while scrolling, pushed away by the next day, not selectable by keyboard or mouse,
  and they need a background.
- The first row, "Uncommitted changes", only exists when the working tree has changes (or the status hasn't been read,
  or you're viewing a worktree) and the list is the whole history: it counts the whole working tree, so a search, "Agent
  commits only", a file's history and a tag's don't have it (`uncommittedRow`).
- Expanding works as in VS Code's Source Control Graph: clicking a commit's title (`histPage.titleClick`: a plain click
  within the title's height, so not one on the details below) or pressing Return expands it, doing it again collapses it
  (`HistMod.ToggleCommit`), and expanding another one leaves the first open; several commits can be open at once
  (`HistExpand.Open`, keyed by hash; their files are `History.FilesOf`). Selecting alone (arrow keys, `Pick`) never expands. A double click toggles once:
  only its first click does, and the `OnActivate` it brings is skipped (`histPage.doubled`). Clicking a blame chunk
  expands the commit with `HistMod.ExpandCommit` (never collapses). In All Repositories a click also makes
  the commit's repository the current one (`ToggleRow`).
- An expanded commit is laid out flat, as in VS Code's Source Control Graph: no card, border or raised background. Its
  title row (`commitTitle`, the full title in the same weight as the one-line title and padded to sit exactly where that
  sits when collapsed) gets the selection background like any selected row; the details below it (`commitCard`: author ·
  time, branches, body, hash and buttons) sit outside the selection background (`commitRow`), indented to the title, on
  an opaque panel background (like the day headers) so that mygo's row hover only shows on the title line instead of
  turning the whole expanded commit into a gray block. The expanded files are separate list rows at the same indent
  (`histPage.fileRow`); their selection fills the whole row, graph column included, the same as the list's hover.
- Expanding commits shouldn't make the panel jump: `HistExpand.files` keeps the files of up to `filesCacheMax` commits
  (a commit never changes; when full, commits that aren't open are dropped), so reopening one lays its files out at
  once; "Reading the file…" only appears after `filesWait` (300 ms); the header spinner only spins for `git log`
  (`AllLogLoading`), not for a commit's files; and `midDir` leaves a new row's folder empty until the row's width is
  known instead of showing the full path and then cutting it.
- The message body is split into items (`bodyItems`), and `HistExpand.BodyOpen` records which commit's body is expanded;
  `bodyFits` estimates from character widths whether "Show all" is needed, which is cheaper than laying out every item.
- Branch labels go through `foldRefs`: a remote branch with the same name is folded into the local branch.
- A collapsed commit is its title, then its labels (`commitLine`). The time is only written while the pointer is on the row:
  the date header already says which day it was, so the title gets the space. It sits inside the title's part of the row,
  which is the only thing that gives way, so labels don't move under the pointer.
- What the row cuts or leaves out is on a card (`commitTip` in `ui/committip.go`): the whole title, author, time, agent,
  every branch and tag, the hash, and the repository in All Repositories. It opens under the row after `commitTipDelay`
  (0.5 s) and, unlike the tips of the file tree, waits again on the next row: at several rows high it would keep covering
  the rows the pointer is moving to. Labels in a collapsed row have no tips of their own; an expanded commit has no card.
  Blame uses the same card everywhere: the blame column, the status bar and, with links instead of the hash, the inline
  blame (`blameCard`).
- The title has a minimum width of `histSubjectMin` (half) × the panel width. In a narrow panel (`histPage.tight`, below
  `histRoomy` = 380, which includes the default width of 320) `refChip` shows only the last part of a branch name, capped
  at `histChipTight`, and a long branch label is cut before the title is. A label always shows at least `histChipName` of
  its name (all of a shorter one): when two don't fit that way, the second one goes into `+N` (`refMarks.fit`, which
  measures against what the title and the end of the row leave), and only then does the title give way. Two labels that
  both shrink to an icon say nothing.
- The header (`histHeader`) has one title, "History", with what is shown after it in gray (`histTitle`: the repository when
  there are several, "All Branches"), then search, "Display" (`histShow`: a menu with the graph, all branches and agent
  commits only), All Repositories, and Close after a line. Only what can be taken away is a pill, in a row under the
  header (`histPills`): a worktree, a tag, a file, agent commits only. Nothing in it is written in the title as well.
- The search box (`histSearch`) is there while `HistMod.HistFinding` says so: opened (`HistPanel.Finding`) or with text in it.
  The magnifier, "Search History" in the View menu (`history.search`) and `⌘F` all open it with `OpenHistSearch`, which
  opens the panel when it is closed and leaves the local history of a file outside the repositories, where there are no
  commits to search. `⌘F` is a command of its own (`history.find`) in the `HistoryList` context: like the terminal's keys it
  comes before the editor's Find in the registry, and it counts only while the keyboard is in the panel (`NoteHistFocus`,
  reported on every beat and cleared by `beginFrame`). Closing the box hands the keyboard to the list (`FocusHistList`).
- Changed files of the expanded commit (`histPage.fileLabel`) show the status letter only when it isn't M. Their folder
  (as in the Git panel, `pathLabel`) drops the middle when it doesn't fit (`midDir`: `.agents/…/app-foo`, then
  `…/app-foo`), keeping the last folder, which is what tells two files of the same name apart.

### Agent marker

`git.AgentOf` recognizes the `Co-Authored-By:` trailer in a commit message (a word in the name or the email domain
matching the `agentPats` table) and fills in `Commit.Agent` while reading the log. List rows don't draw the marker; it goes
on the info line of the expanded commit (`commitMeta`).

"Agent Commits Only" (`HistPanel.Agent`, not saved to state.json) has git look for the trailers (`agentGrep`) and checks what
it finds with `AgentOf`; `histSrc.read` records how many commits git log has read, and the next page continues from there.

### Blame

`app/blame.go`, `git/blame.go`: `ReadBlame` reads `blame --porcelain`; the tab keeps the result, and it is read again
when `BlameKey` (the tab's reload count, the buffer version, HEAD) changes. A column sits to the left of the editor
(`blameColumn` in `ui/blame.go`, as wide as `blameWidth` says). Only the chunks in view are built; they are placed by
`ged.Diff.Viewport().LineTop`, read through the editor's `geom` signal, so they follow scrolling, folding and row
height. There is also an inline blame for the cursor line only. Clicking a block finds that commit in the right-panel
history (`ShowInHistory`). While a new blame is being read (after a save, commit or branch switch) the column keeps the
previous one, drawn faded (`BlameDim`, like an unsaved edit), since its lines may be off; the inline blame hides
instead. While the column is open neither the inline blame nor the status bar names the caret line's author: the column
does (the status bar has the number of commits then). A block's fill goes from light (oldest) to dark (newest,
`blameShade`); a file with a single commit gets the lightest.

The status bar shows the caret line's author and time (`StatusBlame`, `blameStatus` in `ui/blame.go`), like VS Code's
`git.blame.statusBarItem`, when the setting of that name is on. It is off by default, since the end of the line already says it
(builds before the release of 0.7.0 had it on; the `noBlameStatus` they wrote is skipped). A click finds the commit in the history. It is the leftmost of
the items on the right so the others stay put as its width changes, and only when the bar has room
(`statusFull`). The inline blame is on by default, like Zed (`noInlineBlame`). Resting the pointer on it opens the commit's
card (`ged.Style.NoteHover`, `blameCard`), the one the history has, with links to the commit, its diff and its hash; the
author's email is the tip of the name. Clicks still go to the editor.

Reads made only for the caret line (no column open) are automatic, so they are held back: `EnsureBlame` waits
`lineBlameDelay`, runs one per workspace window (`lineBlameRun`; switching tabs cancels the previous `git blame`), and
skips untracked files, unsaved files and repositories that haven't loaded yet.

"View File History" (`file.history`, tab context menu) works on file, history version and diff tabs (`docHistory`).

## Commit graph

`internal/graph` only does the computation: commits are passed to `Lanes.Next(hash, parents)` in display order, which
returns the row's lane and the lines from it to the next row (`Row{Lane, Edges}`). State lives in `Lanes` and carries
over to the next page. When viewing all branches, `Reserve` pins HEAD to lane 0. The log uses `--date-order` so branch
lines don't get too long.

`ui/graph.go` draws it:

- What one row shows is first worked out as a comparable `graphCell` (`commitCell`, `passCell`, `dotCell`…) in a
  binding; `graphBox` draws only from that, so rows that didn't change aren't repainted.
- Lanes are 12 apart and at most 6 are drawn (`graphMax`); anything further right isn't drawn (lines fade out at the
  edge).
- Colors are muted (no red): lane 0 is the accent color shifted slightly toward the secondary text color (`accentLane`),
  then gray-green, gray-sand, gray-purple, gray-cyan, gray-brown and gray-blue, minus the one most similar to lane 0
  (`laneColors`).
- Lines are 1.5 wide; lines that change lanes follow `graphBend` (vertical, rounded corner, horizontal, rounded corner,
  vertical). Nodes have no background-colored outline (no white halo on hovered or selected rows).
- With a single lane (`GraphW <= 1`) it goes thin: a faint gray thin line and small dots, with gaps in the line before and
  after each node (`nodeGap`); HEAD is a thin ring in the accent color (`accentInk`).
- The "Uncommitted changes" row is a gray ring as large as HEAD's, in six dashes (`dashedRing`), connected to HEAD's lane by
  a gray dashed line (`dirtyLine`).
- When the list is filtered (search terms, agent commits only, file history), no lanes are computed and only dots are
  drawn (`HistDots`, `dotCell` / `dotPassCell`); adjacent dots are connected by a line segment only if they are parent
  and child.
- "Graph" in the header's "Display" menu (`Lay.HistNoGraph`) turns the whole graph off.

## Stashes

Code: `app/stashing.go` (stashing, picking one to pop, names), `app/stash.go` (one stash and its files),
`app/putback.go` (`putStash`: popping and applying, and what happens on a conflict), `ui/stashdlg.go`, `ui/gitstash.go`.

- "Stash Changes…" (`git.stash`, the menu and button of the stash group's header) opens `StashDialog`: an optional message,
  "Include N new files" (on; `-u`) and the command it will run (`Command`). The same dialog stashes the selected files,
  `StashChanges`, one stash per repository when they are in several. Unsaved edits to files that go into the stash are saved
  first (`savedFirst`): git reads the disk.
- `pushStash` prepares what git can't stash. Names added with `git add -N` make every `git stash` fail, whatever it is asked
  to stash, and popping and applying too, so they leave the index first (`dropNames`) and come back after (`backNames`),
  except those the stash took. When only some files are stashed, staged deletions and renames are unstaged first: their old
  names aren't in the index, and `git stash push -- <path>` says it doesn't know them, after it has already written half a
  stash.
- `git stash` exits 0 when there was nothing to stash, so whether it did anything is read from `refs/stash`, before and
  after (`topStash`). The message at the end says how many files went, with a Pop button for exactly that stash (`popHash`).
- "Pop Stash" (`git.stashPop`) pops at once when there is one stash; with several, `StashPick` lists them, newest first and
  selected.
- A stash is called by its message (`StashName`). Git's own "WIP on main: …" says nothing, so a stash without a message shows
  the names of its files instead, in gray, read in the background for the listed ones (`git.PeekStashes`, `SyncStashPeek`,
  once per hash).
- Dropping one asks, with the number of files (`askDrop`). The message afterwards has Undo: `git stash store` puts the same
  commit back, as the newest one. That is the only way back Grove offers, so the question says so.
- The header counts all of them (`StashCount`); under the 50 listed a row says "N older ones".
- The files of an expanded stash have the colors and letters of changes; one or several can be applied without the rest
  (`ApplyStashFiles`, on hover and in the menu).

## Worktrees

`git worktree`'s linked worktrees appear as a "Worktrees" block in the repository's Git panel section. The whole block
only exists when "Show worktrees in the Git panel" is on in Settings (see
[Show worktrees / stashes toggles](#show-worktrees--stashes-toggles) above). Code: `app/worktrees.go`,
`app/wtstate.go`, `app/wtwatch.go`, `git/worktree.go`, `git/wtsubs.go`.

### Reading

- `worktree list --porcelain -z` is only run when the `<common>/worktrees` directory exists, to avoid an extra command for ordinary repositories.
- Each worktree's change status and ahead / behind counts are only computed when its state is needed (`WtInfo`, at most
  4 concurrently, `WtConcurrency`); see `wtTracked` below. Every worktree is shown as soon as it has been read, with the
  previous numbers until then; one slow disk doesn't keep the others blank. A list that can't be read says why under the header.
- Path comparison always goes through `git.SamePath` / `Under` (handling case and symlinks).
- When a worktree's folder is nested inside the repository root, the repository's file tree doesn't list the files under it (`dropNested`).

### State and sorting

`WtStateOf` combines the agent state (`WtAgent`) and `WtInfo` into one of eight states: running → to review → ready to
merge → has changes → idle → no agent → merged → gone. The order only decides which one the collapsed group header shows
(`WtGroupTop`).

- `TermMod.WtAgent` scans every terminal pane of every repository and resolves symlinks for agent panes, and one beat of
  the Git panel asks it many times (`SyncWtAuto`, sorting in `GitRows`, the group header, each
  worktree row, the terminal row). The Git module answers through `GitMod.WtAgent`, which caches per worktree between
  `BeginFrame` and `EndFrame` (`wtAgentFrame`); outside a beat (input callbacks, commands, tests) it computes afresh.

- "To review" (`WtReview`) is an agent that stopped (idle, but still in its terminal) and left uncommitted changes. Only
  linked worktrees get it: the main worktree's changes are already listed right above. Uncommitted changes without an agent
  stay "has changes", since they are most likely your own work in progress.
- A row says its state in words on the right (`wtWord`): "Running", "To review", "Ready to merge" and "Folder gone" in gray,
  nothing for the others. The mark on the left (`wtMark`) is gray too. In a narrow sidebar the word is left out first (`wtWordFits`); the
  name stays readable and the tooltip has it all.
- `SortWts` sorts by name: the main worktree first, merged and gone ones last. States change all the time, and rows that
  change places with them can't be found again.
- "Merged" means 0 ahead and at least 1 behind (the branch is already in the mainline). A freshly created worktree that is
  0 ahead and 0 behind doesn't count as merged.
- "Folder gone" (`WtGone`) is a worktree of which only git's record is left (prunable). Its row has "Prune…" instead of the
  actions that need a folder.

### Expanding and collapsing

- The group is collapsed by default: whether rows are listed (`GitMod.WtShown`) depends only on the user opening it
  (`WtOpen`, saved in the session). Even with worktrees running / to review / ready to merge, it doesn't auto-expand.
- Whether state is computed and folders are watched is separate: `wtTracked(r)` = `PanelOf(r).WtOpen` or
  `PanelOf(r).wtAuto` (some worktree is running / to review / ready to merge, checked on every beat by `SyncWtAuto`
  while the Git panel is shown; also an idle agent in a repository with no `WtInfo` yet, whose changes have to be
  counted once to know), so even when collapsed, the group header's state word stays current. When it stops being
  tracked (or the repository has no worktrees left) while a `WtInfo` round is running, that round is cancelled and
  `Wt.Loading` is cleared with it, so the header doesn't keep spinning.
- Only one worktree is expanded at a time (`GitPanel.WtExp`, not saved). A click on a worktree row expands it; clicking
  the row that is already selected toggles it (only when the click didn't change the selection, `gitPress.chose`), as
  Return does. The arrow keys only select it (its history shows on the right): expanding on the way would move the rows
  below at every step. `git.ReadWorktreeFiles` lists what the worktree adds over the main branch: `git.BranchFiles` finds the
  merge-base and lists merge-base → branch (i.e. `main...branch`), then every file with uncommitted changes (staged,
  unstaged, untracked, at most 2,000 untracked) is replaced by its merge-base → disk change, so a file shows up once,
  with committed and uncommitted changes together. Those have `Change.Work` set to the worktree's folder:
  `LoadDiffContent` reads the new side from disk instead of from the commit, they are separate tabs from the committed
  version (`docs.Key`), and they aren't saved in the session. A file that was committed and then changed back on disk
  stays listed with its committed version, because that is what a merge brings over. The rows are `RowWtSummary` /
  `RowWtFile` / `RowWtTerm`.
- When files change in a watched worktree, `wtInfoRead` (after `WtInfo` was recomputed) reads the expanded worktree's list
  again (`rereadWtExpand`: the old rows stay until the new ones arrive, and a change during a read queues one more) and
  reloads the open diffs of that folder (`EdMod.reloadWork`).
- "Review" expands the worktree and opens the Diff of its first file; when there is nothing to look at it is gray and says so
  (`ReviewWorktreeWhy`). ⌥J / ⌥K in a review walk the expanded worktree's files; see [staging.md](staging.md).
- When a refresh finds the expanded worktree's HEAD (or the main branch) moved, e.g. an agent committed in it,
  `syncWtExpand` (called from `setWorktrees`) reads its summary and files again; the old file rows stay listed until the new
  ones arrive.
- "Merge into main" first counts what it brings in, in the background (`git.BranchFiles`), and asks with those numbers; with
  nothing to bring in it says so and doesn't ask. Then it is `OpsMod.merge`, like the branch menu's. The message at the end,
  also after conflicts, has "Remove Worktree…" (`wtMerge`, `landed.go`), which opens the usual dialog. The reason the
  button is grayed out is `MergeWorktreeWhy`.

### Operations

- Clicking a worktree shows its branch's history in the right panel (`viewWorktree`); "Open in Workspace" adds it as a repository (`OpenWorktree`).
- New / Lock / Remove / Prune are a dialog + `RunOp`; Unlock runs right away. The New dialog doesn't touch the disk on
  the main thread: whether the typed folder exists is checked in the background when the text changes (`WtDirExists`,
  `core.GoLatest`), and until the answer comes it counts as free (`git worktree add` refuses a non-empty folder itself).
  "Open in the workspace" after creating resolves the repository root in the background too (`AddRepoDirs`).
- The branch lists of the New dialog (`WtBases`, `WtBranches`) follow the repository while it is open. A branch deleted
  meanwhile, or checked out somewhere else, says so under its field, and a gray New says what is missing (`WtCreateWhy`).
  Remote branches are in both lists: as the base of a new branch with `--no-track` (or the new branch would push to the
  base), as an existing branch with `--track -b`, unless there is a local one of that name, which is listed instead.
- Remove asks once. The dialog reads what would be lost while it is open (`git.ReadWorktreeLoss`: uncommitted changes, and
  commits of a detached HEAD that are on no branch or tag, whose reflog goes too), says it, and says that the section and
  tabs of the worktree close with it (`WtCloses`); until it has been read, Remove is gray (`WtRemoveWhy`). With changes the
  button reads "Remove and Discard Changes" and passes `--force`; a locked worktree asks once more ("Force Remove") and
  passes it twice (`WtForce`), and can't be removed at all while its changes can't be read: with `--force` git would no longer
  refuse. An agent may still be working in there, so `wtSame` checks in the background, right before
  the command, that commit and changed files are the ones the dialog counted (`git.WorktreeMark`); otherwise nothing is removed.
- A worktree with an initialized submodule is refused by git without `--force`, also when it is clean, and with `--force` git
  checks nothing. Such a worktree has a repository of its own for each submodule (`.git/worktrees/<name>/modules/…`), which is
  deleted with it, and what is only in there doesn't show in the outer `git status`. So `git/wtsubs.go` looks into every one
  first, nested ones, old-style ones with the repository in their folder and ones no longer checked out too: changed files,
  stashes, and commits that no remote branch, no commit just fetched (`FETCH_HEAD`, for shallow clones) and no ref of the main
  repository's copy leads to (`WorktreeLoss.Subs`). The dialog names each submodule that would lose something; with nothing to
  lose it says why the command has `--force`. If one can't be read, the worktree can't be removed. `WorktreeMark` covers the
  submodules' HEAD, refs, stashes and files as well. Submodules of the worktree that are open in the workspace close with it
  (`Repo.InWorktree`).
- The Lock and Remove dialogs close as soon as their worktree is no longer in the repository's list (`WtMod.WtGone`, e.g.
  removed from a terminal or another window), and confirming then runs nothing.
- "Prune Stale Worktrees…" first runs `git.PruneList` (`prune --dry-run -v`, reading what would be removed from
  stderr), and only after confirmation runs `worktree prune -v`.
- Git refuses to remove a worktree of a repository with submodules without `--force`, also a clean one; Grove passes that
  error on.

### Watching

While a repository's worktree block is tracked (`wtTracked`), each worktree in it gets its own watcher (`syncWtWatch` in
`app/wtwatch.go`, `watch.StartTree`, at most `WtWatchMax` 16 per repository; prunable, bare and
already-opened-as-a-repository worktrees aren't watched); a change refreshes only that row.

## Submodules

`git.ReadSubmodules` reads `.gitmodules` (`git config -f .gitmodules`) and `submodule status --cached`, at most 200.
porcelain v2's `S<c><m><u>` is recorded in `Change.Sub`; a submodule in a commit has `...` there (`parseDiffTree` knows it
by its mode, 160000). A change with `Sub` has the submodule icon in every list and nothing that opens it as a file.

- A submodule is a single row in the file tree (it doesn't expand). In the Git panel its row says in a pill whether it is on
  another commit or only has changes inside (`Change.SubMoved`, `Change.SubWord`); its Diff is a note (`subDiffNote`: which commit the pointer
  moved from and to, and whether there are changes inside) with buttons to open it, and to go back to the recorded commit
  when it moved.
- Discarding a submodule's changes is `submodule update` (checking out the commit recorded by the parent repository), so it
  asks the same question as Update (`UpdateSubmodule`), and only happens when the pointer moved (`Sub` contains `C`);
  otherwise it just shows a toast: changes inside must be discarded in the submodule itself.
- The context menu is the same in the file tree and on a change row (`subChangeMenu` adds staging there): initialize, update,
  open in a new window, and add to the workspace, which doesn't ask, like opening a worktree, since only the workspace's list
  changes. Once it is a repository of the workspace the item reads "Go to Repository" (`SubmoduleRepo`). A double click does
  the same, and initializes it first if needed (`OpenSubmodule`, asks: it clones).
- Whatever opens a submodule goes through `subReady`: a path that leads out of the repository (a symlink) is refused with a
  message.

## Interactive rebase

`app/rebase.go` and `docs.RebasePlan`. "Interactive Rebase from Here…" on a commit in the history opens a wizard tab:
one row per commit, where you choose pick / reword / squash / fixup / drop / edit, reorder with `⌥↑` / `⌥↓` or the row's
arrow buttons, and edit messages directly.

- It only opens from the full history of the current branch (`RebaseView`); the range must be linear, with no merge
  commits, and at most `RebaseLimit` 100 commits.
- When it starts, it generates the todo: commits whose message changes (reword, or squashed together) are written as
  `pick` / `fixup` plus a line `exec git commit --amend -F <message file>`, so the whole rebase never opens an editor.
- The todo is swapped in with `GIT_SEQUENCE_EDITOR=cp <file>` and run via `RunOpKeep`.
- It won't start while the repository has write commands running or queued (they may move HEAD), and when its turn
  comes `rebaseCheck` makes sure HEAD hasn't moved since the wizard opened; otherwise the old todo would silently drop
  the new commits.
- When it stops, the bar above the commits says at which step and why, with the banner's buttons, so the whole rebase can be
  done from its tab. The commits already replayed have a check mark, the one it stopped at says "Stopped here" (`RebaseAt`, by the
  hash git wrote down, so edited steps and `exec` lines can't put it off).
- The line under the commits holds the count, one note and the buttons. When Start Rebase is disabled the note is the reason
  (`StartWhy`, asked again when it is clicked: conflicts, another operation in progress, HEAD moved, or what is wrong with the
  plan); otherwise it says how many of the commits were pushed and that uncommitted changes are stashed, the latter only when
  there are any (`StashNote`). The question before the rebase uses the same sentences.
- `followRebase` follows what happens after a stop, also when it goes on from the banner or a terminal. Finished: the tab closes
  and the message files are deleted. Aborted, that is, HEAD is back at the commit the plan was made on: the tab stays and the plan
  can be edited and started again. A rebase finished from Grove is remembered (`rebaseFinished`), because one that stopped at an
  `edit` and changed nothing leaves HEAD where it was too.

## Clone

`app/clone.go`.

- The dialog takes the URL, the parent folder (defaulting to the last one, `Shared.CloneDir`) and the folder name
  (`CloneName` derives it from the URL), with an "Include submodules" checkbox (`--recurse-submodules`). Without a last
  folder the parent is where the first repository is, in a window without a workspace where the most recent workspace is,
  and the home directory only when there is neither.
- A URL is also found in what is around it (`cloneAddr`): a whole `git clone …` command, or the address of a page of a
  repository on GitHub or GitLab (`git.RepoOfPage`; a self-hosted GitLab is known by `/-/` in the path). The clipboard is
  read that way and what it holds is prefilled. What you type or paste stays in the field as it is; the folder name, the
  command preview and the clone use the repository's address.
- Whether the parent folder exists and the destination is free is checked in the background (`cloneProbed`, again every
  2 s while the dialog is open), never on the main thread; until the first answer the dialog reports no disk errors and
  Clone stays enabled (`git clone` refuses a non-empty folder anyway). A parent that doesn't exist yet is fine: the dialog
  says it will be created (`CloneMakes`), and `makeDirs` does so before git starts. A path through a file, a dangling link
  or a disk that isn't mounted is an error (`parentState`).
- `git clone --progress` runs in the parent folder via `RunStream`; stderr is read in chunks as progress (`CloneProgress`),
  shown in the status bar (`cloneLine`) and on a line at the top of the sidebar's files page. In a window without a
  workspace the editor area shows it instead of that line (`clonePage`), in place of the ways to open something.
- A clone doesn't belong to any repository's queue (the repository doesn't exist yet); it follows the window's workspace
  (`Net.Clones`). Credential prompts and the timeout clock work the same as for write commands.
- URLs have the password scrubbed before they are shown or logged (`RedactURL`: the username stays, the password
  becomes `***`): the clone row's tooltip, the Remotes menu (the item's text; Copy URL still copies the real one), the
  Add Remote command preview, and every git command line that goes into an error or the log (`gitCmdLine` redacts each
  argument). A token written as the username with no password (`https://<token>@host/…`) can't be told from a user name
  and is left as it is.
- When the clone finishes, it is added to the list, or opened as the workspace if there is none (`CloneOpens`; one toast
  says both). On cancel or failure, the half-cloned folder is deleted — but only if nothing was there before the clone (a
  dangling symbolic link counts as something) and git didn't refuse because someone else filled the folder first — and so
  are the parent folders made for it, if they are empty.
- The alert after a failure has "Edit and Try Again" (`Ending.Again` → `Alert.Again`), which shows the same `CloneDialog`
  with everything filled in.

## Remote web pages

`git/web.go`: `ParseWeb` turns a remote URL (ssh / https / scp syntax) into a web URL, `KindOf` recognizes github.com,
bitbucket.org and host names that contain gitlab, gitea, forgejo or codeberg. Hosts whose name says nothing get their style
in `Settings.WebHosts`; without an entry they are linked like GitHub.

`Web.Commit` / `File` / `Lines` build links to a commit, a file, or some lines of a file; `GitMod.WebOf`
(`app/stash.go`) applies the per-host style from Settings, and `Repo.WebRef` is the revision pinned when viewing
working-tree files (HEAD if it has been pushed, otherwise the remote's default branch).

## Plain folders

Folders that aren't git repositories (`Repo.Plain`) can be opened too:

- Adding a folder from Add Repository, a worktree's Open in Workspace or a submodule row resolves it (`git rev-parse --show-toplevel`,
  `resolveRepoDir`) in the background (`AddRepoDirs`) and adds it once the answer is in, so a slow disk or git doesn't
  stall the window. `AddRepoDir` stays synchronous for a folder just created on this machine (a finished clone).

- The file tree is built by walking with `files.Walk` (at most `WalkCap` 50,000 files), and watching uses `watch.StartPlain`.
- In the Git panel it is a single grayed-out section header reading "Not a Git repository" that can't be expanded; it
  doesn't appear in history. Commands that need git are disabled when they hit `git.NotRepo`.
- Every refresh checks again whether it has been `git init`ed; the watcher still watches for changes to `.git` under the
  root, so it catches up after a `git init`.

`Walk` doesn't descend into `node_modules` or dot-directories (`.venv`, `.pytest_cache`…):

- It lists them as its fourth return value (names ending in `/`, like `LsIgnored`), and `LoadFiles` passes them to
  `files.List` as ignored folders: grayed out and collapsed in the tree, read one level at a time with `ReadLazy` when
  expanded, and their contents aren't in `Paths` (⌘P and full-text search don't go into them).
- This ignores the "Show Ignored Files" toggle; `files.exclude` / "Hidden files" can still hide them. `.git` is neither
  listed nor entered, and `.DS_Store` isn't listed.
- The watcher (`ignorePlain`) still doesn't look inside these folders; adding or removing such a folder under the root is
  a change to the root folder, which a full reread picks up.
