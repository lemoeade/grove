# File watching and the file tree

[← Architecture overview](../architecture.md)

Per-repository file watching; the file tree's model, interaction and appearance; and its context menu.

## File watching

The code is in `internal/watch/watch.go`: one `Watcher` per repository, wrapping `mygo.WatchFiles` in HintsOnly mode — it
only wants "something in this directory changed" hints, keeps no snapshot, doesn't stat files and needs no event list.
The app side is in `app/watch.go` (`watchRepo` starts, `watchChanged` receives, `watchStopped` stops).

### What is watched

- The working tree, recursively. `.git` (nested repositories), `node_modules` and git-ignored directories are not
  watched. Ignored directories are read by `git.IgnoredCtx` (`ls-files --others --ignored --exclude-standard --directory`,
  listing only the top level) once when watching starts; after that, when a change is reported more than `ignoredTTL`
  (30 seconds) after the last read, it is read again (`.gitignore` may have changed, or something like `dist/` was created).
- In the git directory: `HEAD`, `index`, `packed-refs`, `refs/`, `reftable/`, and the `worktrees/<name>` level (each
  linked worktree's own `HEAD` and `index`: creating / removing a worktree or switching branches inside one must update the main
  repository's worktree list); `objects`, `logs` and so on are not watched.
- When `.git` is under the repository root, all of this is in the single working-tree watcher; when the git directory
  isn't under the root (a linked worktree, a submodule), a second watcher covers the common git directory.

### Coalescing and `Change`

Change hints are coalesced by `Debounce` (300 ms): Grove waits 300 ms after the last change before reporting, and if
changes keep coming, it reports at most `MaxDelay` (1 s) after the first one. What gets reported is a `Change`:

- `Git`: something changed in the git directory (commit, stage, switch branch, pull…).
- `Files`: files in the working tree changed.
- `Dirs`: when `Files` and not `Full`, the directories that changed (repository-relative paths, deduplicated, descendants
  dropped when an ancestor is present), at most `MaxDirs` (200); more than that is treated as `Full`. The file tree uses it
  for incremental refresh (see "Incremental refresh" below).
- `Full`: it's unclear what changed. When the system only reports `.` (files under the root changed, or the system
  dropped events and everything must be rescanned), `Files` and `Full` are set.

A `.` hint replaces the other hints of its batch, those under `.git` included, so for such a batch `Git` is decided by a
fingerprint of the git directory (`gitStamper`) and set when it differs from the previous one: the size and time of
`HEAD`, the branch it points to, `index`, `config` (remotes and upstream branches), `packed-refs`,
`reftable/tables.list` and the files of a merge, cherry-pick, revert or rebase in progress, and of the directories the
watcher lets through: every directory under `refs/`, `worktrees/<name>` and `worktrees/<name>/reftable` (a `refs` that
is a symbolic link, as `git-new-workdir` makes it, is followed). Directories stand in for loose refs because git
replaces a ref through a lock file next to it, which changes the time of the directory the ref is in, whatever its depth
(`refs/heads/feature/x`, `refs/remotes/origin/main`, a linked worktree's `HEAD`). The directories are listed again only
after the fingerprint changed (a directory can't appear or go without its parent's time changing); a batch that leaves
it unchanged costs one `stat` per directory, however many loose refs there are.

When the app receives it (`watchChanged`), it records it in `Repo.Hints()` (`repo.FileHints.Note`) and calls `RefreshRepo`; for
`Files` it also notifies the language servers (`LSPFilesChanged`), full-text search, the symbol index and the worktree
block (`SearchFilesChanged`, `SymbolFilesChanged`, `wtTouched`), and the problems module, which drops check-command rows
of files that are gone (`FilesChanged`).

### Three kinds of watchers

- `Start`: Git repositories.
- `StartPlain`: plain folders; it only watches the working tree and skips `node_modules` and dot-directories, but still
  watches `.git` under the root (only `refs/`), so it notices a `git init` and rereads the folder as a repository.
- `StartTree`: linked worktrees expanded in the Git panel's worktree block (`app/wtwatch.go`, at most `WtWatchMax` 16 per
  repository); it only watches the working tree, not the git directory (its `HEAD`, `index` and refs are all in the main
  repository's `.git`, which the main repository's own watcher already covers).

### When watching stops

If the repository folder (or its git directory) is deleted or moved, `ErrGone` is reported; when a watcher errors or
fails to start, the app logs "File watching stopped" in the Output panel (`watchStopped`), and from then on relies on
switching back to the window (`RefreshOnFocus` rereads repositories whose watcher stopped) or a manual refresh. For the
refresh entry point, see [Git's "Reads and refresh"](git.md#reads-and-refresh).

## File tree

### Model

The model is `internal/files`'s `files.Tree` (`files.go`, one tree per repository); the file list is read by `LoadFiles`
in `app/treeload.go` (read and built into a tree with `files.List` in the background, put in place on the main thread
by `Tree.Done`).

- Git repositories: built from one `git ls-files --cached --others --deleted --exclude-standard -t` (`git.LsFilesModes`,
  with `-s` to get mode bits so symlinks are recognized), minus the files it tags `R` (deleted) and minus the ones a
  sparse checkout left out: git tags those `S` without saying whether they are on disk, so Grove looks.
- Plain folders: walked by `files.Walk`, at most `WalkCap` (50,000) files; `node_modules` and dot-directories aren't
  entered and are listed as ignored folders.
- After reading, it also: merges in things created inside the app that `ls-files` can't list (`Tree.Extra`: empty
  folders, ignored files, `files.WithExtra`, which drops an entry whose name on disk has changed, even only in case); removes other worktrees nested inside the repository (`Repo.Wt.Nested()`,
  `dropNested`); removes what `files.exclude` hides (`app/exclude.go`, see [Workspace and settings](state.md)).
- An untracked nested repository (a clone inside the repository that isn't in the workspace) is listed by `ls-files` as
  `name/`, without its files. `git.Listing.Nested` takes it out of the file list (so Quick Open, filtering and search never
  offer a path that can't be opened) and the tree shows it as a dimmed folder like an ignored one, read from disk one level
  at a time when expanded.
- Each repository is a section in the tree, with its repository row sticky; whether a repository is expanded is recorded
  in `TreeOf(r).Expanded` (the session's `open`), and expanded folders in the session's `dirs` (`workspace.Session.Dirs`, repository root → folders).

#### Incremental refresh

The code is in `app/treediff.go`:

1. The watcher's `Change.Dirs` (and saved files) are recorded in `repo.FileHints` (`Repo.Hints()`); if `.git` changed,
   on `Full`, or when the total exceeds `MaxDirs` (200), the whole tree is read.
2. When `RefreshRepo` starts, `startTreeDiff` builds a `treeDiff` from a copy of the tree as it is at that moment
   (`Tree.Snapshot`: the chain from the root down to each hinted directory, those directories' subtrees and the hinted
   files' directories, so the main thread can keep expanding and changing the tree) and `run`s it in the background:
   `Tree.Diff` compares only those directories (and files) between disk and the tree (no `ls-files`), and
   asks git once (`git.Listed`, a single process) whether the new files and new directories should be listed (ignored ones
   aren't). If a new directory contains files to list, more than 200 entries need asking, a directory in the tree is gone,
   `files.exclude` changed, or git errors, it falls back to reading the whole tree. The tree diff runs under the
   refresh's deadline (`Process.RepoReadTimeout`, see [git.md](git.md)): when it hasn't finished by then (a `git.Listed`
   that never returns), the refresh stops waiting, logs it and takes "read the whole tree" as the result, instead of
   leaving the repository `Loading` forever.
3. Back on the main thread, `applyTreeDiff`: `Tree.Apply` applies the additions and removals (removals in one pass per
   directory, so a folder of tens of thousands of files going to the Trash doesn't cost their square). If the whole tree was reread
   during the background computation (`Gen` changed) or is being read, the result is thrown away. Levels read lazily
   (expanded links, ignored folders, untracked nested repositories) are read again (`Tree.Reread`): the diff knows files by
   their path in the repository, not by what they are called behind a link.

`TestTreeDiffRandom` changes files at random and checks that the incremental result is the same as a full read. Two
differences are deliberate: a folder that was empty and now holds only ignored files stays in the tree until the next full
read, and only the incremental refresh notices that a tracked regular file became a symlink (a full read goes by the
mode in the index).

Plain folders, "Show Ignored Files" being on, or a tree that hasn't finished loading or failed to load skip the incremental path and read the whole tree.

#### Special rows

- With two or more repositories each has a repository row. With one (`Workspace.OneRepo()`) there is none (`TreeMod.rooted`): its
  files start on the outermost level, always unfolded, the title bar has the name and the branch, and the repository's own
  menu is the one of the empty area below the files. A list that can't be read says so in a strip above it, where the
  repository row would have said it.
- New File, New Folder, Reveal, Collapse All and the rest are in the row of the sidebar's tabs (`fileTree.pageTools`, see
  [look.md](look.md#one-scale-one-of-each-control)). New File is ⌘N, so it puts the file where that does (`FileOpTarget`):
  at the selected row while the tree has the keyboard, else next to the current tab's file.
- When a repository row is narrower than `treeNoteW` it leaves out its "Worktrees" tag, which its tooltip then covers.
- Symlinks: tracked ones use the mode from the index; only untracked ones and ones added incrementally look at the disk
  (`ReadLinks`), producing `Link{Target, Broken, Dir, Up, Deep}`. A link to a directory can be expanded (read lazily one
  level at a time when expanded, `lazyLinks`); links that have already passed through `MaxLinkDepth` (8) linked
  directories (`Deep`), point at an ancestor (`Up`) or are broken don't expand and are drawn as file rows. Rows inside a link (`Row.Linked`) have no git status.
- Ignored files: hidden by default; when `ShowIgnored` is on, ignored directories are listed by `git.LsIgnored` and grayed
  out (plain folders ignore the toggle; theirs are the directories `Walk` doesn't enter). They are read one level at a
  time when expanded (`Lazy` / `ReadLazy`, at most `FilterCap` 500 entries per level, with the rest shown as one row "N
  more not listed"). They aren't in `Paths`, so neither Quick Open nor full-text search includes them. Things created
  inside the app in an ignored directory (`Extra`) don't become tree nodes under it, so it stays lazy and lists them from
  disk with the rest.
- Empty folders: git doesn't track empty directories, so they're found separately. The tree is drawn first, then a
  background walk (`files.FindEmpty`, which doesn't enter ignored directories; it reads the same directories as `find` would
  and is 2–4× faster than starting one) fills them in (`SetEmpty`). When a repository has more than `MaxEmptyScan` (20,000)
  files, the whole tree isn't searched;
  each level is read as it gets expanded (`lazyEmpty` in `app/emptylazy.go`). Empty folders that turn up during incremental refresh are computed by `emptyIn`.
- Submodules: one row that doesn't expand (`Row.Sub`).
- A folder with a single subfolder and no files is merged with that subfolder into one row (`CompactRows`, `Row.Chain`,
  shown as "internal / ui"), and each segment can be clicked on its own; the `TreeNoCompact` setting turns this off.

### Interaction

#### Filtering, following, sticky rows

- Filtering: typing in the input filters by fuzzy match (`files.Tree.Match`, `fuzzy.Pattern.ScorePath`, words in any order as in Quick Open; byte positions count an invalid UTF-8 byte as one byte, not as the three of U+FFFD; a query with non-ASCII
  characters is compared in NFC, and so is a name that isn't NFC, such as macOS's decomposed `e` + U+0301 for `é`, with the
  hits mapped back to the name's own bytes); hits from all
  repositories are scored together and only the best `FilterCap` (500) are kept (`topHits` in `app/tree.go`, using a heap).
  Filter results are flat: grouped by repository (each group starts with its repository row), sorted by score within the
  group, one file per row, with the matched characters highlighted (`HitRow`).
- Following: switching tabs expands the tree down to that file, selects it and scrolls to it (`FollowCurrent`; the
  `TreeNoFollow` setting turns it off), and so does the Diff tab of an uncommitted change (`Doc.InTree`); ⌥⇧⌘E reveals it manually (`RevealCurrent`, command `file.revealCurrent`).
- Sticky rows: while scrolling, the repository row and ancestor folders stick to the top (`stickyPins` in `ui/treesticky.go`, at most
  `maxSticky` 3 levels: the repository and the two nearest folders, or the three nearest folders when there is no repository row), and the bottom level casts a shadow downward (`shadowLow`, the same as the
  editor's sticky scroll), with no border line. Nothing sticks while filtering.
  - The stack is a `Placer` over the list. `List.Keep` has it placed again each time the list places its rows, so it works
    from this frame's row positions and never trails the rows, however fast they scroll.
  - When the cursor row is covered, the stack yields (that level and the ones below aren't drawn), but only for the row
    the cursor just moved to (`stickyYield`): once the list scrolls again the stack stops yielding (otherwise the whole
    stack would vanish while scrolling past the selected row).
  - The search results pin the file whose matches are on screen the same way (`searchPin` in `ui/searchpin.go`). There is
    only one level and all rows are equally high, so it only needs the list's top row: the next file's row pushes it out. It has
    the row's count, buttons, arrow and menu; clicking it scrolls back to the file. A match chosen with ↑ / ↓ is scrolled clear of it (`uncover`).
- Indent guides are drawn by `drawGuides` (`el.Draw`); the `TreeNoGuides` setting turns them off.

#### Scrolling

`sideList` in `ui/widgets.go` is shared by the Git panel, the search results and the rebase plan; the file tree builds its list in
`ui/filetree.go` the same way. The state machine is in `uikit/sidescroll.go`.

- The list tracks the `ScrollState` in a `uikit.SideScroll`. The positions of the file tree, the Git panel and the
  search results are kept in ui's view state (`wsView.scroll`), so they are where they were when the sidebar page comes
  back.
- Trackpad (precise) scrolling is left to mygo; mouse-wheel scrolling is handled by `SideScroll.wheel` (not with ⇧ / ⌃
  held): one notch (mygo's 40 DIP, `WheelLine`) is one row height, n rows after system acceleration move n rows, up to
  `WheelMaxRows` 6 rows; `WheelGlide` glides to the accumulated target over 160 ms with a cubic ease-out, further
  notches in the same direction keep accumulating, and the opposite direction restarts from the current position.
- The glide is `ScrollState.ScrollTo` with an animation: mygo keeps it going while the list measures new rows, and lets a list
  scroll issued midway (locating the current file, a click in the sticky stack) take over.
- The wheel handler sits on the element around the list (`SideScroll.Attach`): on the list itself it would replace the list's own
  scrolling, the trackpad's too.

#### Mouse clicks (issue #46)

- The list chooses on press (`SelectMany`, `DragSelect`); `fileTree.clicks` in `ui/treerow.go` opens on release, so there is
  no separate "pressed" background (one shade darker than the selection, a click would go dark then light, which looks
  like a flash). `treePress` remembers what the press found: whether the row was already selected (only then can it be
  dragged, and a ⌘ / ⇧ click on it opens nothing), whether the drag selected other rows (the release opens nothing), and
  whether it was the second press of a double click.
- The cursor goes both ways: the list's `Select` signal goes to `Tree.Sel` through `PickTreeRow`, and moves made by `app`
  (reveal, a new file) reach the list on the next beat. Both are the row's `FileKey`, so a row that is hidden for a moment
  (its folder folded, a filter) is selected again when it is back; `TreeSelRow` remembers which row that is for one version
  of the rows. When the selected file is gone from the disk (deleted in a terminal, moved to the Trash), a new file list selects
  the row next to it (`selNeighbor`, `nextTo`): the next one at its level, else the one above, else the same for its folder.
  With the keyboard elsewhere the current tab's file is left alone, since the tree marks that file and no other.
- Double-click: only file rows recognize it (open pinned, `fileTree.activate`). Folder / repository rows don't recognize
  double-clicks; every single click expands / collapses (like VS Code and Zed).
- The arrow only expands / collapses: it leaves the selection alone and doesn't switch to a pointing-hand cursor.
- Right-click doesn't change the selection (`MenuKeepsSelection`, so an existing multi-selection stays); when right-clicking a row outside the selection, the menu applies only to that row (`MenuRows`).

#### Hover tooltips

- Row tooltips are mygo's (`TooltipBase` in `ui/treetip.go`), after `treeTipDelay` (0.5 s, the theme's `TooltipDelay` around the
  tree). `TooltipPlacement` puts it below the row, starting at the row's indent (above when there's no room below), so it
  doesn't cover the previous row.
- Warm start and dismissal are mygo's too: once one tooltip has shown, moving to another row shows its tooltip immediately;
  after a press or a right-click it doesn't show again until the pointer leaves the row.
- The text is asked for only while the pointer is on the row (a file takes an `Lstat`).
- Small icons inside the row that have their own tooltips (the change dot, the link icon) take over when hovered. When the
  name is truncated (`cutName` measures text width), the first line of the tooltip is the full name.
- Folder rows' tooltips include size and most recent change (`app/dirtip.go`): it only `Lstat`s files listed in the tree,
  computed in the background on first hover, counting at most `dirInfoCap` (50,000) files per folder.
- File rows' tooltips include size and modification time, both the date and how long ago (`statTip` in
  `app/treeclip.go`). The `Lstat` runs in the background (a network volume or a stalled disk must not hold up the
  window): the tooltip first shows without it (or with the previous value) and is updated once the result is in.

#### Multi-select and drag and drop

- Multi-select (`Workspace.Tree.Chosen`): ⌘-click, ⇧-click.
- Dragging within the tree (`app/treedrag.go`; the dragged item is a `TreeDrag`, and `DropTree` decides move vs. copy):
  within the same repository it's a move (`MoveTree`), from another repository it's a copy (`CopyTree`, asks first), and
  holding ⌥ copies (without asking); a selection spanning repositories doesn't move. When moving, folders, multiple items
  or tabs with unsaved changes ask first. Nothing is written to disk until you let go.
- A row asks for its `TreeDrag` when the drag starts (`dragSource` in `ui/treedrop.go`). `TreeDragOf` is cheap to ask again: with at most one row selected it is just that row (`MenuRows` doesn't scan the
  rows), and with several `outermost`
  looks up each row's parent folders instead of comparing every pair.
- Hovering over a collapsed folder for a moment expands it (`TreeDwell`, `OpenDropRow`). While a row is dragged, the rows it passes don't show their hover fill.
- Dragging from Finder onto a folder row copies into it (asks first; items already in this repository are moved, `DropFiles`); dropping anywhere else in the window opens them.
- Copying is implemented by `copyIn` / `copyDir` / `copyNode`: `os.CopyFS` errors out on symlinks, so here links are copied
  as links, regular files and folders keep their permission bits (both are chmodded after they are written, since the
  mode given at creation is masked by the umask), and pipes and the like aren't copied and report an error.
- Dragging a tree row onto an editor group opens it in that group (`OpenDropped`), and onto a terminal pastes the absolute path; neither writes to disk or asks.
- Drops from other apps (`app/datadrop.go`): onto an editor, inserts the text where it is let go, or opens the file (`DropOnDoc`, `takeDrops`); onto a terminal, inserts the paths (`DropOnTerm` / `ShellFiles`).
- Repository rows can be dragged to reorder (`RepoDrag`; Move Up / Move Down in the repository menu do the same),
  landing in `MoveRepo`: the repositories from the workspace file have their order written back to the
  `.code-workspace`'s `folders` (`workspace.Reorder`, swapping only those entries and leaving everything else as is;
  entries are read the way `Load` reads them, comments inside an entry included; if a repository isn't found among the
  entries or the file can't be written, nothing is written and the change is rolled back); those added with "Add
  Repository" are recorded in the session, and so is the order of the repositories in a folder that is open as the
  workspace (`keepOrder`; nothing is written into the folder). Removing one says so, and Undo puts it back where it was,
  expanded as it was (`putBack`; its terminals were closed and stay closed). In the UI,
  dragging and removing repositories only queue the move / removal with `a.AfterFrame`, which `a.EndFrame()` runs once
  the UI has caught up, so the list isn't changed from inside a handler of one of its own rows.

#### File operations

- Copy / paste / Duplicate (`app/treeclip.go`): on name collisions, `freeName` picks "name copy", "name copy 2" (a file's
  extension stays at the end, e.g. "main copy.go"). The copied paths are kept once per process
  (`Proc.CopiedFiles` / `SetCopiedFiles`), so files copied in one window can be pasted in another, and they survive a
  workspace switch. ⌘C also puts the files on the system clipboard for Finder, but ⌘V doesn't read it.
- New, rename and Move to Trash are in `app/fileops.go`. None of them overwrites: creating uses `O_EXCL`, and renames and
  moves go through `files.RenameNew`, which fails if the target exists, in one system call (`renamex_np` / `renameat2`;
  volumes without it fall back to checking first), because a plain rename replaces a file created after the check.
- ⌘Z in the file tree (`app/fileundo.go`): renames / moves are reversed, things created / copied in are moved to the Trash;
  moves to the Trash aren't recorded (put them back with Finder), and there is no redo; `undoStale` refuses to undo if the disk changed since.
- A typed name is spelled the way the tree lists it (`relOnDisk`): folders that exist take their case from the disk, and in a Git repository
  the name is composed (`files.GitName`), as git reports it.
- A rename or move in the app takes along what refers to the file by path (`followMove`): its tabs in every window, their place in
  Back / Forward and the ⌃Tab order (`rekey`), saved view positions, Quick Open's recent files, and compare tabs and
  "Mark as Compare Base" (`compareMoved`).
- The Move to Trash confirmation names the workspace repositories inside the folder, which the outer repository's tree doesn't list, and
  counts their unsaved tabs too (`trashAlso`; undoing a copy or a new folder asks with the same words).
- A workspace knows its repositories by path. Renaming or moving a folder around one of them (`innerRepos`) therefore asks first
  (`moveAlso`), as does an undo that would change such a path; the repository isn't followed to the new place, and giving the folder
  its old path back makes it work again. An inline rename checks first that it can be done (`planRename`), so a taken name is still
  reported under the field and never asked about.
- The name field closes when what it stands on is gone (`selectEditRow`), and with its repository (`dropRepo`).
- Quick Look: Space (command `tree.quickLook`, `QuickLookChosen`) shows the cursor row (file, folder or repository row;
  with several rows selected, still only the cursor row, since the panel shows one item at a time) in the system Quick
  Look panel; it's also under More in the context menu.
  - It goes through `Window.Host.Preview` (by default `mygo.Shell.PreviewItem`; replaced in tests), view-only, never
    writing to disk; calling it again while the panel is open switches the item, and closing it is up to the panel.
  - The panel is a system window, and while it's open it has the keyboard: ↑↓ don't move the file tree's selection; to
    switch, click back into the file tree and press Space again.
  - The file tree supports type-to-select (mygo's type-select): Space is registered as a shortcut, so when typing a name
    that contains a space, the space triggers Quick Look instead of becoming part of what you typed.

### Context menu

The file tree's context menu (like every context menu and button menu in Grove) uses mygo's native `PopoverMenus` via the
thin adapter in `ui/gmenu.go`; see [Context menus and button menus](ui.md#context-menus-and-button-menus).

### Appearance

#### Font size and row height

Font sizes in the sidebar (file tree, Git panel, search, outline, Open Editors) are unified as constants in `ui/widgets.go`:

| | |
|---|---|
| Body text `bodyFont` (file names, repository names, changes, results) | 13 |
| File rows `treeRowH`: file tree, Open Editors, changes, stashes, worktree files, search results, recent searches | 22 |
| Group titles and worktree rows `sideHeadH` | 26 |
| Repositories in the file tree and the Git panel `stripHeight` | 28 |
| The summary row of an expanded worktree `headerHeight` | 32 |

- Secondary text (branches, counts, folders, group titles, notes, search-result code lines) is `noteFont` 12.
- Sticky levels align with `treeRowH`, and the arrow of a repository starts at the same x in the file tree and the Git panel.
- Titles, arrows and rows start on the lines listed in [look.md](look.md#one-scale-one-of-each-control).
- The filter box is at the top of the page, where the Search page has its own.
- Overall UI size goes through Zoom (⌘= / ⌘-); there is no separate sidebar font size setting.

#### Colors and icons

- File names are colored by status (modified, added, ignored); a conflicted file keeps the text color and gets an amber
  block around its status letter (`codeLetter`). `TreeNoStatusColors` turns the name colors off.
- File icons come from `ui/fileicons.go` (by extension). Every list (the file tree, Open Editors, changes, Quick Open, search
  results) uses `quiet`: no background square, with the color mixed toward the secondary text color by `quietMix`, so dozens
  of them on a screen aren't as heavy. Tabs and the title bar path have the colored square (`fileTile`). `TreeIconsPlain`
  switches to line icons.
- Folder icons are colored by name and carry a purpose symbol (`folderKinds`).

UI icons are SVGs in `ui/icons/` (Phosphor 2.1.1, MIT; the file name is the icon name), read by `icons.go` with
`go:embed`; `icon("git-branch")` fetches one. For a new icon, drop the Phosphor Regular SVG into that directory.

- `lang-*.svg` are monochrome language icons (Simple Icons; each logo has its own license, see
  `resources/licenses/simple-icons.txt`; Go, C#, Objective-C, Vue, SQL and proto are drawn in-house).
- Folders are drawn in-house too: `folderKinds` in `fileicons.go` assigns colors and purpose symbols by folder name, and the folder and symbol are composed into an SVG there.
- `TestIconFilesUsed` checks that the directory has no unused files.

#### Open Editors

An "Open Editors" section can be added at the top of the sidebar (`ShowOpenEditors`, off by default,
`app/openeditors.go`, UI in `ui/openeditors.go`): it lists all tabs by group (with a small title before each group when
split), at most `OpenEditorsMax` 9½ rows tall, scrolling beyond that (the half row shows that there is more); its collapsed
state is in the workspace layout (`Panels.OpenEditorsFolded`). The section keeps no separate list; it is computed on every
beat by `OpenEditorRows()` (from `Groups()` / `GroupDocs`).

- Changing tabs scrolls the row of the new one into view, as little as needed. Scrolling the list yourself is left alone
  until the next change.
- The title has the number of tabs, and a dot while the section is folded and one of them is unsaved (`UnsavedEditors`). Its
  menu (`openEditorsMenu`) acts on all groups: Save All, Close Saved (`CloseSavedEditors`), Close All, and Hide This Section.
- With nothing open it says "No open files"; a window without repositories and tabs doesn't have the section. A line below
  separates it from the file tree.
