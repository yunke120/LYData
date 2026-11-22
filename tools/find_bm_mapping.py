# -*- coding: utf-8 -*-
"""确定 bm 记录 -> RTYC 420字节帧的精确拼接规则（只读探索）。

策略：枚举多种拼接方案，用 RTYC 帧的"跨帧恒定字节指纹"评分，
找出匹配度最高的方案。
"""
import sqlite3, struct
from collections import Counter

DB = r"D:\Repos\LYData\db\RTYC.db"
BM = r"D:\Repos\LYData\db\2025-09-13_14_25_46.bm"
con = sqlite3.connect("file:" + DB.replace("\\","/") + "?mode=ro", uri=True, timeout=30)

# RTYC 恒定指纹（跨 1000 帧 >=95% 恒定的字节位置）
fps = []
n = 0
for (sd,) in con.execute("SELECT sData FROM RTYCTable WHERE sData LIKE '083EC%' LIMIT 1000"):
    fps.append(bytes.fromhex(sd)); n += 1
print(f"RTYC frames: {n}", flush=True)
fp = []
for i in range(420):
    c = Counter(f[i] for f in fps)
    b, cnt = c.most_common(1)[0]
    if cnt / n >= 0.95:
        fp.append((i, b))
print(f"constant fingerprint positions: {len(fp)}", flush=True)

# bm 前 8 条记录，数据区 swap
with open(BM,"rb") as f:
    bm = f.read()
def swap16(buf):
    return bytes(x for p in zip(buf[1::2], buf[0::2]) for x in p)
recs = []
for i in range(8):
    r = bm[i*120:(i+1)*120]
    d = swap16(r[22:96])  # 74 字节
    recs.append(d)
    print(f"bm#{i} data74 swap: " + d.hex().upper(), flush=True)

def score(buf):
    """buf 与 RTYC 恒定指纹的匹配数"""
    return sum(1 for i,b in fp if i < len(buf) and buf[i] == b)

print(f"\n=== 方案评分（匹配 {len(fp)} 个恒定位置中的多少）===", flush=True)

# 方案A: 6条主类(0-5)各取前70字节拼接
bufA = b"".join(recs[i][:70] for i in range(6))
print(f"A: 6x70(前70) = {len(bufA)}B  score={score(bufA)}/{len(fp)}  head={bufA[:24].hex().upper()}", flush=True)

# 方案B: 6条主类各74字节，取前420
bufB = b"".join(recs[i] for i in range(6))[:420]
print(f"B: 6x74->420    = {len(bufB)}B  score={score(bufB)}/{len(fp)}  head={bufB[:24].hex().upper()}", flush=True)

# 方案C: 8条各74字节，取前420
bufC = b"".join(recs)[:420]
print(f"C: 8x74->420    = {len(bufC)}B  score={score(bufC)}/{len(fp)}  head={bufC[:24].hex().upper()}", flush=True)

# 方案D: 6条主类各取前68字节(去尾6标记)
bufD = b"".join(recs[i][:68] for i in range(6))
print(f"D: 6x68(前68)   = {len(bufD)}B  score={score(bufD)}/{len(fp)}  head={bufD[:24].hex().upper()}", flush=True)

# 方案E: 直接 bm#0 的74字节 + 补0到420
bufE = recs[0] + b"\x00"*(420-74)
print(f"E: bm0+zeros    = {len(bufE)}B  score={score(bufE)}/{len(fp)}  head={bufE[:24].hex().upper()}", flush=True)

# 方案F: bm#0 的74字节 + A5填充
bufF = recs[0] + b"\xA5"*(420-74)
print(f"F: bm0+0xA5     = {len(bufF)}B  score={score(bufF)}/{len(fp)}  head={bufF[:24].hex().upper()}", flush=True)

# 方案G: 每条记录数据区全部字节(74)按列交错：第k字节取8条记录的第k字节
bufG = bytes(recs[r][k] for k in range(74) for r in range(8))[:420]
print(f"G: 列交错8x74   = {len(bufG)}B  score={score(bufG)}/{len(fp)}  head={bufG[:24].hex().upper()}", flush=True)

# 方案H: 6条主类列交错：第k字节取6条记录的第k字节
bufH = bytes(recs[r][k] for k in range(70) for r in range(6))[:420]
print(f"H: 列交错6x70   = {len(bufH)}B  score={score(bufH)}/{len(fp)}  head={bufH[:24].hex().upper()}", flush=True)

# 基准：真实 RTYC 帧得分
print(f"\n基准 real_frame score={score(fps[0])}/{len(fp)}", flush=True)

# 展示方案A逐字节对照（前 120 字节）
print("\n=== 方案A 前 120 字节 vs RTYC 帧 ===", flush=True)
for off in range(0, 120, 22):
    print(f"  A[{off:3d}]: " + " ".join(f"{x:02X}" for x in bufA[off:off+22]), flush=True)
    print(f"  R[{off:3d}]: " + " ".join(f"{x:02X}" for x in fps[0][off:off+22]), flush=True)

con.close()
