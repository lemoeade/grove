//go:build !unix

package fonts

import "os"

// fileData 是文件 path 的内容：这里整个读进来（unix 上是映射，见 data_unix.go）。
func fileData(path string) ([]byte, error) { return os.ReadFile(path) }
