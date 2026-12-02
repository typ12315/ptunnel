package httpx

import (
	"log/slog"
	"net/http"
	"runtime/debug"

	"github.com/gin-gonic/gin"
)

// Recovery 返回 panic 恢复中间件。
//
// 捕获处理器链中的 panic，带堆栈以 Error 级别记录日志，并向客户端返回
// HTTP 500 的通用 JSON 错误；panic 值与堆栈不会泄露给客户端。若响应已
// 开始写出，则仅记录日志并终止后续处理，不会主动关闭底层连接。
func Recovery(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			r := recover()
			if r == nil {
				return
			}

			if logger != nil {
				logger.Error("请求处理发生 panic",
					"panic", r,
					"stack", string(debug.Stack()),
					"method", c.Request.Method,
					"path", c.Request.URL.Path,
					"request_id", RequestIDFromGin(c),
				)
			}

			if c.Writer.Written() {
				c.Abort()
				return
			}
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{
				"code":    "internal_error",
				"message": "内部服务器错误",
			})
		}()

		c.Next()
	}
}
