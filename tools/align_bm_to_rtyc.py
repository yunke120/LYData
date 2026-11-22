# -*- coding: utf-8 -*-
"""对齐分析：找出 bm 8 条记录各自对应 RTYC 420 字节帧的哪个偏移段。

方法：
1. 从 RTYC.db 统计全帧 [0:420] 的恒定字节指纹（跨 1000 帧 >=90% 恒定）。
2. 对 bm 每条记录数据区（swap 后 74 字节），滑动所有可能偏移，
   计算与 RTYC 指纹的匹配数，取最佳对齐位置。
3. 由此推断 8 条记录 -> 420 字节帧的拼接规则。
"""
import sqlite3
from collections import Counter

DB = r"D:\Repos\LYData\db\RTYC.db"
BM = r"D:\Repos\LYData\db\2025-09-13_14_25_46.bm"
con = sqlite3.connect("file:" + DB.replace("\\","/") + "?mode=ro", uri=True, timeout=30)

# RTYC 全帧恒定指纹
fps = []
for (sd,) in con.execute("SELECT sData FROM RTYCTable WHERE sData LIKE '083EC%' LIMIT 1500"):
    fps.append(bytes.fromhex(sd))
n = len(fps)
const = {}  # offset -> (byte, ratio)
for i in range(420):
    c = Counter(f[i] for f in fps)
    b, cnt = c.most_common(1)[0]
    if cnt / n >= 0.9:
        const[i] = b
print(f"RTYC 全帧恒定位置: {len(const)}/420 (来自 {n} 帧)", flush=True)

with open(BM,"rb") as f:
    bm = f.read()
def swap16(buf):
    return bytes(x for p in zip(buf[1::2], buf[0::2]) for x in p)

# 对每条 bm 记录的数据区(74B swap)做滑动对齐
print("\n=== 每条 bm 记录 74B 在 RTYC 帧中的最佳对齐 ===", flush=True)
for i in range(8):
    d = swap16(bm[i*120+22:i*120+96])  # 74 字节
    best = []
    for off in range(0, 420 - 74 + 1):
        m = sum(1 for k in range(74) if (off+k) in const and d[k] == const[off+k])
        total_const = sum(1 for k in range(74) if (off+k) in const)
        if total_const == 0:
            continue
        best.append((m, total_const, off, m/total_const))
    best.sort(reverse=True)
    top = best[:3]
    print(f"  bm#{i}: " + " | ".join(
        f"off={o} match={m}/{tc}({r:.0%})" for m,tc,o,r in top), flush=True)

# 也试：把记录数据分成两半(37B each)，分别对齐
print("\n=== 每条 bm 记录前半37B / 后半37B 分别对齐 ===", flush=True)
for i in range(8):
    d = swap16(bm[i*120+22:i*120+96])
    for half, seg in [('A',d[:37]), ('B',d[37:])]:
        best=[]
        for off in range(0, 420-len(seg)+1):
            m=sum(1 for k in range(len(seg)) if (off+k) in const and seg[k]==const[off+k])
            tc=sum(1 for k in range(len(seg)) if (off+k) in const)
            if tc==0: continue
            best.append((m,tc,off,m/tc))
        best.sort(reverse=True)
        m,tc,o,r=best[0]
        print(f"  bm#{i}{half}: off={o} match={m}/{tc}({r:.0%}) head={seg[:8].hex().upper()}", flush=True)

con.close()
