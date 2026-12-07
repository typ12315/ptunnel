package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	neturl "net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// 已在运行提示框的处理结果。
const (
	instanceOpen   = iota // 打开运行中实例的 Web 控制台
	instanceStop          // 关闭运行中的实例
	instanceCancel        // 直接退出
)

// runtimeInfo 记录当前运行实例的控制台地址与令牌，供新启动的进程判断「是否已在运行」。
type runtimeInfo struct {
	PID     int    `json:"pid"`
	Addr    string `json:"addr"`
	Token   string `json:"token"`
	Version string `json:"version"`
}

// runtimeInfoPath 返回运行信息文件路径（与配置文件同目录）。
func runtimeInfoPath(dir string) string {
	return filepath.Join(dir, "console.json")
}

// writeRuntimeInfo 在控制台监听成功后登记运行信息；失败不影响主流程。
func writeRuntimeInfo(dir string, info runtimeInfo) (string, error) {
	path := runtimeInfoPath(dir)
	b, err := json.Marshal(info)
	if err != nil {
		return path, err
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		return path, err
	}
	return path, nil
}

// detectExistingInstance 判断是否已有实例在运行：读取运行信息并访问其控制台接口。
// 进程已退出或文件过期时自动清理，返回 nil。
func detectExistingInstance(dir string) *runtimeInfo {
	path := runtimeInfoPath(dir)
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var info runtimeInfo
	if err := json.Unmarshal(b, &info); err != nil || strings.TrimSpace(info.Addr) == "" {
		_ = os.Remove(path)
		return nil
	}
	client := &http.Client{Timeout: 1200 * time.Millisecond}
	req, err := http.NewRequest(http.MethodGet, "http://"+info.Addr+"/api/status", nil)
	if err != nil {
		return nil
	}
	req.Header.Set("X-Console-Token", info.Token)
	resp, err := client.Do(req)
	if err != nil {
		// 连不上说明上次异常退出，清掉过期记录后按首次启动处理
		_ = os.Remove(path)
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_ = os.Remove(path)
		return nil
	}
	return &info
}

// handleExistingInstance 按提示框选择打开控制台、关闭运行中的实例或直接退出。
func handleExistingInstance(info *runtimeInfo) int {
	switch askExistingInstance(info) {
	case instanceOpen:
		openBrowser("http://" + info.Addr + "/?token=" + neturl.QueryEscape(info.Token))
		return 0
	case instanceStop:
		if err := requestQuit(info); err != nil {
			notifyFatal("关闭用户端失败", fmt.Sprintf("无法关闭正在运行的用户端：%v", err))
			return 1
		}
		return 0
	default:
		return 0
	}
}

// requestQuit 请求运行中的实例优雅退出（关闭隧道与本地监听）。
func requestQuit(info *runtimeInfo) error {
	client := &http.Client{Timeout: 3 * time.Second}
	req, err := http.NewRequest(http.MethodPost, "http://"+info.Addr+"/api/quit", strings.NewReader("{}"))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Console-Token", info.Token)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("退出请求失败：HTTP %d", resp.StatusCode)
	}
	return nil
}
