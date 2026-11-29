package repo

// 挂件（attachment）：app 各模块按仓库记的状态（Git 栏里这个仓库的段、它的历史、文件树、终端……）挂在仓库上，
// 跟着仓库走、仓库移除一起丢；repo 不认它们的类型。一个模块一把钥匙（ExtKey 的值：类型和名字一样就是同一把，
// 不用包级变量），Ext 拿到（没有就建）它的那份。和 docs.ExtKey 挂在标签上的一样。

// ExtKey 是一种挂件的钥匙。
type ExtKey[T any] struct {
	Name string // 模块名.用途，如 "app.panel"；同一个类型的两把钥匙靠它分开
}

// Ext 是 r 上 k 的那份挂件，没有就建一个零值的。
func Ext[T any](r *Repo, k ExtKey[T]) *T {
	if v, ok := r.ext[k]; ok {
		return v.(*T)
	}
	if r.ext == nil {
		r.ext = map[any]any{}
	}
	v := new(T)
	r.ext[k] = v
	return v
}

// ExtIf 是 r 上 k 的那份挂件；没建过为 nil（不建）。
func ExtIf[T any](r *Repo, k ExtKey[T]) *T {
	if v, ok := r.ext[k]; ok {
		return v.(*T)
	}
	return nil
}
