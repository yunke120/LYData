// Package testutil 给各包的测试提供统一的路径定位。
//
// 参数表在仓库的 docs/ 下，数据在 data/ 下。各测试原先各自实现
// "向上找仓库根"的逻辑，路径一改就要改八处；集中到这里后只需改一次。
package testutil

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// 仓库根的判定标志文件（任意一个存在即认为是根）。
var rootMarkers = []string{
	filepath.Join("docs", "表单（公开）.xlsx"),
	"表单（公开）.xlsx", // 兼容旧布局
	".gitignore",
	"go.work",
}

// 参数表相对仓库根的候选位置，按优先级排列。
var sheetPaths = []string{
	filepath.Join("docs", "表单（公开）.xlsx"),
	"表单（公开）.xlsx",
	filepath.Join("data", "表单（公开）.xlsx"),
}

var (
	once     sync.Once
	cached   string
	cachedOK bool
)

// RepoRoot 返回仓库根目录，找不到时 Skip 当前测试。
func RepoRoot(tb testing.TB) string {
	tb.Helper()
	if root, ok := findRepoRoot(); ok {
		return root
	}
	tb.Skip("找不到仓库根（缺少 docs/表单（公开）.xlsx 或 .gitignore）")
	return ""
}

// SheetPath 返回参数表路径，找不到时 Skip。
func SheetPath(tb testing.TB) string {
	tb.Helper()
	root := RepoRoot(tb)
	for _, rel := range sheetPaths {
		p := filepath.Join(root, rel)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	tb.Skipf("仓库根 %s 下找不到 表单（公开）.xlsx", root)
	return ""
}

// DataDir 返回数据目录路径，找不到时 Skip。
func DataDir(tb testing.TB) string {
	tb.Helper()
	root := RepoRoot(tb)
	p := filepath.Join(root, "data")
	if _, err := os.Stat(p); err != nil {
		tb.Skip("没有 data 目录")
	}
	return p
}

// FixtureDB 返回小巧的测试库路径（200 帧，覆盖两种帧长）。
func FixtureDB(tb testing.TB) string {
	tb.Helper()
	root := RepoRoot(tb)
	p := filepath.Join(root, "server", "internal", "store", "testdata", "fixture.db")
	if _, err := os.Stat(p); err != nil {
		tb.Skipf("缺少测试库 %s（运行 tools/make_fixture.py 生成）", p)
	}
	return p
}

// HasData 报告是否存在含日志的数据目录（不 Skip，供需要分支判断的测试用）。
func HasData() (string, bool) {
	root, ok := findRepoRoot()
	if !ok {
		return "", false
	}
	p := filepath.Join(root, "data")
	entries, err := os.ReadDir(p)
	if err != nil {
		return "", false
	}
	for _, e := range entries {
		if !e.IsDir() && filepath.Ext(e.Name()) == ".txt" {
			if info, err := e.Info(); err == nil && info.Size() > 0 {
				return p, true
			}
		}
	}
	return "", false
}

func findRepoRoot() (string, bool) {
	once.Do(func() {
		dir, err := os.Getwd()
		if err != nil {
			return
		}
		for i := 0; i < 8; i++ {
			for _, m := range rootMarkers {
				if _, err := os.Stat(filepath.Join(dir, m)); err == nil {
					cached, cachedOK = dir, true
					return
				}
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				return
			}
			dir = parent
		}
	})
	return cached, cachedOK
}
