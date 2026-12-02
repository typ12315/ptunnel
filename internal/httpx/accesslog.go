package httpx

import (
	"context"
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"
)

// AccessLog 返回结构化访问日志中间件。
//
// 在处理器链执行完成后记录一条日志：method、path（不含查询串）、status、
// latency_ms、bytes、client_ip、request_id，以及已认证的 gin 用户。
// 查询串仅在非空时作为独立的 query 属性记录。日志级别按状态码映射：
// 5xx 为 Error、4xx 为 Warn、其余为 Info。logger 为 nil 时返回空操作中间件。
func AccessLog(logger *slog.Logger) gin.HandlerFunc {
	if logger == nil {
		return func(c *gin.Context) { c.Next() }
	}
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		latency := time.Since(start)

		status := c.Writer.Status()
		size := c.Writer.Size()
		if size < 0 {
			size = 0
		}

		attrs := []slog.Attr{
			slog.String("method", c.Request.Method),
			slog.String("path", c.Request.URL.Path),
			slog.Int("status", status),
			slog.Int64("latency_ms", latency.Milliseconds()),
			slog.Int("bytes", size),
			slog.String("client_ip", c.ClientIP()),
			slog.String("request_id", RequestIDFromGin(c)),
		}
		if q := c.Request.URL.RawQuery; q != "" {
			attrs = append(attrs, slog.String("query", q))
		}
		if user := c.GetString(gin.AuthUserKey); user != "" {
			attrs = append(attrs, slog.String("user", user))
		}

		level := slog.LevelInfo
		switch {
		case status >= 500:
			level = slog.LevelError
		case status >= 400:
			level = slog.LevelWarn
		}

		ctx := context.Background()
		if c.Request != nil {
			ctx = c.Request.Context()
		}
		logger.LogAttrs(ctx, level, "request", attrs...)
	}
}
