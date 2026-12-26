# Changelog

What changed in each version, newest first.

## Unreleased

- **Unsaved changes survive quitting and crashes.** Grove no longer asks what to do with unsaved files when you quit, close a window or
  switch workspaces: they are back in their tabs, still unsaved, next time, and `⌘Z` leads back to the version on disk. If the file changed on
  disk meanwhile, the conflict bar shows and saving asks. Copies are kept in Grove's own folder, readable only by you; your files are never written.
  To be asked as before, turn off **Keep unsaved changes when quitting** in Settings.
- **A `grove` command for the terminal**, put on your `PATH` by Install “grove” Command in the app menu or the Command Palette. `grove .` opens a
  folder, `grove main.go:12:5` a file at a line and column, `grove --diff a b` compares two files and `… | grove -` opens what another command
  prints. With `--wait` it returns once the file is closed, so Grove can be Git's editor: `git config --global core.editor "grove --wait"`.
- **`.editorconfig` is followed.** Indentation applies as soon as a file opens; trailing whitespace, the final newline and line endings are put
  right when you save. What a project sets there comes before Grove's own settings, what it leaves out follows them, and an indentation picked in the
  status bar comes before both; its menu says when the indentation comes from `.editorconfig`. `charset` isn't read.
- **Keyboard shortcuts follow VS Code.** Where both apps have a command, Grove's default is now VS Code's key on macOS, and keys
  that mean something else in VS Code are no longer in the way. Shortcuts you changed yourself stay as you set them.
  - `` ⌃` `` opens the terminal and gives it the keyboard, starting one when there is none; pressed again in the terminal it closes
    the panel. It is **Terminal** in the View menu, next to the new **Output** (`⇧⌘U`).
  - In a split terminal, `⌥⌘←` / `⌥⌘→` (or `⌥⌘↑` / `⌥⌘↓`) go from pane to pane; with a single pane they still switch tabs. `⌘\`
    splits the terminal that has the keyboard, and `⌘D` still does too.
  - Two-stroke keys work for commands of the window: `⌘K Z` Zen Mode, `⌘K ⌘W` Close All Tabs, `⌘K U` Close Saved Tabs, `⌘K ⌘\` Split
    Down, `⌘K V` Markdown preview to the side, `⌘K ⌘S` Keyboard Shortcuts.
  - Changed: Go to Symbol in File `⇧⌘O` (was `⌃⇧O`), Git sidebar `⌃⇧G` (was `⇧⌘G`), New Window `⇧⌘N` (was `⌥⌘N`).
  - Moved out of the way: New Folder `⌥⌘N` (was `⇧⌘N`), Add Repository `⌥⇧⌘O` (was `⇧⌘O`), Pull `⌥⌘U` (was `⇧⌘U`), Unified / Side by
    side `⌃⌘L` (was `⌥⌘L`), Open in Other Group `⌃⌘\` (was `⇧⌘\`), Close All Tabs `⌘K ⌘W` (was `⇧⌘W`).
  - New: **Close Window** (`⇧⌘W`) and **Find Previous** (`⇧⌘G`, also `⇧F3`) in the menu bar. In the editor, `⌥⇧A` toggles a block comment,
    `⌥⇧I` puts a caret at the end of each selected line, `⌃⇧⌘→` / `⌃⇧⌘←` grow and shrink the selection, `⌥F5` / `⌥⇧F5` go to the next /
    previous change, `F3` finds the next match and `⌥⌘L` finds in the selection.
  - Different on purpose: `⌘1–9` jump to a repository, `⌘0` is Actual Size, and `⌘W` in a terminal closes its pane.

## v0.7.1 — 2026-12-25

- Launch and memory (#61):
  - The window shows sooner from the second launch on. Grove remembers which monospace font it chose and no longer asks
    macOS about every installed font family before the first window is drawn (60–70 ms with 270 families installed). It
    asks a second after launch, in the background, and switches if a Nerd Font was installed or removed since. Measured
    on an M4, from `open` to the window on screen: 390 ms → 339 ms for a folder of 1,200 files, 378 ms → 338 ms for a
    100,000-line file.
  - Opening a folder at launch no longer runs a `git` command before the window shows.
  - The menu bar is built once at launch, after the window is drawn, instead of three times (once before the window showed,
    for a workspace that was still empty). Coming back to Grove from another app no longer rebuilds it either: replacing the
    menu bar takes 2–25 ms on the main thread each time.
  - On a Mac without a Nerd Font installed, Grove uses about 8 MiB less memory: the bundled font is mapped from its
    file instead of being read into memory (72 MiB → 64 MiB idle with one folder open).

## v0.7.0 — 2026-12-25

- **Grove is an editor first.** It opens with the sidebar and the editor, and Git, history and terminals come when you ask
  for them.
  - A new install opens with only the sidebar and the editor. The history panel (`⌥⌘B`) and the bottom panel (`⌘J`) used to
    be open too. Workspaces you already have keep their layout.
  - The start page begins with what you do next: Quick Open, Search, New File, Open File, Open Folder and the bottom panel,
    with their shortcuts. Recently opened files come second and changed files third; other worktrees are no longer listed.
    With a single repository its name isn't repeated above or next to its files.
  - Grove no longer tells you that an agent is waiting for you. The "Needs you" bar at the top of the sidebar, the waiting
    mark on terminal tabs and worktrees, and what the bell did to them are gone. Terminal tabs still say "Running" while an
    agent works, and worktrees (off by default) still show their state.
- **Moving through text goes by what you see.**
  - `⌥←` / `⌥→` stop at words: a run of punctuation such as `});` is one stop, and Chinese goes by its words, as in other Mac
    apps. They used to stop at every bracket and at every single character. Deleting by word and double-clicking agree.
  - `⌃⌥←` / `⌃⌥→` stop at the parts of a name (`file|Name`, `file_|name`). They did the same as `⌥`.
  - With soft wrap on, `⌘←` / `⌘→` go to the ends of the row on screen, and pressed again to the ends of the line. Page Up and
    Page Down move by one screen; in long wrapped lines they used to skip several.
- **Selecting with the mouse is steadier.**
  - Dragging after a double-click selects word by word, after a triple-click line by line.
  - Held outside the editor, a drag keeps scrolling without having to move the pointer, and faster the farther out it is.
  - `⌥⇧`-drag selects a block, with a caret in each row. `⌥`-click on a caret that is already there takes it away.
  - `⌘D` and Select All Occurrences from a caret in a word find that whole word only: from `i` they no longer select the i in
    `if`. What you select yourself is still found inside words.
- **Typing does the obvious next step.** One `⌘Z` takes back only what was added, and the first three have a switch under
  Settings → Editor → Typing, where the switch for suggestions while typing is now too.
  - Return in a comment or in a Markdown list, task list or quote starts the next line with the same marker, numbers count
    on, and Return on an empty one ends it.
  - Typing the `>` of an opening tag in HTML or JSX adds the closing tag, and Return between the two makes room for content.
  - Pasting several lines of code moves the whole block to the indentation at the caret.
  - `case`, `else` or `end` typed at the start of a line moves back to where it belongs.
  - Backspace in an indentation of spaces goes back one step, as `⇥` goes forward.
  - Typing a closing bracket or quote steps over it only if Grove added it. One that was in the file before used to swallow
    what you typed.
- **`⌘C` and `⌘X` without a selection take the whole line**, and `⌘V` puts it above the current line, in any tab or window. They
  used to do nothing.
- **Selected text can be dragged**: within a file it moves, with `⌥` or into another editor it is copied, and `⌘Z` takes the whole
  drag back. Text dragged in from another app lands where you let go; it used to go to the caret.
- **Go to Last Edit Location** (Go menu, Command Palette) returns to where you last changed something, also when the tab is closed
  by now. It has no shortcut until you set one.
- **Menus say the same thing everywhere.**
  - Deleting one local history version asks first, as clearing a file's history already did. There is no copy of it elsewhere.
  - Red in a menu means the question that follows is red too: something is lost, a remote changes or history is rewritten.
    Move to Trash and Remove from List aren't red anymore, Delete Remote Branch, Clear This File's Local History and Skip are.
  - One action has one name, whichever menu it is in: Unstage All, Open File, Mark as Compare Base, Reveal in File Tree,
    Refresh All Repositories (`⌘R`) and Refresh This Repository, Split Right and Split Down, also in terminals.
  - Items show their shortcut wherever they have one, and follow the shortcuts you change.
  - Rest the pointer on a gray item to read why it can't be used.
  - The items for a path are always in the same order: Reveal in Finder, Copy Path, Copy Relative Path, Open on GitHub. What a
    click does comes first: comparing for a local history version, the Diff for a changed file.
  - A changed file in the Git panel can also be opened, opened to the side and revealed in the file tree. Untracked files can
    be added to `.gitignore` there. Several files selected in the file tree can be staged, unstaged and discarded.
  - Problems and the entries of Output have a context menu, and files in the search results can be opened, revealed in Finder
    and copied as a relative path.
  - Context menus and the menus of buttons have the background, edge and shadow of the other panels that float; in the dark theme
    most had the editor's background.
  - The status bar's language menu has the current language at the top.
  - A menu is at most 480 points wide, however long the names in it are. What is cut off shows in full on hover.
  - In the branch menu, the upstream is on the right in gray, just `origin` when it has the name of the branch. In the list of
    tags, so is the date.
  - The lists of the drop-downs in Settings and in New Worktree look like the other menus.
- **The menu bar is sorted by what you want to do.** All shortcuts are the same.
  - There is a Go menu for files, tabs, definitions, problems and history, and a Help menu, whose search field finds any item
    by name. The View menu went from 49 items to 30, with Diff and Markdown in submenus.
  - Edit has Find, Replace and the workspace replacements, Terminal has Find and Clear, and Git has Commit, Refresh and Run Git
    Command…. Comparing files moved to File.
  - What can't be done right now is gray, without its shortcut. Pressing the shortcut still says why.
- **`⌘W` in the Settings and About windows closes that window.** It used to close a tab of the editor behind it, or a terminal if
  you had been typing in one. `⇧⌘W` and Close Saved Tabs no longer close tabs behind these windows either, and `⌘F`, `⌘K` and
  `⌘D` in Settings no longer reach that terminal.
- **Merging, rebasing and resolving conflicts read as one flow**, from the command that stops to the push that follows.
  - The tab of an interactive rebase has the buttons of the banner in the Git panel: the next step, Skip and Abort. It used to
    send you to the banner. The buttons stay in one row, and what doesn't fit is under More.
  - What you read when something stops is what happened: how many files conflict, that a rebase stopped at `edit` for you to
    make changes, or which command failed. The message has a button that opens the first file, and it isn't shown when the
    tab of that rebase is in front. Going on and stopping again says "More conflicts at step 2 / 4", once.
  - Steps count commits only. Changing messages in an interactive rebase made the numbers too high.
  - Conflict markers say whose lines they enclose: "Ours · main", "Theirs · paging". The bar above the file counts what you
    have resolved, and stays after Mark Resolved to open the next file, or to continue after the last one. It is always one
    line; what doesn't fit is under More.
  - Accept All Ours / Theirs no longer asks: the message that follows has Undo. With a single conflict the two aren't there.
  - Clicking a conflicted file in the Git panel goes to its first conflict, and marking it resolved no longer opens a Diff
    you didn't ask for.
  - Only one button is black for the same step, the one in front of you, and it stays black with the commit box open as long
    as files conflict.
  - Files that conflict without markers have the bar too. If one side deleted the file, it says which and offers Keep and
    Delete…. For an image or another binary file you can switch between both versions and look before marking it resolved;
    it used to say "replace the file first". Marking such a file no longer asks.
  - Right-click a conflicted file to take one side's version of the whole file. If you have edited it, it asks first.
  - A cherry-pick or revert whose changes are all there already says so and offers Skip. Continue used to fail with Git's
    error.
  - While an interactive rebase is stopped, its tab shows where: a check mark on the commits that are done, "Stopped here" on
    the current one. When it finishes the tab closes; when you abort it, the plan is still there to change and start again.
  - Start Rebase and Reset in that tab are words. When Start Rebase can't be used, the reason is next to it. The author and
    the time of the commits give way to their titles when the tab is narrow, and messages no longer cover the buttons.
  - Questions mention that uncommitted changes are stashed only when there are any.
  - The message at the end says what came of it: "paging merged into main", "topic rebased onto main", "main is back to before
    the merge". It used to name the command.
  - After you rewrite commits that were already pushed, by rebasing, amending or resetting, Force Push… takes the place of
    Pull and Push, and the message after a rebase has it too. It still asks first, and it isn't offered when the remote has
    commits that were never on your branch.
  - Pulling when both sides have new commits asks whether to rebase or merge this once, instead of failing.
  - When uncommitted changes conflict on their way back, after a pull or rebase or from a stash, one message says so and opens
    the file. They stay unstaged, also after you resolve them, and then a message says the stash is still there.
  - Aborting names the files with unsaved edits that would be lost, and their tabs show the old content afterwards.
  - The banner says "Merge paging", "into main", where it had Git's message. A pull names the remote branch, `origin/main`.
    The second Abort, on the header of the conflicts, is gone.
  - A folded repository has one amber mark and one number: "merging", or "conflicts" when nothing else is going on.
  - The keys of an interactive rebase are in the right column of its menu, like everywhere else.
  - Merging a worktree asks with the number of commits and files it brings in, and the message afterwards offers Remove
    Worktree….
- **A window without a workspace says what you can do next**, and keeps the files you open in it.
  - It lists the ways to open something, with their shortcuts, and your recent workspaces below. It used to have three buttons;
    recent workspaces were only in menus. `↑↓ ⏎` work as on the start page.
  - A recent workspace that can't be found stays in that list in gray, with its path. Plug the disk in and it can be opened.
  - The status bar no longer says "No repositories" as well.
  - Quick Open (`⌘P`) in such a window lists recent workspaces, and typing filters them. With a workspace open they come up
    while you type, after files. `⏎` opens one in this window, `⌘⏎` in a new one.
  - The sidebar and the history panel say that no folder is open yet, where they were blank.
  - Open a file on its own and the sidebar names the repository it is in, with a button that opens it. The file stays open.
  - The files are there again after you quit and reopen Grove.
- **Cloning takes what you have on the clipboard and shows how far it is.**
  - Copy the address of any page of a repository on GitHub or GitLab, or a whole `git clone …` command, and the dialog fills
    in the repository. It used to take the page's address as it was, and the clone failed.
  - The parent folder doesn't have to exist: the dialog says it will be created. In a window without a workspace it starts
    next to your most recent workspace, not in your home folder.
  - The progress is in the status bar too, with a × that cancels it, so it no longer goes away with the sidebar. A window
    without a workspace shows it in the middle, says where the clone goes, and opens it when it's done.
  - When a clone fails, "Edit and Try Again" goes back to the dialog with everything you filled in.
  - One message says "Cloned and opened hello-world", where there were two.
- **Opening a folder inside a repository opens the repository**, and selects that folder in the file tree. The title and the recent
  workspaces show the repository's name; they used to show the folder's.
  - A recent workspace that can't be found is gray in every menu, with the reason in its tooltip, and can be opened again when
    its disk is back. Trying to open it used to remove it from the list. The error says that the disk may not be connected.
  - The message after Clear Recent Workspaces has Undo. The menu of the workspace name no longer has an empty Recent group.
  - The Open panel says that it replaces the current workspace only when there is one.
- **Removing a repository from the list can be undone.** The message says which one it was and has Undo, which puts it back
  where it was. It used to disappear without a word.
  - Show Removed Workspace Repositories lists them by name, so you can bring back one; it used to bring back all of them.
  - When a folder is open, the order you drag its repositories into is still there the next time. Grove keeps it in its own
    settings, not in your folder.
  - File → Save Workspace As… writes the repositories in the list, with the ones you added and in their order, to a
    `.code-workspace` file you can take with you.
  - With no repository left, the buttons that add one are in the middle of the window, and the sidebar has one sentence.
- **What you open from outside goes to the window it belongs to** (`open -a Grove`, the Dock icon, another app).
  - A file opens in the window that has its repository, and that window comes to the front. It used to open in whichever window
    was in front. Open File… inside a window still opens the file there.
  - A folder inside a repository that is open brings its window forward and is selected in the file tree.
  - A `.code-workspace` file opens in the window in front if that one has no workspace yet, as folders do.
  - Several files dropped on the Dock icon open together.
  - If a workspace that was open the last time can't be found at launch, Grove says which one, and what it opened instead. The
    window used to be missing without a word.
- **Stashing asks what to call it, and tells you what is in a stash.**
  - Stash Changes… opens a dialog with an optional message and the command it runs. New files go into the stash too unless you
    uncheck them; they used to stay behind without a word. The message at the end says how many files went, with a Pop button.
  - Select files in the Git panel to stash only those, from their context menu.
  - Pop Stash asks which one when there are several. It used to take the newest.
  - A stash without a message shows the names of its files instead of Git's "WIP on main".
  - The files of a stash have the colors and letters of changes, and one of them can be applied on its own.
  - Dropping a stash says how many files it holds, and the message afterwards has Undo.
  - With more than 50 stashes the header counts all of them. A list that can't be read says why.
  - Files added with `git add -N` no longer make stashing, popping and applying fail.
- **Worktrees and stashes are below the changes in the Git panel**, so showing them no longer pushes your changes down.
  - Show Worktree List and Show Stash List in the View menu and the Command Palette switch the two lists. They are still off by
    default.
  - Worktrees stay in one order, by name, with merged ones last. They used to change places whenever an agent started or stopped.
  - A worktree whose folder is gone says so, and its button is Prune….
  - Each worktree shows its state as soon as it has been read, without waiting for the others. In a narrow sidebar the name stays
    readable.
  - A worktree that is open as a repository next to its main repository no longer lists all worktrees a second time.
  - A clean repository that is the only one always says "No uncommitted changes".
- **The arrow keys walk the whole Git panel**: they stop on group titles too, `→` opens a group, worktree, stash or folder, and
  `←` closes it or goes to the row above it. Passing a worktree with them no longer expands it; click it or press `⏎`.
- **New Worktree and Remove Worktree know more before you press the button.**
  - A new worktree can start from a remote branch, or check one out; then the local branch tracks it.
  - The branch lists follow the repository while the dialog is open. A branch that was deleted, or that another worktree has
    checked out, says so, and when New can't be used its tooltip says what is missing.
  - Removing one asks once, with the number of changes and commits that would be lost, and says that its section and tabs close
    with it. It used to ask twice, and only the second question said what was lost. If something new appears in there in the
    meantime, nothing is removed.
  - A worktree with submodules can be removed now; git refused, even when nothing in it had changed. Changes, unpushed commits
    and stashes that are only in its submodules are listed first, and submodules open in the workspace close with it.
  - Menu items that can't be used are gray with the reason in their tooltip, where some were missing.
- **A changed submodule in the Git panel has a submodule's menu**, with staging in it; it had the menu of a file, with Open grayed out.
  - Its row says "New commit" or "Changed inside", and its Diff has a button that updates it to the recorded commit.
  - Adding one to the workspace no longer asks first, and once it is there the menu says Go to Repository.
- **Open Editors keeps the current tab in sight.** It scrolls to the tab you change to, and half a row at the bottom shows that
  there are more.
  - Its title has the number of tabs, a dot when the section is folded over unsaved changes, and a menu: Save All, Close Saved,
    Close All, Hide This Section. A line separates it from the file tree.
- Grove has one look. The second style (rounded cards on a window backdrop) is gone, and with it the Style, Window backdrop
  and Material settings; if you had picked it, Grove now opens in the look everyone else had. Python docstrings are always
  colored as strings.
- Colors now say two things only: how the code changed, and what has stopped until you decide.
  - Amber is kept for the second: a merge or rebase that stopped, conflicts, a file changed on disk. It is always a block
    with words in it ("merging", "conflicts"), never a small dot. Terminal tabs and worktrees write "Running" where they
    had a spinner.
  - Modified is blue instead of yellow, in the file tree, the Git panel and history; added is green, deleted and errors are
    red. Counts, "Ready to merge" and the like are gray.
  - Clean repositories no longer get a green check, and the colored dots that stood for repositories are gone: "All
    repositories" in history writes the repository's name on every commit.
  - The selected row looks the same in every list, and a bar on its left shows which list has the keyboard.
  - In the dark theme the current branch, switched-on filters and other text in the accent color are readable with the
    default Black accent, and so are placeholders in input fields. Terminals have the same background as the editor.
- The same thing looks the same everywhere. Colors, grays, heights, spacing, overlays and buttons each come from one short
  list now.
  - Diffs, the marks next to the line numbers, inline changes and conflicts use the green, red and blue of the file tree. They
    used to have a second set of their own, so "added" was one green in the sidebar and another in the diff. In a conflict,
    yours is green and theirs is blue.
  - In the dark theme with the default Black accent, Commit and the other main buttons are light with dark text. The mid gray
    they had looked switched off. Buttons that can't be pressed look the same everywhere.
  - The filter box of the file tree is at the top of the sidebar, where Search has its box.
  - Changed files in the Git panel and on the start page have the color of their name in the file tree; Settings → File Tree → "Color file names by Git
    status" covers both.
  - Icons in the Git panel, Quick Open and search results no longer have a tile behind them; tabs and the title bar path keep
    it. The commit graph has clearer colors in the light theme.
  - Code blocks in the Markdown preview have the editor's colors, and its notes and warnings the ones used elsewhere. Links
    are underlined: with the default Black accent they looked like the text around them.
  - Tooltips, popups, dialogs and notifications have the same edge and shadow, and a drop target always has the same ring.
  - Times, hashes and placeholders are easier to read in both themes.
  - An empty workspace says so once, in the middle of the window, instead of in every panel.
- The sidebar shows more and has fewer rows of its own.
  - The buttons of a page (new file, refresh, collapse all…) are in the row of the tabs, always visible, and what doesn't fit
    is in a "More" menu. The title rows that held them are gone, on all four pages.
  - Buttons of a file, a group or a repository show while you point at its row, and the count or the letter when you don't.
  - Everything starts on one set of lines on the left and ends at one distance from the right edge. All arrows are one size, and
    file icons are as large in the Git panel as in the file tree. A repository in the Git panel is as high as in the file tree.
  - Rows reach the edge of the sidebar; the strip you drag to resize it no longer takes 6 points from them. In a list long
    enough to scroll, the buttons at the end of a row stay to the left of the scroll bar, so a click on them always lands.
  - In a narrow sidebar the commit button says "Commit 3" instead of cutting its sentence off.
- Moving the pointer along the sidebar's tabs and buttons, the editor tabs or the rows of the file tree no longer makes the
  tooltip flash in the wrong place: over the icons you were pointing at, or far below the row. The tooltip of a file tab is
  right under the tab.
- Editor tabs:
  - Every tab starts with the file's name. What used to be a prefix ("diff: ", "Preview") is a gray word after it: "cart.go
    Unstaged", "README.md Preview", "main.go 3f2a91c".
  - When the tabs don't fit, they fade out on the side where there are more, and a button after them lists them all.
  - With the editor split, only the group that has the keyboard has the dark line on its current tab; it is gray in the others.
- The code area:
  - Diffs have the font size and line height of the editor.
  - The current match has an outline, so it stands out from the other matches. Selecting a word highlights it only where it is
    a whole word.
  - The code starts at the same place in every file up to 9,999 lines, and the minimap has no slider when the whole file is
    visible. The horizontal scrollbar shows only while the pointer is in the editor.
  - The suggestion list closes when you click somewhere else.
- Diffs:
  - The line under a diff is gone. Which change you are at, how many lines were added and deleted and what is compared are
    in the status bar, which says "read-only" only when you can't edit the diff.
  - A bar that hides unchanged lines says so once instead of on both sides, and runs of fewer than four lines aren't hidden.
  - The file tree follows a diff of uncommitted changes like it follows a file, and "Reveal Current File in File Tree" works there.
  - A diff of two images has only the buttons that do something for images.
- Going through a Diff:
  - What you are looking at stays where it is. Staging a hunk, typing next to unchanged lines that are folded, staging
    something in a terminal or another program changing the file used to move the text, sometimes by dozens of lines. The
    change you are at is still the same one afterwards, and unchanged lines you expanded stay expanded.
  - A Diff opens on its first change, also when that is far from the top, so `J` goes to the second one. The change you are
    at has dark line numbers, in read-only Diffs as well.
  - At the last change, `J` or the arrow button goes on to the first change of the next file, and `K` at the first change
    back to the last one of the file before. The keyboard goes along, and Diffs of images and binary files are passed
    through the same way.
  - `⌘F8` and `⇧⌘F8` do the same as `J` and `K` in a Diff; with a caret they count from its line. They used to start over at
    the first change.
  - A change far to the right in a long line is scrolled into view sideways too.
  - Going to another file with `⌥J` or `⌥K` scrolls the list so you see its row, and in the history it selects the file.
  - `⌘K ⌥⌘S` stages the current change, `⌘K ⌘N` unstages it and `⌘K ⌘R` discards it, the keys VS Code uses. With lines
    selected they act on those, and in a Diff without separate changes (a new, deleted or binary file) on the whole file.
    The buttons say the keys, and all three can be rebound.
  - After staging the last change of a file the tab stays and says "All changes in this file are staged", with a button
    for the next file. `J` goes there too; it used to start over at the top of the list.
  - The right-click menu of a new, deleted or binary file's Diff can stage, unstage and discard the file.
  - The bar for selected lines counts the lines that changed, not all that are selected. It used to offer "Stage 5 lines"
    when only one of them had a change.
  - Staging and unstaging in a Diff no longer pop up a message: you see it happen.
  - What the lines don't show is said in a bar above them: a rename and the old path, a file mode ("Mode changed from 644 to
    755 · Content unchanged"), line endings, the encoding, and a newline added or removed at the end. Such a Diff used to
    show two identical sides. When only leading or trailing whitespace differs and it is ignored, the bar has "Show
    Whitespace Changes".
  - The status bar calls the Diff of a deleted file "Deleted file", as it calls that of a new one "New file".
  - Submodules have their own icon in the lists of changed files, those of a commit included, and their Diff no longer
    offers to open them as a file, which only led to an error.
  - An empty file says so instead of showing an empty line 1, and `+1 −1` in the status bar always match the file list.
  - Two different things have their names above their sides: the paths of two files you compare, the branches of a
    conflict, and the names and titles of two commits. The Diff of a commit has the commit's title in the status bar.
  - Lines that are alike face each other. One line inserted at the start of a change used to shift everything after it, so
    each line stood next to a different one and all of it was marked.
  - Within a line, only what differs is marked, in one piece. A renamed call no longer leaves unchanged brackets and
    operators marked, and a line that was rewritten has its color without every word marked on top.
  - A new or deleted file has one column of line numbers and no empty last line, and all of it counts as one change, blank
    lines included.
  - The row of folded lines is one strip across both sides with its text in the middle, and with the pointer on it it says
    what a click does: "Expand 22 Lines", "Expand 20 Lines Down".
  - Folding unchanged lines is called Show Only Lines Around Changes on the button, in the menus and in the Command
    Palette, where it was Full-File Diff, the opposite of the button.
  - `⌘Z` undoes a change discarded from the keyboard when there is no caret in the file yet, and `J` after that still jumps.
- The bars above the text and the card of a change say what their buttons do.
  - The conflict bar writes out Accept Ours, Accept Theirs and Accept Both, with a dot in the color of the side, and the two
    that take a whole file. They were icons that had to be learned. "Mark as Resolved" is the main button once nothing is left.
  - Refresh, Search Again, Copy All and the like are words too, and "Replace 3 in This File" is the main button of a
    replacement's preview.
  - The card that opens from a changed line says which change it is, then +12 −3 like every other count, and the keyboard
    stays in the editor when you press one of its buttons. The old lines in it are colored like in the Diff, with what
    changed in them marked.
- Find in a file (`⌘F`, `⌥⌘F`) works like Search in the sidebar:
  - Match case, whole word and regular expression are inside the box, and a replacement can use `$1`. A mistake in
    a regular expression is said next to the box.
  - "Replace" and "Replace All" are written out, and the two boxes are the same size.
  - The match you jump to is never under the find bar or the lines that stick to the top.
  - With a match selected, `⌘F` starts at that match and keeps the term, which matters for a regular expression. Esc leaves
    the caret on the match you got to instead of taking it back to where it was.
  - `↑` `↓` in the box step through what you looked for before, also after a restart. A button limits the search to the
    selected lines, and Replace All says how many it replaced.
- The Markdown preview keeps your place and has one right edge:
  - `⇧⌘V` shows the same place in the preview and in the source, both ways, and the keyboard goes along: Space and Page Down
    scroll the preview at once. It used to open at the top and leave the source where it was.
  - A search result, `:42`, a problem or a definition in a file shown as a preview opens the source at that line. The
    outline, the breadcrumb and `@` go to the heading in the preview instead, and all of these, links to a heading
    included, are steps of Back and Forward.
  - `⌘F` in a preview opens the find bar in the source, at the same place. Commands that change the source or move its
    caret can't be run while the preview hides it, and the Command Palette says why. They used to change text you
    couldn't see.
  - The tab of a preview has an eye and "Preview" after its name. The outline and the breadcrumb follow what you are
    reading, and the status bar no longer reports a caret that isn't shown.
  - Text is at most 900 points wide, so long lines stay readable in a wide window, and code blocks, metadata, `<details>` and
    text in lists end at the same edge. Wide code, tables and images still get the whole tab.
  - Code blocks have no header row: the language is at the top right, and the copy button takes its place while the
    pointer is on the block. Metadata at the top of a file starts as one line.
  - `⌘A` `⌘C` in the preview of a large file copies all of it. It used to copy the few screens around you, or nothing
    after scrolling, without a word. "Copy as Markdown" (`⇧⌘C`) works there too.
  - A picture that can't be shown says why next to its name ("Can't find docs/images/gone.png"), and one that is still
    loading has a spinner.
  - The context menu has "Go to Source Line", and "Open Image" on a picture. Go to Source Line and a double click always
    land on the text you clicked, not on the empty line below it.
  - In Chinese text, a line break inside a paragraph no longer shows as a space, and inline code after a full-width comma or
    colon sits in the middle of its background.
  - Footnote numbers and superscripts are raised, small headings and the titles of alerts are closer to their text, and an
    empty file says that it is empty.
- Blame and search results:
  - While the blame column is open, the end of the line and the status bar don't repeat what it says. In a file with a single
    commit the column is light instead of dark.
  - Search results opened in the editor show the line numbers of the files only, not a second column of their own.
- The history panel shows more commits and says things once:
  - It has the lines of the sidebar: rows reach both edges, and titles, dates and files start where they do in the file tree.
  - The title is always "History", with the repository after it when there are several. It used to turn into a branch, a tag
    or a worktree. What you can take away again is a pill with an ×, now "Agent Commits Only" too.
  - The filter button is called "Display" and also has the commit graph, which was hidden in a right-click menu.
  - Rest the pointer on a commit for a card with its full title, author, time, branches, tags and hash. Blame shows the same
    card in its column, at the end of the line and in the status bar.
  - Older commits load as you scroll. The "Load 200 More" strip under the list is gone.
  - Expanding a commit leaves its branches where they were, and there is a gap after its last file.
  - "Agent Commits Only" looks through the whole history instead of the commits loaded so far.
  - "Uncommitted changes" is only listed when you look at the whole history, not in a search or the history of a file.
  - A saved version of a file is one row like a commit, under the same dates, with a clock and its time.
  - `⌘F` searches the history when the keyboard is in it, and "Search History" in the Go menu opens the panel too. The help on
    what you can type is inside the box.
  - When nothing matches, a button clears the search or the filters, and a history that couldn't be read has "Try Again".
  - What you picked stays picked. In All Repositories the highlight used to slide to another commit when new ones came in,
    a commit picked while the history was being read again could jump back to the one before, and comparing two commits
    could scroll to the wrong place.
- In the search results, the selection stays on its match when a file above it changes on disk: `⌫` and `⌘↩` used to act on
  whatever had moved to that line. In the file tree, a selected file is selected again when its folder is opened again,
  and when it is deleted, the row next to it is selected: the arrow keys used to start over from the first row.
- The bottom panel has a header you can find things in, and gives its room to the terminal:
  - Problems and Output are always on the left, the terminal tabs after them with "+" right behind the last one, and Split
    Right, "More", maximize and close on the right. The arrow next to "+" lists the profiles, Run Task and all terminal tabs.
  - A terminal tab is called what runs in it ("npm", "vim") and "Terminal" otherwise; a number is added only when there are
    several. Names you gave, tasks and profiles keep theirs. A split tab has an icon that shows how it is split.
  - In a split terminal a line on top shows the pane that Split Right and "More" act on. The × of a pane appears only when the
    pointer is near its top, so it no longer covers what you're reading.
  - A shell you end yourself (`exit`, `⌃D`) closes its pane, also when the command before it failed. One that ends with an error
    keeps its output, with the exit code, Restart and Close in a strip below it instead of a card over the last lines. A shell
    that can't start says which program is missing.
  - Closing the last terminal closes the panel and puts the keyboard back in the editor. `⌘J` opens it again with a new
    terminal, not with an empty page.
  - "More" → "Bottom Panel on the Right" puts the panel beside the editor and back; it is in the View menu and the Command Palette too.
    Dragged narrow, its header keeps the tabs and moves the rest into "More".
  - The area above, below and beside the panel meets it in one thin line, without the gaps there used to be.
  - Split Right, Split Down and closing a pane were each twice in the Terminal menu, once without a key. They are there once,
    with `⌘D` and `⇧⌘D` while the keyboard is in a terminal; in the editor `⌘D` still selects the next occurrence.
    Clear and Find in Terminal are in the Command Palette. Shortcuts you set for the entries that are gone keep working,
    in a terminal.
  - Problems has "Errors Only", and an empty list offers to lint the current file. In Output only the command that failed
    is red, not all of its text, and a button copies a command with its output.
- The title bar and the status bar:
  - In a narrow window or at a large zoom the title bar gives up its buttons first and the names last. Quick Open gets
    shorter and then becomes a magnifier, Fetch moves into the "…" menu, and only then do Back, Forward and the path go. The
    branch keeps at least its first letters, and a file name that doesn't fit is cut in the middle, so its ending stays
    ("retry_fai…ents.go"). Buttons no longer lie on top of each other or leave the window.
  - Everything you can click in the title bar has the same height, the same light gray under the pointer and icons of one
    size, and the branch is written as large as the path. An open panel is the filled part of its icon instead of a gray
    square, and the right panel's button is the last one, where the panel is.
  - The title bar of a window in the background is dimmed.
  - The branch button says what the repository is on: "main · merging", "feature/x · rebasing" with the branch being rebased,
    or "Detached HEAD · 8122999" instead of Git's "(detached 8122999)". The file tree, the Git panel and the Command Palette
    write it the same way.
  - A repository that couldn't be read says "Failed to load" there, with the reason, Retry, Copy Error and a terminal in its
    menu, and keeps its "…" menu. For a folder without Git the button offers `git init`.
  - The entries of the "…" menu show their shortcuts.
  - Everything you can click in the status bar is as tall as the bar and gets the same light gray under the pointer; what
    you can't click doesn't react. Click the caret position to go to a line.
  - "Unsaved", conflicts and other things that come and go are left of the caret position, so the position, language and
    encoding no longer jump when you start typing.
  - A Git command that is running is written in the status bar only, also when it runs in another repository ("infra: Push… ·
    2 more"): click it for the queue, × cancels it. The title bar has no queue button anymore, and Pull and Push there spin
    while they run and are gray while they wait. The progress of Fetch All comes after the summary instead of pushing it away.
  - Errors and warnings are counted separately in the status bar, with the icons of the Problems panel. With one repository
    the count is called "Changes", as in the Git panel, and a merge under way is only written next to the branch.
  - Right-click the file name in the title bar for the menu its tab has. In the workspace menu the recent workspaces line up
    with the other entries, and with a folder open its last two entries say "Reveal in Finder" and "Copy Path".
- The Command Palette and Quick Open:
  - They open over the search box in the title bar instead of in the middle of the editor. Names start under the text you type
    in every mode, and notes are below the list, so rows no longer jump.
  - Quick Open lists only the files your letters line up with: "page" no longer brings up every path with a p, an a, a g and
    an e in it. Words can come in any order ("button design" finds `design/Button.tsx`), in the file tree's filter too, and of
    equally good files those of the current repository come first. When nothing matches, one row searches all files for the
    text.
  - A pasted path or compiler message (`src/a.go:12:5: undefined: x`) opens the file at that line, also outside the workspace.
    The full-width `：`, `》` and `＠` of Chinese input methods work like `:`, `>` and `@`.
  - `⇧⌘P` starts with the five commands you ran last. It finds settings too, with their value, and Return shows the setting in
    the Settings window. A command found by its name in the other language says so, and commands with the same name are listed
    once.
  - `:` and `@` show the line or symbol in the editor while you choose; `Esc` scrolls back.
  - `?` lists every way to search with its shortcut. These shortcuts (`⌘P`, `⇧⌘P`, `⌘T`, `⌃G`…) also switch while the palette
    is open, and `Page Up` / `Page Down` and `⌃N` / `⌃P` move the selection.
  - The selected file has a button that opens it to the side (`⌘↩`).
  - Recently opened files that were deleted are no longer offered, ignored files you opened before are found by name, and an
    unknown command after `>` is no longer one Return away from running in the terminal.
- Without a language server, the outline of TypeScript and JavaScript files has interfaces, types, enums and class methods,
  and comments and templates no longer add entries to it.
- Dialogs:
  - New Branch and the branch name of New Worktree say right away when a name is taken or Git won't accept it, like New Tag
    does. The answer used to be an error from Git after pressing the button.
  - With several repositories, the name is in front of the title in every dialog about one of them ("web: Switch to dev?"),
    also for switching, checking out, reverting, merging, stage all with conflicts, submodules, worktrees and signing in.
  - The line of keys at the bottom left is gone: `⏎` is drawn on the button it presses, and Cancel's tooltip has `Esc`. In the
    English dialog that asks before quitting, that line lay on top of Cancel.
  - A dialog stays where it opened: the command it will run is shown from the start, with `…` for what isn't filled in yet,
    instead of appearing (and pushing everything up) once the form is complete. A long command takes two lines and then
    gives up its middle.
  - Folders are written with `~`, New Worktree accepts `~`, and a path too long for its field shows its end. Clone names the
    whole folder it clones to in the command.
  - Red is left for what can't be got back: the questions about saving a file and about unsaved files when quitting have a gray
    question mark. English titles are in sentence case.
  - Signing in and unlocking a key show the command that makes Git or the keychain remember it in a block with Copy. The first
    connection to a host shows its address, key type and fingerprint on one line each, with "Copy Fingerprint", instead of
    ssh's whole text. Git's error output has Copy too.
  - Quitting or switching with unsaved files asks "Save customers.go before quitting?", or says how many files. Removing a
    worktree shows its folder and the command like other dialogs, and locking one has a label over the reason.
- Settings:
  - A page is one column: controls are the same width with both edges in line, switches end where they do, and in a wide window
    the page no longer pulls names and controls apart.
  - Units are in the field after the number ("13 pt", "10 MB") instead of in the setting's name. Pages with several blocks give
    each one a title.
  - Terminal profiles and self-hosted Git servers take one row each, under a description of full width. A profile's arguments and
    environment are behind "More". The snippet, formatter and linter tables have lines between their rows.
  - In the dark theme a switch or a checkbox that is on is light, like the main button. It used to be the darker of the two.
  - Settings you changed have a short bar in front of them. Point at one for "Restore Default", which puts only that one
    back; "Show Changed Only" in the "⋯" menu lists them all.
  - A search says how many settings it found, and in the list on the left how many are on each page. Results say which block they
    are in ("Editor › Save"). A search that finds "Format on save" no longer lists every formatter with it.
  - Restoring all settings, importing settings and resetting all shortcuts can be undone from the message that follows.
  - The question before importing settings gives the number of settings once.
  - Questions and messages about settings show in the Settings window. They used to bring the main window to the front.
  - The pages have a new order: the editor and its tools follow the look and the language, then the sidebar, terminals, shortcuts
    and updates. "Formatting" is now "Format & Lint".
  - The formatter and linter tables start with the languages of the workspace and those you changed; the others are behind "15
    more languages".
  - Descriptions are one short sentence that says what the name doesn't, and are left out where there is nothing to add.
  - Language servers: the warning about running code from the repository comes first, a server that is off no longer has a state,
    and Stop is there only while it runs. What all of them do is written once, below the list.
  - The Git author's name and email show in gray what Git uses when they are empty.
  - Right-click a shortcut to change, remove or reset it, or to copy its command's name for `keybindings.json`.
- About says what Grove is, shows the macOS version and chip next to Grove's, and "Copy Version Info" copies them for a bug
  report. The folder of the logs is written with `~`.
- Search in the sidebar:
  - Match case, whole word and regular expression are inside the search box, and "Replace All" inside the replacement.
  - The name of the file you're in stays at the top while you scroll through its matches. Click it to go back to its row.
  - Collapse all files leaves just the file names with their counts. Line numbers are right-aligned.
  - When nothing is found it says which conditions were on, and "Search Without Filters" drops them and searches again.
  - Several matches on one line are one row, with all of them marked and their number at the end. Replacing or dismissing the
    row acts on all of them.
  - `⌘Z` in the list puts back what you dismissed, one step at a time; a list with nothing left offers "Restore". The context
    menus copy a line or all results.
  - `⇧⌘F` on a match you just jumped to keeps the term, the results and what you dismissed. Any other selection becomes the
    term, already selected, so typing replaces it. `↑` on the first result goes back to the box.
  - Folding "Files to include / exclude" no longer clears them: conditions that are on show as pills under the box, and ×
    drops one.
  - A mistake in a regular expression is explained in your language, and the box gets a red edge.
  - In a narrow sidebar a file's name and its folder shrink together, and with the replacement open the code around a match
    gives way before the new text does.
  - "Open Search Results in Editor" remembers how many lines of context you chose last.
- From a search result to the editor:
  - While the Search page is open, every match in the file you're looking at is marked, in the text and along the scroll bar.
    The marks move with your edits and go away when you leave the page.
  - `F4` goes to the next result and `⇧F4` to the previous one without leaving the editor, across files; the list follows.
- Replacing across files is easier to look over and to take back:
  - "Preserve Case" (off by default) writes the replacement like the text it replaces: `discount` → `rebate` also turns
    `Discount` into `Rebate` and `DISCOUNT` into `REBATE`. The find bar has it too.
  - "Undo" on the message after a replace works at once, without a question. Earlier replaces can be undone as well, the last
    one first; the command in the Command Palette and the link above the results still ask.
  - Files that aren't open are kept in local history before they are replaced, up to 256 KB each.
  - The preview follows the results and the replacement by itself. `↑` `↓` in its bar go to the previous and next file, and
    after replacing in one file it shows the next.
  - When nothing is left to replace, the list shows the files that were changed, and "Replacing…" turns into the result in
    the same message.
- Small things you look at all day:
  - A search result keeps the match in view when the line is too long for the sidebar, and the line above the results shows
    in full, on two lines if it has to.
  - Completions show the letters you typed in bold.
  - History titles move left where the graph is narrow: the space for it follows the commits on screen, and changes only
    once you stop scrolling.
  - The current line's highlight runs on under the minimap, and an untracked folder on the start page has a folder icon.
- Language features while you write:
  - The completion list scrolls the way lists do: going back up with `↑` first moves through the ten rows you see, and the
    list only scrolls at its top. It has a scroll bar, the wheel scrolls it, and `PageUp` / `PageDown` go a page.
  - Completions whose upper and lower case also match come first, then those that start with what you typed, then those with
    a word inside that does (`ser` finds `HTTPServer` before `observer`).
  - A long name is written out as far as it fits; the type next to it is shortened first.
  - When the language server's answer comes after you have moved down the list, the row you are on stays selected.
  - A long hover card is at most half as high as the editor and scrolls; the declaration and the line with the file stay put.
    It opens above or below the name, wherever there is more room, and moves left only as far as it has to.
  - Documentation in hover cards, next to completions and in Signature Help is laid out as Markdown, with headings, lists,
    code and links you can click, and declarations are colored like the code.
  - A hover card also says where the name is defined when a language server answers, not only when the name was looked up;
    click it to go there. A problem on that spot comes first, with **Quick Fix…** and its shortcut under it.
  - The card next to the completion list shows only when it has something to add: documentation, or a name or type that
    didn't fit in its row. It can be scrolled, and keeps its height while the next one's documentation is on its way.
  - In Signature Help, `↑` / `↓` go through the overloads (`2/3`); with a single one, or after `Esc`, they move the caret.
  - `F2`, `⌘.`, `⌘F12` and `⇧⌘Space` no longer do nothing without a language server: they say which one they need and offer
    to enable it, or copy its install command when it isn't on this Mac. The Command Palette names it too ("gopls is turned
    off"), a server that is still starting says so, and so does a language that has no built-in server.
  - `F12` says when the caret isn't on a name.
  - References are always listed in the sidebar's Search page, by file, whether a language server or a search by name found
    them; the line above says which. `↑` / `↓` show each one in the editor, the definition is marked, and **Back to Search**
    brings back the search you had. Several implementations are listed the same way.
  - Rename Symbol opens a box right under the name, in the editor's font, instead of the Command Palette. It says at once
    when a name can't work (empty, with a space, starting with a digit), shows that it is waiting for the language server,
    and when the server refuses, the box stays with what you typed and the reason.
  - Code Actions open in a menu at the caret, in groups; the ones you can't use say why. Type to filter them. While the
    language server is asked, a spinner shows next to the caret, and `Esc` stops waiting.
  - The refactor preview opens at the file you started in, and says in one place, in at most two lines, that nothing has
    changed yet and what **Apply** will do. Only files open in the editor carry a tag.
  - When files change after the preview was made, the list marks each of them, and a rename has **Recalculate** to work the
    changes out again without starting over.
- The editor tells you more without a click:
  - The problem on the line you're on is written after the line; Settings → Editor → "Problems at line end" also has
    all lines or none. `F8` / `⇧F8` go to the next / previous problem, across files and repositories.
  - The scroll bar shows changes, search matches and problems in three lanes, so you can see where the next one is.
  - The title bar ends with the function, class or heading you're in; click it for Go to Symbol.
  - Hold `⌃` and press Tab: the tabs you used last are listed, and the one you stop on opens when you let go. A quick
    `⌃Tab` still goes back to the previous tab.
  - Go to Implementation (`⌘F12`) and Go to Type Definition, for languages with a running language server.
  - Hovering a problem offers Quick Fix…, wherever the cursor is.
  - `⌘K` starts the editor's two-stroke keys, as in VS Code: `⌘K ⌘0` folds everything, `⌘K ⌘J` unfolds it, `⌘K ⌘/` toggles a
    block comment, `⌘K Z` toggles soft wrap. The status bar shows that a second key is expected. **Run Git Command…** no longer
    has a key: type `>git ` in the Command Palette, or give it one on the Shortcuts page of Settings.
  - The Problems panel has one section per file, and each row starts with the message instead of the path.
  - The minimap is off by default, which leaves its 100 points to the code: the scroll bar next to it already shows where
    changes, matches and problems are. Settings → Editor → Minimap brings it back.
  - New setting: line height.
- With a single repository, Grove stops repeating its name and branch.
  - The Git panel has no repository header any more: it starts with the commit box, and a clean repository says so.
  - The file tree has no repository row either: it starts with the files, one level further left. Right-click the empty area
    below them, there or in the Git panel, for the repository's menu. The branch is in the title bar only.
  - The path in the title bar starts at the first folder when the repository and the workspace have the same name, and the
    history panel's header no longer offers "All Repositories".
  - Search results, Quick Open, Open Editors, Problems, definitions and symbols show a file's folder without the repository in front, and
    terminal tabs, tasks and the refactor preview leave its name out too.
- Pull and Push show up only when there is something to pull or push, with the number of commits next to the icon, in the
  title bar and in the Git panel. "Pull All" follows the same rule. The commands stay in the Git menu.
- Push works when the branch's upstream is set but missing on the remote: after the first commit in a clone of an empty
  repository, or when the branch was deleted there. It used to say "in sync with origin".
- Marking a conflicted file as resolved asks first where Git can't tell whether you're done: markers left in a file too big
  for the editor, a file deleted or renamed on one side, a submodule, a binary file. The question says what will be kept.
- Removing a repository from the list no longer moves the selection in the Git panel to another file, where Space would have
  staged that one instead.
- A merge or rebase that stopped has one button to press: it opens the first conflict, goes to the next one, marks the file as
  resolved and finally continues, always in the same place. The commit box stays folded until you want to write the message
  yourself ("Write a Message…"), instead of offering a second way to finish.
- A diff without room for two columns is shown unified, and side by side again when there is room. Once you pick a layout
  (`⌥⌘L`), it stays.
- Commits in the history panel give at least half the width to the title. The time appears when you point at a commit; the
  date header already says which day it was.
- Making the font larger or smaller keeps the line at the top of the editor where it was.
- The status bar keeps to the file you're in: size and modification time moved to the tab's tooltip, and it no longer
  repeats that a file has uncommitted changes. The Output and Problems tabs of the bottom panel have their names on them.
- `⌘P` finds files, commands and repositories in one list, by their English or Chinese names. `⇧⌘P` (or `>`) still leaves
  files and repositories out.
  - Git commands say which repository and branch they act on, and why when they can't run ("Git · web · main · no
    stashes").
  - A command that changes something isn't preselected: Return does nothing until you press ↓, so typing a name and
    pressing Return can't push by accident. Files, repositories and commands that only open something are preselected as
    before.
  - Picking a repository switches to it, like ⌘1–9.
  - The row you moved to stays selected when the list is updated while a repository's files are still being read.
- Git commands from the menu bar, a shortcut or the Command Palette, and the branch and Push / Pull buttons in the title
  bar, act on the repository of the tab you're looking at, however you got to it (⌘P, a search result, switching tabs).
  They used to stay on the repository last clicked in the sidebar, so ⌥⌘P with a file of one repository open could push
  another. Clicking a repository in the sidebar still switches to it; when that isn't the open tab's repository, the
  title bar shows its name before the branch. Terminals and the history panel don't follow the tab.
- Staging, discarding or resolving the file you're reviewing in the Git panel shows the next one in the main area. Only
  the selection used to move, so the next ↓ skipped a file you hadn't seen. The next one is the next file that isn't
  staged yet, across repositories; after the last one the selection stays on it, so pressing Space again takes back that
  file. Staging a whole group with its + leaves the main area alone.
- Staging whole files saves their unsaved edits first, as staging a hunk does: a file, the selected files, a group's +,
  Stage All, and a commit with nothing staged ("Commit all N files"). They used to take the text on disk, so what you had
  just typed was left out, and Stage All could stage a conflict you had resolved but not saved with its markers still in
  it. If another program has changed the file, Grove asks before overwriting it.
- Agents that kept running in the background while Grove was closed show up again as soon as the workspace opens, on
  their terminal tab and their worktree. They used to stay invisible until you opened their terminal.
- The Command Palette finds commands by their English names in the Chinese UI too: `>commit`, `>pull` and `>push` used to
  find nothing or something else.
- Messages about a Git command name the repository when the workspace has several ("web-client: Push done"), and so do the
  titles of error dialogs.
- When Git commands fail in several repositories, each failure gets its own error dialog, one after the other. Only the
  last one used to stay open, so a commit rejected by a hook in another repository could go unnoticed.
- After a commit, Grove says how many files were changed again while it ran and aren't in it, typically by a hook that
  formats files without staging them. It used to say only that the commit was done.
- Branch labels in the history panel always show at least the start of the name. At the panel's default width, a commit
  with two branches showed two labels with an icon and no text; now the second one is counted in "+1".
- The mark for a running agent no longer turns. The spinner kept the window redrawing for as long as the agent ran.
- **Accept Ours and Accept Theirs are swapped during a rebase**, so that "ours" is always your work. In a rebase, Git
  puts the upstream's text in the upper half of a conflict and your commit in the lower one; Accept Ours (⌃⌥1) used to
  keep the upper half, throwing your commit's change away. The buttons, ⌃⌥1 / 2 / 3, Accept All and the green and blue
  backgrounds all follow, also for conflicts from putting stashed changes back. Merges, cherry-picks and reverts work as
  before. The diff of both sides now calls them "HEAD's side (:2)" and "incoming (:3)", which is true in every case.
- A pull that stops on conflicts (Pull mode Merge or Rebase) says so, like Merge and Rebase do, and the banner in the Git
  panel takes over. It used to open an error dialog titled "Pull failed". Pull All counts such repositories separately
  instead of as failed.
- Messages at the bottom of the window show how it went: nothing extra when it worked, an info icon when nothing was
  done (and why), a red one when it failed. Discarding lines or a hunk in an editable diff, replacing in files and
  applying a refactoring offer an Undo button there for 8 seconds.
- A Git command ends the same way wherever it was started (a button, the Command Palette, Pull All, clone): the error
  dialog is titled "X failed" and has a Show Output button that opens the full text; a command that stops on a conflict
  says so without an error dialog; Fetch All and Pull All that partly failed offer Show Output too. Clicking a hunk that
  has changed since, or committing when there is nothing to commit, shows a short message instead of an error dialog.
- One set of controls everywhere: text buttons, inputs and dropdowns in dialogs, Settings and banners have one look and
  height, and inputs show their border without focus too. Banners above a tab use three colors: gray for notes, amber for
  what needs a decision (conflicts, a file changed on disk), red for errors.
- Rows line up across the sidebar: files in the Git panel, stashes, Open Editors and search results are as high as in the
  file tree, and Open Editors and expanded worktrees use the same selection as the lists. Text sizes come from five steps instead of thirteen, so some labels are
  half a point larger or smaller.
- The line and column in the status bar are recomputed when a tab gets a new buffer (a file over 8 MB reloaded from
  disk). They could stay at the values from before the reload until the caret moved, when the caret was at the same
  byte position and the text before it had changed.
- An open file that another program keeps rewriting (a log, generated output) no longer makes memory grow with every
  reload. A tab on a 1 MB file held on to 150 MB after 150 reloads and up to 250 MB later; now it stays within 8 MB.
- Change bars in the editor no longer stay behind once the text is the same as in HEAD again. After a few edits among
  identical lines (blank lines, repeated lines) and undoing them all, the gutter could still show lines as added in
  one place and removed in another, and Discard Hunk on one of them changed the file.
- Accept All Ours / Accept All Theirs in a file with thousands of conflicts no longer freezes the window: 8,000
  conflicts take under 0.1 seconds instead of about 8.
- Discard Hunk in an editor emptied of all its text (Select All, Delete in a file that has content in HEAD) brings
  back exactly what HEAD has. It used to add an empty line at the end: a file whose HEAD version is `a` came back as
  `a` plus a line break, so the tab still showed as changed against HEAD. Discarding the same hunk in a diff was
  already right.
- Asking a language server again (Go to Definition, Find References, Rename, code actions) cancels the question it is still
  working on. It used to finish or time out first, for an answer nobody was waiting for.
- A problem that a language server reports in a form Grove can't read no longer hides the other problems of that file.
- Replace All, and undoing it, leave a file alone that another window has open with unsaved changes, and say so. They used to
  write it on disk, and saving in the other window then ran into a conflict.
- Line breaks that Replace All and language server edits put into files that aren't open take the file's line ending:
  the one most of its lines have (the first line's on a tie), which is the one the status bar shows. A file that breaks
  lines with a lone CR gets CR, where it used to get LF and became a file with mixed endings, and a file with mostly LF
  lines and a few CRLF ones gets LF, where it used to get CRLF. Files whose lines all end in LF or all in CRLF are
  written as before.
- Language server edits (rename, code actions, formatting) whose new text ends a line with a lone CR, which the LSP
  specification counts as a line break, now break the line there; the CR used to be dropped, joining the two lines.
- Open tabs, expanded folders and the current repository are saved while you work (at most every 2 seconds, and only
  when something changed), so reopening after a crash, a force quit or a power cut brings back what you had. Closing a
  tab, expanding a folder and switching repositories used to be written only when the window closed.
- State from builds before v0.1.0, which were never released, is no longer migrated: `state.json` formats older than 4,
  `repos.json`, and the state and log folders under the old name Workbench. Such a `state.json` still opens without an
  error; what isn't understood any more takes its default.
- Markdown preview, HTML blocks: selectors through `body` and `html` (`body > p`, `html div > span`) now match, and
  `:root` rules apply to the root alone instead of to every top-level element as well (a `:root { font-size: 150% }`
  used to be applied twice).
- Markdown preview: a `<div align>`, `<details>` or other container written right below a multi-line comment or a
  code fence that itself follows an HTML line without a blank line (an `<h1>`, an `<img>`, then `<!--` … `-->`, then
  `<div align="center">`) is drawn as a container again. It used to show a line of "```grove-region …" and turn
  everything after it into a code block up to the next fence.
- Markdown preview: a closing tag that is a line of an indented code block (`    </details>` as a code sample inside
  a `<details>`) no longer ends the container there. The sample used to disappear, and the rest of the container's
  content was shown outside it.
- A repository whose Makefile, justfile or `package.json` defines thousands of targets or scripts (a Makefile
  generated by CMake or automake) no longer keeps all of them in memory to list the first 200: 20,000 targets used to
  hold 2.6 MB per repository for as long as it was open, a 1 MB Makefile 16.5 MB.
- Outline, sticky scroll and `@` in the Command Palette: front matter at the top of a Markdown file is no longer
  read as Markdown. A YAML block used to appear as a heading made of its keys ("title: Notes date: 2026-01-01"), and a
  `#` comment in it as a top-level heading.
- Sticky scroll keeps showing a Go function or type while a brace inside it is unbalanced (an `if x {` typed and not
  closed yet), and folded lines in a Diff still name it; it used to drop out until the braces matched again.
- Opening a file whose outline is nested thousands of levels deep, or has thousands of headings under one very long
  heading, no longer takes a gigabyte of memory: a 1 MB file with 2,000 nested classes used to take 1,020 MB and stall
  the window for a quarter of a second or more each time its outline was rebuilt; now under 10 MB and 3 ms.
- Markdown preview: a `<div>`, `<details>` or other container written inside a `<pre>`, `<script>`, `<style>` or
  `<textarea>` block, after an empty line, stays that block's text. Its first and last lines used to be replaced
  with code-fence lines inside the block.
- Markdown preview: a fenced code block at the end of a document that isn't closed yet (the one you are typing) no
  longer shows the document's link reference definitions (`[name]: url`) as extra lines of code.
- Markdown preview: a `<details>` whose tag only mentions the word, as in `title="click to open"` or `class="x open"`,
  starts collapsed. It used to start expanded, as if it had the `open` attribute.
- Markdown preview: an SVG image that is drawn by WebKit (one Grove's own SVG reader can't handle) no longer shows as
  unreadable for a minute when it sits in a document with more than 128 formulas or diagrams waiting to be drawn. It
  was drawn, and then reported as failed.
- Markdown preview: an SVG image drawn by WebKit that failed for a passing reason (the renderer didn't start, or took
  more than 20 seconds) is tried again after a minute. It used to keep showing the error for as long as the image
  stayed in the image cache: until the file changed or Grove was restarted, if the preview stayed open.
- With terminals kept running in the background, running a task or `>git` right after reopening a window no longer types
  the command into a terminal where something else is still running, and no longer ends the shell of a terminal that lost
  its connection. The command waits for the terminal to be attached, or opens a new one.
- Closing a terminal pane whose session another window had just attached no longer closes that session. If the pane was
  writing at the moment the session moved (typing, a resize), it could miss the notice, show "Lost the connection to
  the terminal background process" instead of "This terminal was attached in another window", and close the session
  when the pane was closed or restarted.
- Search: a regular expression that keeps scanning to the end of a file for every match (`x[\s\S]*y|x` in a file of
  `x`) now gives up on that file after 2 seconds and counts it under "regex timed out", like expressions with
  lookaround already did. It used to keep a processor core busy for 50 seconds on a 256 KB file, minutes on larger
  ones, and went on after the search was replaced by a new one.
- A completion item or snippet with placeholders nested hundreds of thousands deep no longer crashes Grove; nesting
  beyond 100 levels is inserted as plain text.
- The terminal background process caps a session at 4096 × 2048 cells. A request for a size like 100,000 × 100,000
  used to stall that session and the list of sessions.
- Local history keeps recording a file whose history was being moved when Grove quit or crashed (a moment after
  renaming or moving its folder). What the interrupted move left behind was taken for another file's history: the
  file's timeline came up empty and none of its saves were recorded until those entries expired, 30 days later by
  default. The entries now show up under the new path and new ones are added to them.
- Local history survives many renames. Each rename or move of a file (or of a folder above it) adds a "Renamed from"
  entry, and a file has at most 50 entries: the 50th rename since the last save used to push out the last saved copy,
  which left the file with no local history at all. The newest copy now stays, and the oldest "Renamed from" entry
  goes instead.
- Git changes made outside Grove are no longer missed when a file at the top of the repository changes at the same
  moment (a log or cache file that keeps being written there is enough): creating, deleting or moving a branch or tag
  with a slash in its name (`feature/x`), a `git push` or `git fetch` moving a remote branch, switching branches in a
  linked worktree, and adding a remote or setting an upstream branch. Grove used to keep showing the old branches,
  history, worktrees and remotes until the next Git change it did notice.
- Editors and diffs: a drag that was under way when its tab was switched away or replaced (selecting text or lines,
  dragging a scrollbar, the minimap or the divider of a side-by-side diff) ends there. Back on the tab, moving the
  pointer with no button held used to keep changing the selection, the scroll position or the divider until the next
  click.
- Editors: text an input method was still composing when the tab was switched away or replaced is dropped, as it is
  when the editor loses focus. Back on the tab it used to stay drawn at the caret, and `→`, `⌫`, `↩` and other keys
  without a modifier did nothing until a character was typed or the editor lost focus.
- Editors: clicking, double-clicking or dragging on the line an input method is composing on puts the caret where you
  pointed. To the right of the composed text it used to land further right by the length of that text, past the end of
  the line near its end, and confirming a single character after that crashed Grove.
- Editors and diffs: a double click selects the whole word, and a triple click the whole line, even if the pointer
  moves before the button is released. A move of a single point used to shrink the selection to the part between the
  start of the word (or line) and the pointer.
- Extreme inputs that used to freeze the window for seconds now take milliseconds:
  - Markdown preview: paragraphs with tens of thousands of unclosed inline HTML tags, tables whose rows have fewer cells
    than the header (every edit rebuilt their empty cells), long chains of descendant selectors that match nothing,
    `:nth-child()` over tens of thousands of siblings (which also stopped matching past 50,000), and lines with
    thousands of unclosed backtick runs.
  - Language servers that count in UTF-16 (TypeScript): symbols, completions and diagnostics in a file that is one very
    long line; thousands of references on one long line; removing a repository whose files share symbol names; and a
    server that keeps reporting files after reaching the 10,000-problem limit.
  - Editor: typing with thousands of carets on one line (Select All Occurrences in a minified file), Find with a query
    that almost matches long runs of the same character, and snippets with thousands of unclosed placeholders.
  - Files and Git: tens of thousands of files removed at once (a folder moved to the Trash), and refreshing a repository
    with tens of thousands of untracked files.
  - Search: include / exclude rules such as `**/node_modules/**` in workspaces with a hundred thousand files.
- Select All Occurrences and Split Selection into Lines open the folds that hide the new carets, instead of leaving
  carets on hidden lines where the next keystroke edited text you couldn't see.
- Search: a multi-line query containing bytes that aren't valid UTF-8 finds its matches in files that use a lone CR as
  the line ending.
- A terminal session in the background process that was created but never reached its window (the window gave up
  waiting or quit while connecting) is closed instead of staying around with its shell running, which also kept the
  background process from ever exiting.
- Closing a terminal while the background process was still sending its scrollback (right after opening or reattaching
  one with a long scrollback) closes its session. The close could be lost, which left the shell running with nothing
  attached to it.
- Rebuilt the interface on mygo 1.0 (beta): only what changed updates instead of rebuilding the whole window on every
  keystroke or pointer move. Window updates take a fourth to a seventh of the time they used to, and typing in a large
  file takes a third.
- Terminals:
  - Right-clicking a terminal pane now offers Find in Terminal…, Split Right, Split Down, Open Terminal Output in a Tab,
    Copy All Output and Close Terminal for that pane, after Copy, Paste, Select All and Clear Terminal.
  - zsh in regular terminals (not those in the background process) redraws its prompt cleanly after the panel is resized
    instead of leaving half-drawn prompts behind, and reports its folder at every prompt, so splits, restored sessions and
    worktree marks follow `cd` without asking `lsof`. Your `.zshenv` and `.zshrc` are read as before.
- The Output page opens at the newest entry and keeps new output in view as it arrives. Scroll up to stop following it;
  scroll back to the bottom to follow again.
- Fields that only take ASCII start your input method in its English mode, so a Chinese or Japanese input method doesn't
  need switching first: branch, tag and remote names, remote and clone addresses, the username Git asks for, terminal
  profile commands, language server commands and number boxes in Settings. Leaving the field restores your mode.
- Diffs are editable: click into the right side of an unstaged, untracked, conflicted, file-compare or local-history
  diff and type directly, with no extra file tab opened behind it. ⌘S saves, the first edit pins the tab, closing asks
  about unsaved changes, and opening the file later shares the same unsaved text and undo history.
  - Staging and discarding hunks and lines work while editing a diff: staging saves first, and discarding edits the
    buffer directly so ⌘Z undoes it without asking (non-editable diffs still ask).
  - In an editable diff, J / K jump between changes until you click into the text; while editing, ⌘F8 / ⇧⌘F8 jump
    between changes, ⌥⌘Z discards the hunk at the caret, Esc returns to J / K, and multiple carets (`⌘D`, `⌥`-click)
    work. Staged and committed diffs stay read-only and say so if you type.
  - Hunk stage and discard buttons sit in their own strip (between the two sides in Side by side, at the left edge in
    Unified) instead of covering text, and word-level highlights in changed lines are less fragmented.
- Inline blame is on by default at the end of the caret line (toggle under View → Show Inline Blame or Settings → Git),
  with a hover card showing the commit message, author, date and quick actions. The status bar can name the author
  too (hover for the commit, click to locate it in history); Settings → Git → Status bar blame turns that on. View File
  History is available from the File menu, Command Palette and tab context menu, including on diff tabs.
- Coding agents and worktrees:
  - Reviewing a worktree includes uncommitted changes alongside the branch's commits (marked with a dot), diffs against
    the working tree, and follows along as the agent keeps editing.
  - ⌥J / ⌥K now step through files in worktree reviews, compared commits, session-restored commit diffs and diffs opened
    from blame.
- New command "Optimize Repository…" (Git menu and Command Palette) for repositories with tens of thousands of files or
  commits: writes Git's commit graph and untracked cache without modifying files, commits or Git settings. On 60,000
  files and 30,000 commits, `git status` dropped from 90 ms to 54 ms and the first page of history from 89 ms to 14 ms.
- Pull in Rebase mode works with uncommitted changes (`--autostash`), stashing them before rebasing and alerting where
  the untouched stash is if reapplying leaves conflicts.
- Indentation detection ("Match the file"): the status bar shows the indentation a file actually uses, and Format
  Document, language-server formatting and snippets follow it.
- Files copied in the file tree (⌘C) can be pasted in another Grove window and survive switching workspaces.
- UI and preview updates: tighter context and button menu rows, matching soft-white dark-mode text in Settings and
  About, ⌥↑ / ⌥↓ paragraph navigation (with ⇧ to select) in multi-line inputs, modification dates in file-tree and
  status-bar file-size tooltips, non-bold expanded commit titles, web links and fetch addresses for `--filter` partial
  clones, embedded logos in Markdown and SVG badges (with an updated SVG limitation note), Mermaid updated to 12.4.1
  (fixing nested container diagrams), and builds using Go 1.27.5 (upstream network and JSON security fixes).
- Faster and leaner:
  - Memory freed by searches, Git refreshes, closed tabs, terminals, removed repositories and closed workspaces returns
    to the system within seconds of the window going quiet. Fixed drag-and-drop callback retention that kept 970 MB
    after opening and closing 12 large files (now 8 MB).
  - Image tabs and image diffs keep a copy scaled to the window and load the full resolution in the background when
    zoomed in. Markdown previews with multiple Retina screenshots or large Mermaid diagrams no longer re-decode them in
    a loop when covered or past the cache limit.
  - Typing in large diffs takes less than half the time, and editors and diffs retain less memory after scrolling long
    files.
  - Staging files no longer rereads commit history when no branch, tag or HEAD moved; scrolling to commit 10,000 in a
    30,000-commit repository takes 1.1 s instead of 5.7 s; refreshing tens of thousands of files no longer drops a frame;
    and idle agent terminals inspect only the screen instead of the full scrollback.
- Safer:
  - Security: linting a file in a folder named like `{dir};command` no longer executes part of the folder name in a
    shell, and redirected web images in Markdown can no longer reach a local proxy port.
  - Files and editors: auto save never recreates deleted files; Convert to UTF-8 and format on save re-check for
    external disk changes; language-server edits recognize open unsaved files reached via symlinks or another case;
    creating, renaming and moving in the file tree never overwrite a file created at that moment or a hard link; local
    history survives transient unreadable indexes; and Replace All keeps copies of open files too.
  - Git: paths containing `[ ]`, `*` or `?` use literal pathspecs so staging or discarding `app/[id]/page.tsx` never
    hits `app/i/page.tsx`, and acting on 10,000+ files avoids "argument list too long" and UI stalls.
  - Git confirmations and guards: Discard All, Amend, Reset, Force Push, Skip, Abort and Remove Worktree re-verify HEAD,
    remote branches, conflicts and listed changes before running; Force Push targets only the confirmed branch and push
    remote; Stage All respects `status.showUntrackedFiles`; deleting a remote branch preserves commits pushed since the
    last fetch; and stale hunk, peek-card, conflict or Git-queue menu actions stop when the file or list changed.
  - Git data protection: switching branches, checking out, pulling, merging, rebasing, cherry-picking and reverting stop
    rather than overwriting ignored files such as `.env`; hard reset lists untracked and ignored files it would
    overwrite; applying stash files asks first; removing a detached worktree warns about unreferenced commits; failed or
    canceled clones delete only what they created; discarding `git add -N` files or unstaged renames and staging CRLF or
    filtered / LFS hunks no longer empty or corrupt files.
- Fixes:
  - Git and history: unstaging works before the first commit; `git rm --cached` updates change counts accurately; failed
    SSH clones, silent hook rejections and unrelated-branch comparisons report the real reason; repositories with trailing
    spaces in folder names open; external branches appear in reftable repositories; diffs and change bars respect
    `safe.directory`; messages typed during a commit are kept; merge / rebase / new worktree prefer branches over
    same-named tags; history handles `log.showSignature`, non-UTF-8 log encodings, unpushed marks when a file is named
    `HEAD`, renamed-file paging past 200 commits and pagination without skips or duplicates.
  - Editor, diff and search: fixed keys ignored while hovering hunk buttons or the find bar, lost ⌘Z undo after rapid
    hunk discards or consecutive saves, multi-caret word / line-end deletion, column preservation on ↑ / ↓, Page Up /
    Down across carets, single-caret find-bar replace, grapheme stepping for emoji and accents, ⇧-click selection
    extension, Join Lines spacing, caret tracking and Find in Selection in editable diffs, Fold Selection after edits,
    block-comment toggling, CRLF snippet tab stops and hangs on malformed snippets / deep braces / huge image headers /
    unclosed `<!--`. Regex replace keeps CRLF and matches `$` / `\n`; undoing replace no longer adds unrelated files;
    bare CR line endings open at the right line; search editors keep context-line counts; trimming whitespace on save no
    longer adds a blank last line; and change bars clear when reverting back to HEAD.
  - Tabs, files and windows: Return in confirmations presses the focused button, and held Return from the Command
    Palette or a menu no longer confirms follow-up dialogs or records shortcuts; the start page keeps focus on refresh,
    and selected stashes show Apply / Pop / Drop buttons; bottom-panel split buttons target the bottom terminal even when
    focus is in an editor-area terminal; Quick Open and terminal links accept `file:12:`; ⌘Q works after switching
    workspaces while quitting; tabs recover when unreadable files reappear; ⌘S during Format Document saves once done;
    opening named pipes reports they aren't regular files; ⇧⌘T, case-variant / symlink links, nested repos and cross-window
    tabs follow renames and moves; files outside workspace repos reload or flag conflicts on external changes; decomposed
    accents stay visible; symlinked repos aren't listed twice; Compare decodes UTF-16 as text; launching Grove raises the
    last used window; symlinked `state.json` stays a symlink;
    changing line endings during a reload is kept; deleting a local-history entry no longer closes another file's tab;
    and "Interactive Rebase from Here…" explains in a tooltip why it is disabled.
  - Markdown preview: fixed reference links inside `<div align>`, `<details>`, tables with images and large files;
    `<picture>` unsupported formats, commas in `srcset`, wrapped or unpadded `data:` images, HTML openers split across
    lines, HTML table cells with custom `display`, containers following other HTML, SVGs with long license comments,
    repeated heading links (`#added-1`), locked side-preview heading links, document-scoped TeX macros, inline math on
    theme change, large diagrams flashing to source or timing out, copying the last code block, Copy as Markdown for
    front matter and collapsed `<details>`, and freeing memory when closing previews with large embedded images. An HTML
    table whose cells span far more rows or columns than it has (`colspan="1000"` on every row, `rowspan="0"` over
    thousands of rows) no longer freezes the preview for many seconds.
  - Terminals and tasks: background terminals with long scrollbacks reconnect immediately; broken connections, timeouts
    and FD exhaustion no longer lose shells; reopening restores up to 200 terminal tabs per repository; tasks detect
    quiet `just` recipes, multi-target Makefile rules and BOM-prefixed `package.json`; BOM-prefixed settings files
    import cleanly; and remote folders in `.code-workspace` files are skipped.
  - Language servers and Settings: servers hear about moved or renamed files on disk, drop stuck spinners, survive a
    single malformed message, respect servers that request no document sync, report localized write errors, keep late
    auto-imports on quick completion acceptance, map positions accurately in unopened files with a BOM or bare CR,
    include unsaved definitions, and attach right away when renaming to a custom server's extension; removing a
    repository clears lint underlines in nested repositories; double-clicking Remove in Settings tables deletes only one
    row; formatters / linters / login shells with lingering background processes no longer fail with `WaitDelay expired`;
    and empty Problems / Formatting notices no longer mention the removed context-menu Lint item.
  - Windows (preview): opening a workspace, running Git commands, language servers, formatters or linters no longer
    flashes console windows, and empty folders appear in the file tree.
  - About: the third-party list includes gemoji (the emoji shortcodes in Markdown preview, MIT), as the bundled license
    notice does, and that notice now names the mygo, purego and regexp2 versions Grove is built with.
- Unstage All during a merge, cherry-pick or revert that is waiting for its commit keeps the operation going. It ran
  `git reset`, which ends it, so the next commit was an ordinary one with a single parent. With conflicts left, it now
  unstages only the staged files and leaves the conflicts alone.
- Removing a worktree says so when it holds untracked files even if Git is set not to show them
  (`status.showUntrackedFiles=no`): `git worktree remove` doesn't see them either and deleted them without a word. The
  dialog also says that ignored files, such as `.env`, go with the folder.
- Deleting an untracked folder that is or contains a separate Git repository now says that the repository was not
  deleted. Git skips it and reports success, and so did Grove.
- History reads the same whatever `log.*` settings your Git configuration has. `log.showRoot=false` made a file's
  history lose the commit that added it, `log.follow=true` repeated commits when loading more of it, and
  `log.decorate=full` labelled branches `refs/heads/main`.
- The file tree, Quick Open and search leave out files a sparse checkout didn't check out; they were listed and could
  not be opened.
- Undo Last Commit for a pushed commit, and Stage All with conflicts, act on what was there when they asked. A commit or
  conflict that appeared while the question was open was taken along; now nothing is done and Grove says why.
- Blame: "Open This File's Diff in This Commit" and "View Previous Version" work for files with quotes, backslashes or
  tabs in their names.
- In SHA-256 repositories, blame marks uncommitted lines as such instead of showing a commit made of zeros, and
  searching the history for a full hash finds the commit.
- A tag rejected on push or fetch because the remote has another one with that name is explained as that, not as
  missing commits to pull.
- Backslashes inside double quotes in a typed Git command reach Git (`git grep "a\|b"`), and so do those in a terminal
  profile's arguments; they were dropped unless doubled.
- The web address of a remote keeps its escapes, so links for Azure DevOps projects with a space in their name open.
- Interactive rebase can't be started from the history filtered to commits by agents, which isn't one line of commits.
- Editor, line commands with several cursors: move, copy, delete, comment and sort include the last line of a group of
  neighbouring cursors when that line is empty. It was left out, so moving two lines up moved one of them.
- Editor: moving whole selected lines down to the end of a file keeps them selected (the last one dropped out, so moving
  back up left it behind), and Delete Line keeps the caret at the same character, not the same byte: after two Chinese
  characters it landed on column 6.
- Editor: Tab with one whole line selected indents it; it replaced the line's text with a tab.
- Editor: ↑ and ↓ with text selected go from the start and the end of the selection, wherever the caret is, as in
  other macOS editors. Selections that grow into each other keep their caret at the end it was on, so ⇧↑ goes on
  selecting upwards instead of shrinking.
- Editor: ⌘⌫ at the start of a line joins it to the line above, and ⌘⌦ at the end of a line joins the next one; both
  did nothing. ⌘/ on an empty line starts a comment, ⇧⌥A there leaves the caret inside it, and ⌘↩ after
  an opening bracket indents the new line like Return does.
- Editor: a cursor that moves into folded lines opens the fold also when it isn't the primary one, and Fold All leaves
  the caret alone on a line that stays visible after a fold that crosses another (a Python function with an unindented
  triple-quoted string). With several cursors, Return or a paste next to folded lines leaves none of them inside the fold.
  Typing could change text in hidden lines.
- Staging, unstaging or discarding a hunk or selected lines acts on the lines shown. In a file with lone CR line breaks
  it could take a different line (staging one change dropped another) or refuse, and in a CRLF file, adding or removing
  the line break at the end left a stray CR or a lone LF in the index. A trailing line break can now be staged by selecting
  the empty line that stands for it.
- Stage Hunk on the change card in the editor no longer adds an empty line at the end when the committed file is empty.
  In a UTF-16 file it stages the hunk shown; characters such as 上 and 不, which contain the bytes of a line break, made
  it take other lines or refuse.
- A file or folder created in Grove and then renamed outside it to the same name in another case (`a.txt` → `A.txt`) is
  listed once, under the new name; the old name used to stay in the file tree and Quick Open beside it.
- New File with a folder typed in another case (`DOCS/a.md` when there is a `docs`) opens and lists `docs/a.md`; the
  tree used to show a second `DOCS` folder, and the tab had no Git status. The same goes for a pasted name whose accents
  are stored as separate characters.
- A folder whose accents are stored as separate characters (common on disks from older Macs and in archives) is listed
  once when it contains an empty folder, and so is a file with such a name dragged in from Finder or pasted; both used
  to appear twice in the file tree and in Quick Open.
- In a narrow sidebar the file tree keeps repository names readable, and its buttons no longer run past the edge.
- After renaming or moving a file or folder in the file tree, Back / Forward still reach its tab, ⌃Tab keeps its order,
  and Quick Open lists it under its new name; Back used to skip it, and the recent files offered the old path, which
  opened as "read failed".
- A tab comparing two files follows either of them when it, or its folder, is renamed or moved in the file tree; it used
  to turn into a "read failed" message. A file picked with Select for Compare is followed too.
- Saving on a full disk (or over quota) fails with the file on disk unchanged. When there was no room even for the
  temporary copy, the save used to fall back to writing in place, which emptied the file first and then failed; the text
  survived only in the open tab.
- When a file is deleted or renamed outside Grove while its new name is being typed in the file tree (or its repository
  is removed from the list), the name field closes and the keyboard goes back to the tree. F2, ⌘⌫, ⏎ and Undo in the
  tree used to stay dead until another name field was opened and cancelled.
- Changing or resetting a shortcut in Settings keeps what another editor wrote to `keybindings.json` since Grove
  started; it used to write back the entries read at launch, dropping the new ones (and overwriting a file with a
  mistake in it).
- Toggling Sticky Scroll or Show Whitespace updates an open `settings.json` tab; saving another key there used to turn
  the toggle back.
- Saving an open file whose folder is gone too (a branch switch, the folder moved to the Trash) creates the folder again
  and saves; it used to fail with "no such file or directory", although a file deleted on its own was saved back.
- Moving a folder to the Trash that contains another repository of the workspace now says so, counts the unsaved tabs of
  that repository and closes its other tabs; the outer repository's tree doesn't show the inner one, so nothing told you
  it went along.
- Opening a workspace through a symlinked folder, or typed in another case, brings its window to the front; it used to
  open a second window on the same files.
- A side preview that switches to another Markdown file stays reachable with Back and keeps its position in the ⌃Tab
  order; it used to drop out of both.
- Saving in an editable diff formats the file when Format on save is on and the language's formatter is `lsp`, also when
  the file has no tab of its own. It used to be saved unformatted with "Go is set to format with a language server, but
  no language server is on".
- Hovering a name shows its current declaration after the file that declares it was changed, or after the language
  server finished indexing. An answer was remembered until the hovered file itself was edited, so changing a function's
  signature or comment in one tab kept showing the old one at its calls in other tabs.
- Search: a match dismissed from the results stays dismissed when lines are added or removed above it in the file. The
  dismissal used to stay at the old line, so it landed on a neighbouring match, and Replace All then changed the
  match that had been excluded and skipped the other one.
- Search: a dismissed match on the same line as a replaced one is still dismissed after Undo Last Replace; it used to
  come back into the results, and the next Replace All changed it. In files that use a lone CR as the line ending,
  dismissed matches also stay dismissed after replacing others in the file.
- Search: a file that changes while the search is still running is read again when it finishes. Its old matches used to
  stay in the results until the file changed once more.
- Search: Whole Word with a regular expression finds every alternative. `id|ids` used to skip each `ids`, because the
  shorter `id` matched first and isn't a whole word there; only writing `ids|id` found both.
- Hovering a name declared in a file that isn't open shows the declaration and its comment correctly when that file is
  not in UTF-8 (GBK, Shift_JIS, UTF-16) or uses a lone CR as the line ending. The comment used to be unreadable, or
  only the name was shown.
- ↓ in the search box goes back to the text you typed when another window cleared the recent searches while you were
  stepping through them with ↑. It used to do nothing.
- The file tree, Quick Open and search no longer list the files of a tracked folder that was replaced by a file or a
  symbolic link of the same name (a `docs` folder turned into a link to a shared one). They stayed beside the link until
  the change was committed.
- An expanded link to a folder in the same repository shows files added to or removed from that folder. It kept the
  list from when it was expanded until the next full refresh.
- A commit, pull or other command whose hook leaves something running in the background (`ctags -R . &` in
  `post-commit`) no longer shows as failed after Git succeeded. A clone in that situation was stopped after 2 minutes and
  its folder deleted, although it was complete.
- Reading a repository no longer fails now and then with "WaitDelay expired before I/O complete" on a busy machine, or
  every time with a `core.fsmonitor` hook that leaves a process running.
- Blame names the right commit for a line in UTF-16 files, in files with old Mac line breaks (a lone CR) and in files
  with a `textconv` filter. The lines had shifted against what the editor shows.
- Commit messages are recorded as UTF-8 when `i18n.commitEncoding` is set to something else, such as GBK. Git labelled
  the text Grove passed it as GBK, and anything but ASCII came out garbled everywhere.
- With a file open in two groups, reopening it with another encoding keeps the caret on its line in both. The other
  one's caret ended up on a different line, also when the tabs came back after a restart.
- Terminals opened in the editor area: Restart Terminal, Rename Terminal Tab…, Close Terminal Tab, the split commands and
  Copy All Output in the Terminal menu and the Command Palette act on the terminal you were typing in. From the Command
  Palette they used to act on the bottom panel's terminal; from the menu, renaming or closing crashed Grove when the bottom
  panel had no tab left (and closed the bottom panel's tab otherwise), and restarting brought the shell back in the
  current repository's folder when that was another one.
- In a terminal opened in the editor area, `⇧⌘[` / `⇧⌘]` (and `⌥⌘←` / `⌥⌘→`) go to the editor tab next to it. They used to
  switch the bottom panel's terminal tab and take the keyboard there, or do nothing.
- The keyboard follows the editor tabs: after clicking a tab, stepping with `⌃Tab` or `⇧⌘]` between a file and an image, a
  Diff, a Markdown preview or a terminal, or closing one of them, you can type right away. Typing used to go nowhere until
  you clicked into the editor. Closing another tab with its × leaves the keyboard where it was.
- Closing the panel you are typing in (`⌘J` in the terminal, `⌘B` in the file tree, `⌥⌘B` in the history search box) gives
  the keyboard to the editor, and maximizing the bottom panel gives it to the terminal. It used to go nowhere until you
  clicked somewhere.
- After `Esc` in an empty commit box, or a commit that leaves changes behind, the folded commit box keeps the keyboard and
  `Enter` opens it again. The keyboard used to be lost.
- When you switch the page of the sidebar from the keyboard, or commit the last change from the Git panel, the keyboard stays in
  the sidebar.
- A terminal that was attached in another window, or lost its connection to the background process, says "Disconnected" in
  the panel header and the status bar. It used to say "Exited 0", though the shell may still be running.
- Choosing another language in the status bar recolours the whole file at once, and a diff of the same file open beside
  it too; before, lines already on screen could keep the old language's colours until you typed or scrolled.
- With the keyboard in one repository's commit box and another repository picked with `⌘1`–`⌘9`, closing the Command
  Palette or a change of theme no longer makes the first one the current repository again; the next Git command from the
  menu bar used to run there. Clicking the commit box still picks its repository.
- Opening several folders at once (`Grove a b`, or dropping them on the Dock icon) while an empty window is in front opens
  the first one there and each of the others in its own window; only the last one used to stay open.
- Changing the interface language also changes the title of an open About window.
- Confirming a terminal restart after its tab was closed or its repository removed no longer starts a shell that no tab
  shows.
- Renaming or moving a folder that contains another repository of the workspace asks first and names the repository: the
  workspace finds it by its path, so it stops working until it is added again at the new place or the folder gets its old
  path back. Undoing such a rename or move asks too when the undo is what would change that path.
- `⇧⌘F` and `⇧⌘H` with text selected search for that text also while Regular expression is on: characters such as `(` and
  `.` are escaped. They used to be read as a regular expression, which matched something else or was an error.
- Undoing a copy or a new folder names the workspace repositories in what goes to the Trash and counts the tabs with unsaved
  changes, as Move to Trash does.
- An import that a language server sends only after you accepted a completion (TypeScript does) is undone together with the
  completion. It used to take a second `⌘Z`, unless you had typed on in the meantime, where it still does.
- When several places of a file change at once (trailing spaces trimmed on save, Format Document, a rename), the caret and the
  squiggles between them stay on their text. They used to jump to the edge of everything that changed, and squiggles in
  between disappeared until the next check. Folds and further carets between those places stay as well, also after Undo.
- When a file changes while the caret is out of view (Format Document, a rename, another program), the editor stays where
  you were reading instead of scrolling to the caret.
- After you accept a completion with placeholders, `⇥` still goes to the next placeholder when the import for it arrives a moment
  later. The import used to end the placeholders.
- Opening a small file no longer leaves the editor empty for a moment now and then. A file read before Grove had started
  waiting for it was shown only after the full 40 ms wait.
- Terminals that start together, such as the panes of a split when a workspace is reopened, are no longer mixed up. A pane
  could take the program and folder of the one next to it, so its tab had the wrong name, and closing it asked about a program
  running in the other pane, or didn't ask at all.
- In the Git panel, the arrow keys no longer get stuck after `⌘`-clicking a file to add it to the selection and again to take it out.
- VoiceOver calls a terminal by its name in the language of the interface, and reads a tooltip that repeats the name once.

## v0.6.1 — 2026-12-06

- Preview builds for Linux (x86-64) and Windows (x86-64). Grove is built for them with every release now, but it is
  made and tested on macOS: expect rough edges, and please report what breaks. On Linux, install with the same
  `install.sh` command as on macOS (it installs in `~/.local` and updates itself), or with the `.deb` / `.rpm`
  package; Grove needs GTK 3 and WebKitGTK. On Windows, run `grove-setup-0.6.1-amd64.exe` or the `install.ps1`
  command; the installer isn't signed yet, so SmartScreen warns the first time. Nothing changed for macOS.

## v0.6.0 — 2026-12-06

- Long lines in diffs and the editor can be reached with the mouse. Each side of a Side by side diff (and the Unified
  diff and the editor) now has a horizontal scrollbar along its bottom while there are lines wider than the view; drag
  it or click its track. Drag-selecting text past the left or right edge of a side scrolls along, so the selection can
  take in the part of a line that was cut off. Before, only a trackpad swipe or Shift + wheel scrolled sideways, with
  nothing showing that a line went on.
- The two sides of a Side by side diff now scroll sideways together, so a changed line and its counterpart stay lined
  up. Before, each side scrolled on its own.
- The Git panel no longer flickers around Git operations. Every operation (and the watcher's follow-up refresh) briefly
  swapped the repository's change count or check for a spinner, which moved its Pull / Push buttons and turned the
  refresh buttons and the status bar's "Refreshed" into spinners and "Refreshing…" for a few frames. Now these only
  show a refresh once it has run for 400 ms, or right away for a repository read for the first time and for an
  explicit Refresh (⌘R).
- Context menus and button menus are native macOS menus, in the main window and in the Settings and Shortcuts windows.
  They still open upward near the bottom of the screen and keep submenus, type-to-select, red items for actions that
  lose data, and the reason a disabled item can't be used.
- Faster almost everywhere:
  - Diffs and the editor's change bars read file versions through a Git process that stays running, instead of
    starting a new `git` for every file.
  - Saving or editing a few files refreshes the Git status of just those paths instead of the whole repository.
  - The history shows its first 50 commits as soon as they arrive while the rest of the page loads.
  - Typing, multi-cursor edits, syntax colors and the minimap only redo what changed; long colored lines and word
    wrapped diffs take much less work to draw.
  - Search, Quick Open, the file tree, the outline and word completion do far less work per keystroke and per file.
  - The Markdown preview lays out HTML blocks once and redraws them without new work; `<details>`, `<picture>` with
    separate dark and light images, and rows of badges render natively, and code blocks are colored like the editor.
  - Startup no longer reads the 200 KB English string table, and saving the window and workspace state is about three
    times faster.
  - Language servers: completion keeps up while you keep typing, and positions in large files are mapped faster.
- Safer with repositories and documents you don't trust:
  - Rename Symbol and code actions, Replace All and its undo, Add to `.gitignore`, creating, renaming, moving to Trash
    and dropping files, restoring from local history, search, file comparison and Markdown images refuse paths that
    lead out of the workspace through a symbolic link, or into `.git`. Copying a folder that has a Git repository
    inside is refused before anything is copied, and the error names it.
  - Links printed in a terminal open only files in the workspace and `http`, `https` and `mailto` URLs; `file://` links
    from other hosts and links that would launch an app or a `.command` file are refused.
  - The Markdown preview runs only Grove's own scripts and doesn't navigate, download or ask for permissions. Images
    from the web go through the proxy in `HTTPS_PROXY` / `ALL_PROXY`, and addresses of this Mac itself, link-local
    addresses (cloud metadata) and reserved addresses are refused.
  - Branch, tag, commit and remote names are never taken as Git options, and formatter, linter, task and dropped-file
    commands are quoted for the shell that runs them (fish included). Importing settings warns about every setting that
    runs a command, and exported settings are only readable by you.
  - The terminal background process and the credential prompts only answer to processes of your own user account.
- Fixes:
  - Stopping a Replace All halfway (or quitting / switching workspaces with "Stop and quit") no longer shows a
    "Replace failed" error with empty lines, which also cancelled the quit. Files it didn't get to are left as they
    were and stay in the results.
  - Starting a new search while a Replace All is still writing no longer mixes the old search's matches into the new
    results.
  - Local history keeps both files' history when a rename can't finish, and recording the on-disk copy before a save no
    longer follows a file that was just swapped for a symbolic link or a FIFO.
  - Restoring a deleted file from local history asks first when its tab still has unsaved changes.
  - After you stop ruff (or another add-on language server), the default lint command checks Python files again.
  - "Discard All Unstaged Changes" treats submodules like discarding the selected changes does.
  - Turning on "Amend Last Commit" in a repository with no commits keeps the message you typed.
  - A language server command that is too long or has a line break is refused with a message in Settings instead of
    being cut short and saved.
  - Problems from a lint command no longer jump to the wrong place when the same problems are reported again after you
    edited the file.
  - A file's history filtered by date while following renames uses the commit date, like the rest of the history.
  - The outline of a Go file with `//line` directives uses the file's own line numbers, and C++ raw strings (`R"(…)"`)
    no longer throw off the outline of the rest of the file.
  - Advanced (lookaround) regex searches with octal escapes or back references such as `\012` or `\1` no longer skip
    files that do match.
  - An editor tab's change bars no longer stay measured against the old HEAD when the tab was still loading at the
    moment HEAD moved (a commit, checkout or pull).
  - A submodule whose files you edit shows as changed in the Git panel right away.
  - Markdown preview: tables with a negative `rowspan` lay out like in a browser, previews with thousands of class
    names on an element no longer stall, and a local SVG that failed only because diagram rendering was busy is tried
    again.
  - Fixed crashes, hangs and races in the editor and diffs (triple-click, editing in a diff, resizing), file patterns
    with non-ASCII characters, the terminal background process, language servers (case folding in a message, shutting
    down while starting), local history, auto save, conflicts, clone and search, and files in UTF-32.

## v0.5.1 — 2026-12-02

- Saving a file can no longer leave it empty or half written. ⌘S, auto save, Replace All, replace undo, edits from a
  language server (Rename Symbol, code actions) and restoring from local history write a temporary file next to the
  original and rename it into place, so a full disk, an I/O error or a crash leaves the old content. Permissions, group
  and extended attributes (Finder tags, quarantine) are kept and a symbolic link still writes to its target. Files with
  other hard links, files owned by another user, and files in a folder Grove can't create files in are written in place
  as before.
- Fixed a crash when closing a Markdown file whose side preview was open next to another tab that had to be closed with
  it.
- Replace All skips a file that is a symbolic link on disk when the file is open in a tab too; before, only files that
  weren't open were skipped, and an open one had its target rewritten on the next save.
- "Convert to UTF-8…" asks before saving over a file another program changed, like every other save.
- The unstaged diff of a renamed file (`git mv` then edit, or a rename recorded with `git add -N`) compares against the
  old path's staged content; before, the left side was empty and the whole file showed as added.
- Diffs of files in a legacy encoding (GB18030, Big5, Shift-JIS, EUC-KR…) show readable text on both sides instead of
  mojibake; staging lines and hunks still uses the original bytes.
- A refresh no longer hangs forever when Git doesn't answer while the file tree's changes are being read (a stuck
  network volume, a hung fsmonitor): after the read timeout (2 minutes) the whole tree is read instead.
- ⌘-clicking a name goes to its definition again when a language server answers; the reply was dropped because the
  click had moved the caret.
- Git panel: double-clicking a worktree row opens it in the workspace and leaves it expanded (the double click was also
  taken as Return, which collapsed it again), and a single click on a worktree row that wasn't selected expands it
  instead of expanding and collapsing it at once.
- Command Palette: the rows of `>snip` (Insert Snippet) and `>restore` (deleted files in local history) show their text;
  they were blank.
- With the minimap showing (VS Code appearance), the buttons at the right end of the find bar and of the hunk bar take
  their clicks; before, the minimap underneath took them and scrolled the editor.
- Credentials in a remote URL (`https://user:password@host/…`) are hidden in the clone progress tooltip, the Remotes
  menu, the Add Remote command preview and the Git command lines shown in errors and the log. Copy URL still copies
  the full URL.
- Markdown preview: images sized in percent (`width="100%"`, `style="width:50%"`) are no longer invisible, and an image
  given only a height keeps its proportions.
- Markdown preview: very large HTML tables no longer allocate hundreds of megabytes per frame; a table is limited to
  about a million cells, so very long tables show fewer columns.
- Markdown preview: pages with many CSS custom properties and many elements no longer use memory in proportion to
  variables × elements; an element can declare up to 4,096 custom properties.
- Markdown preview: large SVG images count toward the 48 MB image cache by their size instead of a fixed 64 KB, so a
  page full of big SVGs can't grow the cache without limit.
- Replace All writes files that aren't open in the background, so replacing across thousands of files no longer freezes
  the window. Replace and Undo Last Replace are unavailable until it finishes, and quitting or switching workspace waits
  for it.
- Clicking text where a scrolled-away fold's "⋯" used to be no longer unfolds that fold; it places the caret.
- Moving the pointer into the line numbers right after jumping to the end of a large file no longer freezes the editor.
- After pressing the first key of a chord (⌘K), clicking, typing with an input method, or leaving the editor cancels the
  chord, so the next key does its own command.
- Moving the caret and repainting in a long, uniformly indented block (a large JSON file, a long function) no longer
  slows down as the file grows.
- A drag selection keeps following the pointer when it passes over the find bar or the minimap.
- Fixed a crash when pressing ↓, ↑ or Return right after Esc or accepting a completion.
- Typing in a large file while editing a diff in place no longer reparses the outline on every key.
- The Signature Help card stays inside the editor even with long parameter documentation.
- A damaged UTF-16 file (odd length or unpaired surrogate) opens read-only instead of losing bytes when saved; a binary
  file that starts with a UTF-16 byte-order mark opens as binary.
- Diffs of files with CRLF line endings no longer reset on every refresh: selected lines, scroll position and expanded
  state are kept.
- Creating a file or folder inside an ignored folder (such as node_modules) no longer hides the rest of that folder's
  contents in the file tree.
- Regular-expression search with Whole Word (or an expression that can match empty text) no longer misses matches
  further down large files.
- Quick Open and the file tree filter find file names with accents stored in decomposed form (common on macOS), and the
  reverse.
- The search editor highlights matches on the first line of files with a UTF-8 BOM in the right place.
- Moving through search results with the arrow keys no longer collapses a file whose row is under the pointer.
- Word completion no longer lags while typing in very large files.
- Files whose name starts with `..` (like `...md`) opened with Open File… or from a terminal now open as repository
  files, in the same tab as from the file tree.
- "Add to .gitignore" skips files whose name contains a line break, so it can't add unintended ignore rules.
- Hovering a folder in a large repository no longer re-counts its files on every frame.
- Closed tabs no longer keep their file contents in memory through the change-marker cache.
- A focus request nothing takes now expires after 5 seconds, so a panel shown much later (the bottom panel reopened, the
  sidebar switched back to Files) no longer grabs the keyboard.
- Shortcuts shown in context menus (F2 Rename, ⌘⌫ Move to Trash, ⌥↩ Open to the Side, ⌫ Dismiss in search results…) now
  work while the menu is open.
- The tab menu shows ⌥⌘W on Close Saved only for tabs in the group that has the keyboard, since that is the group the
  shortcut acts on.
- Unstaging a renamed file in the Staged group now unstages the whole rename, instead of leaving the deletion of the old
  name staged.
- Mark as Resolved on a conflicted file that isn't open no longer freezes the window on a large file.
- Undo Last Commit no longer undoes a commit made by a Pull, merge or cherry-pick queued before it. If HEAD moved in the
  meantime, it stops and says so.
- Staging, committing or fetching no longer collapses the history back to the first 200 commits or clears a selection
  further down.
- The history marks every loaded commit of the current branch that isn't pushed. Before, only the newest 200 unpushed
  commits were known, so older ones had no marker and offered Open on the web for a page that doesn't exist.
- `path:/` in the history search now means the whole repository instead of failing to read the history.
- With "Agent commits only" in All Repositories, "Load 200 More" is offered when the commits read so far have no agent
  commits.
- The blame column is faded while blame is being recomputed after a save, commit or branch switch, instead of showing
  the old blame as if it were current.
- The Diff of a renamed submodule shows its recorded commit instead of "(none)".
- A changed submodule in the Git panel no longer offers Open in Editor, which opened a tab showing a read error.
- The Git panel no longer slows down while scrolling or redrawing in workspaces with many worktrees and terminals.
- An expanded worktree in the Git panel now updates its commit count, files and +/− when new commits land in it, so file
  rows no longer open the old diff.
- Typing a folder in New Worktree… no longer freezes the window when the path points to a slow or unresponsive network
  volume, and opening the new worktree in the workspace no longer blocks the window while Git resolves it.
- Renaming or moving a file or folder keeps local history Compare tabs and side-by-side Markdown previews working, and
  renaming a folder no longer freezes the window while local history is moved.
- Saving no longer stalls while local history is being cleaned up, and local history now stays within its 200 MB limit
  while Grove stays open for days, not only after a restart.
- Local history entries removed by cleanup disappear from the panel. Clicking one that is still listed says it's gone
  instead of opening a broken Compare tab.
- A language server that prints a log line mentioning Content-Length before its first message is no longer killed and
  eventually disabled.
- A language server that closes its connection but keeps running is now restarted, instead of showing as running while
  every request fails.
- Settings → Language Servers no longer keeps a line for clangd or a custom server of a repository that was removed from
  the workspace.
- Problems from a language server that runs one process per folder (clangd, custom servers) are now cleared when that
  server stops or its folder is removed, also when a worktree folder sits inside another repository in the workspace.
- Removing a repository no longer leaves some of its language-server problems behind in the Problems panel as files
  outside the workspace.
- Problems from check commands for files that were deleted or renamed now disappear from the Problems panel.
- Typing no longer stutters in workspaces with thousands of problems when a language server re-reports unchanged
  diagnostics.
- Accepting a completion after the file changed elsewhere no longer drops the server's extra edits (such as an added
  import) or its snippet placeholders: the stale list is closed instead.
- After renaming a file to another language, hover shows the new language server's information instead of the old one's.
- Hovering is no longer slow while the workspace symbol index is being built in a large workspace, and switching
  workspace or closing a window stops building the index for the old workspace.
- Find References from a dotfile such as .zshrc searches the whole workspace instead of only files with the same name.
- A custom language server can be renamed even when the language server settings are full.
- When a formatter or linter fails, the message shows its real error instead of claiming a command your shell profile
  mentions is missing.
- Closing a window or switching workspaces with many terminals no longer freezes briefly.
- Closing or exiting a terminal stops Grove from checking the process list every 2 seconds for the rest of the session.
- A terminal whose shell has exited no longer shows "waiting for you" on its tab and worktree row.
- Running a task again no longer types the command into its terminal after you've `cd`'d elsewhere; a new terminal opens
  at the repository root.
- With "Keep terminals running after the window closes" newly turned on, the previous output saved from a terminal now
  appears in the new session instead of being lost.
- Two windows opening terminals at the same moment no longer swap each other's shells, so running-command prompts and
  restored folders stay correct.
- Terminals left open after the terminal background process stopped no longer keep a connection and a background task
  each.
- package.json scripts whose names start with "-" are no longer listed as tasks, since the package manager would read
  them as options.
- Markdown preview: a `<style>` block with many complex `:not()` selectors can no longer freeze the preview.
- Markdown preview: emoji shortcodes inside indented code blocks and inside code fences within blockquotes are shown as
  written.
- Saving settings.json with a value Grove can't use now names that key in the toast, instead of saying nothing changed.
- If Grove's state file can't be read (wrong permissions, disk error), it is kept aside as `state.json.broken-…` instead
  of being overwritten with default settings.
- Reordering repositories saves the .code-workspace file safely even if power is lost during the write.
- Quitting or switching workspaces while git commands are being interrupted is no longer silently cancelled by an error
  alert that was already open.
- Markdown preview: scrolling a long document no longer slows down as the document grows.
- The sidebar Outline page no longer reparses the file on every keystroke; it follows the same delayed update as the
  sticky outline.
- Markdown preview: inline code that looks like a file path is checked on disk in the background, not while drawing.
- Snippets are read from the snippets folder in the background; the Command Palette's snippet list updates when they
  arrive.
- A terminal docked on the right at its narrowest width keeps its close and maximize buttons: below 360 pt the header
  folds find, split and restart into one "Terminal actions" menu.
- Closing a tab while the bottom panel is maximized no longer leaves the panel showing it.
- The breadcrumb folder menu stays fast in very large trees; folders past its size limit open in the file tree.
- The status bar no longer decodes an image that isn't shown just to show its zoom.
- A narrow window with a zoomed UI no longer redraws the title bar continuously while idle.
- At high zoom in a small window, panels shrink below their minimum widths so the editor area keeps room and the right
  bar stays inside the window.

## v0.5.0 — 2026-12-01

- Diff tabs, compare tabs and the replace preview scroll past the last line like the editor: when the diff is taller
  than the view, its last line can be scrolled up to the top instead of stopping three lines below it.
- Fixed a crash when a regular-expression search matched across lines starting in trailing spaces at the end of a
  line (such as `\n\n` after a Markdown hard line break). Matches inside trailing whitespace keep that whitespace in
  the result preview.
- Fixed a crash when a tab was closed (for example with ⌘W) while its context menu was open; the menu now closes.
- Fixed a crash when a snippet or a language server completion referred a placeholder back to itself (`${1:$1}`); the
  reference expands to empty text.
- Fixed a hang when the Mermaid / math renderer shut down its hidden web view after being idle or after a render
  timed out.
- Untrusted Markdown, HTML and images can no longer freeze Grove or exhaust its memory: images whose header claims more
  than 50 megapixels aren't decoded (image tabs, image diffs and the Markdown preview show the limit instead), a CSS
  custom property longer than 32 KB after `var()` substitution is invalid, `grid-template-columns` is limited to 1000
  tracks with no nested `repeat()`, and table `colspan` is clamped to 1–1000 with at most 1000 columns.
- state.json is written atomically (temporary file, then rename), so a crash or a full disk while saving can no longer
  leave it truncated. A state.json that can't be read is kept as `state.json.broken-<time>` instead of being overwritten
  with defaults on the next save.
- Saving over a file another program changed now always asks first. Before, ⌘S and auto save overwrote it without asking
  while the conflict bar was showing, and Save All (⌥⌘S), Save All in the quit dialog and Save in the close-tab prompt
  never asked.
- Stash Apply, Pop and Drop act on the stash you clicked even if the stash list shifted in the meantime (for example a
  stash made in the terminal): Apply uses the stash's commit, and Pop / Drop check `stash@{n}` again right before running
  and stop if it now points at another stash.
- Interactive rebase no longer starts while other Git commands are running or queued in the repository, and checks again
  right before running that HEAD hasn't moved since the wizard opened; before, commits made in between could be dropped.
- Restoring from local history over a file larger than 256 KB (too large for local history) now asks first and says the
  current version can't be recovered; before, it was overwritten while the message said it was kept. If the current
  version can't be recorded, nothing is restored.
- Discard Hunk discards the hunk you confirmed even if the diff is re-read while the confirmation is open; before, it
  could discard other lines.
- A Markdown image larger than the 48 MB image cache, or several images on screen that together exceed it, are no longer
  dropped and decoded again on every frame.
- These no longer stall the window while the disk, git or termd is slow: hovering a file in the tree (its size and
  time now appear a moment later), the Clone dialog's folder checks, adding a folder with Add Repository, a worktree's Open
  in Workspace or a submodule row (the repository is listed once it has been read), and Stop Terminal Background Process….
- A terminal running a program that stops reading its input (for example one in raw mode) no longer blocks typing, closing
  or killing the other terminals in the same window or termd; closing that terminal works right away.
- Restarting a language server no longer waits for a slow login shell that is still being read for its environment.
- Changing Overlay Opacity or the language server idle time in Settings no longer throws away a terminal profile that is
  still being filled in.
- A terminal whose shell exited right away (for example a broken profile) no longer shifts every later terminal's process
  onto the wrong pane, which made close prompts name the wrong command and the session record the wrong folder.
- Replace All replaces only what the find bar counts: only inside the selection when Find in Selection is on, and not
  past the first 4,000 bytes of a very long line, which Find doesn't search.
- Closing the find bar stops it from searching the whole file again on every edit, which slowed typing in large files.
- A language server edit sent back after a command (such as an extract refactoring) whose positions were computed before
  you typed in the file is refused instead of being applied at the wrong place.
- Once the workspace symbol index reached its 200,000-symbol cap, changes to files already in it are picked up again
  (Go to Definition, hover and `#` used to keep pointing at the old lines), and files left out are added once the index
  shrinks well below the cap.
- Scrolling a diff of a large file where most lines changed no longer drops frames drawing the overview ruler.
- Typing in a file while Grove reloads it after it changed on disk (a large file or a slow disk) no longer loses what you
  typed and the undo history; the reload is dropped and the conflict bar shows instead.
- Asking to quit or switch workspaces while the previous "unsaved files" prompt was still open no longer leaves a blank
  dialog covering the window that Esc and Return can't close.
- When clangd or a custom language server started or stopped its process for a file outside every repository (such as a
  system header), the problems it had reported in every repository disappeared; now only that file's are cleared.
- Fixed a crash in Quick Open and the Command Palette when the query contained U+FFFD and a file name had an invalid UTF-8
  byte.
- Fixed a crash in the Markdown preview on a `style` value with certain non-ASCII letters (such as `Ⱥ`) before `var(`; such
  values also resolved `var()` at the wrong place.
- Fixed a crash when typing into a snippet placeholder nested in a placeholder with the same number (`${1:${1:y}}`).
- The file tree no longer risks a data race (and a crash) when an ignored folder is expanded or a file appears while the
  tree is being compared with the disk in the background; the comparison now works on its own copy of the parts it
  checks.
- Diffs of files larger than the diff limit stop reading the file from Git once the limit is reached instead of loading
  the whole blob first, so selecting a huge committed or staged file no longer briefly takes hundreds of MB.
- Formatter and linter output is capped: a linter keeps the first 8 MB of output and the first 5,000 problems, its
  error output and each Output panel entry keep the first part with "…" at the end, and a formatter whose output is far
  larger than the file fails ("the command printed too much") instead of being applied.
- A language server edit across many files that aren't open (such as a rename) is refused when those files add up to
  more than 64 MB, and the preview keeps only each file's original bytes instead of four copies.
- Images in HTML blocks, tables and nested Markdown in the preview share the 48 MB image cache with the other preview
  images instead of being kept without a limit in each view, at most 4 images are read and decoded at once, and `http:`
  images there are no longer loaded (as elsewhere in the preview).
- Mermaid diagrams and math are rendered under a Content Security Policy that allows only Grove's own scripts and
  `data:` images, so a diagram in a cloned README (for example an `@{ img: "https://…" }` shape) can no longer make Grove
  fetch a URL.
- A CSS selector in a Markdown preview's HTML that nests `:not()` / `:is()` / `:where()` more than 8 levels deep is ignored
  instead of freezing the preview for seconds or minutes.
- Replace All (and Undo Last Replace) no longer write through a symbolic link to the file it points to, which may be outside
  the workspace; a matched symbolic link is skipped and the error names it.
- In the Git panel, a symbolic link's diff shows where it points (as Git records it) instead of the contents of the file it
  points to, and a FIFO or device in the working tree is no longer read (selecting one used to hang that diff, or read
  `/dev/zero` until memory ran out).
- `keybindings.json` and `.code-workspace` / folder settings files saved with a UTF-8 BOM (as some Windows editors do) are
  read normally, and reordering repositories keeps the BOM. Before, the whole file was treated as unreadable.
- One entry in `keybindings.json` with the wrong type (for example `"key": 1`) no longer makes Grove ignore the whole
  file: the other entries apply, that entry is reported, and the Shortcuts page can still change and reset keys (it keeps
  the entry as written).
- In a Markdown preview's HTML, a CSS selector with a missing `)` or `]` drops only that rule; before, every rule after it
  was lost too.
- Rules a Markdown preview's HTML writes for `:root`, `html` and `body` (custom properties, text color, fonts) now apply
  to its content.
- A Mermaid diagram or formula that failed for a reason other than its source (a script that didn't load, a picture the
  hidden web view couldn't export) is tried again after 30 seconds instead of showing the error until the source changes
  or the window is reopened.
- Accepting a completion in the middle of a word replaces the rest of the word when the language server offers a
  replace range (gopls, rust-analyzer, …) instead of leaving the old suffix after the inserted text.
- Refreshing an added or deleted file's diff with unchanged content no longer rebuilds it and jumps back to the last hunk.
- A preview tab replaced by the next preview is now released like a closed tab (the language server is told it closed,
  and its peek and find stop), and autosave forgets tabs that were closed.
- The worktree header no longer keeps spinning after collapsing the worktree group (or removing the last worktree) while
  worktree status was being read.
- A command in the Command Palette that becomes available while the palette is open (for example Push after a Fetch
  finishes) is no longer shown grayed out, and Return runs it instead of saying it can't be used right now.
- Closing a window while a tab is still loading no longer lets the load finish into the closed window.
- Opening the branch menu in a repository with a long loaded history no longer walks that history once per branch.
- After changing the Shell setting, Restart Language Servers finds servers on the new shell's `PATH` without relaunching
  Grove.
- Closing the Settings window while recording a shortcut no longer leaves every menu bar shortcut missing.
- Grove-drawn context menus support holding the right button, dragging onto an item and releasing to choose it again.
- Dragging repositories into a new order now works when a `folders` entry in the `.code-workspace` has a comment inside it
  (`{ "path": "web", /* frontend */ }`); before, that repository silently stayed where it was. If a repository can't be
  found in the file, nothing is written and the old order comes back.
- Linting a file outside every repository and switching workspaces before it finishes no longer adds its problems to the
  new workspace's Problems panel.
- Folding a block with multiple carets moves the carets inside it to the folded line too; before, typing or Delete Line
  went on editing the hidden lines.
- Return on a selected worktree, stash or untracked folder in the Git panel expands or collapses it even while the
  pointer rests on that row; before, it did nothing.
- Return on the compare section's title in History expands or collapses it even while the pointer rests on it, and a
  double click toggles it once instead of twice.
- Remove from List on a repository asks first when its terminals are running a command, naming the commands, as it
  already did for Git commands still running or queued in it; before, those terminals were closed without asking.
- A language server whose output can no longer be read (a broken `Content-Length` header, a message larger than 16 MB
  or one that isn't JSON) is restarted and the error is shown, instead of staying Ready while every request waited
  forever. Lines printed before the first message (a shell profile writing to stdout, a server's log line) are still
  skipped.
- Linter problems keep pointing at the right lines after a language server reports problems for the same file and
  you have edited it since the lint ran; before, the linter's marks moved to wherever the edits had shifted the text.
- Problems a language server reports are mapped to positions in the background, so files with many problems no longer
  make each report stall the window.
- Reading a repository's status gives up after 2 minutes: a git that never returns (for example on a removable volume
  that stopped responding) no longer leaves the repository loading forever and never refreshing again; the repository
  shows an error and the next refresh tries again.
- ⌃Space word completion no longer stalls the window when a very large file is open or the symbol index is big: it stops
  collecting once it has enough words to show.
- The peek card on the change bar lists at most 300 of a hunk's old lines and says how many more there are (Open in Diff
  shows them all); before, a hunk that replaced tens of thousands of lines made every frame slow.
- The Markdown preview no longer checks the disk again on every frame for paths in inline code when the document has
  thousands of them, and a path that becomes a file after the preview opened turns into a link once the document
  changes.
- With many rows selected in the file tree (for example after ⌘A), frames no longer slow down while a selected row is
  visible.
- Panels always fit the window: a sidebar, right bar, terminal or bottom bar remembered from a bigger window (or dragged too
  far) is shrunk so the editor area stays visible, and dragging a splitter stops where the window runs out.
- Typing in a folded block's first line (renaming a function, adding a comment) no longer unfolds it; the fold is
  dropped only when that line can no longer be folded.
- Hovering a name no longer slows down as the symbol index grows: definitions are looked up by name, and a declaration
  in a large file that isn't open is read only around its line, once per version of the file.
- With Word Wrap on, typing in a large file no longer re-measures every line of the file on each keystroke and several
  times per frame; only the changed lines are updated.
- HTML tables in the Markdown preview place cells the way browsers do: a cell with `rowspan` pushes the cells of the
  rows below it to the right, `rowspan="0"` spans to the last row, rows with fewer cells leave the rest empty, and the
  `<caption>` sits above the table. A table is limited to 30,000 rows.
- HTML lists in the Markdown preview with thousands of items no longer slow every frame: item numbers are counted once
  instead of each item counting all the items before it.
- Find and Replace on a very long line with many matches (minified JavaScript, one-line JSON) no longer slows down with
  the square of the line's length: a 10 MB line with 5,000 matches is searched and replaced in milliseconds instead of
  more than a second.
- Copy as Markdown in the Markdown preview no longer falls back to plain text when the selection starts or ends on front
  matter, an image that hasn't loaded, or an alert's title: front matter and such images are left out, and an alert's
  title copies as its `> [!NOTE]` line.
- The Markdown preview no longer checks the disk for every link to a local file on every frame; it looks only while a
  link's tooltip is showing.
- A command typed for a language server in Settings → Language Servers is kept if you close Settings, or another window
  switches the page, before pressing Return, just as when the field loses focus; before, it was silently lost.
- The args and environment variables of Other Profiles in Settings → Terminal follow changes made elsewhere (Edit
  JSON…, Import Settings…) even when the number of profiles stays the same; before, the table showed the old
  values, and editing any field of that profile wrote them back over the imported ones.
- Typing after `>restore ` in the Command Palette ("Restore File from Local History…") no longer reads the whole local
  history on every keystroke: it is read once in the background when the palette opens, and the list is filtered from
  that.
- Copying files in the file tree (paste, dragging from Finder) keeps permission bits such as group-writable instead of
  losing them to the umask; folders already kept theirs.
- After installing a missing language server and running Restart Language Servers (or changing its command in
  Settings), Settings and the status bar stop showing "Not found" and the install command; it still logs the missing
  server only once per run.
- The branch, tag and remote name dialogs reject every name git would refuse (such as `release/.hidden`, `feat@{x` or
  `a//b`) and say why, instead of enabling the button and failing after the dialog closes.
- The Lock Worktree and Remove Worktree dialogs close when that worktree has already been removed elsewhere, instead of
  running git that fails and then offering Force Remove.
- The blame column no longer re-measures every block above the view on each frame, so scrolling far down a long file
  with blame open stays cheap.
- At large UI zoom the status bar leaves out its less important items (indentation, line endings, encoding, size, then
  language) instead of pushing the unsaved state and the zoom level past the right edge.
- Find References lists the server's results even if you move the caret while waiting; if the file is edited meanwhile
  it says so instead of doing nothing.
- When a language server reaches its 10,000-problem limit, the file it just reported keeps its problems and squiggles;
  problems of other files are dropped to make room, instead of the new file showing none.
- Opening the Markdown preview of a long file with many unclosed HTML tags no longer stalls for seconds while typing.
- Undo after an edit that changed nothing (replacing a match with the same text) takes back the previous edit whole,
  instead of a single character of it.
- Tabs in the editor are as wide as the file's indentation setting in the status bar, instead of always 4 columns.
- Copying text from a `<details>` body in the Markdown preview keeps table cells separated by Tab and paragraphs by a
  blank line, and `<style>`-only blocks no longer add a gap between the blocks around them.
- Clicking the already-selected row in the Problems panel, the search results or local history opens it again (a file row
  in the search results folds or unfolds), instead of doing nothing until another row was picked.
- An untracked nested repository shows in the file tree as a named, dimmed folder you can expand, instead of a nameless
  row, and Quick Open no longer offers a path to it that can't be opened.
- Grove ignores `GIT_DIR`, `GIT_INDEX_FILE` and the other repository-selecting git variables it inherits (launched from a
  git hook, say), so each repository's git commands act on that repository.
- Launching with only `WORKBENCH_LOGS` set no longer skips moving the old Workbench state folder (and `WORKBENCH_STATE`
  alone no longer skips the log folder).
- A workspace given on the command line that can't be opened now opens the recent (or an empty) workspace and says why,
  instead of quitting with no window.
- Terminal profiles that can't be used yet (an environment line without `=`, a duplicate name) are kept in Settings
  across launches instead of being dropped, and an argument can be up to 4096 bytes (a `sh -c` script), up from 200.

## v0.4.0 — 2026-11-30

- Closing and reopening the Settings window starts the Language Servers page fresh: rows expanded and custom-server
  forms filled in last time aren't kept (the Shortcuts page already worked this way).
- Diff tabs, compare tabs and the replace preview align lines the way `git diff` does (the histogram algorithm, with
  git's indent heuristic), like the editor's change bars already did: a line changed among many identical lines shows
  as one changed line rather than a line added in one place and another deleted further down, and an added block
  between blank lines starts and ends where it reads as a whole block.
- Multiple carets run in Grove's own editor: typing, paste, deleting and moving with several carets is one undo step,
  line commands (move, duplicate, indent, comment) treat carets on touching lines as one block, and copying with
  several carets puts each one's text on its own line (pasting that many lines puts one at each caret). Select All
  Occurrences, Add Cursor Above / Below, Split Selection into Lines, Expand / Shrink Selection, Undo / Redo Selection,
  Duplicate Selection, Use Selection for Find, case conversion and Sort / Reverse / Unique Lines run there too, and
  Find in Selection limits the find bar to the selected text.
- Read-only tabs (history versions, locked files, files whose encoding can't be written back, local history snapshots)
  use Grove's own editor like editable files: same minimap, sticky scroll, find bar and change bars, with a steady
  caret. Typing, paste, undo and editing commands do nothing there, and Tab / ⇧Tab move the keyboard on.
- The settings document (settings.json), search editors and terminal output text tabs use Grove's own editor too. In
  a search editor each match is still highlighted, and Return, double-click or ⌘-click on a line opens that file at
  that line.
- Files with the line-by-line blame column open stay in Grove's own editor (editable, with minimap and sticky
  scroll) instead of switching to the older editor; the column sits to the left of the line numbers as before.
- Files with conflict markers also stay in Grove's own editor: the blocks are colored as before (ours, base, theirs)
  with a red bar beside each `<<<<<<<` line, and the conflict bar and its shortcuts work the same.
- The hex view uses Grove's own editor too (no line numbers, minimap or folding, as before).
- Large files (read-only, 8–64 MB) and files over 50,000 lines open in Grove's own editor too. Jumping to the end of a
  huge file shows it at once; syntax colors catch up over the next fraction of a second.
- The caret in the editor no longer blinks: it stays steady, in every text view (the older editor stopped blinking only
  after 30 seconds without input). A focused window that is otherwise idle no longer redraws twice a second, which
  also keeps its memory down.
- Large files no longer start a background pass that colors the whole file: the editor colors what is on screen
  within a few milliseconds per frame, so opening a 64 MB file costs no extra CPU after the first screen.
- When the caret rests on a word (no selection, one caret) for about 250 ms, Grove's own editor highlights the other
  occurrences of that word (whole word, case-sensitive) as the older editor did; typing clears them until the caret
  rests again. Search editors and the hex view don't mark words.
- In Grove's own editor, moving the caret with the keyboard keeps up to five lines of context above and below it, and
  the caret line is never hidden under the sticky scroll lines.
- Dialogs stack: a confirmation or dialog that comes up while another is open opens on top of it instead of replacing
  it, and closing it returns to the one underneath (an error alert still replaces an earlier alert). The Command Palette
  stays below any dialog.
- A request to move the keyboard somewhere that isn't on screen (for example to the file tree while the sidebar shows the
  Git panel) no longer grabs the keyboard later when that place shows up again: only the latest request counts.
- The `WORKBENCH_GED=off` and `WORKBENCH_GMD=off` development switches are gone: Diffs are always drawn by Grove's own
  editor and the Markdown preview is always Grove's own. `WORKBENCH_GED_EDITOR=off` (file tabs back on mygo's editor)
  and `WORKBENCH_CARET_REST=off` are gone too: every text view is Grove's own editor.
- Markdown side-by-side preview: scrolling the editor no longer makes the preview jump. On the frame the preview
  scrolled, the marker it scrolls by shifted the identity of the block after it, so a table read the wrong width,
  laid out at its narrowest (far taller) for one frame and pushed everything below it down.
- The Markdown preview leaves space below its last block like the editor does (a screen of blank space in a document
  taller than the view), so the last block can scroll to the top and, scrolling the editor to the end of the file, the
  side-by-side preview follows all the way instead of stopping a screen early.
- Settings → Language Servers: a server that is switched on but hasn't started says "Waiting for a file" instead of
  "Not started", and its status line names the files that start it ("it starts when a tab shows a Python file"), so it
  no longer reads like a failure.
- Four more built-in language servers, all off by default: `clangd` for C, C++ and Objective-C (one process per
  repository, no background index, so Find References and rename only see open files; ships with the Xcode Command Line
  Tools), `rust-analyzer` for Rust (build scripts, proc macros, check on save and cache priming off, cargo offline, and
  the `rustc` / `rustc-wrapper` a repository's `.cargo/config.toml` names are blocked), Astral's `ty` for Python
  (diagnostics for open files only, run in untrusted-workspace mode; it doesn't format) and Astral's `ruff server` for
  Python linting. `ruff` is an additional server: it runs alongside `ty` (or a custom server for `.py`, or on its own)
  on the same files. Both servers get every open, change, save and close; the Problems panel shows both servers'
  diagnostics, each labeled with its server; Code Actions (⌘.) asks both at once and merges the lists (the primary
  server's first, each row naming its server when there are two, and a slow or failing server doesn't hold up the
  other); `lsp` formatting uses the first of them that can format, so with `ty` it is ruff; the status bar shows
  "ty, ruff", and Restart / Stop act on both. Hover, Go to Definition, completions, rename and the rest stay with the
  primary server. While ruff serves a file the built-in `ruff check` linter is skipped for it (a linter command you set
  yourself still runs), and while `ty` is on ruff leaves syntax errors to it. `ruff` runs as `ruff server
  --untrusted-workspace`. Each can be toggled from the Command Palette ("Enable C/C++ / Rust / Python / ruff Language
  Server"). All of them, and `typescript-language-server`, were checked against the real servers (smoke tests with
  `WORKBENCH_LSP_REAL=1`). The settings descriptions of `rust-analyzer` and `typescript-language-server` warn that they can
  run programs from the repository (cargo and `rust-toolchain.toml`; the repository's own `node_modules/typescript`), so
  turn them on only for repositories you trust.
- Custom language servers: Settings → Language Servers → Add Language Server… takes a name, the file extensions, an
  optional languageId and the command. A custom server runs one process per repository, takes precedence over a built-in
  for the same extension (already-open files switch over, and switch back when it is removed), and none of its commands
  are executed. Custom servers and command overrides come only from your own settings or an imported settings file,
  never from a `.code-workspace` file or a repository.
- The Language Servers settings page is a compact list: one row per server with what it serves, a short state (Off,
  Running, "Running · 3 processes", Not found, Error …) and its switch; clicking a row shows its description, command,
  status, Stop / Restart, the install command when it isn't found, extensions taken over by a custom server, and one
  line per process (repository, PID, memory, state). A server that quits right after starting shows the first line it
  wrote to stderr ("Exited right after starting (exit status 1): flag provided but not defined: …"), and errors are
  translated instead of showing internal Chinese text.
- Language servers left running after Grove was killed are cleaned up at the next launch: Grove records every server it
  starts and only kills a recorded process that launchd has adopted and whose start time and program still match.

- Right-clicking the Dock icon lists recent workspaces (folders included, not only `.code-workspace` files) that
  aren't already open, with their location; choosing one opens it in a new window, or in the frontmost window if that
  one is empty. New Window is there too. Grove no longer adds workspace files to the system's recent items, so they
  don't show up twice; the entries an earlier version added are cleared at launch.
- The settings window has a sidebar: the pages (Appearance, Editor, … Shortcuts) are listed on the left with an icon each,
  under the search box and "More", and the right side shows the page title above its options. The row of ten tabs across
  the top no longer pushes the search box out of the window at the default size, which happened in English especially.
  The window opens larger, at 860×640 (a size remembered from the old layout is dropped once), drop-downs and text
  fields line up on the right, the − / + buttons next to numbers are compact, and each page keeps its own scroll
  position. Clicking a page while searching now clears the search and opens that page.
- The settings and About windows open centered on the workbench window you opened them from, instead of where they were
  last left on screen (their size is still remembered).
- The interface now defaults to English. Installs that already have a state file from an earlier version keep Chinese
  (the state format moves to version 5 and fills in `"lang": "zh"` for them); Settings → Interface language switches
  between English and 中文 at any time.
- Documentation is now written in English: README.md is English with a Chinese copy in README.zh-CN.md, and AGENTS.md,
  CHANGELOG.md and everything under docs/ (architecture, pitfalls, testing, release, terms) were rewritten in English.
  docs/shortcuts.md is generated in English from the command registry.
- Commit messages follow Conventional Commits; the existing history was reworded accordingly.
- English interface fixes: the commit button says "Commit 1 file" instead of "Commit 1 files", and a repository's
  header shows a one-word badge (merging, rebasing, cherry-picking, reverting) instead of "merge in progress", which
  squeezed the repository name down to an ellipsis.
- The README screenshots were retaken with the English interface and English sample content.
- The right-panel history uses a narrow panel better. In This week / Last week the time at the end of a row shows only
  the weekday, branch labels show the last part of the name (full name on hover) and give way before the commit title
  does, and the header no longer shows a lone branch icon with "…" when the branch name doesn't fit. All branches and
  Agent commits only moved into one filter button in the header. The selected commit no longer expands into a raised,
  bordered card: like VS Code's graph, its details and files are laid out flat and indented below the highlighted title
  row, and hovering it highlights only the title line. As in VS Code, clicking a commit's title (or Return) expands
  it and clicking again collapses it; opening another commit keeps the first one open, the arrow keys only move the
  selection, and the bold expanded title no longer shifts down. Expanding no longer makes the panel jump: the header
  spinner and “Loading files…” stay away for quick loads, and commits you've opened before show their files right away.
  Clicking an expanded worktree in the Git panel now collapses it, and several stashes in a repository can be expanded
  at once (opening one no longer closes the other; a stash you've opened before shows its files right away).
  In the expanded commit and the Git panel, a folder path that doesn't fit drops its middle (`.agents/…/app-foo`) so
  files with the same name can be told apart, and history files no longer show the M letter.
- The side-by-side Markdown preview no longer jitters while the editor scrolls through a long `<style>` block (or any
  other HTML block that draws nothing) in a large document: it stays on the next block instead of jumping to the start
  of the section and back on every frame.
- In a file tab with the minimap on, a long line's text now stops at the minimap's left edge. Before, the text kept
  going underneath the minimap and the overview ruler, and in a file too short to scroll, half-cut glyphs showed
  through at the far right edge.
- Optional language servers for Go (`gopls`) and TypeScript / JavaScript (`typescript-language-server`), off by
  default: turn them on under the new Settings → Language Servers page. Go to Definition and hover ask the server first
  and fall back to the name-based lookup when it is missing, still starting or slow; its diagnostics appear in the
  Problems panel next to those from check commands, with duplicates hidden. One process serves every repository and
  stops after the files are closed for a while (10 minutes by default). The status bar shows the current file's server
  (a spinner while starting, an amber dot after an error) with Restart, Stop, Show Language Server Log and Language
  Server Settings… in its menu, and the Command Palette has Restart Language Servers, Stop All Language Servers and a
  toggle per server. The settings page shows each server's PID, memory and folders, or the install command to copy when
  it isn't found (Grove never installs or downloads anything; for TypeScript it is `npm install -g
  typescript-language-server typescript@6`, since TypeScript 7 has no `tsserver.js`). A definition outside every
  repository, such as in the Go module cache, opens read-only.
- Language servers now also give completions, Signature Help, the outline, workspace symbols and Find References.
  Completions merge the server's items (first, in the server's order) with snippets and words, without duplicates; each
  server item shows a mark for its kind and its type on the right, and the selected one shows its documentation beside
  the list. Accepting an item applies the server's edit and any import it adds as one undo step, in memory only.
  Signature Help opens when you type `(` or `,` in a call, or with ⇧⌘Space; it shows the signature with the current
  parameter in bold and colour, "1 of 2" for overloads, and the parameter's and function's documentation, above the
  caret line and clear of the completion list. The Outline view, ⌃⇧O and sticky scroll use the server's symbols, ⌘T adds
  the server's workspace symbols (with their package) after the name-based ones, and ⇧F12 lists the server's references
  in the Command Palette under "N references · gopls", falling back to the text search with a note when the server finds
  none. Edits are sent to servers incrementally, files created, changed or deleted on disk (a branch switch, `git pull`,
  generated code) are passed on to them, and while a server is loading the status bar item spins and its tooltip and
  the settings page show the server's progress. Everything falls back to the name-based features when a server is off,
  missing, starting or slow; with language servers off nothing changes. With mygo's editor
  (`WORKBENCH_GED_EDITOR=off`) the list keeps mygo's order and icons, and an added import is a second undo step.
- In a narrow or short file tab, the completion list stays inside the editor: it gets narrower and shows fewer rows
  instead of running past the right or bottom edge.
- Language servers can now change code. Rename Symbol (F2) asks the server whether the name under the caret can be
  renamed, then opens an input with the old name selected and "Rename `name` · gopls" above it; Return stays disabled,
  with the reason, while the name is empty or unchanged. Code Actions (⌘.) lists the server's fixes and refactors for
  the caret or selection in the Command Palette, the preferred one first and the rest grouped as Quick Fix, Refactor
  and Source Action; actions the server disables are greyed out with its reason, and an action that needs resolving
  shows a spinner on its row until the server sends the edits. Both are also in the editor's context menu after Find
  References, and greyed out with a reason (no server, not ready, not supported, read-only) when they can't run.
- Edits from a language server go through one path that checks every file first and refuses the whole edit, naming the
  file, if any one of them is outside the workspace's repositories (symlinks resolved), under `.git`, not UTF-8, over
  2 MB, read-only, changed since the server computed the edit, edited unsaved in another window, or if the edit would
  create, rename or delete a file. An edit that touches only one open file is applied in the editor as one undo step,
  without saving. Anything else opens a refactor preview tab: a bar with the counts ("5 changes · 4 files · 3
  repositories") and what Apply will do, then every file grouped by repository (each repository collapsible, with its
  number of changes), a tag saying whether the change lands in the editor or on disk, and the diff of the selected file
  (↑ / ↓ move between files, Return moves to the diff). Nothing changes until Apply; closing the tab or Cancel discards
  it. Apply checks everything again, and if an open file or a file on disk changed in the meantime the bar turns into a
  warning with the reason and Apply stays disabled. Open files change in the editor without being saved (⌘Z undoes
  them); other files are written to disk with their encoding and line endings kept, recorded in local history (a new
  "Refactor" entry), and can be written back with "Undo Last Replace or Refactor…", which also appears as "Undo last
  refactor" in the search summary line. The Command Palette command "Undo Last Replace…" is now "Undo Last Replace or
  Refactor…": it undoes whichever of the two happened last.
- Formatting can use a language server: enter `lsp` as a language's formatter under Settings → Formatting. Format
  Document and Format on save then ask the server; when it is off, not ready, can't format or doesn't answer in time,
  nothing is formatted and no command runs instead, and Format on save still saves the file.
- Grove only runs server commands from a per-server allow-list (none for `gopls`; for `typescript-language-server`,
  the command its refactors such as Extract Function use), and accepts the edit a server sends back only once, within
  10 seconds of running such a command, from the same server process; every other edit a server tries to apply on its
  own is still refused.
- In the Markdown preview's HTML blocks, custom properties that refer to each other in a cycle are all invalid, as
  in browsers, even when one of the `var()` references has a fallback; before, which ones survived depended on the
  order they happened to be resolved in, so the same block could look different each time it was laid out.
- HTML blocks in the Markdown preview whose `style` attribute is in single quotes (`<div style='display:flex'>`) are
  laid out with their CSS like double-quoted ones; before, the single-quoted styles were missed and such a block was
  drawn as plain README-style HTML without its backgrounds, borders or layout.
- In the Markdown preview's HTML blocks, `overflow: hidden` (or `auto` / `scroll`) keeps the first child's top margin
  inside the box, as in browsers, and `overflow-y: hidden` or `overflow-x: clip` clips what sticks out; before, only
  `overflow-x: hidden` had any effect.
- A list marker given as a string in an HTML block (`list-style-type: "Step "`) keeps its capitals; before, it was
  shown in lower case.
- Lettered lists in HTML blocks (`list-style-type: lower-alpha` / `upper-alpha`) go on from z to aa, ab… as in
  browsers, and items numbered 0 or below fall back to plain numbers; before, the letters started over at a after z,
  and item 0 showed a backtick.

## v0.3.0 — 2026-11-23

- Automatic updates: once a day Grove checks GitHub Releases in the background for a new version. If there is one, a window lists what
  changed in that release; choose “Install” to download it (using a delta update when available), verify its signature, install it and
  relaunch. You can also skip that version or be reminded later. Grove → “Check for Updates…” (also in the Command Palette) checks by hand at
  any time; Settings has a new “Update” page: check automatically, download and install automatically (takes effect on the next launch),
  the current version, and when it last checked. `go run` and development builds don't check.
- Installing: `curl -fsSL https://github.com/lemoeade/grove/releases/latest/download/install.sh | sh` downloads the latest version,
  verifies its signature and installs it into Applications; you can also download the DMG. Grove isn't notarized by Apple yet, so the
  first time you open the DMG you need to click “Open Anyway” in System Settings → Privacy & Security (not needed when installed with
  install.sh). Pushing a `v*` tag has GitHub Actions build and sign the app and upload the DMG, update packages, update manifest and
  install.sh to a draft Release, which is published after review.

- Grove now draws the Markdown preview itself (`internal/gmd`, the same approach as replacing the editor with `internal/ged`: parsing still
  uses mygo, while layout, drawing, selection and copying are Grove's). Styled HTML in a document renders the way VS Code's preview renders it:
  classes from `<style>` and `style=` attributes cascade by selector and specificity (the new `internal/css`), with grid / flex layout,
  background colors and gradients, borders (solid, dashed, single-side colors), rounded corners, shadows, padding and margins,
  `::before` / `::after`, `display: none`, and styled tables and lists. Architecture diagrams like these used to come out as a run of text.
  When an author's light background ends up under the dark theme's light text, the text switches to a readable color automatically.
  Unstyled README HTML (centering, `<details>`, badges) works as before. `WORKBENCH_GMD=off` goes back to mygo's preview.
- The Markdown preview fills the width of the tab (like VS Code) instead of a centered 860-pt column. Tables use the browser's automatic
  table layout: if they fit they take their content width; if not, the whole table is one column wide and the long columns wrap onto more
  lines. Columns no longer each stretch to the maximum, the whole table no longer scrolls off sideways, and the last column is no longer
  squeezed to one character per line. Only unbreakable long strings that don't fit scroll horizontally.
- After dragging a side-by-side preview into the source file's group (so the source file's tab is hidden), scrolling the preview and then
  pausing no longer snaps it back to where it was.

- One mouse-wheel notch in the editor and the Diff no longer jumps 40 pt at once: like scrolling elsewhere in Grove (and in browsers) it eases
  over 150 ms; several notches in a row join up, and scrolling back reverses immediately. A side-by-side Markdown preview glides along with it.
  The trackpad still tracks your fingers directly; with “Reduce motion” on in System Settings, each notch still jumps.
- Command Palette: typing `>` no longer swaps the magnifier on the left for › (the field already shows `>`, so it used to read “› >”); when a
  scroll bar appears, rows leave room for it on the right so shortcuts no longer touch the thumb. The mouse and the keyboard share one
  selection (like Spotlight): the selection follows the pointer only when the pointer moves within the palette, and there's no separate gray
  hover highlight anymore. Previously, with the keyboard on one row and the pointer resting on another, it looked as if two rows were
  selected. Opening the palette under a still pointer, the arrow keys and the scroll wheel never drag the selection to the pointer's row.
- The side-by-side Markdown preview catches up with VS Code: the editor and preview scroll each other, mapped to the line within a block
  (previously it only aligned by block, and only from editor to preview), without tugging back and forth while you drag one side. It aligns by
  the editor's screen lines (a wrapped line takes as many lines as it wraps to, folded lines take none); after a trackpad flick the preview
  slows down smoothly with it instead of juddering fast-slow frame to frame; large files (whose preview is laid out in chunks) no longer
  flash back to the start of the chunk at each step while following the editor; wrapped lines are always counted by their estimated line
  count, so the preview doesn't jump when a line scrolls in and gets laid out.
  The block containing the source cursor gets a vertical bar on its left; double-click the preview to go back to that source line; switching
  to another Markdown tab with the keyboard makes the preview follow it, unless “Lock Markdown Preview” (also in the tab's context menu) is on,
  in which case the title reads “[Preview] x”.
  Each direction has its own switch (Settings → Editor: Scroll Preview with Editor / Scroll Editor with Preview). GitHub emoji shortcodes such
  as `:tada:` in the preview become emoji (not inside code); hovering to the left of a heading shows 🔗, which copies a link to that heading.
  The VS Code style preview uses 14-pt text and 1.6 line height, like VS Code. Like VS Code, the Markdown tab bar has only the “Open Preview to
  the Side” button (left and right), no more eye button (in-place preview is still ⇧⌘V, and the in-place preview keeps a button back to the
  source).
  When the source file is a preview tab and another file replaces it, the side-by-side preview no longer gets stuck on “The source file's tab is
  closed”: if the replacement is Markdown it follows it, otherwise it waits for the next Markdown file. VS Code's ⌘K V wasn't added: ⌘K is
  already “Run Git Command…”, and shortcuts don't support chords.
- File tabs now also use Grove's own editor by default (`internal/ged`): the same text layout, colors, indent guides, sticky scroll,
  find and replace, folding, soft wrap and editing keys as the Diff. The completion list, hovers (declaration + diagnostics), ⌘-click to go to
  definition, and ⌥-click to add cursors still work. Like VS Code, change bars are drawn to the right of the line numbers (green for added, blue
  for modified, a red triangle for deleted); clicking one opens that hunk's inline card. Diagnostics get squiggly underlines; inline blame sits
  at the end of the line. Hex, large, read-only files, files with conflict markers, files with the blame column open and files over 50,000
  lines still use mygo's editor. When a file is longer than a screen, its last line can scroll to the top (like VS Code).
  `WORKBENCH_GED_EDITOR=off` goes back to mygo's everywhere (for comparison and troubleshooting).
  A few more VS Code touches: the context menu matches VS Code's editor menu and goes only as far as the Command Palette (Go to Definition F12,
  Find References, Change All Occurrences, Format Document, Cut / Copy / Paste, Command Palette); Split, local history, Reveal in Finder and
  Copy Path are in the tab's context menu. Brackets cycle through three colors by nesting level (VS Code style); the cursor line is
  highlighted even without keyboard focus.
  A minimap on the right (VS Code style): the whole file shrunk into thin strips in token colors, with a slider for the current screen always
  drawn faintly (one shade darker under the pointer); click or drag to scroll.
  Menu shortcuts are written the VS Code way: Change All Occurrences shows ⌘F2 (⇧⌘L still works).
- Frosted overlays, following VS Code's frosted glass: Grove's menus, the Command Palette / Quick Open, dialogs, and the editor's hovers and
  completion list blur the window content beneath them so it shows through, under a layer of 80% of their original background (VS Code's
  default; more transparent than that lets blurred code bleed through in colored blotches and looks dirty). Settings → Appearance →
  Overlay Opacity changes it (50–100; 100 is opaque).
  The VS Code style is frosted too now (it used to be opaque); menus, the Command Palette, dialogs, hovers and completions use VS Code 2026's
  overlay background (light #FAFAFD, dark #202122).
  With “Reduce transparency” or “Increase contrast” on in System Settings, they're still solid and opaque.
- The Diff now uses Grove's own renderer by default (`internal/ged`, the “experimental” entry below): Diff tabs, compare tabs, replace
  previews and inline editing all go through it; in full-file mode it scrolls to the first change. `WORKBENCH_GED=off` goes back to mygo's
  Diff (for comparison and troubleshooting).
- The VS Code style is now the default (Settings → Appearance → Style), following the default themes from VS Code 1.147 on, Light 2026 /
  Dark 2026: the title bar, sidebar, tab bar, terminal, right panel and status bar are opaque #FAFAFD (dark #191A1B), the editor is white
  (dark #121314), and areas are separated by a thin #F0F1F2 (#2A2B2C) line, with no rounded cards, shadows, gaps, color patches or frosted
  glass. Text is #202020 / secondary text #606060 (dark #BFBFBF / #8C8C8C), and popup backgrounds change to match. The interface is mostly
  neutral gray: a black line on top of the active tab and under the active title in the bottom panel (light gray #BFBFBF in dark, not VS Code
  dark's blue).
  Code uses VS Code's classic Light+ / Dark+ colors (the ones Light Modern / Dark Modern use: keywords blue, types teal, functions yellow-brown,
  variables dark blue, strings red-brown, numbers and comments green; not the 2026 themes' GitHub colors). Line numbers, the cursor, the
  selection (25% of the accent color, 33% in dark; in dark, a gray accent color gets a light-gray overlay), find matches, matching brackets,
  indent guides and whitespace markers follow it too. The Diff's reds and greens and changed characters follow it (the dark reds and greens
  changed as well), the diagonal-hatch filler uses VS Code's default, and line numbers no longer change color. Scroll bars are VS Code's
  square, edge-hugging kind, with a transparent track and a faint gray thumb (25%, one shade darker on hover and while dragging; not 2026's
  nearly opaque thumb). The sidebar uses VS Code's 13-pt text and 22-pt rows.
  The right panel's history shows one commit per 22-pt row. The view switcher at the top of the sidebar follows VS Code's activity bar: no
  pill, icons laid flat, with the active one darker and underlined in black.
  Sidebar list rows are full width and square; hover, selection without keyboard focus and selection with keyboard focus are all gray
  (black 8% / #DADADA 60% / black 15%; white in dark). With keyboard focus the selection is just one shade darker gray (no VS Code blue
  outline, and no longer a bar on the left); the hover block is also full row and square (it used to be rounded).
  The file tree's indent guides follow VS Code's tree.indentGuidesStroke (#A9A9A9 for the selected row's parent level, others faded to 40%;
  previously that guide was near-black and the other opaque light lines cut the selected row's gray background into strips). The file tree's
  sticky stack matches the sidebar color. Quick Open and filter matches are only bold (VS Code uses bold blue; no blue here), with no
  background.
  Menus are #FAFAFD (dark #202122) with a #E4E5E6 border and #EEEEF1 separators; the hovered or keyboard-selected item gets only a gray
  translucent background (black 8%, white 10% in dark), with no outline and unchanged text.
  The title bar's Quick Open looks like the Command Center, white with a thin border, and input fields are white; secondary buttons in
  dialogs are light gray; the bottom panel's Terminal / Output / Problems tabs aren't boxed or filled, and the active one is underlined.
  Hovers are light, like VS Code (#FAFAFD background in light, #202122 in dark, body text color, a thin #E2E2E5 / #2A2B2C border), no longer
  inverted dark with white text. The title bar's branch pill is flat (no background, text not bold, a faint gray background only on hover),
  like the branch in VS Code's status bar.
  The Git view's commit box follows VS Code's Source Control: a white input field with a thin border, and below it a full-width
  “✓ Commit N Files” primary button (with a ▾ split off on the right). It's there even without a message, grayed out, and clicking it gives
  the keyboard to the input field.
  Python docstrings use the string color like VS Code (the Grove style still uses the comment color); the small symbol-kind labels in the
  Command Palette, Outline and Diff fold bars are colored like VS Code's symbol icons (classes orange, functions and methods purple, variables
  blue; headings, types and constants gray). Sidebar view titles (Repository, Changes, Outline, Open Editors) are 11-pt semibold like VS Code.
  The old look stays as “Style: Grove”; window background and material apply only in the Grove style.
- The default accent color is now “Black” (#333333 with white text in light, mid gray #5C5C61 with white text in dark): buttons, switches,
  selected text, and the editor's selection and find matches are all a neutral gray-black, with no blue left in the interface.
  “Blue” was added too (VS Code 2026's #0069CC, dark #297AA0) for anyone who wants VS Code's original blue. Settings saved with the old default
  (Forest) read back as Black; pick Forest again if you want it.
  The “modified” bar next to Diff line numbers and “info” in diagnostics are still blue (they're colors with meaning, unrelated to the accent).

- Diff fold bars follow VS Code's collapsed unchanged regions: a faint full-width bar with “N unchanged lines” on the left, followed by the
  line of the function / class / heading containing the change below it (like the part after `@@` in a GitHub hunk header, preceded by the
  small kind label from the outline); rest the pointer on it to see the full text. It's matched by the changed line and only appears for
  languages with outline support; it's omitted when the change falls between two functions (comments, blank lines) and on the bar at the end
  of the file.
- Diff reds and greens are redrawn at VS Code's intensity: changed lines get a full-line red / green background like VS Code's default theme
  (it used to be so faint you could barely see it), changed words within a line get a deeper layer (they used to be gray, so you couldn't
  tell which characters changed), and each line starts with a red / green bar (dashed on the deleted side). It stands out equally in light and
  dark; in light, changed line numbers use a darker green so they're readable on the green background.
- An experimental Diff of Grove's own (`internal/ged`, using only mygo's public text layout, drawing and input APIs, without changing mygo):
  with `WORKBENCH_GED=1`, read-only Diffs are drawn by it — the two sides line up line for line (when a change deletes d lines and adds a, the
  first lines are paired and the extras get a diagonal-hatch filler on the other side), changed lines get a full red / green background,
  changed characters within a line a deeper layer (when the whole line changed, only from the indentation on), line numbers and + − change
  color with them, unchanged stretches more than three lines from a change are folded (click to expand; the fold bar shows the function
  containing the change below after “N unchanged lines”, as before), and the overview strip on the right marks where the changes are and
  scrolls when dragged. Only visible lines are laid out and drawn. When the pointer moves onto a change (or you jump there with previous /
  next change), “Stage Hunk / Unstage Hunk / Discard Hunk” appears at its top right and sticks to the top of the hunk while scrolling; the
  tab bar's previous / next change, the bottom panel's “Change i of n”, and J / K follow its changes, and switching “Show only the lines
  around changes” to full file no longer folds. Drag to select text (auto-scrolling at the top and bottom edges), double-click to select a
  word, triple-click to select a line, ⇧-click to extend; ⌘C copies, ⌘A selects all of that side, Esc cancels; after clicking, ↑ ↓ ← →, Page
  Up / Down, Space and Home / End scroll.
  Click line numbers to select lines (drag to select several, ⇧-click to extend to that line; selected lines get an accent-colored bar on the
  left); the panel below still stages / unstages / discards the selected lines, and which line pairs with which follows its alignment (as you
  see it). The unified view is drawn by it too: each change lists the deleted lines and then the added ones, with two line-number columns on
  the left (old / new), changed characters still get the deeper layer, and lines on both sides can be selected by line number and staged.
  Inline editing (after clicking the pencil) is drawn by it as well: click on the new side to place the cursor (it doesn't blink, and no extra
  frames are drawn while idle); typing, ⌫ / ⌦ (⌥ by word, ⌘ to line start), Return copying the line's indentation, Tab, ← → ↑ ↓ (⌥ by word,
  ⌘ to line start / end and file start / end, ⇧ to extend the selection), Home going to after the indentation first, and Page Up / Down; IME
  composition is drawn at the cursor and the candidate window follows the cursor; ⌘X / ⌘V / ⌘Z / ⇧⌘Z go through the Edit menu, and a run of
  typing undoes in one step. The diff realigns as you type, without folds, scrolling or the cursor jumping around. It still edits the file
  tab's buffer, and ⌘S works as before.
  ⌥Z soft wrap works too: long lines wrap at the column's width, in side-by-side mode a line's height is whichever side wraps more, and
  clicking, selecting and ↑ ↓ move by wrapped lines.
  ⌘F finds in the Diff (a bar at the top right; if text within one line is selected, that's what it searches for): it searches the visible
  text on both sides (an unchanged line counts as one match), case-insensitively, highlights every match and the current one a shade darker;
  Return / ⌘G goes to the next, ⇧↩ to the previous, wrapping around at the ends and expanding folded stretches; Esc closes.
  There's a context menu now (mygo's Diff had none), on right-click (or ⇧F10), for the line and change under the click: Cut / Copy / Paste (Cut
  and Paste only while editing inline), Stage / Unstage / Discard Hunk, the selected-lines items, Copy Line (“Copy Original Line” on the old
  side), Find, Previous / Next Change, Open Line in Editor, toggles for unified / full file / soft wrap / inline editing, Select All, Reveal in
  Finder and Copy Path; right-clicking outside the selected text moves the selection there.
  Fold bars follow VS Code / GitHub: the line-number cell has arrows; clicking one reveals 20 more lines continuing down from the change above
  or up from the change below (the first stretch can only expand up, the last only down); clicking elsewhere on the bar expands the whole
  stretch; the fold bar's context menu also has “Show All N Lines / Expand 20 Lines Down / Expand 20 Lines Up”.
  “Ignore Leading/Trailing Whitespace” (View menu, Command Palette, context menu; saved in state.json and applied to every Diff tab): lines
  where only indentation or trailing spaces changed don't count as changes, and staging / discarding a hunk touches only the visible change.
  ⌃G go to line works too (it goes to the line on the new side, expanding folds); while editing inline, the context menu has Undo and Redo.
  When text within one line is selected, the same text elsewhere on both sides is faintly highlighted (as in VS Code). In side-by-side mode,
  drag the middle divider to change the widths of the two sides, and double-click it to reset to half and half; while editing inline, the
  cursor line is highlighted and its line number is brighter.
  While editing inline the editor's keys work too (sharing the keymap with file tabs, so remapped keys change together): ⌥↑ ↓ move lines,
  ⇧⌥↑ ↓ copy lines, ⇧⌘K deletes a line, ⌘↩ / ⇧⌘↩ insert a line below / above, ⌘] / ⌘[ and Tab / ⇧Tab indent, ⌘/ comments, ⌃J joins lines,
  ⌃T transposes, ⌃K cuts to end of line, ⌘L selects the line, ⌘D selects the word / the next identical occurrence, ⇧⌘\ jumps to the matching
  bracket, ⌃↑ ↓ move by paragraph. Return keeps the indentation, indents one more level after an opening bracket, and splits into three lines
  between a pair of brackets; typing a bracket or quote adds the other half (not for quotes inside strings), typing the closing one skips over
  it, typing with text selected wraps it, and Backspace deletes an empty pair. When the cursor is next to a bracket, both brackets get a box;
  whitespace is drawn per the “Show Whitespace” setting (dots for spaces, arrows for tabs); ⌥⌘F opens replace below the find bar, ↩ replaces
  one and goes to the next, and “Replace All” undoes in one step (the old side only finds, never replaces).
  Indent guides are drawn (one per indentation level, continuing across blank lines; while editing inline, the guide of the block containing
  the cursor is a bit darker).
  Sticky scroll follows the setting: each side pins the functions / classes enclosing its top lines (from its own outline, at most 5 lines),
  and clicking one jumps there; when scrolled partway, the last line is no longer drawn over the panel below. mygo's Diff is still the default.
- ⌥Z soft wrap now works in Diff tabs too: long lines wrap to the next line instead of scrolling sideways. Like file tabs it follows the
  setting (Markdown and plain text wrap by default) and toggles only that tab.
- Upgraded to mygo v0.10.0 (the following come from mygo's changes): holding ⌘ draws the name under the pointer as a link when it can go to a
  definition. When the cursor moves to the window edge, three lines of margin are kept above and below before scrolling. Large Diffs (over
  10,000 lines or 1 MB combined) are computed in the background, showing the original text first without blocking the interface. In a narrow
  editor the find bar first hides its count, then keeps only the input field. Screen readers can read which lines a fold bar hides.
  Files with mixed line endings (LF / CRLF / CR) keep each line's original ending when saved, and editing a line touches only that line
  (previously the whole file was unified to one kind); choosing a line ending in the status bar converts every line.
- Markdown preview:
  - Front matter (YAML / TOML) at the top of a file is drawn as a collapsible metadata card instead of a rule followed by a paragraph.
  - HTML common in READMEs renders the way GitHub renders it: `<p align="center">` / `<div align>` center, `<details>` collapses (click
    `<summary>` to expand), `<img width>` uses the given size, `<picture>` picks the image for light or dark, and inline tags such as `<b>`,
    `<a>`, `<code>` and `<br>` lay out normally; `<script>`, `<style>` and comments aren't shown.
  - Remote images (https badges, screenshots) are fetched and shown, SVG badges included; only the image itself is fetched, without cookies,
    up to 8 MB per image. Turning off “Show remote images in Markdown preview” in Settings shows just the alt text.
  - The typography was retuned: body text one size larger with more line spacing, and spacing around headings, code blocks, quotes and tables
    close to GitHub's.
  - Links have a context menu: Open Link, Copy Link, plus Copy Path and Show in Finder for links to local files; resting the pointer on a link
    to a local file shows its path in the repository, or says it can't be found.
    Path-like inline code (`docs/a.md`, `src/x.go:12`) can be clicked to open that file.
  - With the preview open, clicking the sidebar Outline scrolls the preview to that section (it used to jump back to the source).
  - ⌥⇧⌘V (View › Preview Markdown to the Side): opens a preview that follows the source file in the group beside it, keeping the keyboard in
    the source file; the preview follows wherever the editor scrolls, and re-lays out only after you pause typing. Press it again, or click the
    button on the preview tab's header, to close it; closing the source file closes the preview too.
  - Previews of large files are drawn in sections in a virtual list, so opening and scrolling don't stutter; `#heading` links and the Outline
    still scroll to parts that haven't been laid out yet. Switching between source and preview doesn't re-parse or re-section.
  - Mermaid upgraded to 12.3: flowcharts, state diagrams, class diagrams and ER diagrams are laid out with ELK by default, with right-angle
    edges with rounded corners and fewer crossings (the layout differs from before; to get the old one, write `layout: dagre` in the front
    matter). The look follows the black-and-white document style common in VS Code's Markdown preview: white nodes (in dark, a gray one shade
    lighter than the background), thin dark borders, a faint shadow offset to the bottom right, edges in the text color, edge labels on a
    light-gray background, and databases drawn as cylinders; pie charts, mind maps, git graphs and Gantt charts use a set of muted blue, green,
    amber, red, purple and olive (light in light mode, dark in dark mode, with text in the body color).
    Colors follow the interface theme's light or dark mode. The mind map root node's text no longer drifts outside the circle. When the
    system WebKit is too old (before Safari 17.4) to render Mermaid 12, the preview says to update macOS instead of showing an
    incomprehensible error.
  - Math switched to MathJax 4: the new New Computer Modern font, and most formulas drawn as vectors (sharp at any size, no redraw when
    switching themes or moving between displays); characters the font lacks, such as Chinese inside `\text{}`, still produce bitmaps.
    `\ce{}` (chemical formulas), `\mathbbm` and `\mathds` are supported. All fonts ship inside the app; nothing is fetched from the network.
  - The rendering scripts ship compressed inside the app (18 MB down to 5.5 MB), about the same as before (Mermaid 11 + MathJax 3, 5.8 MB).
- Go to Definition: ⌘-click, F12 or “Go to Definition” in the editor's context menu looks up a declaration for the name under the cursor in
  the outline: this file, open files (unsaved changes included) and every repository's symbol index.
  Multiple matches with the same name are narrowed first: `util.Parse` prefers the one in a util folder; without a qualifier, this file and
  the same folder come first. If several remain, a palette opens listing just those, nearest first. If the name is itself the definition or
  isn't found anywhere, a notice says so. If the index isn't built yet, the request is remembered and the jump happens once it's built. It
  doesn't use a language server, so it's a guess by name.
- Word completion: while typing in a code file, the completion list includes words from this file (nearest the cursor first, functions and
  types with icons), open files of the same language and the same repository's symbol index, listed together with snippets; ⌃Space
  suggests by hand at any time, and Markdown and plain text offer suggestions only on ⌃Space.
  Once you've typed a whole word, it's dropped from the list, and Return inserts a newline as usual. “Suggest While Typing” on the Settings
  “Editor” page turns it off (on by default).
- Hovers: rest the pointer on a name in code (for the name at the cursor, use “Show Hover” in the Command Palette; mygo's ⌘K ⌘I is taken
  first by the menu bar's ⌘K, but you can assign another key in the shortcut settings). The declaration is found the same way as Go to
  Definition, and the hover shows the declaration line (several lines when parameters wrap, with the function body cut off), the comment
  above it (the docstring for Python), and the repository, file and line it's in; click the location to open it. If the same name exists
  elsewhere it says “N more”, and clicking lists them to pick from.
  Nothing appears on the declaration itself or when nothing is found. “Show Definition on Hover” on the Settings “Editor” page turns it off
  (on by default); problems reported by linters still show on hover.
- Find References: ⇧F12 or “Find References” in the editor's context menu searches the sidebar Search for the name under the cursor as a
  whole word, case-sensitive, only in files of the same language (TypeScript includes .tsx and .js), with results from every repository.
  It's a search by name too, so matches in comments and strings count.

- Menus drawn by Grove (context menus in the file tree and Git view, the status bar's language menu, the branch button's menu) have frosted
  panels: the window content beneath blurs, under a translucent background layer (44% opaque in light, 60% in dark, blur radius 12: over the
  theme's own background, text reaches 4.5:1, and at least 3:1 however bright or dark the content beneath). What blurs is the window's own
  content, not the desktop behind the window.
  With “Reduce transparency” or “Increase contrast” on in System Settings, the panels are the old opaque ones. Menus drawn by mygo (context
  menus in the editor and text fields) are unchanged.
- Rewriting pushed commits always asks with a red confirmation: interactive rebase and rebasing onto a branch when pushed commits are
  involved (previously only amending and undoing the last commit were red), and also the commit at which a rebase stops when you choose
  “Skip” partway through (its changes don't make it into the result).
- Fix: “New Branch…” in a Git view section header and in the branch menu creates the branch in that repository (it used to use the current
  repository, so clicking it in another repository's menu created it in the wrong place).
- Fix: opening a repository's changes from the start page makes it the current repository (terminal, history, the title bar's branch pill)
  (it used to stay on the previous one).
- Terminal tabs recognize agents more accurately: scripts run by node, programs that changed their process name, programs run inside Python
  frameworks, and programs whose path contains spaces are all recognized by name (the same goes for the “what's still running” question when
  closing a tab).
- The home folder itself is shown as “~” in the Recent Workspaces menu and in folder displays (it used to be the full path).
- The English interface no longer has full-width colons, question marks, parentheses or enumeration commas mixed in (in assembled messages
  for the queue, images, blame, replace, drag and drop, submodules and the like).
- The editor command “Revert This Change” is renamed “Discard Hunk” and the inline card's button “Revert” becomes “Discard”, matching the Git view's
  wording.
- When a workspace has more than one repository, red confirmations that act on a whole repository (discard all changes, force push, reset,
  undo / amend a pushed commit, rebase onto a branch, delete a branch / remote branch / remote, drop a stash, files applied from a stash
  overwriting changes) put the repository name in front of the title, so when clicking from the menu bar you know which repository it is.
- Restoring local history over a file with unsaved changes, resetting all shortcuts, and importing settings (replacing all current settings)
  now use red confirmations, like restoring default settings.
- The replace preview checks the size before reading a file that isn't open, and doesn't read files that grew past the search limit after the
  search.
- The green of worktree rows and of the Staged group header's checkbox now uses the theme's success color, the same green as the staged dot and
  +N in the Git view; the editor's peek card shadow matches the floating bar.
- When some folders couldn't be added while adding folders, the notice is now Grove's own notice box (it used to be a system dialog), like
  other error notices.

## v0.2.0 — 2026-11-14

- Context menus no longer flash and disappear (only seen in real windows; four fixes together): the right-click event handler read the
  window size as 0×0, so the menu was laid out as a tiny block for an empty window; it now takes the previous frame's window size when the
  elements are built (the same for menus opened with ⇧F10 / the menu key). macOS sends a `dy=0` scroll on right-click and from the trackpad,
  which used to count as “scrolling the file tree” and closed the menu right away; scrolls under 0.01 no longer count. Something else in the
  window taking the keyboard no longer counts as the window losing focus; only switching to another window / app closes the menu.
  Pressing and releasing the right button without moving keeps the menu open however long you held it (previously, releasing after 0.15 s
  selected whatever item was under the pointer); pressing, dragging onto an item and releasing still selects it.
- Space in the file tree opens the system's “Quick Look” (the panel Space opens in Finder) for the cursor row, files and folders alike, so you
  can glance at images, PDFs, videos and other things Grove doesn't open itself.
  With the panel open, going back to the file tree and pressing Space again switches to the new item; there's also an item under “More” in the
  context menu. It only views; files aren't changed.
- The status bar's language menu can be filtered by typing: there's a filter field at the top, so open it and type (`ts`, `py`…) to keep only
  matching languages, and Return picks the first. Backspace deletes characters; Esc clears first, and closes on the second press. The menu is
  no longer taller than the window: it shows at most 12 items, and the checked current language is visible as soon as it opens.
- Menus drawn by Grove (context menus, button menus): in menus too tall for the window that need scrolling, moving with ↑↓ to items outside
  the panel scrolls along (the highlight used to run off out of sight); scrolling the wheel over a menu that doesn't need scrolling no longer
  closes it.
- Unstaged Diffs can be edited in place: the tab bar has a new pencil toggle; click it and the right side (the working tree side) can be edited
  directly, the diff follows your typing, and ⌘S writes the file back. What you edit is that file's tab (opened in the background), and undo
  and save belong to it. Click the pencil again to go back to read-only. While editing, J / K type instead of jumping between changes, and the
  per-hunk staging buttons don't appear.
  In the Command Palette it's “Edit in Place in Diff”. The tab bar's “Open in Editor” icon changed from a pencil to a file, matching the one on
  Git view rows.
- Items in menus drawn by Grove can now be pressed directly by assistive technologies such as screen readers and Voice Control: previously only
  the mouse and keyboard worked, and pressing them with assistive technology did nothing.
- Upgraded to mygo v0.9.0 (the following come from mygo's release notes; Grove's own code didn't change): scroll bars look like VS Code's
  editor scroll bars. The editor also recognizes Svelte, HCL / Terraform, ERB, Jinja and Nix, and scripts are recognized by the `#!` on their
  first line. Lists, the outline and context menus do less work per frame. In the terminal, Ctrl+I, Ctrl+M and Ctrl+[ send Tab, Return and
  Esc, and URLs end at the first non-ASCII character. The save before quitting also runs on logout and shutdown.
- Soft wrap by file type: by default only Markdown and plain text wrap (plus .rst, .adoc, .org, and extensionless files such as README and
  LICENSE), code doesn't. Settings → Editor → Soft Wrap can be changed to “All files” or “Off”. ⌥Z toggles only the current tab without
  changing the setting. If you had soft wrap on in Settings before, all files still wrap.
- `.vue` files have their own highlighting (the status bar says Vue, no longer HTML): `<script lang="ts">` is tokenized as TypeScript (with
  types colored), and `{{ }}` in templates plus the values of `v-if`, `:prop`, `@click` and `#slot` are colored as code instead of one long
  string; `<style>` is still CSS.
  Formatting defaults to prettier too.
- Softer code colors: operators and punctuation (`=` `:` `=>` and brackets across languages) are toned down to gray, no longer the same red
  as keywords.
- Several Python highlighting changes: the `:`, `=` and `->` in annotations, default values and at line ends are punctuation, no longer red
  operators; attribute chains and import paths (`sqlalchemy.orm`) are no longer a sea of blue; `self` and `cls` are italic, no longer
  function purple; docstrings are drawn as comments.
- Markdown headings, `**bold**` and `*italic*` are bold and italic again in the editor (Grove lost them when it changed the whitespace marker
  color).
- When nothing is open, the editor area shows a start page: the workspace name and an overview of all repositories, then files with changes
  (by repository, up to 5 each; click to open the Diff), recently opened files, and other worktrees (those with computed status show how many
  changes and how far ahead), with Quick Open and Open File at the bottom. After tabbing in, ↑↓ move between rows and ⏎ opens.
- Each repository has a color (gray-blue, gray-green, gray-sand, gray-purple, gray-rose, gray-teal, cycled in workspace order): a small dot
  in front of repository rows in the file tree and Git view and on terminal tabs, and in the “All Repositories” history the repository name at
  the end of each row is a faint pill in the same color.
- The right panel history's date sections are now Today, Yesterday, This week, Last week, This month, and then one section per month
  (“October”, with the year when it isn't this year); the time at the end of each row follows its section: “15:04” for today and yesterday,
  “Thu 14:20” for this week and last week, “10-22” for earlier, with the full date and time on hover.
- Every page of the Settings window is grouped into rounded cards (Theme, Interface, Text, Save…), one setting per row: name and description on
  the left, the control on the right, and clicking the name is the same as clicking the control.
  “Material” appears only when the window backdrop is set to Translucent, indented under the window backdrop. Number settings have their own
  number field (↑↓ step, and − / + gray out at the limits).
- Upgraded to mygo v0.8.3: the accent color turns gray when the window isn't frontmost (like system apps); text layout on macOS uses less CPU
  (about half when dragging dividers or resizing the window); right- and middle-button presses no longer drag; clipping inside rounded cards
  and grow animations no longer create a new mask every frame.

- Several icon-only rows in the Git view now have text: the stash group header and worktree group header say “Stashes 1” and “Worktrees 4”,
  like the Staged / Changes groups; the row under an expanded worktree says “2 commits · 2 files +6 −0”; in the banner of a half-finished
  merge / rebase, Continue, Skip and Abort became small labeled buttons (Continue has the accent background and is grayed out while there are
  conflicts).
- For added and deleted files the Diff draws only the column that has content (even with side by side selected; the side-by-side / unified
  buttons are grayed out), instead of half the width being hatching. The bottom panel says “Staged changes” / “Unstaged changes”, and
  `HEAD ↔ Index` moved into the hover tooltip.
- The left side of the status bar is now an overview of all repositories: “4 repositories · 2 with changes · 1 to push · infra merging”, with
  read failures in red; hover to see one line per repository, click to open the Git view.
  With only one repository it shows that repository's changes. The current repository and branch are shown in the title bar and the right
  panel header; the old click-↑↓-to-sync in the status bar is gone, and “Sync” is in the push button's context menu.
- The first lane of the commit graph and the color blob at the top left of the soft window backdrop follow the accent color (previously they
  stayed steel blue and blue after changing the accent color).
- The README screenshots were retaken (the old ones still showed 0.1.0).
- Folded unchanged lines in the Diff became a thin line with a small pill in the middle saying “N unchanged lines”, with no gray background;
  click the pill to expand (at the start / end of the file it expands 100 lines toward the change; between two changes it expands everything
  at once; with ⇧ held it always expands everything). Bars are no longer drawn next to the line numbers of changed lines (the dashed line on
  the deleted side is gone too); changes are distinguished by background and by red / green line numbers.
- The default accent color is now Forest (Settings → Appearance → Accent color gains “Forest”; Steel is still there); if you never changed the
  accent color, it switches to Forest.
- The commit button shows only a paper-plane icon, with ▾ as before; how many files will be committed and why it can't be clicked are in the
  tooltip when the pointer moves over it.
- When several consecutive rows are selected in the file tree or Git view, the faint background and the bar on the left join into one block
  and one bar, instead of one segment per row.
- The right panel history was laid out again: row titles are one size smaller, the agent's four-pointed star moved into the card, and when
  `main` and `origin/main` are on the same commit they fold into one pill (a cloud after the name); date section headers stay pinned to the top
  while scrolling. The selected commit expands into a card: the full title, then author · agent · time and branches, the body laid out as a
  list (with trailers such as Co-Authored-By removed, at most three items when collapsed, and “Show all” when it doesn't fit), and the short
  hash, file count and added / deleted lines on one line.
  When the working tree is clean there's no more “uncommitted changes” row (ahead / behind are in the Git view). When the right panel is
  narrower than 300, the header omits the branch name and the card keeps only the “More” button, and “More” gains “Compare with HEAD”. The
  search field's placeholder is shorter, and the query syntax is behind the ? on the right.
- The commit graph is drawn differently: thinner lines, narrower lanes (14 → 12), and bends come out vertically, curve to horizontal, then curve
  back to vertical, so they never become diagonals however many lanes they cross; nodes no longer have a background-colored outline, and there's
  no white halo around the dot on row hover or selection. A history with a single line is drawn as a thin gray line with small dots, with HEAD as
  a thin accent-colored ring. Branch pills not on the main line use their lane's color.

- The editor area is steadier when switching files: the first time a file opens, the code no longer shifts 6 px right when the HEAD version
  finishes loading (files in a repository reserve the change-bar column from the start, untracked ones too); clicking files one by one in the
  Git view, the Diff no longer shows an empty frame first (like files, ones that load quickly are in place when they open); when a file opened
  with a single click (preview) is replaced and you click back to it, it returns to its previous scroll position and cursor (remembered only for
  this run), already there in the first frame.
- Folders dropped on the Dock icon (and `open -a`, or launching again from the command line) open in a new window (#58): an already open
  workspace or repository is brought to the front (a repository jumps to its section); if the frontmost window is an empty workspace it opens
  there; dropping several opens several windows. Dropping into a window still asks whether to add it to the current workspace.
- Branch entry points (#58): the branch name in a Git view section header can be clicked to open that repository's branch menu (without
  switching the current repository first or collapsing the section); the repository context menu gains a “Branch” submenu.
- The repository context menu is trimmed to 13 items: Refresh, Restart Terminal, Expand / Collapse, Move Up / Down, Remotes, Submodule,
  Show Ignored Files, Open Main Repository and Open on GitHub moved under “More”.
- Menus drawn by Grove (the file tree context menu, Git view section headers, the branch menus of the branch pill and section headers) got a new
  look: 13-pt text, 8-pt corner radius, a faint fill on hover, no checkmark column when no item is checkable, and fainter separators.
- Mouse-wheel scrolling in the file tree, Git view and search results (#58): one notch moves one line, larger system-accelerated notches move
  more, at most 6 lines at once, gliding over about 160 ms; several notches in a row join into one movement without stuttering, and reversing
  at the end turns around immediately; no glide with “Reduce motion”. The trackpad still tracks your fingers directly. The sticky stack moves
  in the same frame as the rows, so the top levels no longer jump when scrolling fast.
- Context menus drawn by Grove no longer cover the right-clicked row: they open at the pointer's x position below that row, and flip above
  the row near the bottom of the window (#58).
- Context menus drawn by Grove now cover editor tabs, Open Editors, stashes, history (commit rows, change rows, repository rows) and local
  history (#58): like the file tree, press the right button, drag onto an item and release to select it.
- Menus drawn by Grove now cover the context menus of worktrees, blame, terminal tabs and search results, the push button's context menu, the
  status bar's language / indentation / line ending / encoding menus, ⋯ Git actions, worktree actions, the git queue, and rebase action choices
  (#58).
  When there's no room below a button, its menu flips above the button instead of covering it. Replace, Dismiss and Search Only in This Folder
  in the search results menu work as before.
- Git view change rows, files in stashes and untracked folder rows, the history panel's title row, compare row and the commit card's “More”,
  the title bar's workspace button, the status bar's zoom, the terminal profiles under the bottom panel's “+”, the search editor's context
  line count, and the clone dialog's context menu also switched to menus drawn by Grove (#58).
- Search results shrinking (re-search, replace, undo replace) while their context menu is open no longer crashes; the menu closes (#58).
- After a menu drawn by Grove closes (by choosing, Esc or clicking outside), the keyboard goes back to where it was before the menu opened;
  converted context menus can still be opened with ⇧F10 / the menu key when you have keyboard focus, with the first item highlighted (#58).
- The editor's context menu, text fields' edit menu, and button / context menus not yet converted to Grove's menus are all drawn inside the
  window (`SetMenuPresentation(PopoverMenus)`, #58) instead of popping up system menus; if state changes while a menu is open, its items gray
  out and give the reason. The menu bar and Dock menu are unchanged.
- The file tree's sticky stack no longer disappears for no reason: scrolling past the selected row (with the selected row under the stack, or
  just scrolled off the top of the list) keeps the stack, which only makes way when the cursor has just moved to a covered row (↑, following the
  current file) and pins again as soon as you scroll; it also pins when the file tree is first drawn already scrolled to the middle, before the
  repository row has ever been drawn.
- Clicking file tree rows no longer flickers: the press state, one shade darker than selection, is gone; pressing shows the selection
  background directly, and releasing doesn't change it; clicking an already selected row leaves its background alone.
- The whole set of interface icons was replaced with Phosphor (MIT, added to the third-party list in the About window): thinner, rounder
  lines and solid folders; Undo and Refresh no longer look alike, and Pull and Push are arrows with a bar.
- The language letters on file icons were all replaced with monochrome language icons (24 languages), still in the old category colors;
  .jsx / .tsx are React. Go, C#, Objective-C, Vue, SQL and proto are drawn by hand; the rest come from Simple Icons.
- With split editors, the accent bar on top of the current group stops short of the card's rounded corners instead of cutting a slanted
  notch at the corners; the tab bar's top-left corner is clipped to the card's radius, so after scrolling, the tab against the left edge no
  longer pokes a white tip out of the card's corner.
- File tree folders are now hand-drawn solid folders, colored by folder name and carrying a purpose symbol, 26 kinds in all: `<>` for src, a
  checkmark for tests, lines of text for docs, a down arrow for build, a wrench for utils, a lock for auth, a cloud for deploy, and so on.
- File and folder context menus are trimmed: 13 items for files (plus the staging items when there are changes) and 14 for folders, in five
  groups: open and view, staging, Finder and paths, copy and paste, rename and Trash. Local history, Run, Compare, Add to .gitignore, Open
  with Default App, Open on GitHub, Collapse All Folders and folder history moved under “More”; file rows no longer have New.
- Destructive items in menus drawn by Grove (Move to Trash, Discard, Delete, Force Push, Abort, hard reset, Remove from List…) use the danger
  color, including the hover fill.
- Menu wording is unified: `Open` (no more `Open in Editor`), `View Diff`, `Search Here`; the group order of Git view change rows and of
  change rows in commits matches the file tree.
- Mouse-wheel scrolling in sidebar lists no longer gets stuck going up after hitting the bottom (when the first frame moved too little, the
  list pulled it back to the bottom and that notch was lost); when the list measures new rows and corrects its offset, the glide continues,
  and scrolling up no longer moves only a little per notch.
- Cleaner repository sections in the Git view:
  - The section header has only the repository name, branch, Pull and Push; the `+` is gone, and the change count shows only when collapsed.
  - Group titles read “Changes 13” and “Staged 3” instead of being told apart by icons; `↩ + −` appear only on pointer hover, and the context
    menu has the same actions. The “Unstaged” group is renamed “Changes”.
  - One box does it all for committing: normally a one-line input field that grows as you type, with a split button at its bottom right whose
    label says what will happen (“Commit 2 files”). Without a message there's no button, and the row of tools below is gone too.
    `▾` holds the new Commit and Push (regardless of the auto-push setting), plus Amend Last Commit and Undo Last Commit; the box's context
    menu has the same items. ⌘↩, ↑ and Esc are unchanged.
  - When nothing is staged, the button says “Commit all 13 files”: it stages everything at once (untracked files included) and then commits,
    and doesn't commit if staging fails; it used to say there were no staged changes.
- Git view change rows, files in stashes and files in commits are written differently: on the left the same language icon as the file tree,
  following the colored / outline setting; M / A / D are no longer color blocks but small letters at the end of the row, which make way for
  buttons on hover. When space runs out the path shrinks first, so the file name is no longer cut down to `index.…`.
- The commit box got a new texture: normally a translucent background with a faint border, solid only with keyboard focus; corner radius and
  padding are a bit larger, and the buttons inside follow suit.
- mygo upgraded to main (`6121009b`).

- Interface (#56): no more button shapes inside panels, and tidy tab bars.
  - The four icons at the top of the sidebar (Files / Search / Git / Outline) became a compact left-aligned group instead of filling the sidebar's
    width (the right panel's Current Repository | All Repositories still split it evenly).
  - The Git view section header's “Stage All” shows without hovering: it appears whenever there are changes to stage, and not otherwise.
  - “Amend Last Commit” below the commit box changed from a checkbox with text to an icon toggle (a pencil), placed left of “Undo Last
    Commit”, so the row is three icons: [toggle][undo] … [commit].
    On, it's the accent color; while committing it's grayed out and clicking doesn't toggle it; the tooltip is unchanged, and when on, the
    explanation is still the small line of text above.
  - Text buttons inside panels became icons (screen-reader names and tooltips unchanged, still reachable with Tab; grayed out when unavailable,
    with the reason in the tooltip): the conflict bar (Accept Ours / Accept Theirs / Accept Both / Accept All Ours / Accept All Theirs / Mark as
    Resolved / Diff Both Sides, ours in green and theirs in the accent color), the in-progress banner (Continue / Skip / Abort), the replace
    preview bar, the Diff line-selection bar, a hunk's floating buttons, search's Replace All / preview, the rebase wizard, and the terminal's
    exited bar. The worktree row's “Merge into main” lost its solid square background and “Review” its gray background.
    History's “Load N More” became a link style. Buttons in dialogs, Settings, About and empty-state pages are unchanged.
  - Editor and terminal tabs became flush, full-width tiles: the first tab touches the card's left edge, all tabs have the same height with no
    rounded corners, separated by a thin line on the right; the current tab has the card body's background, and others get a faint background
    on hover.
    Text is uniformly 12 / 500, and titles are at most about 200 pt, truncated with an ellipsis.
  - Terminal tabs scroll horizontally (like the editor, with a 2-pt thin bar at the bottom), the selected tab scrolls into view, and with few
    tabs “+” sits right after the last one; “Output” and “Problems” became compact icon-only tabs (followed by a count when there are entries),
    fixed at the end, with the vertical separators removed.

- Git view (#52): untracked files and unstaged changes merged into one “Unstaged” group, in the same order (tracked first, untracked after),
  with a count that's the sum of both.
  Each row is as before (letter, color, discard, stage, expanding untracked folders). The group header's + stages the group's changes and
  untracked files: with no conflicts that's `git add -A` (no paths passed, so even tens of thousands of files can't exceed the command-line
  length limit); with conflicts it stages these files by path, leaving the conflicted ones alone. Discard is still `git restore .`, which
  leaves untracked files alone, and it's hidden when the group is all untracked. The section header count's tooltip and the status bar also
  say just “Unstaged” (including untracked).
  The commit box moved above the changes (below the section header, banner and worktree group header), so with many files you don't have to
  scroll to the bottom of the section; “Amend Last Commit” scrolls the section header to the top.
  The commit button became an icon button that no longer says “Commit N files” (which overflowed the sidebar at its default width); the text
  moved into the tooltip and the screen-reader name, and it's still reachable with Tab.
  The worktree group no longer expands automatically because a worktree is waiting for you / running / mergeable; it lists them only when you
  open it (or jump there from the “Needs you” bar).
  The stash group header is also down to the arrow, icon and count (the tooltip and screen-reader name still say “Stash”).

- Git view (#54): worktrees and stashes became switches in Settings, both hidden by default. “Show worktrees in the Git panel” under Settings →
  Git controls the worktree group, the “Needs you” bar at the top and the section header's worktree count; when off, worktree status isn't
  computed and their folders aren't watched (turning it off stops existing watchers, turning it on reconnects them), and clean repositories
  with worktrees no longer expand automatically.
  “Show stashes in the Git panel” controls the stash group and the section header's stash count; when off, Stash and Pop Stash still work.
  When switched back on, each repository's worktree group keeps its expanded state (what's in the session isn't cleared).
  The commit button became a plain icon like the “Undo Last Commit” next to it (no background, a faint background only on hover), no longer a
  solid accent-colored square; when you can't commit it's grayed out and clicking doesn't commit, and the tooltip gives the reason (no commit
  message yet, nothing staged, already committing).

- File tree clicks (#50): repeatedly clicking the same folder expands / collapses it on every click (the second and third clicks within 500 ms
  used to be swallowed as a double-click, which looked like nothing happened); folder and repository rows ignore double-clicks, so a
  double-click just toggles twice, like VS Code and Zed, and double-clicking a file still pins it open. Holding for more than half a second
  before releasing no longer toggles / opens one extra time.
  Previewing a file by clicking no longer flickers: files that load quickly (within 40 ms) get their content in the same frame, so the editor
  area, outline and breadcrumbs don't show an empty frame first; slow files still load in the background, with “Loading…” after 150 ms.

- The file tree context menu is now drawn by Grove itself (#48, step two of #46): it opens at the pointer on right-button press, and pressing,
  dragging onto an item and releasing selects it (releasing right away without moving keeps the menu open). Items with submenus open after a
  0.2 s pause, and moving diagonally toward a submenu over other items doesn't close it (safety triangle); hovering a grayed-out item for 0.5 s
  shows a tooltip saying why, so labels no longer trail a string of parentheses. Clicking outside the menu only closes it, without the click
  landing on the row beneath; Esc, the window losing focus and scrolling the file tree all close it. Keyboard: ↑↓ skip separators and grayed
  items, → / ← open and close submenus, Return selects, and typing a letter jumps to the next item starting with it. It opens upward when
  there's no room below and leftward when there's no room on the right, and scrolls only when even the window can't fit it (the rule from #6
  is unchanged). Context menus elsewhere (tabs, Git view, history…) are still system menus, unchanged.
  - With keyboard focus in the file tree, ⇧F10 / the menu key still open the menu: it opens at the left of the cursor row, right below it,
    with the first item highlighted so ↑↓ and Return work immediately; closing it without choosing returns the keyboard to the file tree.
  - Right-clicking (or ⌃-clicking) elsewhere in the file tree while the menu is open closes it and opens a new one at the pointer on that row
    (or blank space), like system menus and VS Code; right-clicking a row outside a multi-selection still only outlines it without clearing
    the selection. Left clicks and other buttons outside only close the menu and are swallowed.
  - In the dark theme the highlighted item is a darker solid accent color with white text (at least 4.5:1), no longer a light-blue background.

- File tree mouse feel (#46): an unselected row is selected on the frame it's pressed, drawn with a “pressed” background (one shade darker than
  hover), and the file opens / folder expands only on release; pressing and dragging over several rows selects them without opening anything
  on release. Right-clicking an unselected row no longer clears an existing multi-selection: the menu applies only to it, and the row gets an
  accent-colored outline that goes away when the menu closes. Row tooltips now appear after a 0.5 s pause, and once one has shown, moving
  between rows switches straight to the new row (warm start); they hide on press and right-click. Folder arrows no longer turn the cursor into
  a hand. The context menu is still mygo's `PopoverMenu` (it already opens on press, highlights on hover, handles the keyboard, closes on Esc
  or a click outside, and opens upward / leftward when it doesn't fit); press-drag-release to select, submenu delays and the safety triangle,
  hovering grayed items to see why, and clicks outside closing it without landing beneath are things it can't do, left for the next step of
  drawing our own menus.

- The bottom panel can be maximized (#44): ⇧⌘J, the button at the far right of the bottom panel's title row, or double-clicking blank space in
  the title row makes the bottom panel (Terminal / Output / Problems) take over the editor area's space, and doing it again restores the
  previous height (with the terminal on the right, it fills the space between the sidebar and the right panel). It isn't saved in
  state.json; it restores automatically when you close the bottom panel, open or switch to an editor tab, or enter Zen Mode; with the bottom
  panel closed, ⇧⌘J opens it maximized directly.

- In plain folders (not Git repositories) the file tree lists dot-folders (`.venv`, `.pytest_cache`, `.ruff_cache`…) and `node_modules`
  (#42): grayed out and collapsed by default like ignored folders in Git repositories, reading one level when expanded; they aren't walked,
  so a `.venv` with tens of thousands of files doesn't slow down opening, and ⌘P and full-text search skip them too.
  They're unaffected by “Show Ignored Files”, and “Hidden files” can still hide them; `.git` and `.DS_Store` are still not listed.

- Git view redesign: a worktree is an agent's workstation (#35). Each worktree gets one row with a single status symbol: waiting for you (amber
  dot), running (spinner), Ready to merge (green check), Has changes (folder plus change count), idle (hollow circle), No agent, Merged (merge
  icon, translucent; “prunable” is folded in). The group is sorted in that order, with the main worktree first.
  Branch, path and main / open / locked go into the tooltip or small icons. Hovering shows Terminal / Review / Remove Worktree buttons. Clicking
  a row (or Return) expands it: a summary (commit count, file count, +added −deleted), Review and “Merge into main…” (asks first, then uses the
  existing merge), the files `main...branch` adds (click to open the Diff), and the agent's terminal.
  When a worktree is waiting for you, running or ready to merge, the group is expanded by default, and a collapsed group header shows only the
  level that needs you most. A “Needs you” bar at the top of the sidebar lists worktrees in every repository that are waiting for you or ready to
  merge, and previous / next jump between them. Repository section headers: a green checkmark in a circle when clean, a change-count badge
  when there are changes, ↓ / ↑ in gray, and Pull / Push as 24-pt square icon buttons; the “no uncommitted changes” row is gone. The Unstaged /
  Staged group headers, the worktree group header and the Files / Search / Git / Outline switcher at the top of the sidebar keep only their
  icons (screen-reader names and tooltips unchanged).
- Grayed-out Git actions say why (#32): Fetch, Pull, Push, Force Push, Sync, Stage / Unstage All, Discard, Stash / Pop Stash, merge / rebase onto
  a branch, switch / rename / delete branch, Push Tag, remove worktree, undo commit, cherry-pick / revert / reset. Native menus put the reason in
  parentheses after the label (“Push (in sync with origin)”, “Remove Worktree (the main worktree can't be removed)”, “Merge into Current Branch
  › feature (already merged)”), title bar and Git view buttons put it in the tooltip, and the Command Palette shows it after the grayed-out
  command; clicking an unavailable Git action from the menu bar also shows the reason. All reasons are computed in one place,
  `internal/app/gitwhy.go`, in “most fundamental first” order, and only one is reported.
  The check runs again on click: if state changed while the menu was open (a watcher refresh, another agent just pushed), the action doesn't run
  and the reason is shown.
  Behavior changes: Push is grayed out when in sync with, only behind, or diverged from upstream (use Force Push when diverged); Fetch is
  grayed out with no remote; Pull, Sync and Stash are grayed out during a merge / rebase in progress; “Merge into Current Branch / Rebase
  Current Branch onto” are grayed out when there are conflicts; in the “More Git actions” menu, the item is called “Push and Set Upstream” when
  there's no upstream.
- Agent status in the terminal (#33): when claude, codex, gemini, aider or opencode is running in the foreground of a terminal (more can be added
  in Settings → Terminal → “Agent commands”), Grove works out “waiting for you”, “running” or “idle” per pane and rolls it up per worktree.
  When the program rings the bell (BEL) or posts a notification (OSC 9 / OSC 777) while you aren't looking at that terminal, it's waiting for you,
  and an amber dot appears after the terminal tab's icon, disappearing when you switch to that terminal; output in the last 10 seconds means
  running, shown as a slowly spinning gray circle on the tab; idle isn't marked.
  Everything is computed locally, looking only at Grove's own terminals (the foreground process is read with ps every 2 seconds), without
  reading the agent's logs or hooking into its APIs; terminals running in the background (termd) are recognized too. Showing it in the Git
  view comes later.
- Right panel history redesign (#34): the header row is the repository name and branch, with icon toggles on the right (search, All branches,
  Agent commits only, All Repositories) and close; the “Current Repository | All Repositories” segmented switch, the always-visible search
  field and “N commits” are gone. The search field expands only when you click the magnifier; Esc clears it first, then collapses it. The
  commit graph toggle moved to the header's context menu.
  One row per commit (30 high), with the agent mark, branches / tags and time on the right (`HH:MM`, replaced by the short hash on hover);
  sections by date (Today, Yesterday, November 3).
  The current branch uses the accent color; remote branches are just a cloud icon. “Uncommitted changes” is an orange pencil plus the change
  count. An expanded commit is a card: the body (at most two lines), the short hash (click to copy the full hash), author, agent, and Compare
  with HEAD / Open on the web / More (full hash, email, exact time, parent commits and commit actions), followed by the changed files. The
  commit graph's lane colors are softer and avoid red, lines are 1.8 wide, and nodes have a ring of background color; “uncommitted” is an
  orange dashed circle.
  “All Repositories” no longer draws the commit graph; each row has a repository dot on the left and the repository name in gray on the right.
- History: commits whose message has a `Co-Authored-By:` trailer from a coding agent (Claude, Codex, Copilot, Gemini, Cursor…) carry a
  four-pointed star; the header's “Agent commits only” keeps just those commits, combined with search and All branches (`git.AgentOf`).
- Git view: inline buttons on changed-file rows (#31). When the pointer moves over a row (or it's selected while the list has keyboard focus), a
  row of small buttons appears on the right, in VS Code's order: Open File · Discard Changes · Stage for unstaged files, Open File · Delete File
  · Stage for untracked files, Open File · Unstage for staged files, and Delete · Stage for whole untracked folders.
  Discard and delete still ask first. When the row under the pointer is part of a multi-selection, the buttons act on the whole selection (the
  tooltip gives the count). Clicking a button doesn't change the selection or open the Diff; long file names are truncated with an ellipsis
  first, the buttons hug the right edge, and the row height doesn't jump.
  The “Unstaged” group header gains “Discard All Unstaged Changes…” to the left of +.
- Git view keyboard: with the list focused, Space stages / unstages the selected changes and ⌘⌫ discards (asking first), acting on all of them
  when several are selected; both are in the Command Palette and the shortcut settings (a new “Git Sidebar” group).
- Encoding detection: when judging EUC-KR, the share of common syllables counts distinct syllables, so short GB18030 Chinese text with the
  same character repeated a few times is no longer taken for Korean.
- Git view: after staging / unstaging / discarding the selected row (via the context menu, inline buttons or keyboard), the selection stays on
  what was the next row instead of being lost.

- Git view: each repository's section header gains Pull and Push buttons on the right that act only on that repository, with the ahead (↑n) /
  behind (↓n) commit counts next to them (previously after the branch name).
  Tooltips match the same buttons in the title bar: with no upstream, Pull is grayed out and Push becomes “Push and Set Upstream”; while
  pulling / pushing, the button spins and can't be clicked again (the title bar's too).
  The push button's context menu has Force Push and Sync.
- Larger sidebar text (#5): body text in the file tree, Git view, Search, Outline and Open Editors goes from 12.5–13 pt to 14 pt, and secondary
  information such as branches, counts, folders and group titles from 10.5–11 pt to 12 pt; file tree rows go from 22 to 24 high, and the Git
  view's repository section headers, group titles, stash rows and worktree block headers are each 2 higher.
- Editor: when moving the cursor with the keyboard or typing scrolls the view, 5 lines are kept above and below the cursor (one fifth of the
  view height when the view is short), at the end of the file too, so the cursor no longer hugs the bottom edge of the editor area. Mouse
  clicks, the scroll wheel and dragging the scroll bar are unaffected.
- File tree: right-clicking low in the window no longer gives a folded-up menu that needs a click to see in full. The file tree's context menus
  (files, folders, repositories, blank space, pinned rows) became menus drawn inside the window that open upward when there's no room below
  and scroll only when even the window can't fit them (#6).
- Editor: typing in a large file no longer recomputes the whole document on every keystroke (#11). The sticky-scroll outline used to wait for
  you to stop typing before reparsing only for files over 256 KB; now files whose last parse took over 1 ms do the same (the old outline is
  used while typing, and it reparses after 0.5 s of quiet). The gutter's change hunks (used by the card that shows the original text) are
  always computed incrementally from the same comparison, re-diffing only the lines around the edit instead of diffing the whole file against
  HEAD on every key. Small files of a few hundred lines are still recomputed every time.
- Editor: for large files with unsaved edits, mouse movement, scrolling and cursor blinking no longer copy the whole text twice per frame to
  compare it (the tab's unsaved dot and the status bar both ask “is it modified?”), so scrolling and typing in large files have fewer
  occasional GC hitches. Undoing back to the on-disk content still clears the dot (#12).
- Tabs: tabs with unsaved changes (including the current tab) show a dot on the right, which turns into × only when the pointer is over the
  tab; clicking it still closes the tab and asks whether to save. Previously the current tab always showed ×, so you couldn't tell the file you
  were editing was unsaved (#17).
- File tree: the pinned repository / folder levels used to have a hard 1-px line underneath, which made the half-covered row below look like a
  drawing bug; it's now a soft shadow like the editor's sticky scroll (tuned separately for light and dark), so it reads as the row scrolling
  under the stack (#18).
- File tree: the currently open file's name is no longer bold and is distinguished only by the selection background; the ellipsis in long
  names no longer jumps around when files are opened / switched away from (#15).
- File tree noise reduction (#20):
  - A row's tooltip (“5.0 KB · just now · no changes”) appears only after resting on the row for a full second (previously 0.6 s), below the row
    instead of covering the row above; moving between rows restarts the wait for each new row, so the next tooltip doesn't pop up the moment
    one disappears. Clicking the row hides its tooltip, and it doesn't come back until the pointer leaves. When the name is truncated with an
    ellipsis, the tooltip's first line is the full name. Tooltips elsewhere are unchanged.
  - Colored type icons in the file tree and Open Editors lost their background blocks and are softer (closer to the secondary text color), and
    programming-language letters are no longer bold; colors and shapes still follow the type. Icons in tabs, Quick Open, breadcrumbs and
    elsewhere are unchanged.
- Editor (#21): inside selected text, the space dots and tab arrows are much fainter (about like indent guides), no longer louder than the text.
  When the cursor rests on a word (with no selection) for about 250 ms, other occurrences of the same word in the file get a light background
  (whole word, case-sensitive); not shown while typing, and in very large files only the visible lines are marked.
- Editor tab switching shortcuts (#19): ⇧⌘[ / ⇧⌘] and ⌥⌘← / ⌥⌘→ switch to the previous / next tab in the current editor group, wrapping at the
  ends; with the keyboard in the terminal they still switch terminal tabs (the terminal now also accepts ⌥⌘← / ⌥⌘→). ⌃Tab switches to the
  previously used tab (pressing repeatedly toggles between two), and ⌃⇧Tab to the least recently used. All are in the “View” menu, the Command
  Palette and the shortcut settings.
- Editor: clicking a file shows the text first instead of waiting for git to read the HEAD version (used only for the gutter's change markers,
  Peek and “compare with HEAD”); that version is read in the background and filled in afterwards, and on rereads the old markers are kept so
  nothing flickers. History version tabs do the same, with the parent commit's version filled in afterwards. “Loading…” appears only when a read
  hasn't finished after about 150 ms, so fast reads (the vast majority) no longer flash a spinner, and preview tabs no longer flash blank when
  switching files (#22).
- The file tree and sidebar lists (with the default faint selection) now distinguish three row backgrounds (#16): with keyboard focus in the
  list, the selected row has a faint accent background plus a bar on the left (active selection, with a slightly stronger accent than before);
  with focus in the editor or elsewhere it turns neutral gray with no bar and unchanged text color (inactive selection, as in VS Code); hover is
  fainter than inactive selection, and in the dark theme it no longer looks almost the same as selection. The Command Palette's list always
  draws the active selection. Unchanged when the faint background is turned off in Settings (solid selection block).

## v0.1.0 — 2026-11-02

First public release.

- After opening a `.code-workspace` or folder, all repositories are shown at once: one root per repository in the file tree, one section per
  repository in the Git view. You can multi-select and drag across repositories, and undo the last file operation.
- Editor: multiple tabs, drag to an edge to split, and the same file can be open in two groups. Outline, sticky scroll, snippets, Markdown
  preview (tables, with images inside tables too; Mermaid, math), and image and hex viewing. Recognizes encodings such as GB18030, Big5 and
  Shift-JIS.
- Git: stage by hunk or by line, resolve conflicts with a three-way merge, and view the commit graph for one repository or all of them combined.
  Merge, rebase (including interactive), cherry-pick, stash, tags, worktrees and submodules can all be done in the interface. Refreshing
  status uses only read-only commands, with `GIT_OPTIONAL_LOCKS=0`.
- Terminal: based on Ghostty's libghostty-vt, several per repository, with the layout and recent output saved when the window closes.
- Search and replace across repositories, ⌘P to find files, ⇧⌘P for the Command Palette.
- Formatting (gofmt, prettier, etc.) and linting (go vet, eslint, etc.) can run on save, with problems collected in the “Problems” panel.
- Local history: a copy is kept on every save, so mistaken edits and deletions can be recovered.
- Multiple windows, single instance; `open -a Grove <path>` opens in the already running Grove.
- Chinese and English interface, light and dark themes, customizable shortcuts.
- Based on mygo v0.7.4.
