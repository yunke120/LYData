# -*- coding: utf-8 -*-
"""把 .bm 按 8 记录拼成 1 个 420 字节 RTYC 帧，写入独立新 db。

实测拼接规则（由 RTYC 帧恒定字节指纹 + 签名周期验证）：
  每 8 条 120 字节记录构成 1 组（组周期由签名 52506:8751:8751:... = 6:1:1 印证）：
    - 记录 0..5（主类，签名 010001002200000020000100）：
        取 data[22:86] 共 64 字节，大端->小端(swap16)，依次放到帧 offset 0,64,128,192,256,320
        => 6 × 64 = 384 字节，覆盖帧 [0:384]
    - 记录 6（副类，签名 010001001400000012000100）：
        取 data[22:86] 64 字节 swap，放到帧 [384:420]（只需前 36 字节）
    - 记录 7（尾类，签名 000001002200000020000100）：
        补充数据，帧已满 420 时作为冗余/校验记录，原始字节存入 BM_Raw
  最终帧 = 8 条拼接后取前 420 字节；帧头规范成 083EC，其余为真实采集数据。

时间取该组第 0 条记录的时间戳。

用法:
    python bm_to_db_8to1.py <bm> <out_db> [--frames N]
"""
import argparse
import os
import sqlite3
import struct
import time

FRAME_SIZE = 420
BM_REC = 120
DATA_OFF, DATA_CUT = 22, 86   # 每条记录取 64 字节


def u16(b, o):
    return struct.unpack_from("<H", b, o)[0]


def swap16(buf):
    """大端 <-> 小端：相邻两字节交换。"""
    return bytes(x for p in zip(buf[1::2], buf[0::2]) for x in p)


def group_time(rec):
    y, mo, d, h, mi, s, ms = (u16(rec, 102), u16(rec, 104), u16(rec, 106),
                              u16(rec, 108), u16(rec, 110), u16(rec, 112), u16(rec, 114))
    return f"{y}-{mo}-{d} {h}:{mi}:{s}.{ms:03d}"


def build_frame(group):
    """8 条记录 -> 420 字节帧。"""
    parts = [swap16(g[DATA_OFF:DATA_CUT]) for g in group]  # 8 × 64 字节
    frame = bytearray(b"".join(parts)[:FRAME_SIZE])
    # 帧头命令字规范：前两字节 08 3E 保持，第 2-3 字节规范成 C0 00
    frame[0:2] = b"\x08\x3e"
    frame[2:4] = b"\xc0\x00"
    return bytes(frame)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("bm")
    ap.add_argument("out_db")
    ap.add_argument("--frames", type=int, default=0, help="只转前 N 个逻辑帧（调试）")
    args = ap.parse_args()

    t0 = time.time()
    with open(args.bm, "rb") as f:
        bm = f.read()
    total_rec = len(bm) // BM_REC
    total_frames = total_rec // 8
    n = total_frames if args.frames <= 0 else min(args.frames, total_frames)
    rem = total_rec % 8
    print(f"bm: {len(bm)} 字节 = {total_rec} 条记录 = {total_frames} 帧" +
          (f" (+{rem} 残余记录)" if rem else ""), flush=True)
    print(f"本次转换 {n} 帧（每帧 8 记录 -> 420 字节）", flush=True)

    if os.path.exists(args.out_db):
        os.remove(args.out_db)
    con = sqlite3.connect(args.out_db)
    con.execute("PRAGMA journal_mode=DELETE")
    con.execute("PRAGMA synchronous=NORMAL")
    con.execute("""CREATE TABLE RTYCTable (
        nTime TEXT, nByteCount INTEGER, sData TEXT, sShuoMing TEXT, sGuid CHAR(80))""")
    con.execute("""CREATE TABLE BM_Raw (
        frame_index INTEGER, record_index INTEGER, nTime TEXT,
        raw_hex TEXT, sig_head TEXT,
        PRIMARY KEY(frame_index, record_index))""")

    batch, raw_batch = [], []
    for fi in range(n):
        group = [bm[(fi*8 + j)*BM_REC:(fi*8 + j + 1)*BM_REC] for j in range(8)]
        ntime = group_time(group[0])
        frame = build_frame(group)
        sdata = frame.hex().upper()
        batch.append((ntime, FRAME_SIZE, sdata, "", ""))
        for j, g in enumerate(group):
            raw_batch.append((fi, j, group_time(g), g.hex().upper(), g[:12].hex().upper()))

        if len(batch) >= 1000:
            con.executemany("INSERT INTO RTYCTable VALUES (?,?,?,?,?)", batch)
            con.executemany("INSERT INTO BM_Raw VALUES (?,?,?,?,?)", raw_batch)
            batch.clear(); raw_batch.clear()

    if batch:
        con.executemany("INSERT INTO RTYCTable VALUES (?,?,?,?,?)", batch)
        con.executemany("INSERT INTO BM_Raw VALUES (?,?,?,?,?)", raw_batch)
    con.commit()
    con.execute("CREATE INDEX idx_time ON RTYCTable(nTime)")
    con.commit()

    cnt = con.execute("SELECT count(*) FROM RTYCTable").fetchone()[0]
    rawcnt = con.execute("SELECT count(*) FROM BM_Raw").fetchone()[0]
    first = con.execute("SELECT nTime,substr(sData,1,16) FROM RTYCTable LIMIT 1").fetchone()
    last = con.execute("SELECT nTime,substr(sData,1,16) FROM RTYCTable ORDER BY rowid DESC LIMIT 1").fetchone()
    con.close()

    print(f"完成: {cnt} 帧写入 RTYCTable, {rawcnt} 条原始记录写入 BM_Raw", flush=True)
    print(f"首帧: {first}", flush=True)
    print(f"末帧: {last}", flush=True)
    print(f"耗时: {time.time()-t0:.1f}s", flush=True)
    print(f"输出: {args.out_db} ({os.path.getsize(args.out_db)} 字节)", flush=True)


if __name__ == "__main__":
    main()
