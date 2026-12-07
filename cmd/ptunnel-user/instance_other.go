//go:build !windows

package main

import (
	"fmt"
	"os"
)

// askExistingInstance 非 Windows 平台直接在终端提示并退出。
func askExistingInstance(info *runtimeInfo) int {
	fmt.Fprintf(os.Stderr, "用户端已在运行（版本 %s，控制台 http://%s）。\n", info.Version, info.Addr)
	return instanceCancel
}

// notifyFatal 非 Windows 平台由调用方写日志即可。
func notifyFatal(title, msg string) {
	fmt.Fprintf(os.Stderr, "%s: %s\n", title, msg)
}
