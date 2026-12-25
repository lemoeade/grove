//go:build unix

package fonts

import (
	"os"
	"syscall"
)

// fileData 是文件 path 的内容，只读地映射进来：不进 Go 的堆，没读到的页不占内存，读过的页是文件的缓存、
// 不算应用自己的内存（两个自带字体共 5 MB，整个读进堆里的话连同垃圾回收留的余量要多占 7 MB 左右）。
// 注册了的字体要用到进程结束（mygo 就地读这份数据），所以不解除映射。映射不了的退回整个读进来。
func fileData(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if n := fi.Size(); n > 0 && n == int64(int(n)) {
		if data, err := syscall.Mmap(int(f.Fd()), 0, int(n), syscall.PROT_READ, syscall.MAP_PRIVATE); err == nil {
			return data, nil
		}
	}
	return os.ReadFile(path)
}
