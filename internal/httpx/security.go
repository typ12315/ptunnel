package httpx

import (
	"github.com/gin-gonic/gin"
)

// securityCSP 管理台 SPA 使用的保守内容安全策略。
//
// 经检查 internal/server/web/dist/index.html，前端仅通过 module 方式从
// /assets 加载外部 JS 与 CSS，没有内联 <script>；Vue 3 + Element Plus
// 在运行时注入内联样式，因此 style-src 必须保留 'unsafe-inline'，其余
// 指令维持最小权限。img-src 允许 data: 以兼容内联图标。
const securityCSP = "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'"

// SecurityHeaders 返回写入常见安全响应头的中间件。
//
// 设置 X-Content-Type-Options、X-Frame-Options、Referrer-Policy、
// Cross-Origin-Opener-Policy 以及内容安全策略 content-security-policy，
// 且不破坏内嵌的 Vue 管理台。
func SecurityHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		h := c.Writer.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Content-Security-Policy", securityCSP)
		c.Next()
	}
}
