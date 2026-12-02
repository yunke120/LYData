package api

import (
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"lydata/server/internal/dbops"
)

// handleDbSplit 按时间把源库切成两个新库。
//
// 参数：
//   src     —— 源库路径（缺省为当前数据源）
//   splitAt —— 切分时间 'YYYY-MM-DD HH:mm:ss[.mmm]'
//   before  —— 早于切分时间的结果路径（缺省自动生成）
//   after   —— 不早于切分时间的结果路径（缺省自动生成）
func (s *Server) handleDbSplit(w http.ResponseWriter, r *http.Request) {
	src := strings.TrimSpace(r.URL.Query().Get("src"))
	if src == "" {
		if s.Store != nil {
			src = s.Store.Root()
		}
	}
	if src == "" {
		writeErr(w, http.StatusBadRequest, "缺少 src 参数")
		return
	}
	absSrc, err := filepath.Abs(src)
	if err != nil || !looksLikeDbFile(absSrc) {
		writeErr(w, http.StatusBadRequest, "源库无效: %s", src)
		return
	}
	splitAt := strings.TrimSpace(r.URL.Query().Get("splitAt"))
	if splitAt == "" {
		writeErr(w, http.StatusBadRequest, "缺少 splitAt 参数（切分时间）")
		return
	}

	dir := filepath.Dir(absSrc)
	stem := strings.TrimSuffix(filepath.Base(absSrc), filepath.Ext(absSrc))
	stamp := time.Now().Format("20060102_150405")
	before := strings.TrimSpace(r.URL.Query().Get("before"))
	if before == "" {
		before = filepath.Join(dir, fmt.Sprintf("%s_before_%s.db", stem, stamp))
	}
	after := strings.TrimSpace(r.URL.Query().Get("after"))
	if after == "" {
		after = filepath.Join(dir, fmt.Sprintf("%s_after_%s.db", stem, stamp))
	}
	if samePath(before, absSrc) || samePath(after, absSrc) || samePath(before, after) {
		writeErr(w, http.StatusBadRequest, "输出库不能覆盖源库，且两个输出必须不同")
		return
	}

	res, err := dbops.Split(absSrc, before, after, splitAt)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "切片失败: %v", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok": true, "result": res,
		"message": fmt.Sprintf("已切分 %d + %d 帧", res.BeforeN, res.AfterN),
	})
}

// handleDbMerge 把两个库合并为一个新库。
//
// 参数：
//   a —— 前半库路径
//   b —— 后半库路径
//   output —— 输出库路径（缺省自动生成）
func (s *Server) handleDbMerge(w http.ResponseWriter, r *http.Request) {
	a := strings.TrimSpace(r.URL.Query().Get("a"))
	b := strings.TrimSpace(r.URL.Query().Get("b"))
	if a == "" || b == "" {
		writeErr(w, http.StatusBadRequest, "缺少 a 或 b 参数（两个源库）")
		return
	}
	absA, err := filepath.Abs(a)
	if err != nil || !looksLikeDbFile(absA) {
		writeErr(w, http.StatusBadRequest, "库A无效: %s", a)
		return
	}
	absB, err := filepath.Abs(b)
	if err != nil || !looksLikeDbFile(absB) {
		writeErr(w, http.StatusBadRequest, "库B无效: %s", b)
		return
	}
	if samePath(absA, absB) {
		writeErr(w, http.StatusBadRequest, "两个源库不能是同一个文件")
		return
	}

	dir := filepath.Dir(absA)
	stemA := strings.TrimSuffix(filepath.Base(absA), filepath.Ext(absA))
	stemB := strings.TrimSuffix(filepath.Base(absB), filepath.Ext(absB))
	stamp := time.Now().Format("20060102_150405")
	output := strings.TrimSpace(r.URL.Query().Get("output"))
	if output == "" {
		output = filepath.Join(dir, fmt.Sprintf("%s__%s_merged_%s.db", stemA, stemB, stamp))
	}
	if samePath(output, absA) || samePath(output, absB) {
		writeErr(w, http.StatusBadRequest, "输出库不能覆盖源库")
		return
	}

	res, err := dbops.Merge(absA, absB, output)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "组合失败: %v", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok": true, "result": res,
		"message": fmt.Sprintf("已合并 %d + %d = %d 帧", res.RowsA, res.RowsB, res.Total),
	})
}
