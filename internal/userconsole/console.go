// Package userconsole 提供用户端的内置本地控制台（仅监听回环地址）。
package userconsole

import (
	"context"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"ptunnel/internal/useragent"
)

//go:embed index.html
var assets embed.FS

// Server 内置控制台 HTTP 服务。
type Server struct {
	ag    *useragent.Agent
	dir   string // 配置目录（用于“打开配置目录”）
	log   *slog.Logger
	token string     // 本机控制台访问令牌
	quit  func()     // 请求当前进程优雅退出（供重复启动提示框使用）
}

// New 创建控制台；token 为本机访问 /api/ 所需的令牌，quit 为空表示不支持远程退出。
func New(ag *useragent.Agent, configDir string, logger *slog.Logger, token string, quit func()) *Server {
	return &Server{ag: ag, dir: configDir, log: logger, token: token, quit: quit}
}

// Handler 返回控制台的路由。
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/status", s.handleStatus)
	mux.HandleFunc("/api/events", s.handleEvents)
	mux.HandleFunc("/api/config", s.handleConfig)
	mux.HandleFunc("/api/reconnect", s.handleReconnect)
	mux.HandleFunc("/api/open-dir", s.handleOpenDir)
	mux.HandleFunc("/api/update/check", s.handleUpdateCheck)
	mux.HandleFunc("/api/update/apply", s.handleUpdateApply)
	mux.HandleFunc("/api/quit", s.handleQuit)
	mux.HandleFunc("/", s.handleIndex)
	return s.guard(mux)
}

// guard 只允许来自回环 Host 的请求，避免 DNS rebinding 与跨站写入。
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		host = strings.Trim(host, "[]")
		if host != "127.0.0.1" && host != "localhost" && host != "::1" {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			header := r.Header.Get("X-Console-Token")
			query := r.URL.Query().Get("token")
			if !tokenEqual(s.token, header) && !tokenEqual(s.token, query) {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"message": "控制台令牌无效"})
				return
			}
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
				http.Error(w, "content-type must be application/json", http.StatusUnsupportedMediaType)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// tokenEqual 使用常量时间比较令牌，空值一律视为无效。
func tokenEqual(want, got string) bool {
	if want == "" || got == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(want), []byte(got)) == 1
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" && r.URL.Path != "/index.html" {
		http.NotFound(w, r)
		return
	}
	b, err := assets.ReadFile("index.html")
	if err != nil {
		http.Error(w, "console not available", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(b)
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": s.ag.Status()})
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	var after int64
	if v := r.URL.Query().Get("after"); v != "" {
		after = parseInt64(v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": s.ag.Events(after)})
}

type configReq struct {
	Addr  string `json:"addr"`
	Token string `json:"token"`
	Name  string `json:"name"`
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req configReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "请求体格式错误"})
		return
	}
	if err := s.ag.ApplyConfig(req.Addr, req.Token, req.Name); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": s.ag.Status()})
}

func (s *Server) handleReconnect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.ag.Reconnect()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleOpenDir(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("explorer", s.dir)
	case "darwin":
		cmd = exec.Command("open", s.dir)
	default:
		cmd = exec.Command("xdg-open", s.dir)
	}
	if err := cmd.Start(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "无法打开目录: " + err.Error()})
		return
	}
	go func() { _ = cmd.Wait() }()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleUpdateCheck 查询服务端是否有适用于本机的升级包。
func (s *Server) handleUpdateCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	info, err := s.ag.CheckUpdate(r.Context())
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"message": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, info)
}

// handleUpdateApply 先检查再在后台下载安装，安装完成后进程会自动重启。
// 立即返回 202，避免控制台页面等待漫长的下载。
func (s *Server) handleUpdateApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	info, err := s.ag.CheckUpdate(r.Context())
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"message": err.Error()})
		return
	}
	if !info.Available {
		writeJSON(w, http.StatusOK, map[string]any{
			"started": false,
			"current": info.Current,
			"message": "当前已是最新版本",
		})
		return
	}
	go func() {
		// 请求返回后 r.Context() 会被取消，升级必须使用独立上下文
		if err := s.ag.ApplyUpdate(context.Background(), *info); err != nil {
			s.log.Warn("在线升级失败", "version", info.Version, "err", err)
		}
	}()
	writeJSON(w, http.StatusAccepted, map[string]any{
		"started": true,
		"version": info.Version,
	})
}

// handleQuit 请求当前进程优雅退出；供「已在运行」提示框中的关闭操作调用。
func (s *Server) handleQuit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	if s.quit != nil {
		// 先返回响应，稍后触发退出，保证调用方能收到结果
		go func() {
			time.Sleep(100 * time.Millisecond)
			s.quit()
		}()
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func parseInt64(s string) int64 {
	var n int64
	for _, c := range s {
		if c < '0' || c > '9' {
			return n
		}
		n = n*10 + int64(c-'0')
	}
	return n
}
