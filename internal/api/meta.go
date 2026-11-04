package api

import (
	"database/sql"
	"errors"
	"fmt"
)

// Column 描述一张表的列元数据（来自 information_schema.COLUMNS）。
type Column struct {
	Name       string  `json:"name"`
	DataType   string  `json:"dataType"`   // 底层类型，如 varchar / int / datetime
	ColumnType string  `json:"columnType"` // 完整类型，如 varchar(64) / int(11) unsigned
	Nullable   bool    `json:"nullable"`
	IsPK       bool    `json:"isPK"`
	Default    *string `json:"default"`
	Extra      string  `json:"extra"`
	Comment    string  `json:"comment"`
}

// Index 描述一条索引信息（来自 SHOW INDEX）。
type Index struct {
	Name    string   `json:"name"`
	Unique  bool     `json:"unique"`
	Columns []string `json:"columns"`
}

// loadColumns 查询列元数据并标记主键列。
func loadColumns(db *sql.DB, database, table string) ([]Column, error) {
	const q = `
SELECT COLUMN_NAME, DATA_TYPE, COLUMN_TYPE, IS_NULLABLE, COLUMN_KEY,
       COLUMN_DEFAULT, EXTRA, COLUMN_COMMENT
  FROM information_schema.COLUMNS
 WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?
 ORDER BY ORDINAL_POSITION`

	rows, err := db.Query(q, database, table)
	if err != nil {
		return nil, fmt.Errorf("读取列信息失败: %w", err)
	}
	defer rows.Close()

	var cols []Column
	for rows.Next() {
		var c Column
		var nullable, colKey string
		if err := rows.Scan(&c.Name, &c.DataType, &c.ColumnType, &nullable,
			&colKey, &c.Default, &c.Extra, &c.Comment); err != nil {
			return nil, err
		}
		c.Nullable = nullable == "YES"
		c.IsPK = colKey == "PRI"
		cols = append(cols, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(cols) == 0 {
		return nil, fmt.Errorf("表 %s.%s 不存在或没有列", database, table)
	}
	return cols, nil
}

// loadIndexes 通过 information_schema.STATISTICS 读取索引，
// 相比 SHOW INDEX 其列在 MySQL 5.7 / 8.0 / MariaDB 间保持稳定，
// 并按索引名 + SEQ_IN_INDEX 聚合同一索引的多列（保持列顺序）。
func loadIndexes(db *sql.DB, database, table string) ([]Index, error) {
	const q = `
SELECT NON_UNIQUE, INDEX_NAME, COLUMN_NAME
  FROM information_schema.STATISTICS
 WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?
 ORDER BY INDEX_NAME, SEQ_IN_INDEX`
	rows, err := db.Query(q, database, table)
	if err != nil {
		return nil, fmt.Errorf("读取索引失败: %w", err)
	}
	defer rows.Close()

	order := map[string][]string{}
	uniq := map[string]bool{}
	for rows.Next() {
		var nonUnique int
		var indexName, colName sql.NullString
		if err := rows.Scan(&nonUnique, &indexName, &colName); err != nil {
			return nil, err
		}
		name := indexName.String
		order[name] = append(order[name], colName.String)
		uniq[name] = nonUnique == 0
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	var out []Index
	for name, cs := range order {
		out = append(out, Index{Name: name, Unique: uniq[name], Columns: cs})
	}
	return out, nil
}

// primaryKeys 返回主键列名；没有主键时返回错误（更新/删除依赖唯一定位行）。
func primaryKeys(cols []Column) ([]string, error) {
	var pks []string
	for _, c := range cols {
		if c.IsPK {
			pks = append(pks, c.Name)
		}
	}
	if len(pks) == 0 {
		return nil, errors.New("该表没有主键，无法按行编辑或删除，请先为表定义主键")
	}
	return pks, nil
}

// allowedColumns 把请求中的列名白名单化：只保留元数据里真实存在的列。
func allowedColumns(cols []Column, names []string) []string {
	valid := make(map[string]struct{}, len(cols))
	for _, c := range cols {
		valid[c.Name] = struct{}{}
	}
	var out []string
	seen := map[string]bool{}
	for _, n := range names {
		if _, ok := valid[n]; !ok || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	return out
}
