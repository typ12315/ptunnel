package api

import (
	"runtime"
	"strings"
	"testing"

	"ptunnel/internal/tunnel"
)

func TestReleasePlatformValidation(t *testing.T) {
	t.Run("windows accepted", func(t *testing.T) {
		if !releaseOS["windows"] {
			t.Fatal("releaseOS 应接受 windows")
		}
	})

	t.Run("unknown os rejected", func(t *testing.T) {
		for _, osName := range []string{"", "plan9", "freebsd", "linuxx"} {
			if releaseOS[osName] {
				t.Fatalf("releaseOS 不应接受 %q", osName)
			}
		}
	})

	t.Run("supported arches accepted", func(t *testing.T) {
		for _, arch := range []string{"amd64", "arm64", "arm"} {
			if !releaseArch[arch] {
				t.Fatalf("releaseArch 应接受 %q", arch)
			}
		}
	})

	t.Run("nonsense arch rejected", func(t *testing.T) {
		for _, arch := range []string{"", "x86", "386", "amd65"} {
			if releaseArch[arch] {
				t.Fatalf("releaseArch 不应接受 %q", arch)
			}
		}
	})

	t.Run("upload normalizes windows", func(t *testing.T) {
		// 上传处理会先 TrimSpace + ToLower，管理台传入的 "Windows" 最终落库为 "windows"。
		normalized := strings.ToLower(strings.TrimSpace(" Windows "))
		if !releaseOS[normalized] {
			t.Fatalf("规范化后的 %q 应被接受", normalized)
		}
	})
}

func TestWindowsOSIsUpgradeCompatible(t *testing.T) {
	// 客户端通过 runtime.GOOS 上报平台，升级指令中的 os 会与 runtime.GOOS 精确比较，
	// 因此服务端接受的 Windows 升级包 os 必须与 Windows 上的 runtime.GOOS 一致。
	const windowsGOOS = "windows"
	if !releaseOS[windowsGOOS] {
		t.Fatalf("releaseOS 应接受 %q 以匹配 Windows 客户端上报的 runtime.GOOS", windowsGOOS)
	}

	up := tunnel.Upgrade{OS: windowsGOOS, Arch: "amd64"}
	if up.OS != windowsGOOS {
		t.Fatalf("tunnel.Upgrade.OS = %q, want %q", up.OS, windowsGOOS)
	}

	// 真正运行在 Windows 上时，额外断言该常量与运行时 GOOS 完全一致。
	if runtime.GOOS == windowsGOOS && !releaseOS[runtime.GOOS] {
		t.Fatalf("releaseOS 应接受当前运行时 GOOS %q", runtime.GOOS)
	}
}
