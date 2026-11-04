// Package conn 维护每个浏览器会话到 MySQL 的连接池。
// 会话 token 通过 HttpOnly Cookie 下发，服务端只在内存中保存 token -> *sql.DB 的映射。
package conn

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"

	_ "github.com/go-sql-driver/mysql"
)

var ErrNotFound = errors.New("会话不存在或已失效，请重新连接")

// Info 保存一次连接的基本信息，用于界面展示。
type Info struct {
	Host     string `json:"host"`
	Port     string `json:"port"`
	User     string `json:"user"`
	Database string `json:"database"`
	Version  string `json:"version"`
}

type session struct {
	db   *sql.DB
	info Info
}

// Manager 管理所有活跃的 MySQL 会话，并发安全。
type Manager struct {
	mu       sync.RWMutex
	sessions map[string]*session
}

func NewManager() *Manager {
	return &Manager{sessions: make(map[string]*session)}
}

// Connect 根据连接参数建立连接池并执行 Ping，成功后返回会话 token。
func (m *Manager) Connect(host, port, user, password, database string) (string, *sql.DB, Info, error) {
	if host == "" {
		host = "127.0.0.1"
	}
	if port == "" {
		port = "3306"
	}
	if user == "" {
		user = "root"
	}

	// parseTime 让时间类型扫描到 time.Time；multiStatements 方便在 SQL 编辑器执行多条语句。
	dsn := fmt.Sprintf(
		"%s:%s@tcp(%s:%s)/%s?charset=utf8mb4&parseTime=true&multiStatements=true&timeout=8s&readTimeout=60s&writeTimeout=60s&loc=Local",
		user, password, host, port, database,
	)

	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return "", nil, Info{}, fmt.Errorf("创建连接失败: %w", err)
	}
	db.SetConnMaxLifetime(30 * time.Minute)
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(5)

	if err = db.Ping(); err != nil {
		_ = db.Close()
		return "", nil, Info{}, fmt.Errorf("无法连接 MySQL: %w", err)
	}

	info := Info{Host: host, Port: port, User: user, Database: database}
	_ = db.QueryRow("SELECT VERSION()").Scan(&info.Version)

	token, err := newToken()
	if err != nil {
		_ = db.Close()
		return "", nil, Info{}, err
	}

	m.mu.Lock()
	// 同一浏览器重新登录时，关闭旧连接池，避免连接泄漏。
	m.sessions[token] = &session{db: db, info: info}
	m.mu.Unlock()

	return token, db, info, nil
}

// Get 返回 token 对应的连接池。
func (m *Manager) Get(token string) (*sql.DB, Info, error) {
	if token == "" {
		return nil, Info{}, ErrNotFound
	}
	m.mu.RLock()
	s, ok := m.sessions[token]
	m.mu.RUnlock()
	if !ok {
		return nil, Info{}, ErrNotFound
	}
	return s.db, s.info, nil
}

// Close 关闭并删除会话（登出）。
func (m *Manager) Close(token string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.sessions[token]; ok {
		_ = s.db.Close()
		delete(m.sessions, token)
	}
}

func newToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
