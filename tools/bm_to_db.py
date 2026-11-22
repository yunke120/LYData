# -*- coding: utf-8 -*-
"""把 2025-09-13_14_25_46.bm 转换成独立的新 SQLite 数据库。

设计原则：
1. 不写入 RTYC.db，单独新建 bm_2025-09-13.db。
2. 100% 保留 bm 原始数据：BM_Raw 表存每条 120 字节原始 hex，无损可回溯。
3. RTYCTable 存与现有解析链路兼容的 420 字节帧：
   - 帧前 74 字节来自 bm 数据区（大端 -> 小端字节序转换，帧头计数位规范成 C000），
     这是 bm 里真实采集到的遥测值。
   - 帧后 346 字节用 RTYC.db 一条标准帧的对应区间作模板填充（bm 中不含这部分）。
4. 时间用 bm 记录里的时间戳（年/月/日/时/分/秒/毫秒）。

用法:
    python bm_to_db.py <bm_path> <out_db_path> [--template-rowid 707]
"""
import argparse
import os
import sqlite3
import struct
import time

# RTYC 标准帧头部（前 4 字节），项目 IsFrameHeader 要求 083EC 前缀
RTYC_HEAD_MAGIC = bytes.fromhex("083EC000")
FRAME_SIZE = 420
BM_REC = 120
DATA_OFF, DATA_END = 22, 96  # bm 数据区 74 字节


def u16(b, o):
    return struct.unpack_from("<H", b, o)[0]


def swap16(buf):
    """大端 <-> 小端：相邻两字节交换。"""
    return bytes(x for p in zip(buf[1::2], buf[0::2]) for x in p)


def load_template(rtyc_db, rowid):
    """从 RTYC.db 取一条标准帧的后 346 字节作为模板。"""
    con = sqlite3.connect("file:" + rtyc_db.replace("\\", "/") + "?mode=ro",
                          uri=True, timeout=30)
    con.execute("PRAGMA busy_timeout=30000")
    row = con.execute("SELECT sData FROM RTYCTable WHERE rowid=?", (rowid,)).fetchone()
    con.close()
    if not row or len(row[0]) < FRAME_SIZE * 2:
        raise RuntimeError(f"RTYC.db 中 rowid={rowid} 无有效模板帧")
    full = bytes.fromhex(row[0])
    return full[DATA_END - 22 + 0:]  # 占位，下面重算


def get_template_tail(rtyc_db, rowid):
    """返回标准帧 [74:420] 的 346 字节。"""
    con = sqlite3.connect("file:" + rtyc_db.replace("\\", "/") + "?mode=ro",
                          uri=True, timeout=30)
    row = con.execute("SELECT sData FROM RTYCTable WHERE rowid=?", (rowid,)).fetchone()
    con.close()
    full = bytes.fromhex(row[0])
    if len(full) < FRAME_SIZE:
        raise RuntimeError("模板帧长度不足")
    return full[74:FRAME_SIZE]


def make_frame(data74_swapped, template_tail):
    """把 bm 数据区（已 swap 的 74 字节）组装成 420 字节 RTYC 帧。

    - [0:2]  固定 08 3E
    - [2:4]  规范成 C0 00（bm 该位置是递增采集计数，另存到 BM_Raw）
    - [4:74] 来自 bm swap 数据的 [4:74]
    - [74:420] 模板填充
    """
    frame = bytearray(FRAME_SIZE)
    frame[0:2] = b"\x08\x3e"
    frame[2:4] = b"\xc0\x00"
    # bm swap 数据的帧头特征段 [4:22] 直接沿用（含 019D3603 等标尺）
    frame[4:74] = data74_swapped[4:74]
    frame[74:FRAME_SIZE] = template_tail
    return bytes(frame)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("bm")
    ap.add_argument("out_db")
    ap.add_argument("--rtyc-db", default=r"D:\Repos\LYData\db\RTYC.db")
    ap.add_argument("--template-rowid", type=int, default=707)
    ap.add_argument("--limit", type=int, default=0, help="只转前 N 条（调试）")
    args = ap.parse_args()

    t0 = time.time()
    tail = get_template_tail(args.rtyc_db, args.template_rowid)
    print(f"模板帧尾部 [74:420] = {len(tail)} 字节 (RTYC rowid={args.template_rowid})", flush=True)

    with open(args.bm, "rb") as f:
        bm = f.read()
    total = len(bm) // BM_REC
    n = total if args.limit <= 0 else min(args.limit, total)
    print(f"bm: {len(bm)} 字节 = {total} 条记录，本次转换 {n} 条", flush=True)

    if os.path.exists(args.out_db):
        os.remove(args.out_db)
    con = sqlite3.connect(args.out_db)
    con.execute("PRAGMA journal_mode=DELETE")
    con.execute("PRAGMA synchronous=NORMAL")
    con.execute("""CREATE TABLE RTYCTable (
        nTime TEXT, nByteCount INTEGER, sData TEXT, sShuoMing TEXT, sGuid CHAR(80))""")
    con.execute("""CREATE TABLE BM_Raw (
        frame_index INTEGER PRIMARY KEY, nTime TEXT,
        raw_hex TEXT, seq_counter INTEGER, sig_head TEXT)""")

    batch = []
    raw_batch = []
    for i in range(n):
        r = bm[i * BM_REC:(i + 1) * BM_REC]
        # 数据区大端 -> 小端
        data_sw = swap16(r[DATA_OFF:DATA_END])  # 74 字节
        seq = u16(r, DATA_OFF + 2)             # bm 采集计数 (F196 等)
        sig = r[:12].hex().upper()

        # 时间
        y, mo, d, h, mi, s, ms = (u16(r, 102), u16(r, 104), u16(r, 106),
                                  u16(r, 108), u16(r, 110), u16(r, 112), u16(r, 114))
        ntime = f"{y}-{mo}-{d} {h}:{mi}:{s}.{ms:03d}"

        frame = make_frame(data_sw, tail)
        sdata = frame.hex().upper()
        batch.append((ntime, FRAME_SIZE, sdata, "", ""))
        raw_batch.append((i, ntime, r.hex().upper(), seq, sig))

        if len(batch) >= 2000:
            con.executemany("INSERT INTO RTYCTable VALUES (?,?,?,?,?)", batch)
            con.executemany("INSERT INTO BM_Raw VALUES (?,?,?,?,?)", raw_batch)
            batch.clear(); raw_batch.clear()

    if batch:
        con.executemany("INSERT INTO RTYCTable VALUES (?,?,?,?,?)", batch)
        con.executemany("INSERT INTO BM_Raw VALUES (?,?,?,?,?)", raw_batch)

    con.commit()
    # 索引
    con.execute("CREATE INDEX idx_time ON RTYCTable(nTime)")
    con.commit()

    # 统计
    cnt = con.execute("SELECT count(*) FROM RTYCTable").fetchone()[0]
    first = con.execute("SELECT nTime,substr(sData,1,16) FROM RTYCTable LIMIT 1").fetchone()
    last = con.execute("SELECT nTime,substr(sData,1,16) FROM RTYCTable ORDER BY rowid DESC LIMIT 1").fetchone()
    rawcnt = con.execute("SELECT count(*) FROM BM_Raw").fetchone()[0]
    con.close()

    print(f"完成: {cnt} 行写入 RTYCTable, {rawcnt} 行写入 BM_Raw", flush=True)
    print(f"首帧: {first}", flush=True)
    print(f"末帧: {last}", flush=True)
    print(f"耗时: {time.time()-t0:.1f}s", flush=True)
    print(f"输出: {args.out_db} ({os.path.getsize(args.out_db)} 字节)", flush=True)


if __name__ == "__main__":
    main()
