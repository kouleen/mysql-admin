package api

import (
	"database/sql"
	"net/http"

	"github.com/gin-gonic/gin"
)

// SlowQuery 是归一化后的一条慢查询记录，屏蔽 performance_schema / slow_log 两种数据源的差异。
type SlowQuery struct {
	SQL      string  `json:"sql"`      // SQL 文本（digest 模式下参数已归一化为 ?）
	Schema   string  `json:"schema"`   // 所属库
	Count    int64   `json:"count"`    // 执行次数（digest 聚合）
	AvgSec   float64 `json:"avgSec"`   // 平均耗时（秒）
	MaxSec   float64 `json:"maxSec"`   // 最大耗时（秒）
	Examined int64   `json:"examined"` // 扫描行数
	Sent     int64   `json:"sent"`     // 返回行数
	LastSeen string  `json:"lastSeen"` // 最近一次出现时间
}

const picoPerSec = 1e12 // performance_schema 的 TIMER_WAIT 单位为皮秒

// GET /api/slow-queries
// 首选 performance_schema 摘要表（聚合、低成本）；
// 若不可用（performance_schema 关闭或无权限），回退 mysql.slow_log（需 log_output=TABLE）。
func (a *API) slowQueries(c *gin.Context) {
	db, _, authed := a.authed(c)
	if !authed {
		return
	}

	items, source, err := loadSlowFromDigest(db)
	if err != nil {
		items, source, err = loadSlowFromSlowLog(db)
		if err != nil {
			fail(c, http.StatusInternalServerError,
				"无法获取慢查询：performance_schema 摘要表不可用且 mysql.slow_log 不可读（"+err.Error()+"）。"+
					"请确认 performance_schema=ON，或将 slow_query_log 开启并设置 log_output=TABLE。")
			return
		}
	}

	ok(c, gin.H{"source": source, "items": items})
}

// loadSlowFromDigest 从 events_statements_summary_by_digest 取平均耗时最高的 20 条。
func loadSlowFromDigest(db *sql.DB) ([]SlowQuery, string, error) {
	const q = `
SELECT IFNULL(SCHEMA_NAME,''),
       IFNULL(DIGEST_TEXT,''),
       COUNT_STAR,
       AVG_TIMER_WAIT / ? ,
       MAX_TIMER_WAIT / ?,
       IFNULL(SUM_ROWS_EXAMINED,0),
       IFNULL(SUM_ROWS_SENT,0),
       DATE_FORMAT(LAST_SEEN, '%Y-%m-%d %H:%i:%s')
  FROM performance_schema.events_statements_summary_by_digest
 WHERE AVG_TIMER_WAIT IS NOT NULL
 ORDER BY AVG_TIMER_WAIT DESC
 LIMIT 20`
	rows, err := db.Query(q, picoPerSec, picoPerSec)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()

	out := make([]SlowQuery, 0, 20)
	for rows.Next() {
		var it SlowQuery
		if err := rows.Scan(&it.Schema, &it.SQL, &it.Count, &it.AvgSec, &it.MaxSec,
			&it.Examined, &it.Sent, &it.LastSeen); err != nil {
			return nil, "", err
		}
		out = append(out, it)
	}
	return out, "performance_schema", rows.Err()
}

// loadSlowFromSlowLog 从 mysql.slow_log 取最近 20 条原始慢查询记录。
func loadSlowFromSlowLog(db *sql.DB) ([]SlowQuery, string, error) {
	// query_time / lock_time 是 TIME 类型（可能带微秒），直接当字符串读出后解析。
	const q = `
SELECT IFNULL(db,''),
       CONVERT(sql_text USING utf8mb4),
       TIME_TO_SEC(query_time) + MICROSECOND(query_time)/1000000,
       IFNULL(rows_examined,0),
       IFNULL(rows_sent,0),
       DATE_FORMAT(start_time, '%Y-%m-%d %H:%i:%s')
  FROM mysql.slow_log
 ORDER BY start_time DESC
 LIMIT 20`
	rows, err := db.Query(q)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()

	out := make([]SlowQuery, 0, 20)
	for rows.Next() {
		var it SlowQuery
		var sqlText sql.NullString
		if err := rows.Scan(&it.Schema, &sqlText, &it.AvgSec,
			&it.Examined, &it.Sent, &it.LastSeen); err != nil {
			return nil, "", err
		}
		it.SQL = sqlText.String
		it.Count = 1
		it.MaxSec = it.AvgSec
		out = append(out, it)
	}
	return out, "slow_log", rows.Err()
}
