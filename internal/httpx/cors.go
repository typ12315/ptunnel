package httpx

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"
)

const (
	corsAllowMethods = "GET, POST, PUT, PATCH, DELETE, OPTIONS"
	corsAllowHeaders = "Authorization, Content-Type, X-Request-ID, X-CSRF-Token"
	corsMaxAge       = "600"
)

// CORS 返回基于显式白名单的跨域中间件。
//
// 仅当请求 Origin 与 allowedOrigins 中某一项完全相等时才回显该 Origin，
// 并附加允许的方法、请求头与预检缓存时间；绝不输出 "*"。对 OPTIONS 预检
// 统一返回 204。未授权来源不添加任何 CORS 响应头（也不返回 403），由浏览器
// 自行拦截。所有响应都会追加 Vary: Origin。
func CORS(allowedOrigins []string) gin.HandlerFunc {
	allowed := make(map[string]struct{}, len(allowedOrigins))
	for _, o := range allowedOrigins {
		o = strings.TrimSpace(o)
		if o == "" || o == "*" {
			continue
		}
		allowed[o] = struct{}{}
	}

	return func(c *gin.Context) {
		origin := c.GetHeader("Origin")
		h := c.Writer.Header()
		h.Add("Vary", "Origin")

		ok := false
		if origin != "" {
			_, ok = allowed[origin]
		}
		if ok {
			h.Set("Access-Control-Allow-Origin", origin)
		}

		if c.Request.Method == http.MethodOptions {
			if ok {
				h.Set("Access-Control-Allow-Methods", corsAllowMethods)
				h.Set("Access-Control-Allow-Headers", corsAllowHeaders)
				h.Set("Access-Control-Max-Age", corsMaxAge)
			}
			c.AbortWithStatus(http.StatusNoContent)
			return
		}

		c.Next()
	}
}

// ValidateCORSOrigins 校验跨域来源白名单配置。
//
// 拒绝空项、包含 "*" 的通配符、非法 URL、非 http(s) 协议以及缺少主机的项。
// production 为 true 时，额外拒绝非回环主机的 http:// 来源，避免生产环境
// 通过明文来源泄露凭据。
func ValidateCORSOrigins(origins []string, production bool) error {
	for i, raw := range origins {
		o := strings.TrimSpace(raw)
		if o == "" {
			return fmt.Errorf("cors: 第 %d 项为空", i+1)
		}
		if strings.Contains(o, "*") {
			return fmt.Errorf("cors: 第 %d 项不允许通配符 %q", i+1, o)
		}
		u, err := url.Parse(o)
		if err != nil {
			return fmt.Errorf("cors: 第 %d 项不是合法 URL: %w", i+1, err)
		}
		scheme := strings.ToLower(u.Scheme)
		if scheme != "http" && scheme != "https" {
			return fmt.Errorf("cors: 第 %d 项仅支持 http/https，实际为 %q", i+1, u.Scheme)
		}
		if u.Host == "" {
			return fmt.Errorf("cors: 第 %d 项缺少主机名", i+1)
		}
		if u.Path != "" && u.Path != "/" {
			return fmt.Errorf("cors: 第 %d 项不应包含路径", i+1)
		}
		if u.RawQuery != "" || u.Fragment != "" {
			return fmt.Errorf("cors: 第 %d 项不应包含查询串或片段", i+1)
		}
		if production && scheme == "http" && !isLoopbackHost(u.Hostname()) {
			return fmt.Errorf("cors: 生产环境不允许非回环的明文来源 %q", o)
		}
	}
	return nil
}

// isLoopbackHost 判断主机是否为 localhost 或回环 IP。
func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
