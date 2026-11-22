# -*- coding: utf-8 -*-
"""确认 8 记录一组的精确规则：6主类(64B each=384) + 2副类(补36B) = 420B 帧。"""
import sqlite3, struct
from collections import Counter

DB = r"D:\Repos\LYData\db\RTYC.db"
BM = r"D:\Repos\LYData\db\2025-09-13_14_25_46.bm"

with open(BM,"rb") as f:
    bm = f.read()
def sw(b): return bytes(x for p in zip(b[1::2], b[0::2]) for x in p)

# 签名分类
SIGS = Counter()
for i in range(len(bm)//120):
    SIGS[bm[i*120:i*120+12].hex().upper()] += 1
print("=== 签名分布 ===", flush=True)
for s,c in SIGS.most_common(8):
    print(f"  {s}: {c}", flush=True)

# 前 16 条记录签名序列（看 8 条周期）
print("\n=== 前 24 条签名 + 数据长度字段 ===", flush=True)
for i in range(24):
    r = bm[i*120:(i+1)*120]
    sig = r[:12].hex().upper()
    # 数据长度字段：u16 BE @4 (22=0x16) 或 LE @4
    len_be = struct.unpack_from(">H", r, 4)[0]
    len_le = struct.unpack_from("<H", r, 4)[0]
    print(f"  #{i:2d} sig={sig} len@4 BE={len_be} LE={len_le} data[22:38]={r[22:38].hex().upper()}", flush=True)

# 8 条一组的拼接尝试
print("\n=== 8条一组拼接方案 ===", flush=True)
group = [bm[i*120:(i+1)*120] for i in range(8)]
# 每条取 data[22:86]=64B（去掉尾标记58...68C5）
parts = [sw(g[22:86]) for g in group]
print(f"  6主类各64B: " + " + ".join(str(len(p)) for p in parts[:6]) + f" = {sum(len(p) for p in parts[:6])}", flush=True)

# 拼 512B
frame512 = b"".join(parts)
print(f"  8条×64B = {len(frame512)}B  head={frame512[:20].hex().upper()}", flush=True)

# 拼 384B (6主类)
frame384 = b"".join(parts[:6])
print(f"  6条×64B = {len(frame384)}B  head={frame384[:20].hex().upper()}", flush=True)

# RTYC 帧头对照
con = sqlite3.connect("file:" + DB.replace("\\","/") + "?mode=ro", uri=True, timeout=30)
sd = con.execute("SELECT sData FROM RTYCTable WHERE rowid=707").fetchone()[0]
rt = bytes.fromhex(sd)
print(f"\n  RTYC[0:20]   = {rt[:20].hex().upper()}", flush=True)
print(f"  RTYC[380:400]= {rt[380:400].hex().upper()}", flush=True)
print(f"  frame384[380:384] = {frame384[380:384].hex().upper()}", flush=True)
print(f"  frame512[384:420] = {frame512[384:420].hex().upper()}", flush=True)
print(f"  bm#6 swap data[22:86][:20] = {parts[6][:20].hex().upper()}", flush=True)
print(f"  bm#7 swap data[22:86][:16] = {parts[7][:16].hex().upper()}", flush=True)
con.close()
