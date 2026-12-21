# Terminal

[← Architecture overview](../architecture.md)

Terminal tabs and splits, tasks, agent status, saving scrollback, and the termd background process.

## Tabs and splits

The model and operations live in `app/terminals.go`; the bottom panel UI is in `ui/bottom.go`.

- Each repository has its own row of terminal tabs (`TermTab`), and the bottom panel shows the current repository's row
  (`TermMod.TermRepo`). In an empty workspace the terminal opens in the home folder `~` and isn't recorded in the
  session.
- Each tab is a single pane or several split panes (the `TermNode` split tree: a leaf is a pane, otherwise it splits into two
  halves left / right or top / bottom), at most `MaxPanes` 8 panes (session validation uses `workspace.MaxTermPanes`, also 8). Each
  pane (`TermPane`) runs one shell.
- Shells start on demand: only when first needed for display (the bottom panel is open, its repository is current, and
  it is the current tab), via `EnsurePane`, called when `termView.pane` builds that pane. Switching to another repository and
  back keeps the same shell.
- Recorded in the session: tab names, order, splits, each pane's shell folder (as reported by OSC 7), and the terminal profile used.

The bottom panel UI (`ui/bottom.go`): `bottomBar` builds the tab strip (`termTab`, renamable, with a context menu) and
the Output and Problems pages (the Output list follows its end, `List.FollowEnd`: new entries scroll in until the user
scrolls up); `termView` builds panes and drag handles following the split tree, and its `pane` one pane
(dragging file tree rows into it pastes their quoted absolute paths); `termFind` is the find bar; `exitedBar` is the bar
shown when the shell has exited / the connection to termd is lost; `newTermButton` is the "+", and right-clicking or
⌥-clicking it creates a terminal from a profile. When the panel is narrower than `bottomNarrow` (360 pt; a right-docked
terminal can be dragged down to `TermMinW` 240), the header's pane actions (find, split right / down, close pane,
restart) move into one "Terminal actions" button's menu (`paneTools`) and the Exited / Failed chip is left out (the pane
shows its own bar), so Maximize and Close bottom panel always fit.

Right-clicking a pane opens mygo's terminal menu (Copy, Paste, Select All, Clear Terminal); `Options.ContextMenu` appends
Grove's items for that pane (`TermMod.paneMenu` in `app/terminals.go`): find, split right / down, open output as a tab,
copy all output and close pane. They name the commands of the same id (`Find(id).Label()`, with their keys) but act on the
pane that was clicked, not the one with the keyboard; the header's buttons and the menu bar act on the focused pane. An
item that runs after the pane was restarted or closed (`p.gen`) does nothing.

### Process ids, foreground commands and folders

Whether a program is running in a terminal (whether to ask before closing a tab or window) is all handled in `app/termjobs.go`:

- Claiming process ids: mygo's terminal doesn't expose process ids, so `pollPids` / `claimPids` pick the app's child processes that
  have a terminal (tty) (`ps -A -o pid=,ppid=,tty=`) and assign them, in ascending pid order, to panes queued in the order they
  were started. A pane whose shell exits before it is claimed (a broken rc, a command that ends at once) leaves the queue, and
  a pid whose process is gone by the time the list is applied (`pidAlive`) isn't handed out; otherwise the dead pane would take
  the next shell's pid and every later pane the previous one's. The queue is shared by all windows (`procState.claim.wait`,
  `queuePid`): every window's shells are children of the same process, so with a queue per window one window would take the
  shell another window started at the same moment. Whichever window polls hands out pids to every window's panes (all on the
  main thread) and tells the owning window to update its agent table.
- Foreground commands: `ps -o pid,pgid,tpgid,ucomm,args` gets the process group, the terminal's foreground process group, the
  executable name and the command line in one go. Asking about one pane before closing it (`TermPane.Job()`) uses two `ps -p` calls;
  polling for agents uses one or two for all panes together (`foregroundJobs`).
  Remove from List on a repository asks the same question for all its terminals at once (`repoJobs`), next to the git
  commands still running or queued in it.
- Names are always computed by `jobName`: when the foreground process is an interpreter (node, bun, deno, python, python3, ruby), the
  script name is used (or argv[0] for processes that renamed themselves); when the path contains spaces, argv[0] gets cut off, so
  ucomm is used.
- Folders: local zsh panes start with mygo's shell integration (`Options.ShellIntegration` in `startLocal`), which reports
  the folder via OSC 7 at every prompt and `cd` and lets zsh redraw its prompt after a resize. Other local shells report
  OSC 7 only if their own configuration does. termd starts its shells itself, without it: mirror frames carry no OSC 7,
  so a termd pane's folder is what termd's terminal heard (`TermPane.rdir`, read by `shellDir()`).
- When a folder hasn't been reported via OSC 7, `lsof` is used to look up the cwd (`procCwd`). Before closing a window or switching
  workspaces (`NoteTermDirs`, on the main thread) one `lsof` reads every such pane at once (`procCwds`), so the time doesn't grow
  with the number of terminals.
- Whether a session in termd is busy is checked by termd itself with `TIOCGPGRP` (some sessions aren't in any window, and the app
  doesn't know their process ids).

### Keys and settings

- Terminal commands go through the registry: those in the Terminal context (split ⌘D / ⇧⌘D, find ⌘F, clear ⌘K, close pane ⌘W, ...)
  and the global New Terminal ⌃⇧`; all other keys go to the terminal (`Options.OnKey` → `termKey`).
- The settings include "Use ⌥ as Meta key", "Copy on select", "Cursor blink", and colors (follow appearance, light / dark, or a
  Ghostty theme name).
- Terminal profiles (`TermProfiles`, at most `workspace.MaxTermProfiles` 10) are a shell plus arguments (each at most 4096
  bytes, so `sh -c` with a script fits); when the first pane uses a profile, the tab is named after it (`TermLabel(r, t)`).
  `Settings.Profiles` lists the usable ones; rows that aren't usable yet stay in the table (see [state.md](state.md)).

### ⌘-click

⌘-clicking in the terminal (`OpenLink` in `app/links.go`):

- File paths (absolute, `~/`, relative to the terminal's current folder, and `file://` too) open in the editor, jumping to
  `:line[:col]` if present;
- folders inside a repository are revealed in the file tree;
- other URLs go to the system browser.

The folder reported by the shell may have symlinks resolved (`/var` → `/private/var`); when they don't match, both sides are
resolved (links, and case on a case-insensitive volume: `files.RealPath`) before comparing (`linkRepo`).

### Opening in the editor area

Terminal tabs can also be opened in the editor area (`app/termeditor.go`, ⌃⇧⌘`; the bottom panel tab's context menu can move them
there too): a `TermTab` is either in the bottom panel (`TermsOf(r).Tabs`) or in the editor area (`TermsOf(r).Ed`, matching a `docs.Term`
tab). Moving it doesn't restart the shell, only changes where it's shown; it's drawn the same way as in the bottom panel
(`ui.termNode`).

The Terminal menu's commands act on the pane with the keyboard (`TermMod.ActivePane`), and on that pane's own repository,
which need not be the current one: the editor area's terminal while the keyboard is in it, otherwise the current tab of
the bottom panel. Opening the Command Palette takes the keyboard away, so it first notes that the keyboard was in an
editor-area terminal (`lendKeys`); a command chosen there still acts on that pane.

### Opening terminal output in a tab

The terminal has no keyboard selection, hence "Open Terminal Output in a Tab" (⇧⌘C, `app/termtext.go`): it opens a pane's screen and
scrollback as a read-only tab, where you can select, search and copy in the editor. The content is a snapshot taken when it was
opened and can be refreshed from a banner (`RefreshTermText`). The same file also has "Copy All Output".

## Tasks

`internal/tasks` recognizes tasks at repository roots; it only reads files and never runs anything:

- package.json scripts (the lock file decides which package manager to use; names starting with `-` are left out, since the
  package manager would read them as its own options), Makefile / justfile targets, and common commands for
  Cargo.toml / go.mod;
- at most 200 (`tasks.Max`); `Stamp` decides whether to rescan based on the names, sizes and modification times of those files.
  Each file stops being collected at 200 too, so a generated Makefile with tens of thousands of targets costs what a
  small one does: collecting them all and cutting afterwards left the dropped ones alive behind the slice that was kept.

Running happens in `app/tasks.go`:

- ⇧⌘B (`task.run`) or `!` in the palette picks one (tasks from all repositories are fuzzy-matched together); the context menu on
  package.json and similar files in the file tree can run them too.
- `RunTask` runs it in that repository: it reuses a terminal tab named after the task with no foreground command running and
  whose shell is still at the repository root (a tab where you `cd`'d elsewhere is left alone, so the task never runs in another
  directory), or else opens a new one named after the task; then it switches to that repository, opens the bottom panel and gives
  it the keyboard.
- Recently run tasks are recorded in `TaskHistory` (at most `workspace.MaxTaskHistory` 20) and listed first in the palette.

## Agent status

When an agent such as claude or codex is running in a terminal, its status is computed per pane and then aggregated per worktree
(`app/agents.go`). It's all computed locally and only looks at Grove's own terminals; it doesn't read agent logs or talk to their
APIs.

### Three states

- Waiting for you (`AgentWaiting`): while you weren't looking at the pane, the terminal rang the bell (BEL) or requested a
  notification (OSC 9 / OSC 777), or an agent worked for a while and then stopped. Looking at it (`paneLooked`) means the
  window is in front (`inFront`) and the keyboard is in that pane; the focus inside a window stays put when you switch to
  another app, so the focus alone isn't enough.
  - The bell alone isn't enough either: Claude Code's `preferredNotifChannel` defaults to `auto`, which only notifies in
    terminals it knows by `TERM_PROGRAM` (iTerm2, kitty, Ghostty, and Terminal.app with its bell off). In Grove it stays silent.
  - "Worked for a while" is at least 3 seconds of output (`agentWorked`) since you last looked (`lookAt`) or since it last
    started waiting; then 10 seconds without output (`agentQuiet`). A TUI drawing its first screen, or redrawing when it loses
    focus, takes a moment and doesn't count, and neither does the echo of what you typed before leaving.
  - Recorded in `TermPane.waitAt` (`TermMod.wait`), and cleared when the user switches into that pane (`FocusPane`, `GoToPane`).
    An agent that stopped and then went back to work by itself counts as running again. A pane whose shell has exited never
    counts as waiting (nobody is left to answer).
  - Sequences are recognized via the mygo terminal's `OnBell` / `OnNotify` (a BEL used as the terminator in OSC 0/2/7/52 doesn't
    count).
  - termd sessions hook these two callbacks on the headless terminal and send `frameBell` to the window (recorded when no window is
    attached, with one frame sent on attach); on the window side it's `Conn.OnBell`. The frame carries the notification's text,
    at most 4 KB. It is empty for a plain bell and from a termd started by an older Grove.
- Running / idle (`AgentRunning` / `AgentIdle`): the foreground command is on the agent list (`DefaultAgents`: claude, codex,
  gemini, aider, opencode, plus the "Agent commands" setting `AgentNames`); output within the last 10 seconds (`agentQuiet`) counts
  as running, otherwise idle.

### Background polling

- Foreground commands are read by a background goroutine (`agentPoller`) every 2 seconds (`agentPoll`) for all open
  panes at once (`foregroundJobs` in `termjobs_unix.go`): one `ps -p` with the shells, and a second one with the foreground
  processes when some shell isn't at its prompt.
- Its pane table is replaced on the main thread (`syncAgents`) whenever a pane's pid is claimed, a termd pane attaches, the
  foreground command changes, a pane is closed or its shell exits; once no open pane is left it stops, so closed terminals aren't
  polled or held.
- If the foreground commands and running / idle states are the same as last round, it doesn't return to the main thread,
  to avoid an extra beat every 2 seconds while idle.
- Output time: termd panes record it on every screen frame received (`Conn.OnOutput`, atomic); local panes have no output callback,
  so when the foreground process is an agent, a fingerprint of the screen text is checked for changes.

### Terminal → worktree

- Which worktree the pane's current folder (`TermPane.workDir`: OSC 7, or the last lsof reading if absent) falls in
  (`git.Under` / `SamePath`; a folder inside a worktree nested within another counts toward the nested one).
- `WtAgent(r, w)` takes the pane that most needs you (waiting for you > running > idle), along with when it started running /
  waiting and which terminal it is.
- `GoToPane` switches to that pane (for the bottom panel: open the bottom panel, switch repository and tab; for the editor area:
  switch to that tab).

### System notification

`app/agentnotify.go`. When a pane starts waiting and its window isn't in front, `TermMod.notify` sends one notification; the
setting `noAgentNotify` turns it off.

- Title: the agent's command ("claude is waiting for you"; "A terminal is waiting for you" if the foreground command isn't an
  agent). Subtitle: the repository, plus the folder of the linked worktree. Body: the text the program sent with OSC 9 / 777,
  else the terminal's title without its leading status symbol (Claude Code puts the task there), else the tab's name.
- One per wait: the ID is per pane, so the next one replaces it, and it is only sent again after the agent worked and stopped
  again. Switching into the pane, closing it or its shell exiting withdraws it (`unnotify`).
- A click (`openWaiting`) raises the window and goes through `GoToPane`.
- Sending goes through `Process.Notify` in the background, because the first one blocks until the user answers macOS's
  permission prompt. If the system reports that notifications aren't allowed, the status bar says once where to allow them
  (right after the user declines, macOS may not report it). Tests replace `Notify` / `Unnotify`; `Process.Offline` makes them do
  nothing.

### UI

After the title of a terminal tab (bottom panel and editor area), waiting for you is written as "Needs you" in an amber block and
running as "Running" in gray (`agentMark` / `agentWord` in `ui/agents.go`); idle and no agent write nothing. Worktree rows in the Git
sidebar use the same words (`wtWord` in `ui/wtrows.go`). Nothing turns: agents run for hours, and an animation that never ends draws a
frame on every refresh of the display and keeps mygo's frame memory from being released (`TestAgentMarkStill`).

## Saving scrollback

`app/termhist.go`. Without the background process, shells end when the window closes; so that the previous output can still be
seen after reopening:

- Before closing a window, quitting or switching workspaces, every started pane running in the app process writes its scrollback
  (`Terminal.History`, as VT sequences) to `<state folder>/termhist/<workspace hash>/<milliseconds>-<pane ID>.vt`, and the file name
  is saved in the session in the corresponding split's `hist` (`workspace.TermSplit.Hist`). There are no periodic writes; while a
  full-screen program is open (`History` is empty), the previously written file is kept.
- The next time the pane starts (`takeHist`), the content is first fed into the new terminal, preceded by a faint separator line;
  the file is deleted after it is read. When the pane starts in termd (the setting was turned on since) and a new session is
  opened, the content goes with the request (`NewReq.Feed`) and termd feeds it into the session's terminal before the shell
  starts, so it's in the session's scrollback; reattaching to an existing session drops it (the session has its own). If the
  terminal couldn't be created, the content is kept for the next start.
- Each pane keeps at most `Process.TermHistCap` 256 KB (cut at a line start, keeping the end), and the whole folder is capped at
  `Process.TermHistMax` 20 MB, with the oldest files deleted beyond that; files not referenced by any session are cleaned up by
  `gcTermHist`.
- Panes in termd don't write: their sessions are still around.

## termd

When "Keep terminals running after the window closes" (`TermDaemon`) is turned on in the settings, the shells of newly created
panes run in the terminal background process termd, and terminals in the window are just mirrors. The package is `internal/termd`
(`server.go`, `session.go`, `client.go`, `proto.go`, `spawn.go`, `pty_unix.go`); the app side is in `app/termd.go`.

- Process: it's Grove itself with the `termd` argument (`Grove termd <sock> <log>`), branched off on the first line of `main`,
  without starting `mygo.App`. `termd.Spawn` starts it with `Setsid` and waits until it can connect.
- Socket: `termd.sock` in the state folder, mode 0600; termd also refuses a process of another user (`internal/peer`). There is no other authentication. When the path is
  too long (macOS's `sun_path` is only 104 bytes), `grove-termd-<first 6 bytes of sha1>.sock` in a private folder is used instead
  (`SockPath`): a verified 0700 `$XDG_RUNTIME_DIR`, else `$TMPDIR/grove-<uid>` (0700, ours), else `grove-sock` in the user's
  cache folder when that one is taken. The choice is deterministic, so every call for the same state folder finds the same termd,
  and it never falls back to the shared temp directory itself.
  If two are started at once, a flock on `<sock>.lock` keeps only one. There is one termd per state folder, so `WORKBENCH_STATE`
  instances have their own.
- Session: one pty (the home-grown `pty_unix.go`, using `/dev/ptmx` + `ioctl`), one shell and one headless `terminal.Terminal`.
  Shell output feeds the headless terminal, and the terminal in the window receives mirror frames through `terminal.Options.Conn`
  (`ResizeByConn`: the screen size follows the termd side), keeping screen and scrollback in sync.
- Input: frames from the window are queued per session (`inq`, 256 frames) and written to the pty by the session's own
  `inputLoop`, so a shell that stops reading (raw mode, a paused program) can't block the connection's reader and with it
  Kill / Detach / Resize; when the queue is full, input is dropped and logged. On the client side `Conn` sends through a
  queue too (`out`, 512 frames) drained by a writer goroutine with a 10 s write deadline per frame; a full queue returns
  `ErrSendBusy`, and Kill / Detach / Close are queued as the last frame (Close flushes what's queued first). When the
  stream from termd ends (termd stopped or crashed, or `frameGone`), `Read` closes the connection itself, so a pane that
  stays on screen after termd went away doesn't keep the socket and the writer goroutine.
- Long scrollbacks: attaching answers `Hello` before drawing the first frame, which carries the whole scrollback (seconds for
  tens of MB) and so must not count against the client's 5 s wait. A window that hasn't read what was sent yet isn't
  disconnected: past `clientMaxBytes` (32 MB) of unread frames the session stops drawing for it (`behind`) and later sends
  one frame with everything that changed. Only a write that makes no progress for 5 s ends the connection. A write
  that fails because the window has already closed its end doesn't: termd stops writing and keeps reading until the
  stream ends, so a `frameKill` the window wrote just before closing still closes the session (a pane closed while its
  scrollback is still being sent).
- A session allows only one connection at a time: a new connection replaces the old one, which receives `frameGone "kicked"`, and
  that window's pane shows "This terminal was attached in another window" and forgets the session id, so closing the pane
  leaves the session to its new window. The window reads that frame even if a write of its own fails first
  (`Conn.writer`): a failed write to a connection termd has closed stops the writing, and the reader ends the
  connection when it gets to the end (`Conn.drain` ends it after `sendTimeout` if it never does). Only a write that
  timed out, to a termd that doesn't read, disconnects at once.
- Sizes from the socket are capped at 4096 × 2048 cells (`maxCols`, `maxRows`) when a session is opened, attached or
  resized; the window learns the real size from `hello` and `resized`.
- Detaching and closing: closing a window, ⌘Q and switching workspaces detach; the session stays in termd and its sid is recorded
  in the Grove session, so reopening the same workspace reattaches (if the session is gone, a new one is opened with a notice).
  A pane attaches when it is first shown, except where an agent is running: `rejoinAgents` asks a termd that is already up
  (it never starts one) for the sessions this workspace remembers and attaches those with an agent in the foreground right
  after the workspace opens, unless another window has them. Until then nothing would show that they exist. `Info.AwayFrom` /
  `AwayTo` are the first and last output since the last window left; an agent that worked at least `agentWorked` in that time
  and has been quiet for `agentQuiet` starts out as waiting for you, counted from its last output. A termd started by an
  older Grove doesn't send them, and such an agent shows as idle.
  Closing a pane or tab, removing a repository and restarting close the session (the shell receives SIGHUP).
  A new session whose `Hello` could not be written to the connection that asked for it (the client gave up after its 5 s
  wait, or the app exited mid-dial) is closed at once: the sid only travels in that frame, so nobody could attach to it,
  and a termd that still has a session never exits on idle.
  If termd is running but attaching fails or times out (a machine under heavy load), the session isn't taken for gone
  (`dialResult.mute`): the pane says so, keeps its sid and starts no other shell, and Restart Terminal attaches again.
  A pane whose connection to termd broke while the session may still be running keeps its sid (`savedSid`) and closes the session
  over a new connection (`killLoose`).
- Bell: when a session's headless terminal rings the bell or requests a notification, it sends `frameBell` (mirror frames don't
  carry it); see [Agent status](#agent-status) above.
- Exiting: sessions whose shell has exited and that have no attached window are removed after `Linger` (`DefaultLinger`, 10
  seconds); with no sessions and no connections for 60 seconds (`DefaultIdle`), termd exits on its own and deletes the socket.
  SIGTERM / SIGINT hang up all shells and then exit.
- The terminal page of the settings window shows whether termd is running and how many sessions it has (`TermdStatus`, rechecked in
  the background if not checked for 2 seconds), and can stop it (`StopTermDaemon`; in the menu it's "Stop Terminal Background
  Process…"; asking termd for its sessions runs in the background, so a termd that doesn't answer can't freeze the window): it asks first, then hangs up every shell in termd; open panes show as exited, and termd exits on its own once it has
  no sessions and no connections.
- Turning the setting off affects only newly opened panes.
