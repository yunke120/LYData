//go:build bundled

// 本文件只在 `-tags bundled` 时编译，用于把打包时拷入的资源 embed 进二进制。
// 见 assets.go 的说明。

package assets

import (
	"embed"
	"io/fs"
)

// web 是前端构建产物（index.html + assets/）。
//
//go:embed all:web
var web embed.FS

// sheet 是内置参数表（打包时以 params.xlsx 的名字拷入）。
//
//go:embed params.xlsx
var sheet []byte

// groups 是内置参数分组表（打包时以 groups.xlsx 的名字拷入）。
//
//go:embed groups.xlsx
var groups []byte

func webFS() (fs.FS, error) { return fs.Sub(web, "web") }

func sheetBytes() []byte { return sheet }

func groupsBytes() []byte { return groups }

func hasWeb() bool {
	entries, err := web.ReadDir("web")
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.Name() == "index.html" {
			return true
		}
	}
	return false
}
