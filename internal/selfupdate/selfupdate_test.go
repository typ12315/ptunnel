package selfupdate

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"ptunnel/internal/tunnel"
)

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// downloadOf 返回一个把 payload 写入目标的下载函数。
func downloadOf(payload []byte) func(io.Writer) (int64, error) {
	return func(w io.Writer) (int64, error) {
		n, err := w.Write(payload)
		return int64(n), err
	}
}

// prepareExe 在临时目录里造一个旧版本可执行文件。
func prepareExe(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	exe := filepath.Join(dir, "ptunnel-test")
	if err := os.WriteFile(exe, []byte("old-binary"), 0o755); err != nil {
		t.Fatalf("写入旧版本失败: %v", err)
	}
	return exe, dir
}

func TestInstallSuccess(t *testing.T) {
	if !Supports() {
		t.Skip("当前平台不支持自更新")
	}
	exe, _ := prepareExe(t)
	payload := []byte("new-binary-content")
	u := tunnel.Upgrade{
		Version: "1.2.3",
		OS:      runtime.GOOS,
		Arch:    runtime.GOARCH,
		Size:    int64(len(payload)),
		SHA256:  sha256Hex(payload),
	}

	got, err := Install(exe, u, downloadOf(payload), nil)
	if err != nil {
		t.Fatalf("Install 失败: %v", err)
	}
	if got == "" {
		t.Fatal("Install 返回了空路径")
	}
	data, err := os.ReadFile(got)
	if err != nil {
		t.Fatalf("读取替换后的文件失败: %v", err)
	}
	if string(data) != string(payload) {
		t.Fatalf("替换内容不符: got %q", data)
	}
	bak, err := os.ReadFile(got + ".bak")
	if err != nil {
		t.Fatalf("读取备份失败: %v", err)
	}
	if string(bak) != "old-binary" {
		t.Fatalf("备份内容不符: got %q", bak)
	}
}

func TestInstallFailures(t *testing.T) {
	payload := []byte("payload-bytes")
	valid := tunnel.Upgrade{
		Version: "1.2.3",
		OS:      runtime.GOOS,
		Arch:    runtime.GOARCH,
		Size:    int64(len(payload)),
		SHA256:  sha256Hex(payload),
	}

	tests := []struct {
		name        string
		upgrade     tunnel.Upgrade
		dl          func(io.Writer) (int64, error)
		wantSub     string
		needSupport bool
	}{
		{
			name:    "不完整的升级指令",
			upgrade: tunnel.Upgrade{Version: "", OS: runtime.GOOS, Arch: runtime.GOARCH},
			dl:      downloadOf(payload),
			wantSub: "不完整",
		},
		{
			name:    "缺少校验和",
			upgrade: tunnel.Upgrade{Version: "1.2.3", OS: runtime.GOOS, Arch: runtime.GOARCH},
			dl:      downloadOf(payload),
			wantSub: "不完整",
		},
		{
			name:    "平台不匹配",
			upgrade: tunnel.Upgrade{Version: "1.2.3", OS: "plan9", Arch: "mips", SHA256: valid.SHA256},
			dl:      downloadOf(payload),
			wantSub: "平台不匹配",
		},
		{
			name: "大小不符",
			upgrade: tunnel.Upgrade{
				Version: valid.Version, OS: valid.OS, Arch: valid.Arch,
				Size: valid.Size + 1, SHA256: valid.SHA256,
			},
			dl:          downloadOf(payload),
			wantSub:     "大小",
			needSupport: true,
		},
		{
			name: "校验和不匹配",
			upgrade: tunnel.Upgrade{
				Version: valid.Version, OS: valid.OS, Arch: valid.Arch,
				Size: valid.Size, SHA256: strings.Repeat("0", 64),
			},
			dl:          downloadOf(payload),
			wantSub:     "校验和",
			needSupport: true,
		},
		{
			name:    "下载失败",
			upgrade: valid,
			dl: func(io.Writer) (int64, error) {
				return 0, errors.New("网络中断")
			},
			wantSub:     "网络中断",
			needSupport: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.needSupport && !Supports() {
				t.Skip("当前平台不支持自更新")
			}
			exe, _ := prepareExe(t)
			got, err := Install(exe, tc.upgrade, tc.dl, nil)
			if err == nil {
				t.Fatalf("期望失败，实际成功并返回 %q", got)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("错误信息 %q 不含 %q", err.Error(), tc.wantSub)
			}
			// 失败时原二进制不应被破坏
			data, readErr := os.ReadFile(exe)
			if readErr != nil {
				t.Fatalf("读取原文件失败: %v", readErr)
			}
			if string(data) != "old-binary" {
				t.Fatalf("失败后原文件被改动: %q", data)
			}
		})
	}
}

func TestCleanupOld(t *testing.T) {
	exe, _ := prepareExe(t)
	for _, suffix := range []string{".old", ".bak"} {
		if err := os.WriteFile(exe+suffix, []byte("stale"), 0o600); err != nil {
			t.Fatalf("创建 %s 失败: %v", suffix, err)
		}
	}

	CleanupOld(exe, nil)

	for _, suffix := range []string{".old", ".bak"} {
		if _, err := os.Stat(exe + suffix); !os.IsNotExist(err) {
			t.Fatalf("%s 未被清理: %v", suffix, err)
		}
	}
	if _, err := os.Stat(exe); err != nil {
		t.Fatalf("主文件被误删: %v", err)
	}
}
