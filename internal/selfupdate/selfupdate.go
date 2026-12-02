// Package selfupdate 提供跨平台的自更新能力：下载、校验并原地替换当前二进制。
package selfupdate

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"ptunnel/internal/tunnel"
)

// tempPattern 临时文件与目标二进制位于同一目录，保证替换时是同文件系统内的原子 rename。
const tempPattern = ".ptunnel-upgrade-*"

// Supports 报告当前平台是否支持原地自更新。
func Supports() bool { return supportsSelfUpdate() }

// Install 下载、校验并替换 exe 指向的二进制，返回替换后的可执行文件路径。
// download 负责把升级包写入给定的 io.Writer，并返回写入的字节数。
// 失败时原二进制保持不变。
func Install(exe string, u tunnel.Upgrade, download func(io.Writer) (int64, error), logger *slog.Logger) (string, error) {
	if u.Version == "" || u.SHA256 == "" {
		return "", fmt.Errorf("升级指令不完整")
	}
	if runtime.GOOS != u.OS || runtime.GOARCH != u.Arch {
		return "", fmt.Errorf("平台不匹配：服务端提供 %s/%s，本机为 %s/%s", u.OS, u.Arch, runtime.GOOS, runtime.GOARCH)
	}
	if !Supports() {
		return "", fmt.Errorf("当前平台 %s 不支持在线升级，请手工替换二进制", runtime.GOOS)
	}
	// 若以软链接方式启动，需要替换真实文件而不是链接本身
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	dir := filepath.Dir(exe)
	tmp, err := os.CreateTemp(dir, tempPattern)
	if err != nil {
		return "", fmt.Errorf("创建临时文件失败（%s 需要写权限）: %w", dir, err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath) // 替换成功后该文件已不存在，删除会被忽略

	h := sha256.New()
	n, err := download(io.MultiWriter(tmp, h))
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", err
	}
	if u.Size > 0 && n != u.Size {
		return "", fmt.Errorf("升级包大小不符：期望 %d 字节，实际 %d 字节", u.Size, n)
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, u.SHA256) {
		return "", fmt.Errorf("升级包校验和不匹配，已丢弃")
	}
	mode := os.FileMode(0o755)
	if st, err := os.Stat(exe); err == nil {
		mode = st.Mode().Perm()
	}
	if err := os.Chmod(tmpPath, mode); err != nil {
		return "", fmt.Errorf("设置可执行权限失败: %w", err)
	}
	// 留一份上一版本，便于回滚（失败不影响升级）
	if err := copyFile(exe, exe+".bak"); err != nil && logger != nil {
		logger.Warn("备份旧版本失败", "err", err)
	}
	if err := replaceBinary(tmpPath, exe); err != nil {
		return "", err
	}
	return exe, nil
}

// CleanupOld 尽力清理上一次升级遗留的 .old / .bak 文件，通常在进程启动时调用。
// Windows 在重启后的短暂时间内可能仍占用 .old，清理失败会被忽略。
func CleanupOld(exe string, logger *slog.Logger) {
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	for _, suffix := range []string{".old", ".bak"} {
		p := exe + suffix
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) && logger != nil {
			logger.Debug("清理旧版本文件失败（可能仍被占用）", "path", p, "err", err)
		}
	}
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, st.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
