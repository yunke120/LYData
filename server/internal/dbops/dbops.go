// Package dbops 提供数据库级操作：按时间切片（一分为二）与组合（合二为一）。
//
// 两种操作都只读源库、写全新目标库，绝不修改源库，保证可回滚。
// RTYCTable 的 nTime 是文本且月/日/时不补零，必须用 dbstore.ParseTime 解析后
// 比较毫秒，不能直接做字符串比较。
package dbops

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"lydata/server/internal/dbstore"

	_ "modernc.org/sqlite"
)

const (
	createSQL = `CREATE TABLE RTYCTable (
		nTime TEXT, nByteCount INTEGER, sData TEXT, sShuoMing TEXT, sGuid CHAR(80))`
	indexSQL = `CREATE INDEX idx_time ON RTYCTable(nTime)`
	selectSQL = `SELECT rowid, nTime, nByteCount, sData, sShuoMing, sGuid FROM RTYCTable ORDER BY rowid`
	insertSQL = `INSERT INTO RTYCTable(nTime,nByteCount,sData,sShuoMing,sGuid) VALUES (?,?,?,?,?)`
)

// SplitResult 是切片结果概况。
type SplitResult struct {
	Source    string `json:"source"`
	Before    string `json:"before"`
	After     string `json:"after"`
	SplitAt   string `json:"splitAt"`
	BeforeN   int    `json:"beforeRows"`
	AfterN    int    `json:"afterRows"`
	InvalidN  int    `json:"invalidTimeRows"`
	Elapsed   string `json:"elapsed"`
}

// newDB 创建一个全新的空库（先删旧文件），返回连接。
func newDB(path string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return nil, err
	}
	_ = os.Remove(abs)     // 覆盖式重建
	_ = os.Remove(abs + "-wal")
	_ = os.Remove(abs + "-shm")
	dsn := "file:" + filepath.ToSlash(abs) + "?_pragma=journal_mode(DELETE)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(createSQL); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func openRO(path string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	dsn := "file:" + filepath.ToSlash(abs) + "?mode=ro&_pragma=busy_timeout(30000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// Split 按时间切分：nTime < splitAt 的行写入 before，>= 的写入 after。
// 时间无法解析的行原样写入 after 并计数，保证不丢行。
func Split(srcPath, beforePath, afterPath, splitAt string) (*SplitResult, error) {
	start := time.Now()
	cutMs, ok := dbstore.ParseTime(splitAt)
	if !ok {
		return nil, fmt.Errorf("切分时间格式非法: %q（应为 YYYY-MM-DD HH:mm:ss[.mmm]）", splitAt)
	}
	src, err := openRO(srcPath)
	if err != nil {
		return nil, err
	}
	defer src.Close()
	beforeDB, err := newDB(beforePath)
	if err != nil {
		return nil, err
	}
	defer beforeDB.Close()
	afterDB, err := newDB(afterPath)
	if err != nil {
		return nil, err
	}
	defer afterDB.Close()

	txB, err := beforeDB.Begin()
	if err != nil {
		return nil, err
	}
	txA, err := afterDB.Begin()
	if err != nil {
		txB.Rollback()
		return nil, err
	}
	pB, err := txB.Prepare(insertSQL)
	if err != nil {
		txA.Rollback(); txB.Rollback(); return nil, err
	}
	pA, err := txA.Prepare(insertSQL)
	if err != nil {
		pB.Close(); txA.Rollback(); txB.Rollback(); return nil, err
	}

	rows, err := src.Query(selectSQL)
	if err != nil {
		pA.Close(); pB.Close(); txA.Rollback(); txB.Rollback(); return nil, err
	}
	defer rows.Close()

	var nB, nA, nInvalid int
	for rows.Next() {
		var (
			rid    int64
			nt     string
			bc     sql.NullInt64
			data   sql.NullString
			note   sql.NullString
			guid   sql.NullString
		)
		if err := rows.Scan(&rid, &nt, &bc, &data, &note, &guid); err != nil {
			pA.Close(); pB.Close(); txA.Rollback(); txB.Rollback()
			return nil, fmt.Errorf("读取源库 rowid=%d 失败: %w", rid, err)
		}
		ms, valid := dbstore.ParseTime(nt)
		toAfter := true // 无效时间或无时间一律放 after，保证不丢
		if valid {
			toAfter = ms >= cutMs
		} else {
			nInvalid++
		}
		args := []interface{}{nt, nullOrInt(bc), data.String, note.String, guid.String}
		if toAfter {
			if _, err := pA.Exec(args...); err != nil {
				pA.Close(); pB.Close(); txA.Rollback(); txB.Rollback(); return nil, err
			}
			nA++
		} else {
			if _, err := pB.Exec(args...); err != nil {
				pA.Close(); pB.Close(); txA.Rollback(); txB.Rollback(); return nil, err
			}
			nB++
		}
	}
	if err := rows.Err(); err != nil {
		pA.Close(); pB.Close(); txA.Rollback(); txB.Rollback(); return nil, err
	}
	pA.Close(); pB.Close()
	if _, err := txA.Exec(indexSQL); err != nil {
		txA.Rollback(); txB.Rollback(); return nil, err
	}
	if _, err := txB.Exec(indexSQL); err != nil {
		txA.Rollback(); txB.Rollback(); return nil, err
	}
	if err := txA.Commit(); err != nil {
		txB.Rollback(); return nil, err
	}
	if err := txB.Commit(); err != nil {
		return nil, err
	}

	absB, _ := filepath.Abs(beforePath)
	absA, _ := filepath.Abs(afterPath)
	absS, _ := filepath.Abs(srcPath)
	return &SplitResult{
		Source: absS, Before: absB, After: absA, SplitAt: splitAt,
		BeforeN: nB, AfterN: nA, InvalidN: nInvalid,
		Elapsed: time.Since(start).Round(time.Millisecond).String(),
	}, nil
}

func nullOrInt(n sql.NullInt64) interface{} {
	if n.Valid {
		return n.Int64
	}
	return nil
}

// MergeResult 是组合结果概况。
type MergeResult struct {
	SrcA    string `json:"srcA"`
	SrcB    string `json:"srcB"`
	Output  string `json:"output"`
	RowsA   int    `json:"rowsA"`
	RowsB   int    `json:"rowsB"`
	Total   int    `json:"total"`
	Elapsed string `json:"elapsed"`
}

// Merge 把两个库按「先 A、再 B」的 rowid 顺序合并成一个新库。
// 与 Split 配对使用：A(前段)+B(后段) 合并即可还原原库顺序。
func Merge(srcAPath, srcBPath, outPath string) (*MergeResult, error) {
	start := time.Now()
	out, err := newDB(outPath)
	if err != nil {
		return nil, err
	}
	defer out.Close()
	tx, err := out.Begin()
	if err != nil {
		return nil, err
	}
	p, err := tx.Prepare(insertSQL)
	if err != nil {
		tx.Rollback(); return nil, err
	}

	copyOne := func(path string) (int, error) {
		src, err := openRO(path)
		if err != nil {
			return 0, err
		}
		defer src.Close()
		rows, err := src.Query(selectSQL)
		if err != nil {
			return 0, err
		}
		defer rows.Close()
		n := 0
		for rows.Next() {
			var (
				rid  int64
				nt   string
				bc   sql.NullInt64
				data sql.NullString
				note sql.NullString
				guid sql.NullString
			)
			if err := rows.Scan(&rid, &nt, &bc, &data, &note, &guid); err != nil {
				return n, err
			}
			if _, err := p.Exec(nt, nullOrInt(bc), data.String, note.String, guid.String); err != nil {
				return n, err
			}
			n++
		}
		return n, rows.Err()
	}

	nA, err := copyOne(srcAPath)
	if err != nil {
		p.Close(); tx.Rollback(); return nil, fmt.Errorf("合并库A失败: %w", err)
	}
	nB, err := copyOne(srcBPath)
	if err != nil {
		p.Close(); tx.Rollback(); return nil, fmt.Errorf("合并库B失败: %w", err)
	}
	p.Close()
	if _, err := tx.Exec(indexSQL); err != nil {
		tx.Rollback(); return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	absA, _ := filepath.Abs(srcAPath)
	absB, _ := filepath.Abs(srcBPath)
	absO, _ := filepath.Abs(outPath)
	return &MergeResult{
		SrcA: absA, SrcB: absB, Output: absO,
		RowsA: nA, RowsB: nB, Total: nA + nB,
		Elapsed: time.Since(start).Round(time.Millisecond).String(),
	}, nil
}
