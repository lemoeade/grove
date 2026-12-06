//go:build windows

package app

import "context"

// pidAlive 在 Windows 上暂不探测终端子进程存活（返回 false）。
func pidAlive(int) bool { return false }

// ttyChildren 在 Windows 上暂不枚举终端子进程（返回 nil）。
func ttyChildren(context.Context) []int { return nil }
