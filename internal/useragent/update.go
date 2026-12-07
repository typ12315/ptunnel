package useragent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"ptunnel/internal/config"
	"ptunnel/internal/selfupdate"
	"ptunnel/internal/tunnel"
)

// UpdateInfo 描述一次在线升级检查的结果。
type UpdateInfo struct {
	Available bool   `json:"available"`
	Current   string `json:"current"`
	Version   string `json:"version"`
	OS        string `json:"os"`
	Arch      string `json:"arch"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256"`
	// Note 管理台上传升级包时填写的升级说明，供控制台展示。
	Note string `json:"note"`
}

// CheckUpdate 向服务端查询是否存在适用于本机的升级包。
func (a *Agent) CheckUpdate(ctx context.Context) (*UpdateInfo, error) {
	cfg := a.snapshotCfg()
	if err := requireCert(cfg); err != nil {
		return nil, err
	}
	client, err := a.certHTTPClient(cfg, 30*time.Second)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"https://"+cfg.Server.Addr+"/api/client/upgrade/check", nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("检查更新失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
		return nil, fmt.Errorf("检查更新失败(%d)%s", resp.StatusCode, responseErrText(data))
	}
	var info UpdateInfo
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return nil, fmt.Errorf("解析更新信息失败: %w", err)
	}
	return &info, nil
}

// ApplyUpdate 下载并安装更新，随后在短暂延迟后重启进程。
// 适用于本地控制台主动升级；服务端下发的升级走 handleUpgrade。
func (a *Agent) ApplyUpdate(ctx context.Context, info UpdateInfo) error {
	if !info.Available {
		return fmt.Errorf("服务端没有可用的更新")
	}
	if runtime.GOOS != info.OS || runtime.GOARCH != info.Arch {
		return fmt.Errorf("平台不匹配：服务端提供 %s/%s，本机为 %s/%s", info.OS, info.Arch, runtime.GOOS, runtime.GOARCH)
	}
	if !selfupdate.Supports() {
		return fmt.Errorf("当前平台 %s 不支持在线升级，请手工替换二进制", runtime.GOOS)
	}
	if !a.upgrading.CompareAndSwap(false, true) {
		return fmt.Errorf("已有升级任务在执行")
	}
	defer a.upgrading.Store(false)

	cfg := a.snapshotCfg()
	if err := requireCert(cfg); err != nil {
		return err
	}
	exe, err := executablePath()
	if err != nil {
		return err
	}
	download, err := a.updateDownloader(ctx, cfg, 10*time.Minute)
	if err != nil {
		return err
	}
	up := tunnel.Upgrade{
		Version: info.Version,
		OS:      info.OS,
		Arch:    info.Arch,
		Size:    info.Size,
		SHA256:  info.SHA256,
	}
	exe, err = selfupdate.Install(exe, up, download, a.log)
	if err != nil {
		a.addEvent("warn", "在线升级失败: "+err.Error())
		return err
	}
	a.log.Info("升级包已替换，准备重启", "version", info.Version, "path", exe)
	a.addEvent("info", "升级包已替换，准备重启")
	if ctrl := a.currentCtrl(); ctrl != nil {
		res := tunnel.UpgradeResult{Version: info.Version, OK: true}
		_ = ctrl.Send(tunnel.MsgUpgradeResult, res)
	}
	go restartAfter(exe, a)
	return nil
}

// handleUpgrade 在独立协程中执行服务端下发的升级指令。
func (a *Agent) handleUpgrade(ctrl *tunnel.Control, u tunnel.Upgrade) {
	if !a.upgrading.CompareAndSwap(false, true) {
		a.log.Warn("已有升级任务在执行", "version", u.Version)
		return
	}
	defer a.upgrading.Store(false)

	cfg := a.snapshotCfg()
	exe, err := executablePath()
	if err == nil {
		err = requireCert(cfg)
	}
	if err == nil {
		var download func(io.Writer) (int64, error)
		if download, err = a.updateDownloader(context.Background(), cfg, 10*time.Minute); err == nil {
			exe, err = selfupdate.Install(exe, u, download, a.log)
		}
	}
	res := tunnel.UpgradeResult{Version: u.Version, OK: err == nil}
	if err != nil {
		res.Message = err.Error()
		a.log.Error("在线升级失败", "version", u.Version, "err", err)
		a.addEvent("warn", "在线升级失败: "+err.Error())
		_ = ctrl.Send(tunnel.MsgUpgradeResult, res)
		return
	}
	a.log.Info("升级包已替换，准备重启", "version", u.Version, "path", exe)
	a.addEvent("info", "升级包已替换，准备重启")
	// 先回报结果，再替换进程镜像
	_ = ctrl.Send(tunnel.MsgUpgradeResult, res)
	time.Sleep(300 * time.Millisecond)
	if err := selfupdate.Restart(exe); err != nil {
		a.log.Error("重启失败，新版本将在下次启动生效，请手工重启", "err", err)
		a.addEvent("warn", "重启失败，请手工重启: "+err.Error())
	}
}

// updateDownloader 返回从服务端下载升级包的函数，复用当前用户端证书。
func (a *Agent) updateDownloader(ctx context.Context, cfg *config.UserConfig, timeout time.Duration) (func(io.Writer) (int64, error), error) {
	client, err := a.certHTTPClient(cfg, timeout)
	if err != nil {
		return nil, err
	}
	url := "https://" + cfg.Server.Addr + "/api/client/upgrade/artifact"
	return func(w io.Writer) (int64, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return 0, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return 0, fmt.Errorf("下载升级包失败: %w", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
			return 0, fmt.Errorf("下载升级包失败(%d)%s", resp.StatusCode, responseErrText(data))
		}
		n, err := io.Copy(w, resp.Body)
		if err != nil {
			return n, fmt.Errorf("写入升级包失败: %w", err)
		}
		return n, nil
	}, nil
}

// restartAfter 延迟片刻后重启，给控制台响应和升级结果回报留出时间。
func restartAfter(exe string, a *Agent) {
	time.Sleep(300 * time.Millisecond)
	if err := selfupdate.Restart(exe); err != nil {
		a.log.Error("重启失败，新版本将在下次启动生效，请手工重启", "err", err)
		a.addEvent("warn", "重启失败，请手工重启: "+err.Error())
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

// requireCert 校验检查/下载更新所需的配置与证书。
func requireCert(cfg *config.UserConfig) error {
	if strings.TrimSpace(cfg.Server.Addr) == "" {
		return fmt.Errorf("尚未配置服务端地址")
	}
	if !fileExists(cfg.Server.Cert) || !fileExists(cfg.Server.Key) {
		return fmt.Errorf("尚未注册，请先完成用户端注册")
	}
	return nil
}

// responseErrText 只提取服务端 JSON 错误信息，避免把 HTML 错误页原样回显。
func responseErrText(data []byte) string {
	var e struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(data, &e) == nil && e.Message != "" {
		return "：" + e.Message
	}
	return ""
}
