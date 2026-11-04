package api

import (
	"database/sql"
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

const maxQueryRows = 1000

type queryReq struct {
	Database string `json:"db"`
	SQL      string `json:"sql"`
}

// readOnlyPrefixes 判定一条语句是否返回结果集。
var readOnlyPrefixes = []string{
	"select", "show", "desc", "describe", "explain", "with", "values", "call", "table",
}

func isReadOnly(stmt string) bool {
	head := strings.ToLower(strings.TrimLeft(stmt, " \t\r\n("))
	for _, p := range readOnlyPrefixes {
		if strings.HasPrefix(head, p) {
			return true
		}
	}
	return false
}

// execQuery 执行任意 SQL。
// 查询类语句返回列与行（上限 1000 行）；其它语句返回影响行数。
// 当指定 db 时，在语句前拼接 USE，保证裸表名能解析到目标库（依赖 DSN 的 multiStatements）。
func (a *API) execQuery(c *gin.Context) {
	db, _, authed := a.authed(c)
	if !authed {
		return
	}
	var req queryReq
	if !decodeBody(c, &req) {
		return
	}
	req.SQL = strings.TrimSpace(req.SQL)
	if req.SQL == "" {
		fail(c, http.StatusBadRequest, "SQL 不能为空")
		return
	}

	stmt := req.SQL
	if req.Database != "" {
		stmt = "USE " + quoteIdent(req.Database) + ";\n" + stmt
	}

	if isReadOnly(req.SQL) {
		rows, err := db.Query(stmt)
		if err != nil {
			failError(c, http.StatusInternalServerError, fmt.Errorf("SQL 执行失败: %w", err))
			return
		}
		defer rows.Close()

		// 多结果集场景（如 USE; SELECT ...）：取最后一个带列的结果集。
		headers := []string{}
		records := []map[string]any{}
		for {
			cols, data, err := scanRows(rows)
			if err != nil {
				failError(c, http.StatusInternalServerError, err)
				return
			}
			if len(cols) > 0 {
				headers, records = cols, data
			}
			if !rows.NextResultSet() {
				break
			}
		}

		truncated := false
		if len(records) > maxQueryRows {
			records = records[:maxQueryRows]
			truncated = true
		}
		ok(c, gin.H{
			"type":      "query",
			"headers":   headers,
			"rows":      records,
			"rowCount":  len(records),
			"truncated": truncated,
		})
		return
	}

	res, err := db.Exec(stmt)
	if err != nil {
		failError(c, http.StatusInternalServerError, fmt.Errorf("SQL 执行失败: %w", err))
		return
	}
	affected, _ := res.RowsAffected()
	lastID, _ := res.LastInsertId()
	ok(c, gin.H{
		"type":         "exec",
		"affected":     affected,
		"lastInsertId": lastID,
	})
}

// statusVar 是一条 SHOW [GLOBAL] STATUS / VARIABLES 记录。
type statusVar struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

func queryStatusVars(db *sql.DB, prefix string, want map[string]string) (map[string]string, error) {
	rows, err := db.Query(prefix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]string, len(want))
	for rows.Next() {
		var name, value string
		if err := rows.Scan(&name, &value); err != nil {
			return nil, err
		}
		if key, keep := want[name]; keep {
			out[key] = value
		}
	}
	return out, rows.Err()
}

// serverStatus 返回面板"服务器状态"页所需的核心指标。
func (a *API) serverStatus(c *gin.Context) {
	db, _, authed := a.authed(c)
	if !authed {
		return
	}

	statusWant := map[string]string{
		"Uptime":                            "uptime",
		"Questions":                         "questions",
		"Slow_queries":                      "slowQueries",
		"Threads_connected":                 "threadsConnected",
		"Threads_running":                   "threadsRunning",
		"Threads_created":                   "threadsCreated",
		"Connections":                       "connections",
		"Max_used_connections":              "maxUsedConnections",
		"Aborted_connects":                  "abortedConnects",
		"Aborted_clients":                   "abortedClients",
		"Bytes_received":                    "bytesReceived",
		"Bytes_sent":                        "bytesSent",
		"Com_select":                        "comSelect",
		"Com_insert":                        "comInsert",
		"Com_update":                        "comUpdate",
		"Com_delete":                        "comDelete",
		"Com_replace":                       "comReplace",
		"Com_commit":                        "comCommit",
		"Com_rollback":                      "comRollback",
		"Connection_errors_accept":          "connErrAccept",
		"Connection_errors_internal":        "connErrInternal",
		"Connection_errors_max_connections": "connErrMaxConnections",
		"Connection_errors_peer_address":    "connErrPeerAddress",
		"Connection_errors_select":          "connErrSelect",
		"Connection_errors_tcpwrap":         "connErrTcpwrap",
	}
	status, err := queryStatusVars(db, "SHOW GLOBAL STATUS", statusWant)
	if err != nil {
		failError(c, http.StatusInternalServerError, err)
		return
	}

	varWant := map[string]string{
		"version":              "version",
		"version_comment":      "versionComment",
		"max_connections":      "maxConnections",
		"wait_timeout":         "waitTimeout",
		"interactive_timeout":  "interactiveTimeout",
		"character_set_server": "charset",
		"collation_server":     "collation",
		"datadir":              "dataDir",
		"port":                 "port",
	}
	vars, err := queryStatusVars(db, "SHOW GLOBAL VARIABLES", varWant)
	if err != nil {
		failError(c, http.StatusInternalServerError, err)
		return
	}

	// 进程列表概览（进程详情由 /api/processlist 提供）。
	var totalProc, activeProc int
	if list, err := loadProcessList(db); err == nil {
		totalProc = len(list)
		for _, p := range list {
			if p.Command == "Query" && p.Info != "" {
				activeProc++
			}
		}
	}

	ok(c, gin.H{
		"status":      status,
		"variables":   vars,
		"processes":   totalProc,
		"activeQuery": activeProc,
	})
}
