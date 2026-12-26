package app

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/lemoeade/grove/internal/i18n"
)

// ShortcutDoc 是 docs/shortcuts.md 的内容，由注册表生成（commands_test.go 用 -update 写文件、平时比对）。
func ShortcutDoc() string {
	en := func(s string) string { // 文档是英文的：命令名、菜单、分组都用 en.json 里的译文
		if t := i18n.English()[s]; t != "" {
			return t
		}
		return s
	}
	var b strings.Builder
	b.WriteString("# Keyboard shortcuts\n\nThis file is generated from the command registry (`internal/app/commands.go`) by " +
		"`go test ./internal/app -run TestShortcutDoc -update`. Do not edit it by hand.\n\n")
	b.WriteString("⌘P (Quick Open) and ⇧⌘P (Command Palette) are the same overlay: a name finds files, commands and repositories, " +
		"input starting with `>` lists commands only, " +
		"`>git ` runs a git command in the current repository (Git › Run Git Command… opens the palette with it already typed), `:line` jumps to a line in the current file, and `name:line` opens a file " +
		"at that line; ⌥↩ on a file item opens it to the side. Esc closes dialogs and panels.\n\n" +
		"The same key can mean different commands in different contexts, dispatched by the current tab: ⌥⌘F is the full-file " +
		"diff in a Diff tab and Replace in a file tab. The editor's built-in ⇧⌘H (Replace) yields to the sidebar's search and replace (all " +
		"repositories); to replace only in the current file use ⌥⌘F.\n\n" +
		"The defaults follow VS Code on macOS wherever both have the command. What differs on purpose: ⌘1–9 jump to a repository " +
		"(VS Code: editor group), ⌘0 is Actual Size (VS Code: focus the sidebar), and ⌘W in a terminal closes its pane.\n\n" +
		"⌘-click in the terminal: a file path (`path:line[:col]`, relative to the shell's current directory; `~/` and `file://` " +
		"also work) opens pinned in the editor at that line, a directory inside a repository is revealed in the file tree, and a " +
		"URL opens in the system browser.\n\n" +
		"While the keyboard is in a terminal, the keys in the Terminal section below belong to the terminal and override global " +
		"and editor commands on the same key: ⌘W closes the focused pane (with a single pane it closes the tab, asking first if " +
		"a command is running), ⌘K clears the screen, and ⌘F / ⌘G / ⇧⌘G " +
		"search the terminal's scrollback. ⌃` shows the bottom panel's terminal and gives it the keyboard; pressed again from inside it, it closes the " +
		"panel and the keyboard goes back to the editor. ⌃⇧` opens a new terminal tab. Both work wherever the keyboard is. In a split terminal " +
		"⌥⌘← / ⌥⌘→ (and ⌥⌘↑ / ⌥⌘↓) go from pane to pane; with a single pane ⌥⌘← / ⌥⌘→ switch terminal tabs.\n\n" +
		"A menu bar item that cannot run right now is gray and shows no key (macOS would swallow it); pressing the key says why, " +
		"when there is a reason to give.\n\n" +
		"⌘= / ⌘- / ⌘0 zoom the interface (View menu; applies to all windows, and the status bar shows the zoom when it is not " +
		"100%). This also holds in the terminal: its own font-size keys (⌘= ⇧⌘= ⌘- ⌘0) are given up for interface zoom; change " +
		"the terminal font size on the Terminal page of Settings. In the Settings window ⌘F focuses the search field, and Esc " +
		"clears it when it has text. ⌘W closes the Settings or About window when it is in front.\n")
	for ctx := Global; ctx <= HistoryList; ctx++ {
		var rows []string
		for _, c := range Commands {
			if c.Context == ctx && c.Section == "" && ShownKeys(c) != "" {
				shown := ShownKeys(c)
				if c.Key != 0 && c.Chord.Key != 0 {
					shown += " / " + chordLabel(c.Chord)
				}
				title := en(c.Title)
				if n, ok := strings.CutPrefix(c.ID, "repo."); ok && len(n) == 1 && n[0] >= '1' && n[0] <= '9' {
					title = fmt.Sprintf(en("跳到第 %d 个仓库"), int(n[0]-'0'))
				}
				if c.Sub != "" {
					title = c.Sub + " › " + title
				}
				if c.Group != "" {
					title = en(c.Group) + " › " + title
				}
				rows = append(rows, fmt.Sprintf("| %s | %s |", strings.ReplaceAll(en(shown), "空格", "Space"), title))
			}
		}
		if len(rows) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n## %s\n\n| Shortcut | Command |\n| --- | --- |\n%s\n", en(ctx.String()), strings.Join(rows, "\n"))
	}
	var rows []string
	for _, c := range Commands {
		if c.Section != "" {
			rows = append(rows, fmt.Sprintf("| %s | %s | %s |", strings.ReplaceAll(cmp.Or(c.Hint, "—"), "空格", "Space"), en(c.Section), en(c.Title)))
		}
	}
	fmt.Fprintf(&b, "\n## Built into the editor (default keys)\n\n"+
		"The editor's built-in commands (following mygo's default key table) are all in the ⇧⌘P Command Palette, searchable by their display name or their "+
		"English id (such as `foldAll`), grouped like \"Editor · Folding\". While the editor has focus you can also press the "+
		"keys in the table below (the editor handles them itself). Rows marked \"—\" are default "+
		"keys whose first stroke is taken by the menu bar, so they can only be run from the Command Palette: ⇧⌘U (redo after undoing a selection change) is Output.\n\n"+
		"Two-stroke keys (chords) start with ⌘K: press ⌘K, then the second key within 5 seconds (the status bar says it is waiting). "+
		"The second key goes to the editor even when the menu bar uses it (⌘K ⌘0 folds everything, ⌘0 alone is Actual Size). A second "+
		"key with ⌘ or ⌃ that completes no chord keeps its own meaning (⌘K ⌘P is Quick Open). A Diff has three of its own (stage, unstage, discard); they work anywhere in its tab, images and submodules included. "+
		"The chords in the tables above this one (⌘K Z, ⌘K ⌘W, ⌘K ⌘S…) belong to the window and work wherever the keyboard is, except in a terminal, where ⌘K clears the screen.\n\n"+
		"Commands that change text are unavailable in read-only tabs (history versions, big files); jumping to and reverting "+
		"changes needs a HEAD comparison; Fold All, Fold Level N, Fold Recursively, Select All Occurrences and Split Selection "+
		"into Lines scan the whole text and are unavailable on files over %d MB.\n\n| Shortcut | Group | Command |\n| --- | --- | --- |\n%s\n",
		MaxWholeTextBytes>>20, strings.Join(rows, "\n"))
	b.WriteString("\n## Customizing\n\n" +
		"The keys above are the defaults and can be changed: in Settings → Shortcuts select a command, click " +
		"\"Change…\" and press the new key (⌫ removes the shortcut, Esc cancels), or edit `<state dir>/keybindings.json` " +
		"directly (normally `~/Library/Application Support/Grove/keybindings.json`; on the shortcuts page, ⋯ at the top right → " +
		"Open keybindings.json). The file is an array, one entry per command:\n\n```json\n" +
		`[
  {"command": "git.command", "key": "ctrl+cmd+g"},
  {"command": "git.pullAll", "key": ""}
]` + "\n```\n\n" +
		"- `command` is the command id: right-click a command on the shortcuts page and choose “Copy Command ID”; that page's search field " +
		"also matches ids. An empty `key` removes the command's shortcut; deleting the entry (or clicking \"Reset\" on the " +
		"shortcuts page) restores the default.\n" +
		"- `key` is modifiers plus a key joined by `+`, case-insensitive: modifiers `cmd` (`command`, `meta`, `⌘`), " +
		"`ctrl` (`control`, `⌃`), `alt` (`option`, `opt`, `⌥`), `shift` (`⇧`); symbols written at the front need no `+` " +
		"(`⇧⌘P`). Keys are `a`–`z`, `0`–`9`, `f1`–`f12`, `enter`, `escape` (`esc`), `backspace`, `tab`, `space`, `delete`, " +
		"`insert`, `home`, `end`, `pageup`, `pagedown`, `left`, `right`, `up`, `down` and `` - = , . / ; ' [ ] \\ ` `` " +
		"(or `minus`, `equal`, `comma`, `period`, `slash`, `semicolon`, `quote`, `bracketleft`, `bracketright`, " +
		"`backslash`, `backquote`).\n" +
		"- Conflicts are counted per receiver: the window (global, Diff tab, editor), the terminal, the file tree, the commit " +
		"box and the search results are each one receiver. Within one receiver the same key conflicts only if the contexts " +
		"match or one of them is global (⌥⌘F being one command in Diff tabs and another in the editor is fine): the changed " +
		"binding wins, the displaced command loses its key, and its row on the shortcuts page says what took it; if two " +
		"entries in the file use the same key, the later one wins.\n" +
		"- The editor's built-in commands (`editor.*`, the previous table) can be rebound too; once changed, mygo's default " +
		"key stops working. So can the Diff's own keys (J, K and the three chords); a key without ⌘, ⌃ or ⌥ works only while the Diff is not being edited.\n" +
		"- You can't assign chords (two-stroke keys like ⌘K ⌘0), and there are no `when` conditions. A command whose key you change loses its " +
		"default chord too. Giving ⌘K to a command of the window turns the ⌘K chords off; the recorder says so before you save.\n" +
		"- When the shortcuts page writes this file it rewrites it whole, one entry per line, so comments in the file are lost; " +
		"entries it cannot understand are kept as they are and listed at the top of the shortcuts page, while the rest take " +
		"effect. If the whole file cannot be read (it is not a JSON array) all default keys are used and the shortcuts page does " +
		"not write to it, so nothing is overwritten; after you fix it in the editor and save, it takes effect immediately.\n")
	return b.String()
}
