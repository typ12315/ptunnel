//go:build windows

package main

import "golang.org/x/sys/windows"

// parentAlive 通过等待进程句柄判断父进程是否仍存活。
func parentAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	event, err := windows.WaitForSingleObject(h, 0)
	if err != nil {
		return false
	}
	// WAIT_TIMEOUT 表示进程仍在运行；WAIT_OBJECT_0 表示已退出。
	return event == uint32(windows.WAIT_TIMEOUT)
}
