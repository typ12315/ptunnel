package config

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// UserFixedPort 为用户端某个代理记录本地监听端口。
type UserFixedPort struct {
	Proxy     string `yaml:"proxy"`      // 代理名称或代理 ID
	LocalPort int    `yaml:"local_port"` // 本机 127.0.0.1 端口
	// Auto 表示该端口由用户端自动分配后记住，端口被占用时可重新选择；
	// 手工写入的固定端口（Auto=false）被占用时保持报错，不擅自变更。
	Auto bool `yaml:"auto,omitempty"`
}

// UserConfig 用户端配置。证书固定放在配置文件所在目录，不写入 YAML。
type UserConfig struct {
	Server struct {
		Addr        string `yaml:"addr"`
		CA          string `yaml:"-"`
		Fingerprint string `yaml:"fingerprint"`
		Cert        string `yaml:"-"`
		Key         string `yaml:"-"`
		Name        string `yaml:"name"`
		EnrollToken string `yaml:"enroll_token"`
	} `yaml:"server"`

	Tunnel struct {
		ReconnectMin Duration `yaml:"reconnect_min"`
		ReconnectMax Duration `yaml:"reconnect_max"`
		Heartbeat    Duration `yaml:"heartbeat"`
		DialTimeout  Duration `yaml:"dial_timeout"`
		// HalfCloseGrace 一端结束后等待另一方向收尾的时长；0 表示立即关闭。
		HalfCloseGrace Duration `yaml:"half_close_grace"`
	} `yaml:"tunnel"`

	Listen struct {
		Ports []UserFixedPort `yaml:"ports"`
	} `yaml:"listen"`
}

// DefaultUser 返回带默认值的用户端配置。
func DefaultUser() *UserConfig {
	c := &UserConfig{}
	c.Tunnel.ReconnectMin = Duration(time.Second)
	c.Tunnel.ReconnectMax = Duration(30 * time.Second)
	c.Tunnel.Heartbeat = Duration(15 * time.Second)
	c.Tunnel.DialTimeout = Duration(3 * time.Second)
	c.Tunnel.HalfCloseGrace = Duration(500 * time.Millisecond)
	return c
}

// LoadUser 从文件加载用户端配置；文件不存在时返回默认配置（首次启动）。
// 证书路径固定解析到配置文件所在目录。
func LoadUser(path string) (*UserConfig, error) {
	c := DefaultUser()
	b, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("读取用户端配置失败: %w", err)
	}
	if err == nil {
		if err := yaml.Unmarshal(b, c); err != nil {
			return nil, fmt.Errorf("解析用户端配置失败: %w", err)
		}
	}
	dir := filepath.Dir(path)
	c.Server.CA = filepath.Join(dir, "ca.pem")
	c.Server.Cert = filepath.Join(dir, "user.crt")
	c.Server.Key = filepath.Join(dir, "user.key")
	c.Server.Addr = strings.TrimSpace(c.Server.Addr)
	c.Server.Name = strings.TrimSpace(c.Server.Name)
	c.Server.Fingerprint = strings.TrimSpace(c.Server.Fingerprint)
	c.Server.EnrollToken = strings.TrimSpace(c.Server.EnrollToken)
	normalizeUser(c)
	return c, nil
}

func normalizeUser(c *UserConfig) {
	if c.Tunnel.ReconnectMin <= 0 {
		c.Tunnel.ReconnectMin = Duration(time.Second)
	}
	if c.Tunnel.ReconnectMax < c.Tunnel.ReconnectMin {
		c.Tunnel.ReconnectMax = Duration(30 * time.Second)
	}
	if c.Tunnel.Heartbeat <= 0 {
		c.Tunnel.Heartbeat = Duration(15 * time.Second)
	}
	if c.Tunnel.DialTimeout <= 0 {
		c.Tunnel.DialTimeout = Duration(3 * time.Second)
	}
	if c.Tunnel.HalfCloseGrace < 0 {
		c.Tunnel.HalfCloseGrace = 0
	}
}

// ValidateUserAddr 校验服务端地址是否为 host:port。
func ValidateUserAddr(addr string) error {
	if addr == "" {
		return fmt.Errorf("服务端地址不能为空")
	}
	if _, _, err := net.SplitHostPort(addr); err != nil {
		return fmt.Errorf("服务端地址需为 host:port 形式: %w", err)
	}
	return nil
}

// userFile 是写入磁盘的最小配置（证书路径由目录推导，不落盘）。
type userFile struct {
	Server struct {
		Addr        string `yaml:"addr"`
		Fingerprint string `yaml:"fingerprint,omitempty"`
		Name        string `yaml:"name"`
		EnrollToken string `yaml:"enroll_token,omitempty"`
	} `yaml:"server"`
	Listen struct {
		Ports []UserFixedPort `yaml:"ports,omitempty"`
	} `yaml:"listen"`
}

// SaveUser 把配置写入文件（仅保留地址、名称、令牌与本地端口记录）。
func SaveUser(path string, c *UserConfig) error {
	var out userFile
	out.Server.Addr = c.Server.Addr
	out.Server.Fingerprint = c.Server.Fingerprint
	out.Server.Name = c.Server.Name
	out.Server.EnrollToken = c.Server.EnrollToken
	out.Listen.Ports = c.Listen.Ports
	b, err := yaml.Marshal(&out)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}
