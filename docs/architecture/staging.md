# Diff and staging

[← Architecture overview](../architecture.md) · [Git](git.md)

Staging / unstaging / discarding hunks and lines, and how the patches are built; the Diff tab (drawn by Grove's own
`internal/ged`) and the in-place operations and in-place editing on it; the peek card on the editor's change bar. For the
single-pane ged editor in file tabs, see [editor.md](editor.md#editor-component-internalged).

## The Diff view

- Diff tabs, compare tabs and the replace preview are all drawn by Grove's own `internal/ged` (`gedDiff`,
  `ui/gedview.go`): Side by side, Unified and editing in place. Every text tab uses ged's single-pane editor too (`gedFile`, `ui/gedfile.go`; see
  [editor.md](editor.md#editor-component-internalged)).
- The model is Grove's own `docs.DiffModel` (`docs/diffmodel.go`, on `Doc.DiffModel`: both sides' buffers, `Unified`,
  `Trim`, `Editable`, `HunkActions`, `LineSelection` and `SelectedLines`), together with the hunk buttons `hunkActions`,
  the `linesBar` shown after selecting lines, and the staging logic in `app/hunks.go` / `app/lines.go`. `gedDiff` hands
  the model its ged as a `docs.DiffView` (`gedDiffView`, in `diffSync`), so once the Diff is on screen, `Hunks` /
  `CurrentHunk` / `GoToHunk` follow ged's alignment; before that (a freshly opened tab, or app tests that never draw)
  the model aligns the two sides itself with `internal/linediff` (the same code ged uses, with the same `Trim`), so both
  give the same hunks. The ged view itself is ui's (the tab's `edView` attachment), not a `Doc` field.

## Staging, unstaging and discarding

### Hunks (`app/hunks.go`)

In a Diff tab, each hunk has stage / unstage / discard buttons on its first line (in ged they are also in the context menu).

- What can be clicked is decided by `HunkOps`: an unstaged modified file (`Code == 'M'`) can be staged and discarded; a
  staged modified / renamed file (`M` / `R`) can be unstaged. Untracked files, conflicted files, files in a commit, and
  whole files that were added / deleted / changed type have no hunk buttons (they're handled per file in the Git panel);
  neither do compare tabs or the replace preview.
- `diffContent` (`ui/difftab.go`) passes the answer to `gedDiff`, which sets `DiffModel.HunkActions` accordingly
  (`Present`), also while there is unsaved text (see "Editing in a Diff" below).
- The patch (`hunkPatch`) is computed from the raw contents of both sides as read by this Diff tab (`Doc.Raw[0]` /
  `Raw[1]`; the new side of an editable Diff is its buffer, `newSide`): first `git.ReplaceLines` applies that hunk to one side to get the other full text, then `git.HunkPatch`
  diffs them into a patch containing only that hunk:
  - Stage (`StageHunk`): apply the hunk to the old side, `git apply --cached -`.
  - Unstage (`UnstageHunk`): remove the hunk from the new side, `git apply --cached -R -`.
  - Discard (`DiscardHunk`): in an editable Diff, an edit of the buffer (`discardIn`). Otherwise likewise remove the
    hunk, with `git apply -R -` on the working tree; `a.AskDanger` asks first.
    The patch is built before asking, from the hunk being asked about: if the diff is re-read while the confirmation is
    open, the old line numbers would point at other lines of the new content. The patch carries context, so `git apply`
    refuses it if the working tree no longer matches.
- If the line numbers don't match (the diff was just reread) or the patch is empty, it reports "This hunk no longer
  matches the file on disk". git apply only applies when the context matches, so if the file on disk changed after the
  diff was read, it fails instead of making a mess.

### Lines (`app/lines.go`)

Selecting a few lines and staging them is line staging: click line numbers to select lines (⇧-click extends to that
line), then stage / unstage / discard only the selected lines. What's allowed is the same as for hunks (`LinesOps`); the
commands are `diff.stageLines` / `diff.unstageLines` / `diff.discardLines`, and the `linesBar` under the Diff has buttons too.

- `linesEdits` turns the selected lines into a list of `git.LineEdit`: within a hunk, old line i and new line i form a
  pair (for i less than the smaller of the two sides' line counts).
  - Stage (changes the old side): for a selected new line, a paired one replaces its counterpart, an unpaired one is
    inserted at the end of the hunk's old lines; a selected old line is deleted.
  - Unstage, discard (change the new side): for a selected new line, a paired one is changed back to its counterpart, an
    unpaired one is deleted; for a selected old line, a paired one is inserted back before its counterpart, an unpaired
    one is inserted at the end of the hunk's new lines.
  - Unchanged context lines in the selection do nothing; if every selected line is unchanged, a toast says "No changes on the selected lines".
- `git.LinesPatch` generates a patch containing only those lines and **always applies forward** (never `-R`), so there's
  no need to deal with the context problems of reverse patches, nor to compute a second "without the selected lines" full text:
  - Stage: applied on top of the old side (the index), `git apply --cached`.
  - Unstage: applied on top of the new side (the new side of a staged Diff is the index), `git apply --cached`; the working tree is untouched.
  - Discard: applied on top of the new side (the working tree), `git apply`; asks first. In an editable Diff, the same edits go to the buffer (`discardIn`).
- The hunks used for pairing are `DiffModel.Hunks()`: ged's once ged has drawn, otherwise the model's own alignment with
  the same code (the lines the patch pairs must match what you see).
- Afterwards the selection is cleared (`ClearSelectedLines`); Esc clears it too.

### Building the patch (`git/hunk.go`)

- `HunkPatch(path, from, to)`: `from` and `to` differ in only one contiguous run; strip the identical head and tail, and
  what's left in the middle is the hunk, which is handed to `LinesPatch`.
- `LinesPatch(path, old, edits)` (`old` is the text split by `git.Lines`): git diff format, one hunk per change, each with `HunkContext` (3) lines of context
  above and below; changes close together (no more than 2×`HunkContext` unchanged lines between them) are merged into one hunk.
  `edits` must be sorted by `Start` and non-overlapping; anything out of range returns "". When something is inserted
  after a last line with no trailing newline, that line is counted as changed too and gets its newline; file names with
  quotes, backslashes or control characters are escaped the way git does it (`patchName`).
- Line numbers: the Diff view splits lines on `"\n"` (CRLF counts as one line), while `git.Lines` splits them the way git
  does (each line keeps its own `"\n"`); for a file ending in a newline the view has one extra empty line compared with git, which isn't counted.
- Line endings: when the index has only LF and the working tree only CRLF (`eol=crlf` in `.gitattributes`,
  `core.autocrlf`), staging puts LF lines in (`likeIndex`): `git apply --cached` doesn't convert them the way `git add` does.
- Other conversions (`working-tree-encoding`, `filter` such as Git LFS, `ident`, mixed line endings under `text`): the
  patch holds the file's bytes as they are on disk, which would corrupt the staged version. Before staging a hunk or lines,
  `stagesAsIs` compares the hash `git add` would store (`git.HashAdded`) with the hash of the bytes as they are
  (`git.HashRaw`); when they differ nothing is staged and the alert says to stage the whole file.

## Diff tabs

### Previous / next change, previous / next file

- Previous / next change (J / K, `diff.nextHunk` / `diff.prevHunk`; the tab-bar buttons, the "change i / n" in the
  bottom bar) are `HunkPos` / `GoToHunk` in `app/diffnav.go`: they ask `DiffModel.CurrentHunk` / `DiffModel.GoToHunk`,
  which go to ged once it has drawn (before that the caret is at the start, or at the hunk `GoToHunk` last chose).
- ⌥J / ⌥K jump to the next / previous file (`diff.nextFile` / `diff.prevFile` → `StepFile`, `app/hunks.go`): uncommitted
  changes walk all repositories in Git panel order, while a diff from a commit walks the list it belongs to
  (`commitDiffFiles`): the worktree being reviewed, the two commits being compared, or that commit's files. The list is also
  kept on the tab (`stepList`, set by `openInList`), so stepping goes on after the worktree was collapsed or another one
  expanded. When no list has the file (a tab restored from the session, or opened from blame), `readStepList` reads it in
  the background and steps once it arrives. They open as preview tabs.

### Editing in a Diff (`app/diffedit.go`, `app/held.go`)

A Diff whose new side is a file on disk (`editPath`: unstaged, untracked, conflicted, and compare tabs with a file on the
right, including local history ↔ working tree) is always editable. There is no mode to turn on. Staged and committed
Diffs, previews, clipboard compares, deleted files, submodules and symbolic links are read-only; typing there calls
`SayDiffLocked`, a toast saying why (`Style.Denied`).

- `BindDiffEdit` runs before every beat for the shown Diffs (in `BeginFrame`). It makes the Diff hold the file
  (`holdFile` → `Doc.EditDoc`), connects `DiffModel.New` to its buffer and sets `Editable`. Until the file has loaded,
  or if it can't be edited (an encoding that can't be written back, hex), the Diff is view-only.
- If the file has a tab, the Diff shares that `Doc`. Otherwise the Diff holds a file `Doc` that is in no group. Work done
  per file (autosave, rereading from disk, Save All, the questions before quitting or switching workspaces, renames,
  replace, language server edits) goes over `LiveDocs` = tabs + held files; work done per tab uses `AllDocs`.
- Opening the file (`OpenFile` / `OpenPath` → `openHeld`) puts the held `Doc` in a tab, unsaved text and undo included.
  Closing the file tab while a Diff still holds it hands it back (`handOver`). Only closing the last holder asks
  (`losesEdits`). When a Diff has to let go on its own, unsaved text nobody else holds becomes a pinned tab (`letGo`).
- The first edit pins the Diff tab. `Save` on a Diff saves `EditDoc`; the dot, the save button and the status bar's
  "Unsaved" follow `DiffDirty`. If the file changes on disk while there is unsaved text, the Diff shows the same
  conflict bar as a file tab (`diffConflict`).
- Staging uses what you see (`newSide`, the buffer) and saves unsaved text first (`afterSave`, without formatting).
  Discarding edits the buffer (`discardIn`): it can be undone, so it doesn't ask, and it is saved right away only if
  there was no other unsaved text.
- A Diff that was edited and whose change is gone stays open if the old side is the same (you undid the last change
  yourself, and ⌘Z should still work) or there is unsaved text; if the old side changed (staged, committed) it shows
  `GoneNote` (`diffGone`).
- Key bindings are `DiffEditBindings` (no unmodified J / K). Without a caret J / K jump between changes; Esc drops the caret.
- For typing and undo on the ged side, see "Editing in ged" below.

### Layout of a Diff tab

`diffStateOf` (`ui/gedview.go`) reads what the look of a Diff depends on, for Diff tabs, compare tabs and the replace
preview alike; when it changed, `diffSync` and `diffLiveStyle` pass it on to ged:

- Side by side / unified: when one side is empty (`oneSided`: a new file, a deleted file; in an editable Diff only the
  old side counts, so typing doesn't flip the layout), it is a single unified column regardless of `unified`, and the
  side-by-side / unified button on the tab bar is grayed out.
- Soft wrap: `gedDiff` sets ged's `Style.Wrap` from `WrapOf` (⌥Z's `canWrap` also accepts text Diffs).
- When freshly read, or after switching between around-changes and full-file (`Doc.ToHunk`), the hunk at the cursor is
  scrolled into view: `gedDiff` takes the request (`Doc.TakeHunkFocus`) into `edView.focusHunk`, where a positive number
  is the new-side line to land on (+1), and -1 means the change just jumped to (or the first one if there isn't one
  yet).
- The label in the bottom bar (`comparedOf`, `compareLabel`) reads "Staged changes" / "Unstaged changes" for staged /
  unstaged, with things like `HEAD ↔ index` in the tooltip.

## The ged Diff (`internal/ged`)

`internal/ged` is Grove's own editor widget. It only uses mygo's public interfaces (`ShapeText` / `ShapeRichText` for
text shaping, `Painter` for drawing, a `Placer` for layout, a `TextClient` and the element's event callbacks for input);
from mygo's `ui/editor` package it takes only data types (the buffer, key bindings, tokenizers, command IDs), no
widgets, and it knows nothing about Grove's theme or `internal/ui`. The UI-side wiring is in `ui/gedview.go` (`gedDiff`,
`gedStyle`, `gedMenu`, `gedKeys`) and `ui/gedfind.go` (`gedFindBar`).

### Model (`internal/linediff`, no UI; `ged/diff.go` aliases its types)

- `Align` aligns the lines of the two sides into `Row`s (`Same` / `Changed` / `Deleted` / `Added`) with git's histogram
  algorithm (`linediff/histogram.go`): it anchors on the longest common run whose rarest line occurs least often on the
  old side and splits around it, running Myers on a region where every common line repeats more than 64 times (past
  `diffMax`, 1000 steps, Myers stops matching and treats the run as deletions plus additions). Groups of changed lines
  are then slid to where blank lines and indentation make them read as whole blocks (git's indent heuristic). Where d lines are deleted and a lines added, the first min(d, a) lines pair up as
  `Changed`, and the extra lines face blanks.
- `Folded` / `FoldRows` fold runs of unchanged lines more than `Context` (3, `ged/view.go`) lines away from a change into a single
  `Fold` row. After the number, the fold bar shows the function containing the change below it, as given by
  `Style.FoldScope`: `ChangeAfter` finds that change's line on the old side, and on the UI side `scopeAt`
  (`ui/diffstyle.go`) looks it up in `DiffOutline` (the old side's outline, cached by buffer and version) with
  `outline.Tree.Scope`. `TestDiffSepScope` checks what each fold bar shows.
- `Words` diffs changed lines word by word to find which byte ranges changed; when almost everything differs (less than
  20% the same), the whole line counts as changed, minus indentation and trailing whitespace (`whole`). Changes with only a little identical text between them become one
  (`joinChanges`, VS Code's rules: two characters or fewer always, up to 20 between two long changes).
- `Hunks` are the individual changes: consecutive non-`Same` rows after alignment, with both sides' line ranges
  zero-based and half-open, the same as `text.DiffHunk`.
- `Unified` lays the rows out in one column: each change lists its old-side lines as `Deleted`, then its new-side lines as `Added`.

### Layers of `ged.Diff`

`ged.Diff` has no fields of its own: it embeds three layers, and each method sits on the narrowest layer whose state it
needs (Go promotes them to `Diff`, so callers still write `d.X`):

- `diffLayer`: the model of what is compared: both sides' lines and language, aligned rows, word ranges, tokenizer states
  and bracket depths; loading buffers (`SetBuffer` / `SetBuffers`) and carrying inline edits into the line list
  (`edited`, `flush`) are in `ged/source.go`. While you type in a diff only the new side changes, so `flush` goes on
  from the last alignment (`linediff.Aligner`): it renumbers the edited lines, reuses its buffers and runs the same
  histogram diff, so the rows are exactly those of `AlignTrim` (`TestAlignerMatchesAlignTrim`,
  `TestDiffEditsMatchFreshDiff`). `TrimCaches` drops it when the tab is hidden.
- `viewCore`: layout and painting state: size, line height, the pointer and the gutter.
- `editLayer`: inline editing: the editable buffer, caret / selection / anchor, IME composition, the find bar's text
  (`Find`) and the extra carets and selection history (`multiState`, used only by the single-pane editor).

Inside the layers, each self-contained group of state and the behaviour built on it is a small named type held as a
field (never embedded, so its methods aren't promoted). Each one keeps a back-pointer to its `Diff` (set once in
`NewDiff`) for the shared state it reads, and a component that resets itself by assignment keeps that pointer. The
exported ones are handed out by an accessor on `Diff` of the same name:

| Type (file) | Layer | Owns |
|---|---|---|
| `Collapse` (`collapse.go`) | diff | Context folding of diffs: Full-File Diff or only the lines around changes, how far each fold has been revealed (`open`), where each fold row came from (`folds`); `SetFull`, `Expand`, `ExpandMore`, `Dirs` |
| `HunkNav` (`hunks.go`) | diff | The hunks, each hunk's row range and the row-to-hunk index (rebuilt by `index` after `refold`), the current hunk; `GoTo`, `Current`, `Refocus`, `AtLine`, where the hunk bar goes |
| `folder` (`fold.go`) | diff | The single-pane editor's own folding (folded ranges, the fold gutter, the ellipses that can be clicked) |
| `layoutCache` (`layout.go`) | view | Shaped lines (`lineLayout`) per (side, line) and the widest one, invalidated as a whole or per range |
| `Viewport` (`viewport.go`, `glide.go`) | view | Vertical scrolling: where to scroll next, wheel gliding, the scrollbar; `VisibleLines`, `TopLine`, `LineTop`, `RowOf` / `LineAtRow`, `ScrollToLine` |
| `wrapState` (`wrap.go`) | view | Word wrap: screen-row prefix sums, real and estimated |
| `dwell` (`dwell.go`) | view | Pointer dwell on a word for `Style.Hover` |
| `minimap`, `sticky`, `guides` | view | The minimap, sticky scroll and indent guides, each with its own `prep` / `paint` / `input` |
| `splitter` (`split.go`) | view | The side-by-side divider: its position, dragging and hover |
| `ContextMenu` (`menu.go`) | view | Where the context menu was opened (`Spot`, `KeySpot`, `SetSpot`, `SpotLine`) |
| `Search` (`find.go`) | edit | Find and replace: matches, the current one, the find-in-selection scope; `Open`, `Step`, `ReplaceOne`, `ReplaceAll` … |
| `occurs` (`occur.go`) | edit | Highlighting other occurrences of the selection or the word under the caret |
| `undoLog` (`undo.go`) | edit | How many buffer edits each undo group combined, and grouping consecutive typing |
| `keymap` (`keys.go`) | edit | A half-typed chord, and looking a key event up in the bindings |

Methods that need more than one layer stay on `Diff`. `internal/arch` ratchets these sizes: `TestRatchet` counts each
layer's fields (`fields/ged.diffLayer` / `viewCore` / `editLayer`) and the methods declared on `Diff` itself
(`methods/ged.Diff`; promoted methods of the layers don't count, and neither do the components' own methods), and fails
if any count rises above the one recorded in its `baseline.json`.

### View (`ged/mount.go`, `ged/paint.go`)

- A single element that manages its own scrolling: `ScrollY` moves both sides together, while horizontally each side
  scrolls on its own; `Draw` only lays out and paints visible lines, and the whole `paint` is clipped to the view (a
  half-visible last line doesn't paint over the bottom bar).
- One mouse-wheel notch glides over 150 ms with ease-out, like mygo's own scroll containers (`ged/glide.go`: while it
  lasts, a frame loop refreshes the view, and `Viewport.step` computes `ScrollY` from the start point and curve;
  consecutive notches chain together, reversing direction turns around immediately, and gliding stops if something else
  moves `ScrollY`); the trackpad still tracks your fingers directly, and with "Reduce motion" each notch jumps in one
  step.
- Each laid-out line is kept per (side, line number) and invalidated when the font / colors change. Syntax highlighting
  uses the language's `Tokenizer`, with the tokenizer state at the start of each line computed downward on demand.
- The background of changed text is positioned from the laid-out line and fills the line height; lines facing a blank
  get 45° hatching (`StrokePolyline`, since `Painter.Line` only draws horizontal and vertical lines).
- A 14 pt overview ruler on the right (`rulerW`) marks the changes; press and drag on it to scroll. Marks that touch or
  overlap are merged into one rectangle (`rulerRuns`), so a fully rewritten 50,000-line file draws a handful of rectangles
  per frame instead of one per line.
- The state, `ged.Diff`, lives in ui's per-tab `edView` attachment (`edViewOf(d).diff`), not on `Doc`; `SetBuffers`
  takes both sides' buffers and reloads only when a version moved (inline edits are spliced in by ged itself, see
  `ged/source.go`); `Collapse().SetFull` follows the window layout's `FullDiff` (`Window.Lay`; no folding in Full-File
  Diff).
- Colors are supplied by `gedStyle` from Grove's theme: the backgrounds are `diffAddedLine` / `diffDeletedLine`
  and `diffTint` (`ui/diffstyle.go`, VS Code's default-theme `#9bb95533` / `#ff000033`); in the VS Code style (the default) they switch to VS Code 2026's Diff colors,
  `PlainNumbers` keeps the line numbers of changed lines uncolored, and brackets are colored by nesting level (see [Appearance](look.md)).
- You can scroll past the last line (`Diff.tail`): like the single-pane editor (VS Code's scrollBeyondLastLine), a diff
  taller than the view can scroll its last line up to the top; one that fits leaves three lines.

### Hunk buttons, previous / next change

- The buttons on the first line of the hunk under the pointer (or the hunk jumped to, if none) sit in a strip of their
  own (`Style.HunkBarW`, `geom.act`), as in VS Code, so they never cover text you are editing: between the two sides in
  Side by side, at the left edge in Unified. They are drawn by `Style.HunkBar` (Grove's `hunkActions`; only provided
  when `DiffModel.HunkActions`). It is a child of the view's element that sticks to the top of the hunk while scrolling:
  `mount.Place` places it from the current scroll position every time the view is laid out, and it is rebuilt only when
  it belongs to another hunk. It moves down only if the find bar is wide enough to reach it.
- J / K are taken by `Style.Keys` (`gedKeys`) using the keys from the command registry (`diff.nextHunk` / `diff.prevHunk`); Esc closes the find bar first.
- `Viewport.apply`, called by `Diff.settle` whenever the view is refreshed, laid out or painted, turns the target line
  (`want`), the restored top (`wantTop`) and the line held across a soft-wrap toggle (`wrapAt`) into `ScrollY`.

### Selecting text and lines

- A text selection is a pair of (side, line, byte) positions; `Diff.input` (`ged/input.go`) handles drag selection,
  double-click to select a word (`tokens`), triple-click to select a line and ⇧-click; `InputCommand`'s copy / selectAll
  go through `Style.Copy` (`a.W.Proc.CopyText`).
- The element is `Focusable` and takes focus on press; arrow keys, Page Up / Down, Space and Home / End scroll, Esc clears the selection.
- Pressing on the line numbers or + − (`inGutter`, left of the text) selects lines: what `Style.Lines` / `SetLines` read
  and write is `DiffModel.SelectedLines` itself, so `linesBar` and `StageLines` /
  `UnstageLines` / `DiscardLines` need no changes. Only provided when `DiffModel.LineSelection`.
- Dragging extends the selection (`picking`, auto-scrolling at the top and bottom edges); ⇧-click extends from the start
  point (`anchor`; if the selection wasn't made here, from its original head) to that line. Selected lines are filled with
  `LineSel` plus a `LineMark` bar on the left.
- Selected text (within one line, not all whitespace, at most `occurMax` 200 bytes) is recorded when a frame is painted
  as `occ` (`occurs`, `ged/occur.go`); when painting each line, `occurs.in` finds the identical spots and fills them
  with `Code.Occurrence` (case-sensitive; the selected spot itself isn't filled).

### Unified view

- `SetUnified` (following `DiffModel.Unified`): `refold` runs the rows through `Unified` again.
- The two sides' cells merge into one full-width row (`paneX` is 0 for both), with two columns of line numbers on the
  left (`numR` old, `numR2` new); which side a row's text comes from is decided by `rowSide` (deleted lines are old, everything else is new).
- Changed text within a row finds its counterpart line through `pairs` (old ↔ new line numbers recorded from `Changed`
  rows in `Set`) and diffs against it; a change's extent in rows is kept by `HunkNav` (`row` / `end`).
- Line and text selection are still (side, line number); on press, the side comes from that row's `rowSide`, and unchanged lines count as selected on both sides.

### The side-by-side divider

The `splitter` (`ged/split.go`; `at` is the fraction taken by the left side; 0 means half, clamped to 15%–85%, `splitMin`)
handles it in `input`: press and drag to change it, double-click to reset, and the pointer turns into a left-right resize cursor
over the line; `geom` splits the two sides by it, and the wrap width follows. It isn't saved to state.json (VS Code doesn't save it either).

### Editing in ged (`ged/edit.go`)

- When `DiffModel.Editable`, `gedDiff` (on top of the shared `gedStyle`) sets `Style.Buf` to `DiffModel.New` (the file's
  buffer, connected by `BindDiffEdit`), `Style.Paste` reads the clipboard (`a.W.Proc.ReadClipboard`), `Style.Bindings`
  is `Proc.Keys().DiffEditBindings()`, and `Style.Indent` is `a.Repos().DocIndent(d)`.
- The caret is the b end of the new side's text selection (`caret`; a point when a == b); click, drag, ⇧-click and
  double-click work as before, and typing replaces the selected text. With no text selected, the caret line gets
  `Code.ActiveLine` behind it and its line number uses `ActiveLineNumber`.
- `editKey` handles the arrow keys, ⌫ / ⌦, Return (copying the indentation), Tab, Home / End and Page Up / Down. Keys it
  doesn't handle (no ⌘ / ⌃, not Esc) make `input` return false right away without asking `Style.Keys`, so that the
  following `InputText` reaches it (which is why J / K are text, not change navigation, while there's a caret).
- The caret steps over whole characters as you see them (`linediff.CharStart` / `CharEnd`: an emoji with its joiners,
  skin tone and selectors, a flag, a letter with its combining marks), and words are made of those. ⌫ takes an emoji
  whole but combining marks one at a time.
- `editInput` handles text, composition (`InputCompose`; composed text is only inserted into that line in `layout`, not
  cached) and the Edit menu's cut / paste / delete / undo / redo.
- Changes go through `replace`. `Buf.Edit` is one undo step per call and mygo's typing coalescing isn't exported, so ged
  records how many edits each group combined itself (`undoLog`, `ged/undo.go`: `typeGroup` merges same-kind consecutive typing /
  deleting within 1 s into one group; if the buffer version doesn't match — something else changed it — the groups are
  cleared); `undo` calls `Buf.Undo` / `Redo` that many times per group and puts the caret at `changedEnd`. (A
  command applied at several carets is wrapped in one `Buffer.Transact`, so it is one undo step.)
- After a change `edited` → `flush` replaces the changed lines and keeps the fold expansions, the scroll position, the old
  side's layouts and the new side's layouts outside the change; `update` does the same for a change made elsewhere that
  left the old side alone. If the old side changed too (a hunk was staged), the folds reset but the carets stay.
- Key events carry the pointer's position too: only pointer events are left to the hunk buttons and the find bar, or
  typing would be lost while the pointer rests on them.
- The caret doesn't blink (no extra frames while idle; see [the editor section of
  mygo-pitfalls](../mygo-pitfalls.md#editor)); `paintCaret` records `caretBox`, which the input method gets through
  `mount.TextInputState`; `revealCaret`, also part of `Diff.settle`, scrolls the caret into view (expanding a fold if
  it's inside one).

### Editing keys (`ged/keys.go`)

- `command` maps a single key to an `editor.Command` via `Style.Bindings` (remapped keys) and then
  `editor.DefaultBindings`, and `runEdit` carries it out itself: move line, copy line, delete line, indent, comment, join
  lines, transpose, change case, ⌘L, ⌘D, matching bracket…
- Multi-caret and selection commands (add caret above / below, select all occurrences, expand / shrink selection,
  previous / next change…; `command.sel`, `ged/multi.go`) run in the single-pane editor and in editable Diffs; in a Diff,
  previous / next change step through its own hunks (`HunkNav.step`) and take the caret along. Commands ged doesn't do itself (completion, go to definition, hover, go to line, Revert Change) are handed to
  `Style.Fallback` (`edFallback` in `ui/gedfile.go`; an editable Diff's only does Revert Change, `RevertDiffHunk`); without it, it returns
  false and the key goes back to `Style.Keys` / the window. Chords (like ⌘K ⌘L) and folding are only recognized in the
  single-pane editor, not in Diffs.
- Commands that change several lines all go through `rewriteLines`: a single `replace` swaps out those lines (one undo
  step), and both ends of the selection shift by how many characters their line gained or lost.
- One indent level (`indentUnit`) follows `Style.Indent`: when automatic, it checks whether the file has more tabs or
  spaces and the smallest number of spaces, then falls back to the language.
- Typing goes through `typeChar`: skipping over a closing bracket, inserting the other half (`autoPairs` is the language's
  `AutoClose`; `NotIn` uses the token kind from `tokenAt` to skip quotes inside strings and comments), wrapping selected
  text, and aligning a closing bracket to its matching line (`alignCloser`).
- Matching brackets (`matchBracket` / `scanBracket`) only recognize single-character brackets and look at most
  `bracketScan` (5000) lines; it is computed once per frame when there's a caret (`brk`) and drawn as a `Code.MatchingBracket` box.
- Whitespace is drawn by `paintSpaces` according to `Style.Whitespace` (the "Show Whitespace" setting).

### Soft wrap (`ged/wrap.go`)

- When `Style.Wrap` (`a.MD().WrapOf(d)`, ⌥Z) is on, `layout` lays out to the width of that cell's text
  (`wrapState.setWidth`; the right cell leaves room for the overview ruler), and `lineLayout.n` is how many lines it
  wraps into.
- How many "screen lines" (`lh` tall) a `Row` takes is the larger of the two sides' wrap counts (in the unified view, its
  one side). `tops` holds each row's screen-line count with its prefix sums in a Fenwick tree (`lineSums` in
  `linesums.go`: changing one row, `top(i)` and `rowIndex(v)` are O(log n)). Lines not yet laid out are estimated by cell
  count (wide characters count as two); when a laid-out line differs from the estimate, the single-pane editor changes just
  that row (`wrapState.shaped`), and the diff recomputes them all — so the visible stretch is exact and the unseen part
  above is estimated. Typing in the single-pane editor without folds replaces only the changed rows of `tops` and `etops`
  (`wrapState.edited`); everything else (folds, width, font, the diff) rebuilds them (`redo`).
- Without wrapping, `top(i)` / `rowIndex(v)` are just i / v; scrolling, clicking, painting, the overview ruler and
  previous / next change all ask them instead. The kth wrapped line is painted at `top(i)+k` (`rowY`), `posAt` asks
  `IndexAt` by wrapped line, and ↑ ↓ first move among a line's wrapped lines (`vertical`).
- Toggling it keeps the scroll position on the top line (`wrapAt`).

### Find and replace (`ged/find.go`)

- `Diff.Find` is the find bar's state (open or not, the input text); the bar itself is built by `Style.FindBar`
  (`gedFindBar`, `ui/gedfind.go`) and placed at the top right by `mount.Place`.
- The matches are a `Search` (`Diff.Search()`). `Set` searches only when the input text changed (`run`: ASCII-only case
  folding, recording in aligned order every line of the new side and the changed lines of the old side, at most
  `findMax` (20000) matches); the current match is the first one from the viewport down.
- `Step` jumps forward and backward with wrap-around, `reveal` expands folds and moves the bottom bar's current change
  along (`HunkNav.pick`), and `scroll` scrolls there (from `Diff.settle`).
- `edit.find` / `edit.findNext` (`findIn`), when the current tab is drawn by ged (`findGed`: a Diff's `UsingGed`, or the
  single-pane editor's `UsingEd`), open the find bar / jump to the next match; before the tab has been drawn there is no
  find bar, and the command goes to `Doc.Run`, which without a view handles only Undo / Redo / Select All.
- Replace: `Find.Replace` / `With` is the row below the find bar (only present when editable); `edit.replace` (⌥⌘F,
  `replaceIn`) opens `Search().OpenReplace`; `ReplaceOne` replaces only the current match on the new side (jumping first if the
  current one is on the old side), and `ReplaceAll` is a single `replace` from the first match to the last. `ReplaceAll` replaces exactly what Find
  matches: only inside the scope when Find in Selection is on (the scope's end moves with the replaced text), and only in a
  line's first `lineMax` (4000) bytes, which is all Find sees; it isn't limited by `findMax`.
- Closing the find bar forgets the query and matches; otherwise every later edit would search the whole file again for a
  bar nobody sees. Opening it searches again.

### Context menu (`ged/menu.go`)

- On a right-click (or ⌃-click) inside the content area (`ev.X < g.w-g.right`), `ContextMenu.input` calls `at` to record
  `Spot` (which side, which line, which change, and which new-side line to go to when jumping to the file; pressing
  outside the selected text moves the selection/caret there and calls `Style.Changed`), and mygo then opens the
  element's `ContextMenu` (`PopoverMenus`); `ged/mount.go` sees the press first, through `ObserveInput`. On the
  scrollbar or minimap it notes `None()` instead, and the builder adds no items, so no menu opens.
- The menu is `gedMenu` (`ui/gedview.go`, or `edWire.menu` in `ui/gedfile.go` for file editors): undo / redo (editing in
  place), cut / copy / paste, expanding the fold bar, staging / unstaging / discarding this hunk, the same for the
  selected lines, Copy Line ("Copy Original Line" on the old side), find, previous / next change, Open Line in Editor,
  unified / full-file / ignore leading/trailing whitespace / soft wrap, select all, and paths (`pathItems`). It targets
  the spot where the right-click happened, which isn't necessarily the current tab, so every action works on d (soft
  wrap uses `ToggleWrapOf(d)`).
- Cut, copy, paste and select all go through `Diff.Run` to the same `InputCommand` as the Edit menu.
- On ⇧F10 / `KeyContextMenu`, `ContextMenu.input` computes `KeySpot` (read-only, without expanding folds), stores it
  with `SetSpot` and leaves the key to mygo, which opens the same menu.

### Expanding fold bars step by step

- `Collapse.open` records a `Reveal` keyed by the old-side first line of the unchanged run (`Top`: how many lines to reveal
  downward from the change above, `Bottom`: how many upward from the change below, `All`: the whole run).
- `linediff.FoldRows` leaves those lines out when folding, and also records `foldInfo` (`linediff.FoldInfo`) keyed by the `Fold` row's `Old` (the run's
  key, and whether it borders a change above / below).
- `Collapse().ExpandMore(i, dir)` reveals `FoldStep` (20) lines at a time; if no more than that remain, the whole run. Clicking the middle of the bar expands the whole run.
- The arrows (`foldArrows`) are drawn in the line-number cell; `foldZone` tells which one was clicked, and the hovered one gets a background (`hoverZ`).
- Right-click records `Spot.Fold`, and the menu offers "Expand 20 Lines Down / Up" according to `Collapse().Dirs`.

### Indent guides and sticky scroll

- Indent guides (`ged/guides.go`, `Style.Guides`): `guides.prep` determines on every paint how many cells one level is
  from `indentUnit`, and when editing in place finds the caret's block (the innermost guide on the caret line, plus the
  consecutive lines above and below that are indented deeper; only as far as the lines that can be painted when the
  caret is on screen, and remembered until the lines change when it isn't, see editor.md); `guides.paint` draws a 1 pt
  line per level starting at cell 0 of each cell's text (`Code.IndentGuide`; `ActiveIndentGuide` for that block). Blank
  lines look at the nearest non-blank lines within `guideScan` (200) lines above and below (taking the shallower one
  plus one level, but no deeper than the deeper one).
- Sticky scroll (`ged/sticky.go`, `Style.Sticky`; not provided when turned off in Settings): at most `stickyMax` (5)
  lines stick, and no more than a third of the view's height. `sticky.prep` asks the caller on every paint, for each
  side (in the unified view only the new side), which line sits below when k lines are stuck at the top (`rowLine`,
  searching downward past blanks facing the other side); on the UI side, `gedSticky` answers with `outline.Tree.Sticky`
  from `Doc.DiffStickyOutline(side)` (`DiffOutlineOf` parsed separately for each side, redone only when the buffer or
  version changes; while editing a large or slow-to-parse side in place it keeps the old tree until typing pauses, like
  the editor's `StickyOutline`). `sticky.paint` covers the top of that column with the editor background, line numbers,
  the laid-out line (first wrapped line only) and a 3 px fading shadow (`StickyShadow`); `sticky.input` adds a hover
  background, and a press scrolls to that line so it just appears below the lines still stuck.

### Ignore leading/trailing whitespace

- The window layout's `DiffTrim` (`Window.Lay`, a `workspace.Panels`; command `diff.ignoreTrim` / `ToggleDiffTrim`,
  saved in state.json) is passed to ged via `SetIgnoreTrim`, and `AlignTrim` matches lines with leading and trailing
  whitespace removed.
- A line that only changed whitespace is `Same`, but the two sides' text differs, so each side is painted with its own
  text; find uses `sameText` to decide whether the old side borrows the new side's results.
- `gedDiff` also passes it to `DiffModel.Attach`, so the model's own alignment before the first draw uses the same
  setting (`linediff.AlignTrim`).
- Changes and patches follow the visible `Hunks`, and a patch's context is taken from the copy it applies to, so hidden whitespace changes don't get in the way.
- The command is grayed out until ged has drawn the Diff (`UsingGed`).

### Go to line

`edit.goToLine` (⌃G), under `gedFind`, opens the Command Palette's ":" (`goToLine`). For a ged Diff, `lineItems` shows
the total line count from `DiffModel.View.LineCount()`, and `JumpHere` hands off to `DiffModel.View.GoToLine` (ged's
`Diff.GoToLine`) (the new side, or the old side
when the new side is empty; `rowOfLine` expands folds and `want` scrolls there).

### Tests

`internal/ui` (`gedview_test.go`):

- `TestGedDiff`: opens a Diff in a temp repo; checks folding, expanding by clicking a fold bar, the scroll wheel, and switching to full-file.
- `TestGedHunks`: previous / next change; Stage Hunk stages only that hunk.
- `TestGedSelect`: drag selection, ⌘C, double-click, Esc, J, paging.
- `TestGedLines`: drag to select lines, Esc, click one line and ⇧-click another, staging the selected lines stages only those two.
- `TestGedUnified`: switching to unified gives one column, previous / next change, clicking a deleted line's number
  selects the old side, staging the selected lines, then switching back to side by side.
- `TestGedEdit`: editing in place — the caret, typing, one-step undo, Return indentation, J being typed, composition, cut and paste, ⌘S saving to disk.
- `TestGedFoldScope`: the function shown on the fold bar.
- `TestGedWrap`: with soft wrap, long lines get taller and short ones don't, clicking the second segment places the caret, ↑ ↓ move within wrapped lines, turning it off restores.
- `TestGedFind`: ⌘F opens the bar, the match count, Return jumping to a match inside a fold expands it, Esc closes.
- `TestGedMenu`: right-click opens ged's menu, the recorded spot, no cut / paste when view-only, Copy Line (both sides),
  Stage Hunk from the menu stages only that hunk, ⇧F10 opens the menu and then picks Find.
- `TestGedFoldExpand`: the leading run has only an up arrow, clicking an arrow reveals 20 lines, a middle run has two
  arrows, the fold bar's context menu, no arrows when few lines remain, clicking the middle of the bar expands the whole run.
- `TestGedTrim`: after checking ignore whitespace in the menu, only the real change remains, and Stage Hunk stages only that line.
- `TestGedGoToLine`: ⌃G opens ":", and jumping to folded line 150 expands it and scrolls it into view.
- `TestGedOccurrences`: after selecting a word, identical words elsewhere on both sides are highlighted, but not the selected spot itself.
- `TestGedSplit`: drags the divider to 30%, the right side's text moves left with it without selecting text, double-click
  resets, then edits in place and places the caret (screenshot ged-caretline.png shows the caret line).
- `TestGedEditKeys`: real keys for ⌥↓, ⌘/, ⇧⌘K, ⌘], typing ( to get ), undo, then ⌥⌘F to replace one and Replace All
  (screenshot ged-keys.png shows the bracket box and whitespace, ged-replace.png shows the replace bar).

`internal/linediff`:

- `TestMyersLCS` / `TestHistogramAnchors` / `TestAlign` / `TestAlignHuge` (alignment), `TestFolded`, `TestWords`,
  `TestHunks`, `TestUnified` (single-column order and folding), `TestFoldReveal` (folding leaves out revealed lines).

`internal/ged`:

- `TestAlignTrim`, `TestExpandMore` (expanding the whole run when few remain), `TestOccurrences` (all-whitespace and
  multi-line selections aren't highlighted).
- `TestEditedLines` / `TestSetBufferTyping` (`ged/source.go`: inline edits carried into the line list).
- `TestChangedEnd` / `TestWordMoves` (the caret after undo, moving by word), `TestChangeAfter` (the change a fold bar finds).
- `TestEditCommands` / `TestAutoClose` / `TestEditCommandUndo` / `TestCommandLookup` / `TestMatchBracket` / `TestReplace`.
- Multiple carets (`ged/multi.go`): `TestMultiCursorCommands` / `TestMultiCursorTypeUndo` / `TestMultiCursorCopyPaste` /
  `TestSelectNextAddsCursor` / `TestSelectLargerSmaller` / `TestManipLines` / `TestCaseConversions` / `TestFindInSelection` /
  `TestNextChange`.

`internal/docs`: `TestHunkTracker` (the editor change bar's hunks), `TestDiffRevs` / `TestModelFollowsEdits` /
`TestModelInsert` / `TestModelDiagnostics` (the edit model).

Staging itself: in the `git` package `TestHunkPatchApplies` / `TestHunkPatchOneOfTwo` / `TestHunkPatchFormat` /
`TestLinesPatch`; in the `app` package `TestLinesEdits`, `TestDiffEditHeld` and the other `TestDiffEdit…` tests,
`TestPeekHunkAt` / `TestPeekRevert` / `TestPeekStage`; in the `ui` package `TestHunkOps`, `TestDiffEditUI`.

## The ged editor in file tabs

Every text tab uses ged too (the single-pane mode of `ged.NewEditor`, `ui/gedfile.go`): how it lines up with `Doc`'s
edit model, completion and hover, the change bars, keys and the context menu, folding and the minimap are covered in
[Editor widget (internal/ged)](editor.md#editor-component-internalged). Only one staging-related detail belongs here:
the peek card opened by clicking the line number of a changed line (`Style.GutterClick` → `EdMod.TogglePeek`); see
"Editor change bar and peek card" below.

## Editor change bar and peek card (`app/peek.go`, `ui/peek.go`)

The change bar next to the editor's line numbers can be clicked to see the original text of that hunk: click the change
bar (or a line number inside a changed hunk), or run the command `diff.peekHunk`, and a card pops up below the hunk.

- State and actions are in `app/peek.go`: `Peek` (the open card: which tab, which hunk), `DocHunks`, `HunkAt`,
  `TogglePeek`, `SyncPeek`, `PeekStep` (the card's ↑ ↓); the card is in `ui/peek.go` (`buildPeek`).
- Handling clicks: ged's `Style.GutterClick`. The card is one of the editor's popups (`edPopups`, see
  [editor.md](editor.md#completion-and-hover)) and is placed by `peekTop` / `peekRect` from `CharBox`.
- What the card can do:
  - Revert (`PeekRevert`: the edit from `docs.RevertHunkEdit`, applied to the buffer directly; ⌘Z undoes it, no confirmation).
  - Stage (`PeekStage`): the file must be saved first; the patch is computed from the raw bytes in HEAD and the file on
    disk, again through `ReplaceLines` + `HunkPatch`, with `git apply --cached`. If the index already has adjacent changes
    to this file, git may reject it, and the error is reported.
  - The card lists at most `peekMaxLines` (300) old lines; a hunk that replaced more ends with a line saying how many
    weren't listed and pointing to Open in Diff.
  - Open in Diff (`PeekOpenDiff`: unstaged preferred; sets `Doc.HunkLine`, which `gedDiff` takes as `edView.focusHunk`:
    it scrolls to the hunk containing that line of the new file (`HunkNav().AtLine`) — the Diff compares against the
    index, so the hunk index may differ).
- Hunks are computed by a `docs.HunkTracker` comparing `d.Base` with `d.Buf` (against HEAD; historical revisions against
  their parent commit); the change bar uses the same hunks. A tracker is kept per tab (the most recent `peekCacheMax`
  4). When the buffer changes it compares the previous text with the new one (common prefix / suffix), and re-diffs only
  the changed lines plus a few unchanged ones around them (`hunkPad`, 3) and the hunks they touch; it compares the whole
  texts only when the base changes, the buffer is replaced, a side is empty or the region passes 20,000 lines (every
  beat asks whether there are hunks; `TestTypingNoFullRecompute` checks typing never compares the whole file).
- The editor's hunks are recomputed as the buffer changes, and `SyncPeek` follows along: if the hunk disappears, the card
  closes; when the selection changes, if the caret lands at the start of a hunk (previous / next change, the card's ↑ ↓) the card follows it, otherwise it closes.
- The card is overlaid on the code (covering a few lines below the hunk). To insert it between two lines and push the
  code below down like VS Code does, ged's single-pane editor would need to reserve height between lines for the caller
  to draw in; it has no such hook yet.
