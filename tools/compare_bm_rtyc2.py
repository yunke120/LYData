# -*- coding: utf-8 -*-
"""深入对比 .bm 8记录组 与 RTYC.db sData 的字段映射。只读。"""
import sqlite3, struct, binascii

DB = r"D:\Repos\LYData\db\RTYC.db"
BM = r"D:\Repos\LYData\db\2025-09-13_14_25_46.bm"
con = sqlite3.connect("file:" + DB.replace("\\","/") + "?mode=ro", uri=True, timeout=30)

# 找一条有效 sData（非全零）的样本，查前面几行
print("=== find valid RTYC rows ===", flush=True)
rows = con.execute("SELECT rowid,nTime,nByteCount,sData FROM RTYCTable WHERE sData LIKE '%083%' OR sData LIKE '%70%' ORDER BY rowid LIMIT 5").fetchall()
if not rows:
    rows = con.execute("SELECT rowid,nTime,nByteCount,sData FROM RTYCTable ORDER BY rowid LIMIT 100").fetchall()
for rid, nt, nb, sd in rows[:5]:
    print(f"rowid={rid} nTime={nt} nb={nb} len={len(sd)} head={sd[:120]}", flush=True)

# 取一条非零样本做字节展开
sample = None
for rid, nt, nb, sd in con.execute("SELECT rowid,nTime,nByteCount,sData FROM RTYCTable LIMIT 2000"):
    if sd.strip('0') and len(sd) >= 840:
        sample = (rid, nt, nb, sd); break
if sample:
    rid, nt, nb, sd = sample
    raw = bytes.fromhex(sd)
    print(f"\n=== RTYC valid sample rowid={rid} nTime={nt} bytes={len(raw)} ===", flush=True)
    for off in range(0, min(len(raw),420), 22):
        print(f"  [{off:3d}] " + " ".join(f"{x:02X}" for x in raw[off:off+22]), flush=True)
    # 参数区 22..418 (396 bytes) u16
    print("  payload[22:418] u16 LE first 50:", flush=True)
    print("   ", " ".join(f"{x:04X}" for x in struct.unpack_from("<50H", raw, 22)), flush=True)

# .bm 前 8 条记录的 data 段（22..96，74字节）拼起来
with open(BM,"rb") as f:
    bm = f.read()
print("\n=== bm 8 records: each data[22:96] (74B) ===", flush=True)
recs_data = []
for i in range(8):
    d = bm[i*120+22:i*120+96]
    recs_data.append(d)
    print(f"  bm#{i} data: " + " ".join(f"{x:02X}" for x in d[:40]), flush=True)

# 尝试 8条记录交错解包：每条记录取 data 前 N 个 u16，拼成列
print("\n=== bm data[22:] u16 LE first 20 per record ===", flush=True)
for i in range(8):
    d = bm[i*120+22:i*120+96]
    print(f"  bm#{i}: " + " ".join(f"{x:04X}" for x in struct.unpack_from("<37H", d, 0)), flush=True)

# 头尾中的时间戳字段
print("\n=== bm 8 records time fields ===", flush=True)
for i in range(8):
    r = bm[i*120:(i+1)*120]
    t = struct.unpack_from("<7H", r, 102)
    print(f"  bm#{i}: {t}  tail96-102={r[96:102].hex().upper()}", flush=True)

con.close()
