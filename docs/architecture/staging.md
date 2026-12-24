# Diff and staging

[← Architecture overview](../architecture.md) · [Git](git.md) · [Editor and diff widget](ged.md)

Staging, unstaging and discarding hunks and lines, patch assembly, Diff tab navigation and seamless in-place editing,
and the editor's change bar and peek card. For `internal/ged` and `internal/linediff` internals (alignment, folding,
word highlighting, rendering, wrapping, editing and context menus), see [ged.md](ged.md).

## The Diff view

- Diff tabs, file compare tabs and replace / refactor previews are drawn by Grove's `internal/ged` (`gedDiff` in
  `ui/gedview.go`, see [ged.md](ged.md)): Side by side, Unified and editing in place.
- The headless model is `docs.DiffModel` (`docs/diffmodel.go`, on `Doc.DiffModel`: both sides' buffers, `Unified`,
  `Trim`, `Editable`, `HunkActions`, `LineSelection` and `SelectedLines`), paired with `hunkActions`, `linesBar` and the
  staging logic in `app/hunks.go` / `app/lines.go`. `gedDiff` attaches the live `ged.Diff` as a `docs.DiffView`
  (`gedDiffView` in `diffSync`) so `Hunks` / `CurrentHunk` / `GoToHunk` follow what is drawn; before the first draw (or
  in headless `app` tests), `DiffModel` aligns both sides itself with `internal/linediff` using the same `Trim` setting.
  The `*ged.Diff` itself lives in ui's `edView` attachment, never on `Doc`.

## Staging, unstaging and discarding

### The three commands (`app/changeops.go`)

`diff.stageLines` (`⌘K ⌥⌘S`), `diff.unstageLines` (`⌘K ⌘N`) and `diff.discardLines` (`⌘K ⌘R`) act on the selected
lines, else on the current hunk, else, when the Diff has no hunks to choose from (untracked, added, deleted and binary
files, images, submodules), on the whole file. `changeTarget` makes that choice once for the keys, the menu bar, the Command Palette,
the context menu and the buttons; `ChangeWhy` says why nothing can be done ("These changes are already staged"), which is
also what the user is told when pressing the key.

- They are `text.Command`s (`StageChange`, `UnstageChange`, `DiscardChange`), so they are bound, rebound and shown like the
  editor's own commands, and `ged` finds the second key of the chord. `text.ForDiff` keeps them out of the single-pane editor,
  and the editor's chords out of a Diff.
- A Diff without a `ged` view (an image, a binary file, a change that is gone) has the keyboard on the group's card:
  `Doc.CardKey` looks keys up in the same `text.Keymap`.
- **Success is silent**: what changed is on screen. `quietDone` drops the message of an operation started in a Diff, failures are
  reported as usual, and discarding in an editable Diff keeps its "Discarded" with "Undo".

### Staying in place

After staging a hunk the next one is current (`HunkNav.AtLine`), scrolled into view only when it doesn't show
(`ShowHunkAfter` → `HunkNav.Show`). After the last one the tab stays, and its Diff is replaced by a page (`diffGone` in
`ui/difftab.go`): `GoneWhy` says what became of the change (staged, unstaged, deleted, or just no longer there, read from
the current status, so a commit in a terminal changes the sentence) and a button leads on.

- `stepOrder` gives a place in the list to a change that has left it (repository, group, path), so `J`, `⌥J` and the button
  go to the file that came after it, not to the top of the list.
- `AfterGone` names that file. At the end of the list it offers the file before, but only in the same repository and the same
  group: going back to other work isn't "next".

### Hunks (`app/hunks.go`)

Each hunk in a Diff tab gets stage / unstage / discard buttons on its first line (in ged's dedicated hunk strip, and in
the context menu):

- `HunkOps` decides what is allowed: an unstaged modified file (`Code == 'M'`) can be staged and discarded; a staged
  modified / renamed file (`M` / `R`) can be unstaged. Untracked, conflicted, committed and whole-file added / deleted /
  type-changed diffs, compares and previews have no hunk buttons. `diffContent` (`ui/difftab.go`) forwards this to
  `DiffModel.HunkActions`, including while there is unsaved text.
- `hunkPatch` builds the patch from the tab's raw bytes (`Doc.Raw[0]` / `Raw[1]`, or the live buffer `newSide` in an
  editable Diff): `git.ReplaceLines` applies that single hunk to one side, then `git.Patch` compares the two full
  texts:
  - Stage (`StageHunk`): apply hunk onto old side → `git apply --cached -`.
  - Unstage (`UnstageHunk`): remove hunk from new side → `git apply --cached -R -`.
  - Discard (`DiscardHunk`): in an editable Diff, edits the buffer directly (`discardIn`, undoable via `⌘Z`, no prompt).
    Otherwise removes the hunk via `git apply -R -` after `a.AskDanger`; the patch is built *before* asking so a refresh
    while the dialog is open can't shift line numbers onto different code (`git apply` rejects a mismatched context).
- A stale line range or empty patch reports `"This hunk no longer matches the file on disk"`.

### Lines (`app/lines.go`)

Clicking line numbers (and `⇧`-click / dragging) selects lines in `DiffModel.SelectedLines` to stage, unstage or discard
just those lines (`diff.stageLines` / `diff.unstageLines` / `diff.discardLines`, and `linesBar`), governed by `LinesOps`:

- `linesEdits` goes through each hunk's rows as they are drawn (`DiffModel.Rows`, paired by `linediff.PairRows`) and converts
  selections into `[]git.LineEdit` (lines of one side replaced by lines of the other):
  - Stage (targets old side / index): selected paired new line replaces its old counterpart; unpaired new line inserts
    where it is drawn; selected old line deletes.
  - Unstage / discard (targets new side): selected paired new line reverts to its old counterpart; unpaired new line
    deletes; selected paired old line inserts back before its counterpart; unpaired old line inserts where it is drawn.
  - `SelectedLineCount` counts what that would change, on the selected side, so a selection across unchanged lines says
    "3 changed lines selected". With none the bar says `"No changes on the selected lines"` and offers only to
    clear the selection.
- `linesPatch` runs them through the same `git.ReplaceLines` and `git.Patch`, and the patch **always applies forward**
  (never `-R`), avoiding reverse-patch context issues: Stage applies onto the index (`--cached`), Unstage applies onto the staged copy (`--cached`, leaving the
  working tree alone), and Discard applies onto the working tree (after `AskDanger`, or into the buffer via `discardIn`
  for editable Diffs).
- The hunks are `DiffModel.Hunks()` (ged's once drawn, otherwise `linediff`), matching what is on screen
  (`TestLinesAsDrawn` stages random selections and compares the result with the rows). Selection
  clears after running or on `Esc`.

### Building the patch (`git/hunk.go`)

- `ReplaceLines(text, with, edits...)` counts lines the way the view does (`textenc.SplitLines`: `\r\n`, a lone `\r` and
  `\n` all end a line, and a trailing line break is followed by one more empty line), so the hunks' and the selection's line
  numbers fit as they are, including the empty last line that stands for a trailing newline. A line that was last and
  now has something after it gets the line break that stood before the following line on that line's own side.
  UTF-16 content (only the change card gets that far; a Diff tab treats it as binary) is decoded first and encoded
  back, because the bytes `0A` and `0D` also occur inside its characters.
- `Patch(path, from, to)` compares two full texts by git's lines (only `\n` ends one) with `linediff` and writes standard
  unified hunks with `HunkContext` (3) lines of context, merging changes within `2×HunkContext` unchanged lines, marking
  missing trailing newlines and quoting special paths (`patchName`). The two ways of counting lines never meet: one
  produces a text, the other compares texts.
- **Line endings and filters**: when the index is LF-only and the working tree CRLF-only (`eol=crlf` / `core.autocrlf`),
  staging normalizes to LF (`likeIndex`) because `git apply --cached` doesn't run `git add`'s conversion. For other
  Git conversions (`working-tree-encoding`, LFS / clean filters, `ident`, mixed line endings under `text`), `stagesAsIs`
  compares `git.HashAdded` against `git.HashRaw`; if they differ, hunk/line staging refuses and asks the user to stage
  the whole file instead of corrupting the index.

## Diff tabs

### Previous / next change, previous / next file

- `J` / `K` (`diff.nextHunk` / `diff.prevHunk`, `app/diffnav.go`) ask `DiffModel.NextHunk` where to go and call `GoToHunk`
  (both delegated to `ged.HunkNav` once drawn). `⌘F8` / `⇧⌘F8` are editor commands, which `ged` hands back in a Diff
  (`Style.Fallback`), and the arrow buttons take the same path.
- Past the last change, `GoToHunk` goes to the next file (`stepFile` with `walk`): the new tab stops at its first change, or
  at its last one when coming from below (`Doc.HunkEnd`), and asks for the keyboard (`FocusEditor`). Diffs without changes to
  go through (images, binary files, submodules) take `J` / `K` on the group's card. Compares and previews have no next
  file, so there it ends. `CanGoToHunk` grays the buttons and only looks at the ends of the lists, because it runs on
  every beat.
- `⌥J` / `⌥K` (`diff.nextFile` / `diff.prevFile` → `StepFile`, `app/hunks.go`) step across files as preview tabs:
  uncommitted changes follow Git panel order across all repositories, while commit / compare / worktree-review diffs
  walk `commitDiffFiles` (cached on the tab as `stepList` by `openInList`, or loaded lazily in the background by
  `readStepList` for session-restored or blame-opened commit diffs). The list scrolls to the file (`GitMod.revealSel`); in
  the history, `HistMod.followStep` moves the selection there when the file before was selected.

### Editing in a Diff (`app/diffedit.go`, `app/held.go`)

Any Diff whose new side is a file on disk (`editPath`: unstaged, untracked, conflicted, and file or local-history
compares with a file on the right) is editable directly — no edit mode to toggle. Staged and committed diffs, previews,
clipboard compares, deleted files, submodules and symlinks stay read-only (`Style.Denied` → `SayDiffLocked` toast).

- `BindDiffEdit` (called in `BeginFrame` for visible Diffs) holds the file (`holdFile` → `Doc.EditDoc`), wires
  `DiffModel.New` to its buffer and enables `Editable` once loaded and writable.
- If the file already has a tab, the Diff shares that `Doc`; otherwise it holds a groupless file `Doc`. Per-file work
  (autosave, external reload, Save All, quit / switch checks, renames, replace, language-server edits) iterates
  `LiveDocs` (tabs + held files), while per-tab work iterates `AllDocs`.
- Opening the file (`openHeld`) promotes the held `Doc` into a tab with its unsaved text and undo history intact;
  closing a file tab while a Diff holds it hands ownership back (`handOver`), asking about unsaved changes only when
  the last holder closes (`losesEdits`). If a Diff must release a dirty file nobody else holds, `letGo` turns it into a
  pinned tab.
- The first edit pins the Diff tab. `Save` saves `EditDoc` (dirty dot and status bar follow `DiffDirty`), and external
  disk edits trigger the same conflict bar (`diffConflict`).
- Staging a hunk or lines saves unsaved edits first (`afterSave`, without formatting) and stages from the buffer
  (`newSide`). Staging whole files saves first too (`savedFirst`, see [Git](git.md)). Discarding edits the buffer (`discardIn`) without asking (undoable via `⌘Z`), saving immediately only when there were no other
  unsaved changes.
- If edits remove the diff against an unchanged old side (e.g. you undid your change) or unsaved text remains, the Diff
  stays open so `⌘Z` keeps working; if the old side changed (staged / committed), it shows `GoneNote` (`diffGone`).
- Key bindings use `DiffEditBindings` (unmodified `J`/`K` type while a caret is placed; `⌘F8`/`⇧⌘F8` jump changes;
  `⌥⌘Z` discards the hunk at the caret; `Esc` drops the caret to restore `J`/`K`).

### Layout of a Diff tab

`diffStateOf` (`ui/gedview.go`) feeds layout changes to `ged` via `diffSync` / `diffLiveStyle`:

- **One-sided diffs** (`DiffModel.OneSided`: added or deleted files; in editable diffs only the old side counts so typing doesn't
  flip layout) render as one column with one row of line numbers (`ged.LayoutOne`); the Side by side / Unified toggle and
  Show Only Lines Around Changes are disabled and say why.
- **Soft wrap** (`⌥Z`, `WrapOf`) and **Ignore Leading/Trailing Whitespace** (`Window.Lay.DiffTrim`, `diff.ignoreTrim`,
  forwarded to both `ged.SetIgnoreTrim` and `DiffModel.Attach` so hunks and patches match what is shown).
- **Initial hunk focus** (`Doc.ToHunk` → `Doc.TakeHunkFocus` → `edView.focusHunk`): scrolls to a target new-side line
  (positive + 1) or the current / first hunk (`-1`) after the first load or toggling Show Only Lines Around Changes. Reading the content again
  doesn't scroll (see [Holding the view of a Diff](ged.md#holding-the-view-of-a-diff)).
- **Go to Line** (`⌃G`): uses `DiffModel.View.LineCount()` and `GoToLine` (new side, or old side if new is empty),
  expanding folds as needed.
- Bottom bar label (`comparedOf` / `compareLabel`) displays `"Staged changes"` / `"Unstaged changes"` with the exact
  comparison (`HEAD ↔ index`) in its tooltip. A file with content on one side only is a `"New file"` or a `"Deleted file"`
  there (not once staged: then that it is staged matters more).

## Editor change bar and peek card (`app/peek.go`, `ui/peek.go`)

Clicking the change bar or a changed line number in a file tab (`Style.GutterClick`), or running `diff.peekHunk`, opens
a peek card (`buildPeek`, part of `edPopups` placed via `CharBox`) showing up to `peekMaxLines` (300) lines of the
original hunk. They look like the deleted lines of a Diff: `ged.OldLines` (`oldlines.go`) colors them, starting from
the tokenizer state of the editor's line where the hunk begins, and marks the words that differ from the lines there
now (`linediff.PairRows` / `Words`). Its header says which change it is and how large (`plusMinus`), then previous /
next and the actions as words (`linkAction`). The card is `KeepFocus`, so pressing a button leaves the keyboard in the
editor; Tab reaches the buttons, and a card that goes away while it holds the keyboard hands it back to the editor.

- **Revert** (`PeekRevert`): applies `docs.RevertHunkEdit` straight to the buffer (undoable via `⌘Z`, no confirmation).
- **Stage** (`PeekStage`): requires the file to be saved (and unchanged on disk since the tab read it), then builds a
  patch from HEAD and the file on disk via `ReplaceLines` + `Patch` and runs `git apply --cached`.
- **Open in Diff** (`PeekOpenDiff`): prefers the unstaged diff and sets `Doc.HunkLine` so `gedDiff` focuses the hunk
  containing that new-side line (`HunkNav().AtLine`).
- **Incremental hunks (`docs.HunkTracker`)**: compares `d.Base` (HEAD, or parent commit for history versions) with
  `d.Buf`, caching the most recent `peekCacheMax` (4) trackers for all windows. On edits, it narrows to the changed
  stretch (`Snapshot.Since`) plus `hunkPad` (3) lines and intersecting hunks, falling back to a full diff only on base change, buffer swap,
  empty side or regions over 20,000 lines. The hunks kept from before an edit and the ones just diffed are each right,
  but in a run of identical lines (blank lines) they are not always the smallest diff, and together they can amount to
  no change at all (three lines added here, the same three removed further down). So when the buffer has the base's
  length and line count again, the bytes from the first hunk to the last are compared (`backToOld`) and equal text means
  no hunks. `SyncPeek` runs in `BeginFrame` to keep the card attached to the hunk or close it when the hunk disappears
  or the caret moves away.
- Because `ged`'s single-pane editor does not reserve inter-line height yet, the card overlays lines below the hunk.
