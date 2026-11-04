package api

import (
	"database/sql"
	"net/http"

	"github.com/gin-gonic/gin"
)

// Process 是 SHOW FULL PROCESSLIST 的一行。
type Process struct {
	ID      int64  `json:"id"`
	User    string `json:"user"`
	Host    string `json:"host"`
	DB      string `json:"db"`
	Command string `json:"command"`
	TimeSec int64  `json:"timeSec"`
	State   string `json:"state"`
	Info    string `json:"info"`
}

// GET /api/processlist 返回完整进程列表。
func (a *API) processList(c *gin.Context) {
	db, _, authed := a.authed(c)
	if !authed {
		return
	}
	list, err := loadProcessList(db)
	if err != nil {
		failError(c, http.StatusInternalServerError, err)
		return
	}
	ok(c, gin.H{"items": list})
}

func loadProcessList(db *sql.DB) ([]Process, error) {
	rows, err := db.Query("SHOW FULL PROCESSLIST")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]Process, 0)
	for rows.Next() {
		var p Process
		var id, timeSec sql.NullInt64
		var user, host, dbName, command, state, info sql.NullString
		if err := rows.Scan(&id, &user, &host, &dbName, &command, &timeSec, &state, &info); err != nil {
			return nil, err
		}
		p.ID = id.Int64
		p.User = user.String
		p.Host = host.String
		p.DB = dbName.String
		p.Command = command.String
		p.TimeSec = timeSec.Int64
		p.State = state.String
		p.Info = info.String
		out = append(out, p)
	}
	return out, rows.Err()
}
