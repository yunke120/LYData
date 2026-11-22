# -*- coding: utf-8 -*-
"""LYData RTYC.db 历史数据清理工具。

用法:
  python -I purge_before_202611.py measure            # 只读测量, 不改库
  python -I purge_before_202611.py delete [--vacuum]  # 分批删除 2026-11-01 之前的行
  python -I purge_before_202611.py backup DST         # 一致性快照备份(sqlite backup API)

边界: 删除解析后时间 < 2026-11-01 00:00:00 (本地时区) 的所有行;
      解析失败的行(时间无效)一律保留, 只删可证明是旧数据的行。
时间解析与 server/internal/dbstore/timeparse.go 的 ParseTime 逐段一致:
年月日按 -/ 分隔、时分秒按 : 分隔、毫秒按 . 分隔(不足3位右补零)。
"""
import re
import sqlite3
import sys
import time

DB_PATH = r"D:\Repos\LYData\db\RTYC.db"
# (年, 月, 日, 时, 分, 秒) 边界: 早于它即删除
CUTOFF = (2026, 11, 1, 0, 0, 0)

NUM = re.compile(r"\d+")


def parse_ymdhms(s):
    """镜像 Go ParseTime: 返回 (y,m,d,h,mi,s) 或 None。"""
    if not s:
        return None
    s = s.strip()
    if not s:
        return None
    sp = None
    for i, ch in enumerate(s):
        if ch in " T":
            sp = i
            break
    if not sp:
        return None
    date_part, time_part = s[:sp], s[sp + 1 :]

    def nums(text, n):
        # 与 Go splitNums 相同: 只认数字, 按分隔符切段, 空段失败
        out = []
        cur = ""
        for ch in text:
            if ch in "-/:":
                if cur == "":
                    return None
                out.append(int(cur))
                cur = ""
                continue
            if ch.isdigit():
                cur += ch
        if cur != "":
            out.append(int(cur))
        if len(out) < n:
            return None
        return out[:n]

    d = nums(date_part, 3)
    if d is None:
        return None
    # 时间部分可能带毫秒
    i = time_part.find(".")
    if i >= 0:
        time_part = time_part[:i]
    t = nums(time_part, 3)
    if t is None:
        return None
    return (d[0], d[1], d[2], t[0], t[1], t[2])


def is_old(t):
    return t is not None and t < CUTOFF


def open_ro():
    con = sqlite3.connect("file:%s?mode=ro" % DB_PATH.replace("\\", "/"), uri=True, timeout=30)
    con.execute("PRAGMA busy_timeout = 30000")
    return con


def measure():
    con = open_ro()
    cur = con.cursor()
    total = old = new = invalid = 0
    old_min_rowid = old_max_rowid = None
    new_min_rowid = None
    interleaved_new = 0  # rowid 小于 max(old_rowid) 的新行数(离散度指标)
    old_by_year = {}
    old_tmin = old_tmax = None
    t0 = time.time()
    cur.execute("SELECT rowid, nTime FROM RTYCTable ORDER BY rowid")
    while True:
        rows = cur.fetchmany(200_000)
        if not rows:
            break
        for rid, ntime in rows:
            total += 1
            t = parse_ymdhms(ntime)
            if t is None:
                invalid += 1
                continue
            if is_old(t):
                old += 1
                if old_min_rowid is None:
                    old_min_rowid = rid
                old_max_rowid = rid
                key = str(t[0]) if t[0] < 2026 else "%d-%02d" % (t[0], t[1])
                old_by_year[key] = old_by_year.get(key, 0) + 1
                if old_tmin is None or t < old_tmin:
                    old_tmin = t
                if old_tmax is None or t > old_tmax:
                    old_tmax = t
            else:
                new += 1
                if new_min_rowid is None:
                    new_min_rowid = rid
                if old_max_rowid is not None and rid < old_max_rowid:
                    interleaved_new += 1
    con.close()
    elapsed = time.time() - t0
    print("扫描完成, 用时 %.1fs" % elapsed)
    print("总行数          : %d" % total)
    print("待删(早于2026-11): %d" % old)
    print("保留(2026-11起) : %d" % new)
    print("时间无法解析    : %d (一律保留)" % invalid)
    if old:
        print("旧行 rowid 范围 : %s .. %s" % (old_min_rowid, old_max_rowid))
        print("旧数据时间范围  : %s ~ %s" % (old_tmin, old_tmax))
        print("按年分布        : %s" % dict(sorted(old_by_year.items())))
    if new:
        print("保留行首个 rowid: %s" % new_min_rowid)
        print("旧行之后混入的新行: %d (0=可按前缀整段删)" % interleaved_new)
    if total and old_max_rowid is not None and new_min_rowid is not None:
        gap_ok = interleaved_new == 0
        print("前缀删除可行    : %s" % ("是" if gap_ok and new_min_rowid > old_max_rowid else "否(需按 rowid 集合删)"))
    print("删除边界        : < %s (本地时区)" % (CUTOFF,))


def delete(do_vacuum):
    con = sqlite3.connect(DB_PATH, timeout=60, isolation_level=None)
    con.execute("PRAGMA busy_timeout = 30000")
    cur = con.cursor()

    # 1) 重新测量, 拿到删除计划(与 measure 同逻辑, 轻量版: 只要 rowid 分布)
    print("[1/3] 重扫边界…")
    old_max_rowid = None
    old_min_rowid = None
    interleaved_old_after_new = 0
    new_min_rowid = None
    total = old = 0
    outliers = []  # 位于保留区之后的散落旧行 rowid
    cur.execute("SELECT rowid, nTime FROM RTYCTable ORDER BY rowid")
    while True:
        rows = cur.fetchmany(200_000)
        if not rows:
            break
        for rid, ntime in rows:
            total += 1
            t = parse_ymdhms(ntime)
            if t is None:
                continue
            if is_old(t):
                old += 1
                if old_min_rowid is None:
                    old_min_rowid = rid
                old_max_rowid = rid
                if new_min_rowid is not None and rid > new_min_rowid:
                    interleaved_old_after_new += 1
                    outliers.append(rid)
            elif new_min_rowid is None:
                new_min_rowid = rid
    print("  总行=%d 待删=%d 前缀末尾=%s 散落旧行=%d" % (total, old, old_max_rowid, len(outliers)))

    # 2) 分批删除前缀 [old_min_rowid .. 前缀边界], 再删散落旧行
    #    前缀边界 = old_max_rowid(若旧行全部位于新行之前)
    t0 = time.time()
    deleted_total = 0
    CHUNK = 100_000
    if old_max_rowid is not None and new_min_rowid is not None and new_min_rowid > old_max_rowid:
        print("[2/3] 按前缀分批删除 (每批 %d rowid)…" % CHUNK)
        a = old_min_rowid
        while a <= old_max_rowid:
            b = min(a + CHUNK - 1, old_max_rowid)
            cur.execute("BEGIN IMMEDIATE")
            cur.execute("DELETE FROM RTYCTable WHERE rowid >= ? AND rowid <= ?", (a, b))
            n = cur.rowcount if cur.rowcount and cur.rowcount > 0 else 0
            cur.execute("COMMIT")
            deleted_total += n
            print("  rowid %d..%d: 删 %d (累计 %d, %.0fs)" % (a, b, n, deleted_total, time.time() - t0), flush=True)
            a = b + 1
    else:
        print("[2/3] 新旧行交错, 按 rowid 分批删除…")
        todo_prefix_end = (new_min_rowid - 1) if new_min_rowid is not None else (old_max_rowid or 0)
        a = old_min_rowid or 1
        while a <= todo_prefix_end:
            b = min(a + CHUNK - 1, todo_prefix_end)
            cur.execute("BEGIN IMMEDIATE")
            cur.execute("DELETE FROM RTYCTable WHERE rowid >= ? AND rowid <= ?", (a, b))
            n = cur.rowcount if cur.rowcount and cur.rowcount > 0 else 0
            cur.execute("COMMIT")
            deleted_total += n
            print("  rowid %d..%d: 删 %d (累计 %d, %.0fs)" % (a, b, n, deleted_total, time.time() - t0), flush=True)
            a = b + 1
    # 散落在保留区的旧行
    if outliers:
        print("  删除散落旧行 %d 个…" % len(outliers))
        for i in range(0, len(outliers), 1000):
            batch = outliers[i : i + 1000]
            cur.execute("BEGIN IMMEDIATE")
            cur.executemany("DELETE FROM RTYCTable WHERE rowid = ?", [(x,) for x in batch])
            cur.execute("COMMIT")
            deleted_total += len(batch)
            print("  散落 %d/%d (累计 %d)" % (min(i + 1000, len(outliers)), len(outliers), deleted_total), flush=True)

    print("[2/3] 完成: 共删 %d 行, 用时 %.0fs" % (deleted_total, time.time() - t0))

    # 3) 收尾
    pc, fl = cur.execute("PRAGMA page_count").fetchone(), None
    page_count = cur.execute("PRAGMA page_count").fetchone()[0]
    freelist = cur.execute("PRAGMA freelist_count").fetchone()[0]
    page_size = cur.execute("PRAGMA page_size").fetchone()[0]
    print("[3/3] page_count=%d freelist=%d (空闲约 %.1f GB)" % (
        page_count, freelist, freelist * page_size / 1e9))
    if do_vacuum:
        print("VACUUM 中(回收磁盘, 15GB 库约需 10-30 分钟)…", flush=True)
        t1 = time.time()
        cur.execute("VACUUM")
        print("VACUUM 完成, 用时 %.0fs" % (time.time() - t1))
        page_count = cur.execute("PRAGMA page_count").fetchone()[0]
        freelist = cur.execute("PRAGMA freelist_count").fetchone()[0]
    remain = cur.execute("SELECT count(*) FROM RTYCTable").fetchone()[0]
    print("剩余行数: %d; 库大小: %.2f GB" % (remain, page_count * page_size / 1e9))
    con.close()


def backup(dst):
    src = sqlite3.connect("file:%s?mode=ro" % DB_PATH.replace("\\", "/"), uri=True, timeout=30)
    src.execute("PRAGMA busy_timeout = 30000")
    dst_con = sqlite3.connect(dst)
    t0 = time.time()
    src.backup(dst_con)  # 页级流式复制, 一致性快照
    dst_con.close()
    src.close()
    print("备份完成: %s 用时 %.0fs" % (dst, time.time() - t0))


if __name__ == "__main__":
    cmd = sys.argv[1] if len(sys.argv) > 1 else ""
    if cmd == "measure":
        measure()
    elif cmd == "delete":
        delete("--vacuum" in sys.argv)
    elif cmd == "backup":
        backup(sys.argv[2])
    else:
        print(__doc__)
