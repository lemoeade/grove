package docs

// 挂件（attachment）：别的模块按标签记的状态挂在标签上，跟着标签走、关了一起丢；docs 不认它们的类型。
// 一个模块一把钥匙（ExtKey 的值：类型和名字一样就是同一把，不用包级变量），Ext 拿到（没有就建）它的那份。界面的部件状态（ged、滚动、图片解码）、
// app 的 Markdown 预览选项都这样挂，docs 因此不 import 界面的包。

// ExtKey 是一种挂件的钥匙。Path 为 true 的挂件和文件路径有关（图片、链接相对文件所在的目录）：标签换了路径
// （Moved、镜像跟上了改名）时丢掉，下次用时重建。
type ExtKey[T any] struct {
	Name string // 模块名.用途，如 "ui.tabView"；同一个类型的两把钥匙靠它分开
	Path bool
}

type extSlot struct {
	v    any
	path bool
}

// Ext 是 d 上 k 的那份挂件，没有就建一个零值的。
func Ext[T any](d *Doc, k ExtKey[T]) *T {
	if s, ok := d.ext[k]; ok {
		return s.v.(*T)
	}
	if d.ext == nil {
		d.ext = map[any]extSlot{}
	}
	v := new(T)
	d.ext[k] = extSlot{v: v, path: k.Path}
	return v
}

// ExtIf 是 d 上 k 的那份挂件；没建过为 nil（不建）。
func ExtIf[T any](d *Doc, k ExtKey[T]) *T {
	if s, ok := d.ext[k]; ok {
		return s.v.(*T)
	}
	return nil
}

// DropExt 丢掉 d 上 k 的那份挂件，下次 Ext 重建。
func DropExt[T any](d *Doc, k ExtKey[T]) { delete(d.ext, k) }

// dropPathExt 丢掉和路径有关的挂件（路径换了）。
func (d *Doc) dropPathExt() {
	for k, s := range d.ext {
		if s.path {
			delete(d.ext, k)
		}
	}
}
