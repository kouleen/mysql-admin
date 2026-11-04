package api

import (
	"database/sql"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
)

type loginReq struct {
	Host     string `json:"host"`
	Port     string `json:"port"`
	User     string `json:"user"`
	Password string `json:"password"`
	Database string `json:"database"`
}

// login 校验连接参数并建立会话，token 通过 HttpOnly Cookie 下发。
func (a *API) login(c *gin.Context) {
	var req loginReq
	if !decodeBody(c, &req) {
		return
	}

	token, db, info, err := a.manager.Connect(req.Host, req.Port, req.User, req.Password, req.Database)
	if err != nil {
		// 连接失败属于业务错误（密码错、网络不通），返回 200 + ok:false，前端直接展示 msg。
		failError(c, http.StatusOK, err)
		return
	}

	http.SetCookie(c.Writer, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})

	dbs, err := listDatabases(db)
	if err != nil {
		failError(c, http.StatusInternalServerError, err)
		return
	}
	ok(c, gin.H{"info": info, "databases": dbs})
}

func (a *API) logout(c *gin.Context) {
	a.manager.Close(tokenFromContext(c))
	http.SetCookie(c.Writer, &http.Cookie{
		Name:   sessionCookie,
		Value:  "",
		Path:   "/",
		MaxAge: -1,
	})
	ok(c, nil)
}

func (a *API) sessionInfo(c *gin.Context) {
	db, info, authed := a.authed(c)
	if !authed {
		return
	}
	dbs, err := listDatabases(db)
	if err != nil {
		failError(c, http.StatusInternalServerError, err)
		return
	}
	ok(c, gin.H{"info": info, "databases": dbs})
}

type databaseInfo struct {
	Name   string `json:"name"`
	System bool   `json:"system"`
}

var systemDBs = map[string]bool{
	"information_schema": true,
	"performance_schema": true,
	"mysql":              true,
	"sys":                true,
}

func listDatabases(db *sql.DB) ([]databaseInfo, error) {
	rows, err := db.Query("SHOW DATABASES")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]databaseInfo, 0)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, databaseInfo{Name: name, System: systemDBs[name]})
	}
	return out, rows.Err()
}

func (a *API) databases(c *gin.Context) {
	db, _, authed := a.authed(c)
	if !authed {
		return
	}
	dbs, err := listDatabases(db)
	if err != nil {
		failError(c, http.StatusInternalServerError, err)
		return
	}
	ok(c, dbs)
}

type tableInfo struct {
	Name    string `json:"name"`
	Type    string `json:"type"`    // BASE TABLE / VIEW
	Engine  string `json:"engine"`  // InnoDB ...
	Rows    int64  `json:"rows"`    // 优化器估算行数，可能不精确
	Comment string `json:"comment"` // 表注释
}

func (a *API) tables(c *gin.Context) {
	db, info, authed := a.authed(c)
	if !authed {
		return
	}
	database := c.Query("db")
	if database == "" {
		database = info.Database
	}
	if database == "" {
		fail(c, http.StatusBadRequest, "缺少 db 参数（当前会话未绑定默认数据库）")
		return
	}

	const q = `
SELECT TABLE_NAME, TABLE_TYPE, IFNULL(ENGINE,''), IFNULL(TABLE_ROWS,0), IFNULL(TABLE_COMMENT,'')
  FROM information_schema.TABLES
 WHERE TABLE_SCHEMA = ?
 ORDER BY TABLE_TYPE, TABLE_NAME`

	rows, err := db.Query(q, database)
	if err != nil {
		failError(c, http.StatusInternalServerError, err)
		return
	}
	defer rows.Close()

	tables := make([]tableInfo, 0)
	for rows.Next() {
		var t tableInfo
		if err := rows.Scan(&t.Name, &t.Type, &t.Engine, &t.Rows, &t.Comment); err != nil {
			failError(c, http.StatusInternalServerError, err)
			return
		}
		tables = append(tables, t)
	}
	if err := rows.Err(); err != nil {
		failError(c, http.StatusInternalServerError, err)
		return
	}
	ok(c, tables)
}

func (a *API) columns(c *gin.Context) {
	db, info, authed := a.authed(c)
	if !authed {
		return
	}
	database, table := c.Query("db"), c.Query("table")
	if database == "" {
		database = info.Database
	}
	if table == "" {
		fail(c, http.StatusBadRequest, "缺少 table 参数")
		return
	}

	cols, err := loadColumns(db, database, table)
	if err != nil {
		failError(c, http.StatusInternalServerError, err)
		return
	}
	indexes, err := loadIndexes(db, database, table)
	if err != nil {
		failError(c, http.StatusInternalServerError, err)
		return
	}
	ok(c, gin.H{"columns": cols, "indexes": indexes})
}

type createDBReq struct {
	Name      string `json:"name"`
	Charset   string `json:"charset"`   // 可选，默认不指定让 MySQL 用服务器默认值
	Collation string `json:"collation"` // 可选
}

// validIdent 校验库/表/列名是否为合法的 MySQL 标识符（未引用形式）。
// 允许字母、数字、下划线、$，且不能纯数字、不能空。
// 这是为了在 quoteIdent 之外再加一道防御，阻止过于怪异的标识符进入 DDL。
func validIdent(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	allDigit := true
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' ||
			r >= '0' && r <= '9' || r == '_' || r == '$') {
			return false
		}
		if r < '0' || r > '9' {
			allDigit = false
		}
	}
	return !allDigit
}

// POST /api/databases 新建数据库
func (a *API) createDatabase(c *gin.Context) {
	db, _, authed := a.authed(c)
	if !authed {
		return
	}
	var req createDBReq
	if !decodeBody(c, &req) {
		return
	}
	if !validIdent(req.Name) {
		fail(c, http.StatusBadRequest, "数据库名只能包含字母、数字、下划线、$，且不能纯数字、长度 1-64")
		return
	}
	if systemDBs[req.Name] {
		fail(c, http.StatusBadRequest, "不能创建系统保留库名")
		return
	}

	stmt := "CREATE DATABASE " + quoteIdent(req.Name)
	if req.Charset != "" {
		stmt += " CHARACTER SET " + quoteIdent(req.Charset)
	}
	if req.Collation != "" {
		stmt += " COLLATE " + quoteIdent(req.Collation)
	}
	if _, err := db.Exec(stmt); err != nil {
		failError(c, http.StatusInternalServerError, fmt.Errorf("创建数据库失败: %w", err))
		return
	}
	ok(c, gin.H{"name": req.Name})
}
