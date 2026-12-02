package httpx

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// BodyLimit 返回限制请求体大小的中间件。
//
// 使用 http.MaxBytesReader 包装 c.Request.Body；maxBytes <= 0 时不做限制。
// 当请求体超过上限时，处理器读取 Body 会得到 *http.MaxBytesError。处理器
// 应通过 errors.As 识别该错误并返回 http.StatusRequestEntityTooLarge（413）；
// 本中间件本身不写响应，以便处理器决定错误响应的具体格式。
func BodyLimit(maxBytes int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		if maxBytes <= 0 || c.Request == nil || c.Request.Body == nil {
			c.Next()
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBytes)
		c.Next()
	}
}
