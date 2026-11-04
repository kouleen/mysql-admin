package api

import (
	"database/sql"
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
