package api

import (
	"database/sql"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
)

const (
	defaultPageSize = 50
	maxPageSize     = 200
)

type tableRef struct {
	Database string `json:"db"`
	Table    string `json:"table"`
}

// resolveDB 返回有效库名：优先请求参数，其次会话默认库。
func resolveDB(infoDB, requested string) (string, bool) {
	if requested != "" {
		return requested, true
	}
	return infoDB, infoDB != ""
}

// scanRows 把结果集统一扫描成 []map[string]any。
// 所有值以 NullString 承接：展示层只需要文本与 NULL 语义，
// 同时避免时间、小数、二进制等类型在 *sql.Rows.Scan 时的转换分歧。
func scanRows(rows *sql.Rows) ([]string, []map[string]any, error) {
	rawCols, err := rows.Columns()
	if err != nil {
		return nil, nil, err
	}

	records := make([]map[string]any, 0)
	for rows.Next() {
		cells := make([]sql.NullString, len(rawCols))
		ptrs := make([]any, len(rawCols))
		for i := range cells {
			ptrs[i] = &cells[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, nil, err
		}
		rec := make(map[string]any, len(rawCols))
		for i, c := range cells {
			if c.Valid {
				rec[rawCols[i]] = c.String
			} else {
				rec[rawCols[i]] = nil
			}
		}
		records = append(records, rec)
	}
	return rawCols, records, rows.Err()
}

// GET /api/rows?db=&table=&page=1&pageSize=50&sort=id&order=asc
func (a *API) listRows(c *gin.Context) {
	db, info, authed := a.authed(c)
	if !authed {
		return
	}
	database, hasDB := resolveDB(info.Database, c.Query("db"))
	if !hasDB {
		fail(c, http.StatusBadRequest, "缺少 db 参数（当前会话未绑定默认数据库）")
		return
	}
	table := c.Query("table")
	if table == "" {
		fail(c, http.StatusBadRequest, "缺少 table 参数")
		return
	}

	page, _ := strconv.Atoi(c.Query("page"))
	if page < 1 {
		page = 1
	}
	pageSize, _ := strconv.Atoi(c.Query("pageSize"))
	if pageSize < 1 {
		pageSize = defaultPageSize
	}
	if pageSize > maxPageSize {
		pageSize = maxPageSize
	}

	// 列元数据既用于排序白名单，也随数据一起返回供前端渲染编辑表单。
	cols, err := loadColumns(db, database, table)
	if err != nil {
		failError(c, http.StatusInternalServerError, err)
		return
	}

	var total int64
	countSQL := "SELECT COUNT(*) FROM " + tableExpr(database, table)
	if err := db.QueryRow(countSQL).Scan(&total); err != nil {
		failError(c, http.StatusInternalServerError, fmt.Errorf("统计行数失败: %w", err))
		return
	}

	var orderBy string
	if sort := c.Query("sort"); sort != "" {
		order := strings.ToLower(c.Query("order"))
		if order != "asc" && order != "desc" {
			order = "asc"
		}
		if allowed := allowedColumns(cols, []string{sort}); len(allowed) == 1 {
			orderBy = " ORDER BY " + quoteIdent(sort) + " " + strings.ToUpper(order)
		}
	}

	dataSQL := "SELECT * FROM " + tableExpr(database, table) + orderBy +
		" LIMIT ? OFFSET ?"
	rows, err := db.Query(dataSQL, pageSize, (page-1)*pageSize)
	if err != nil {
		failError(c, http.StatusInternalServerError, fmt.Errorf("查询数据失败: %w", err))
		return
	}
	defer rows.Close()

	headers, records, err := scanRows(rows)
	if err != nil {
		failError(c, http.StatusInternalServerError, err)
		return
	}

	ok(c, gin.H{
		"columns":  cols,
		"headers":  headers,
		"rows":     records,
		"total":    total,
		"page":     page,
		"pageSize": pageSize,
	})
}

type writeRowsReq struct {
	Database string         `json:"db"`
	Table    string         `json:"table"`
	Values   map[string]any `json:"values"`
}

func toSQLValue(v any) (any, bool) {
	if v == nil {
		return nil, true
	}
	s, ok := v.(string)
	if !ok {
		return nil, false
	}
	return s, true
}

// POST /api/rows 插入一行
func (a *API) insertRow(c *gin.Context) {
	db, info, authed := a.authed(c)
	if !authed {
		return
	}
	var req writeRowsReq
	if !decodeBody(c, &req) {
		return
	}
	database, hasDB := resolveDB(info.Database, req.Database)
	if !hasDB || req.Table == "" {
		fail(c, http.StatusBadRequest, "缺少 db 或 table 参数")
		return
	}

	cols, err := loadColumns(db, database, req.Table)
	if err != nil {
		failError(c, http.StatusInternalServerError, err)
		return
	}

	names := make([]string, 0, len(req.Values))
	for n := range req.Values {
		names = append(names, n)
	}
	names = allowedColumns(cols, names)
	if len(names) == 0 {
		fail(c, http.StatusBadRequest, "没有可写入的有效列")
		return
	}

	placeholders := make([]string, len(names))
	args := make([]any, len(names))
	for i, n := range names {
		v, valid := toSQLValue(req.Values[n])
		if !valid {
			fail(c, http.StatusBadRequest, "列 "+n+" 的值必须是字符串或 null")
			return
		}
		placeholders[i] = "?"
		args[i] = v
	}

	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = quoteIdent(n)
	}
	stmt := "INSERT INTO " + tableExpr(database, req.Table) +
		" (" + strings.Join(quoted, ",") + ") VALUES (" +
		strings.Join(placeholders, ",") + ")"

	res, err := db.Exec(stmt, args...)
	if err != nil {
		failError(c, http.StatusInternalServerError, fmt.Errorf("插入失败: %w", err))
		return
	}
	id, _ := res.LastInsertId()
	affected, _ := res.RowsAffected()
	ok(c, gin.H{"affected": affected, "lastInsertId": id})
}

type updateRowsReq struct {
	Database string         `json:"db"`
	Table    string         `json:"table"`
	PK       map[string]any `json:"pk"`
	Values   map[string]any `json:"values"`
}

// buildPKWhere 用主键列构造 WHERE 子句，所有值参数化。
func buildPKWhere(meta []Column, pk map[string]any) (string, []any, error) {
	pks, err := primaryKeys(meta)
	if err != nil {
		return "", nil, err
	}
	clauses := make([]string, 0, len(pks))
	args := make([]any, 0, len(pks))
	for _, name := range pks {
		v, exists := pk[name]
		if !exists {
			return "", nil, fmt.Errorf("缺少主键值: %s", name)
		}
		val, valid := toSQLValue(v)
		if !valid {
			return "", nil, fmt.Errorf("主键 %s 的值必须是字符串或 null", name)
		}
		clauses = append(clauses, quoteIdent(name)+" = ?")
		args = append(args, val)
	}
	return strings.Join(clauses, " AND "), args, nil
}

// PUT /api/rows 按主键更新一行
func (a *API) updateRow(c *gin.Context) {
	db, info, authed := a.authed(c)
	if !authed {
		return
	}
	var req updateRowsReq
	if !decodeBody(c, &req) {
		return
	}
	database, hasDB := resolveDB(info.Database, req.Database)
	if !hasDB || req.Table == "" {
		fail(c, http.StatusBadRequest, "缺少 db 或 table 参数")
		return
	}

	meta, err := loadColumns(db, database, req.Table)
	if err != nil {
		failError(c, http.StatusInternalServerError, err)
		return
	}
	where, whereArgs, err := buildPKWhere(meta, req.PK)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}

	names := make([]string, 0, len(req.Values))
	for n := range req.Values {
		names = append(names, n)
	}
	names = allowedColumns(meta, names)
	if len(names) == 0 {
		fail(c, http.StatusBadRequest, "没有需要更新的有效列")
		return
	}

	setClauses := make([]string, 0, len(names))
	args := make([]any, 0, len(names)+len(whereArgs))
	for _, n := range names {
		v, valid := toSQLValue(req.Values[n])
		if !valid {
			fail(c, http.StatusBadRequest, "列 "+n+" 的值必须是字符串或 null")
			return
		}
		setClauses = append(setClauses, quoteIdent(n)+" = ?")
		args = append(args, v)
	}
	args = append(args, whereArgs...)

	stmt := "UPDATE " + tableExpr(database, req.Table) + " SET " +
		strings.Join(setClauses, ",") + " WHERE " + where
	res, err := db.Exec(stmt, args...)
	if err != nil {
		failError(c, http.StatusInternalServerError, fmt.Errorf("更新失败: %w", err))
		return
	}
	affected, _ := res.RowsAffected()
	ok(c, gin.H{"affected": affected})
}

type deleteRowsReq struct {
	Database string         `json:"db"`
	Table    string         `json:"table"`
	PK       map[string]any `json:"pk"`
}

// DELETE /api/rows 按主键删除一行
func (a *API) deleteRow(c *gin.Context) {
	db, info, authed := a.authed(c)
	if !authed {
		return
	}
	var req deleteRowsReq
	if !decodeBody(c, &req) {
		return
	}
	database, hasDB := resolveDB(info.Database, req.Database)
	if !hasDB || req.Table == "" {
		fail(c, http.StatusBadRequest, "缺少 db 或 table 参数")
		return
	}

	meta, err := loadColumns(db, database, req.Table)
	if err != nil {
		failError(c, http.StatusInternalServerError, err)
		return
	}
	where, args, err := buildPKWhere(meta, req.PK)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}

	stmt := "DELETE FROM " + tableExpr(database, req.Table) + " WHERE " + where
	res, err := db.Exec(stmt, args...)
	if err != nil {
		failError(c, http.StatusInternalServerError, fmt.Errorf("删除失败: %w", err))
		return
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		fail(c, http.StatusNotFound, "没有匹配的行被删除（数据可能已被修改）")
		return
	}
	ok(c, gin.H{"affected": affected})
}

// POST /api/truncate 清空整张表
func (a *API) truncate(c *gin.Context) {
	db, info, authed := a.authed(c)
	if !authed {
		return
	}
	var ref tableRef
	if !decodeBody(c, &ref) {
		return
	}
	database, hasDB := resolveDB(info.Database, ref.Database)
	if !hasDB || ref.Table == "" {
		fail(c, http.StatusBadRequest, "缺少 db 或 table 参数")
		return
	}
	if _, err := db.Exec("TRUNCATE TABLE " + tableExpr(database, ref.Table)); err != nil {
		failError(c, http.StatusInternalServerError, fmt.Errorf("清空表失败: %w", err))
		return
	}
	ok(c, nil)
}
