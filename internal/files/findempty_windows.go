//go:build windows

package files

import "context"

// findEmpty 在 Windows 上自己走一遍：系统的 find.exe 是在文件里搜文字的，不是 Unix 的 find。
func findEmpty(ctx context.Context, root string, in, skip []string) []string {
	return walkEmpty(ctx, root, in, skip)
}
