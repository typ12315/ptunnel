package api

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"ptunnel/internal/httpx"
)

// codeInternalError 服务端内部故障的统一响应码。
// 前端只展示 message，不对 code 做分支；这里沿用既有的 db_error 约定。
const codeInternalError = "db_error"

// requestID 返回当前请求的请求 ID。
// 未挂载请求 ID 中间件时 httpx.RequestIDFromGin 会安全返回空串，不会 panic。
func requestID(c *gin.Context) string {
	return httpx.RequestIDFromGin(c)
}

// reqIDOrDash 返回请求 ID，缺失时用 "-" 占位，避免日志出现空字段。
func reqIDOrDash(c *gin.Context) string {
	if id := requestID(c); id != "" {
		return id
	}
	return "-"
}

// requestMeta 返回 request_id / method / path 三个通用日志字段。
func requestMeta(c *gin.Context) []any {
	method, path := "", ""
	if c != nil && c.Request != nil {
		method = c.Request.Method
		path = c.Request.URL.Path
	}
	return []any{
		"request_id", reqIDOrDash(c),
		"method", method,
		"path", path,
	}
}

// logError 记录服务端错误日志，统一附带 request_id / method / path 与底层错误。
// attrs 为额外的结构化字段（如 op、client、proxy），按 k-v 交替传入；不要放敏感信息。
func (s *Server) logError(c *gin.Context, msg string, err error, attrs ...any) {
	fields := requestMeta(c)
	fields = append(fields, attrs...)
	fields = append(fields, "err", err)
	s.log.Error(msg, fields...)
}

// logWarn 记录非致命错误（如向离线客户端下发配置失败），不影响接口返回。
func (s *Server) logWarn(c *gin.Context, msg string, err error, attrs ...any) {
	fields := requestMeta(c)
	fields = append(fields, attrs...)
	fields = append(fields, "err", err)
	s.log.Warn(msg, fields...)
}

// failInternal 记录内部错误并返回 500 与通用中文提示。
// 响应体只包含 publicMsg，绝不包含 err.Error() 等底层细节，避免泄露实现信息。
func (s *Server) failInternal(c *gin.Context, err error, publicMsg string) {
	s.failInternalWith(c, http.StatusInternalServerError, codeInternalError, publicMsg, err)
}

// failInternalWith 在保留既有 HTTP 状态码与错误码的前提下，统一记录日志并脱敏。
// 用于需要沿用既有 code（如 invalid_csr、save_failed）的内部故障路径，
// 以便前端仍能拿到原有语义，同时底层错误只进服务端日志。
func (s *Server) failInternalWith(c *gin.Context, status int, code, publicMsg string, err error, attrs ...any) {
	s.logError(c, "接口处理失败", err, attrs...)
	fail(c, status, code, publicMsg)
}
