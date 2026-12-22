package repo

import "path"

// 界面里写一个文件在哪：仓库名在前，列着几个仓库的东西也分得清；repos（工作区的仓库）只有它一个时不写它的名字，
// 标题栏和文件树的根上已经有了。记进输出栏、发给别的程序的路径不走这里。

// Path 是仓库 name 里的文件 rel 在哪："仓库/路径"，只有这一个仓库时只有路径。
func Path(repos []*Repo, name, rel string) string {
	if only(repos, name) {
		return rel
	}
	return name + "/" + rel
}

// Dir 是仓库 name 里的文件 rel 在哪个目录："仓库 · 目录"，在仓库根上时只有仓库；只有这一个仓库时只有目录，在根上是空的。
func Dir(repos []*Repo, name, rel string) string {
	dir := path.Dir(rel)
	switch {
	case dir == "." && only(repos, name):
		return ""
	case dir == ".":
		return name
	case only(repos, name):
		return dir
	}
	return name + " · " + dir
}

// only 是工作区里只有 name 这一个仓库。结果里的仓库可能已经从工作区移走了，那时剩下几个都要写。
func only(repos []*Repo, name string) bool { return len(repos) == 1 && repos[0].Name == name }
