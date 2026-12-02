// Package httpx 提供管理面 HTTPS 服务可复用的 Gin 中间件。
//
// 所有中间件均为无全局状态的纯函数：每次调用返回独立的闭包，可安全地
// 并发用于同一个或多个 gin.Engine。
package httpx

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"regexp"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	// requestIDHeader 请求 ID 的传输头。
	requestIDHeader = "X-Request-ID"
	// requestIDKey 请求 ID 在 gin.Context 中的键名。
	requestIDKey = "request_id"
)

// requestIDCtxKey 请求 ID 在 context.Context 中的私有类型键，避免与其他包冲突。
type requestIDCtxKey struct{}

// requestIDPattern 合法的入站请求 ID：1-64 位字母、数字、点、下划线、连字符。
// 该约束可排除 CR/LF、空格与非 ASCII 字符，防止日志或响应头注入。
var requestIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// RequestID 返回注入并传播请求 ID 的中间件。
//
// 入站 X-Request-ID 仅在匹配 ^[A-Za-z0-9._-]{1,64}$ 时沿用，否则用
// crypto/rand 生成 16 字节随机数并十六进制编码。有效 ID 会回写到响应头
// X-Request-ID，并同时存入 gin.Context（键 "request_id"）与请求的
// context.Context（私有类型键），供后续日志与下游调用读取。
func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := c.GetHeader(requestIDHeader)
		if !requestIDPattern.MatchString(id) {
			id = newRequestID()
		}
		c.Set(requestIDKey, id)
		if c.Request != nil {
			ctx := context.WithValue(c.Request.Context(), requestIDCtxKey{}, id)
			c.Request = c.Request.WithContext(ctx)
		}
		c.Header(requestIDHeader, id)
		c.Next()
	}
}

// RequestIDFromContext 从标准库 context 中读取请求 ID，不存在时返回空串。
func RequestIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	id, _ := ctx.Value(requestIDCtxKey{}).(string)
	return id
}

// RequestIDFromGin 从 gin.Context 中读取请求 ID，不存在时返回空串。
func RequestIDFromGin(c *gin.Context) string {
	if c == nil {
		return ""
	}
	return c.GetString(requestIDKey)
}

// newRequestID 生成 16 字节随机数的十六进制串。
// crypto/rand 在现代平台上几乎不会失败；若失败则退化为纳秒时间戳，
// 以保证仍返回符合 requestIDPattern 的合法 ID。
func newRequestID() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err == nil {
		return hex.EncodeToString(buf[:])
	}
	return strconv.FormatUint(uint64(time.Now().UnixNano()), 16)
}
