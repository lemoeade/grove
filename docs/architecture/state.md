# Workspaces, settings, sessions and the state file

[← Architecture overview](../architecture.md)

Where workspaces come from, where settings and sessions are stored, and the format and migrations of state.json.

## Workspaces

A workspace is either a `.code-workspace` file (each entry in `folders` is a repository) or a folder.

- When a folder is opened, if it is inside a git repository, that repository is the workspace, under its own path and name, and
  the file tree expands to the folder and selects it (`findWs`, `showDir` in `app/workspaces.go`). Otherwise the folders one
  level down are scanned for git repositories (skipping folders whose names start with a dot). If no repository is found, the
  folder is treated as a plain folder (`Repo.Plain`; see the plain-folder section of [Git](git.md)).
- Earlier versions kept the folder's path as the workspace. When such a session is opened, the repository takes it over unless
  it has one of its own, and the folder leaves the recent workspaces (`wsTarget.takeOver`).
- Repositories added temporarily outside the workspace, and hidden repositories, are recorded in the session's `added` /
  `hidden`; the workspace file is not changed. When a folder is open as the workspace, the order its repositories were
  dragged into is the session's `order` (none while they are in the order of their names; repositories that appear later
  come last). Nothing is written into the folder.
- "Save Workspace As…" (`app/savews.go`) writes the repositories in the list, in their order, to a `.code-workspace`
  (`workspace.FileOf`): relative paths below the file's own folder, absolute ones elsewhere. Starting from a workspace file,
  only `folders` is replaced; its settings, comments and names stay. The window keeps its workspace, and the message offers
  to open the file. Saving over the open workspace file empties `added` and `hidden`, since the file says it all now.

### Empty windows and recent workspaces

With no workspace, an empty window is shown with recent workspaces and entry points for opening a folder and cloning; the terminal
starts in the home folder (the terminals module's `home`, a plain-folder `Repo` named `~` that `TermRepo` returns; it is not
in the repository list).

`RecentWs` holds at most 10 recent workspaces (`MaxRecentWs`). The File menu's Recent Workspaces and the Dock icon's menu
(`DockMenu` in `app/menu.go`) list them, one that can't be found in gray with its path in the tooltip; the Dock menu leaves out workspaces already open in a window (the Dock lists the
windows itself) and opens the chosen one through `Windows.Route`, like a folder dropped on the Dock icon. Nothing is handed
to the system's recent items: Grove's own Dock menu covers folders too, and system entries would show up a second time.
`cmd/workbench/main.go` clears what earlier versions handed over (`ClearRecentDocuments`) at launch, except with
`WORKBENCH_STATE` set.

### Changing workspaces

`OpenWorkspace` (`app/workspaces.go`):

- If it's the current workspace: show "Workspace … is already open" and do nothing. For a folder inside its repository, select
  that folder in the file tree.
- If it's already open in another window: bring that window forward; this window doesn't change.
- Otherwise `RequestLeave` checks, in order, for unsaved files that can't be kept (`LeaveDirty`, see [Unsaved
  changes](editor.md#unsaved-changes)), running git write commands (`LeaveWrites`) and
  programs running in terminals (`LeaveJobs`, asked only when changing workspaces; closing a window or quitting just closes the
  terminals), asks for confirmation where needed, and only then calls `switchTo`. A second request while one is still being
  asked (switching workspaces, then ⌘Q) replaces it and dismisses its dialog. If the new workspace can't be opened, an error
  is shown and the current workspace stays as it is. The new one stays in `RecentWs`: its disk may only be unplugged.

Clearing the recent workspaces (`ClearRecentWs`) needs no confirmation, since its message has Undo.

"Open in New Window" calls `Open` of the window registry (see the multiple-windows section of [app.md](app.md)).

### files.exclude

`app/exclude.go`. Patterns from three places are merged:

- `settings` in the `.code-workspace` (`workspace.LoadSettings`, JSONC);
- each repository's `.vscode/settings.json` (`workspace.LoadFolderSettings`);
- "Hidden files" on the "File Tree" page of the settings (`Settings.Exclude`, comma-separated globs).

These files, the `.code-workspace` itself and `keybindings.json` go through `workspace.StripJSONC`, which also drops a
leading UTF-8 BOM (Windows editors write one); `workspace.Reorder` skips it and keeps it in the file it rewrites.

`repoExclude` compiles them into one `globs.Set` per repository, evaluated from the repository root following VS Code's rules.
Excluded files don't appear in the file tree, ⌘P, full-text search or `#`; the Git panel still lists their changes as usual.

- The workspace file usually isn't inside any repository and isn't watched, so `checkWsSettings` checks whether it changed when you
  switch back to the window and on ⌘R.
- A repository's `.vscode/settings.json` is reread with incremental refreshes when it changes.
- For "Hidden files" in the settings, the file tree is reloaded only after typing stops for `Process.ExcludeDelay` (600 ms).

## Settings

`workspace.Settings` holds the options from the settings window. It is part of `workspace.Shared`, so every window reads
the same copy (`a.W.Shared.Settings`; the UI reads it as `a.W.Settings()`, and the settings window changes it through
the settings schema and named methods on what it gets from `SettingsInput`). After a change, `SettingsChanged` brings
every window up to date (`app/settings.go` applies fonts, theme, zoom, terminal options, language servers and
so on, and reloads what depends on them) and calls `MarkDirty`.

**Adding a setting** takes three edits: the field in `workspace.Settings` (with its JSON key), one entry in the settings
schema (`workspace/settings_schema.go`: key, name, allowed values or range, accessor) and one row in
`ui/settingsrows.go` (page, key, description); then the English text in `en.json` and the key in the state.json example
below. Cleaning up on load (`Clamp`), the settings file, import, export and the names in the import confirmation all
follow the schema. Only a setting that needs something done when it changes (a font to load, terminals to restyle) also
gets a line in `SettingsChanged`.

Settings can be changed in three ways, all of which end up updating the same `Settings`.

### The settings window

`ui/settings.go`, a second `mygo.Window` that shares the `App` that opened it.

- The pages are listed in a sidebar on the left (`settingsPages`, one icon each in `settingsPageIcons`, drawn by
  `settingsNavRow`; the selected row follows the "Faint selected rows" setting). The search box and "More" sit at the
  top of the sidebar; the right side shows the page title and its options, from the top each time another page is
  chosen. The order is by what they are about: how Grove looks, the editor and its tools, the sidebar, terminals, then
  shortcuts and updates. What the window shows (page, search text, scroll position, which control has the keyboard) is kept in
  `settingsForm`, so it survives the rebuild after a change of appearance or language; opening the window again starts
  afresh.
- Each option is one row in the `settingRow` table; the search box filters every page by name, description and
  `settingRow.Words`, what is only written further down, such as the languages of a language server (`settingsForm.results`,
  titled "Search Results"). Clicking a page in the sidebar while searching clears the search and opens that page.
- A row whose setting differs from the default is marked and can be restored on its own (`PrefsMod.ResetSetting(key)`, with
  Undo). `workspace.SettingChanged(set, key)` decides: what the setting reads as, not what is stored, so a value equal to the default
  isn't a change (an empty list or map isn't one either). A row that isn't one key sets `settingRow.Changed` itself; a row of a table (a language's
  formatter) restores through `ResetPart`. "Show Changed Only" in "More" lists the changed rows of every page.
- Drop-downs, fields and numbers in the right column share one width (`settingCtlW`) so both their edges line up; the
  rules for the look are in [look.md](look.md#settings).
- A page is split into blocks by `settingsGroups` (page number + name of the first option in the block → subheading);
  `settingsForm.cards` builds each block as a rounded card (`settingsCard`), with a thin line between rows
  (`settingsSep`).
- A row is a `settingField`: name and description on the left, control on the right. The control that the function given
  to `settingField.row` returns gets `LabelledBy` the name and `DescribedBy` the description (clicking the name is the
  same as clicking the control, and screen readers can read it).
- The tables of Format & Lint need the languages of the workspace (`TreeMod.Languages`, from the file lists). Collapsed
  repositories have none read, so drawing a table asks for them (`TreeMod.EnsureAllFiles`, as Quick Open does) and the table is
  built again once they are there (`AllListed`).
- The author fields of the Git page show in gray what Git uses while they are empty (`PrefsMod.GitAuthor`, read in the
  background from every repository's configuration), or that it differs between repositories.
- A row of the Shortcuts page has a context menu: change, remove, reset, and Copy Command ID for `keybindings.json`.
- Numeric options use a hand-built `numberBox`: the two buttons of `wui.NumberInput` are labelled only Increase and
  Decrease, which doesn't say which option they belong to.

### The settings document

The `settings.json` tab in the editor area (`docs.SettingsDoc`, in memory only).

- Its content is every key generated by `SettingsJSON` (zero values included); ⌘S applies the settings and writes no file.
- `ParseSettings` parses strictly: an unknown key or a wrong type is reported with line and column via `SettingsError` and no
  setting is changed; once it passes, `Clamp` runs and the settings are replaced as a whole and applied to all windows.
- When the settings are changed from elsewhere, settings documents that haven't been edited are regenerated by
  `syncSettingsDocs`, so saving a stale document doesn't overwrite the newer settings.

### Export / import / restore defaults

An export is `{"workbench": version, "exported": time, "settings": {every key}}`; on import, the keys that would change are listed
(`ChangedKeys` / `SettingNames`) for confirmation. Restoring says how many settings go back (`CustomizedKeys`). Both keep a copy of
the settings from before (`CopySettings`) and offer Undo for as long as the toast stays; so does resetting all shortcuts, unless
`keybindings.json` has been changed since.

## Sessions

`workspace.Session` is keyed by the absolute path of the workspace file and records: open tabs (at most 50), the current
tab, the current repository, expanded repositories and folders, the collapsed / expanded state of each section and group
in the Git panel, terminal tabs and splits, the editor group layout, the repositories whose worktree block is expanded,
and panel visibility. Every `Flush` of the window rewrites its workspace's session (see [When it is
written](#when-it-is-written)), and it is read back when the workspace is opened: `newApp` keeps it as
`Workspace.saved`, restores the current repository, expanded folders and layout from it, and each module restores its
own part through its facade (`GitMod.restorePanel`, `TreeMod.restoreRepoTree`, `TermMod.restoreTerms`, which builds
terminals the first time they are shown); `EdMod.restoreTabs` reopens the tabs once the workspace starts. Writing is the
mirror image (`SpaceMod.session`, calling `GitMod.savePanel`, `TreeMod.saveRepoTree`, `EdMod.saveTabs` and the terminals
module's `sessionTerms`).

Some details of saving:

- Historical-version and Diff tabs are recorded too, with `path` set to the repository root (a relative path would be dropped on
  read) and the actual file in `change`; if that commit no longer exists (`GoneCommit`), the tab isn't restored.
- An encoding, language or indentation the user picked for a tab is recorded in `Tab.Enc` / `Tab.Lang` / `Tab.Indent`; line
  endings are not. Tabs viewed as hex record `hex`; a mirror of the same file opened again in another group records `copy` (which
  copy it is), and on reopen, the second occurrence of the same path is attached as a mirror of the earlier one.
- Terminal tabs record only name, folder, profile and splits, plus the background session id (see [Terminal](terminal.md)). Nothing
  is recorded when there is just one unrenamed terminal at the repository root. Terminal tabs open in the editor area (`kind` is
  `term`) are matched up by `termNum`.

## State folder

The default is `~/Library/Application Support/Grove/`; with `WORKBENCH_STATE=<dir>` that folder is used instead (tests and running
several copies rely on this). It contains:

| File | Contents |
|---|---|
| `state.json` | Settings, sessions, recent workspaces, windows open at quit; see below |
| `window-state.json` | Position and size of each window (`WindowStates`, keyed by `StateKey`), read before `mygo.App.Run` |
| `keybindings.json` | Custom shortcuts |
| `history/` | Local history |
| `backup/` | Unsaved changes, one file per workspace and path, until they are saved or discarded (see [editor.md](editor.md#unsaved-changes)) |
| `termhist/` | Output replayed when terminals are reopened |
| `snippets/` | User code snippets |
| `lsp/` | One record per running language server process, so that ones a killed Grove left behind are stopped at the next start (see [lsp.md](lsp.md)) |
| `termd.sock` | Socket of the terminal background process |

Logs are not here but in `~/Library/Logs/Grove/` (changeable with `WORKBENCH_LOGS`): `workbench.log` (renamed to
`workbench.old.log` at startup when over 1 MB), `termd.log`, and crash logs `crash-*.log` (see the startup section of
[app.md](app.md)).

### state.json

```json
{"version":5,"appVersion":"0.2.0",
 "sidebar":true,"rightBar":true,"bottomBar":true,"sidebarMode":"files",
 "sidebarW":280,"rightW":320,"bottomH":240,"termW":420,"unified":false,"fullDiff":false,"diffTrim":false,
 "histAll":true,"histBranches":false,"histNoGraph":false,"openEditorsFolded":false,
 "recentWs":["/abs/x.code-workspace","/abs/dir"],"windows":["/abs/x.code-workspace",""],
 "loose":[{"tabs":[{"path":"/tmp/note.txt"}],"active":0}],"cloneDir":"/abs/src","monoFont":"JetBrainsMono Nerd Font",
 "recent":["/abs/repo/a.go"],"commitMsgs":["Fix login","…"],
 "searchHistory":[{"text":"TODO(","case":true,"word":false,"regexp":true,"include":"*.go","exclude":"vendor/","ignored":false,"big":false}],
 "findHistory":[{"text":"foo","case":false,"word":true,"regexp":false}],
 "keepCase":true,"searchLines":3,
 "taskHistory":[{"repo":"/abs/repo","cmd":"make test"}],
 "recentCommands":["git.push","view.softWrap"],
 "added":[],"hidden":[],
 "settings":{"theme":"dark","editorFont":"…","editorSize":13,"indent":"2",
             "autoSave":"delay","shell":"…","termFont":"…","termSize":12.5,"termTheme":"","scrollback":10,
             "termProfiles":[{"name":"fish","shell":"/opt/homebrew/bin/fish","args":["-l"],"env":["K=V"]}],
             "noHoverDefinition":true,"treeNoCompact":true,"pullMode":"rebase","zoom":110,"historyDays":90,"lang":"en",
             "languageServers":{"gopls":{"on":true},"typescript-language-server":{"on":true,"command":"/opt/tsls --stdio"},
                                "zls":{"on":true,"command":"/opt/zls/zls","extensions":[".zig",".zon"],"languageId":"zig"}},
             "languageServerIdleMinutes":30},
 "sessions":{"/abs/x.code-workspace":{
   "added":["/abs/extra"],"hidden":["/abs/other"],"order":["/abs/b","/abs/a"],
   "tabs":[{"path":"/abs/a.md","pinned":true,"preview":true,"line":3,"col":1,"top":0},
           {"path":"/abs/a.go","enc":"gbk","lang":"Go","indent":"tab","hex":false,"copy":1},
           {"path":"/abs/repo","kind":"version","repo":"/abs/repo","change":{"kind":"commit","path":"a.go","code":"M","commit":"5fd1…","parent":"d1e9…"}},
           {"path":"/abs/repo","kind":"diff","repo":"/abs/repo","change":{"kind":"unstaged","path":"b.go","orig":"old.go","code":"R","sub":"","range":false}},
           {"path":"/abs/repo","kind":"term","repo":"/abs/repo","termNum":4}],
   "active":0,"repo":"/abs/repo","open":["/abs/repo"],"dirs":{"/abs/repo":["docs"]},
   "git":{"/abs/repo":"closed"},"groups":{"/abs/repo":["stash","unstaged"]},"wtOpen":["/abs/repo"],
   "terms":{"/abs/repo":{"tabs":[{"name":"Build","dir":"/abs/repo/docs","sids":["7"]},
                                 {"split":{"row":true,"ratio":0.4,"a":{"hist":"1793001600000-3.vt"},"b":{"dir":"/abs/repo/src","sid":"9","profile":"fish"}}},
                                 {"inEditor":true,"num":4}],"active":1}},
   "layout":{"row":true,"ratio":0.5,"a":{"tabs":[0]},"b":{"tabs":[1,2],"sel":1,"focus":true}},
   "panels":{"sidebar":true,"rightBar":false,"bottomBar":true,"sidebarMode":"git","sidebarW":300,"rightW":320,"bottomH":240,"termW":420,
             "unified":true,"fullDiff":false,"diffTrim":false,"histAll":true,"histBranches":false,"histNoGraph":false,"openEditorsFolded":false}}}}
```

To show every key, the example includes zero values; in a real file, zero values of `omitempty` fields are left out.
`TestStateDocKeys` (`internal/workspace/workspace_test.go`) checks that every key of State, Session and every type inside them
appears in the example above (`settings` is not checked).

#### What some keys mean

- `appVersion`: the app version used last time; when starting a different version, a toast says so.
- The top-level layout keys (`sidebar` … `openEditorsFolded`) belong to the most recently saved window and are used for workspaces
  with no recorded layout and for empty workspaces; each workspace's own layout is in the session's `panels`. In memory the
  layout belongs to the window (`Window.Lay`, a `workspace.Panels`, which `State` embeds so the keys stay flat on disk);
  opening / switching to a workspace copies its session's `panels` into it, and saving copies it into both places.
- `unified` in a layout: `true` is a unified diff, `false` side by side, both picked by the user; without it the width of the
  editor decides (`DiffLayout`). Older versions only ever wrote `true`, and side by side was their default, so their files
  read as before.
- A few lists shared by all windows, most recent first:
  - `recent`: recently opened files, at most 50;
  - `commitMsgs`: commit message history, at most 30;
  - `searchHistory`: recent searches along with their toggles and include / exclude, at most 20;
  - `findHistory`: what was looked for in the find bar of an editor or a diff, with its three toggles, at most 20;
  - `keepCase` (not a list): "Preserve Case" is on for replacing, in the Search page and in the find bar alike;
  - `searchLines` (not a list): the number of context lines last chosen in a search editor; missing means 2;
  - `taskHistory`: at most 20;
  - `recentCommands`: the IDs of the commands last run from the Command Palette, at most 5;
  - `recentWs`: at most 10.
- `windows`: the workspaces of the windows open at quit (by slot; an empty workspace is `""`), reopened one by one at the next
  startup; not recorded when there is only one window and it shows the most recent workspace, or is empty with no files open.
- `monoFont`: the monospace font chosen at the last launch when none is set in the settings (an installed Nerd Font, the
  bundled one, or the system's). The next launch uses it straight away and checks it once the window is up
  (`fonts.Remember`): choosing means listing every installed font family, tens of milliseconds that would sit in front of
  the first window. Missing (a first launch, or a file written before this key existed) means it is chosen on the spot.
- `loose`: the files open in empty workspaces, as sessions; the n-th entry belongs to the n-th `""` in `windows` (an empty window
  without files has an entry without tabs; no entries at all when none of them has files). They have no workspace to be recorded under.
- Top-level `added` / `hidden` come from older versions (not per workspace) and are empty when saved; when read, they are assigned
  to the first workspace opened. They now live in the session.
- In the session:
  - `layout` is the editor group split tree (leaves record tab indexes), not recorded when there is only one group;
  - `terms` is not recorded when there is just one unrenamed terminal at the repository root;
  - entries in `tabs` with `kind` `term` are terminals open in the editor area, matched by `termNum` to the entry in `terms` with
    the same `num`.

#### Compatibility rules

**New fields** always use `omitempty`; fields missing from old files take their default values, and unknown fields are ignored on
read (Go's JSON decoder does this by default). Adding fields doesn't bump the format version, so older versions of the app can
still read new files; they just don't use the new content. Keys not set in `settings` are not written.

**Switches that are on by default are stored inverted**, with `no` or `No` in the key name, so the default state writes nothing:

- top-level `histNoGraph`;
- in settings: `noDiagrams`, `noRemoteImages`, `noPreviewScrollSync`, `noEditorScrollSync`, `noKeepUnsaved`, `noStickyScroll`, `noWordComplete`,
  `noContinueLines`, `noCloseTags`, `noPasteIndent`, `noHoverDefinition`, `noLocalHistory`, `treeNoFollow`, `treeNoCompact`, `treeNoGuides`, `treeNoStatusColors`,
  `noInlineBlame`;
- plus `treeIconsPlain` (icons are colored by default) and `solidSelection` (selected rows are faint by default).

The old positive, default-off `inlineBlame` (written through v0.6.1) is recognized by `legacyToggles` (a stored false is
read as `noInlineBlame`); the old `softWrap` switch (written by v0.1.0) is read by `legacySoftWrap` as `wrap: "all"`.

**`clamp` cleans up data on read**, dropping only what it can't make sense of and keeping valid data as is:

- Empty session keys and `null` sessions are dropped.
- Relative paths where absolute paths are expected are dropped: `recentWs`, `recent`, `windows` (`""` is kept), the
  repository in `taskHistory`, `added` / `hidden` / `order`; in sessions (those in `loose` too), tabs by their `path`, `repo` (cleared), `open` and
  `wtOpen`, the repository-root keys of `dirs` / `git` / `groups` / `terms`, a terminal tab's `dir` (the whole tab is
  dropped) and a split pane's `dir` (cleared). Folders in `dirs` are paths within the repository, so absolute ones are
  dropped; `git` accepts only `open` / `closed`.
- Deduplicate and truncate to the limits: `recentWs` 10, `recent` 50, `commitMsgs` 30 (empty ones dropped), `searchHistory` and `findHistory` 20
  (entries without text dropped), `taskHistory` 20 (commands containing newlines dropped), `recentCommands` 5 (empty ones dropped), `windows` and `loose` 100, session `tabs` 50 (with
  negative line, column or scroll dropped), 200 terminal tabs per repository (far more than anyone opens:
  a background shell whose tab isn't recorded keeps running in termd with no way back to it). A split tree that is malformed or
  has more than 8 panes is discarded entirely, an invalid ratio becomes one half, and a `hist` that isn't a `.vt` file name is cleared.
- Out-of-range indexes: a session's `active` goes back to -1, a terminal's `active` to 0.
- Layout (`Panels.Clamp`): an unknown sidebar mode goes back to files (`files` / `search` / `git` / `outline` are accepted); widths
  and heights out of range go back to their defaults: `sidebarW` 160–800, `rightW` 200–900, `bottomH` 80–1200, `termW` 240–1200.
- Settings (`Settings.Clamp`, also run when saving the settings document and on import):
  - Options not in their list of allowed values (theme, accent color, indentation, wrapping,
    whitespace, auto save, terminal position, pull mode, language) go back to the default; an accent color set to the default one
    is stored as `""`.
  - Terminal theme names containing control characters or that are too long are cleared.
  - Numbers out of range go back to the default (stored as 0): editor / terminal font size 9–32, scrollback 1–1000, zoom `zoom`
    50–300, overlay opacity `frostOpacity` 50–100; local history days `historyDays` accepts only the allowed steps (7 / 30 / 90 /
    365). Zoom, opacity and days that equal the default (100 for zoom) are also stored as 0.
  - Terminal profiles keep every row as typed except rows left completely blank and rows past `MaxTermProfiles`; a row
    that can't be used yet (no name or shell, a duplicate name, an argument over 4096 bytes) stays so it can be fixed in
    Settings, and `Profiles` skips it when listing the profiles to open; of an environment line without `=` it skips
    only that line. Web host entries with an unknown kind or a host name longer than 255 bytes are dropped.
  - Language servers (`languageServers`, keyed by the built-in server name or a custom server's name, see [lsp.md](lsp.md)):
    entries with an empty or overlong name and entries with nothing set are dropped; a `command` longer than 512 bytes or
    containing NUL / newlines goes back to the built-in one; built-in entries lose `extensions` / `languageId`. Any other name
    with `extensions` or `languageId` is a custom server: extensions are trimmed, lowercased and deduplicated, then the entry
    is checked with `langserver` validation rules and dropped whole if invalid (no command, bad extension, name padded with spaces or
    equal to a built-in or an earlier custom name, ignoring case). At most 32 entries are kept. `languageServerIdleMinutes` outside 1–240 goes back to the default
    (0, meaning 10 minutes). `Clamp` returns a new map rather than editing the shared one.
  - `Clamp` runs over the whole settings only when they are replaced as a whole (settings document, import, reading state.json).
    The single-value setters the settings window calls (`SetFrost`, `SetLSPIdle`, `SetZoom` in `workspace/settings_edit.go`)
    clean up only their own field: a whole `Clamp` would drop terminal profile rows that are still being filled in.

**The format version** is bumped only when the meaning of a field changes. It is currently 5; the latest change was the meaning of
an unset `settings.lang`: from version 5 the UI defaults to English, so a missing `lang` means "not chosen" and resolves through
`i18n.Default` (set to `"en"` by `cmd/workbench`), while `"zh"` / `"en"` are explicit choices. Files older than version 5 that
have no `lang` were Chinese, so `LoadState` writes `"zh"` into them on read and existing users stay on Chinese
(`TestStateLangMigration`).

Version 4 is the format of the first public release (v0.1.0). In it `groups` in sessions records "groups the user clicked into
the opposite of their default state": conflicts / staged / unstaged are expanded by default and stashes collapsed by default
(`groupOpenByDefault`), so containing `"stash"` means "stashes are expanded".

Untracked files used to be a separate group (key `"untracked"`) and are now merged into unstaged
(`GroupKey(git.Untracked)` is `"unstaged"`); `"untracked"` in old files is thrown away on read (`knownGroupKey` doesn't
recognize it), without bumping the version.

**Older formats**: the oldest format migrated is 4. Files written by builds before v0.1.0, which were never released (versions
1–3, the `panels` table and four-element bool array, `repos.json`), are not migrated any more: `LoadState` reads them like any
other file, keeping the keys it knows and ignoring the rest, which take their defaults, and leaves the file itself untouched
(`TestStateOlderFormats`); a lone `repos.json` is not read. Top-level `added` / `hidden` are still assigned to the first
workspace opened. The next save writes version 5.

#### Shared by several windows

All windows share one state.json, each saving its session through `workspace.Store`. Nothing is written when the content hasn't
changed (`Store.Save` compares with the bytes it last wrote). The process-wide part of `State` (`appVersion`, `recentWs`,
`recent`, `commitMsgs`, `searchHistory`, `findHistory`, `keepCase`, `searchLines`, `taskHistory`, `recentCommands`, `cloneDir`, `monoFont`, `settings`) is the embedded
`*workspace.Shared`; on disk it
is still flat at the top level, and in memory all windows point at one copy (`Window.Shared`).

#### When it is written

Changes call `a.MarkDirty()`, which queues one `Flush` through `a.W.Update`: however many changes an event makes,
state.json is written once, on the main thread, right after it. `Flush` writes immediately and is called where the state
must be on disk now: closing a window (`Windows.Closed`), switching workspaces (`switchTo`, before the old session's key
goes away), a quit that was given up (`leaveDropped`), and before the terminal history cleanup reads other windows'
sessions. Tests that read state.json or reopen the same state directory go through `loadState` / `uitest.LoadState` and
`newTestAppIn` / `uitest.Start`, which flush the test's live Apps for that directory first; a test that calls `app.New`
itself calls `a.Flush()` before it.

Not every change to a session calls `MarkDirty`: closing or reopening a tab, expanding a folder and switching the current
repository only change memory. So that a crash, a force quit or a power cut doesn't take them along, `saveTick`
(`app/session.go`) runs at the end of every beat and calls `Flush` once `sessionSaveGap` (2 s) has passed since the last one.
An unchanged session costs one JSON encoding and no write, and with no input there are no beats, so an idle window never
saves; at most the changes of the last beats before the crash are lost. `MarkDirty` is for what must be on disk at once
because another window or process reads it (settings, terminal tabs, the recent lists).

Writes are atomic: `write` puts the new content in a temporary file in the same folder (`.state.json.*.tmp`), syncs it, sets
its mode to 0644 and renames it over state.json, so a crash or a full disk mid-write leaves the old file intact. If
state.json is a symlink, the file it points to is replaced and the link stays. A state.json
that can't be parsed, or that exists but can't be read (wrong owner or permissions, an I/O error), is renamed to `state.json.broken-YYYYMMDD-HHMMSS` before the defaults are used (`setAside`, and the error
`LoadState` returns names the new file), so the next save can't overwrite settings and sessions the user may still recover by
hand.
