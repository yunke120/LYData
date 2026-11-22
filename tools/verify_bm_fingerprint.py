# -*- coding: utf-8 -*-
"""决定性验证：用 RTYC 帧的恒定字节指纹定位 bm 中的帧周期（只读）。

方法：
1. 从 RTYC.db 取多条有效帧，统计每个字节位置上跨帧恒定的值（指纹）。
2. 在 bm 数据（每条记录 data[22:96] byte-swap 后）中搜索这些指纹，
   确认 bm 记录与 RTYC 帧的字节布局对应关系和帧周期。
"""
import sqlite3, struct
from collections import Counter

DB = r"D:\Repos\LYData\db\RTYC.db"
BM = r"D:\Repos\LYData\db\2025-09-13_14_25_46.bm"
con = sqlite3.connect("file:" + DB.replace("\\","/") + "?mode=ro", uri=True, timeout=30)

# 取 500 条有效帧
frames = []
for (sd,) in con.execute("SELECT sData FROM RTYCTable WHERE sData LIKE '083EC%' LIMIT 500"):
    frames.append(bytes.fromhex(sd))
print(f"RTYC valid frames sampled: {len(frames)}", flush=True)

# 每字节位置的众数和恒定率
fp = []  # (offset, constant_byte, ratio)
for i in range(420):
    c = Counter(f[i] for f in frames)
    b, n = c.most_common(1)[0]
    if n / len(frames) >= 0.9:  # 90% 帧该位置恒定
        fp.append((i, b, n / len(frames)))
print(f"Constant-byte fingerprints (>=90%): {len(fp)}", flush=True)
print("  first 30:", [(i, f"{b:02X}", round(r,2)) for i,b,r in fp[:30]], flush=True)

# bm 每条记录 data[22:96] swap
with open(BM,"rb") as f:
    bm = f.read()
def swap16(buf):
    return bytes(x for p in zip(buf[1::2], buf[0::2]) for x in p)

# 收集前 100 条 bm 记录 swap 后的 74 字节
bm_sw = [swap16(bm[i*120+22:i*120+96]) for i in range(100)]

# 对每条 bm 记录，计算其 74 字节与"RTYC 帧前 74 字节指纹"的匹配度
fp74 = [(i,b,r) for i,b,r in fp if i < 74]
print(f"\n=== bm record[0:74] vs RTYC frame fingerprint[0:74] match ===", flush=True)
for j in range(12):
    m = sum(1 for i,b,r in fp74 if bm_sw[j][i] == b)
    head = bm_sw[j][:8].hex().upper()
    print(f"  bm#{j:2d}: match {m}/{len(fp74)}  head={head}", flush=True)

# 关键：RTYC 恒定指纹在 bm 各记录中的匹配分布，找帧周期
# 用全部指纹位置(0..419)——但 bm 单记录只有 74 字节，只覆盖前 74
# 检查 bm 记录 swap 后 [0:74] 与 RTYC 恒定值的逐位置匹配
print("\n=== detailed byte match bm#0.swap[0:74] vs RTYC constant bytes ===", flush=True)
for i in range(0, 74, 2):
    rb = next((b for o,b,r in fp if o==i), None)
    mark = "" if rb is None and False else ""
    if rb is not None:
        print(f"  [{i:3d}] RTYC_const={rb:02X} bm={bm_sw[0][i]:02X} {'MATCH' if bm_sw[0][i]==rb else '----'}", flush=True)

con.close()
