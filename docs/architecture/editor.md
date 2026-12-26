# Editor, search and local history

[← Architecture overview](../architecture.md)

Open documents and tabs, editor groups, formatting, navigation, cross-repository search and replace, and local history. Grove's own editor widget (`internal/ged`) has its own page, [ged.md](ged.md).

## Editor

Documents, tabs, editor groups and the features around the editor (formatting, linting, outline, navigation, completion, hover…) are Grove's own (`internal/docs`, `internal/app`, `internal/ui`).

Every tab that shows text is drawn by Grove's own editor widget, `internal/ged` (see [ged.md](ged.md)):

- Text tabs use its single-pane editor (`ged.NewEditor`, `gedFile` in `ui/gedfile.go`): files of any length (including
  read-only large files via `Style.ReadOnly`), history versions, the settings document, search editors (`Style.LineMarks`,
  `Style.Definition`), terminal output text, hex view (`Style.NoGutter`) and files with the blame column open.
- Diff tabs, compare tabs and replace / refactor previews use its Diff (`ged.NewDiff`, `gedDiff` in `ui/gedview.go`);
  see [staging.md](staging.md#the-diff-view).

A `docs.Doc` holds a `text.Buffer` and Grove's headless edit model (`docs/model.go`), accessed through `docs/editing.go`
(`Caret`, `Selections`, `Select`, `Insert`, `GoTo`, `Exec`, `ReadOnly`, `SetDiagnostics`, `SetEditorOptions`, …). All
`app`, `ui` and `docs` code reaches mygo's editor data types exclusively through `internal/text` (see
[ged.md](ged.md#the-text-seam-internaltext)).

### Documents and tabs

A `docs.Doc` represents one open document. Its `Kind` is one of: file, history version (read-only), diff, interactive rebase, replace preview, refactor preview ([lsp.md](lsp.md#refactor-preview)), search editor, file compare, terminal in the editor area, settings document, terminal output text, or side-by-side Markdown preview (`MDPreview`, see [markdown.md](markdown.md)); there are also two display modes, image and hex. Files, history versions, diffs and terminals are saved in the session; the other kinds live only in memory (`Kind.InMemory`).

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
- ⇧⌘T reopens closed tabs; ‹ › go back and forward (`Back` / `Forward`, ⌃- / ⌃⇧-), and jumping to another line in the same file counts as a step, as does going to a heading in a Markdown preview (a step remembers whether the preview was shown and what was at its top).
- Go to Last Edit Location (`nav.lastEdit`, `app/lastedit.go`; no default key) returns to where the user last changed something, in a file or in an editable diff, and counts as a step for ‹. `noteEdit` compares each shown tab's buffer with the previous beat's. A change counts only when the tab has the keyboard and the caret is at the change, so formatting on save, Replace All and a reload don't. The place moves with later edits (`Snapshot.Since`) and with renames; closing the tab keeps only the position, and the command opens the file again. It isn't saved in state.json.
- Switching tabs in the current group (`app/tabswitch.go`):
  - ⇧⌘[ / ⇧⌘] and ⌥⌘← / ⌥⌘→ walk the tab strip in order, wrapping around at the ends (`StepTab`).
  - ⌃Tab / ⌃⇧Tab walk in most-recently-used order (`StepTabByUse`), using the `EditorState.mru` recorded in `visit` (memory only, not saved to state.json). While ⌃ is held they only move a mark in a list (`tabPick`, drawn by `ui/tabpick.go` after 120 ms); the tab opens when the modifiers are let go (`TakeTabPick`), so the ones passed over don't count as used. The list holds the tabs themselves and follows them every beat (`syncTabPick`): closed ones leave it, and it is dropped when another group or another tab takes over while ⌃ is down. ⌃Esc or a press elsewhere drops it too. Run from the menu or ⌘P, with nothing held, they switch at once.
  - When the keyboard is in a terminal, these keys go to the terminal tabs first (`term.prevTab` and friends come first in the registry). In a terminal in the editor area they walk the editor tabs next to it (`StepTermTab`).
  - The keyboard goes along. Clicking a tab gives it the keyboard (`SelectIn`), and when the keyboard is in a group whose content is swapped (another tab, a closed tab, preview or source) the new content gets it (`keepKeyboard` in `ui/tabs.go`); a Diff takes it as well, so `J` / `K` go on; content that has no use for it (images, previews, files that can't be opened) leaves it on the group's card, so the next file switched to takes it from there. A switch made while the keyboard is elsewhere, such as in the file tree, doesn't move it.
- When a file changes on disk: unmodified tabs simply reload; modified tabs are flagged as conflicting, and the user chooses whether to keep their version or reload. A reload runs in the background (`readDoc`); if the buffer was edited after the read started (typing while a large file or slow disk is read), the result is dropped instead of replacing the text and the undo history, and the conflict bar shows when the file on disk differs from what the tab last read.
- The check for that (`syncFile`) also runs in the background, so Grove may save the file between the look at the disk and the result reaching the main thread. What it saw is then older than the save, not someone else's change. Both `syncFile` and `readDoc` remember the mtime and size the tab had when they started and ignore what they saw if the tab's have moved on since; every save refreshes the repository (`refreshSaved`), which checks again (`TestSyncAfterSave`).
- Files outside every repository have no watcher: they are checked the same way when the window comes back to the front and on ⌘R (`syncOutside`).
- Saving over a file another program changed asks first (`EdMod.askOverwrite`, a red confirmation), whether or not the conflict bar is showing: `Doc.NeedsOverwrite` compares the file's mtime with the one last read or written, and only "Keep Mine" (`KeepMine`) and confirming the overwrite take the new mtime. With Format on save the check runs again when the formatter is done, so a change made meanwhile isn't overwritten either. ⌘S, Save All (⌥⌘S, `SaveEach`), Save All in the quit dialog (`SaveAll`) and Save in the close-tab prompt (`saveAndRemove`) all go through it; cancelling stops there (the quit or the close too). Auto save skips such files, and files that are gone from disk (moved to the Trash, removed by a checkout): only ⌘S creates those again, with their folder if that is gone too (`Doc.remakeDir`, only inside a repository that still exists).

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
- `Gen` tells whether a result still belongs to the current version: if `Gen` has changed (the file was reloaded), the result and base are discarded, and during a reload the slot keeps the old base in the meantime. The `fresh` parameter of `readDoc` is a separate matter: when true, a new buffer is built in the background instead of `Reset`-ing the old one on the main thread. A reload that isn't `fresh` still gets a new buffer once the text `Reset` into the old one adds up to more than `resetMax` (8 MB, `docs.setText`): mygo keeps every text a buffer was `Reset` to in its change log, so a tab on a file that keeps changing on disk would otherwise hold up to 256 copies of it.
- For newly opened file / history version / diff tabs (`Loading`), the main thread waits (`docLoad.waitQuick`) for up to `Process.QuickLoad` (40 ms): when the background read finishes, `hand` passes the "put in place" step over an unbuffered channel to the main thread, which applies it synchronously (so the editor area doesn't go blank for a frame when the preview tab switches files, issue #50). A read that finishes before the main thread has got to `waitQuick` waits for it there; only once the main thread has given up (`left` is closed) does the step go through `a.W.Update`.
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
- Otherwise one of GB18030, Big5, Shift-JIS and EUC-KR is picked (`pickCJK`, thresholds tuned against the samples in `textenc_test.go`); if none fits, the encoding is unknown and the file is treated as read-only UTF-8.

Legacy encodings (GB18030, Big5, Shift-JIS, EUC-KR, EUC-JP, Windows-1252, ISO-8859-1) are editable only if encoding the text back reproduces the original byte for byte (`Writable`; otherwise the file is marked `Lossy`). Saving writes in the original encoding, asking first if some characters can't be encoded. A manual "Reopen with Another Encoding" (`ReopenWithEncoding`) that fails to decode marks the file `Broken` and read-only; the chosen encoding is recorded in the session as `Tab.Enc`. "Convert to UTF-8…" (`ConvertUTF8`) switches the encoding so the next save writes UTF-8; it saves right away and, like every save, goes through `askOverwrite` first when another program changed the file.

Diffs decode both sides too (`diffSides` in `docs/docio.go`, called by `ApplyDiff`): each side is detected on its own, and when both are legacy encodings but detection disagrees (a short old side can look like something else), the old side is decoded again with the new side's encoding if that decodes cleanly. The diff model is built from the decoded text; `Doc.Raw` keeps the original bytes, which is what line and hunk staging builds patches from. A re-read whose decoded sides equal the model's buffers (`bufIs`) keeps the model, so the view, folds and selection survive a refresh.

Line endings in the buffer are always `\n`; on write they are converted back to CRLF if that's what the file had. The status bar can change the line endings of the whole file (`Doc.SetEOL`).

### Saving

Tidying before save (`docs/tidy.go`, two settings toggles `TrimTrailing` / `FinalNewline`): trailing whitespace is removed and a final newline added, as a single undo step. The caret's line is left alone, and in Markdown a line ending in exactly two spaces (a hard line break) is kept.

Auto save has three modes: Off, When the window loses focus (`blur`), and After 1 second of inactivity (`delay`). Every save of an open file goes through `HistMod.diskWrite`, which is also where local history is recorded (see [Local history](#local-history)).

Writes that replace a user's file go through `files.WriteAtomic` (`files/atomic.go`): the bytes go to a temporary file in the same folder (`.<name>.<random>`), which is synced (`F_FULLFSYNC` on macOS, a few milliseconds) and renamed over the original, so a full disk, an I/O error, a crash or a power cut leaves either the old content or the new, never an empty or half-written file. A symbolic link is resolved first and its target replaced; the temporary file is given the original's permission bits, group and extended attributes (`copyXattrs`: Finder tags, quarantine) before the rename. A rename installs a new inode, so the cases where that would change something else are still written in place with `os.WriteFile`: a file that doesn't exist yet, anything that isn't a regular file, a read-only file (the write reports the permission error), a file with other hard links (the other names would keep the old content), a file owned by another user (the replacement would be owned by us), a folder where the temporary file can't be created, and a file whose mode, group or attributes can't be copied. The last two aren't written in place when the reason was a full disk, an exceeded quota or an I/O error (`inPlace`): that would empty the file first and then most likely fail too. What a replacement doesn't keep: the creation date, ACLs, and anything that holds the old inode (a single-file bind mount, a per-file kqueue watch). `Doc.write` (⌘S, auto save, Convert to UTF-8) and restoring from local history use `WriteAtomic`; the writers that touch many files at once (Replace All, its undo, language server workspace edits) use `WriteAtomicNoSync`, which renames the same way without waiting for the sync (safe against a full disk, I/O errors and crashes, not against a power cut).

### Formatting and linting

Both formatting and linting call external commands; there are no built-in tools. The one exception is a language whose formatter is set to `lsp`, which asks its language server instead (below). Commands run in a login shell (the `Shell` setting or `$SHELL`, with `-lc`) so that Homebrew-installed tools are on PATH. The working directory is the repository root, or for files outside a repository, the file's folder. On timeout the whole process group is killed.

**Formatting** (`app/langclient/format.go`): ⇧⌥F, the context menu, or on save (`FormatOnSave`).

- The buffer's UTF-8 text is piped to the command's stdin, stdout is read and compared with the original line by line (`docs.LineEdits`, with each change narrowed down to the characters that actually differ), and only the changed parts are applied, as one undoable operation that preserves the caret, folds and scroll position.
- If the text changes again while the command is running, the result is not applied.
- Default commands are in `DefaultFormatters` (keyed by the `Name` of the buffer's `text.Language`); `Settings.Formatters` can override them, and `"-"` turns one off. `{file}` is replaced with the quoted absolute path.
- `"lsp"` (`FormatLSP`) sends `textDocument/formatting` to the language's server instead of running a command (`app/langclient/lspformat.go`, see [lsp.md](lsp.md#formatting-with-lsp)). There is no fallback to a command: when the server is off, not ready, can't format or times out, nothing is formatted and the reason is shown; Format on save still saves.

**Linting** (`app/problems/problems.go`, UI in `ui/problems.go`): on save ("Lint on save" on the Format & Lint page of Settings, off by default) or manually with "Lint Current File".

- Default commands are in `DefaultLinters` (go vet, tsc, eslint, ruff, cargo check, shellcheck); `LinterOf` checks `Linters` in Settings first. There are two placeholders, `{file}` / `{dir}`, and `Process.LintTimeout` is 60 seconds.
- Linters read the file on disk, so the buffer version is recorded at the moment of saving (`snapOf`).
- A lint of a file in a repository runs in that repository's scope (removing it cancels the run); one of a file outside
  every repository runs in the workspace's (`wsScope`), so switching workspaces cancels it and its result never lands
  in the next workspace's problem list.
- `shellrun.Run` keeps at most `maxOut` bytes of stdout (`MaxLintOutput` 8 MB for linters; twice the text plus 1 MB for formatters, where a cut-off result fails instead of being applied) and `MaxStderr` 1 MB of stderr, reading and dropping the rest so the command still finishes with its own exit code. Each Output panel entry keeps at most `maxLogText` 64 KB.
- Output is parsed as `path:line:col: message` (`ParseProblems`, stdout and stderr separately, at most `MaxLintProblems` 5000 per run) and set as the document's diagnostics (`SyncProblems` → `Doc.SetDiagnostics`, stamped with the text the check ran on, one anchor per problem source so a language server's publish doesn't move a check's rows; later edits move them, see [ged.md](ged.md#syncing-with-docsdocs-edit-model)). ged's editor takes them from `Doc.Diagnostics()` and draws squiggles (`edSquiggles`), also listing them in the hover.
- The "Problems" tab of the bottom panel lists results from all repositories (sorted by repository, file, line), and the status bar shows the error and warning counts, each with its icon and only when there are any (`problemStatus`).
- When the watcher reports changed files in a repository, check-command rows for files under the changed directories are stat'ed in the background and the rows of files that no longer exist (deleted, renamed, gone after a checkout) are dropped (`FilesChanged`): a `{file}` linter never runs on that file again. Language servers' rows are left to the server.

### Outline and sticky scroll

`internal/outline`:

- Markdown recognizes headings (front matter at the top is skipped, by the rule the preview uses: `mdprep.FrontMatterLines`); Go uses `go/parser`; JS / TS read tokens (`js.go`: classes and their methods, interfaces, types, enums, functions and arrow functions, so comments and templates declare nothing); Python / Rust / Shell / YAML use per-line regular expressions; C / C++ / Java / Kotlin / Swift / C# use brace nesting (`brace.go`).
- `Parse` → `Build` flattens into a `Tree`; `At(line)` finds the symbol at the caret, and `Symbol.End` is the line where it ends. A Go declaration whose closing `}` or `)` is missing (a brace typed and not closed yet) ends at the end of the file: `go/parser` reports its end one past it.
- Files over `MaxBytes` 1 MB aren't parsed, and there are at most `MaxSymbols` 2000 entries. The ancestors in a `Flat.Path` ("parent › child") take at most about 1 KB (`maxPrefix`): beyond that the outermost ones are dropped ("… › parent › child") and a single over-long name keeps its beginning, so a tree nested 2000 deep or 2000 headings under a 300 KB one costs megabytes, not a gigabyte.
- The sidebar's outline mode is in `ui/outline.go`.
- With a ready language server that gives document symbols, the outline (and so the Outline view, ⇧⌘O and sticky scroll) comes from the server instead (`Doc.SetServerOutline`, see [lsp.md](lsp.md#outline-and-workspace-symbols)); the parsed outline is used before its first answer, after an error and when it stops. ⌘T (`#`) appends the server's workspace symbols after the index's.

Sticky scroll overlays, at the top of the editor, the first line of each not-yet-ended symbol that contains the topmost visible lines, up to `stickyMax` (`ged/sticky.go`) 5 lines (`Tree.Sticky` decides which). The `NoStickyScroll` setting turns it off (`stickyOn` in `ui/gedfile.go`).

- `gedFile` passes the result of `Doc.StickyOutline` through `Tree.Sticky` to `ged.Style.Sticky`, and ged draws it itself (see [ged.md](ged.md#rendering-scrolling-and-wrapping)).
- For files over `StickyQuick` 256 KB, or whose last parse took more than `StickySlow` 1 ms, the old outline is used while typing and recomputed only after a `StickyPause` of 500 ms, to avoid dropping frames while typing. A diff's sticky scroll does the same per side through `Doc.DiffStickyOutline` (the new side changes while editing in place). The sidebar's Outline page (`ui/outline.go`) reads the outline through the same `StickyOutline`, so an open Outline page doesn't reparse on every keystroke either.

### Navigation and the Command Palette

The ⌘P palette (`app/palette.go`) picks a mode by prefix. It opens over the search box in the title bar (`paletteAt` in
`ui/palette.go`; below the title bar when the window is so narrow that it would touch the window buttons), and what it has to
say is under the list, so rows don't move when a note comes or goes.

| Input | Contents |
|---|---|
| Empty | Recently opened files that still exist, without the current one |
| Text | Files in all repositories, repositories and commands in one list (`app/palettemix.go`) |
| `name@symbol` | Symbols in a given file (`app/palettesym.go`) |
| `name:line[:col]` | A given file, opened at that line |
| `@` | Symbols in the current file |
| `#` | Workspace symbols (`app/langclient/symindex.go`) |
| `>` | Commands and settings; alone, the five commands last run come first |
| `>git ` | Run a git command |
| `>term ` / `>snip ` | Open a new terminal with a given terminal profile; insert a snippet |
| `>restore ` | Restore a deleted file from local history |
| `!` | Tasks |
| `:line` | Go to line |
| `?` | All of the above, one row each: how to type it, what it finds, its shortcut |

The table `finders()` in `app/palettefind.go` has a row for each of them: the prefix, the command that opens it, the two
texts of the `?` list, the function that lists, and what else that list follows (a value: a different one lists again). A new
way to search is one more row there. `finderOf` reads it to say which one the input uses (the
longest prefix wins, `>git ` before `>`), and `PaletteKey` to let the shortcuts of these commands work while the palette is
open: the window's shortcuts are blocked by the overlay then, so the input asks `PaletteKey` first. Pressing the shortcut of
the way already in use moves the selection down one row instead.

What is typed is read by `paletteQuery` (`app/palettequery.go`) without changing the text in the box: full-width prefixes
from a Chinese input method count as `:`, `>`, `@`, `#`, `!` and `?`; a pasted line of a compiler or grep loses the message
after `file:line:col`; an absolute path, `~/`, `./`, `../` or `file://` is looked up on disk and opens that file, also
outside the workspace.

Without a prefix (`mixItems`), files are matched by `fuzzy.Pattern` on `repository/path`, or on the path alone with a single
repository. Words may come in any order and each has to match. As soon as one file has the letters in one piece or at the
starts of words, files that merely contain them in order are left out; they are listed only when there is nothing better, and
the same goes for commands after `>`. Of equally good files the current repository's come first. Commands, repositories and
settings go through the stricter `fuzzy.Words`: every word typed has to be found, in any order, in pieces that each start a
word, so letters that merely occur somewhere in a name don't drag commands into a file search. Both languages' names count,
and so does the menu group (`git push`); a name found in the other language is written out next to the one shown
(`PaletteItem.Alt`), or nobody could tell why the row is there. A query with a slash or of one letter finds no commands, and
`name:line` finds files only. The list is up to 7 files that match well, up to 2 repositories, 3 commands and 2 settings,
then the remaining files, so every kind is on the first screen of 12 rows. When the query is exactly a repository's name,
files that match only by their folder come after it. Commands that can't run now sink below those that can, unless the query
is exactly their name: then the row is there to say why. With one repository there are no repository rows. When nothing at
all matches, one row searches all files for the text.

Settings come from the Settings window's own rows (`Window.OnListSettings`; `app` doesn't know them), with their page and
present value. Return turns the Settings window to that row and never changes it.

What Return does by default differs by kind. Typing a name and pressing Return is how files are opened, so when the first
row is a command with `Command.Writes` set (it changes files, a repository, a remote, or stops or clears something), no
row is selected and Return does nothing until ↓ is pressed. The same goes for a repository or command that is first only
because a file list is still loading. After `>` the first command is selected as usual. `TestCommandWrites` makes every
new Git, file, terminal, repository, app and language server command say which kind it is.

While a line (`:line`) or a symbol of the current file (`@`) is selected, the editor shows it: it scrolls there and marks the
line (`app/palettepeek.go` → `docs.Doc.Peek` → `ged/peek.go`), below the part the palette covers where the file is long
enough. The caret, the selection, folds and Back / Forward don't change until Return; Esc or another way to search scrolls
back. With `@` alone nothing moves until the selection does, because the symbol selected then is the one the caret is in.

When the list is rebuilt while the text stays the same (a file list finished loading), a row the user moved to stays
selected (`relist`); otherwise the first row is.

The workspace symbol index is built on first use: a few background workers read and parse files and hand results back to the main thread in batches; the build belongs to the workspace (`wsScope`), so switching workspace or closing the window stops the workers after the file in hand. After that, directories reported by the watcher are marked dirty, and the next use re-stats only dirty ones and reparses only files whose version changed. Open files use the tab's outline (unsaved edits count). The index isn't kept resident or saved to disk; there is one per window, capped at 200,000 symbols (`Process.MaxIndexSymbols`). At the cap no new files are added (the workers stop reading them), but files already in the index are still updated when they change, so the total can go slightly over; once deleted files or a removed repository bring it under 90% of the cap, every repository is compared again and the files left out are added.

### Editor groups

`app/groups.go`. The main area can be split horizontally or vertically into several groups, nested, each with its own tab strip. The split tree is `EdNode` (a leaf is a group; otherwise it's two halves, side by side or stacked, plus a ratio), saved in the session's `layout`.

#### Tab strip

- The tab strip (`tabStrip` in `ui/tabstrip.go`) and the bottom panel's terminal tabs (`ui/bottom.go`) share
  `scrollStrip` (`ui/strip.go`): horizontal scrolling, with its own 2 pt thin bar along the bottom edge while the
  pointer is over the strip. On a side that has more tabs, the last `stripFade` points fade into the strip (`edgeFade`).
- While the tabs of a group don't fit, an "All Tabs" button after them lists the group (`allTabs`).
- Scroll positions are ui view state, one per group / repository (`wsOf(win, wsp).group(g).strip` /
  `wsOf(win, wsp).repo(r).strip`, dropped when the group or repository goes away); when the current tab changes it is
  scrolled into view, with `stripFade` of the next tab beside it, so it is never in the part that fades.
- Each tab is a `panelTab` (`ui/widgets.go`): full-bleed tiles of equal height `headerHeight`, no rounded corners, a `lineColor` on the right; the current tab covers the line under the tab strip with the color of the editor, and has a 1 px line on top: `activeLine` in the focused group, gray (`offInk`) in the others. The first tab sits flush with the left edge of its group.
- A tab says a file's name (`Doc.Title`) and, muted after it, what kind of view it is when it isn't the file itself (`Doc.Note`:
  Unstaged, a commit's hash, Preview…). Where there is one line of plain text (tooltips, menus, accessibility labels,
  confirmations) it is `Doc.FullTitle`.

#### The current group and other groups

The editors module's state is one struct, `Workspace.Editor` (`EditorState` in `app/tabs.go`): the focused group's tabs `Docs` / `Sel`, the split tree `Ed` (`Editors()`), the focused group `Grp` (`FocusedGroup()`), recently closed tabs for ⇧⌘T, the ‹ › history, the most-recently-used order, the open peek card `Peek` (`app/peek.go`) and the "After 1 second of inactivity" auto-save timers (`app/autosave.go`). Because the focused group's tabs are always `a.Ws.Editor.Docs` / `a.Ws.Editor.Sel`, code dealing with "the current tab" doesn't need to care about groups. Other groups keep their tabs to themselves (`Group`), and switching groups swaps the two (`swapTo`). Use `AllDocs()` to iterate over every tab.

#### Splitting and dragging

- A tab lives in only one group at a time: dragging a tab, ⌘\ (split right) and ⌥⌘\ (split down) all move the current tab over (`SplitEditor`).
- When dragging a tab, dropping it in the middle of a group moves it into that group; dropping within 1/4 of an edge splits off a new group on that side (`DropSide` / `DropRect`). A group smaller than twice the minimum size (160×120) can't be split.
- When the last tab leaves a group, the group collapses (`collapse`) and its neighbors fill the space.

#### Mirror tabs

To view the same file in two groups at once, use a mirror tab (`app/mirror.go`, ⌃⌘\): the tabs share one `docs.Document` (path, buffer, diff base, disk state, encoding / language / indentation, and caches derived from the text such as the outline and conflict blocks), while the caret, scrolling, folds and find state live on each `docs.Doc`. Reading from disk, saving, switching encodings and the like change the shared document, so every mirror sees them at once. `Doc.ApplyFile` gets the other copies too: after a read they take a jump they recorded while it was loading, and when it swaps the buffer every copy's caret stays on its line. Opening a file always finds the original (`Copy` is 0).

#### Maximized bottom panel and Zen Mode

Maximize Bottom Panel (`app/bottommax.go`, ⇧⌘J): `Workspace.BottomMax`, per window and memory-only. When
`BottomMaxed()`, `center` in `ui/view.go` leaves out the main area or the drag handle beside the bottom panel, and the
bottom panel takes over that space with `Grow(1)`; the saved sizes in the window layout (`Window.Lay.BottomH` / `TermW`)
stay unchanged. It is restored when the bottom panel is closed (`ToggleArea` / `ToggleProblems`), when entering Zen
Mode, and when switching to or opening an editor tab (`showEditor` in `SelectDoc` / `FocusGroup` / `MoveDocTo`).

Zen Mode (`app/zen.go`, ⌃⌘Z): all three panels close and the editor groups are centered. It is per window and not persisted; when saving state.json, the panel state from before entering is written. Press Esc twice to exit.

#### Start page

When an editor group has no tabs, the start page is drawn (`ui/startpage.go`):

- Contents, top to bottom: the workspace name and `reposSummary`; "Start", six commands with their shortcuts
  (`startCommands`: names, shortcuts and whether they can run come from the registry, and the Bottom Panel row goes away
  while that panel is open); recently opened files (`Shared.Recent`, process-wide) that are still in the workspace
  (`RepoOfPath`), at most 8; and changed files, up to 5 per repository, where clicking runs `OpenDiff`. The last two are left
  out when empty. With a single repository, changed files have no repository header and no indent,
  and recent files don't say which repository they are in.
- Rows are `ButtonBase`s whose focus is bound to one signal (`startView.focus`); the page's `OnShortcut` moves through
  them with ↑↓ by setting it (`startView.step`). A row's key is its whole `startItem`: what identifies the row, not what
  it shows (the same file can be both staged and unstaged, so names can repeat). Status letters, counts and shortcuts are
  read while drawing, so a refresh doesn't rebuild the row that has the keyboard.

### Go to definition, completion, hover, find references

Language features live in `internal/app/langclient`. When a language server is enabled for the file (off by default: six
built-in servers — `gopls`, `typescript-language-server`, `clangd`, `rust-analyzer`, `ty`, `ruff` — plus custom servers),
Go to Definition, hover, completion and Find References ask the server first, Signature Help (`⇧⌘Space`), Rename Symbol
(`F2`) and Code Actions (`⌘.`) come from the server, and diagnostics go to the Problems panel; see [lsp.md](lsp.md).
Whenever no server is enabled, ready or finds a result, navigation, hover, completion and references fall back to the
name-based paths below (`ui/gedfile.go` wires `Style.Definition`, `Style.Hover`, `Style.Changed` and `edPopups`):

- **Go to Definition** (`app/langclient/definition.go`): `identAt` extracts the identifier and optional `pkg.` qualifier
  and looks up declarations in open tabs' `Doc.Outline()` and the workspace symbol index (`symindex.go`), narrowing by
  qualifier, same file and same directory (`narrowDefs`). One match jumps directly (`OpenAt`, recorded in `‹ ›` history);
  multiple matches open the Command Palette at `#name`. Pending requests while files or the index are loading wait in
  `defWait` and complete only if tab, version and caret are unchanged.
- **Completion** (`app/langclient/wordcomplete.go`, `lspcomplete.go`): combines snippets (`snippetCompletions`) and
  words (`wordItems`: ±128 KB around the caret using `LastOutline()` for kinds, open tabs of the same language family
  cached in `State.words`, and already-built repo symbol index), prefix matches before subsequence matches, capped at
  `wordMaxItems`. `NoWordComplete` disables automatic popup on typing (`⌃Space` still works; prose files like Markdown
  are `⌃Space`-only). `CompleteTick` (`BeginFrame`) updates or closes the list (`app.PopupsOf(d).Compl`, drawn by
  `ui/edpopup.go`) as typing continues; with a ready server, server items merge ahead of snippets and words within 800 ms.
  The list shows at most `edCompletionRows` (10) rows and scrolls only when the selection leaves them. `complFilter`
  (`ui/edcompl.go`) sorts what matches into four tiers and keeps the given order inside each: same start with the same
  case, same start, a later word that starts so (`wordStarts`: camel case and underscores), the letters in order. The words
  added after a server's items (`Completions.Extra`) never reach the first tier, so they don't overtake it. A new letter
  goes back to the first item; a new batch for the same text (the server answered) keeps the item that was picked.
- **Hover** (`app/langclient/hover.go`, `ui/hover.go`): triggered after 500 ms rest (`Style.Hover`), combining
  name-based declarations (`declText` up to 6 lines + `commentAbove` or Python docstring, reading unopened files ≤ 1 MB
  around the line with `hoverRead` caching) and diagnostics at that position. `NoHoverDef` hides declarations while
  keeping diagnostics. With a ready server, the card updates in place when the server replies; `lspsync.go` asks it for the
  definition as well (`LSPPlaceTimeout`, 300 ms) and `placeHover` fills in the position, or keeps the one found by name.
  The card is at most half as high as the editor (`hoverRect`): the documentation scrolls (`tipScroll`) and the declaration
  and position stay. It goes to the side of the name with more room. From top to bottom it has the problems, the
  declaration, the documentation and the position, with a line between them.
- **Documentation and declarations** look the same in hover, next to completions and in Signature Help (`ui/doccard.go`).
  `langclient.DocText` says whether a text is Markdown: `docText` draws that with `gmd` (no images; links go through
  `MarkdownLink`, so only the schemes a preview opens) and anything else as plain text. `declText` colors a declaration
  with the document's language, or the one the server's code fence names. `CompletionInfo.Decl` puts a completion's name and
  type together the way the language writes them. The card next to the list (`complCard`) is left out when the row already
  says all of it; while the server is asked for the selected item, a card that is open stays, no lower than it was.
- **Find References** (`app/langclient/references.go`, `⇧F12`) lists what it finds in the sidebar's Search page (see
  [below](#references-and-implementations-in-the-search-page)). Without a server answer it runs a whole-word,
  case-sensitive search scoped to the language family's extensions (`referenceGlobs`, unrestricted for extensionless
  files / dotfiles), and the page says "searched by name".
- **Rename Symbol (`F2`) and Code Actions (`⌘.`)**: language-server-only; a box under the name and a menu at the caret
  (see [below](#rename-and-code-actions-at-the-caret)), the edits are in [lsp.md](lsp.md#write-operations). Without
  one, the key says which server it needs, with a button that enables it (see [lsp.md](lsp.md#when-no-server-can-answer)).

### Rename and code actions at the caret

`EditBox` (`app/langclient/editbox.go`) is the one thing a workspace has open next to the caret for Rename Symbol or Code
Actions; opening another drops it together with the request it was waiting for. It goes through up to two states, drawn by
`ui/edbox.go` in the editor's popup layer:

- **Waiting** for the server: nothing for 200 ms (`editBoxSlow`), then a spinner with what it waits for. The keyboard stays in
  the editor; `Esc`, moving the caret or typing stops waiting.
- **Rename**: a field in the editor's font under the name (`RenameAsk`), its text lined up with the name, which stays
  visible. `RenameAsk.Note` is the line under it: what Return does, why this name can't work (checked as you type, never
  sent), or the server's reason after it refused. While the edits are on their way the field is read-only and the line says so.
- **Code Actions**: a menu (`ActionAsk`), one group after the other. It doesn't take the keyboard: the editor passes it the
  keys (`boxKeys`), so typing filters it (fuzzy, the text shows in its first row) while the caret stays where it is.
  Disabled actions show the server's reason on the right and are skipped by `↑` / `↓`.

Both sit under the line, or above it when there is more room, and never cover it (`besideLine`). They close when the
keyboard goes elsewhere or the tab changes (`EditBoxTick`); a file that changed under an open box is noticed on Return.

### Other

- The status bar's language, indentation, line endings and encoding are all clickable (`app/docstatus.go`); a changed
  language or indentation applies only to that file and is recorded in the session. The indentation width also sets how
  many columns a tab takes in the editor (`Style.Tab` from `MDMod.IndentOf`, the same number the status bar shows as
  "Tab 8"). Unless the file or the settings fix it, indentation is what the file uses: `text.IndentIn` looks at the
  first 2,001 lines (tabs or spaces, and the most common step inwards, so aligned continuation lines and ` * ` in block
  comments don't count) and falls back to the language's convention, then 4 spaces. The editor (`indentUnit`), the
  status bar, LSP formatting and snippets all go through it, so they can't disagree; `IndentOf` remembers the answer per
  buffer version. The items for the current tab are `docBar` (`ui/statusdoc.go`): `notes` come and go (blame column,
  formatting, snippet, half a chord, conflicts, unsaved / read-only) and are drawn left of the language server, `facts`
  (caret position, language, indentation, line endings, encoding; for a diff the change, the counts and the sides) are
  drawn right of it, so typing doesn't move them. A click on the caret position runs `edit.goToLine`. A terminal tab has
  no items. The status bar fits its width (`statusFitFor`, from the bar's width after UI zoom): the window is at
  least 960 pt wide, but at 150% and up there is no room for every item, and what doesn't fit would be pushed past the
  right edge, unsaved state and zoom (the rightmost) first. Under 760 pt (`statusCompact`) it leaves out the caret
  line's blame, indentation, line endings and encoding; under 520 pt (`statusTight`) also the language and blame
  items, writes the caret position as `line:col` (with the full text as its label), and the language server item keeps
  only its spinner / error dot. A tab says things about itself in the status bar, never in a footer of its own: a diff
  (`docItems.diff`) has the change the caret is at, the added and deleted lines and the two sides compared there, and
  "read-only" with the reason (`app.DiffLocked`) only when its new side can't be edited; a picture (images, SVG previews)
  has its size, and the zoom is in the toolbar above it only.
- Snippets (`internal/snippets`): built-in ones plus those in the state folder; Tab expands, Tab / ⇧Tab move between
  placeholders. `langclient.Mod.Snippets` never touches the disk on the main thread (completion asks on every keystroke, the
  Settings page on every beat): the first use has only the built-in ones while the folder is read in the background, and
  after that a background check at most once a second notices changed files, reloads them and swaps the new set in;
  `SnippetDirExists` is what that check last saw. Only the Settings page's Reload reads synchronously. A placeholder
  nested in its own default (`${1:${1:y}}`) is not a separate range of that stop, and a session whose ranges overlap or
  run backwards ends instead of syncing (`Session.Sync` cuts the text in range order). Placeholders nest up to 100 deep
  (`maxNest`); a deeper `${n:` is plain text, because the parser recurses and a stack overflow ends the process.
- Images: preview, and image diff against HEAD. Markdown and SVG toggle between source and preview with ⇧⌘V (`TogglePreview`; Markdown keeps its place both ways, see [markdown.md](markdown.md#the-preview-and-its-source)); `ToggleHex` in `app/image.go` toggles the hex view, and files can also be opened in the default app.
- Diffs come Side by side or Unified, and with the whole file or only the lines around changes (`unified` / `fullDiff` in the window layout). Until you pick a layout with `⌃⌘L` or the button on the tab bar, the width decides: side by side, or unified where a column would be narrower than 50 characters (`workspace.DiffAuto`, `ged.LayoutAuto`). Your pick wins at any width; picking what the width would have given goes back to letting it decide (`EdMod.ToggleLayout`). Diffs can also Ignore Leading/Trailing Whitespace (`diffTrim`).
- What the lines of a Diff don't show is said in a bar above them (`area.unseenBar`): `ApplyDiff` records a rename, file modes, line endings, encodings and the newline at the end from the bytes it read (`docs/unseen.go`), and `Doc.Unseen` puts them in a sentence, with "Show Whitespace Changes" when ignored whitespace is the only difference. Bytes on disk count, not what is being typed, so the bar doesn't come and go while you edit. With both sides empty there is a page instead (`Doc.DiffEmpty`).
- Two different things (two files, the sides of a conflict, two commits, a commit and a worktree) have their names above their sides, with the line between them following the Diff's (`area.namesBar` in `ui/diffnames.go`, `ged.Diff.LeftWidth`); for one file's old and new side the status bar says it (`comparedOf`), and never both. Titles of commits come from `CommitTitle`, read when their Diff is opened.
- Comparing two files on disk, or a file with the clipboard: `app/filecompare.go` (first "Mark as Compare Base", then "Compare with <file>").
- Code colors: `fullCodeTheme` in `ui/codetheme.go`, a `ged.Theme` handed to ged through its `Style` (see [Appearance](look.md#layout-scrollbars-lists-and-code-colors)).

#### Caret

- After the caret moves via the keyboard, ged keeps min(5 lines, 1/5 of the view height) above and below it (`revealCaret`, like VS Code's `cursorSurroundingLines`); clicks, the scroll wheel and a caret placed from outside scroll only as far as needed.
- When the caret rests on an identifier (no selection, a single caret, no other carets) for `ged.OccurRest` (250 ms), other occurrences of the same name (whole word, case-sensitive) get the `Occurrence` background (`occurs.tick` / `identAt` in `ged/occur.go`); typing or moving to another word clears them at once, moving to another occurrence of the same word keeps them. Only painted lines are searched, so large files cost nothing extra. Search editors and the hex view set `Style.NoWordOccur`. With a selection, other occurrences of the selected text are marked instead (`occurs.pick`).
- The caret doesn't blink. A blinking caret schedules a frame every 500 ms while the editor has the keyboard, and mygo only releases the window-sized frame memory after 2 seconds without a new frame, so blinking would cost an extra one or two hundred MB and steady CPU.

## Editor widget and text seam

Grove's `internal/text` seam (wrapping mygo's buffer and editor data types) and `internal/ged` widget (used by both
single-pane text tabs and Diff tabs, including edit-model sync, multi-caret editing, folding, minimap, sticky scroll,
wrapping, find/replace and context menus) are documented in [ged.md](ged.md). Editor context menus (`edWire.menu`)
follow VS Code's ordering (Go to Definition, Find References; Change All Occurrences, Format Document; Cut, Copy, Paste;
Command Palette…), looking up displayed shortcuts from `EdMod.EditorBindings()` and `text.DefaultBindings()`
(`edMenuKeys`).

## Search and replace

### References and implementations in the Search page

`app/places.go` keeps the references or implementations being shown as a second `SearchState` next to the user's own
search (`SearchPages`). `SearchMod` works on either: `a.Search()` is the user's search, `.Places()` the found places and
`.Shown()` whichever of them the page shows, which is what `F4`, the marks in open files and the page's buttons act on. So
rows, dismissing, folding and opening in the editor are the same for both, while the query, results, scope and recent
searches of the user's own search stay as they are. **Back to Search**, `⇧⌘F` or a new search close the found places.

- `langclient` asks and says what it is doing through its `Places` interface, with one `*PlacesAsk` per question: calls about
  another question than the one shown are dropped. `FindingPlaces` opens the page before the answer is there,
  `ShowPlaces` fills it, `FindByName` searches instead, `PlacesStale` says that a file changed while waiting.
- `resolvePlaces` (`langclient/places.go`) turns the server's locations into search matches in the background: the text of
  open files comes from their buffers, other files are read once. The file the question came from is first, then its
  repository. Files outside the workspace have no repository (`Match.Repo` is empty) and open read-only.
- `MarkDecls` marks the rows that are the definition: the server's own answer to "where is this defined", or the symbol
  index when the places were searched by name. It comes a little later and never holds up the list.
- The list gets the keyboard only if the caret is still where the question was asked, and starts at that place.
- A list that came from a server isn't searched again when files change; **Find Again** in the row of tabs asks again.

### Search

`internal/search` only does the search computation. Candidates come from `git ls-files` (or the list the file tree has already loaded), minus `files.exclude` and the include / exclude globs (`Query.Filter`, through a `globs.Finder` that remembers for each directory whether it matches, so a rule like `**/node_modules/**` isn't tried against every level of every file); there is one worker per CPU. Literal / whole word / regex and case sensitivity are all handled by one `Matcher`.

- By default, binaries and files over `MaxFileSize` 2 MB are skipped; checking "Also search files over 2 MB" raises the limit to `MaxBigFileSize` 32 MB, and checking "Also search ignored files (.gitignore)" adds ignored files (`Query.Big` / `Ignored`).
- At most `MaxMatches` 5000 matches; "Load 5000 more" raises it, up to `MaxLimit` 50,000.
- `⇧⌘F` / `⇧⌘H` start from the text selected in the editor when it is on one line (`ShowSearch`), escaped with
  `regexp.QuoteMeta` while Regular expression is on: what was selected is text to find, not an expression. A selection that
  is one of the results (`hitAt`) leaves the term alone, and with it the results and what was dismissed.
- Non-UTF-8 files have their encoding detected with `textenc.Sniff` and are decoded to text before searching, so
  positions are positions in the editor buffer (`Match.Enc`).
- Multi-line literal terms are converted to regular expressions, with line breaks written as `\r?\n`. `Match.Len` extends only to the end of the line, `Match.Span` is the length of the whole match, and `CR` / `BufLen` convert byte positions in CRLF files to buffer positions.
- In files with CRLF line endings a regular expression runs on a copy with `\n` line endings (`lfText`), and positions are mapped back, so it matches exactly what it would in the editor: `.` and `(.*)` don't take the `\r` (a replace would leave a bare `\n`), and `$` matches before it. Only an expression that needs a `\r` itself (`\r\n`, to find CRLF files) runs on the original text.
- Many matches on one long line (minified code, one-line JSON) stay linear: counting lines resumes where the previous match left off, and the end of the line for each match's preview comes from a one-entry cache (`lineEnds`) shared by the matches on that line, both when searching and when `Plan` checks the matches before replacing.
- Regular expressions use Go's RE2 first; if that fails to compile and the pattern uses backreferences or lookaround, `regexp2` takes over (`advanced.go`), with a 2-second limit per match (`advTimeout`). Files that time out are treated as skipped and flagged in the results (`Result.TimedOut`).
- An RE2 expression has a limit too, 2 seconds per file (`reTimeout`), reported the same way. One match is linear, but an expression like `x[\s\S]*y|x` scans to the end of the file for every match: matches × file size, 50 seconds for 256 KB of `x`, and Go's `regexp` can't be stopped inside `FindAll`.
- A regular expression takes the first 8 matches of a file at once (`FindAllIndex`; most files have fewer, and nothing else happens). A file with more is walked one match at a time (`eachRE`: `ReplaceAllFunc`, left through a `panic` in its callback when enough matches are collected or the time is up), so the positions of the two million matches `.` has in 2 MB are never held at once, and matches rejected later (inside a word with Whole Word on, empty ones) don't hide the ones after them. The walk doesn't start over: it resumes at a line start between two of the matches already found (`resumeAt`), where `^`, `\b` and `\B` see what they would see mid-file; an expression with `\A` starts from the top. `regexp2` always goes one match at a time (`FindNextMatch`).
- Whole Word with a regular expression means that some way of matching at a position ends at the end of a word, not only the one the expression prefers: `id|ids` on `ids` prefers `id`, and `words` then asks `matchAt` (whose expressions require the end of a word after the match) for the other one. For `regexp2` the word boundaries are part of the compiled expression.
- Running a regular expression over every file of a large workspace takes many seconds, so `Compile` reads from the syntax tree the ASCII text every match must contain (`required`, `requiredAdvanced`), and files that lack any of it are passed over without running the expression.

App side (`app/search.go`): searching starts 150 ms after typing stops, and a new search cancels the previous one; results are grouped by file. The memory of the candidate list and the file contents read goes back to the system once the window is quiet (`app/memtrim.go`, see [app.md](app.md)).

- Recent searches: `SearchHistory` (up to 20 entries, including toggles and globs), browsed with ↑↓ in the box. The find bar of an editor or a diff has its own (`FindHistory`).
- Rows: a file, then one row per line with matches (`SearchRow`, `LineHits`), however many the line has. What a row does (open, replace, dismiss) it does for its whole line. The selection is a `SearchKey` (file, line, column) rather than an index, so it stays on its row when results above it come and go.
- Conditions: files to include and exclude, ignored files, large files and the scope show as pills while their row is folded (`Limits`), and × drops one (`DropLimit`).
- Scope: right-click a folder and choose "Search Here" (`SearchScope`, `Root.Sub`).
- Errors: `search.RegexpError` says what is wrong with an expression in the UI's language (`regexpWhy`), without the flags Grove puts in front of it.
- Dismissing: click × in the results to remove a line or a whole file (`DismissLine` / `DismissFile`); dismissed items are skipped when replacing. Each dismissal has a number (`dismissed` maps a match to it), so ⌘Z in the list (`UndoDismiss`) puts back the last one, and "Restore" all of them. They are stored by line and column, so when a file's matches are searched again (following, "Search again", undoing a replace) `carryDismissed` lines the old matches up with the new ones by their previews and moves the dismissals along; otherwise a line added above would leave the dismissal on a different match.
- Following: when a file in the results changes, after `FollowDelay` 300 ms only those files are reread and searched again (`app/searchfollow.go`), without redoing the whole search. Changes that arrive while a search is running are looked at once it is done, since the search may have read the file before it changed.
- ⇧⏎ turns the search box into a multi-line one.
- Search editor (`app/searchdoc.go`): opens the results as a read-only text tab with context lines (as many as were chosen last, `searchLines` in state.json); Return jumps to a match.
- Results in open files (`app/searchhits.go`): `Found` gives the matches in a tab while the sidebar shows the Search page, and the ged widget paints them and puts them in the middle lane of the overview ruler (`Style.Found`; the find bar's own matches take their place while it searches). Results carry the lines and columns of the file on disk, so `syncHits`, an attachment of the tab, keeps the buffer's version that was last equal to the disk, places the matches there and moves them along the edits since (`Snapshot.Since`). A match that has been typed into isn't marked, and is again after an undo.
- `F4` / `⇧F4` (`StepResult`): the next or previous match counted from the caret, then across files, wrapping around at the ends. A tab that isn't in the results counts from the list's selection instead, and a file that is still loading from the last step. The list's selection follows.

### Replace

`Matcher.Plan` (`internal/search`) first verifies that every match is still in place (the file may have just changed),
then computes the edits; `$1` in regex replacements is expanded by `Expand`. A regular expression is checked at the match's position with the character before it still in view (`matchAt`), since `^`, `\b` and `\B` depend on it.
Line breaks in the replacement (`\n`, `\r\n`) take the file's line ending (`textenc.LineEnding`: the one most of its
lines have, which the status bar shows), so a CRLF file stays CRLF and a file that breaks lines with a lone `\r` gets
`\r`; where most lines end in `\n` (and in a buffer) the replacement goes in as typed. In an open tab the buffer gives a
new break the ending of the line it splits; the two are the same in any file whose lines end alike and can differ in a
file with mixed endings. Whether the file has any `\r\n` still decides how a match's length is checked (`Span` on disk,
`BufLen` in a buffer).

"Preserve Case" (`Matcher.KeepCase`, `text.KeepCase`) gives each replacement the case of what it replaces: all capitals, or a capital first letter, also part by part when both sides have the same number of parts. One setting, `keepCase` in state.json, serves the Search page and the find bar.

`ReplaceMatches` in `app/replace.go`:

- Open files have their buffer modified (undoable) and, if they had no unsaved changes, saved like ⌘S does (`diskWrite`, so local history keeps the previous copy); files that aren't open are written straight to disk, recorded in local history before and after (`history.WhyReplace`, only up to its size limit) and covered by "Undo last replace" below. A file that is a symbolic link on disk (`lstat`) is skipped with an error naming it, whether or not it is open in a tab (an open one would have its target rewritten on the next save): writing would change the link's target, possibly outside the workspace, while the confirmation and the Git panel only show the link. Undo likewise skips a file that is no longer a regular file.
- Files that aren't open are read, replaced, encoded and written in one background job (`replaceOnDisk` under `core.Go(wsScope)`), so thousands of files don't freeze the window; open files are still edited on the main thread first. The job gets only values taken on the main thread (the compiled matcher, the replacement text, the size limit, the file's dismissed matches) and returns the results; `finishReplace` then splices, records the undo and reports on the main thread, as for a synchronous replace. While it runs (`SearchState.replaceRun`) Replace and "Undo last replace" are disabled, and it is listed by `WritesRunning`, so quitting or switching workspaces asks first: "Stop and Quit" / "Stop and Switch" stops it after the file in hand (`CancelReplace`), and `writesStopped` continues from there. Closing the window cancels the scope. Either way, files not reached yet are left alone.
- After replacing, the search isn't redone wholesale: only the replaced files are rematched in memory against their new contents and spliced into the results (`splice`), with dismissed items moved along (`moveDismissed`).
- Replace operations are logged in the Output panel. The toast says "Replacing…" and turns into the result (`About(replaceTopic)`).
- What was replaced in this search is kept per file (`app/replacechanged.go`): once no results are left, the list shows those files instead, and a click opens the diff. A new term clears the list; undoing a replace takes its part out of it.

Replace preview (`app/replacepreview.go`): a diff-style tab with the original on the left and the replaced content on the right, one per window (`showPreview` turns the open one to the next file). `SyncPreview` runs before it is drawn and fills it again when the results or the replacement have changed since. `PreviewStep` goes to the previous or next file that has something to replace, and so does replacing from the preview.

"Undo last replace" (`app/replaceundo.go`, the command "Undo Last Replace or Refactor…") handles only files written directly to disk. It also covers a language server's refactor that wrote files to disk ([lsp.md](lsp.md#refactor-preview)): both go on one stack, the last one is undone first, and the link in the search summary reads "Undo last refactor" when that is what it would undo.

- The contents before are kept, at most `MaxUndoReplace` 20 MB for the whole stack: the oldest go first, and an operation larger than that by itself can't be undone. Undo restores only files that haven't changed again since.
- The "Undo" on the toast acts at once, and only while its replace is still the last one (`undoIfLast`); the command and the link ask first.
- The stack isn't persisted; open files are undone with the editor's ⌘Z.

## `.editorconfig`

`internal/editorconfig` reads the files (from the file's folder up to one with `root = true`; the nearest file and the last matching section win) and
turns them into `Rules`; `app/editorconfig.go` applies them. The rules are read in the background together with the file (`docLoad.file`) and
again after every read of the repository (`syncRules`), and hang on the tab as an attachment. Files outside the repositories pick up a changed
`.editorconfig` when they are opened again.

- Indentation: the status bar's choice for the file, then `.editorconfig`, then the setting (`ReposMod.DocIndent`). With only `indent_style` or
  only `indent_size` given, the other half is what the file uses. `tab_width` is how wide a tab is drawn.
- On save (`TidyDoc`): `trim_trailing_whitespace` and `insert_final_newline` replace the two settings, with the same exceptions (the caret's line,
  Markdown's two spaces), and `end_of_line` (`lf`, `crlf`) converts the lines that differ. Opening a file or changing `.editorconfig` never
  changes a file.
- Not read: `charset`, `end_of_line = cr`, `max_line_length` and keys other editors added.

## Unsaved changes

Quitting, closing a window and switching workspaces don't ask about unsaved files: the text is kept and is back in its tab, still
unsaved, the next time the workspace opens. The same copies bring it back after a crash. `internal/backup` stores them (one file per
workspace and path under `<state folder>/backup/`, mode 0600: a header line in JSON, then the text with its own line endings);
`app/hotexit.go` decides when.

- `hotTick` runs on every beat and compares what should have a copy (modified, editable files) with what has one. A file is
  written in the background `HotDelay` 1 second after the last edit, and at the latest every 5 seconds while typing goes on.
  A copy that is no longer needed, because the file was saved, undone, renamed or closed without saving, is deleted by the
  same comparison, so a new way to save or discard needs no code here.
- `hotKeep` writes what is missing synchronously before leaving and returns what can't be kept; only that is asked about: the
  setting is off (`noKeepUnsaved`), the write failed, the settings document, a file another window with no workspace already keeps, and everything when
  there is no way back (one of several windows without a workspace, or switching away from one).
- `docLoad.file` reads the copy together with the file and `hotRestore` puts it in as one edit, so `⌘Z` leads back to what is on
  disk. If the file on disk isn't the version the edits were made on, the conflict bar shows and saving asks. A deleted file
  opens with the unsaved text and `⌘S` creates it again. Copies without a tab in the session (a crash before the session was saved,
  an edit made in a diff) get one (`hotOrphans`).
- The user's file is never touched, and a window deletes only copies it wrote or restored itself. Copies of a workspace that is
  never opened again stay.

## Local history

`internal/history` only does storage: `Store{Dir, Now}`, one directory per file at `<state folder>/history/<first 12 hex digits of the path's sha256>/`, containing `index.json` plus content files (named by the millisecond timestamp `T`). Each entry has a `Why`: Save, On disk before save, Before restore, Renamed from, Refactor (a file a language server's refactor wrote to disk, or wrote back on undo), or Replace (the same for replacing across files).

- A new "Save" entry less than `MergeWindow` 10 seconds after the previous one replaces it, so auto save doesn't produce piles of entries.
- Files over `MaxSnapshot` 256 KB aren't recorded; each file has at most `MaxEntries` 50 entries, and the total is capped at `MaxTotal` 200 MB. Over 50, the oldest entries go (`trim`), except the newest content: "Renamed from" markers count as entries but hold no content, so 50 renames since the last save would otherwise cut the only copy, and the markers, left pointing at nothing, with it. The oldest marker goes in its place.
- `Prune(days)` deletes expired entries (30 days by default, `historyDays`) and, when over the total cap, deletes oldest first; it runs in the background `PruneDelay` 30 seconds after startup, and again whenever more than an eighth of the cap has been recorded since (`Store.Due`, checked after each save in `recordLocal`), so a window left open for days stays near the cap. `noLocalHistory` turns the whole thing off.
- The `Store` mutex guards one file's directory at a time: `Prune`, `All` / `Deleted` and a folder `Move`, which walk the whole store (there is no global index), take it once per directory, so a save on the main thread waits for at most one directory, never for the whole walk. Entries recorded or moved while a prune is walking are left to the next prune. `ContentPath` returns `fs.ErrNotExist` for an entry whose content is gone (pruned or deleted after the list was read).
- `Rename` moves the directory to the new path's key first and rewrites its `index.json` second. A process that exits in between (quitting while a folder's history is still being moved in the background: 4 of the 5 ms each file takes are in that gap) leaves a directory whose index still names the old path. `Store.load` tells it from a key collision by that path's key, which isn't the directory's name, and reads the index as one without a path, which belongs to whichever path asks for that key: the entries show under the new path, and the next record, delete or rename writes the new path into the index. Until then `All` / `Deleted` leave the directory out (it can't be reached through the path in its index). Only an index whose path does hash to the directory is another file's (`ErrKeyCollision`).

`app/localhist.go` decides when to record:

- Every save of an open file goes through `diskWrite` (save, save all, save after formatting, auto save, convert to UTF-8 and replacing in an open file all use it).
- Writing and recording is one step, `HistMod.recorded`, which refactors and undoing them use too; a replace writes in the background and records with `recordWrite` there. Before writing, if the copy on disk hasn't been recorded yet, an "On disk before save" entry is recorded first (on the first save, or when another program has changed the file); after a successful write, the written copy is recorded.
- Files in the state folder, under `.git`, images, and files hidden by `files.exclude` aren't recorded (`keepsHistory`).
- Renames and moves inside the app carry the history along (`localMoved` → `Store.Move`). The move runs in the background (a folder move walks the whole store), in the order the renames happened (`Store.Mover` hands out moves that each wait for the previous one: renaming `a/` to `b/` and then `b/x` to `b/y` needs the first move done before the second can find `b/x`). The path-mode history panel and local history compare tabs switch to the new path at once; a compare tab's left side (the content file, which moves with the history) is switched and reloaded when the move is done. Side-by-side Markdown previews follow their source tab's new path (`sidePreviewsMoved`).

In the right panel's file history, local history entries and commits are interleaved by time (`Hist.Local`), under the same
dates. An entry is one row like a commit (`localRow` in `ui/localhist.go`): a clock where the commit has its dot, why it was
kept, and always its time, because the titles are all alike; size and age are in its tip. A file outside the repositories has
the same rows without commits (`localPathView`), and its last row says how many there are and for how long they are kept. A new
save puts a row on top, and the selection stays on the entry it was on. Clicking an entry opens a compare tab (`OpenLocalCompare`, with that entry on the left and the current file on the right; `docs.Doc.Snapshot` records which entry it is; an entry pruned since the list was read says so in a toast and the list is reread, and a prune rereads the lists of the window that ran it), from which it can be restored (`RestoreSnapshot`, which first records a "Before restore" entry). Accidentally deleted files can be recovered with "Restore File from Local History…" (`>restore ` in the Command Palette) (`RestoreDeleted`). The list of deleted files (`history.Store.Deleted`: every `index.json` parsed, every path `Lstat`ed) is read once per palette session in the background (`HistMod.deletedFiles`, a `core.GoLatest`); keystrokes only fuzzy-match that list, and opening or closing the palette forgets it.

Restoring never overwrites what it can't keep: `keepBeforeRestore` records the copy on disk first, and if that fails the restore stops. A copy over `MaxSnapshot` can't be recorded, so both restores first ask with a red confirmation that says it won't be recoverable (`restoreWarning`), and the toast doesn't claim it was kept; a file that grew past the limit between the question and the click stops the restore.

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
- ui's `tabView` (`ui/tabview.go`, `viewOf(d)`): the image view's zoom and scroll, decoded bitmaps (see [Decoded
  images](#decoded-images)), the SVG preview's parse (`svgParsed`, redone when the source text changes), and when the
  tab was last shown.
- ui's `outlineState` (`ui/outline.go`: the Outline page's expansion and selection) and `mdView` (`ui/mdpreview.go`: the
  Markdown preview).
- app's per-tab module state: blame (`BlameOf`: shown, result, error, loading, the inline blame `Inlay`), formatting
  (`FormatOf`: running, warned), linting (`lintOf`: the buffer and version last linted), snippets (`SnippetsOf`: the
  active session and offer) and the completion list and hover / signature tip (`PopupsOf`: `Compl`, `Tip`).

`app` reaches the views only through interfaces in `docs`: `Finder` (find bar), `EditorView` (visible lines, scrolling,
editor commands) and `DiffView` (hunks, current hunk, go to hunk / line).

Only the current tab of each group has elements. The `warmTabs` (6) shown most recently, the visible ones included, keep
what can be computed again (shaped text, the minimap, decoded bitmaps, the laid-out preview); `trimBackgroundTabs` drops
it for the rest, which get it back when shown.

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
  [pitfalls.md](../pitfalls.md#memory-and-performance)).

