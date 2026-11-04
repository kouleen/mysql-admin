package api

import (
	"strings"
	"testing"

	"github.com/kouleen/mysql-admin/internal/conn"
)

func TestQuoteIdent(t *testing.T) {
	cases := map[string]string{
		"users":      "`users`",
		"a`b":        "`a``b`",
		"schema.tbl": "`schema.tbl`", // 点号不做拆分，整段按一个标识符转义
	}
	for in, want := range cases {
		if got := quoteIdent(in); got != want {
			t.Errorf("quoteIdent(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTableExpr(t *testing.T) {
	got := tableExpr("my`db", "users")
	want := "`my``db`.`users`"
	if got != want {
		t.Errorf("tableExpr = %q, want %q", got, want)
	}
}

func TestValidIdent(t *testing.T) {
	valid := []string{"users", "user_header", "t1", "a$b", "live_user", "A1"}
	invalid := []string{"", "123", "a b", "a-b", "a.b", "a;b", "a'b", "`bad`", strings.Repeat("a", 65)}
	for _, in := range valid {
		if !validIdent(in) {
			t.Errorf("validIdent(%q) = false, want true", in)
		}
	}
	for _, in := range invalid {
		if validIdent(in) {
			t.Errorf("validIdent(%q) = true, want false", in)
		}
	}
}

func TestAllowedColumns(t *testing.T) {
	meta := []Column{{Name: "id"}, {Name: "name"}, {Name: "email"}}
	got := allowedColumns(meta, []string{"name", "evil; DROP TABLE x--", "name", "email"})
	want := []string{"name", "email"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func TestIsReadOnly(t *testing.T) {
	read := []string{"SELECT 1", "  show tables", "DESC users", "EXPLAIN SELECT 1", "WITH t AS (SELECT 1) SELECT * FROM t", "(SELECT 1)"}
	write := []string{"UPDATE t SET a=1", "DELETE FROM t", "DROP TABLE t", "INSERT INTO t VALUES(1)", "  truncATE TABLE t"}
	for _, q := range read {
		if !isReadOnly(q) {
			t.Errorf("expected read-only: %q", q)
		}
	}
	for _, q := range write {
		if isReadOnly(q) {
			t.Errorf("expected write: %q", q)
		}
	}
}

func TestResolveDB(t *testing.T) {
	if db, ok := resolveDB("default_db", ""); !ok || db != "default_db" {
		t.Errorf("会话默认库解析错误: %q,%v", db, ok)
	}
	if db, ok := resolveDB("default_db", "other"); !ok || db != "other" {
		t.Errorf("显式库名解析错误: %q,%v", db, ok)
	}
	if _, ok := resolveDB("", ""); ok {
		t.Error("无默认库且未传 db 时应返回 false")
	}
}

func TestBuildPKWhere(t *testing.T) {
	meta := []Column{{Name: "id", IsPK: true}, {Name: "name"}}
	clause, args, err := buildPKWhere(meta, map[string]any{"id": "42"})
	if err != nil {
		t.Fatal(err)
	}
	if clause != "`id` = ?" {
		t.Errorf("clause = %q", clause)
	}
	if len(args) != 1 || args[0] != "42" {
		t.Errorf("args = %v", args)
	}

	// 没有主键必须报错
	noPK := []Column{{Name: "name"}}
	if _, _, err := buildPKWhere(noPK, map[string]any{"name": "x"}); err == nil {
		t.Error("无主键表应返回错误")
	}
}

func TestNewManagerSessionLifecycle(t *testing.T) {
	m := conn.NewManager()
	if _, _, err := m.Get("missing"); err == nil {
		t.Error("不存在的 token 应返回错误")
	}
	// 关闭不存在的会话不应 panic
	m.Close("missing")
}
