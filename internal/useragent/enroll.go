package useragent

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"strings"
	"time"

	"ptunnel/internal/config"
	"ptunnel/internal/pki"
)

// ensureCert 保证本机有可用的用户端证书：不存在则注册，快过期则续期。
func (a *Agent) ensureCert(cfg *config.UserConfig) error {
	if fileExists(cfg.Server.Cert) && fileExists(cfg.Server.Key) {
		if !userCertNeedsRenew(cfg) {
			return nil
		}
		if err := a.renewCert(cfg); err != nil {
			a.log.Warn("证书续期失败，继续使用旧证书", "err", err)
			a.addEvent("warn", "证书续期失败，继续使用旧证书: "+err.Error())
		}
		return nil
	}
	return a.enroll(cfg)
}

func userCertNeedsRenew(cfg *config.UserConfig) bool {
	pair, err := tls.LoadX509KeyPair(cfg.Server.Cert, cfg.Server.Key)
	if err != nil || len(pair.Certificate) == 0 {
		return true
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return true
	}
	return time.Until(leaf.NotAfter) < 30*24*time.Hour
}

// enroll 使用一次性令牌注册并落地证书。
func (a *Agent) enroll(cfg *config.UserConfig) error {
	token := strings.TrimSpace(cfg.Server.EnrollToken)
	if token == "" {
		return fmt.Errorf("未注册且没有注册令牌，请在控制台填写服务端地址与注册令牌")
	}
	name := cfg.Server.Name
	if name == "" {
		name = "user"
	}
	keyTmp := cfg.Server.Key + ".new"
	csr, err := pki.GenerateCSR(keyTmp, name)
	if err != nil {
		return fmt.Errorf("生成密钥失败: %w", err)
	}
	body, _ := json.Marshal(map[string]string{
		"token": token, "name": name, "csr": string(csr),
		"version": a.version, "os": runtime.GOOS, "arch": runtime.GOARCH,
	})
	client, err := a.enrollHTTPClient(cfg)
	if err != nil {
		return err
	}
	a.setState(StateRegistering, "")
	a.addEvent("info", "正在注册用户端: "+cfg.Server.Addr)
	resp, err := client.Post("https://"+cfg.Server.Addr+"/api/enroll", "application/json", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("注册请求失败: %w", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("注册失败(%d): %s", resp.StatusCode, extractErrText(data))
	}
	var out struct {
		ClientID string `json:"client_id"`
		Cert     string `json:"cert"`
		CA       string `json:"ca"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return fmt.Errorf("解析注册响应失败: %w", err)
	}
	if err := pki.WritePEM(cfg.Server.Cert, []byte(out.Cert), 0o644); err != nil {
		return err
	}
	if err := renameFile(keyTmp, cfg.Server.Key); err != nil {
		return err
	}
	if cfg.Server.CA != "" && out.CA != "" {
		_ = pki.WritePEM(cfg.Server.CA, []byte(out.CA), 0o644)
	}
	a.setClientID(out.ClientID)
	// 令牌用后即焚，避免留在磁盘上
	cfg.Server.EnrollToken = ""
	a.persistServer(cfg.Server.Addr, "", cfg.Server.Name)
	a.addEvent("info", "注册成功，client_id="+out.ClientID)
	a.log.Info("注册成功", "client_id", out.ClientID, "server", cfg.Server.Addr)
	return nil
}

func (a *Agent) renewCert(cfg *config.UserConfig) error {
	keyTmp := cfg.Server.Key + ".new"
	cn := cfg.Server.Name
	if cn == "" {
		cn = "user"
	}
	csr, err := pki.GenerateCSR(keyTmp, cn)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(map[string]string{"csr": string(csr)})
	client, err := a.enrollHTTPClient(cfg)
	if err != nil {
		return err
	}
	resp, err := client.Post("https://"+cfg.Server.Addr+"/api/client/cert/renew", "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("续期失败(%d): %s", resp.StatusCode, extractErrText(data))
	}
	var out struct {
		Cert string `json:"cert"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return err
	}
	if err := pki.WritePEM(cfg.Server.Cert, []byte(out.Cert), 0o644); err != nil {
		return err
	}
	return renameFile(keyTmp, cfg.Server.Key)
}

// enrollHTTPClient 构造注册/续期用的 HTTP 客户端（不校验证书主机名，按 CA 或指纹校验）。
func (a *Agent) enrollHTTPClient(cfg *config.UserConfig) (*http.Client, error) {
	return a.certHTTPClient(cfg, 20*time.Second)
}

// certHTTPClient 构造携带用户端证书的 HTTP 客户端，timeout 由调用方按用途指定。
func (a *Agent) certHTTPClient(cfg *config.UserConfig, timeout time.Duration) (*http.Client, error) {
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if fp := cfg.Server.Fingerprint; fp != "" {
		want := strings.ToLower(strings.TrimPrefix(fp, "sha256:"))
		tlsCfg.InsecureSkipVerify = true
		tlsCfg.VerifyPeerCertificate = func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			if len(rawCerts) == 0 {
				return fmt.Errorf("服务端未提供证书")
			}
			sum := sha256.Sum256(rawCerts[0])
			if hex.EncodeToString(sum[:]) != want {
				return fmt.Errorf("服务端证书指纹不匹配")
			}
			return nil
		}
	} else if pool, err := loadUserPool(cfg.Server.CA); err == nil {
		tlsCfg.RootCAs = pool
	} else {
		tlsCfg.InsecureSkipVerify = true
		a.log.Warn("未找到 CA 证书，注册阶段跳过服务端校验")
	}
	if cert, err := tls.LoadX509KeyPair(cfg.Server.Cert, cfg.Server.Key); err == nil {
		tlsCfg.Certificates = []tls.Certificate{cert}
	}
	transport := &http.Transport{TLSClientConfig: tlsCfg}
	return &http.Client{Transport: transport, Timeout: timeout}, nil
}

func loadUserPool(caPath string) (*x509.CertPool, error) {
	if caPath == "" {
		return nil, fmt.Errorf("未配置 CA 路径")
	}
	b, err := os.ReadFile(caPath)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(b) {
		return nil, fmt.Errorf("CA 证书解析失败")
	}
	return pool, nil
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

// certCommonName 从已有证书读取 CN（即服务端登记的客户端 ID）。
func certCommonName(certPath string) string {
	b, err := os.ReadFile(certPath)
	if err != nil {
		return ""
	}
	block, _ := pem.Decode(b)
	if block == nil {
		return ""
	}
	leaf, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return ""
	}
	return leaf.Subject.CommonName
}

func renameFile(src, dst string) error {
	if err := os.Remove(dst); err != nil && !os.IsNotExist(err) {
		return err
	}
	return os.Rename(src, dst)
}

func extractErrText(data []byte) string {
	var e struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(data, &e) == nil && e.Message != "" {
		return e.Message
	}
	return strings.TrimSpace(string(data))
}
