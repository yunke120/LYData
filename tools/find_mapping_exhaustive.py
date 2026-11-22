# -*- coding: utf-8 -*-
"""彻底穷举：找出 bm 记录 -> RTYC 420字节帧 的精确映射（只读）。

核心：RTYC 参数区 [22:418] = 396 字节。
穷举所有 (记录条数 N, 每条取 K 字节, 跳过头 S 字节) 组合，
用 RTYC 参数区恒定字节指纹评分，找最高分方案。
"""
import sqlite3
from collections import Counter

DB = r"D:\Repos\LYData\db\RTYC.db"
BM = r"D:\Repos\LYData\db\2025-09-13_14_25_46.bm"
con = sqlite3.connect("file:" + DB.replace("\\","/") + "?mode=ro", uri=True, timeout=30)

# RTYC 参数区 [22:418] 恒定指纹
fps = []
for (sd,) in con.execute("SELECT sData FROM RTYCTable WHERE sData LIKE '083EC%' LIMIT 800"):
    fps.append(bytes.fromhex(sd)[22:418])  # 396 字节参数区
n = len(fps)
fp = []  # (相对参数区偏移, 恒定字节, 恒定率)
for i in range(396):
    c = Counter(f[i] for f in fps)
    b, cnt = c.most_common(1)[0]
    if cnt / n >= 0.85:
        fp.append((i, b))
print(f"RTYC 参数区指纹位置: {len(fp)} / 396 (来自 {n} 帧)", flush=True)

with open(BM,"rb") as f:
    bm = f.read()
def swap16(buf):
    return bytes(x for p in zip(buf[1::2], buf[0::2]) for x in p)

# bm 前 16 条记录的数据区 swap (74字节)
sw = []
for i in range(16):
    sw.append(swap16(bm[i*120+22:i*120+96]))

def score_param(param):
    """param 与 RTYC 参数区恒定指纹匹配数"""
    return sum(1 for i,b in fp if i < len(param) and param[i] == b)

print("\n=== 穷举：N条记录 × 每条取K字节(从第S字节) -> 396字节参数区 ===", flush=True)
best = []
for N in range(5, 10):
    for K in range(60, 76):
        for S in range(0, 10):
            # 跳过 S 字节后取 K 字节，拼 N 条
            pieces = []
            ok = True
            for r in range(N):
                seg = sw[r][S:S+K]
                if len(seg) < K:
                    ok = False; break
                pieces.append(seg)
            if not ok:
                continue
            param = b"".join(pieces)[:396]
            sc = score_param(param)
            best.append((sc, N, K, S, param[:16].hex().upper()))
best.sort(reverse=True)
for sc, N, K, S, head in best[:20]:
    print(f"  score={sc:3d}/{len(fp)}  N={N} K={K} S={S}  param_head={head}", flush=True)

# 基准
print(f"\n基准 real_param score={score_param(fps[0])}/{len(fp)}", flush=True)

# 也测：从 bm#0 数据区第22字节开始(即跳过帧头)，后续记录从头
print("\n=== 变体：第1条跳22(去帧头)，其余从头 ===", flush=True)
for N in range(5,9):
    for K in range(60,76):
        pieces = [sw[0][22:22+K]] + [sw[r][0:K] for r in range(1,N)]
        param = b"".join(pieces)[:396]
        sc = score_param(param)
        if sc > 100:
            print(f"  score={sc:3d} N={N} K={K} head={param[:16].hex().upper()}", flush=True)

con.close()
