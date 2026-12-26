# Keyboard shortcuts

This file is generated from the command registry (`internal/app/commands.go`) by `go test ./internal/app -run TestShortcutDoc -update`. Do not edit it by hand.

⌘P (Quick Open) and ⇧⌘P (Command Palette) are the same overlay: a name finds files, commands and repositories, input starting with `>` lists commands only, `>git ` runs a git command in the current repository (Git › Run Git Command… opens the palette with it already typed), `:line` jumps to a line in the current file, and `name:line` opens a file at that line; ⌥↩ on a file item opens it to the side. Esc closes dialogs and panels.

The same key can mean different commands in different contexts, dispatched by the current tab: ⌥⌘F is the full-file diff in a Diff tab and Replace in a file tab. The editor's built-in ⇧⌘H (Replace) yields to the sidebar's search and replace (all repositories); to replace only in the current file use ⌥⌘F.

The defaults follow VS Code on macOS wherever both have the command. What differs on purpose: ⌘1–9 jump to a repository (VS Code: editor group), ⌘0 is Actual Size (VS Code: focus the sidebar), and ⌘W in a terminal closes its pane.

⌘-click in the terminal: a file path (`path:line[:col]`, relative to the shell's current directory; `~/` and `file://` also work) opens pinned in the editor at that line, a directory inside a repository is revealed in the file tree, and a URL opens in the system browser.

While the keyboard is in a terminal, the keys in the Terminal section below belong to the terminal and override global and editor commands on the same key: ⌘W closes the focused pane (with a single pane it closes the tab, asking first if a command is running), ⌘K clears the screen, and ⌘F / ⌘G / ⇧⌘G search the terminal's scrollback. ⌃` shows the bottom panel's terminal and gives it the keyboard; pressed again from inside it, it closes the panel and the keyboard goes back to the editor. ⌃⇧` opens a new terminal tab. Both work wherever the keyboard is. In a split terminal ⌥⌘← / ⌥⌘→ (and ⌥⌘↑ / ⌥⌘↓) go from pane to pane; with a single pane ⌥⌘← / ⌥⌘→ switch terminal tabs.

A menu bar item that cannot run right now is gray and shows no key (macOS would swallow it); pressing the key says why, when there is a reason to give.

⌘= / ⌘- / ⌘0 zoom the interface (View menu; applies to all windows, and the status bar shows the zoom when it is not 100%). This also holds in the terminal: its own font-size keys (⌘= ⇧⌘= ⌘- ⌘0) are given up for interface zoom; change the terminal font size on the Terminal page of Settings. In the Settings window ⌘F focuses the search field, and Esc clears it when it has text. ⌘W closes the Settings or About window when it is in front.

## Global

| Shortcut | Command |
| --- | --- |
| ⌘N | File › New File… |
| ⌥⌘N | File › New Folder… |
| ⌘O | File › Open Folder… |
| ⇧⌘N | File › New Window |
| ⌥⌘O | File › Open Folder in New Window… |
| ⌘S | File › Save |
| ⌥⌘S | File › Save All |
| ⌘W | File › Close Tab |
| ⌘K ⌘W | File › Close All Tabs |
| ⌥⌘W / ⌘K U | File › Close Saved Tabs |
| ⇧⌘W | File › Close Window |
| ⇧⌘T | File › Reopen Closed Tab |
| ⌘B | View › Sidebar |
| ⌘J | View › Bottom Panel |
| ⇧⌘J | View › Maximize Bottom Panel |
| ⌥⌘B | View › Right Panel (History) |
| ⌃⌘Z / ⌘K Z | View › Zen Mode |
| ⌘= | View › Zoom In |
| ⌘- | View › Zoom Out |
| ⌘0 | View › Actual Size |
| ⇧⌘E | View › File |
| ⇧⌘F | View › Search |
| ⌃⇧G | View › Git |
| ⇧⌘M | View › Problems Panel |
| ⇧⌘U | View › Output |
| ⌃` | View › Terminal |
| ⌘\ | View › Split Editor Right |
| ⌥⌘\ / ⌘K ⌘\ | View › Split Editor Down |
| ⌃⌘\ | View › Open Another Copy in the Other Group |
| ⇧⌘V | View › Markdown › Markdown / SVG Preview |
| ⌥⇧⌘V / ⌘K V | View › Markdown › Preview Markdown to the Side |
| ⌥Z | View › Soft Wrap |
| ⌃⌘B | View › Show Blame Gutter |
| ⇧⌘H | Edit › Search and Replace |
| ⌃- | Go › Back |
| ⌃⇧- | Go › Forward |
| ⌘P | Go › Quick Open… |
| ⇧⌘P | Go › Command Palette… |
| ⌘T | Go › Go to Symbol in Workspace… |
| ⇧⌘[ | Go › Previous Tab |
| ⇧⌘] | Go › Next Tab |
| ⌃⇥ | Go › Previously Used Tab |
| ⌃⇧⇥ | Go › Least Recently Used Tab |
| ⌥⇧⌘E | Go › Reveal Current File in File Tree |
| ⌃⇧` | Terminal › New Terminal |
| ⌃⇧⌘` | Terminal › New Terminal in Editor Area |
| ⇧⌘B | Terminal › Run Task… |
| ⌥⌘U | Git › Pull |
| ⌥⌘P | Git › Push |
| ⌘R | Git › Refresh All Repositories |
| ⇧⌘R | Git › Fetch All |
| ⌥⇧⌘U | Git › Pull All |
| ⌥⇧⌘B | Git › New Branch… |
| ⌘1 | Repository › Jump to Repository 1 |
| ⌘2 | Repository › Jump to Repository 2 |
| ⌘3 | Repository › Jump to Repository 3 |
| ⌘4 | Repository › Jump to Repository 4 |
| ⌘5 | Repository › Jump to Repository 5 |
| ⌘6 | Repository › Jump to Repository 6 |
| ⌘7 | Repository › Jump to Repository 7 |
| ⌘8 | Repository › Jump to Repository 8 |
| ⌘9 | Repository › Jump to Repository 9 |
| ⌥⇧⌘O | Repository › Add Repository… |
| ⌘, | App › Settings… |
| ⌘K ⌘S | Help › Keyboard Shortcuts |

## Editor

| Shortcut | Command |
| --- | --- |
| ⌘F | Edit › Find… |
| ⌥⌘F | Edit › Replace… |
| ⌘G | Edit › Find Next |
| ⇧⌘G | Edit › Find Previous |
| ⌃G | Go › Go to Line… |
| ⌥⌘← | Previous Tab (Alternate Keys) |
| ⌥⌘→ | Next Tab (Alternate Keys) |
| ⇧⌘O | Go to Symbol… |
| ⌘F12 | Go to Implementation |
| ⇧F12 | Find References |
| ⇧⌘Space | Signature Help |
| F2 | Rename Symbol… |
| ⌘. | Code Actions… |
| ⌥⇧F | Format Document |
| F8 | Next Problem |
| ⇧F8 | Previous Problem |
| F4 | Next Search Result |
| ⇧F4 | Previous Search Result |
| ⌥F7 | Next Conflict |
| ⌥⇧F7 | Previous Conflict |
| ⌃⌥↓ | Next Conflict |
| ⌃⌥↑ | Previous Conflict |
| ⌃⌥1 | Conflict: Accept Ours |
| ⌃⌥2 | Conflict: Accept Theirs |
| ⌃⌥3 | Conflict: Accept Both |

## Diff

| Shortcut | Command |
| --- | --- |
| ⌃⌘L | View › Diff › Unified Diff |
| ⌥⌘F | View › Diff › Show Only Lines Around Changes |
| ⌥J | Go › Next File |
| ⌥K | Go › Previous File |
| ⌘K ⌥⌘S | Stage Current Change or Selected Lines |
| ⌘K ⌘N | Unstage Current Change or Selected Lines |
| ⌘K ⌘R | Discard Current Change or Selected Lines |
| J | Next Change |
| K | Previous Change |

## File Tree

| Shortcut | Command |
| --- | --- |
| → | Expand Folder / Repository |
| ← | Collapse Folder / Repository, or Go to Parent |
| ↩ | Open File (Pinned) |
| ⌥↩ | Open to the Side |
| Space | Quick Look |
| F2 | Rename… |
| ⌘⌫ | Move to Trash… |
| ⌘C | Copy Files |
| ⌘V | Paste Files |
| ⌘D | Duplicate |
| ⌘Z | Undo Last File Operation |

## Terminal

| Shortcut | Command |
| --- | --- |
| ⌘\ | Terminal › Split Terminal Right |
| ⇧⌘D | Terminal › Split Terminal Down |
| ⌘W | Terminal › Close This Pane |
| ⌘F | Terminal › Find in Terminal… |
| ⌘K | Terminal › Clear |
| ⇧⌘C | Terminal › Open Terminal Output in a Tab |
| ⌘G | Find Next |
| ⇧⌘G | Find Previous |
| ⇧⌘[ | Previous Terminal Tab |
| ⇧⌘] | Next Terminal Tab |
| ⌥⌘← | Previous Terminal Pane |
| ⌥⌘→ | Next Terminal Pane |
| ⌥⌘↑ | Previous Terminal Pane |
| ⌥⌘↓ | Next Terminal Pane |
| ⌘D | Split Terminal Right |

## Commit Box

| Shortcut | Command |
| --- | --- |
| ⌘↩ | Git › Commit |

## Search Results

| Shortcut | Command |
| --- | --- |
| ⌘↩ | Replace Selected Line / File |
| ⌫ | Dismiss Selected Line / File |
| ⌘Z | Undo Last Dismiss |

## Git Sidebar

| Shortcut | Command |
| --- | --- |
| ↩ | View Diff of Selected Changes |
| Space | Stage / Unstage Selected Changes |
| ⌘⌫ | Discard Selected Changes… |

## History

| Shortcut | Command |
| --- | --- |
| ⌘F | Search History |

## Built into the editor (default keys)

The editor's built-in commands (following mygo's default key table) are all in the ⇧⌘P Command Palette, searchable by their display name or their English id (such as `foldAll`), grouped like "Editor · Folding". While the editor has focus you can also press the keys in the table below (the editor handles them itself). Rows marked "—" are default keys whose first stroke is taken by the menu bar, so they can only be run from the Command Palette: ⇧⌘U (redo after undoing a selection change) is Output.

Two-stroke keys (chords) start with ⌘K: press ⌘K, then the second key within 5 seconds (the status bar says it is waiting). The second key goes to the editor even when the menu bar uses it (⌘K ⌘0 folds everything, ⌘0 alone is Actual Size). A second key with ⌘ or ⌃ that completes no chord keeps its own meaning (⌘K ⌘P is Quick Open). A Diff has three of its own (stage, unstage, discard); they work anywhere in its tab, images and submodules included. The chords in the tables above this one (⌘K Z, ⌘K ⌘W, ⌘K ⌘S…) belong to the window and work wherever the keyboard is, except in a terminal, where ⌘K clears the screen.

Commands that change text are unavailable in read-only tabs (history versions, big files); jumping to and reverting changes needs a HEAD comparison; Fold All, Fold Level N, Fold Recursively, Select All Occurrences and Split Selection into Lines scan the whole text and are unavailable on files over 1 MB.

| Shortcut | Group | Command |
| --- | --- | --- |
| ⌥⌘[ | Fold | Fold |
| ⌥⌘] | Fold | Expand |
| ⌘K ⌘L | Fold | Toggle Fold |
| ⌘K ⌘0 | Fold | Fold All |
| ⌘K ⌘J | Fold | Unfold All |
| ⌘K ⌘[ | Fold | Fold Recursively |
| ⌘K ⌘] | Fold | Unfold Recursively |
| — | Fold | Fold Selected Lines |
| ⌘K ⌘1 | Fold | Fold Level 1 |
| ⌘K ⌘2 | Fold | Fold Level 2 |
| ⌘K ⌘3 | Fold | Fold Level 3 |
| ⌘K ⌘4 | Fold | Fold Level 4 |
| ⌘K ⌘5 | Fold | Fold Level 5 |
| ⌘K ⌘6 | Fold | Fold Level 6 |
| ⌘K ⌘7 | Fold | Fold Level 7 |
| — | Fold | Fold Imports |
| ⌥⌘↑ | Multiple Cursors and Selection | Add Cursor Above |
| ⌥⌘↓ | Multiple Cursors and Selection | Add Cursor Below |
| ⌘D | Multiple Cursors and Selection | Add Next Occurrence |
| ⌃⌘D | Multiple Cursors and Selection | Add Previous Occurrence |
| ⇧⌘L | Multiple Cursors and Selection | Select All Occurrences |
| ⌥⇧I | Multiple Cursors and Selection | Split Selection into Lines |
| ⌘L | Multiple Cursors and Selection | Select Line |
| ⌃⇧→ | Multiple Cursors and Selection | Expand Selection |
| ⌃⇧← | Multiple Cursors and Selection | Shrink Selection |
| ⌘U | Multiple Cursors and Selection | Undo Selection Change |
| — | Multiple Cursors and Selection | Redo Selection Change |
| ⇧⌘\ | Multiple Cursors and Selection | Go to Matching Bracket |
| — | Multiple Cursors and Selection | Select to Matching Bracket |
| ⌥↑ | Lines | Move Line Up |
| ⌥↓ | Lines | Move Line Down |
| ⌥⇧↑ | Lines | Copy Line Up |
| ⌥⇧↓ | Lines | Copy Line Down |
| — | Lines | Duplicate Selection |
| ⇧⌘K | Lines | Delete Line |
| ⌃J | Lines | Join Lines |
| ⌃T | Lines | Transpose Characters |
| ⌘] | Lines | Indent Line |
| ⌘[ | Lines | Outdent Line |
| ⌘/ | Lines | Toggle Line Comment |
| ⌥⇧A | Lines | Toggle Block Comment |
| — | Lines | Sort Lines Ascending |
| — | Lines | Sort Lines Ascending (Case Insensitive) |
| — | Lines | Reverse Lines |
| — | Lines | Delete Duplicate Lines |
| — | Lines | Trim Trailing Whitespace |
| — | Case | Transform to Uppercase |
| — | Case | Transform to Lowercase |
| — | Case | Transform to Title Case |
| — | Case | Transform to snake_case |
| — | Case | Transform to kebab-case |
| — | Case | Transform to camelCase |
| — | Case | Transform to PascalCase |
| ⌘E | Find | Use Selection for Find |
| ⌥⌘L | Find | Find in Selection |
| F12 | Code | Go to Definition |
| ⌘K ⌘I | Code | Show Hover |
| ⌃Space | Code | Trigger Suggest |
| ⌃L | Other | Scroll Cursor to Center |
| ⌘F8 | Other | Next Change |
| ⇧⌘F8 | Other | Previous Change |
| ⌥⌘Z | Other | Discard Hunk |

## Customizing

The keys above are the defaults and can be changed: in Settings → Shortcuts select a command, click "Change…" and press the new key (⌫ removes the shortcut, Esc cancels), or edit `<state dir>/keybindings.json` directly (normally `~/Library/Application Support/Grove/keybindings.json`; on the shortcuts page, ⋯ at the top right → Open keybindings.json). The file is an array, one entry per command:

```json
[
  {"command": "git.command", "key": "ctrl+cmd+g"},
  {"command": "git.pullAll", "key": ""}
]
```

- `command` is the command id: right-click a command on the shortcuts page and choose “Copy Command ID”; that page's search field also matches ids. An empty `key` removes the command's shortcut; deleting the entry (or clicking "Reset" on the shortcuts page) restores the default.
- `key` is modifiers plus a key joined by `+`, case-insensitive: modifiers `cmd` (`command`, `meta`, `⌘`), `ctrl` (`control`, `⌃`), `alt` (`option`, `opt`, `⌥`), `shift` (`⇧`); symbols written at the front need no `+` (`⇧⌘P`). Keys are `a`–`z`, `0`–`9`, `f1`–`f12`, `enter`, `escape` (`esc`), `backspace`, `tab`, `space`, `delete`, `insert`, `home`, `end`, `pageup`, `pagedown`, `left`, `right`, `up`, `down` and `` - = , . / ; ' [ ] \ ` `` (or `minus`, `equal`, `comma`, `period`, `slash`, `semicolon`, `quote`, `bracketleft`, `bracketright`, `backslash`, `backquote`).
- Conflicts are counted per receiver: the window (global, Diff tab, editor), the terminal, the file tree, the commit box and the search results are each one receiver. Within one receiver the same key conflicts only if the contexts match or one of them is global (⌥⌘F being one command in Diff tabs and another in the editor is fine): the changed binding wins, the displaced command loses its key, and its row on the shortcuts page says what took it; if two entries in the file use the same key, the later one wins.
- The editor's built-in commands (`editor.*`, the previous table) can be rebound too; once changed, mygo's default key stops working. So can the Diff's own keys (J, K and the three chords); a key without ⌘, ⌃ or ⌥ works only while the Diff is not being edited.
- You can't assign chords (two-stroke keys like ⌘K ⌘0), and there are no `when` conditions. A command whose key you change loses its default chord too. Giving ⌘K to a command of the window turns the ⌘K chords off; the recorder says so before you save.
- When the shortcuts page writes this file it rewrites it whole, one entry per line, so comments in the file are lost; entries it cannot understand are kept as they are and listed at the top of the shortcuts page, while the rest take effect. If the whole file cannot be read (it is not a JSON array) all default keys are used and the shortcuts page does not write to it, so nothing is overwritten; after you fix it in the editor and save, it takes effect immediately.
