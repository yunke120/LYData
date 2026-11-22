# -*- coding: utf-8 -*-
"""探测 RTYC.db 的结构与 2025-09-13 时段数据，对比 .bm。只读。"""
import sqlite3
import sys
import time

DB = r"D:\Repos\LYData\db\RTYC.db"
uri = "file:" + DB.replace("\\", "/") + "?mode=ro"
con = sqlite3.connect(uri, uri=True, timeout=30)
con.execute("PRAGMA busy_timeout=30000")

print("=== sqlite_master ===", flush=True)
for typ, name, tbl, sql in con.execute("SELECT type,name,tbl_name,sql FROM sqlite_master"):
    print(f"{typ:8} {name:30} tbl={tbl}", flush=True)
    if sql:
        print("   ", sql[:400], flush=True)

print("\n=== nByteCount distribution (full scan) ===", flush=True)
t0 = time.time()
for r in con.execute("SELECT nByteCount, count(*) c FROM RTYCTable GROUP BY nByteCount ORDER BY c DESC"):
    print("  ", r, flush=True)
print(f"  elapsed {time.time()-t0:.1f}s", flush=True)

print("\n=== time range rows (LIKE '2025-9-13%') ===", flush=True)
t0 = time.time()
try:
    r = con.execute("SELECT count(*) FROM RTYCTable WHERE nTime LIKE '2025-9-13%'").fetchone()
    print("  ", r, f"elapsed {time.time()-t0:.1f}s", flush=True)
except Exception as e:
    print("  ERR", e, flush=True)

print("\n=== sample rows around 2025-9-13 14:25:44 ===", flush=True)
for row in con.execute("SELECT rowid,nTime,nByteCount,substr(sData,1,80) FROM RTYCTable "
                       "WHERE nTime LIKE '2025-9-13 14:25:44%' LIMIT 12"):
    print("  ", row, flush=True)

print("\n=== min/max time in table ===", flush=True)
t0 = time.time()
for r in con.execute("SELECT min(nTime), max(nTime), count(*) FROM RTYCTable"):
    print("  ", r, f"elapsed {time.time()-t0:.1f}s", flush=True)

con.close()
