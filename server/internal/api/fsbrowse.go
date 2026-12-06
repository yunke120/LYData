package api

import (
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// FsEntry 是目录浏览返回的一项。
type FsEntry struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	IsDir bool   `json:"isDir"`
	Size  int64  `json:"size"`
}

// handleFsBrowse 列出指定目录的子目录和 .db 文件；路径为空时返回盘符根。
//
// 浏览器 <input type=file> 出于安全不暴露绝对路径（File.path 已废弃），
// 所以"打开其他文件夹的数据库"必须由后端浏览目录并返回绝对路径。
func (s *Server) handleFsBrowse(w http.ResponseWriter, r *http.Request) {
	dir := strings.TrimSpace(r.URL.Query().Get("path"))
	if dir == "" {
		roots := listDriveRoots()
		entries := make([]FsEntry, 0, len(roots))
		for _, root := range roots {
			entries = append(entries, FsEntry{Name: root, Path: root, IsDir: true})
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"dir": "", "parent": "", "entries": entries,
		})
		return
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "路径无效: %v", err)
		return
	}
	fi, err := os.Stat(abs)
	if err != nil || !fi.IsDir() {
		writeErr(w, http.StatusBadRequest, "不是可浏览的目录: %s", abs)
		return
	}

	entries := []FsEntry{}
	if f, err := os.Open(abs); err == nil {
		if names, err := f.Readdirnames(-1); err == nil {
			for _, name := range names {
				full := filepath.Join(abs, name)
				info, err := os.Stat(full)
				if err != nil {
					continue
				}
				if info.IsDir() {
					entries = append(entries, FsEntry{Name: name, Path: full, IsDir: true})
				} else if strings.EqualFold(filepath.Ext(name), ".db") {
					entries = append(entries, FsEntry{Name: name, Path: full, Size: info.Size()})
				}
			}
		}
		f.Close()
	}
	// 目录在前，文件按名字；同类按名称排序
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"dir":    abs,
		"parent": filepath.Dir(abs),
		"entries": entries,
	})
}

// listDriveRoots 在 Windows 上返回各盘符根；其它平台返回 "/"。
func listDriveRoots() []string {
	roots := []string{}
	for c := 'A'; c <= 'Z'; c++ {
		root := string(c) + `:\`
		if fi, err := os.Stat(root); err == nil && fi.IsDir() {
			roots = append(roots, root)
		}
	}
	if len(roots) == 0 {
		roots = append(roots, string(os.PathSeparator))
	}
	return roots
}
