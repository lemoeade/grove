package docs

// 挂件（attachment）：别的模块按标签记的状态挂在标签上，跟着标签走、关了一起丢；docs 不认它们的类型。
// 一个模块一把钥匙（ExtKey 的值：类型和名字一样就是同一把，不用包级变量），Ext 拿到（没有就建）它的那份。界面的部件状态（ged、滚动、图片解码）、
// app 的 Markdown 预览选项都这样挂，docs 因此不 import 界面的包。

// ExtKey 是一种挂件的钥匙。Path 为 true 的挂件和文件路径有关（图片、链接相对文件所在的目录）：标签的路径变了
// （改名，镜像共用的文档改了名也算）之后，下次 Ext 重建一份。
type ExtKey[T any] struct {
	Name string // 模块名.用途，如 "ui.tabView"；同一个类型的两把钥匙靠它分开
	Path bool
}

type extSlot struct {
	v  any
	at [3]string // Path 的钥匙：建的时候的路径（Root、Rel、Abs；变了就作废）
}

// Ext 是 d 上 k 的那份挂件，没有就建一个零值的。
func Ext[T any](d *Doc, k ExtKey[T]) *T {
	at := d.extAt(k.Path)
	if s, ok := d.ext[k]; ok && s.at == at {
		return s.v.(*T)
	}
	if d.ext == nil {
		d.ext = map[any]extSlot{}
	}
	v := new(T)
	d.ext[k] = extSlot{v: v, at: at}
	return v
}

// ExtIf 是 d 上 k 的那份挂件；没建过为 nil（不建）。
func ExtIf[T any](d *Doc, k ExtKey[T]) *T {
	if s, ok := d.ext[k]; ok && s.at == d.extAt(k.Path) {
		return s.v.(*T)
	}
	return nil
}

// extAt 是和路径有关的挂件认的路径；别的挂件为空（不跟路径走）。
func (d *Doc) extAt(path bool) [3]string {
	if !path || d.Document == nil {
		return [3]string{}
	}
	return [3]string{d.Root, d.Rel, d.Abs}
}
