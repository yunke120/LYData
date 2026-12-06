//go:build !bundled

// 未指定 `-tags bundled` 时的空实现：程序会退回磁盘查找前端与参数表。
// 这样干净克隆无需预置任何二进制资源即可 go build / go test。

package assets

import (
	"errors"
	"io/fs"
)

var errNotBundled = errors.New("本次构建未内置前端（编译时未加 -tags bundled）")

func webFS() (fs.FS, error) { return nil, errNotBundled }

func sheetBytes() []byte { return nil }

func groupsBytes() []byte { return nil }

func hasWeb() bool { return false }
