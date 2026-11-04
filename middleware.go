package main

import (
	"log"
	"time"

	"github.com/gin-gonic/gin"
)

// accessLog 访问日志中间件，记录方法、路径、状态码与耗时。
func accessLog() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		log.Printf("%s %s -> %d (%s)",
			c.Request.Method,
			c.Request.URL.RequestURI(),
			c.Writer.Status(),
			time.Since(start).Round(time.Millisecond),
		)
	}
}

// securityHeaders 增加基础安全响应头。
// 面板默认只监听本机或内网，不设置 HSTS，避免反向代理场景下误伤。
func securityHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Writer.Header().Set("X-Content-Type-Options", "nosniff")
		c.Writer.Header().Set("X-Frame-Options", "DENY")
		c.Writer.Header().Set("Referrer-Policy", "same-origin")
		c.Next()
	}
}
