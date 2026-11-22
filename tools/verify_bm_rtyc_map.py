# -*- coding: utf-8 -*-
"""精确验证 .bm 记录与 RTYC.db sData 的字节级映射关系（只读）。

假设：bm.data[22:96] 是大端 u16 数组，byte-swap 后 = RTYC 帧的前 74 字节。
"""
import sqlite3, struct

DB = r"D:\Repos\LYData\db\RTYC.db"
BM = r"D:\Repos\LYData\db\2025-09-13_14_25_46.bm"
con = sqlite3.connect("file:" + DB.replace("\\","/") + "?mode=ro", uri=True, timeout=30)

# RTYC 有效帧（取 rowid=707）
sd = con.execute("SELECT sData FROM RTYCTable WHERE rowid=707").fetchone()[0]
rt = bytes.fromhex(sd)
print(f"RTYC rowid=707 frame = {len(rt)} bytes", flush=True)

with open(BM,"rb") as f:
    bm = f.read()

def swap16(buf):
    """每两字节交换（大端<->小端）"""
    return bytes(b for pair in zip(buf[1::2], buf[0::2]) for b in pair)

# bm#0 数据区候选偏移
r0 = bm[0:120]
print("\n=== bm#0 各候选数据段 byte-swap 后 vs RTYC 前 N 字节 ===", flush=True)
for off, length, name in [(22,74,'data[22:96]'), (22,96,'data[22:118]'),
                          (0,120,'full[0:120]'), (44,74,'data[44:118]')]:
    seg = r0[off:off+length]
    sw = swap16(seg)
    same = sum(1 for i in range(min(len(sw), len(rt))) if sw[i]==rt[i])
    print(f"  {name:16} swap-> rt[:{min(len(sw),len(rt))}] 逐字节相同 {same}/{min(len(sw),len(rt))}", flush=True)
    print(f"    bm_swap[0:32] = {sw[:32].hex().upper()}", flush=True)
    print(f"    rt       [0:32] = {rt[:32].hex().upper()}", flush=True)

# 精确对齐：bm#0 data[22:96] swap 后 74 字节，与 RTYC 前 74 字节逐位比较
d0 = swap16(r0[22:96])
print("\n=== 逐字节对照 bm#0.data[22:96] swapped (74B) vs RTYC[0:74] ===", flush=True)
for i in range(0, 74, 22):
    print(f"  bm[{i:3d}]: " + " ".join(f"{x:02X}" for x in d0[i:i+22]), flush=True)
    print(f"  rt[{i:3d}]: " + " ".join(f"{x:02X}" for x in rt[i:i+22]), flush=True)

# 关键：bm 头 22 字节本身（不 swap）里包含什么？
print("\n=== bm#0 head[0:22] 解读 ===", flush=True)
print("  hex:", r0[:22].hex().upper(), flush=True)
print("  u16 LE:", " ".join(f"{x:04X}" for x in struct.unpack_from('<11H', r0, 0)), flush=True)
print("  u16 BE:", " ".join(f"{x:04X}" for x in struct.unpack_from('>11H', r0, 0)), flush=True)

# 检查多条 bm 记录是否构成同一帧的分片：看 data[22:] swap 后首 4 字节是否等于 RTYC 帧头 08 3E C0 00
print("\n=== 前 20 条 bm 记录 data[22:] swap 首 8 字节 vs RTYC 帧头 ===", flush=True)
print(f"  RTYC frame head[0:8] = {rt[:8].hex().upper()}", flush=True)
for i in range(20):
    seg = swap16(bm[i*120+22:i*120+96])
    print(f"  bm#{i:2d}: {seg[:8].hex().upper()}  |  next={seg[8:16].hex().upper()}", flush=True)

con.close()
