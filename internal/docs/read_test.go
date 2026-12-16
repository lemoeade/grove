package docs

import "github.com/lemoeade/grove/internal/git"

// readFile 读一个文件、连同 HEAD 里的那份；应用里分两步，基准后到。
func readFile(abs, root, rel string, fresh bool) Loaded {
	return withBase(ReadFileText(abs, root, rel, fresh, ""))
}

// readVersion 读某次提交里的文件、连同父提交里的那份。
func readVersion(root string, ch git.Change, fresh bool) Loaded {
	return withBase(ReadVersionText(root, ch, fresh, ""))
}

// withBase 当场读完 l 记着要读的对比基准。
func withBase(l Loaded) Loaded {
	l.Base, l.BaseSum = l.LoadBase()
	l.base.rev = ""
	return l
}
