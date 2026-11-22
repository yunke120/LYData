# -*- coding: utf-8 -*-
"""对比 .bm 帧结构与 RTYC.db 的 sData 字段。只读。"""
import sqlite3
import struct
import time

DB = r"D:\Repos\LYData\db\RTYC.db"
BM = r"D:\Repos\LYData\db\2025-09-13_14_25_46.bm"
con = sqlite3.connect("file:" + DB.replace("\\", "/") + "?mode=ro", uri=True, timeout=30)
con.execute("PRAGMA busy_timeout=30000")

print("=== RTYC.db 3 条样本行 ===", flush=True)
rows = con.execute("SELECT rowid,nTime,nByteCount,length(sData),sData FROM RTYCTable ORDER BY rowid LIMIT 3").fetchall()
for rid, nt, nb, ln, sd in rows:
    print(f"rowid={rid} nTime={nt!r} nByteCount={nb} len(sData)={ln}", flush=True)
    print(f"  sData[:160] = {sd[:160]}", flush=True)
    print(f"  sData[-80:] = {sd[-80:]}", flush=True)

# 解析第一条 sData 为字节
sd = rows[0][4]
raw = bytes.fromhex(sd)
print(f"\n=== RTYC sData 解析 (bytes={len(raw)}) ===", flush=True)
def show(name, buf, n=48):
    print(f"{name} [{len(buf)} bytes]: " + " ".join(f"{x:02X}" for x in buf[:n]), flush=True)
show("RTYC full[0:]", raw)
show("RTYC header[0:22]", raw[:22])
show("RTYC payload[22:]", raw[22:])
# payload 用 u16 小端展开
print("RTYC payload u16 LE (first 37):", " ".join(f"{x:04X}" for x in struct.unpack_from("<37H", raw, 22)), flush=True)
print("RTYC payload u16 BE (first 37):", " ".join(f"{x:04X}" for x in struct.unpack_from(">37H", raw, 22)), flush=True)
print("RTYC full u16 LE (first 20):   ", " ".join(f"{x:04X}" for x in struct.unpack_from("<20H", raw, 0)), flush=True)

print("\n=== .bm 前 8 条 120B 记录 ===", flush=True)
with open(BM, "rb") as f:
    bm = f.read()
for i in range(8):
    r = bm[i*120:(i+1)*120]
    h = r[:22]; d = r[22:96]; t = r[96:]
    print(f"bm#{i}: head={h.hex().upper()}", flush=True)
    print(f"       data={d.hex().upper()}", flush=True)
    print(f"       tail={t.hex().upper()}", flush=True)

# 8 条记录拼起来
grp = b"".join(bm[i*120:(i+1)*120] for i in range(8))
print(f"\n8-record group = {len(grp)} bytes", flush=True)
print("group u16 LE first 40:", " ".join(f"{x:04X}" for x in struct.unpack_from("<40H", grp, 0)), flush=True)

con.close()
