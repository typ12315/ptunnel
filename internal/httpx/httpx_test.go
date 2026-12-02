package httpx

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// newTestRouter 创建启用测试模式的 Gin 引擎，避免输出调试日志。
func newTestRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	return gin.New()
}

// decodeLogLines 把 slog JSON 输出按行解析为字段映射。
func decodeLogLines(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	trimmed := strings.TrimSpace(buf.String())
	if trimmed == "" {
		return nil
	}
	lines := strings.Split(trimmed, "\n")
	out := make([]map[string]any, 0, len(lines))
	for _, line := range lines {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("解析日志失败: %v, 原始行: %q", err, line)
		}
		out = append(out, m)
	}
	return out
}

func TestRequestID(t *testing.T) {
	cases := []struct {
		name    string
		header  string
		set     bool
		wantRaw bool // 是否应原样保留入站值
	}{
		{name: "有效入站值保留", header: "abc-123_XY.z", set: true, wantRaw: true},
		{name: "空值替换", header: "", set: true, wantRaw: false},
		{name: "超长替换", header: strings.Repeat("a", 65), set: true, wantRaw: false},
		{name: "CRLF 替换", header: "abc\r\nX-Injected: 1", set: true, wantRaw: false},
		{name: "空格替换", header: "has space", set: true, wantRaw: false},
		{name: "非 ASCII 替换", header: "请求-abc", set: true, wantRaw: false},
		{name: "缺失头生成", header: "", set: false, wantRaw: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newTestRouter()
			r.Use(RequestID())
			var ginID, ctxID string
			r.GET("/", func(c *gin.Context) {
				ginID = RequestIDFromGin(c)
				ctxID = RequestIDFromContext(c.Request.Context())
				c.String(http.StatusOK, "ok")
			})

			req := httptest.NewRequest(http.MethodGet, "/", nil)
			if tc.set {
				req.Header.Set(requestIDHeader, tc.header)
			}
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			got := rec.Header().Get(requestIDHeader)
			if got == "" {
				t.Fatal("响应头缺少 X-Request-ID")
			}
			if ginID != got || ctxID != got {
				t.Fatalf("请求 ID 不一致: header=%q gin=%q ctx=%q", got, ginID, ctxID)
			}
			if !requestIDPattern.MatchString(got) {
				t.Fatalf("生成的请求 ID 不合法: %q", got)
			}

			if tc.wantRaw {
				if got != tc.header {
					t.Fatalf("合法入站值被改写: got=%q want=%q", got, tc.header)
				}
			} else {
				if tc.set && got == tc.header {
					t.Fatalf("非法入站值未被替换: %q", got)
				}
				if len(got) != 32 {
					t.Fatalf("随机请求 ID 期望 32 位十六进制, got=%q(len=%d)", got, len(got))
				}
			}
		})
	}
}

func TestRequestIDHelpersNil(t *testing.T) {
	if got := RequestIDFromContext(nil); got != "" {
		t.Fatalf("nil context 期望空串, got=%q", got)
	}
	if got := RequestIDFromGin(nil); got != "" {
		t.Fatalf("nil gin.Context 期望空串, got=%q", got)
	}
}

func TestAccessLog(t *testing.T) {
	cases := []struct {
		name       string
		path       string
		query      string
		handler    gin.HandlerFunc
		wantStatus int
		wantLevel  string
		wantBytes  int
	}{
		{
			name:       "2xx 记 Info",
			path:       "/ok",
			handler:    func(c *gin.Context) { c.String(http.StatusOK, "hello") },
			wantStatus: http.StatusOK,
			wantLevel:  "INFO",
			wantBytes:  5,
		},
		{
			name:       "4xx 记 Warn",
			path:       "/bad",
			handler:    func(c *gin.Context) { c.String(http.StatusBadRequest, "bad") },
			wantStatus: http.StatusBadRequest,
			wantLevel:  "WARN",
			wantBytes:  3,
		},
		{
			name:       "5xx 记 Error",
			path:       "/boom",
			handler:    func(c *gin.Context) { c.String(http.StatusInternalServerError, "boom") },
			wantStatus: http.StatusInternalServerError,
			wantLevel:  "ERROR",
			wantBytes:  4,
		},
		{
			name:       "查询串单独记录",
			path:       "/ok",
			query:      "token=secret",
			handler:    func(c *gin.Context) { c.String(http.StatusOK, "hello") },
			wantStatus: http.StatusOK,
			wantLevel:  "INFO",
			wantBytes:  5,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))

			r := newTestRouter()
			r.Use(RequestID(), AccessLog(logger))
			r.GET(tc.path, tc.handler)

			target := tc.path
			if tc.query != "" {
				target += "?" + tc.query
			}
			req := httptest.NewRequest(http.MethodGet, target, nil)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("状态码 got=%d want=%d", rec.Code, tc.wantStatus)
			}

			lines := decodeLogLines(t, &buf)
			if len(lines) != 1 {
				t.Fatalf("期望 1 条日志, got=%d", len(lines))
			}
			m := lines[0]

			if m["level"] != tc.wantLevel {
				t.Errorf("日志级别 got=%v want=%s", m["level"], tc.wantLevel)
			}
			if m["msg"] != "request" {
				t.Errorf("日志消息 got=%v", m["msg"])
			}
			if m["method"] != http.MethodGet {
				t.Errorf("method got=%v", m["method"])
			}
			if m["path"] != tc.path {
				t.Errorf("path got=%v want=%s", m["path"], tc.path)
			}
			if status, ok := m["status"].(float64); !ok || int(status) != tc.wantStatus {
				t.Errorf("status got=%v want=%d", m["status"], tc.wantStatus)
			}
			if n, ok := m["bytes"].(float64); !ok || int(n) != tc.wantBytes {
				t.Errorf("bytes got=%v want=%d", m["bytes"], tc.wantBytes)
			}
			if _, ok := m["latency_ms"].(float64); !ok {
				t.Errorf("latency_ms 缺失或类型错误: %v", m["latency_ms"])
			}
			if m["client_ip"] == "" {
				t.Error("client_ip 为空")
			}
			if m["request_id"] != rec.Header().Get(requestIDHeader) {
				t.Errorf("request_id got=%v", m["request_id"])
			}

			if tc.query != "" {
				if m["query"] != tc.query {
					t.Errorf("query got=%v want=%s", m["query"], tc.query)
				}
				if strings.Contains(m["path"].(string), "?") {
					t.Errorf("path 不应包含查询串: %v", m["path"])
				}
			} else if _, exists := m["query"]; exists {
				t.Errorf("空查询串不应产生 query 属性: %v", m["query"])
			}
		})
	}
}

func TestAccessLogUser(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))

	r := newTestRouter()
	r.Use(RequestID(), AccessLog(logger))
	r.GET("/me", func(c *gin.Context) {
		c.Set(gin.AuthUserKey, "alice")
		c.String(http.StatusOK, "ok")
	})

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/me", nil))

	lines := decodeLogLines(t, &buf)
	if len(lines) != 1 {
		t.Fatalf("期望 1 条日志, got=%d", len(lines))
	}
	if lines[0]["user"] != "alice" {
		t.Fatalf("user got=%v want=alice", lines[0]["user"])
	}
}

func TestAccessLogNilLogger(t *testing.T) {
	r := newTestRouter()
	r.Use(AccessLog(nil))
	r.GET("/", func(c *gin.Context) { c.String(http.StatusOK, "ok") })

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 got=%d", rec.Code)
	}
}

func TestCORS(t *testing.T) {
	const allowedOrigin = "https://admin.example.com"

	cases := []struct {
		name          string
		method        string
		origin        string
		wantStatus    int
		wantACAO      string
		wantPreflight bool
	}{
		{name: "允许来源回显", method: http.MethodGet, origin: allowedOrigin, wantStatus: http.StatusOK, wantACAO: allowedOrigin},
		{name: "拒绝来源无 CORS 头", method: http.MethodGet, origin: "https://evil.example.com", wantStatus: http.StatusOK, wantACAO: ""},
		{name: "无来源无 CORS 头", method: http.MethodGet, origin: "", wantStatus: http.StatusOK, wantACAO: ""},
		{name: "允许来源预检 204", method: http.MethodOptions, origin: allowedOrigin, wantStatus: http.StatusNoContent, wantACAO: allowedOrigin, wantPreflight: true},
		{name: "拒绝来源预检仍 204", method: http.MethodOptions, origin: "https://evil.example.com", wantStatus: http.StatusNoContent, wantACAO: ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newTestRouter()
			r.Use(CORS([]string{allowedOrigin}))
			r.Any("/resource", func(c *gin.Context) { c.String(http.StatusOK, "ok") })

			req := httptest.NewRequest(tc.method, "/resource", nil)
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if tc.method == http.MethodOptions {
				req.Header.Set("Access-Control-Request-Method", http.MethodGet)
			}
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("状态码 got=%d want=%d", rec.Code, tc.wantStatus)
			}
			if got := rec.Header().Get("Access-Control-Allow-Origin"); got != tc.wantACAO {
				t.Fatalf("ACAO got=%q want=%q", got, tc.wantACAO)
			}
			if !strings.Contains(rec.Header().Get("Vary"), "Origin") {
				t.Fatalf("Vary 缺少 Origin: %q", rec.Header().Get("Vary"))
			}

			if tc.wantPreflight {
				if methods := rec.Header().Get("Access-Control-Allow-Methods"); !strings.Contains(methods, http.MethodGet) {
					t.Errorf("Allow-Methods got=%q", methods)
				}
				if rec.Header().Get("Access-Control-Allow-Headers") == "" {
					t.Error("Allow-Headers 为空")
				}
				if rec.Header().Get("Access-Control-Max-Age") == "" {
					t.Error("Max-Age 为空")
				}
			}
			if tc.wantACAO == "" && rec.Header().Get("Access-Control-Allow-Origin") == "*" {
				t.Fatal("不应输出通配符 *")
			}
		})
	}
}

func TestValidateCORSOrigins(t *testing.T) {
	cases := []struct {
		name       string
		origins    []string
		production bool
		wantErr    bool
	}{
		{name: "空列表合法", origins: nil},
		{name: "合法 https", origins: []string{"https://admin.example.com"}},
		{name: "通配符拒绝", origins: []string{"*"}, wantErr: true},
		{name: "内嵌通配符拒绝", origins: []string{"https://*.example.com"}, wantErr: true},
		{name: "空项拒绝", origins: []string{"  "}, wantErr: true},
		{name: "非 http(s) 拒绝", origins: []string{"ftp://example.com"}, wantErr: true},
		{name: "缺少 scheme 拒绝", origins: []string{"example.com"}, wantErr: true},
		{name: "非法 URL 拒绝", origins: []string{"http://[::1"}, wantErr: true},
		{name: "含路径拒绝", origins: []string{"https://example.com/admin"}, wantErr: true},
		{name: "生产拒绝明文非回环", origins: []string{"http://example.com"}, production: true, wantErr: true},
		{name: "生产允许 https", origins: []string{"https://example.com"}, production: true},
		{name: "生产允许回环 http", origins: []string{"http://127.0.0.1:9443"}, production: true},
		{name: "生产允许 localhost", origins: []string{"http://localhost:9443"}, production: true},
		{name: "生产允许 IPv6 回环", origins: []string{"http://[::1]:9443"}, production: true},
		{name: "非生产允许明文", origins: []string{"http://example.com"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateCORSOrigins(tc.origins, tc.production)
			if tc.wantErr && err == nil {
				t.Fatal("期望返回错误，实际为 nil")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("期望无错误，实际: %v", err)
			}
		})
	}
}

func TestBodyLimit(t *testing.T) {
	cases := []struct {
		name       string
		limit      int64
		body       string
		wantStatus int
		wantMaxErr bool
	}{
		{name: "限内通过", limit: 10, body: "hello", wantStatus: http.StatusOK, wantMaxErr: false},
		{name: "超限触发 MaxBytesError", limit: 10, body: strings.Repeat("a", 20), wantStatus: http.StatusRequestEntityTooLarge, wantMaxErr: true},
		{name: "零值禁用限制", limit: 0, body: strings.Repeat("a", 20), wantStatus: http.StatusOK, wantMaxErr: false},
		{name: "负值禁用限制", limit: -1, body: strings.Repeat("a", 20), wantStatus: http.StatusOK, wantMaxErr: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newTestRouter()
			r.Use(BodyLimit(tc.limit))
			r.POST("/echo", func(c *gin.Context) {
				body, err := io.ReadAll(c.Request.Body)
				if err != nil {
					var maxErr *http.MaxBytesError
					if errors.As(err, &maxErr) {
						c.JSON(http.StatusRequestEntityTooLarge, gin.H{"max_bytes": maxErr.Limit})
						return
					}
					c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
					return
				}
				c.JSON(http.StatusOK, gin.H{"len": len(body)})
			})

			req := httptest.NewRequest(http.MethodPost, "/echo", strings.NewReader(tc.body))
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("状态码 got=%d want=%d body=%s", rec.Code, tc.wantStatus, rec.Body.String())
			}

			var payload map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
				t.Fatalf("解析响应失败: %v", err)
			}
			if tc.wantMaxErr {
				if _, ok := payload["max_bytes"]; !ok {
					t.Fatalf("期望处理器识别 *http.MaxBytesError, got=%v", payload)
				}
			} else if n, ok := payload["len"].(float64); !ok || int(n) != len(tc.body) {
				t.Fatalf("期望完整读取 %d 字节, got=%v", len(tc.body), payload)
			}
		})
	}
}

func TestSecurityHeaders(t *testing.T) {
	const wantCSP = "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'"

	r := newTestRouter()
	r.Use(SecurityHeaders())
	r.GET("/", func(c *gin.Context) { c.String(http.StatusOK, "ok") })

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	want := map[string]string{
		"X-Content-Type-Options":     "nosniff",
		"X-Frame-Options":            "DENY",
		"Referrer-Policy":            "no-referrer",
		"Cross-Origin-Opener-Policy": "same-origin",
		"Content-Security-Policy":    wantCSP,
	}
	for key, value := range want {
		if got := rec.Header().Get(key); got != value {
			t.Errorf("%s got=%q want=%q", key, got, value)
		}
	}
}

func TestRecovery(t *testing.T) {
	t.Run("panic 返回通用 500 且日志含堆栈", func(t *testing.T) {
		var buf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&buf, nil))

		r := newTestRouter()
		r.Use(RequestID(), Recovery(logger))
		r.GET("/panic", func(c *gin.Context) {
			panic("boom secret panic")
		})

		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/panic", nil))

		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("状态码 got=%d want=500", rec.Code)
		}

		var resp struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("响应不是合法 JSON: %v body=%s", err, rec.Body.String())
		}
		if resp.Code != "internal_error" {
			t.Errorf("code got=%q", resp.Code)
		}
		if resp.Message != "内部服务器错误" {
			t.Errorf("message got=%q", resp.Message)
		}

		body := rec.Body.String()
		for _, leak := range []string{"boom", "panic", "goroutine", "stack"} {
			if strings.Contains(strings.ToLower(body), leak) {
				t.Fatalf("响应泄露了 panic 细节 %q: %s", leak, body)
			}
		}

		logs := buf.String()
		if !strings.Contains(logs, "ERROR") {
			t.Errorf("日志缺少 Error 级别: %s", logs)
		}
		if !strings.Contains(logs, "goroutine") {
			t.Errorf("日志缺少堆栈: %s", logs)
		}
		if !strings.Contains(logs, "boom secret panic") {
			t.Errorf("日志缺少 panic 值: %s", logs)
		}
	})

	t.Run("nil logger 仍恢复", func(t *testing.T) {
		r := newTestRouter()
		r.Use(Recovery(nil))
		r.GET("/panic", func(c *gin.Context) { panic("x") })

		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/panic", nil))
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("状态码 got=%d", rec.Code)
		}
	})

	t.Run("正常请求透传", func(t *testing.T) {
		r := newTestRouter()
		r.Use(Recovery(nil))
		r.GET("/", func(c *gin.Context) { c.String(http.StatusOK, "ok") })

		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		if rec.Code != http.StatusOK || rec.Body.String() != "ok" {
			t.Fatalf("透传失败: code=%d body=%q", rec.Code, rec.Body.String())
		}
	})
}
