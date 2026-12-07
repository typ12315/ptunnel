//go:build windows

package main

import (
	"fmt"
	"syscall"
	"unsafe"
)

const (
	mbOK           = 0x00000000
	mbYesNoCancel  = 0x00000003
	mbIconError    = 0x00000010
	mbIconQuestion = 0x00000020
	mbTopMost      = 0x00001000
	idYes          = 6
	idNo           = 7
)

var (
	user32DLL       = syscall.NewLazyDLL("user32.dll")
	procMessageBoxW = user32DLL.NewProc("MessageBoxW")
)

// messageBox 调用 Win32 MessageBoxW；GUI 子系统下没有控制台窗口，用它给出可见提示。
func messageBox(text, caption string, flags uintptr) int {
	t, err := syscall.UTF16PtrFromString(text)
	if err != nil {
		return 0
	}
	c, err := syscall.UTF16PtrFromString(caption)
	if err != nil {
		return 0
	}
	ret, _, _ := procMessageBoxW.Call(0,
		uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(c)), flags)
	return int(ret)
}

// askExistingInstance 提示「已在运行」，返回打开控制台 / 关闭运行中实例 / 取消。
func askExistingInstance(info *runtimeInfo) int {
	text := fmt.Sprintf("PortTunnel 用户端已在运行。\n\n版本：%s\n控制台：http://%s\n\n"+
		"「是」打开 Web 控制台\n「否」关闭正在运行的程序\n「取消」退出",
		info.Version, info.Addr)
	switch messageBox(text, "PortTunnel 用户端", mbYesNoCancel|mbIconQuestion|mbTopMost) {
	case idYes:
		return instanceOpen
	case idNo:
		return instanceStop
	default:
		return instanceCancel
	}
}

// notifyFatal 用于无法启动等致命错误，避免 GUI 子系统下静默退出。
func notifyFatal(title, msg string) {
	messageBox(msg, title, mbOK|mbIconError|mbTopMost)
}
