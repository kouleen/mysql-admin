// Command mysql-admin 启动一个基于 Gin 的 MySQL 可视化管理面板。
// 前端静态资源通过 go:embed 内嵌，编译产物为单个二进制文件。
package main

import (
	"context"
	"embed"
	"flag"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kouleen/mysql-admin/internal/api"
	"github.com/kouleen/mysql-admin/internal/conn"
)

//go:embed web/*
var webFS embed.FS

func main() {
	addr := flag.String("addr", ":8080", "HTTP 监听地址")
	flag.Parse()

	// 生产环境关闭 gin 的调试日志输出（仍保留自身的访问日志中间件）。
	gin.SetMode(gin.ReleaseMode)

	manager := conn.NewManager()
	handlers := api.New(manager)

	r := gin.New()
	r.Use(gin.Recovery())
	r.Use(accessLog())
	r.Use(securityHeaders())

	handlers.Register(r)

	// 静态资源：从 embed.FS 的 web 子目录提供。
	staticFS, err := fs.Sub(webFS, "web")
	if err != nil {
		log.Fatalf("加载内嵌静态资源失败: %v", err)
	}

	// NoRoute 兜底：未匹配到 API 且非静态文件时回退到 index.html（SPA）。
	r.NoRoute(serveSPA(staticFS))

	srv := &http.Server{
		Addr:              *addr,
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		log.Printf("MySQL 管理面板已启动: http://localhost%s", *addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("服务启动失败: %v", err)
		}
	}()

	// 优雅退出：收到中断信号后停止接收新请求，并等待进行中的请求结束。
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	log.Println("正在关闭服务...")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("强制关闭: %v", err)
	}
	log.Println("已退出")
}

// serveSPA 提供静态资源；请求路径在 embed 中不存在时回退到 index.html。
// 非 GET 请求（如错误方法的 API 调用）不回退 HTML，返回 404 JSON，便于前端排查。
func serveSPA(staticFS fs.FS) gin.HandlerFunc {
	fileServer := http.FileServer(http.FS(staticFS))
	return func(c *gin.Context) {
		if c.Request.Method != http.MethodGet {
			c.JSON(http.StatusNotFound, gin.H{"ok": false, "msg": "接口不存在"})
			return
		}
		path := c.Request.URL.Path
		if path != "/" {
			if _, err := fs.Stat(staticFS, trimSlash(path)); err != nil {
				c.Request.URL.Path = "/"
			}
		}
		fileServer.ServeHTTP(c.Writer, c.Request)
	}
}

func trimSlash(s string) string {
	if len(s) > 0 && s[0] == '/' {
		return s[1:]
	}
	return s
}
