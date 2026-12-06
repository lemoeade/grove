//go:build windows

package termd

import (
	"os"
	"path/filepath"
)

// sockNameLen 是回退目录里套接字文件名 grove-termd-<12 位十六进制>.sock 的长度（见 SockPath）。
const sockNameLen = len("grove-termd-") + 12 + len(".sock")

// sockFallbackDir 为过长状态目录挑选套接字目录。SockPath 每次都得对同一个状态目录算出同一个路径，所以只挑确定的目录：
// 依次是 %LOCALAPPDATA%\Grove（或 UserConfigDir\Grove）、%USERPROFILE%\.grove-sock（更短），都在用户自己的配置文件夹下，
// 默认 ACL 只有本人能进。整条套接字路径（目录 + \ + 文件名）要短于 100 字节（AF_UNIX 的 sun_path 只有 108，留余量，
// 同 SockPath 的门槛）。都放不下或建不了也不退回系统临时目录（没设 TEMP 时是大家都能写的 C:\Windows\Temp，文件名又是
// 算得出的）：返回第一个候选，监听不成就报错，不在别人能动的目录里起套接字。
func sockFallbackDir() string {
	var cands []string
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		if cfg, err := os.UserConfigDir(); err == nil {
			base = cfg
		}
	}
	if base != "" && filepath.IsAbs(base) {
		cands = append(cands, filepath.Join(base, "Grove"))
	}
	if home := os.Getenv("USERPROFILE"); home != "" && filepath.IsAbs(home) {
		cands = append(cands, filepath.Join(home, ".grove-sock"))
	}
	for _, dir := range cands {
		if fitsSock(dir) && os.MkdirAll(dir, 0o700) == nil {
			return dir
		}
	}
	if len(cands) > 0 {
		return cands[0]
	}
	return "" // 连用户配置文件夹都没有：SockPath 用原来那条（过长的）路径，监听报错
}

// fitsSock 是 dir 下的回退套接字路径放得进 sun_path（< 100 字节，同 SockPath）。
func fitsSock(dir string) bool { return len(dir)+1+sockNameLen < 100 }
