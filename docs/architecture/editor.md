# Editor, search and local history

[← Architecture overview](../architecture.md)

Open documents and tabs, editor groups, formatting, navigation, Grove's own editor component (`internal/ged`), cross-repository search and replace, and local history.

## Editor

Documents, tabs, editor groups and the features around the editor (formatting, linting, outline, navigation, completion, hover…) are Grove's own (`internal/docs`, `internal/app`, `internal/ui`).

Every tab that shows text is drawn by Grove's own editor component, `internal/ged` (see [Editor component (internal/ged)](#editor-component-internalged) below):

- Text tabs use its single-pane editor (`ged.NewEditor`, `gedFile` in `ui/gedfile.go`): files of any length (read-only ones, read-only large files included, through `Style.ReadOnly`), history versions, the settings document, search editors (each match is painted through `Style.LineMarks`; ⌘-click goes through `Style.Definition`, Return and double-click through the tab's key handler), terminal output text, and files with the line-by-line blame column open (the column is laid over a left margin of the view and lines up through `Diff.Viewport().LineTop`).
- Diff tabs, compare tabs and the replace preview use its Diff (`ged.NewDiff`, `gedDiff` in `ui/gedview.go`); see [staging.md](staging.md#the-diff-view).

A `docs.Doc` holds a buffer and Grove's own edit model (`docs/model.go`), and App code reaches it through `Doc`'s editing API (`docs/editing.go`: `Caret`, `Selections`, `Select`, `Insert`, `GoTo`, `Exec`, `ReadOnly`, `SetDiagnostics`, `SetEditorOptions`, ...). From mygo's editor package Grove uses only the text model underneath (buffer, language and tokenizer, keymap, command IDs), never its widgets, and `app`, `ui` and `docs` reach it only through `internal/text` (see [The text seam](#the-text-seam) below). See [Keeping the single-pane editor in sync with the edit model](#keeping-the-single-pane-editor-in-sync-with-the-edit-model) below.

### Documents and tabs

A `docs.Doc` represents one open document. Its `Kind` is one of: file, history version (read-only), diff, interactive rebase, replace preview, refactor preview ([lsp.md](lsp.md#refactor-preview)), search editor, file compare, terminal in the editor area, settings document, terminal output text, or side-by-side Markdown preview (`MDPreview`, see [markdown.md](markdown.md)); there are also two display modes, image and hex. Everything except files lives only in memory.

A `Doc` is a tab: it embeds the `*docs.Document` it shows (shared by mirror tabs, see below) and adds what belongs to
the tab: its kind and pinned state, the edit model's selections, the position to restore, the soft-wrap override and the
Markdown preview state. Scrolling, folds and the find bar live in the ged view attached to the tab (see [Per-tab view
state](#per-tab-view-state)). Each in-memory kind keeps its content in one value struct on `Doc` (`docs/payload.go`:
`Replace`, `Search`, `Compare`, `Side`, `TermText`; the rebase wizard's `Rebase` plan), zero for other kinds; only the
module that opens a kind reads its payload (`docs/payload-files`), and others ask it: `CompareRight`, `IsCompare` /
`IsLocalCompare` (`filecompare.go`, `localhist.go`), `PreviewSource` / `PreviewLocked` / `IsSidePreview` (`mdside.go`),
`SearchDocLines` / `IsSearchDoc` (`searchdoc.go`), `TermTextTaken` (`termtext.go`), `RebaseSummary` (`rebase.go`). Code
outside those owners doesn't compare `d.Kind` either (`kind-files`): it asks what the tab can do through the predicates
in `docs/caps.go` (`IsFile`, `WholeFile`, `IsChangeDiff`, `FromGit`, `OpensInWorkTree`, `Generated`, `TextTab`) and the
`Kind` methods in `docs/docs.go` (`InMemory`, `Reopenable`, `Titled`). What differs per kind for every kind is a table
in one dispatch file per package: `app/tabs.go` (`readDoc` picks the `docLoad` method in `app/docload.go`; reopening a
closed tab, `listsLocation`) and
`ui/tabkind.go` (`contentOf` picks the view, `docKindIcon`, `docStateOf` for the status bar, `barOf` / `barTools` for
the buttons at the end of the tab strip). A new kind adds a case there, a classification in `TestKindClasses`, and the
predicates it answers yes to. One-shot requests from `app` to the view (restore the top line, seek a heading or line)
are methods in `docs/requests.go` that ui consumes. Caches computed from the text (Markdown source, conflict blocks,
outline) are `docs.Derived` in the `Document`, keyed on the buffer pointer and version. State that belongs to other
modules hangs off the tab as attachments (`docs.Ext` with an `ExtKey[T]`, dropped with the tab; path-bound ones rebuilt
after a rename): ui's `edView` (ged views), `tabView` (image view), outline and Markdown preview, app's blame
(`BlameOf`), formatting (`FormatOf`), linting, snippets (`SnippetsOf`), completion list and tips (`PopupsOf`).

Tab rules (`app/tabs.go`):

- A single click opens a preview tab (italic), which the next preview replaces; double-click, Return or an edit pins it. A replaced preview tab is released exactly like a closed one (`release`: cancels its reads, closes its peek, find and terminal, tells the language server it closed; a side preview that showed it stays and follows the next Markdown file); autosave forgets the versions of tabs no longer in any group. The file being replaced records its caret and top visible line (`noteView`), and reopening it resumes from there (`resumeView`, only within the current run); opens that specify a line via `jumpIn` skip this.
- Reading files, history versions and diffs happens in the background; writing to disk happens only when the user saves, or chooses Save in the confirmation dialog when closing a tab or quitting.
- A path typed in another case (`readme.MD` for `README.md`: terminal and Markdown links, command-line arguments) opens the tab of the name on disk (`linkRepo`, which `OpenPath` and `OpenLink` use), not a second one for the same file. That includes paths whose repository part is in another case or goes through a symlink, and files outside every repository that are already open under another spelling (`openAs`).
- ⇧⌘T reopens closed tabs; ‹ › go back and forward (`Back` / `Forward`, ⌃- / ⌃⇧-), and jumping to another line in the same file counts as a step.
- Switching tabs in the current group (`app/tabswitch.go`):
  - ⇧⌘[ / ⇧⌘] and ⌥⌘← / ⌥⌘→ walk the tab strip in order, wrapping around at the ends (`StepTab`).
  - ⌃Tab / ⌃⇧Tab walk in most-recently-used order (`StepTabByUse`), using the `EditorState.mru` recorded in `visit` (memory only, not saved to state.json). Each ⌃Tab press switches to the previously used tab (repeated presses toggle between two tabs); there is no tab-list overlay shown while ⌃ is held yet.
  - When the keyboard is in a terminal, these keys go to the terminal tabs first (`term.prevTab` and friends come first in the registry).
- When a file changes on disk: unmodified tabs simply reload; modified tabs are flagged as conflicting, and the user chooses whether to keep their version or reload. A reload runs in the background (`readDoc`); if the buffer was edited after the read started (typing while a large file or slow disk is read), the result is dropped instead of replacing the text and the undo history, and the conflict bar shows when the file on disk differs from what the tab last read.
- The check for that (`syncFile`) also runs in the background, so Grove may save the file between the look at the disk and the result reaching the main thread. What it saw is then older than the save, not someone else's change. Both `syncFile` and `readDoc` remember the mtime and size the tab had when they started and ignore what they saw if the tab's have moved on since; every save refreshes the repository (`refreshSaved`), which checks again (`TestSyncAfterSave`).
- Files outside every repository have no watcher: they are checked the same way when the window comes back to the front and on ⌘R (`syncOutside`).
- Saving over a file another program changed asks first (`EdMod.askOverwrite`, a red confirmation), whether or not the conflict bar is showing: `Doc.NeedsOverwrite` compares the file's mtime with the one last read or written, and only "Keep Mine" (`KeepMine`) and confirming the overwrite take the new mtime. With Format on save the check runs again when the formatter is done, so a change made meanwhile isn't overwritten either. ⌘S, Save All (⌥⌘S, `SaveEach`), Save All in the quit dialog (`SaveAll`) and Save in the close-tab prompt (`saveAndRemove`) all go through it; cancelling stops there (the quit or the close too). Auto save skips such files, and files that are gone from disk (moved to the Trash, removed by a checkout): only ⌘S creates those again.

### File size

| Size | How it opens |
|---|---|
| Under `MaxDiffBaseBytes` 2 MB | Normally, with change bars (compared to HEAD) |
| Up to `MaxEditBytes` 8 MB | Editable, but not compared to HEAD (`NoBase`, with a notice on the tab), because the change-bar diff (`docs.HunkTracker`) is computed on the main thread |
| Up to `MaxViewBytes` 64 MB | Opened read-only (`Doc.Big`), in ged's editor like any other file |
| Larger | Not opened; an explanation is shown instead |

#### Reading files

Files are read in the background (`docs.Loaded`) and swapped in with `setText` once ready.

- Reading happens in two steps on the same background goroutine: first `ReadFileText` / `ReadVersionText` reads the text and `a.W.Update` puts it in place (at this point `Doc.BasePending` is set), then `Loaded.LoadBase` reads the HEAD copy (for history versions: the parent commit's) and `ApplyBase` puts it in place.
- `Gen` tells whether a result still belongs to the current version: if `Gen` has changed (the file was reloaded), the result and base are discarded, and during a reload the slot keeps the old base in the meantime. The `fresh` parameter of `readDoc` is a separate matter: when true, a new buffer is built in the background instead of `Reset`-ing the old one on the main thread.
- For newly opened file / history version / diff tabs (`Loading`), the main thread waits (`docLoad.waitQuick`) for up to `Process.QuickLoad` (40 ms): when the background read finishes, it first tries to hand the "put in place" step over an unbuffered channel to the waiting main thread and apply it synchronously (so the editor area doesn't go blank for a frame when the preview tab switches files, issue #50); if nobody is waiting any more (timed out), it goes through `a.W.Update` as usual.
- The base is not waited for in this step; it keeps loading in the background. Until it arrives — and for files with no base in the repository (untracked) — the text itself serves as the diff base (`Doc.DiffBase`), reserving the change-bar strip in the gutter (`holdGutter`) so the code doesn't shift sideways when the base arrives.
- `Doc.SlowLoad` is set and "Loading…" drawn only if a tab is still loading after `Process.LoadingDelay` (150 ms); before that, only the editor background shows.
- When a read-only large file changes on disk, it is reloaded (`reloadBig`) after 2 seconds (`Process.BigReloadGap`), to avoid constant reloads while a log file is being written.

#### Highlighting large files

ged tokenizes on the main thread while painting, at most `tokBudget` (4 ms) per frame (`ged/tokens.go`): a line it
hasn't reached yet is painted without colors and its layout isn't cached, and the frame asks for another
(`Painter.RepaintNext`) until the visible lines are caught up. Jumping to the end of a 64 MB Go file paints at once and
is fully colored about 0.6–0.85 s later, at ~4 ms per frame. Edits that need a state synchronously (auto-indent,
auto-closing pairs) still tokenize up to their line.

There is no background tokenizing pass: the per-frame budget is enough, and `internal/highlight` only holds the language definitions.

### Encodings

`internal/textenc/textenc.go`. Encodings are detected on read (`Decode`):

- UTF-8 / UTF-16 with a BOM have the BOM stripped; UTF-16 without a BOM is detected from NULs at odd or even positions (`sniffUTF16`). UTF-16 with a BOM that isn't complete (an odd byte count or an unpaired surrogate, which the decoder silently turns into U+FFFD) is marked `Broken` and read-only, or, when it decodes to control characters, falls through to the binary check (`validUTF16`).
- Anything containing NULs is binary; valid UTF-8 is taken as is.
- Otherwise one of GB18030, Big5, Shift-JIS and EUC-KR is picked (`pickCJK`, thresholds tuned against the samples in `encoding_test.go`); if none fits, the encoding is unknown and the file is treated as read-only UTF-8.

Legacy encodings (GB18030, Big5, Shift-JIS, EUC-KR, EUC-JP, Windows-1252, ISO-8859-1) are editable only if encoding the text back reproduces the original byte for byte (`Writable`; otherwise the file is marked `Lossy`). Saving writes in the original encoding, asking first if some characters can't be encoded. A manual "Reopen with Another Encoding" (`ReopenWithEncoding`) that fails to decode marks the file `Broken` and read-only; the chosen encoding is recorded in the session as `Tab.Enc`. "Convert to UTF-8…" (`ConvertUTF8`) switches the encoding so the next save writes UTF-8; it saves right away and, like every save, goes through `askOverwrite` first when another program changed the file.

Diffs decode both sides too (`diffSides` in `docs/docs.go`, called by `ApplyDiff`): each side is detected on its own, and when both are legacy encodings but detection disagrees (a short old side can look like something else), the old side is decoded again with the new side's encoding if that decodes cleanly. The diff model is built from the decoded text; `Doc.Raw` keeps the original bytes, which is what line and hunk staging builds patches from. A re-read whose decoded sides equal the model's buffers (`bufIs`) keeps the model, so the view, folds and selection survive a refresh.

Line endings in the buffer are always `\n`; on write they are converted back to CRLF if that's what the file had. The status bar can change the line endings of the whole file (`Doc.SetEOL`).

### Saving

Tidying before save (`docs/tidy.go`, two settings toggles `TrimTrailing` / `FinalNewline`): trailing whitespace is removed and a final newline added, as a single undo step. The caret's line is left alone, and in Markdown a line ending in exactly two spaces (a hard line break) is kept.

Auto save has three modes: Off, When the window loses focus (`blur`), and After 1 second of inactivity (`delay`). All file writes go through `WriteDoc` → `diskWrite`, which is also where local history is recorded (see [Local history](#local-history)).

Writes that replace a user's file go through `files.WriteAtomic` (`files/atomic.go`): the bytes go to a temporary file in the same folder (`.<name>.<random>`), which is synced (`F_FULLFSYNC` on macOS, a few milliseconds) and renamed over the original, so a full disk, an I/O error, a crash or a power cut leaves either the old content or the new, never an empty or half-written file. A symbolic link is resolved first and its target replaced; the temporary file is given the original's permission bits, group and extended attributes (`copyXattrs`: Finder tags, quarantine) before the rename. A rename installs a new inode, so the cases where that would change something else are still written in place with `os.WriteFile`: a file that doesn't exist yet, anything that isn't a regular file, a file with other hard links (the other names would keep the old content), a file owned by another user (the replacement would be owned by us), a folder where the temporary file can't be created, and a file whose mode, group or attributes can't be copied. What a replacement doesn't keep: the creation date, ACLs, and anything that holds the old inode (a single-file bind mount, a per-file kqueue watch). `Doc.write` (⌘S, auto save, Convert to UTF-8) and restoring from local history use `WriteAtomic`; the writers that touch many files at once (Replace All, its undo, language server workspace edits) use `WriteAtomicNoSync`, which renames the same way without waiting for the sync (safe against a full disk, I/O errors and crashes, not against a power cut).

### Formatting and linting

Both formatting and linting call external commands; there are no built-in tools. The one exception is a language whose formatter is set to `lsp`, which asks its language server instead (below). Commands run in a login shell (the `Shell` setting or `$SHELL`, with `-lc`) so that Homebrew-installed tools are on PATH. The working directory is the repository root, or for files outside a repository, the file's folder. On timeout the whole process group is killed.

**Formatting** (`app/langclient/format.go`): ⇧⌥F, the context menu, or on save (`FormatOnSave`).

- The buffer's UTF-8 text is piped to the command's stdin, stdout is read and compared with the original line by line (`docs.LineEdits`, with each change narrowed down to the characters that actually differ), and only the changed parts are applied, as one undoable operation that preserves the caret, folds and scroll position.
- If the text changes again while the command is running, the result is not applied.
- Default commands are in `DefaultFormatters` (keyed by the `Name` of the buffer's `text.Language`); `Settings.Formatters` can override them, and `"-"` turns one off. `{file}` is replaced with the quoted absolute path.
- `"lsp"` (`FormatLSP`) sends `textDocument/formatting` to the language's server instead of running a command (`app/langclient/lspformat.go`, see [lsp.md](lsp.md#formatting-with-lsp)). There is no fallback to a command: when the server is off, not ready, can't format or times out, nothing is formatted and the reason is shown; Format on save still saves.

**Linting** (`app/problems/problems.go`, UI in `ui/problems.go`): on save ("Lint on save" on the Formatting page of Settings, off by default) or manually with "Lint Current File".

- Default commands are in `DefaultLinters` (go vet, tsc, eslint, ruff, cargo check, shellcheck); `LinterOf` checks `Linters` in Settings first. There are two placeholders, `{file}` / `{dir}`, and `Process.LintTimeout` is 60 seconds.
- Linters read the file on disk, so the buffer version is recorded at the moment of saving (`snapOf`).
- A lint of a file in a repository runs in that repository's scope (removing it cancels the run); one of a file outside
  every repository runs in the workspace's (`wsScope`), so switching workspaces cancels it and its result never lands
  in the next workspace's problem list.
- `shellrun.Run` keeps at most `maxOut` bytes of stdout (`MaxLintOutput` 8 MB for linters; twice the text plus 1 MB for formatters, where a cut-off result fails instead of being applied) and `MaxStderr` 1 MB of stderr, reading and dropping the rest so the command still finishes with its own exit code. Each Output panel entry keeps at most `maxLogText` 64 KB.
- Output is parsed as `path:line:col: message` (`ParseProblems`, stdout and stderr separately, at most `MaxLintProblems` 5000 per run) and set as the document's diagnostics (`SyncProblems` → `Doc.SetDiagnostics`, stamped with the text the check ran on, one anchor per problem source so a language server's publish doesn't move a check's rows; later edits move them, see the edit model below). ged's editor takes them from `Doc.Diagnostics()` and draws squiggles (`edSquiggles`), also listing them in the hover.
- The third tab of the bottom panel, "Problems", lists results from all repositories (sorted by repository, file, line), and the status bar shows the error and warning counts.
- When the watcher reports changed files in a repository, check-command rows for files under the changed directories are stat'ed in the background and the rows of files that no longer exist (deleted, renamed, gone after a checkout) are dropped (`FilesChanged`): a `{file}` linter never runs on that file again. Language servers' rows are left to the server.

### Outline and sticky scroll

`internal/outline`:

- Markdown recognizes headings; Go uses `go/parser`; Python / JS / TS / Rust / Shell / YAML use per-line regular expressions; C / C++ / Java / Kotlin / Swift / C# use brace nesting (`brace.go`).
- `Parse` → `Build` flattens into a `Tree`; `At(line)` finds the symbol at the caret, and `Symbol.End` is the line where it ends.
- Files over `MaxBytes` 1 MB aren't parsed, and there are at most `MaxSymbols` 2000 entries.
- The sidebar's outline mode is in `ui/outline.go`.
- With a ready language server that gives document symbols, the outline (and so the Outline view, ⌃⇧O and sticky scroll) comes from the server instead (`Doc.SetServerOutline`, see [lsp.md](lsp.md#outline-and-workspace-symbols)); the parsed outline is used before its first answer, after an error and when it stops. ⌘T (`#`) appends the server's workspace symbols after the index's.

Sticky scroll overlays, at the top of the editor, the first line of each not-yet-ended symbol that contains the topmost visible lines, up to `stickyMax` (`ged/sticky.go`) 5 lines (`Tree.Sticky` decides which). The `NoStickyScroll` setting turns it off (`stickyOn` in `ui/gedfile.go`).

- `gedFile` passes the result of `Doc.StickyOutline` through `Tree.Sticky` to `ged.Style.Sticky`, and ged draws it itself (see the ged section below).
- For files over `StickyQuick` 256 KB, or whose last parse took more than `StickySlow` 1 ms, the old outline is used while typing and recomputed only after a `StickyPause` of 500 ms, to avoid dropping frames while typing. A diff's sticky scroll does the same per side through `Doc.DiffStickyOutline` (the new side changes while editing in place). The sidebar's Outline page (`ui/outline.go`) reads the outline through the same `StickyOutline`, so an open Outline page doesn't reparse on every keystroke either.

### Navigation and the Command Palette

The ⌘P palette (`app/palette.go`) picks a mode by prefix:

| Input | Contents |
|---|---|
| Empty | Recently used |
| Text | Files in all repositories (`fuzzy`) |
| `name@symbol` | Symbols in a given file (`app/palettesym.go`) |
| `name:line[:col]` | A given file, opened at that line |
| `@` | Symbols in the current file |
| `#` | Workspace symbols (`app/langclient/symindex.go`) |
| `>` | Commands |
| `>git ` | Run a git command |
| `>term ` / `>snip ` | Open a new terminal with a given terminal profile; insert a snippet |
| `>restore ` | Restore a deleted file from local history |
| `!` | Tasks |
| `:line` | Go to line |

The workspace symbol index is built on first use: a few background workers read and parse files and hand results back to the main thread in batches; the build belongs to the workspace (`wsScope`), so switching workspace or closing the window stops the workers after the file in hand. After that, directories reported by the watcher are marked dirty, and the next use re-stats only dirty ones and reparses only files whose version changed. Open files use the tab's outline (unsaved edits count). The index isn't kept resident or saved to disk; there is one per window, capped at 200,000 symbols (`Process.MaxIndexSymbols`). At the cap no new files are added (the workers stop reading them), but files already in the index are still updated when they change, so the total can go slightly over; once deleted files or a removed repository bring it under 90% of the cap, every repository is compared again and the files left out are added.

### Editor groups

`app/groups.go`. The main area can be split horizontally or vertically into several groups, nested, each with its own tab strip. The split tree is `EdNode` (a leaf is a group; otherwise it's two halves, side by side or stacked, plus a ratio), saved in the session's `layout`.

#### Tab strip

- The tab strip (`tabStrip` in `ui/tabstrip.go`) and the bottom panel's terminal tabs (`ui/bottom.go`) share
  `scrollStrip` (`ui/strip.go`): horizontal scrolling, with its own 2 pt thin bar along the bottom edge while the
  pointer is over the strip.
- Scroll positions are ui view state, one per group / repository (`wsOf(win, wsp).group(g).strip` /
  `wsOf(win, wsp).repo(r).strip`, dropped when the group or repository goes away); when the current tab changes it is
  scrolled into view.
- Each tab is a `panelTab` (`ui/widgets.go`): full-bleed tiles of equal height `headerHeight`, no rounded corners, a `cardLine` on the right; the current tab covers the line under the card header with the card body color. The first tab sits flush with the card's left edge (card header left padding 0). In the VS Code style, a 1 px line is also drawn on top of the current tab (`vsActiveLine`).

#### The current group and other groups

The editors module's state is one struct, `Workspace.Editor` (`EditorState` in `app/tabs.go`): the focused group's tabs `Docs` / `Sel`, the split tree `Ed` (`Editors()`), the focused group `Grp` (`FocusedGroup()`), recently closed tabs for ⇧⌘T, the ‹ › history, the most-recently-used order, the open peek card `Peek` (`app/peek.go`) and the "After 1 second of inactivity" auto-save timers (`app/autosave.go`). Because the focused group's tabs are always `a.Ws.Editor.Docs` / `a.Ws.Editor.Sel`, code dealing with "the current tab" doesn't need to care about groups. Other groups keep their tabs to themselves (`Group`), and switching groups swaps the two (`swapTo`). Use `AllDocs()` to iterate over every tab.

#### Splitting and dragging

- A tab lives in only one group at a time: dragging a tab, ⌘\ (split right) and ⌥⌘\ (split down) all move the current tab over (`SplitEditor`).
- When dragging a tab, dropping it in the middle of a group moves it into that group; dropping within 1/4 of an edge splits off a new group on that side (`DropSide` / `DropRect`). A group smaller than twice the minimum size (160×120) can't be split.
- When the last tab leaves a group, the group collapses (`collapse`) and its neighbors fill the space.

#### Mirror tabs

To view the same file in two groups at once, use a mirror tab (`app/mirror.go`, ⇧⌘\): the tabs share one `docs.Document` (path, buffer, diff base, disk state, encoding / language / indentation, and caches derived from the text such as the outline and conflict blocks), while the caret, scrolling, folds and find state live on each `docs.Doc`. Reading from disk, saving, switching encodings and the like change the shared document, so every mirror sees them at once. After a read, `relink` lets the other copies take a jump they recorded while it was loading (`Doc.Follow`). When a read swaps the buffer, each copy's selections are carried over to the new text by the edit model. Opening a file always finds the original (`Copy` is 0).

#### Maximized bottom panel and Zen Mode

Maximize Bottom Panel (`app/bottommax.go`, ⇧⌘J): `Workspace.BottomMax`, per window and memory-only. When
`BottomMaxed()`, `center` in `ui/view.go` leaves out the main area or the drag handle beside the bottom panel, and the
bottom panel takes over that space with `Grow(1)`; the saved sizes in the window layout (`Window.Lay.BottomH` / `TermW`)
stay unchanged. It is restored when the bottom panel is closed (`ToggleArea` / `ToggleProblems`), when entering Zen
Mode, and when switching to or opening an editor tab (`showEditor` in `SelectDoc` / `FocusGroup` / `MoveDocTo`).

Zen Mode (`app/zen.go`, ⌃⌘Z): all three panels close and the editor groups are centered. It is per window and not persisted; when saving state.json, the panel state from before entering is written. Press Esc twice to exit.

#### Start page

When an editor group has no tabs, the start page is drawn (`ui/startpage.go`):

- Contents: the workspace name and `reposSummary`; changed files (up to 5 per repository, clicking runs `OpenDiff`); recently opened files (`Shared.Recent`, process-wide) that are still in the workspace (`RepoOfPath`); and worktrees other than the main one (status is shown only for those whose `WtInfo` has been computed, `Repo.Wt.Info`).
- Rows are `ButtonBase`s whose focus is bound to one signal (`startView.focus`); the page's `OnShortcut` moves through
  them with ↑↓ by setting it (`startView.step`). A row's key is its whole `startItem` (the same file can be both staged
  and unstaged, so names can repeat).

### Go to definition, completion, hover, find references

When a language server is on for the file's language (off by default; Go and TypeScript / JavaScript), Go to Definition, hover, completion and Find References ask it first, Signature Help (⇧⌘Space) comes only from it, and its diagnostics go to the Problems panel. Everything falls back to the name-based lookup below when the server is off, missing, not ready, slow or finds nothing; see [lsp.md](lsp.md). `ui/gedfile.go` handles them (⌘-click goes through `Style.Definition`, and Grove draws the completion list and hover itself). What gets looked up and how it's ranked is the same App code either way. `Doc.Run` and friends go to ged when it is drawn (`UsingEd()`, `docs/edit.go`); without a view only buffer-level commands run.

#### Go to definition

`app/langclient/definition.go`. ⌘-click, F12 and the context menu call `GoToDefinition`. If the file's language server is ready it is asked first (`lspDefinition`, see [lsp.md](lsp.md#go-to-definition)); what follows is the name-based lookup (`goToDefinitionByName`) used otherwise and as the fallback:

- `identAt` takes the identifier under the caret and its `pkg.` qualifier.
- Declarations with the same name are looked up in the `Doc.Outline()` of open files and in the symbol index (`app/langclient/symindex.go`), excluding headings and groups; `narrowDefs` narrows by qualifier = directory name, same file, same directory.
- A single match goes straight there with `OpenAt` (pinned tab, recorded in the ‹ › history); several open the palette at `#name`, and while `Palette.defs` is set only same-name entries are listed (`definitionItems`).
- If the file list isn't loaded yet or the index is being built, the request is recorded in `defWait` (the state of `app/langclient`, `a.Ws.lsps`) and rechecked when `LoadFiles` finishes (`FilesLoaded`) and when `mergeSymbols` finishes the last batch (`defIndexed`); the jump proceeds only if the tab, content version and caret are all unchanged.

#### Completion

`app/langclient/wordcomplete.go`. `Complete` passes snippets (`snippetCompletions`) and words (`wordItems`) together to `showCompletions` (`app/langclient/lspcomplete.go`).

- Words come from: 128 KB before and after the caret in this file (nearer first; those in the outline carry a kind, taken from `Doc.LastOutline()` rather than reparsing the whole file on every keystroke); open files of the same language family (`langFamily`; cached in `a.Ws.lsps.words` by tab and content version, files over 1 MB not scanned); and names in the same repository's index (only if the index has already been built — completion doesn't build it).
- Prefix matches come first, then subsequence matches; an entry exactly equal to the prefix is not offered.
- At most `wordMaxItems` words are collected: once that many prefix matches are found (or, for an empty prefix, that many words in all) the open files and the index aren't read any further, and subsequence matches stop being recorded once there are that many, so ⌃Space in a workspace with a huge open file or index stays cheap.
- `Settings.NoWordComplete` turns off words while typing (⌃Space still offers them); in Markdown / plain text (`docs.IsProse`) words are offered only on ⌃Space.
- Return accepts a completion, so `CompleteTick` (run by `BeginFrame` before every beat) removes and re-offers the
  same-name entry from the list once a whole word has been typed; nothing is re-offered on Backspace.
- The list lives in the tab's popups attachment (`app.PopupsOf(d).Compl`, next to the hover / signature tip `Tip`) and
  is drawn by `ui/edpopup.go`; it is triggered by `Style.Changed` after an alphanumeric character is typed (or one of
  the server's trigger characters), ↑↓ selects, Return / Tab accepts, Esc closes.
- With a ready language server (`app/langclient/lspcomplete.go`, see [lsp.md](lsp.md#completion)), the list above shows at once and is replaced by the merged one when the server answers within 800 ms: the server's items first, then snippets, then words it didn't give. Accepting a server item applies its edits, including added imports, as one undo step. On ged, server items get kind marks and right-aligned details, and the selected one a documentation panel beside the list.

#### Hover

`app/langclient/hover.go` + `ui/hover.go`. Declarations are found the same way as for go to definition (`definitions` + `narrowDefs`; nothing is shown when resting on the declaration line itself). If the index isn't ready, nothing is shown this time, and `EnsureFiles` / `refreshSymbols` are kicked off to build it.

- Trigger: `Style.Hover` (pointer resting 500 ms); `edHover` calls `HoverAt`, adds the lint problems at that position,
  and `edPopups.buildTip` (`ui/edpopup.go`) draws it.
- Lookup: `definitions` asks the symbol index by name (`symIndex.defFiles`, a name → files map built on first use and then kept up to date as files enter, change or leave the index) instead of comparing every symbol.
- Declaration source: open files are read from the buffer, others from disk (files over 1 MB or binary aren't read; only the location is given). From disk only the lines around the declaration are read (`readAround`), and the last read is kept per file version and line (`State.hoverRead`), so resting on the same name again doesn't read the disk.
- `declText` takes text from the declaration line until brackets balance, cut before the first `{` outside brackets, at most 6 lines. `commentAbove` collects the line or block comments immediately above (skipping `@annotations` and `#[attributes]`, stopping at blank lines); for Python, a docstring after the declaration is checked first.
- The hover shows the declaration (in the editor font), followed by the comment, a link button for the location, and "…and N more" for same-name matches (clicking goes through `GoToDefinition` and opens the palette).
- `Settings.NoHoverDef` turns off declarations; lint problems still show on hover.
- With a ready language server, the editor shows the name-based hover first and replaces it in place with the server's reply (see [lsp.md](lsp.md#hover)).

#### Find references

`app/langclient/references.go`. `editor.findReferences` (⇧F12; not in the editor's keymap, so it falls through to the window's command) and the editor context menu call `FindReferences`. With a ready language server it is asked first and the references are listed in the Command Palette, with "N references · gopls" under the input ([lsp.md](lsp.md#find-references)); otherwise, or when it returns nothing, the name under the caret becomes a whole-word, case-sensitive `search.Query`, "files to include" is the extensions of the same language family (`referenceGlobs`; files without an extension, dotfiles like `.zshrc` included, aren't restricted), `Search.Scope` is cleared to search the whole workspace, and the results are simply the sidebar search.

#### Rename Symbol and Code Actions

With a ready language server, F2 (`editor.rename`) renames the symbol under the caret and ⌘. (`editor.codeAction`) lists the server's code actions, both in the Command Palette (its rename and code-action modes) and in the editor context menu after Find References. Their edits go through one validated path that applies an edit to a single open file directly and opens a refactor preview tab for anything wider; nothing is written until Apply, open files are changed in the editor without saving, and other files are written to disk with local history and "Undo Last Replace or Refactor". There is no name-based fallback: without a ready server they are greyed out with the reason. See [lsp.md](lsp.md#write-operations).

### Other

- The status bar's language, indentation, line endings and encoding are all clickable (`app/docstatus.go`); a changed
  language or indentation applies only to that file and is recorded in the session. The indentation width also sets how
  many columns a tab takes in the editor (`Style.Tab` from `MDMod.IndentOf`, the same number the status bar shows as
  "Tab 8"). Unless the file or the settings fix it, indentation is what the file uses: `text.IndentIn` looks at the
  first 2,001 lines (tabs or spaces, and the most common step inwards, so aligned continuation lines and ` * ` in block
  comments don't count) and falls back to the language's convention, then 4 spaces. The editor (`indentUnit`), the
  status bar, LSP formatting and snippets all go through it, so they can't disagree; `IndentOf` remembers the answer per
  buffer version. The status bar fits its width (`statusFitFor`, from the bar's width after UI zoom): the window is at
  least 960 pt wide, but at 150% and up there is no room for every item, and those that don't fit used to be pushed past
  the right edge (unsaved state and zoom, the rightmost, went first). Under 760 pt (`statusCompact`) it leaves out the
  caret line's blame, indentation, line endings, encoding and size; under 520 pt (`statusTight`) also the language and
  blame items, writes the caret position as `line:col` (with the full text as its label), and the language server item
  keeps only its spinner / warning dot.
- Snippets (`internal/snippets`): built-in ones plus those in the state folder; Tab expands, Tab / ⇧Tab move between
  placeholders. `langclient.Mod.Snippets` never touches the disk on the main thread (completion asks on every keystroke, the
  Settings page on every beat): the first use has only the built-in ones while the folder is read in the background, and
  after that a background check at most once a second notices changed files, reloads them and swaps the new set in;
  `SnippetDirExists` is what that check last saw. Only the Settings page's Reload reads synchronously. A placeholder
  nested in its own default (`${1:${1:y}}`) is not a separate range of that stop, and a session whose ranges overlap or
  run backwards ends instead of syncing (`Session.Sync` cuts the text in range order).
- Images: preview, and image diff against HEAD. Markdown and SVG toggle between source and preview with ⇧⌘V (`TogglePreview`); `ToggleHex` in `app/image.go` toggles the hex view, and files can also be opened in the default app.
- Diffs come Side by side or Unified, and as a Full-File Diff or showing only the lines around changes (`unified` / `fullDiff` in the window layout); they can also Ignore Leading/Trailing Whitespace (`diffTrim`).
- Comparing two files on disk, or a file with the clipboard: `app/filecompare.go` (first "Select for Compare", then "Compare with <file>").
- Code colors (`fullCodeTheme` / `softTokens` in `ui/codetheme.go`, a `ged.Theme` handed to ged through its `Style`): the VS Code style swaps in `fullCodeTheme` wholesale; the Grove style changes only two things and otherwise follows mygo's default colors — whitespace symbols drawn inside selections (dots, arrows) use `TextMuted` at 0.22 (mygo's default is 0.45), and operators and punctuation use `TextMuted` (`softTokens`).

#### Caret

- After the caret moves via the keyboard, ged keeps min(5 lines, 1/5 of the view height) above and below it (`revealCaret`, like VS Code's `cursorSurroundingLines`); clicks, the scroll wheel and a caret placed from outside scroll only as far as needed.
- When the caret rests on an identifier (no selection, a single caret, no other carets) for `ged.OccurRest` (250 ms), other occurrences of the same name (whole word, case-sensitive) get the `Occurrence` background (`occurs.tick` / `identAt` in `ged/occur.go`); typing or moving to another word clears them at once, moving to another occurrence of the same word keeps them. Only painted lines are searched, so large files cost nothing extra. Search editors and the hex view set `Style.NoWordOccur`. With a selection, other occurrences of the selected text are marked instead (`occurs.pick`).
- The caret doesn't blink. A blinking caret schedules a frame every 500 ms while the editor has the keyboard, and mygo only releases the window-sized frame memory after 2 seconds without a new frame, so blinking would cost an extra one or two hundred MB and steady CPU.

### The text seam

`internal/text` is the only way `app`, `ui` and `docs` reach the text model; `internal/arch` holds `mygo-editor/uses` (any
reference from `app` / `ui` to mygo's `ui/editor` package), `mygo-editor/buf-calls` and `mygo-editor/text-types` at 0.
Underneath it is still mygo's buffer; replacing that should only touch `internal/text` (and `ged`, which may use mygo
directly).

- `text.Buffer` / `text.Snapshot` (`buffer.go`): a pointer to mygo's `editor.Buffer` / a copy of its `Snapshot`, with
  every method forwarded. They hold nothing else and copy no text; a nil `*Buffer` reads as empty, as mygo's does.
  Language helpers (`Buffer.LanguageName`, `text.LanguageName`, `text.LanguageIndent`) save callers from reading
  `Language` fields.
- Value types whose fields callers read (`types.go`: `Pos`, `Selection`, `Edit`, `DiffHunk`, `DiffLineRange`,
  `Diagnostic`, `CompletionRequest`, `Completion`, `HoverRequest`, `Inlay`, `Binding`) are declared in `text` with the
  same layout as mygo's. A compile-time conversion check fails the build if mygo's layout drifts, and the forwarding
  converts single values directly and slices (`[]Edit` on every keystroke) by reinterpreting them, so nothing is copied.
  `text.DefaultBindings()` converts mygo's default keymap once and shares the result (callers only read it).
- Everything else stays an alias (`alias.go`, generated by `gen.go`: `go generate ./internal/text`): the integer kinds
  (`Command`, `Severity`, `TokenKind`, `DiffSide`, `CompletionKind`, `IndentStyle`, `Whitespace`) with their constants,
  the interfaces (`Tokenizer`, `Highlighter`), and the types callers pass around without reading inside (`Language`,
  `Snippet`, `Token`, `Change`, `Range`, `FilePatch` …). `text.CommandName` names a command.
- Code colors are `ged.Theme` / `ged.TokenStyle` (`ged/theme.go`), ged's own: `ged.DefaultTheme(t)` copies mygo's
  default colors for window theme `t`, keeps the converted copy keyed on the theme value, and returns a fresh copy the
  caller may change (one allocation per call, as before). `TestThemeMatchesMygo` keeps its fields and defaults equal to
  mygo's, except for the fields ged doesn't draw (gutter fill and border, token fonts and underlines), which the test
  lists and which are zero in mygo's defaults.

## Editor component (internal/ged)

`internal/ged` is Grove's own editor component; a single type, `ged.Diff`, serves two uses:

- **Diff** (`ged.NewDiff`): side by side, unified, and in-place editing of the new side. Diff tabs, replace previews and file compares use it (`gedDiff` in `ui/gedview.go`).
- **Single-pane editor** (`ged.NewEditor`): `plain` mode, where every row is "unchanged" and old and new are the same text, so only one pane is drawn. Every text tab uses it (`gedFile` in `ui/gedfile.go`).

It uses only mygo's public text shaping, painting and input APIs (`ShapeText` / `ShapeRichText`, `Painter`, `Placer`,
`TextClient`). Its imports are `mygo/ui`, mygo's `ui/editor` package for command IDs, languages, tokens and its default
colors (no widgets), `internal/linediff` and `internal/text` (buffers, positions, edits, key bindings). It knows nothing
about Grove's theme and doesn't touch `internal/ui`: colors, fonts, keymaps and any extra things to draw are supplied by
the caller through `ged.Style`. The diff internals (alignment, folding, word-level highlighting, hunks, line selection,
unified view, in-place editing, wrapping, find) are covered in [staging.md](staging.md); this section covers the
single-pane editor and the parts shared by both. Known pitfalls are in the "Editor" section of
[../mygo-pitfalls.md](../mygo-pitfalls.md).

### Files

| File | Responsible for |
|---|---|
| `diff.go` | Aliases of the line-diff types in `internal/linediff` (`Align` / `AlignTrim` alignment, folding, `Words` word-level highlighting, `Hunks`, `Unified`; `Row` / `Span` / `Hunk`), which the headless diff model in `docs` shares |
| `view.go` | `Diff` and its three layers, `Style` (all configuration supplied by the caller), rows and geometry, the caret |
| `mount.go` | `View(d, style)`: the element a `Diff` is shown in, `Diff.Refresh`, placing the find bar and hunk bar, focus, timers, and turning mygo's key, text, pointer and scroll callbacks into `InputEvent`s |
| `event.go`, `input.go` | `InputEvent`, and what the view itself does with one |
| `paint.go` | Painting a frame: text, change and word highlights, selections, whitespace, carets, filler, fold bars, the overview ruler |
| `shape.go` | `textLayout`: shaped text from mygo, kept in a field |
| `layout.go` | `layoutCache`: shaped lines per (side, line). An edit drops the lines it changed or recolored and renumbers the ones below. At most 600 are kept (4–5 KB each; `most`), 4000 with word wrap on, where the height of the lines above the viewport comes from them |
| `viewport.go` | `Viewport` (`Diff.Viewport()`): vertical scrolling, the scrollbar, the horizontal scrollbars (`hbar`, `hinput`), and line / row queries for the App (`VisibleLines`, `ScrollToLine`, `TopLine`, `LineTop`, `RowOf` / `LineAtRow`) |
| `collapse.go` | `Collapse` (`Diff.Collapse()`): which unchanged runs of a diff are folded, Full-File Diff, revealing a fold step by step |
| `hunks.go` | `HunkNav` (`Diff.HunkNav()`): the hunks, their row ranges and the current one; going to a hunk |
| `fold.go` | `folder`: the single-pane editor's folding (fold gutter, folded ranges, clickable ellipses, Fold Imports) |
| `edit.go` | In-place editing: buffer changes (`replace`), `Caret` / `PlaceCaret`, `revealCaret` |
| `undo.go` | `undoLog`: grouping consecutive typing into one undo step and undoing / redoing a group; an edit that leaves the text as it was (replacing with the same text) records no step, as mygo records none |
| `multi.go` | Multiple carets (`sel` plus `extra`): running a command once per caret (`eachCursor`) or per block of touching lines (`eachBlock`) as one undo step (`Buffer.Transact`), the selection commands (add cursor above / below, select all occurrences, expand / shrink selection, undo / redo selection…), case conversion and sort / reverse / unique lines |
| `source.go` | Where lines come from: `SetBuffer` / `SetBuffers` take the buffers and reload only when their version moves (`text.Lines` slices the buffer's chunks instead of copying the text, so a line costs its 16-byte header); ged's own edits replace only the lines they touch (`edited`) instead of re-reading the whole document, and the key follows the buffer's version so the next frame does nothing. `flush` then carries everything that goes by line number (folds, alignment, shaped lines, wrap sums, matches) along, once per command however many carets edited |
| `editor.go` | The single-pane editor: `NewEditor`, `SetText`, selection and other queries for the App, `Command` / `Lookup` |
| `keys.go` | Editing commands, and `keymap` (chords, looking keys up in the bindings) |
| `tokens.go` | Per-line tokenizer state and bracket depth, with the per-frame budget (`stateNow`) |
| `find.go` | `Search` (`Diff.Search()`): find and replace, find in selection |
| `occur.go` | `occurs`: other occurrences of the selected text or the word under the caret |
| `wrap.go` | Word wrap: prefix sums of screen rows per line, with estimates for lines not yet shaped |
| `sticky.go` | Sticky scroll |
| `minimap.go` | Minimap |
| `split.go` | `splitter`: the side-by-side divider |
| `dwell.go` | `dwell`: pointer dwell for `Style.Hover` |
| `guides.go` | Indent guides |
| `marks.go` | Gutter change bars, squiggles, end-of-line notes (inline blame) |
| `glide.go` | Smooth scrolling for the mouse wheel |
| `theme.go` | `Theme` / `TokenStyle` (code colors) and `DefaultTheme` |
| `menu.go` | Positions and actions the context menu needs: `ContextMenu` (`Diff.ContextMenu()`: `Spot` / `KeySpot` / `SetSpot` / `SpotLine`), `Run`, `CanEdit`, `HasSelection` |

### How the UI configures it

ged has no notion of themes. `ged.View(d, style)` builds the element once; `style` is a function `internal/ui` supplies,
which returns the complete `ged.Style` for the moment. ged asks for it again when a signal `style` read changes and
whenever `Diff.Refresh` is called: after input ged took, from its own timers, and by anyone who changed the `Diff` from
outside (`gedEdView` and `gedDiffView` do it for `app`). Several calls in one event make one refresh, which settles the
scroll position, places the bars and repaints. On ui's side the parts that don't follow state (colors, callbacks) are
built once, and the app state a tab's editor looks at is one comparable value read on every beat (`edState`,
`diffState`), so a beat that changed none of it doesn't refresh the editor. The style is put together from:

- `gedStyleBase` (`ui/gedview.go`): the base shared by both uses — code colors (`fullCodeTheme`), the editor font, the Grove style's added/removed colors, the fold bar text ("%d unchanged lines"), and so on.
- `gedStyle`: for diffs (`diffBaseStyle`, `diffLiveStyle`), adding diff backgrounds and added/removed colors on top of
  the base (the VS Code style has its own set of word / line colors, blank filler and bracket coloring).
- `gedEditorStyle` (`ui/gedfile.go`): for the single-pane editor; in the VS Code style, line numbers use VS Code's colors, brackets are colored by depth (`bracketColors`) and the minimap is on.
- `gedFile` / `gedDiff` then fill in behavior per tab: the buffer (`Buf`), clipboard (`Copy` / `Paste`), keymap
  (`Bindings`: `Proc.Keys().EditorBindings()` / `DiffEditBindings()`), indentation (`ReposMod.DocIndent`), whitespace
  rendering, guides, wrapping (`MDMod.WrapOf`), sticky scroll and the find bar (`gedFindBar`). The context menu is
  attached to the element `ged.View` returns.
- The single-pane editor additionally has: `Intercept` (every input first: the completion list's keys), `Changed` (sync
  back to the edit model after edits, trigger completion), `Fallback` (commands ged doesn't know), `Hover`, `Definition`
  (⌘-click), `Changes` (change bars, from `EdMod.DocHunks`), `GutterClick` (clicking a change bar opens the peek,
  `EdMod.TogglePeek`), `Squiggles` (`Doc.Diagnostics()`) `Notes` (inline blame, `app.BlameOf(d).Inlay`) and `Placed`
  (called when the view has settled, so that what lies on top of it or beside it moves along).

### Which tabs use it

- Diffs: always the ged Diff; its headless model is Grove's `docs.DiffModel` (see [staging.md](staging.md#the-diff-view)).
- Text tabs: always the single-pane editor. Every document with a buffer (files, history versions, the settings
  document, search editors, terminal output text), including read-only large files (`Big`) and files of any length: an
  unfolded single-pane editor keeps no per-line row arrays (`row(i)` is line `i`, and `HunkNav` keeps no row index), so
  a line costs its header plus 12 bytes of tokenizer state once painted past it. Read-only tabs (history versions,
  locked files, encodings that can't be written back, local history snapshots) use it with `Style.ReadOnly`: the caret
  moves, selects, finds and copies as usual, and every command that would change the text, typing, paste and undo are
  swallowed (Tab / ⇧Tab move keyboard focus instead). With the blame column open, `gedFile` leaves a left margin for it
  and `blameColumn` lines the blocks up through `ged.Diff.Viewport().LineTop`, following the editor's scroll position
  and row heights (`edView.geom`, set by `Style.Placed`); `blameVisible` binary-searches the first block on screen (line
  tops never decrease) and measures only down to the column's bottom, so scrolling costs the same anywhere in the file,
  and `git.Blame.Segments` is computed once per result. Conflict blocks are colored through `Style.LineFill`
  (`conflictFill` in `ui/merge.go`). The hex view sets `Style.NoGutter`: no line numbers, fold marks, minimap or guides,
  and nothing folds. When the keyboard moves the caret, `revealCaret` keeps min(5 lines, a fifth of the view) above and
  below it (like VS Code's `cursorSurroundingLines`); a click or a caret placed from outside scrolls only as far as
  needed. Either way the caret line is kept below the sticky lines.

### Keeping the single-pane editor in sync with the edit model

`gedFile` hands the `*ged.Diff` it draws with to the document as a `docs.EditorView` (`Doc.SetEditorView`, through the
`gedEdView` adapter); `UsingEd()` is whether one has been attached. The `*ged.Diff` itself and the sync bookkeeping
below live in ui's per-tab view state (`edView`, see [Per-tab view state](#per-tab-view-state)).

The edit model (`docs/model.go`, `Doc.model`) works without a view: it keeps the selections (primary last), read-only, diagnostics, label, diff base and editor options. Positions are byte offsets stamped with the text revision they belong to (a `text.Snapshot`, or `docs.StringRev` for the text a check or language server ran on). When the buffer has moved on (formatting, undo, a language server edit, an external reload), reading them compares that revision with the current one (common prefix and suffix, compared in 64 KB blocks): offsets before the change stay, offsets after it shift, offsets inside it are clamped into the new text; a diagnostic entirely inside the changed region is dropped. So the App code that queries the caret, `Doc.GoTo` / `Doc.Select`, snippets, word completion, formatting and dropped-in text work with or without a view. Two rules keep ged and the model in sync:

- On every beat, before every input and whenever ged asks for its style, `edWire.sync` → `edPull`: if the model's
  selections differ from the last sync (`edView.sels`), the App has moved the carets; all of them are passed to ged with
  `SetSelections` (the primary one scrolled into view).
- After ged handles an event, `Style.Changed` → `edPush`: if ged's carets changed, `Doc.SetSelections` with all of them.

Beyond that:

- Multiple carets live in ged (`ged/multi.go`): the primary caret is `sel`, the others `extra`, kept sorted and merged. Typing, paste and caret-level commands run once per caret from the bottom up (`eachCursor`); each edit `replace` records moves the other carets (`change.mapPos`), and the whole command is one `Buffer.Transact`, so one undo step. Line commands (move, duplicate, delete, indent, comment, join, sort) first merge carets whose lines touch into blocks and run once per block (`eachBlock`). One-off commands (find, go to line, completion, select all, undo) leave only the primary caret first; so does Esc. ⌥-click adds a caret. Each caret keeps its own column over several ↑ / ↓ / Page Up / Page Down (`goals`), so it returns to it after passing a shorter line. Copy joins the carets' selected text one per line, and pasting as many lines as there are carets puts one line at each.
- ged also runs the selection and line commands itself (`command.sel` and friends in `ged/multi.go`; editable Diffs too): Select All Occurrences, Add Cursor Above / Below, Split Selection into Lines, Expand / Shrink Selection, Undo / Redo Selection, Duplicate Selection, Use Selection for Find, Find in Selection (the find bar searches only inside it), Next / Previous Change, the case conversions and Sort / Reverse / Unique Lines.
- Commands ged doesn't implement go through `Style.Fallback` (`edFallback`): go to line opens ":", completion, go to definition and show hover are handled directly, and Revert Change discards the hunk under the caret (`EdMod.RevertHunkAt`).
- Visible lines, scrolling to a line, and running editor commands go through `Doc.VisibleLines` / `ScrollTo` / `Run` (`docs/edit.go`), which go to ged when it is drawn (without a view `Run` does only Undo / Redo / Select All on the buffer);
  every place in the App goes through them. `findGed` routes find, replace and go to line to ged as well when `UsingEd`.
- ⌘-click is `Style.Definition` (go to definition).

### Completion and hover

- The completion list, its documentation panel, the hover / Signature Help tip and the peek card are one layer over the
  editor (`edPopups`, `ui/edpopup.go`), placed by `CharBox` after every beat and whenever the editor has settled
  (`Style.Placed`). Each one is laid out in turn and avoids those before it; one with no room is hidden.
- Typing an identifier character triggers, inside `Changed`, `edComplete` → `langclient.Mod.Complete` → `showCompletions`
  (`app.PopupsOf(d).Compl`); `edCompletions` filters by prefix first, then by subsequence. ↑ ↓ Return Tab Esc are
  handled in Intercept; accepting a language server's item goes through `langclient.Mod.AcceptCompletion` (its edits as one
  `Buf.Edit`), anything else is `Doc.Select` + `Doc.Insert` (snippets are still recognized by `SnipTick`).
- Server items are drawn by `ui/lspcompl.go` (kind mark, detail, documentation panel placed beside, above or below the list, or left out where it doesn't fit); Signature Help is a `Keyboard` tip drawn by `edSigCard` (`ui/lspsig.go`), placed so it covers neither the caret line nor the completion list.
- When the pointer rests (`HoverDelay`), `Style.Hover` → `edHover`: the declaration from `langclient.Mod.HoverAt` plus the
  diagnostics covering that spot (`edDiagnosticsAt`); the card stays open while the pointer is on it (`edView.out`,
  `edPopups.overTip`).

### Drawing and scrolling

- Each line has a cached shaped layout (`lineLayout`); tokenization uses mygo's `lang.Tokenizer`, with the tokenizer
  state and bracket depth recorded per line (for bracket coloring). Only the first part of a line longer than `lineMax`
  (4000 bytes) is shaped.
- The caret is 2 pt wide, doesn't blink, and has no timer scheduling frames. The caret's line gets a background highlight (VS Code's current line highlight), drawn even without keyboard focus.
- Moving the caret via the keyboard scrolls only enough to make it visible (`revealCaret`).
- You can scroll past the last line (`tail()`): when the content is taller than the view, the single-pane editor and diffs (side by side and unified) leave max(3 lines, view height minus one line) extra, so the last line can be scrolled to the top (VS Code's scrollBeyondLastLine); content that fits leaves 3 extra lines.
- Mouse wheel (`glide.go`): a non-trackpad notch glides over with ease-out in `glideTime` 150 ms; consecutive notches chain together and the opposite direction turns around immediately. Anything else that moves the scroll position (trackpad, keys, dragging the scrollbar, being carried along by a preview) stops the glide. The trackpad still tracks your fingers directly; with "Reduce motion" on in System Settings, each notch jumps at once.
- If there is at the same time a restored top (`wantTop`) and a caret to reveal (`want`), and the caret is already
  within the scrolled view, it doesn't scroll further for the caret.
- Horizontal scrolling: without word wrap, the two sides of a Side by side diff scroll sideways together, so paired lines stay lined up (`scrollX` holds one value per side, equal after every `clamp`: whichever side a scroll, key, find or drag changed since the last clamp, recorded in `Viewport.x`, sets both). How far is set by the widest line shaped so far on either side: far enough to show the end of the line that needs the most (`hreach`, from `layoutCache.widest`; when that line is edited, the range shrinks only after the frame has shaped the new text, or typing in the middle of it would scroll the view back). Each side has a horizontal scrollbar (`Viewport.hbar`, `hbarW` 10 pt) over the bottom of its text, from the text's left edge to the side's right edge (the right side and the single pane leave room for the overview ruler and minimap); the two thumbs move together, they show only while there is somewhere to scroll, fills its track while hovered or dragged, and clicking the track centers the thumb there. A press inside the splitter's hot zone goes to the splitter. Drag-selecting past the left or right edge of the side's text scrolls both sides by the overshoot on each pointer move, as dragging past the top or bottom does vertically.
- Word wrap is in `wrap.go`, shared with the diff.

### Folding

Single-pane editor only (`folder` in `fold.go`):

- Rule: a line ending in an opening bracket folds up to the line before the matching closing bracket; otherwise the following lines with deeper indentation are folded.
- Edits (`folder.shift`): folds above the change stay, folds below move with it, and folds whose first line is inside a multi-line change are dropped. An edit confined to a fold's first line (typing in the folded line, where the caret sits) keeps it; then every fold's end is recomputed and folds whose first line no longer folds are dropped.
- A folded line shows "⋯" after it; clicking it unfolds (`ellipsisAt` only knows the ones painted in the current frame, so a click where a scrolled-away one used to be places the caret). Fold arrows appear only when the pointer moves over the gutter (`foldGutterW` 16); whether a line can fold needs its tokenizer state, so while painting an arrow is drawn only once the frame's tokenizer budget has reached that line (`stateNow`), never by tokenizing up to it synchronously. A caret entering a folded range unfolds it automatically. Folding moves every caret (the extra ones of multiple carets
  too) out of the lines it hides to the end of the folded line, merging carets that meet there (`folder.after`).
- Commands (`folder.command`): `Fold` / `Unfold` / `ToggleFold` / `FoldAll` / `UnfoldAll` / `FoldRecursive` / `UnfoldRecursive` / `FoldSelection` / `FoldLevel1`–`9`, at the caret; `Diff.FoldImports` folds the first foldable run of imports in the first 200 lines (lines starting with import / use / from).
- The diff's "fold unchanged lines" is a separate mechanism (`Collapse`, see [staging.md](staging.md)).

### Sticky scroll

`sticky.go`: at most `stickyMax` 5 lines, and no more than 1/3 of the view height when the view is short. Which lines stick to the top is supplied by the caller through `Style.Sticky` (the single-pane editor uses the outline; the diff uses `DiffStickyOutline`, one per side; the unified view uses the new side). ged only draws them and jumps there on click.

### Minimap

`minimap.go`. Drawn only on the single-pane editor, when `Style.Minimap` is true (`gedEditorStyle` turns it on only in the VS Code style) and the editor is at least `minimapMinW` (480) wide: `minimapW` 100 wide on the right, each line 2 points tall and each character 1 point wide. The slider for the current screen is always drawn faintly (following VS Code's `minimap.showSlider: always`), one shade darker under the pointer and another shade darker while dragging; pressing outside the slider moves it under the pointer, ready to drag. Thin bars are drawn in token colors (cached per line by text and tokenizer state).

The find bar and the hunk bar lie on top of it, so a press on them goes to them, not the minimap; a drag already under way (dragging the slider, drag-selecting text or line numbers) keeps going when the pointer passes over the bars or the minimap, and releasing there ends it.

When it's taller than the editor, it scrolls proportionally (when the editor reaches the bottom, so does the minimap). `geom.right` is the width reserved on the right, and the widths of the text, sticky scroll, horizontal scrolling and soft wrap are all computed from it. Tested by `TestMinimap` in the `ged` package.

### Guides, brackets, whitespace

- Indent guides (`guides.go`, `Style.Guides`): the block containing the caret is one shade darker. Finding that block doesn't walk the whole block every frame: with the caret on screen the walk stops at the first and last lines that can be painted, and with it off screen the block is walked once and remembered (`guides.last`) until the text, the indent width or the caret's guide column changes.
- Bracket colorization by depth (`Style.Brackets`, supplied only in the VS Code style, with the three Light+ / Dark+ colors; ged's diff gets it in the VS Code style too): the bracket depth at the start of each line is cached together with the tokenizer state (`depths` / `stateAt`), and `walkBrackets` skips brackets inside strings and comments.
- Whitespace rendering (`Style.Whitespace`) follows the setting.

### Find and replace

`find.go`:

- The find bar is drawn by the caller through `Style.FindBar` (`gedFindBar`); ged handles matching, jumping to the previous / next match, and replacing one / all. Case-insensitive matching uses ASCII folding.
- When the selection is within one line, isn't all whitespace and is no longer than `occurMax` (200 bytes), identical text elsewhere (case-sensitive) gets a background highlight (VS Code's selection highlight).

### Gutter and line marks

`marks.go` (drawing) and `ui/gedfile.go` (data), for the single-pane editor:

- The change bars to the right of the line numbers are `Style.Changes` (`edChanges` from `EdMod.DocHunks`: green for added, blue for modified, and for deleted a red triangle at the top of the next line, `ged/marks.go`).
- When there are changes, clicking that line's number triggers `Style.GutterClick` → `EdMod.TogglePeek`; the card is in
  `ui/peek.go` (`peekTop` computes its top from `CharBox`); see the section on editor change bars and the peek card in
  [staging.md](staging.md).
- Diagnostics (`Doc.Diagnostics`, set by `SyncProblems`) are drawn as `Style.Squiggles` squiggles; inline blame (`app.BlameOf(d).Inlay`) is the faint end-of-line text of `Style.Notes`.

### Keys, chords and the context menu

- In single-pane mode, ged first passes keys, text and presses to `Style.Keys` (`docKeys`: Tab for snippet placeholders, ⇧⌥F and the ⌥ character that comes along with it) before handling them itself.
- Chords (like ⌘K ⌘0) are recognized by ged's `keymap.lookup` from the keymap (the first key returns `chordPending`; single-pane editor only). Those starting with ⌘K are taken first by the menu's "Run Git Command…". A pending chord is dropped (`keymap.cancel`) by a press, typed or composed text, or the editor losing the keyboard, so the next key means itself; the wheel doesn't drop it.
- The context menu is mygo's, filled by `edWire.menu` (tests use `shownMenu` / `chooseMenu`) and follows VS Code's
  editor context menu down to the Command Palette: Go to Definition, Find References; Change All Occurrences, Format
  Document; Cut, Copy, Paste; Command Palette…. As in VS Code, split, local history, Finder and Copy Path are in the
  tab's context menu (`tabMenu`), while save, lint and blame are in the menu bar and Command Palette.
- The editor's own commands (Go to Definition, Change All Occurrences) aren't in the menu bar registry; their keys are looked up by `edBindingOf` in the keymap's edited bindings (`EdMod.EditorBindings()`) and then `text.DefaultBindings()` (single keystrokes only, no chords).
  When a command has several keys, the one shown in VS Code's menu is picked from `edMenuKeys` (Change All Occurrences is ⌘F2, `TestEdMenuKeys`).
- `menu.go` reports which line and column was clicked (`ContextMenu().Spot`, or `KeySpot` when the menu is opened from the keyboard) and whether editing is possible and there is a selection; the menu itself is drawn by the caller. The diff's is `gedMenu` (see [staging.md](staging.md)).

## Search and replace

### Search

`internal/search` only does the search computation. Candidates come from `git ls-files` (or the list the file tree has already loaded), minus `files.exclude` and the include / exclude globs; there is one worker per CPU. Literal / whole word / regex and case sensitivity are all handled by one `Matcher`.

- By default, binaries and files over `MaxFileSize` 2 MB are skipped; checking "Also search files over 2 MB" raises the limit to `MaxBigFileSize` 32 MB, and checking "Also search ignored files (.gitignore)" adds ignored files (`Query.Big` / `Ignored`).
- At most `MaxMatches` 5000 matches; "Load 5000 more" raises it, up to `MaxLimit` 50,000.
- Non-UTF-8 files have their encoding detected with `textenc.Sniff` and are decoded to text before searching, so
  positions are positions in the editor buffer (`Match.Enc`).
- Multi-line literal terms are converted to regular expressions, with line breaks written as `\r?\n`. `Match.Len` extends only to the end of the line, `Match.Span` is the length of the whole match, and `CR` / `BufLen` convert byte positions in CRLF files to buffer positions.
- In files with CRLF line endings a regular expression runs on a copy with `\n` line endings (`lfText`), and positions are mapped back, so it matches exactly what it would in the editor: `.` and `(.*)` don't take the `\r` (a replace would leave a bare `\n`), and `$` matches before it. Only an expression that needs a `\r` itself (`\r\n`, to find CRLF files) runs on the original text.
- Many matches on one long line (minified code, one-line JSON) stay linear: counting lines resumes where the previous match left off, and the end of the line for each match's preview comes from a one-entry cache (`lineEnds`) shared by the matches on that line, both when searching and when `Plan` checks the matches before replacing.
- Regular expressions use Go's RE2 first; if that fails to compile and the pattern uses backreferences or lookaround, `regexp2` takes over (`advanced.go`), with a 2-second limit per match (`advTimeout`). Files that time out are treated as skipped and flagged in the results (`Result.TimedOut`).
- A regular expression takes at most twice the limit of matches from a file at once (`.` has two million in 2 MB). When too many of those are rejected (inside a word with Whole Word on, or empty matches), the file is scanned again one match at a time (`ReplaceAllFunc`), so later matches aren't silently missed. `regexp2` always goes one match at a time (`FindNextMatch`).
- Running a regular expression over every file of a large workspace takes many seconds, so `Compile` reads from the syntax tree the ASCII text every match must contain (`required`, `requiredAdvanced`), and files that lack any of it are passed over without running the expression.

App side (`app/search.go`): searching starts 150 ms after typing stops, and a new search cancels the previous one; results are grouped by file. The memory of the candidate list and the file contents read goes back to the system once the window is quiet (`app/memtrim.go`, see [app.md](app.md)).

- Recent searches: `SearchHistory` (up to 20 entries, including toggles and globs), browsed with ↑↓ in the box.
- Scope: right-click a folder and choose "Search Only in This Folder" (`SearchScope`, `Root.Sub`).
- Dismissing: click × in the results to remove one match or a whole file (`DismissMatch` / `DismissFile`); dismissed items are skipped when replacing.
- Following: when a file in the results changes, after `FollowDelay` 300 ms only those files are reread and searched again (`app/searchfollow.go`), without redoing the whole search.
- ⇧⏎ turns the search box into a multi-line one.
- Search editor (`app/searchdoc.go`): opens the results as a read-only text tab with context lines; Return jumps to a match.

### Replace

`Matcher.Plan` (`internal/search`) first verifies that every match is still in place (the file may have just changed),
then computes the edits; `$1` in regex replacements is expanded by `Expand`. A regular expression is checked at the match's position with the character before it still in view (`matchAt`), since `^`, `\b` and `\B` depend on it.

`ReplaceMatches` in `app/replace.go`:

- Open files have their buffer modified (undoable) and, if they had no unsaved changes, saved like ⌘S does (`diskWrite`, so local history keeps the previous copy); files that aren't open are written straight to disk and covered by "Undo last replace" below, not by local history. A file that is a symbolic link on disk (`lstat`) is skipped with an error naming it, whether or not it is open in a tab (an open one would have its target rewritten on the next save): writing would change the link's target, possibly outside the workspace, while the confirmation and the Git panel only show the link. Undo likewise skips a file that is no longer a regular file.
- Files that aren't open are read, replaced, encoded and written in one background job (`replaceOnDisk` under `core.Go(wsScope)`), so thousands of files don't freeze the window; open files are still edited on the main thread first. The job gets only values taken on the main thread (the compiled matcher, the replacement text, the size limit, the file's dismissed matches) and returns the results; `finishReplace` then splices, records the undo and reports on the main thread, as for a synchronous replace. While it runs (`SearchState.replaceRun`) Replace and "Undo last replace" are disabled, and it is listed by `WritesRunning`, so quitting or switching workspaces waits for it (it isn't cancelled: a half-written replace couldn't be undone) and `writesStopped` continues once it is done. Closing the window cancels the scope: files not reached yet are left alone.
- After replacing, the search isn't redone wholesale: only the replaced files are rematched in memory against their new contents and spliced into the results (`splice`), with dismissed items moved along (`moveDismissed`).
- Replace operations are logged in the Output panel.

Replace preview (`app/replacepreview.go`): opens a diff-style tab with the original on the left and the replaced content on the right. If a file changes again while the preview is open, the preview is flagged as out of date and can be regenerated.

"Undo last replace" (`app/replaceundo.go`, the command "Undo Last Replace or Refactor…") handles only files written directly to disk. It also covers a language server's refactor that wrote files to disk ([lsp.md](lsp.md#refactor-preview)): whichever of the two came last is the one undone, and the link in the search summary then reads "Undo last refactor".

- The pre-replace contents are recorded (at most `MaxUndoReplace` 20 MB per replace; beyond that, that replace can't be undone), and undo restores only files that haven't changed again since the replace.
- Only the most recent operation is recorded, and it isn't persisted; open files are undone with the editor's ⌘Z.

## Local history

`internal/history` only does storage: `Store{Dir, Now}`, one directory per file at `<state folder>/history/<first 12 hex digits of the path's sha256>/`, containing `index.json` plus content files (named by the millisecond timestamp `T`). Each entry has a `Why`: Save, On disk before save, Before restore, Renamed from, or Refactor (a file a language server's refactor wrote to disk, or wrote back on undo).

- A new "Save" entry less than `MergeWindow` 10 seconds after the previous one replaces it, so auto save doesn't produce piles of entries.
- Files over `MaxSnapshot` 256 KB aren't recorded; each file has at most `MaxEntries` 50 entries, and the total is capped at `MaxTotal` 200 MB.
- `Prune(days)` deletes expired entries (30 days by default, `historyDays`) and, when over the total cap, deletes oldest first; it runs in the background `PruneDelay` 30 seconds after startup, and again whenever more than an eighth of the cap has been recorded since (`Store.Due`, checked after each save in `recordLocal`), so a window left open for days stays near the cap. `noLocalHistory` turns the whole thing off.
- The `Store` mutex guards one file's directory at a time: `Prune`, `All` / `Deleted` and a folder `Move`, which walk the whole store (there is no global index), take it once per directory, so a save on the main thread waits for at most one directory, never for the whole walk. Entries recorded or moved while a prune is walking are left to the next prune. `ContentPath` returns `fs.ErrNotExist` for an entry whose content is gone (pruned or deleted after the list was read).

`app/localhist.go` decides when to record:

- All file writes go through `diskWrite` (save, save all, save after formatting, auto save, convert to UTF-8 and replacing in an open file all use it).
- Writing and recording is one step, `HistMod.recorded`, which refactors and undoing them use too. Before writing, if the copy on disk hasn't been recorded yet, an "On disk before save" entry is recorded first (on the first save, or when another program has changed the file); after a successful write, the written copy is recorded.
- Files in the state folder, under `.git`, images, and files hidden by `files.exclude` aren't recorded (`keepsHistory`).
- Renames and moves inside the app carry the history along (`localMoved` → `Store.Move`). The move runs in the background (a folder move walks the whole store), in the order the renames happened (`Store.Mover` hands out moves that each wait for the previous one: renaming `a/` to `b/` and then `b/x` to `b/y` needs the first move done before the second can find `b/x`). The path-mode history panel and local history compare tabs switch to the new path at once; a compare tab's left side (the content file, which moves with the history) is switched and reloaded when the move is done. Side-by-side Markdown previews follow their source tab's new path (`sidePreviewsMoved`).

In the right panel's file history, local history entries and commits are interleaved by time (`Hist.Local`). Clicking an entry opens a compare tab (`OpenLocalCompare`, with that entry on the left and the current file on the right; `docs.Doc.Snapshot` records which entry it is; an entry pruned since the list was read says so in a toast and the list is reread, and a prune rereads the lists of the window that ran it), from which it can be restored (`RestoreSnapshot`, which first records a "Before restore" entry). Accidentally deleted files can be recovered with "Restore File from Local History…" (`>restore ` in the Command Palette) (`RestoreDeleted`). The list of deleted files (`history.Store.Deleted`: every `index.json` parsed, every path `Lstat`ed) is read once per palette session in the background (`HistMod.deletedFiles`, a `core.GoLatest`); keystrokes only fuzzy-match that list, and opening or closing the palette forgets it.

Restoring never overwrites what it can't keep: `keepBeforeRestore` records the copy on disk first, and if that fails the restore stops. A copy over `MaxSnapshot` can't be recorded, so both restores first ask with a red confirmation that says it won't be recoverable (`restoreWarning`), and the toast no longer claims it was kept; a file that grew past the limit between the question and the click stops the restore.

## Per-tab view state

`docs` holds no widget state and imports neither `ged`, `gmd` nor mygo's `ui`. State that only the UI reads is hung on
the tab as an attachment (`docs/ext.go`): a module has one key, a `docs.ExtKey[T]` value (keys with the same type and
`Name` are the same key, so no package variable is needed); `docs.Ext(d, key)` returns its value on that tab, creating
a zero value on first use, and `docs.ExtIf` returns it only if it exists. It is dropped with the tab. A key with
`Path: true` is stamped with the path it was built for and rebuilt after the tab's path changes (a rename, including one
made through a mirror sharing the document), because what it holds depends on the file's directory.

- ui's `edView` (`ui/edview.go`, `edViewOf(d)`): the ged used for a Diff and for the single-pane editor and their sync
  bookkeeping. Switching away from a tab takes its elements down; the ged stays here, so scroll position, folds and the
  find bar are there when the tab comes back.
- ui's `tabView` (`ui/tabview.go`, `viewOf(d)`): the image view's zoom and scroll, decoded bitmaps (see
  [Decoded images](#decoded-images)), the SVG preview's parse (`svgParsed`, keyed by buffer and version), and when the
  tab was last shown.
- ui's `outlineState` (`ui/outline.go`: the Outline page's expansion and selection) and `mdView` (`ui/mdpreview.go`: the
  Markdown preview).
- app's per-tab module state: blame (`BlameOf`: shown, result, error, loading, the inline blame `Inlay`), formatting
  (`FormatOf`: running, warned), linting (`lintOf`: the buffer and version last linted), snippets (`SnippetsOf`: the
  active session and offer) and the completion list and hover / signature tip (`PopupsOf`: `Compl`, `Tip`).

`app` reaches the views only through interfaces in `docs`: `Finder` (find bar), `EditorView` (visible lines, scrolling,
editor commands) and `DiffView` (hunks, current hunk, go to hunk / line).

Only the current tab of each group has elements. Of the hidden ones, the `warmTabs` (6) shown most recently keep what
can be computed again (shaped text, the minimap, decoded bitmaps, the laid-out preview); `trimBackgroundTabs` drops it
for the rest, which get it back when shown.

### Decoded images

Images are kept as bytes in `docs.Image`, checked by `image.DecodeConfig` when read and decoded by the UI the first time
they are drawn (`bitmapOf` in `ui/bitmaps.go`). A file whose header is fine but whose data is corrupt shows the decode
error in the view, and one whose header claims more than `docs.MaxImagePixels` (50 megapixels) isn't decoded at all and
shows that limit instead.

A decoded pixel takes 4 bytes, so a 48-megapixel photo is 195 MB. Images above 8 megapixels therefore keep only a copy
scaled to the window in screen pixels (`bitmap.small`, about 16 MB), unless scaling saves less than 30%:

- The canvas works with `picture`, which carries the size of the original next to the bitmap to draw, so zoom, scrolling
  and the status bar don't depend on which of the two is shown.
- `watchDetail` compares what the canvas needs (zoom × display scale × UI zoom) with the scaled copy. When it is too
  coarse, `sharpen` decodes in the background: the original (`bitmap.full`) when zoomed in, a larger copy when the window
  grew while fitting. The scaled copy is drawn until then.
- The original is dropped `fullKeep` (5 s) after it stops being needed, and at once when the tab is hidden.
- `trimPictures` keeps at most `hiddenBytes` (48 MiB) of bitmaps in all hidden tabs together, most recently shown first.
- JPEG and lossy WebP go through `docs.ShrinkPhoto`, which averages the decoder's YCbCr planes directly. mygo's
  `DecodeBitmapScaled` converts the whole photo to RGBA first: 285 MB of allocations instead of 90 for 48 megapixels,
  which matters because the peak often stays in the footprint (see
  [mygo-pitfalls.md](../mygo-pitfalls.md#memory-and-performance)).

