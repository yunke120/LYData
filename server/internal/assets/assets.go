// Package assets 把前端构建产物与参数表嵌进二进制，让分发包开箱即用。
//
// 资源由 scripts/build_x64.ps1 在打包时从 web/dist 与参数表拷入：
//   - web/          前端产物（index.html + assets/）
// 拷入后用 `-tags bundled` 编译即把两者 embed 进可执行文件。
// 平时开发（无 -tags）时本包返回空资源，程序改用 -web / -sheet 或磁盘查找。
//
// 这样做是为了让「干净克隆」也能直接 go build / go test：
// go:embed 要求目标存在，若硬编码则仓库里必须长期放一份几百 KB 的产物。
package assets

import "io/fs"

// SheetName 是内置参数表的显示名（原始文件名，go:embed 不接受中文名，
// 因此打包时以 params.xlsx 的名字拷入）。
const SheetName = "表单（公开）.xlsx"

// WebFS 返回内置前端文件系统。
func WebFS() (fs.FS, error) { return webFS() }

// SheetBytes 返回内置参数表的 xlsx 字节。
func SheetBytes() []byte { return sheetBytes() }

// GroupsBytes 返回内置参数分组表的 xlsx 字节（未内置时为 nil）。
func GroupsBytes() []byte { return groupsBytes() }

// HasWeb 报告是否嵌入了前端。
func HasWeb() bool { return hasWeb() }
