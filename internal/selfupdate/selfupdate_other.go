//go:build !linux && !darwin && !windows

package selfupdate

import "fmt"

// supportsSelfUpdate 其他平台无法替换正在运行的二进制。
func supportsSelfUpdate() bool { return false }

// replaceBinary 在不受支持的平台上直接返回错误。
func replaceBinary(_, _ string) error {
	return fmt.Errorf("当前平台不支持在线升级，请手工替换二进制")
}

// Restart 在不受支持的平台上直接返回错误。
func Restart(_ string) error {
	return fmt.Errorf("当前平台不支持进程内重启")
}
