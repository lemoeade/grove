package git

import "golang.org/x/sys/windows"

// ownedByUser 是 p 的所有者是当前用户；看不了算不是。是变量，测试里换掉。管理员建的文件归 Administrators 组，
// git 在当前用户是管理员时也认，这里不认：由单次的 git 自己核对，只是慢一点。
var ownedByUser = func(p string) bool {
	sd, err := windows.GetNamedSecurityInfo(p, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return false
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil {
		return false
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	return err == nil && owner.Equals(user.User.Sid)
}
