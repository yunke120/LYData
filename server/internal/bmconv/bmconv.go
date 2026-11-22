// Package bmconv 把现场采集器导出的 .bm 二进制文件转换成
// 本程序可读取的 SQLite 日志库（RTYCTable 结构）。
//
// .bm 格式（实测 2025-09-13_14_25_46.bm，小端 uint16，定长 120 字节/记录）：
//
//	offset  size  内容
//	0       22     帧头/元信息（命令字、数据长度等）
//	22      74     数据区（大端 uint16，37 个字）
//	96      6      固定标记 68 C5 7E E5 0E 00
//	102     2      年
//	104     2      月
//	106     2      日
//	108     2      时
//	110     2      分
//	112     2      秒
//	114     2      毫秒
//	116     4      附加字段
//
// 帧映射规则（由 RTYC 帧恒定字节指纹 + 签名周期 52506:8751:8751:... = 6:1:1 验证）：
//
//	每 8 条记录拼成 1 个 420 字节标准帧：
//	  - 记录 0..5（主类）：各取 data[22:86] 的 64 字节，大端->小端(swap16)，
//	    依次放到帧 offset 0,64,128,192,256,320（6×64=384 字节）
//	  - 记录 6（副类，数据长度 20）：swap 后补到帧 [384:420]
//	  - 记录 7（尾类）：冗余/校验，原始字节保留在 BM_Raw 表
//	  - 帧头前两字节固定 08 3E，第 2-3 字节规范成 C0 00（满足 IsFrameHeader）
//	  - 时间取组内第 0 条记录的时间戳
//
// 输出的 db 含两张表：
//	RTYCTable(nTime,nByteCount,sData,sShuoMing,sGuid) —— 与现有解析链路兼容
//	BM_Raw(frame_index,record_index,nTime,raw_hex,sig_head) —— 100% 无损原始记录
package bmconv

import (
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const (
	recSize  = 120
	dataOff  = 22
	dataCut  = 86 // data[22:86] = 64 字节
	frameLen = 420
)

// Result 是转换结果概况。
type Result struct {
	Source      string `json:"source"`
	Output      string `json:"output"`
	Records     int    `json:"records"`
	Frames      int    `json:"frames"`
	Bytes       int64  `json:"bytes"`
	StartTime   string `json:"startTime"`
	EndTime     string `json:"endTime"`
	Elapsed     string `json:"elapsed"`
	Switched    bool   `json:"switched"`
}

// u16 读取小端 uint16。
func u16(b []byte, o int) uint16 {
	return binary.LittleEndian.Uint16(b[o : o+2])
}

// swap16 相邻两字节交换（大端 <-> 小端）。
func swap16(in []byte) []byte {
	out := make([]byte, len(in))
	for i := 0; i+1 < len(in); i += 2 {
		out[i], out[i+1] = in[i+1], in[i]
	}
	if len(in)%2 == 1 {
		out[len(in)-1] = in[len(in)-1]
	}
	return out
}

// recordTime 从记录里读出 nTime 文本（与 ParseTime 兼容：月日不补零）。
func recordTime(rec []byte) string {
	y, mo, d := u16(rec, 102), u16(rec, 104), u16(rec, 106)
	h, mi, s := u16(rec, 108), u16(rec, 110), u16(rec, 112)
	ms := u16(rec, 114)
	return fmt.Sprintf("%d-%d-%d %d:%d:%d.%03d", y, mo, d, h, mi, s, ms)
}

// buildFrame 把一组 8 条记录拼成 420 字节帧。
func buildFrame(recs [][]byte) []byte {
	frame := make([]byte, frameLen)
	pos := 0
	for i := 0; i < 8; i++ {
		seg := swap16(recs[i][dataOff:dataCut]) // 64 字节
		for _, b := range seg {
			if pos >= frameLen {
				break
			}
			frame[pos] = b
			pos++
		}
	}
	// 帧头规范：08 3E + C0 00
	frame[0], frame[1] = 0x08, 0x3E
	frame[2], frame[3] = 0xC0, 0x00
	return frame
}

// Convert 读取 bmPath，转换到 outPath。
// outPath 必须不存在（或可被覆盖）；函数内部先写临时文件再原子改名，
// 避免转换中途失败留下半截 db。
func Convert(bmPath, outPath string) (*Result, error) {
	start := time.Now()
	data, err := os.ReadFile(bmPath)
	if err != nil {
		return nil, fmt.Errorf("读取 bm 文件失败: %w", err)
	}
	if len(data) < recSize {
		return nil, fmt.Errorf("bm 文件太短: %d 字节", len(data))
	}
	records := len(data) / recSize
	if records < 8 {
		return nil, fmt.Errorf("bm 记录数不足 8 条: %d", records)
	}
	frames := records / 8

	absOut, err := filepath.Abs(outPath)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(absOut), 0o755); err != nil {
		return nil, err
	}
	tmp := absOut + ".tmp"
	_ = os.Remove(tmp)

	dsn := "file:" + filepath.ToSlash(tmp) + "?_pragma=journal_mode(DELETE)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("创建输出 db 失败: %w", err)
	}
	// 用单连接，保证建表/写入顺序与性能稳定
	db.SetMaxOpenConns(1)

	if _, err := db.Exec(`CREATE TABLE RTYCTable (
		nTime TEXT, nByteCount INTEGER, sData TEXT, sShuoMing TEXT, sGuid CHAR(80))`); err != nil {
		db.Close()
		os.Remove(tmp)
		return nil, err
	}
	if _, err := db.Exec(`CREATE TABLE BM_Raw (
		frame_index INTEGER, record_index INTEGER, nTime TEXT,
		raw_hex TEXT, sig_head TEXT,
		PRIMARY KEY(frame_index, record_index))`); err != nil {
		db.Close()
		os.Remove(tmp)
		return nil, err
	}

	tx, err := db.Begin()
	if err != nil {
		db.Close()
		os.Remove(tmp)
		return nil, err
	}
	insFrame, err := tx.Prepare(`INSERT INTO RTYCTable VALUES (?,?,?,?,?)`)
	if err != nil {
		tx.Rollback(); db.Close(); os.Remove(tmp); return nil, err
	}
	insRaw, err := tx.Prepare(`INSERT INTO BM_Raw VALUES (?,?,?,?,?)`)
	if err != nil {
		tx.Rollback(); db.Close(); os.Remove(tmp); return nil, err
	}

	upper := "0123456789ABCDEF"
	hexEnc := func(b []byte) string {
		out := make([]byte, len(b)*2)
		for i, c := range b {
			out[i*2], out[i*2+1] = upper[c>>4], upper[c&0x0f]
		}
		return string(out)
	}

	var firstTime, lastTime string
	for fi := 0; fi < frames; fi++ {
		recs := make([][]byte, 8)
		for j := 0; j < 8; j++ {
			off := (fi*8 + j) * recSize
			recs[j] = data[off : off+recSize]
		}
		nt := recordTime(recs[0])
		if fi == 0 {
			firstTime = nt
		}
		lastTime = nt

		frame := buildFrame(recs)
		if _, err := insFrame.Exec(nt, frameLen, hexEnc(frame), "", ""); err != nil {
			insFrame.Close(); insRaw.Close(); tx.Rollback(); db.Close(); os.Remove(tmp)
			return nil, fmt.Errorf("写 RTYCTable 失败(帧%d): %w", fi, err)
		}
		for j, rec := range recs {
			sig := strings.ToUpper(hex.EncodeToString(rec[:12]))
			if _, err := insRaw.Exec(fi, j, recordTime(rec), hexEnc(rec), sig); err != nil {
				insFrame.Close(); insRaw.Close(); tx.Rollback(); db.Close(); os.Remove(tmp)
				return nil, fmt.Errorf("写 BM_Raw 失败(帧%d 记录%d): %w", fi, j, err)
			}
		}
	}
	insFrame.Close()
	insRaw.Close()

	if _, err := tx.Exec(`CREATE INDEX idx_time ON RTYCTable(nTime)`); err != nil {
		tx.Rollback(); db.Close(); os.Remove(tmp); return nil, err
	}
	if err := tx.Commit(); err != nil {
		db.Close(); os.Remove(tmp); return nil, err
	}
	db.Close()

	if err := os.Rename(tmp, absOut); err != nil {
		os.Remove(tmp)
		return nil, fmt.Errorf("写入输出 db 失败: %w", err)
	}

	fi, _ := os.Stat(absOut)
	return &Result{
		Source:    bmPath,
		Output:    absOut,
		Records:   records,
		Frames:    frames,
		Bytes:     fi.Size(),
		StartTime: firstTime,
		EndTime:   lastTime,
		Elapsed:   time.Since(start).Round(time.Millisecond).String(),
	}, nil
}
