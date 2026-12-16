//go:build windows

package git

// ownedByUser 在 Windows 上不比（要查 ACL 里的所有者），一律算不是：交给 git 自己核对。
var ownedByUser = func(string) bool { return false }
