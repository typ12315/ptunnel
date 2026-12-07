// PortTunnel 用户端入口：单文件程序，启动内置本地控制台并维持隧道。
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	neturl "net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"ptunnel/internal/rotlog"
	"ptunnel/internal/useragent"
	"ptunnel/internal/userconsole"
)

var version = "dev"

func main() {
	os.Exit(run())
}

func run() int {
	bootstrap := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	var (
		cfgPath      string
		consoleAddr  string
		noBrowser    bool
		consoleToken string
		parentPID    int
	)
	flag.StringVar(&cfgPath, "config", "", "配置文件路径（默认在系统配置目录）")
	flag.StringVar(&consoleAddr, "console-addr", "127.0.0.1:17890", "控制台监听地址，主机固定为 127.0.0.1")
	flag.BoolVar(&noBrowser, "no-browser", false, "不自动打开浏览器")
	flag.StringVar(&consoleToken, "console-token", "", "控制台访问令牌；留空则读取或生成配置文件目录下的 console.token")
	flag.IntVar(&parentPID, "parent-pid", 0, "父进程 PID，父进程退出时一并退出；0 表示禁用")
	flag.Parse()

	dir, err := resolveConfigDir(cfgPath)
	if err != nil {
		bootstrap.Error("确定配置目录失败", "err", err)
		return 1
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		bootstrap.Error("创建配置目录失败", "dir", dir, "err", err)
		return 1
	}
	if cfgPath == "" {
		cfgPath = filepath.Join(dir, "config.yaml")
	}

	rot, err := rotlog.New(filepath.Join(dir, "logs"), "ptunnel-user", 10<<20, 7)
	if err != nil {
		bootstrap.Error("初始化日志失败", "err", err)
		return 1
	}
	defer rot.Close()

	// 日志先写文件：Windows 构建使用 GUI 子系统（-H windowsgui），stderr 可能没有
	// 有效句柄；把文件放在前面可确保即使 stderr 写入失败也不会丢日志。
	logger := slog.New(slog.NewTextHandler(io.MultiWriter(rot, os.Stderr), &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	token, tokenPath, err := loadConsoleToken(dir, consoleToken)
	if err != nil {
		logger.Error("准备控制台令牌失败", "err", err)
		return 1
	}

	// 已在运行时给出可见提示（Windows 为弹窗）：打开控制台或关闭运行中的实例。
	// 升级重启时旧进程可能尚未完全退出，跳过该检查，交给下面的监听重试处理。
	if os.Getenv("PTUNNEL_RESTARTING") != "1" {
		if info := detectExistingInstance(dir); info != nil {
			logger.Info("检测到用户端已在运行", "addr", info.Addr, "pid", info.PID)
			return handleExistingInstance(info)
		}
	}

	ag, err := useragent.New(cfgPath, logger, version)
	if err != nil {
		logger.Error("加载配置失败", "err", err)
		return 1
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	go ag.Run(ctx)
	if parentPID > 0 {
		go watchParent(ctx, parentPID, logger, cancel)
	}

	ln, err := listenLoopbackWithRetry(consoleAddr, 5*time.Second)
	if err != nil {
		// 端口被占用时可能是上一个实例仍在运行，给出同样可见的提示
		if info := detectExistingInstance(dir); info != nil {
			return handleExistingInstance(info)
		}
		notifyFatal("无法启动用户端", fmt.Sprintf("控制台地址 %s 监听失败：%v", consoleAddr, err))
		logger.Error("控制台监听失败，地址可能已被占用", "addr", consoleAddr, "err", err)
		return 1
	}
	srv := &http.Server{Handler: userconsole.New(ag, dir, logger, token, cancel).Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("控制台服务异常", "err", err)
		}
	}()

	consoleURL := "http://" + ln.Addr().String() + "/"
logger.Info("用户端已启动",
		"console", consoleURL,
		"config", cfgPath,
		"version", version,
		"pid", os.Getpid(),
		"token_file", tokenPath,
	)
	// 登记运行信息，供再次启动的进程判断「已在运行」并读取控制台地址/令牌
	if infoPath, err := writeRuntimeInfo(dir, runtimeInfo{
		PID: os.Getpid(), Addr: ln.Addr().String(), Token: token, Version: version,
	}); err != nil {
		logger.Warn("写入运行信息失败，重复启动检测将不可用", "err", err)
	} else {
		defer os.Remove(infoPath)
	}
	if !noBrowser {
		openBrowser(consoleURL + "?token=" + neturl.QueryEscape(token))
	}

	<-ctx.Done()
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancelShutdown()
	_ = srv.Shutdown(shutdownCtx)
	logger.Info("用户端已退出")
	return 0
}

// loadConsoleToken 返回控制台令牌与令牌文件路径。
// 显式指定时直接使用且不落盘；否则读取已有 token 或生成 32 字节随机令牌。
func loadConsoleToken(dir, provided string) (string, string, error) {
	path := filepath.Join(dir, "console.token")
	if provided != "" {
		return provided, path, nil
	}
	if b, err := os.ReadFile(path); err == nil {
		if t := strings.TrimSpace(string(b)); t != "" {
			return t, path, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", path, err
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", path, err
	}
	token := hex.EncodeToString(raw)
	if err := os.WriteFile(path, []byte(token+"\n"), 0o600); err != nil {
		return "", path, err
	}
	return token, path, nil
}

// watchParent 每 2 秒检查一次父进程，退出后触发正常关闭流程。
func watchParent(ctx context.Context, pid int, logger *slog.Logger, cancel context.CancelFunc) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !parentAlive(pid) {
				logger.Warn("父进程已退出，用户端随之退出", "parent_pid", pid)
				cancel()
				return
			}
		}
	}
}

// resolveConfigDir 返回配置目录：未指定 -config 时使用系统配置目录。
func resolveConfigDir(cfgPath string) (string, error) {
	if cfgPath != "" {
		abs, err := filepath.Abs(cfgPath)
		if err != nil {
			return "", err
		}
		return filepath.Dir(abs), nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "ptunnel-user"), nil
}

// listenLoopback 强制在 127.0.0.1 上监听；只保留用户指定的端口。
func listenLoopback(addr string) (net.Listener, error) {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		port = "0"
	}
	if strings.TrimSpace(port) == "" {
		port = "0"
	}
	return net.Listen("tcp", net.JoinHostPort("127.0.0.1", port))
}

// listenLoopbackWithRetry 在升级重启后短暂重试绑定。
// Windows 上新进程可能先于旧进程退出而启动，固定端口需要等待旧监听释放。
func listenLoopbackWithRetry(addr string, timeout time.Duration) (net.Listener, error) {
	deadline := time.Now().Add(timeout)
	for {
		ln, err := listenLoopback(addr)
		if err == nil {
			return ln, nil
		}
		if time.Now().After(deadline) {
			return nil, err
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		slog.Warn("无法自动打开浏览器，请手动访问", "url", url, "err", err)
		return
	}
	go func() { _ = cmd.Wait() }()
}
