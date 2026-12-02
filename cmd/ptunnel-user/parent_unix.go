//go:build !windows

package main

import (
	"errors"
	"syscall"
)

// parentAlive 判断父进程是否仍存活；EPERM 表示进程存在但无权限，视为存活。
func parentAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	if err == nil {
		return true
	}
	return errors.Is(err, syscall.EPERM)
}
