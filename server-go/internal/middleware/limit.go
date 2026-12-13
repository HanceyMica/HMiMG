package middleware

import (
	"net/http"

	"hmimg-server-go/internal/ratelimit"

	"github.com/gin-gonic/gin"
)

// IPRateLimit 基于客户端 IP 的固定窗口限流中间件
//
// 使用方式：router.POST("/login", middleware.IPRateLimit(limiter), handler)
//
// 参数：
//   - limiter: 固定窗口限流器实例（按路由维度复用）
func IPRateLimit(limiter *ratelimit.FixedWindow) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !limiter.Allow(c.ClientIP()) {
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": "Too many requests"})
			return
		}
		c.Next()
	}
}

// MaxBody 限制请求体大小（字节），超限后 multipart 解析将返回
// "http: request body too large" 错误，由处理器转换为 413 响应
//
// 使用方式：router.POST("/upload", middleware.MaxBody(limit), handler)
//
// 参数：
//   - limit: 请求体最大字节数；<= 0 时不限制
func MaxBody(limit int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		if limit > 0 && c.Request.Body != nil {
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		}
		c.Next()
	}
}
