//go:build windows

package selfupdate

import (
	"fmt"
	"os"
	"os/exec"
)

// supportsSelfUpdate Windows 允许重命名正在运行的 exe，因此可以在替换后启动新进程。
func supportsSelfUpdate() bool { return true }

// replaceBinary 在 Windows 上分两步替换：
//  1. 先把正在运行的旧 exe 重命名为 exe.old（Windows 允许重命名运行中的文件）；
//  2. 再把新文件重命名为 exe。
//
// 第 1 步失败通常说明二进制被其它进程占用或目录不可写，此时返回可读的中文错误。
func replaceBinary(tmp, exe string) error {
	// 清理上一次升级可能遗留的 .old，避免 Windows 因目标已存在而拒绝重命名
	_ = os.Remove(exe + ".old")
	if err := os.Rename(exe, exe+".old"); err != nil {
		return fmt.Errorf("替换二进制失败：旧文件可能正被占用或目录不可写（%v）", err)
	}
	if err := os.Rename(tmp, exe); err != nil {
		// 回滚旧文件，尽量保证原二进制仍可运行
		_ = os.Rename(exe+".old", exe)
		return fmt.Errorf("替换二进制失败：%v", err)
	}
	return nil
}

// Restart 启动新二进制并退出当前进程；启动失败时尝试把旧版本恢复回去。
// 若由桌面外壳托管（PTUNNEL_SUPERVISED=1），则只退出并返回约定的 75，
// 由外壳负责拉起新版本，避免出现两个进程同时运行。
func Restart(exe string) error {
	if os.Getenv("PTUNNEL_SUPERVISED") == "1" {
		os.Exit(75)
		return nil
	}
	cmd := exec.Command(exe, os.Args[1:]...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	// 标记为新进程：旧进程可能尚未完全退出，用户端据此跳过「已在运行」检测
	cmd.Env = append(os.Environ(), "PTUNNEL_RESTARTING=1")
	if err := cmd.Start(); err != nil {
		// 新文件此时未被占用，先删除再回滚旧文件（Windows 的 rename 不允许覆盖已存在目标）
		_ = os.Remove(exe)
		_ = os.Rename(exe+".old", exe)
		return fmt.Errorf("启动新版本失败，已尝试恢复旧版本: %w", err)
	}
	os.Exit(0)
	return nil
}
