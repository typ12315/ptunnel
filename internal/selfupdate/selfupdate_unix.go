//go:build linux || darwin

package selfupdate

import (
	"os"
	"syscall"
)

// supportsSelfUpdate 这些平台支持替换运行中的二进制并原地重启进程。
func supportsSelfUpdate() bool { return true }

// replaceBinary 用新文件原子覆盖旧二进制。
func replaceBinary(tmp, exe string) error {
	return os.Rename(tmp, exe)
}

// Restart 以新二进制替换当前进程镜像，PID 保持不变。
func Restart(exe string) error {
	return syscall.Exec(exe, os.Args, os.Environ())
}
