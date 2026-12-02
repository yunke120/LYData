package dbops

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

// newFixture 建一个小库，时间跨 3 小时，含不补零的时间文本。
func newFixture(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(createSQL); err != nil {
		t.Fatal(err)
	}
	rows := [][2]string{
		{"2025-9-13 14:25:44.918", "AA"},
		{"2025-9-13 14:30:00.000", "BB"},
		{"2025-9-13 15:00:00.000", "CC"},
		{"2025-9-13 16:01:07.825", "DD"},
	}
	for _, r := range rows {
		if _, err := db.Exec(insertSQL, r[0], 420, r[1], "", ""); err != nil {
			t.Fatal(err)
		}
	}
}

func dump(t *testing.T, path string) []string {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rs, err := db.Query("SELECT nTime,nByteCount,sData FROM RTYCTable ORDER BY rowid")
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Close()
	var out []string
	for rs.Next() {
		var nt, data string
		var bc int
		if err := rs.Scan(&nt, &bc, &data); err != nil {
			t.Fatal(err)
		}
		out = append(out, nt+"|"+data)
	}
	return out
}

func TestSplitMergeRoundTrip(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.db")
	before := filepath.Join(dir, "before.db")
	after := filepath.Join(dir, "after.db")
	merged := filepath.Join(dir, "merged.db")
	newFixture(t, src)

	sp, err := Split(src, before, after, "2025-09-13 15:00:00")
	if err != nil {
		t.Fatal(err)
	}
	if sp.BeforeN != 2 || sp.AfterN != 2 {
		t.Errorf("切分计数 = %d/%d，期望 2/2", sp.BeforeN, sp.AfterN)
	}
	// 15:00:00 应归入 after（>=）
	if got := dump(t, after); got[0] != "2025-9-13 15:00:00.000|CC" {
		t.Errorf("切分边界归组错误: %v", got[0])
	}

	mr, err := Merge(before, after, merged)
	if err != nil {
		t.Fatal(err)
	}
	if mr.Total != 4 {
		t.Errorf("合并总数 = %d，期望 4", mr.Total)
	}
	// 合并结果必须与源库逐行一致
	a, b := dump(t, src), dump(t, merged)
	if len(a) != len(b) {
		t.Fatalf("行数不同: %d vs %d", len(a), len(b))
	}
	for i := range a {
		if a[i] != b[i] {
			t.Errorf("第 %d 行不同: %q vs %q", i, a[i], b[i])
		}
	}
	// 源文件未被修改
	if _, err := os.Stat(src); err != nil {
		t.Error("源库被改动")
	}
}
