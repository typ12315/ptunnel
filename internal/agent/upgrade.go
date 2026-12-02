package agent

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"ptunnel/internal/selfupdate"
	"ptunnel/internal/tunnel"
)

// upgradeHTTPTimeout 下载升级包的超时；比普通接口宽松得多。
const upgradeHTTPTimeout = 10 * time.Minute

// handleUpgrade 在独立协程中执行升级，避免阻塞控制流读取。
func (a *Agent) handleUpgrade(ctrl *tunnel.Control, u tunnel.Upgrade) {
	if !a.upgrading.CompareAndSwap(false, true) {
		a.log.Warn("已有升级任务在执行", "version", u.Version)
		return
	}
	defer a.upgrading.Store(false)

	exe, err := executablePath()
	if err == nil {
		exe, err = selfupdate.Install(exe, u, a.downloadArtifact, a.log)
	}
	res := tunnel.UpgradeResult{Version: u.Version, OK: err == nil}
	if err != nil {
		res.Message = err.Error()
		a.log.Error("在线升级失败", "version", u.Version, "err", err)
		_ = ctrl.Send(tunnel.MsgUpgradeResult, res)
		return
	}
	a.log.Info("升级包已替换，准备重启", "version", u.Version, "path", exe)
	// 先回报结果，再替换进程镜像；即使回报丢失，重连后服务端也会按新版本收敛状态
	_ = ctrl.Send(tunnel.MsgUpgradeResult, res)
	time.Sleep(300 * time.Millisecond)
	if err := selfupdate.Restart(exe); err != nil {
		a.log.Error("重启失败，新版本将在下次启动生效，请手工重启", "err", err)
	}
}

// executablePath 返回真实可执行文件路径（解析软链接），供替换与重启使用。
func executablePath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("定位可执行文件失败: %w", err)
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	return exe, nil
}

// downloadArtifact 通过隧道端口的 mTLS 接口下载升级包。
func (a *Agent) downloadArtifact(w io.Writer) (int64, error) {
	client, err := a.httpClientTimeout("", upgradeHTTPTimeout)
	if err != nil {
		return 0, err
	}
	resp, err := client.Get("https://" + a.cfg.Server.Addr + "/api/client/upgrade/artifact")
	if err != nil {
		return 0, fmt.Errorf("下载升级包失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
		return 0, fmt.Errorf("下载升级包失败(%d): %s", resp.StatusCode, extractErr(data))
	}
	n, err := io.Copy(w, resp.Body)
	if err != nil {
		return n, fmt.Errorf("写入升级包失败: %w", err)
	}
	return n, nil
}
