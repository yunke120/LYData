package dbstore

import (
	"os"
	"path/filepath"
	"testing"
)

func dbPath() string {
	return filepath.Join(repoRoot(), "db", "RTYC.db")
}

func repoRoot() string {
	dir, err := os.Getwd()
	if err != nil {
		return "."
	}
	for i := 0; i < 8; i++ {
		if _, err := os.Stat(filepath.Join(dir, "db", "RTYC.db")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "."
}

func openTest(t *testing.T) *DB {
	t.Helper()
	p := dbPath()
	if _, err := os.Stat(p); err != nil {
		t.Skip("没有 db/RTYC.db")
	}
	d, err := Open(Options{Path: p})
	if err != nil {
		t.Fatalf("打开失败: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

// TestLayoutsAreKnown 固化产品隔离：只保留 LY(420)，DY(598) 必须被过滤。
func TestLayoutsAreKnown(t *testing.T) {
	l, ok := LayoutFor(ProductByteCount)
	if !ok {
		t.Fatalf("缺少 %d 字节（产品 LY）的布局", ProductByteCount)
	}
	if l.PayloadOff != LYPayloadOff || l.PayloadLen != LYPayloadLen {
		t.Errorf("LY 布局 = off %d len %d，期望 %d/%d",
			l.PayloadOff, l.PayloadLen, LYPayloadOff, LYPayloadLen)
	}
	if l.PayloadOff+l.PayloadLen > l.Bytes {
		t.Errorf("参数区 %d+%d 超出帧长 %d", l.PayloadOff, l.PayloadLen, l.Bytes)
	}
	// 产品 DY(598) 必须不可解析
	if _, ok := LayoutFor(FilteredByteCount); ok {
		t.Errorf("%d 字节（产品 DY）不应在 Layouts 中，必须被产品隔离过滤", FilteredByteCount)
	}
	if _, ok := LayoutFor(128); ok {
		t.Error("128 字节不应被当成可解析帧")
	}
}

// TestProbe 检查库级统计与实测一致。
func TestProbe(t *testing.T) {
	d := openTest(t)
	st, err := d.Probe()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("可解析 %d / 总 %d 行；%s ~ %s",
		st.Rows, st.TotalRows, st.MinTime, st.MaxTime)
	t.Logf("各帧长：%v", st.PerLayout)

	if st.Rows < 1_000_000 {
		t.Errorf("可解析帧数只有 %d，低于预期", st.Rows)
	}
	// 产品隔离：只有 LY(420)，且 DY 过滤计数 > 0
	if n := st.PerLayout[FilteredByteCount]; n != 0 {
		t.Errorf("PerLayout 里不应有 DY(%d) 帧，实际 %d", FilteredByteCount, n)
	}
	if st.PerLayout[ProductByteCount] == 0 {
		t.Errorf("LY(%d) 帧不应为 0", ProductByteCount)
	}
	if st.FilteredDY <= 0 {
		t.Errorf("FilteredDY = %d，应大于 0（现场库确有 DY 帧被过滤）", st.FilteredDY)
	}
	t.Logf("产品隔离：LY=%d，DY已过滤=%d", st.PerLayout[ProductByteCount], st.FilteredDY)
	if st.MinTime == "" || st.MaxTime == "" {
		t.Error("时间范围为空")
	}
}

// TestFetchAndDecode 取若干帧，确认能正确解出字节。
func TestFetchAndDecode(t *testing.T) {
	d := openTest(t)

	var ids []int64
	counts := map[int]int{}
	err := d.EachRow(func(r Row) error {
		if len(ids) < 40 {
			ids = append(ids, r.RowID)
			counts[r.ByteCount]++
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) == 0 {
		t.Fatal("没有读到行")
	}

	frames, err := d.Fetch(ids)
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) == 0 {
		t.Fatal("没有取到帧")
	}

	for id, f := range frames {
		if f.ByteCount != ProductByteCount {
			t.Errorf("rowid=%d：帧长 %d，产品隔离后只应有 %d", id, f.ByteCount, ProductByteCount)
		}
		if len(f.Data) != f.ByteCount {
			t.Errorf("rowid=%d：nByteCount=%d 但解出 %d 字节",
				id, f.ByteCount, len(f.Data))
		}
		p := f.Payload()
		if len(p) != 396 {
			t.Errorf("rowid=%d：参数区 %d 字节，期望 396", id, len(p))
		}
		if f.TimeText == "" {
			t.Errorf("rowid=%d：时间为空", id)
		}
	}
	t.Logf("取到 %d 帧，帧长分布 %v", len(frames), counts)
}

// TestDecodeHex 覆盖 hex 解码的边界。
func TestDecodeHex(t *testing.T) {
	cases := []struct {
		in   string
		want int
		err  bool
	}{
		{"083EC000", 4, false},
		{"083ec000", 4, false},
		{"08 3E C0 00", 4, false},
		{"", 0, true},
		{"083", 0, true}, // 奇数长度
	}
	for _, c := range cases {
		got, err := decodeHex(c.in)
		if c.err {
			if err == nil {
				t.Errorf("decodeHex(%q) 应报错", c.in)
			}
			continue
		}
		if err != nil {
			t.Errorf("decodeHex(%q) 失败: %v", c.in, err)
			continue
		}
		if len(got) != c.want {
			t.Errorf("decodeHex(%q) = %d 字节，期望 %d", c.in, len(got), c.want)
		}
	}
}
