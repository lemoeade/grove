# Refactor plan: from feature pile to owned modules

Status: proposal, revision 2 (2026-11-28). Revision 2 incorporates an independent architecture review. Decisions D1,
D4 and D5 were made on 2026-11-29 (section 6). Nothing is implemented yet.

This plan is meant to be **structural, not cosmetic**. Every phase ends with the old structure deleted and a ratchet
test in `internal/arch` that fails if it comes back. Temporary scaffolding (struct embedding, forwarding fields) is
allowed *inside* a phase to keep PRs small, but must be gone before the phase closes; its use is itself counted by a
ratchet. User-visible behavior, shortcuts and the state.json format stay the same, with one explicit exception: the
editor-unification phase (5b) has a behavior-parity list where each difference is either closed or accepted and written
into the CHANGELOG (decision D4: port the caret margin and word-under-caret occurrences; accept the non-blinking
caret). Pure refactor commits use `refactor(scope): …`.

It is deliberately **not a rewrite**: the logic is migrated, not re-invented. Note, though, that the existing tests are
white-box (ui tests reference 271 distinct `App` members 3,425 times; `package app` tests reference `a.x` ~5,300 times),
so the safety net itself moves with every field move. Phase 0 therefore builds a stable test driver first (§4).

---

## 1. Diagnosis

Measured on `98a0001`, non-test code unless noted. History: 86 `feat` commits vs. 3 `refactor`. Counting scripts go into
`internal/arch` in phase 0 so every number below is reproducible.

### Root cause 1 — no ownership model: four "bag" structs

| Struct | Size | What is mixed in it |
|---|---|---|
| `app.App` | 171 fields (14 of them func fields), 1096 methods, 112 files, 35k lines | window plumbing, platform seams, workspace data, editor groups, file-tree view state, Git panel selection anchors, history panel, terminals, LSP client state, 6 dialog patterns, per-frame values written back by `ui`, deferred requests |
| `app.Repo` | 66 fields | git data + write queue + watcher + Git panel view state (`GitFold`, `CommitOpen`, `CommitMsg`, `Amend`…) + file tree (`Files`, `Expanded`, exclude caches) + terminals (`Terms`, `TermSel`, `TermStrip`…) + a back pointer to window settings (`set`) |
| `docs.Doc` | 127 fields, 12 `Kind`s | document model (buffer, encoding, disk state) + per-tab view state + derived caches + other subsystems' state (blame, lint, format, snippets, LSP outline) + per-kind payloads as optional fields. Mirrors are made by `Doc.Share` hand-copying ~30 fields (`docs/docs.go:693-723`) |
| `ged.Diff` | 100 fields, 234 methods, 12 files (`ged/view.go` 2,182 lines) | layout, rows, folding, highlighting state, selection, undo grouping, find, diff alignment — and the single-pane editor is the same struct in "plain" mode (two identical sides, every row `Same`; `ged/editor.go:35-43`) |

~320 `docs.Kind` checks outside `docs` (app ~190, ui ~100); adding a tab kind touches ~10 files.

### Root cause 2 — the editor stack: two widgets, several models, three engines

- Text: mygo `editor.Buffer`. Grove code calls `Buf.` directly 143 times in app/ui (+44 in docs), using only 12
  methods (`Version`, `Pos`, `Len`, `LineCount`, `String`, `Language`, `Slice`, `Edit`, `Offset`, `Line`, `Snapshot`,
  `LineEnding`). app also uses mygo `editor.Edit`, `Completion`, `Diagnostic`, `Inlay`, `DiffHunk`, `Language` types.
- `editor.State` (`Doc.St`) is not just "the selection". It is three engines Grove depends on:
  multi-cursor editing (`ui/gedfile.go:276-330` runs `St.Insert` / `St.Run`; ged only draws the extra carets),
  diagnostic position tracking across edits (`St.SetDiagnostics(version, …)`), and the insertion paths of completion,
  snippets, rename, conflicts, blame, stash and peek (16 app files call `St.Cursor/Select/Insert/GoTo/Run`).
- `ged` keeps its own copy of every line plus per-line arrays sized to the whole document (`lines`, `states`, `depths`,
  `rows`, `tops`, `etops`, `rowHunk`, `ged/view.go:154-233`); `ui/gedview.go:271 bufLines` copies the buffer on every
  change. Two undo-grouping mechanisms coexist (ged `undoGroups` and the buffer's own).
- `ged` draws the file editor only if the file is editable, not hex, not big, ≤ 50k lines, no blame, no conflict blocks
  (`useGedEditor`, `ui/gedfile.go:36-39`). Read-only files, versions, big files, hex, blame, conflicts, search editor,
  settings JSON and terminal text are still drawn by mygo `editor.View`: a **permanent production dual path**. The two
  paths already behave differently (caret margin, word-under-caret occurrences, caret blinking:
  `docs/architecture/editor.md`, "Only on mygo's editor").
- Diffs: model is mygo `editor.DiffState`, view is ged; mygo `editor.DiffView` remains behind `WORKBENCH_GED=off`.
  Markdown: `gmd`, with mygo `markdown.View` behind `WORKBENCH_GMD=off`.

### Root cause 3 — lifetimes are not modeled

- **Process**: `app.Windows` (`app/windows.go:36-56`: store, `lspHub`, quit flow, restore queue) plus 71 package-level
  vars in `app` (`Commands`, `CopyText`, `ReadClipboard`, `CopyFiles`, `LSPOptions`, `SignatureView`, `images`, `asks`,
  `Updates`, …).
- **Window vs. workspace**: one struct. `switchTo` builds a new `App`, hand-copies ~39 fields (incl. 5 counters) and does
  `*a = *n` (`app/workspaces.go:443`). Every new field is a latent bug if it is forgotten there; background jobs must
  capture `up := a.Update` (42 sites).
- **`workspace.State` (`a.St`) mixes four lifetimes**: global settings; per-workspace session; per-window layout
  (`Sidebar`, `SidebarW`, `BottomH`…, written directly by ui, `ui/view.go:47-52`); cross-window shared lists
  (`Recent`, `CommitMsgs`, `SearchHistory`, `TaskHistory`, synced by `syncShared`, `app/app.go:520`).
- Repo scope already exists and is fine (`Repo.gone()` is `r.ctx.Err() != nil`, `app/queue.go:185`). Most generation
  counters are "newer request supersedes older" (`lsps.gen`, `Search.gen`, `wtGen`, `Files.Gen`, `ProbGen`…), unrelated to
  workspace switching — they need a shared *latest-wins* tool, not deletion.

### Root cause 4 — layering inversions and an implicit UI protocol

- `docs` imports `ged`, `gmd` and mygo `ui` / `ui/editor`; hover content carries `func(*wui.Context)`
  (`docs/edit.go:95,101`). `search` imports `docs` only for encoding sniffing. `workspace` imports `lsp`. `app` imports
  `ged`, `gmd`, `render`, `fonts` and holds UI state machines (`popmenu`, `sidescroll`, `treetip`, drop geometry), keeps
  `ui.ListState` / `ui.Handle` / `ui.ScrollState` fields, and has an app→ui callback hook (`app.SignatureView`).
- The command registry is welded to the god object: `Run/Enabled/Why/Checked func(a *App)`, `Command.ed editor.Command`,
  `BindShortcuts(*ui.Context)` (`app/commands.go:56-67,783`).
- ui mutates state directly: 131 `a.X =` assignments in 28 files, plus ≥ 60 `d.X =` on documents and ≥ 16 `r.X =` on
  repos; 7 one-shot `FocusXxx` flags; ~15 "written back by ui every frame" fields read by keyboard dispatch
  (`RunKey`, `commands.go:770-778`).
- ui also calls state-mutating "per-frame sync" methods with no defined order: `EnsureFiles` (40 calls), `SnipTick`,
  `CompleteTick`, `LSPTick`, `SyncPeek`, `BindDiffEdit`, `AutoSaveTick`, `SyncMenu`, `SyncProblems`
  (`ui/tabs.go:540-543`, `ui/view.go:34-36`).
- 381 ui functions take the whole `*app.App`; ui calls 573 distinct `App` methods.
- `i18n` is used by `git`, `docs`, `workspace`, `watch`, `snippets`, `search`, `outline`. `i18n` is a dependency-free
  leaf, so this is a rule decision, not a structural defect (see phase 1).

### Module coupling inside `app` (measured)

Cross-module calls of `App`/`Repo` methods with the 112 files grouped by area (row calls column):

```
from\to   term  lsp search hist gitpanel repo tree editors shell
term         .    .     .    .       .    .    .     11    29
lsp          .    .     4    3       .    2    2     48    46
search       .    .     .    3       .    2    1     13    18
hist         .    .     1    .       .    5    1     23    37
gitpanel     3    .     .    4       .   81    9     48   118
repo         2    8     2    1      26    .   10     16    47
tree         6    1     .    1      15    4    .     39    39
editors     10    5     .    4       9   15    1      .    43
shell       38   26     1    8      21   21    9    121     .
```

Feature areas barely call each other; they call three hubs: *editors* (`CurrentDoc` 86, `AllDocs` 40, `RepoOf`,
`OpenDiff`, `OpenFile`, `RemoveDoc`…), *shell* (`Fail` 57, `SaveState` 54, `Log` 53, `Ask` 32, `UseRepo` 29,
`RepoFor` 27, `AskDanger` 24…) and *repo* (`RunOp` 24, `RefreshRepo` 11). `repo → gitpanel` (26) is the refresh
pipeline poking panel state; it becomes an explicit ordered step (§2.3).

---

## 2. Target architecture

```
cmd/workbench ── wiring only
internal/app            Process · Window · Workspace (composition roots) + command registry + refresh pipeline
internal/core       types only: Scope, Go/Latest, FocusTarget, Dialog, FrameInfo, frame phases — no aggregate interface
internal/app/<module>   editors · filetree · gitpanel · history · search · terminals · lspclient · problems · palette
                        (first as file groups inside package app with arch rules; physical packages only once proven)
internal/repo           Repo domain model + write queue + watcher (no view state)
internal/docs           Document + payloads + Tab/Selection types; no widgets
internal/text           Grove's text API (seam over mygo editor.Buffer under D1-A) + Edit/Diagnostic/Completion types
internal/textenc        encoding sniff/decode (out of docs; used by docs and search)
internal/ged            text-view core · diff layer · edit layer (multi-cursor, position tracking) over a line provider
internal/uikit          popmenu, side scroll, hover-tip timing, drop geometry: pure state machines owned by ui
internal/ui             ui functions take module state, not *app.App; selective sub-packages (§4 phase 7)
logic packages          git, files, search, lsp, termd, css, gmd, … unchanged except the inversions above
```

### 2.1 Lifetimes

| Object | Lives as long as | Holds |
|---|---|---|
| `Process` | the app process | `Windows` registry, shared store, `lspHub`, quit/restore flow, the platform seams currently in package vars (`CopyText`, `ReadClipboard`, `CopyFiles`, `LSPOptions`, image cache, updates), command table |
| `Window` | one OS window | `Win`, `Update`, per-window layout (from `St`), Output log, dialog stack, toast, credential prompts, palette history, `Session *Workspace` |
| `Workspace` | one opened workspace | repos, module state, session (from `St`), its own ctx |
| `repo.Repo` | a repo in the workspace | domain data, write queue, watcher, ctx (exists today) |
| `docs.Document` | while any tab shows it | text, disk state, payload, attachment slots |
| `docs.Tab` | one tab | selection, scroll/viewport, view attachments |

`St` is split by lifetime: global settings → `Process` store; shared lists (`Recent`, `CommitMsgs`, `SearchHistory`,
`TaskHistory`) → `Process` store (replacing `syncShared`); layout → `Window`; session → `Workspace`. The on-disk
state.json format does not change; only the in-memory owners do.

Persistence: `SaveState` (62 synchronous calls) becomes `MarkDirty()` + one save per frame, with an explicit `Flush()`
on quit, window close, workspace switch and in tests that read state.json.

### 2.2 Async

```go
// core
func Go[T any](s Scope, work func(ctx context.Context) (T, error), apply func(T, error))
type Latest struct{ … }                    // latest-wins: l.Go(s, work, apply) drops results superseded by a newer call
```

- `apply` always runs on the main thread. If the scope is dead or the ctx cancelled, it runs with `err = ctx.Err()`,
  so cleanup still happens (`blame.go:170-173` resets `BlameLoading` before its staleness check; `queue.go:192-196`
  completes queued ops with `git.ErrCanceled` so "Fetch All" proceeds).
- `Latest` replaces the hand-rolled generation counters (`lsps.gen`, `Search.gen`, `h.gen`, `wtGen`, `ProbGen`…).
- Ratchet: every `go` statement in `internal/app/...` outside `core` (not just `go func`, since `go helper()` exists,
  e.g. `watch.go:83`).

### 2.3 Module boundaries: narrow consumer interfaces + explicit pipelines

No aggregate `Env`. That would be the App under another name: ui alone calls 573 distinct methods and `editors` is the
biggest hub.

- **Interfaces are declared by the consumer.** Each module declares the few methods it needs (e.g. terminals needs
  `CurrentRepo()`, `OpenTermTab(…)`, `Notify`); the composition root satisfies them. `core` holds types only. Ratchet:
  methods per consumer interface (≤ 8).
- **Ordered work is written out, not dispatched.** `RefreshRepo`'s completion (`app/watch.go:127-189`) is a pipeline
  with intentional order: `lspReloadRoot → syncStashOpen → followRebase → setPlain → set/clearWorktrees →
  syncTagHistory → applyTreeDiff → syncDocs → syncChangeSel → (again) → readyStatus`. It becomes
  `Workspace.afterRefresh(r, delta)` in the composition root calling module hooks in that fixed order.
- **Prefer pull over push in immediate mode.** A module remembers the `repo.Version` / `doc.Version` it last
  reconciled and catches up when it next reads. Events only for genuinely unordered one-to-many notifications
  (`SettingsChanged`, `LanguageChanged`).
- **Commands.** Each module registers its commands with closures over its own state (`Run func()`), registered by the
  composition root in a fixed order so menus and `docs/shortcuts.md` stay stable. `Command.ed editor.Command` becomes a
  Grove editor-command ID once ged owns command execution (phase 5a).

### 2.4 UI ↔ app protocol and frame phases

A frame runs in defined phases, owned by the composition root:

1. `BeginFrame`: run queued actions; each module's `BeginFrame()` in fixed order — this is where today's `EnsureFiles`,
   `*Tick`, `Sync*`, `BindDiffEdit`, `AutoSaveTick` go.
2. Build the tree (ui reads state, calls methods; fills `FrameInfo`).
3. `AfterFrame` callbacks (things that need this frame's layout).
4. Swap `FrameInfo` (current → previous) for keyboard dispatch and next-frame reads.

Mechanisms:

| Mechanism | Replaces |
|---|---|
| `Dialogs` stack of `Dialog` values; `AskDanger` pushes a Confirm | `Confirm`+`ConfirmOpen`, 5 `Alert*`, `CloseReq`+`CloseOpen`, `Leave`/`ForceClose`, `Branch`, `WtDialog`, `RefDlg`, `CloneDlg`, `Cred` |
| `RequestFocus(target)` / `TakeFocus(target)` | `FocusDoc`, `FocusTree`, `FocusTerm`+`FocusTab`, `FocusHist`, `FocusRepl`, `Repo.FocusCommit` |
| `AfterFrame(func())` | `RemoveReq`, `MoveReq`, `RevealReq`, `treeSel` (re-select after the list is built) |
| async continuation (`core.Go` apply) | `revealLater` (select after the file list has loaded) |
| `FrameInfo` (previous/current) | `GitHover`, `FileHover`, `TreeSpans`, `TreeRootH`, `TreeRowH`, `TreeFocused`, `TermFocused`, `MenuKeyAt`, `TreeDragging`, `TreeDropCopy`/`TreeCopying`, `TreeDropNone`/`TreeNoDrop`, `LastBar` |
| module `BeginFrame()` | per-frame sync methods called from ui |

`PopMenu`, `SideScrolls`, `TreeTip`, drop geometry move to `internal/uikit` and are owned by ui. `app.SignatureView` and
the `func(*wui.Context)` hover bodies in `docs` are replaced by data the ui renders.

### 2.5 Document model

```go
type Document struct {           // shared by mirrors: replaces Doc.Share's 30-field copy
    ID; Root, Rel, Abs, Commit, Title string
    Text *text.Buffer; Base *text.Buffer
    Disk DiskState; Enc EncState; Load LoadState; Lang, Indent string; Locked bool
    Payload Payload               // one concrete type per kind
    ext  attachments              // typed slots, freed with the document
}
type Tab struct {                 // in docs (not editors): lspclient, history, snippets need it
    Doc *Document; Sel text.Selection; View Viewport; Pinned bool; Copy int
    ext attachments
}
func Ext[T any](owner extHolder, key *ExtKey[T]) *T  // modules keep only the key
```

- Payloads: `File`, `Version`, `Diff{Change, Model, Raw, Edit *Document}`, `Compare{Right, RightText, Snapshot}`,
  `Rebase`, `ReplacePreview`, `Search{Hits, Src}`, `TermText`, `Term`, `Settings`, `MDPreview{Source, Locked}`,
  `RefactorPreview`. Classification (`InMemory`, session, recent list) is a payload method.
- `Diff.Edit` (in-place diff editing) is a `*Document` reference that counts as "shown by a tab", so the file's
  document stays alive without the hidden file tab `BindDiffEdit` re-attaches today (`app/diffedit.go:41-66`).
  The visible pinned file tab stays (decision D5).
- Feature state lives in attachment slots, not in module maps keyed by ID (no per-frame lookups, no leak when a close
  event is missed): blame (history), lint (problems), format/snippets/completion/server outline (lspclient),
  markdown options and preview view (editors). Derived caches (outline, conflict blocks, markdown text, SVG) become a
  `docs.Derived` cache keyed by text version.
- `docs` imports no widget package and no mygo `ui`. ui dispatches on payload type in one file.

### 2.6 Editor kernel

- **`internal/text`** (D1): Grove's API over the buffer — the 12 methods actually used, plus Grove `Edit`,
  `Selection`, `Diagnostic`, `Completion`, `Inlay` types. Under D1-A it wraps mygo `editor.Buffer`; app/ui/docs touch
  only `text`. This is the seam that makes D1-B a later swap instead of a second migration.
- **ged split** (phase 5a): text-view core (layout, rows, folding, highlighting, caret/selection drawing) over a *line
  provider* (viewport reads, no whole-document copy; per-line state kept only where prefix-dependent, with an explicit
  per-line memory budget); diff layer (alignment, hunks, side-by-side/unified); edit layer (multi-cursor execution,
  undo grouping — one mechanism, position tracking for diagnostics/inlays/snippet stops).
- **One widget** (phase 5b): ged draws every text view. `Doc.St`, `EdSel`/`EdRange` sync, mygo `editor.View`,
  `editor.DiffView`, `editor.DiffState`, `markdown.View` and the `WORKBENCH_GED*` / `WORKBENCH_GMD` flags are deleted.

---

## 3. Ownership tables

Every current field gets exactly one owner. A phase closes only when its rows have moved.

### 3.1 `App` (171 fields)

| New owner | Fields |
|---|---|
| `Process` | `Windows`, `ownStore`, `Rend`, `RenderOpen`, `OnSettings`, `OpenSettings`, `OpenAbout`, `SettingsWin`, `LogDir`, `LastCrash`, `lsps.own` |
| `Process` seams (fake in tests) | `Trash`, `InFinder`, `OpenURL`, `Preview`, `ShowPath`, `OpenDialog`, `SaveDialog`, `clock`, `fgJobs` + package vars `CopyText`, `ReadClipboard`, `CopyFiles`, `LSPOptions`, `LSPSampleMem` |
| `Window` | `Win`, `Update`, `HasMenu`, `Slot`, `StateDir`, `Output`, `Toast`, `menuSig`, `Palette.History`, `Zen`, `zenWas`, `zenEsc`, `BottomMax`, `BottomTab` + layout part of `St` |
| `Window.Dialogs` | `Confirm`, `ConfirmOpen`, `AlertOpen`, `AlertErr`, `AlertTitle`, `AlertMsg`, `AlertDetail`, `CloseReq`, `CloseOpen`, `Leave`, `ForceClose`, `Branch`, `WtDialog`, `RefDlg`, `CloneDlg`, `Cred`, `credCache` |
| `Workspace` | `WsPath`, `WsRoots`, `Repos`, `Selected`, `home`, `watching`, `LastRefresh`, `ready`, `wsExclude`, `wsMod`, `Batch`, `Clones` + session part of `St` |
| `editors` | `Docs`, `DocSel`, `Ed`, `Grp`, `closed`, `nav`, `navPos`, `views`, `tabMRU`, `autoVer`, `Peek`, `StartFocus` |
| `filetree` | `Filter`, `FileSel`, `FileChosen`, `treeClick`, `ignoredOn`, `excludeOn`, `excludeWait`, `CompareSel`, `FileUndo`, `tree`, `follow`, `dwell`, `TreeYield`, `TreeClip`, `rowTips`, `dirInfos`, `Edit` |
| `gitpanel` | `GitSel`, `gitPrev`, `gitWt`, `gitWtDoc`, `gitStash`, `gitStashDoc`, `gitDir`, `gitDirDoc`, `WtExp`, `GitChosen`, `gitMulti`, `gitMultiDoc`, `gitAfter`, `wtShowOn`, `stashShowOn` |
| `history` | `HistAllSel`, `LocalHistPath`, `LocalRows`, `LocalSel`, `localUsage`, `HistQuery`, `HistAgent`, `HistFind`, `histTyping` |
| `search` / `palette` | `Search`, `Palette` (minus history) |
| `terminals` | `taskVer`, `agents`, `edTab`, `edRepo`, `Rename`, `paneSeq`, `pidWait`, `pidPolling` |
| `lspclient` | `lsps`, `olCache`, `syms`, `defWait`, `words`, `snips`, `snipCheck` |
| `problems` | `Probs`, `ProbSel` |
| ui-owned | `ChangeList`, `HistList`, `AllHist`, `FileList`, `OutList`, `LocalList`, `ProbList`, `HistField`, `SideScrolls`, `Menu`, `MenuShown`, `MenuByKey`, `TreeTip` |
| `FrameInfo` | `GitHover`, `FileHover`, `TreeSpans`, `TreeRootH`, `TreeRowH`, `TreeFocused`, `TermFocused`, `MenuKeyAt`, `TreeDragging`, `TreeDropCopy`, `TreeCopying`, `TreeDropNone`, `TreeNoDrop`, `LastBar` |
| replaced by mechanisms | `FocusDoc`, `FocusTree`, `FocusTerm`, `FocusTab`, `FocusHist`, `RemoveReq`, `MoveReq`, `RevealReq`, `treeSel`, `revealLater` |

### 3.2 `Repo` (66 fields)

| New owner | Fields |
|---|---|
| `repo.Repo` (domain) | `Name`, `Root`, `Status`, `Branches`, `Tags`, `Err`, `Loading`, `Loaded`, `LoadedAt`, `Plain`, `Extra`, `Worktrees`, `Linked`, `MainRoot`, `WtInfo`, `WtLoading`, `WtErr`, `wtGen`, `real`, `nested`, `StashFiles`, `Tasks`, `taskStamp`, `Hist` (data) |
| `repo` write queue | `Busy`, `Queue`, `running`, `ctx`, `stop` |
| `repo` watcher | `watcher`, `watching`, `wtWatch`, `WatchErr`, `LastWhy`, `again`, `hints` |
| `gitpanel` per repo | `GitFold`, `GroupToggled`, `CommitOpen`, `WtOpen`, `StashOpen`, `DirOpen`, `CommitMsg`, `Amend`, `amendKeep`, `amendMsg`, `msgPos`, `wtAuto`, `rebase` |
| `filetree` per repo | `Expanded`, `Files`, `Excluded`, `exclude`, `excludeKey`, `emptyRead`, `emptyAt` |
| `terminals` per repo | `Terms`, `EdTerms`, `TermSel`, `TermStrip`, `TermShown`, `termNum`, `termsInit`, `savedTerms` |
| deleted | `set` (settings passed explicitly), `FocusCommit` (focus mechanism) |

Per-repo module state uses the same attachment-slot mechanism as documents (`repo.Ext(key)`), freed with the repo.

### 3.3 `docs.Doc` (127 fields)

| New owner | Fields |
|---|---|
| `Document` | `Root`, `Rel`, `Abs`, `Commit`, `Title`, `Buf`, `Base`, `BaseSum`, `NoBase`, `BasePending`, `Mtime`, `Size`, `Mode`, `Enc`, `ForcedEnc`, `Lossy`, `Broken`, `Loading`, `SlowLoad`, `Big`, `Hex`, `HexTotal`, `Info`, `Gone`, `Submodule`, `Conflict`, `Locked`, `ReloadAt`, `ReloadQueued`, `Bitmap`, `Lang`, `Indent`, `mod*` (5) |
| payloads | `Kind`→type; `Rebase`; `ReplaceVer`, `ReplaceText`, `ReplaceHunk`; `Hits`, `SearchSrc`, `SearchLines`; `Right`, `RightText`, `Snapshot`; `Change`, `DiffSt`→Grove diff model, `Raw`, `EditDoc`, `ImgDiff`; `Pane`, `Lines`, `Snap`; `TermNum`; `MDSource`, `MDLocked` |
| `Tab` | `Pinned`, `Copy`, `Img`, `Pending`, `Top`, `Preview`, `Anchor`, `AnchorLine`, `OutlineSt`, `OutlineSeen`, `OutlineSyms`, `OutlineCur`, `OutlineSel`, `StickyCur`, `ToHunk`, `HunkLine`, `GedFocus`, `Rest`, `Wrap`, `cursor`, `EatText` |
| `Tab` view attachment (ui) | `Ged`, `Ed`, `EdCompl`, `EdTip`, `EdOut`, `Occur`, `MDView` |
| `docs.Derived` | `mdText`/`mdVer`/`mdOK`, `svg*` (5), `cf*` (3), `ol*` (6), `dol*` (3) |
| attachments of other modules | blame (`ShowBlame`, `Blame`, `BlameErr`, `BlameFor`, `BlameLoading`, `BlameInlay`) → history; `Formatting`, `FormatWarned`, `Snip`, `SnipOffer`, `srvTree`, `srvVer` → lspclient; `ProbBuf`, `ProbGen` → problems; `MD` → editors |
| deleted in 5b | `St`, `EdOn`, `EdSel`, `EdRange`; `Gen` → `core.Latest` per document |

Because phase 5b runs before phase 4, the "deleted in 5b" fields never move.

---

## 4. Phases

Each PR passes `gofmt`, `go vet`, `go test ./...`, `go test -race -timeout 30m ./...` and a screenshot comparison
against the phase-0 baseline, and lists uncapturable UI for manual testing (system menus, native dialogs, vibrancy, IME,
`TextCaret`, context-menu placement, native drag and drop). A PR that moves fields must not change assertion semantics.

| # | Phase | Work | Gate | Depends on |
|---|---|---|---|---|
| 0 | Guardrails | (1) Baselines: test timings, full `WORKBENCH_SHOT` set, `tools/measure` idle + allopen (focused and unfocused), startup, `typingcost_test.go`, big-file timings (`WORKBENCH_MEASURE=1`). (2) `internal/arch`: counting scripts for every §5 metric (go/types based, not regex) + ratchets. (3) **Test driver** `internal/uitest` (open file, current document, wait for condition, dialog assertions, repo state, keyboard to focus target) and migrate tests to it where they reach into fields, so later moves change the driver, not 150 test files. Module tests keep the real App + temp git repos; only `Services` are faked | baselines committed; ratchets green; driver used by ui tests for state access | — |
| 1 | Layering (narrow) | `internal/textenc` out of `docs` (search ↛ docs); `workspace ↛ lsp`; delete the mygo Diff and Markdown fallbacks (`restingDiff` `ui/caret.go:109` and its 4 call sites, `ui/gmdview.go:22`, `gedOn`, `gmdOn`). Write down the rule "logic packages may depend on the `i18n` leaf"; typed git errors are optional | `go list` shows the two inversions gone; no `WORKBENCH_GED` / `WORKBENCH_GMD`; no `editor.DiffView` / `markdown.View` call | 0 |
| 2 | Lifetimes (embed first) | `type App struct{ *windowPart; *Workspace }` with `Process` extracted; `switchTo` swaps the `Workspace` pointer — field promotion keeps call sites and ~8,800 test references compiling. Then: `St` split by lifetime, `MarkDirty`/`Flush`, `core.Go` + `Latest`, port all `go` statements, package-level seams into `Process` | no `*a = *n`; `switchTo` copies nothing; no hand-rolled generation counters; no `go` outside core; package-level mutable vars ≤ (count of true constants); embedding removed before close (promoted-field uses counted to 0) | 0 |
| 5a | ged internals | Inside `internal/ged` only, parallel to 2: split `Diff` into view core / diff layer / edit layer; line provider; multi-cursor execution, single undo grouping, position tracking for diagnostics/inlays/snippet stops; `internal/text` seam and migrate the 143 app/ui `Buf.` calls and mygo `editor.*` type uses onto it | `ged.Diff` replaced by three types each ≤ 40 fields; no whole-document per-line arrays except within an explicit bytes-per-line budget; app/ui reference no mygo `editor` type except via `text`; big-file and typing benchmarks no worse than baseline | 0 |
| 3 | UI protocol | Frame phases + module `BeginFrame` hooks; dialog stack; focus requests; `AfterFrame`; `FrameInfo`; `uikit`; replace `SignatureView` and `func(*wui.Context)` hover bodies with data | ui writes no app/docs/repo field (go/types count, any receiver); one dialog mechanism; app imports mygo `ui` only for key/modifier types | 2 |
| 5b | One editor widget | Remove `useGedEditor` conditions one per PR series: read-only & versions → settings / search editor / terminal text → blame → conflicts → hex → big files & the 50k limit; then delete `St` and every mygo editor widget. Work from the parity list (D4) | `useGedEditor` and `restingEditor` gone; zero uses of mygo `editor.View` / `DiffState` / `State`; no `WORKBENCH_GED_EDITOR`; parity list closed; focused-state memory measured (expected to drop: ged's caret does not blink) | 3, 5a |
| 4 | Document model | `Document` + payloads + `Tab` + attachments + `docs.Derived`; `Doc.Share` deleted | `docs` imports no ged/gmd/mygo ui; payload types referenced by ≤ N files (dispatch + owners); Doc fields per §3.3 | 5b |
| 6 | Modules | Inside package `app` first: file groups per module with arch rules (no cross-module references except declared consumer interfaces); explicit `afterRefresh` pipeline; commands registered per module. Order by coupling: terminals → lspclient → search → history → problems → palette → filetree → gitpanel → editors. Physical packages only where the arch rule is already clean. Repo fields move with their module; `repo` becomes a package | per module: no fields/methods on Window/Workspace/Repo; consumer interfaces ≤ 8 methods; `App`-root ≤ 25 fields and each sub-struct ≤ 25; `danger_test.go`, `syscalls_test.go`, `TestShortcutDoc`, `TestCatalog` scan the new layout and stay green | 2, 3 (4 for editors) |
| 7 | UI narrowing | ui functions take module state instead of `*app.App` (enforced by arch); split into sub-packages only where there are no sideways calls (terminal, settings, history panel, palette); `ui/kit` for shared widgets | ui functions taking `*app.App` ≤ 10 (composition); source-scanning tests (`TestIconSizes`, `TestVisualConsts`, `TestButtonSizes`, `TestAccessLabels`) cover all ui packages | 6 |
| 8 | Docs & conventions | Rewrite `architecture.md`, `architecture/app.md`, editor/staging/state pages; AGENTS.md recipes (new action, dialog, async, focus, attachment, frame hook); remove this file | docs describe only what exists | 7 |

**Phase 0 progress** (branch `refactor/phase0-guardrails`): `internal/arch` with `TestRatchet` and `baseline.json` is
in; `internal/uitest` is in, `newUI` is built on it, and ui tests read document text / caret / selection, readiness,
settings and window layout through it. Still open in phase 0: the rest of the ui tests' direct field access (counted by
`uitest/app-field-refs` and `uitest/docs-field-refs`), and the baselines (screenshots, `tools/measure`, startup, typing
cost, big-file timings), which need an idle machine and a real workspace.

**Phase 1 progress**: leaf packages `internal/textenc` (encoding detection, so `search` no longer imports `docs`) and
`internal/langserver` (the server catalog, so `workspace` no longer imports `lsp`) are in; the mygo Diff view
(`editor.DiffView`, `WORKBENCH_GED`), the mygo Markdown preview (`markdown.View`, `WORKBENCH_GMD`), `restingDiff`,
`diffsep.go` / `difftint.go` and dead code found by `deadcode -test` are removed. Left for 5a/5b: mygo's
`editor.DiffState` is still the Diff model, and `Doc.UsingGed()` still splits hunk lookups between ged and
`DiffState` before the first frame; `WORKBENCH_GED_EDITOR` goes with phase 5b.

**Phase 2 progress**: `App` is `struct{ W *Window; Ws *Workspace }` (the embedding used while moving fields is gone: every use names its part, `a.Ws.Repos` / `a.W.Update`, and `app/embeds` is 0); `switchTo` builds a new `Workspace` and swaps the pointer
(no `*a = *n`, `Repo.set` re-pointing is gone), and `Close` cancels the workspace's ctx and stops its debouncers.
`internal/core` has `Scope`, `Go`, `Do`, `Spawn`, `Latest` / `GoLatest` and `Running`; every `go` statement in
`app` goes through it (`app/go-stmts` = 0). `core` lives at `internal/core` so `docs` and `files` can use `Latest`:
`Doc.Gen`, `files.Tree.Gen` and every "only the last request" counter in `app` are `core.Latest`; the per-switch
counters `lsps.gen` / `Search.gen` became `wsScope(a).Alive()` checks; `gen-fields` (now: integer gen/seq fields that
something increments) is 0. Version stamps that are not invalidation counters were named for what they are
(`Problems.Ver`, `Doc.ProbVer`; pane IDs are `Window.lastPane`). 54 of the 83 `Spawn` sites moved onto `Go` / `Do` with a
scope (`repoScope` / `wsScope` / `keepScope`); the 29 left report back several times, free memory after reporting, never
report back, or feed a parent goroutine, and say so in a comment. `St` is gone from `App`: process-wide state is `Window.Shared` (one copy per process, `CloneDir` moved into it),
the layout is `Window.Lay` (`workspace.Panels`, which `State` embeds so the disk format is unchanged), the repos added /
removed are `Workspace.Added` / `Hidden`, and the session a workspace was opened with is `Workspace.saved`; `App.state()`
assembles a `workspace.State` only for saving. Package-level variables that are written after `init` are counted by `pkg-vars-written/app` / `ui` (21 / 25). Per-window
UI state that sat in ui globals (signature card height, start page row counter, image drag and focus request) moved to
`ui.winState` (`a.W.View`) and `docs.ImgView`. What is left is process-wide by design and stays as package state: the
keymap (bound to the package-level command table), local history stores, the Markdown image cache, the askpass
registry, once-per-process flags, the settings window's state (one settings window per process), theme-keyed drawing
caches, and test switches. **Phase 2 is closed.** `SaveState` became `MarkDirty` (one coalesced
`Flush` per frame through `a.Update`) plus explicit `Flush` on window close, workspace switch, abandoned quit and in tests;
the process-wide part of `St` is `workspace.Shared`, embedded as a pointer that every window shares (`syncShared` is
gone; on-disk format unchanged). Package-level seams (clipboard, image fetch, termd start,
LSP options / memory sampling / orphan cleanup, update hooks) and tunables (timeouts, delays, caps, `LSPSpecs`,
`LsFiles`) are fields of `app.Process`; each window holds a copy
(`Window.Proc`) and tests start from `app.System.Offline()`.

**Phase 5a progress**: `ged.Diff` is `struct{ diffLayer; viewCore; editLayer }` (21 / 38 / 25 fields; `viewCore`
embeds `wrapState` and `dwellState`, `editLayer` embeds `findState`), and 81 methods moved from `*Diff` to the
narrowest layer they touch. Lines come from the buffers through `SetBuffer` / `SetBuffers` (`ged/source.go`): ged
reloads only when a version moves and splices its own edits into the existing lines, so typing no longer copies the
whole document twice per keystroke (once in `linesOf`, once in ui's `bufLines`); the per-line budget is written down
there. Multi-cursor execution, undo grouping across cursors and position tracking for diagnostics / inlays / snippet
stops still run on mygo's `St` (`edMulti` in `ui/gedfile.go`); they move into ged in 5b, together with deleting `St`,
because a second implementation next to `St` would have no user until then. A rope-backed provider (no line copy at
all) waits for D1-B. The `internal/text` seam is in: aliases of mygo's editor data types and their constants
(generated by `internal/text/gen.go`) plus wrappers for the constructors, and every use in `app`, `ui`, `docs`,
`highlight`, `gmd` and `cmd` goes through `text.` (the arch metric `mygo-editor/text-types` is gated at 0). Under D1-A
the `Buf.` method calls stay as they are (they are calls on `text.Buffer`); they shrink in 5b when the editor widget
owns editing, and become a real interface only with D1-B. What is still named from mygo's `editor` package outside ged
is the widgets (`View`, `State`, `DiffState`, `Theme`, the find / go-to-line bars) and command-ID strings, which 5b
removes. 5a is closed.

**Phase 5b progress**: `St` is deleted. `docs/model.go` is Grove's own edit model on `Doc` (selections with the primary
last, read-only, diagnostics, label, diff base, editor options), behind the API in `docs/editing.go`. Positions are byte
offsets stamped with the revision they were set against and rebased lazily on read by a common prefix / suffix diff, so
edits from formatting, undo, language servers and reloads move carets and diagnostics without hooks into every writer.
Multi-cursor execution and undo grouping moved into ged (`ged/multi.go`); without a view `Doc.Exec` runs only Undo /
Redo / Select All on the buffer. The arch metric `docs/st-refs` is 0. mygo's `DiffState` is gone too: the line diff
moved out of ged into `internal/linediff`, `docs.DiffModel` replaces `Doc.DiffSt` (it asks ged through a `DiffView`
once ged has drawn, and aligns with `linediff` itself before that, so `Doc.UsingGed` no longer splits two
algorithms), and `docs.HunkTracker` replaces the editor change bar's incremental `DiffState`. The arch metric
`mygo-widgets` is 0. Memory (tools/measure, 1440×880, four runs each, steady-state medians): before 98.3 MiB blurred /
97.4 MiB focused, after 98.2 / 98.2, so idle memory is unchanged. A focused window measured in the background draws no
caret frames in either build, so the drop expected from ged's non-blinking caret needs a manual run with Grove frontmost.

**Phase 4 progress** (closed; `-race` green): `docs` imports no `ged`, `gmd` or mygo `ui` (the `docs → ged` / `docs → gmd` inversions are
gone). Widget state moved out of `Doc` into attachments (`docs/ext.go`: `ExtKey[T]`, `Ext`, `ExtIf`; path-bound keys
rebuilt after a rename): ui's per-tab `tabView` holds the ged views and their sync bookkeeping (`Ged`, `Ed`, `EdSel`,
`EdRange`, `EdOut`, `GedFocus`, `EatText`), the outline sidebar state, the image view (`Img`), decoded bitmaps, the
SVG preview parse, `MDView` and the rebase list; app's Markdown options (`MD`) are an app attachment. `Bitmap` became
`docs.Image` (bytes + size; decoding is the UI's). `app` talks to the views through `docs.Finder` / `EditorView` /
`DiffView`. `Doc` is split: `*Document` (embedded) holds what belongs to the file (path, buffer, base, disk and encoding
state, language / indentation, the text-derived caches, the model's read-only / label / diff base) and is shared by
mirrors (`docs.Mirror`); `Doc.Share` and its 30-field copy are gone, `relink` only replays pending jumps (`Doc.Follow`),
and derived caches key on the buffer pointer instead of `xxOK` flags. Path-bound attachments are stamped with the path
they were built for. The other modules' state is in app attachments too: `BlameOf` (shown, result, error, key, loading, inlay;
`BlameKey` moved to app), `FormatOf` (running, warned), `lintOf` (the buffer and version last linted), `SnippetsOf`
(active session, offer) and `PopupsOf` (completion list and hover / signature tip, with `CloseCompl` / `CloseTip` /
`ShowTip`; `showCompletions` replaces `Doc.ShowCompletions`). The LSP outline (`srvTree`, `srvVer`) stays with the
document (in `docs.Derived`, below) because `Doc.Outline` merges it. ui tests read these through `uitest` accessors.

Payloads and derived caches: each in-memory kind's fields are one value struct on `Doc` (`docs/payload.go`):
`Replace` (`ReplaceInfo`: version, replacement, hunk), `Search` (`SearchInfo`: hits, source, context lines), `Compare`
(`CompareInfo`: right path, clipboard text), `Side` (`SidePreview`: source tab, locked) and `TermText` (`TermTextInfo`:
pane, time); `Rebase` was already a `*RebasePlan`. `Lines` stays on `Doc` because terminal snapshots, the settings JSON
and the search editor all set it. Deviation from §3.3: the Diff fields (`Change`, `DiffModel`, `Raw`, `ToHunk`,
`EditDoc`, `ImgDiff`, `HunkLine`) stay on `Doc` rather than becoming a `Diff` payload: Diff, Compare, Replace preview and
local-history compare all use them, and `Change` is the identity of version and diff tabs across about 80 files, so a
payload would not narrow anything. The arch metric `docs/payload-files` (20: the opening modules, tab load / close
dispatch, and the drawing code) is the gate and may not rise. `docs.Derived` (`docs/derived.go`) holds the
text-derived caches in `Document` (Markdown source, conflict blocks, parsed and server outline), and the Diff outline
cache is `Doc.dol` (`diffOutline`). `fields/docs.Doc` went from 106 to 33.

**Phase 6 progress**: modules live inside package `app` as file groups listed in `internal/arch/modules.go`
(`AppModules`: name, files, state types). Each module's state is one struct on `Workspace` and/or `Repo`
(`Workspace.Term Terminals`, `Repo.Term RepoTerms`, ...); only the module's own files touch its fields, and the arch
metric `modules/cross-refs` (references to a module's state fields from other `app` files, starting at 0) keeps it that
way: the rest of `app` goes through methods (`TermHasFocus`, `selectIdleTerm`, `RepoTerms.restore`). ui tests read
module state through `uitest` accessors (`TermTabs`, `EdTerms`, `TermSel`, `TermRename`); ui itself may still reach in
until phase 7. Each module registers its commands from its own file (`termcommands.go`: `termKeyCommands`, which stay
first so terminal keys win `RunKey`, and `termMenuCommands`); `buildCommands` splices them in at their old positions,
so menus and `docs/shortcuts.md` don't change. Done: terminals; lspclient (`lspState` also holds the workspace symbol
index, completion words and snippets; `lspcommands.go`); search (`SearchState`, `searchcommands.go`); history (`Workspace.Hist HistPanel` for the panel's search box,
all-repos selection and local-history path mode, plus each repo's `History`; ref history, `inHead` and the rebase
range checks moved to `histref.go`; `syncRefHistory` handles both tag and worktree refs; `histcommands.go`); problems (`Problems`, which now holds the
PROBLEMS selection `Sel`; anchoring, dropping a server's problems and replacing one file's are its methods;
`probcommands.go`); `format.go` and the format command belong to lspclient. palette (`PaletteState` and the unopened-file outline cache
`olCache`; the language features that borrow the palette — definitions, references, rename, code actions — go through
`showDefs` / `askRename` / `askActions`; `palettecommands.go`). filetree (`Workspace.Tree TreeState`: filter, cursor `Sel` and
multi-select `Chosen`, clicks and drags, hidden-files state, file undo, copied files, the name being typed, row cache and
tips; the hover / focus / drag reports moved from `frame.go` to `tree.go`; `treecommands.go`). ui tests read it through
`uitest.TreeSel` / `TreeChosen` / …, which took 87 field references out of the tests. gitpanel, workspace part (`Workspace.Git GitPanel`: selection and
multi-select, the selection parked on a worktree / stash / untracked directory, the expanded worktree, where the selection
lands after an action, the last applied show toggles; `gitcommands.go` holds the commit box and change-list keys). Its per-repo part is `Repo.Panel RepoPanel` (fold, toggled groups,
open worktree block / stashes / untracked dirs, the commit box); saving it into the session and restoring it are its
methods, and `commit.go` joins the module. The interactive rebase plan (`Repo.rebase`) stays on `Repo`: it outlives the
wizard and is an operation, not panel state. editors (`Workspace.Editor EditorState`: the focused group's tabs `Docs` / `Sel`,
the split tree `Ed` and focused group `Grp`, closed tabs, ‹ › history, preview-tab views, ⌃Tab order, Peek, and the
"after a pause" autosave timers, whose code moved from `settings.go` to `autosave.go`); other files ask for the focused
group with `FocusedGroup()`, and ui tests use `uitest.Docs` / `DocSel` / `EdRoot` / `PeekDoc`. The refresh pipeline is explicit: `RefreshRepo`'s callback puts the new
state into `Repo` and calls `afterRefresh(r, refreshDelta)`, which runs the module hooks in their fixed order
(`watch.go`). Field grouping: `Window` (36 → 23: `Host` for the system hooks tests replace, `Main` for what main hands
the window), `Workspace` (35 → 25: `Zen`, `Quit`, `Net`, `life`; `olCache` moved into `PaletteState`), `Repo` (47 → 24:
`Wt`, `Tree`, `Ops`, `bg`; `StashFiles` moved into `RepoPanel`) and `History` (39 → 22: `Exp`, `At`, `src`, `want`). The arch
metric `app/big-structs` (structs among `App` / `Window` / `Workspace` / `Repo` and those hanging directly off them with more
than 25 fields) is 0.

**Phase 3 progress**: frames run in three phases (`BeginFrame` / `EndFrame` / `AfterFrame`). Every modal is one item on the
window's dialog stack (`Window.dialogs`; `ShowDialog` / `Dismiss` / `Top[T]`), which replaces the per-dialog "open"
flags. Keyboard hand-offs are one focus request slot (`RequestFocus` / `TakeFocus`) instead of a flag per target. Per-window
and per-tab view state that sat in ui package vars, and the ui-only parts of `Workspace` and `Window` (menu, tree tooltip,
side-list scroll states, tree row positions and drag cursor flags, title bar), live in `ui.winState` / `ui.wsView`
(`winOf(a)` / `wsOf(a)`, reset when `a.Ws` changes). The menu, side-scroll and tooltip state machines moved to
`internal/uikit`, and key labels to the leaf `internal/keys`. What the UI reports about a frame goes through methods
(`HoverGitRow`, `NoteTreeFocus`, `NoteTreeDrag`, ...). List and input-field widget state (`ListState`, `Handle`,
`ScrollState`) is ui-owned too; when `app` needs a list scrolled or a ⇧-range extended it files a list request
(`ListDo(ListFiles, ScrollIntoView, row)`), which the UI applies when it builds that list (`TakeListReq`). Widget
bindings get their pointers only from app binding accessors (`app/bind.go`: `ListSel`, `SearchInputs`, per-dialog `Inputs()`,
`PanelSize`, `SettingsInput`, ...), every other change is a named method, and view-only fields (multi-line search editors,
palette pointer tracking, inline-input lifecycle, per-group and per-repo strip state) moved to `wsView`, so
`ui/state-writes` reached 0. `app` no longer touches `wui.Context` or widget state: window shortcuts are a list the UI
registers (`WindowKeys`), the refactor preview's list state is ui's (`RefactorSel` is the selected row), and
`SignatureView` and the `func(*wui.Context)` hover bodies are replaced by data (`docs.Tip.Body`: `app.HoverTip`,
`app.SigTip`) that the UI renders. `app` imports mygo `ui` only for key / modifier types and plain data (`Selection`,
`Font`, `Color`, decoded images); the gate is read that way. **Phase 3 is closed**; the remaining `ui/docs-writes` belong
to 5b / 4 as noted. The metric
"ui writes to fields of app/docs/repo types" is measured in two parts: `ui/state-writes` (fields of `app` types, 372 when
phase 3 started, now 0) and `ui/docs-writes` (fields of `docs` types: 157, mostly view attachments on `Tab` and
`St`; they move or go away in 5b and 4). `ARCH_DEBUG=1` lists each write.

Order: **0 → 1 → (2 ∥ 5a) → 3 → 5b → 4 → 6 → 7 → 8.** Phase 2's embedding step is the highest-value, lowest-risk
first move. Within phase 6, terminals / lspclient / search / history are independent and can proceed in parallel.

Gate cadence: `tools/measure` needs ≥ 60 s of machine idle and can't run per PR, so memory/startup are **phase gates**;
`typingcost_test.go`, big-file timings and screenshot comparison are **PR gates**.

---

## 5. Ratchet metrics (`internal/arch`, go/types based)

"Today" is the value `internal/arch` measured when phase 0 started; `internal/arch/baseline.json` is authoritative from
then on. Not yet measured by `TestRatchet`: cross-module references (added in phase 6), dialog mechanisms (phase 3),
payload-type references (phase 4) and promoted-field uses through the embedding (phase 2); each is added when its
phase starts.

| Metric | Today | Target | Anti-gaming note |
|---|---|---|---|
| fields per struct on the window/workspace roots | 171 (one struct) | ≤ 25 each | per struct, not total |
| methods on the root structs | 1096 | ≤ 80 | plus methods per consumer interface ≤ 8 |
| cross-module references (by file group / package) | matrix §1 | only via declared interfaces | |
| `Repo` fields | 66 | domain + queue + watcher (~36) | |
| `Doc`/`Document` fields | 127 | ≤ 40 | |
| files referencing `docs.Kind` or a concrete payload type | 56 files (Kind only so far) | dispatch file + owners | type assertions count too |
| ui writes to fields of app/docs/repo types (any receiver, incl. via pointers) | 513 | 0 | measured as `ui/state-writes` (app types) and `ui/docs-writes` (docs types) |
| ui functions taking `*app.App` | 371 | ≤ 10 | |
| `go` statements in `internal/app/...` outside core | 83 | 0 | all `go` statements, not `go func` |
| hand-rolled generation fields (app, docs, files) | 26 | 0 (only `core.Latest`) | |
| package-level vars in app/ui | 119 (app) / 191 (ui) | seams in `Process` only | |
| `ged.Diff` fields / methods | 101 / 234 | split, each type ≤ 40 fields | |
| direct `Buf.` calls and mygo `editor.*` type uses in app/ui | 182 / 1549 | 0 (via `internal/text`) | |
| `useGedEditor` conditions; `restingEditor` / `restingDiff` call sites | 10 / 5 | 0 | counts the branch, not just the env var |
| uses of mygo `editor.View` / `DiffView` / `DiffState` / `editor.State` / `markdown.View` | many | 0 | |
| dialog mechanisms | 6 | 1 | |
| inversions: docs→ged/gmd/mygo ui, search→docs, workspace→lsp | yes | no | |
| scaffolding: promoted-field uses through the phase-2 embedding | — | 0 at phase close | |

---

## 6. Decisions

D1, D4 and D5 were decided on 2026-11-29, each as recommended. D3 keeps its default until a module boundary is proven.

- **D1 — text model: A.** `internal/text` wraps mygo `editor.Buffer`; app/ui/docs go through the seam only (the
  `Buf.` call count is a ratchet). *B* (Grove's own buffer: piece table/rope, undo, versions behind the same seam) stays
  open as a contained follow-up swap, to be reconsidered after 5a with measured buffer costs (the `Modified`
  workaround in `Doc` is the known hotspot). Choosing B later must not change the seam's API.
- **D4 — editor behavior parity (5b): port two, accept one.** Today mygo-drawn views have a 5-line caret margin,
  word-under-caret occurrence highlighting and a (resting) blinking caret; ged has reveal-only scrolling,
  selected-text occurrences and no blink. Decided:
  - port the 5-line caret margin to ged (all editor surfaces, including diffs in edit mode);
  - port word-under-caret occurrence highlighting to ged, alongside its existing selected-text occurrences;
  - accept no blink: ged's caret stays steady. Record it in the CHANGELOG ("## Unreleased") in the PR that removes the
    last mygo editor view, and note the focused-state memory change measured in the 5b gate.

  Any further difference found while working through 5b is added to the parity list and needs its own decision; it is
  not silently accepted.
- **D5 — in-place diff editing: keep the visible tab.** Editing inside a diff still opens a visible pinned file tab (no
  behavior change). Only the mechanism changes: `Diff.Edit` holds the `*Document` and counts as "shown by a tab", and
  the per-frame hidden re-attach in `BindDiffEdit` (`app/diffedit.go:41-66`) is deleted.
- **D3 — package layout (default, not yet decided).** Module packages under `internal/app/<module>` once boundaries
  are proven, or top level `internal/<module>`. Decide at the start of phase 6.

## 7. Risks

- **Address stability in immediate mode.** `SideScrolls` is keyed by `*ui.ListState`; `ui.Handle`s and list states must
  live in long-lived structs. Moving them can silently reset scroll/focus. Mitigation: phase 3 moves them into ui-owned
  structs once; interaction tests (`treewheel_test.go` etc.) plus screenshots on every PR.
- **Workspace switch semantics.** State that deliberately survives a switch (Output, alerts after a cancelled operation,
  palette history, LSP manager) is listed on `Window`/`Process` in §3.1; switch tests and `TestStateSessions` are phase-2
  gates.
- **State persistence timing.** Moving from 62 synchronous saves to per-frame saves changes when state hits disk;
  `Flush` points and `TestStateMigration` / `TestStateSessions` / `TestStateDocKeys` are gates for phases 2, 4, 5b. Session
  cursor/scroll/fold data keep their on-disk representation; the conversion to `text.Selection` is lossless and tested.
- **Keyboard dispatch.** `RunKey` depends on per-frame focus facts; the frame phases (§2.4) define when they are valid.
  After 5b, re-verify that custom shortcuts still take mygo default editor keys away and that `TestShortcutConflicts`
  holds per dispatch context.
- **Memory.** Splitting caches can duplicate data and frame-path indirection adds allocation. Phase gates: idle ≤ 100 MB
  (focused and unfocused), allopen ≤ baseline; PR gate: `typingcost_test.go`.
- **Scale.** 5a, 5b and 6 are the largest; each is split per layer / per removed condition / per module so every PR is
  reviewable and revertable on its own.

## 8. Out of scope

`git` internals, `files`, the `search` engine, `lsp` client internals, `termd`, `css`, `gmd` layout (except where
phase 1 removes the fallback), renaming `cmd/workbench` or `WORKBENCH_*` variables, state.json format changes, shortcut
changes. `ged` internals are **in scope** (phase 5a).
