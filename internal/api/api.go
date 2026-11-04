// Package api 实现 MySQL 管理面板的 HTTP 接口（基于 Gin）。
// 所有接口统一返回 {"ok":bool,"msg":...,"data":...}，前端据此判断业务成败。
package api

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"

	"github.com/kouleen/mysql-admin/internal/conn"
)

const sessionCookie = "ma_session"

type API struct {
	manager *conn.Manager
}

func New(m *conn.Manager) *API {
	// 禁止 JSON 请求体中出现结构体未定义的字段，避免前端误传被静默忽略。
	binding.EnableDecoderDisallowUnknownFields = true
	return &API{manager: m}
}

// Register 挂载全部 API 路由到 gin 引擎。
func (a *API) Register(r *gin.Engine) {
	g := r.Group("/api")
	g.POST("/session", a.login)            // 建立连接
	g.GET("/session", a.sessionInfo)       // 当前连接信息
	g.DELETE("/session", a.logout)         // 断开连接
	g.GET("/databases", a.databases)       // 数据库列表
	g.POST("/databases", a.createDatabase) // 新建数据库
	g.GET("/tables", a.tables)             // 指定库的表列表
	g.GET("/columns", a.columns)           // 列 + 索引元数据
	g.GET("/rows", a.listRows)             // 分页浏览数据
	g.POST("/rows", a.insertRow)           // 插入行
	g.PUT("/rows", a.updateRow)            // 按主键更新行
	g.DELETE("/rows", a.deleteRow)         // 按主键删除行
	g.POST("/query", a.execQuery)          // 执行任意 SQL
	g.POST("/truncate", a.truncate)        // 清空表
	g.GET("/server", a.serverStatus)       // 服务器状态
	g.GET("/slow-queries", a.slowQueries)  // 慢查询 Top 列表
	g.GET("/processlist", a.processList)   // 进程列表
}

// ---- 统一响应 ----

func ok(c *gin.Context, data any) {
	c.JSON(http.StatusOK, gin.H{"ok": true, "data": data})
}

func fail(c *gin.Context, status int, msg string) {
	c.JSON(status, gin.H{"ok": false, "msg": msg})
}

func failError(c *gin.Context, status int, err error) {
	fail(c, status, err.Error())
}

// ---- 会话与鉴权 ----

func tokenFromContext(c *gin.Context) string {
	if v, err := c.Cookie(sessionCookie); err == nil && v != "" {
		return v
	}
	// 兜底：允许通过 Authorization 头传递，方便 curl 调试。
	if h := c.GetHeader("Authorization"); strings.HasPrefix(h, "Bearer ") {
		return strings.TrimPrefix(h, "Bearer ")
	}
	return ""
}

// authed 取出当前会话的连接池；未连接时返回 401，前端据此跳回登录页。
func (a *API) authed(c *gin.Context) (*sql.DB, conn.Info, bool) {
	db, info, err := a.manager.Get(tokenFromContext(c))
	if err != nil {
		if errors.Is(err, conn.ErrNotFound) {
			fail(c, http.StatusUnauthorized, err.Error())
		} else {
			failError(c, http.StatusInternalServerError, err)
		}
		c.Abort()
		return nil, conn.Info{}, false
	}
	return db, info, true
}

// decodeBody 解析 JSON 请求体，限制 4MB 并禁止未知字段。
func decodeBody(c *gin.Context, v any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<20)
	if err := c.ShouldBindJSON(v); err != nil {
		fail(c, http.StatusBadRequest, "请求参数解析失败: "+err.Error())
		return false
	}
	return true
}

// quoteIdent 安全地转义库名/表名/列名等标识符，杜绝标识符位置的 SQL 注入。
func quoteIdent(s string) string {
	return "`" + strings.ReplaceAll(s, "`", "``") + "`"
}

func tableExpr(database, table string) string {
	return quoteIdent(database) + "." + quoteIdent(table)
}
