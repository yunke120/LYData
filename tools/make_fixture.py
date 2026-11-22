# -*- coding: utf-8 -*-
"""从 14 GB 现场库抽取少量帧，生成小巧的测试库 fixture。

测试若每次都打开 14 GB 库、建 60 秒索引就没法跑了。
这里按均匀抽样取 200 帧（覆盖两类帧长），写入一个几百 KB 的 SQLite，
放在 server/internal/store/testdata/fixture.db（打包时不嵌入）。
"""
import os
import shutil
import sqlite3

SRC = r"D:\Repos\LYData\db\RTYC.db"
OUT_DIR = r"D:\Repos\LYData\server\internal\store\testdata"
OUT = os.path.join(OUT_DIR, "fixture.db")


def g(raw):
    if isinstance(raw, bytes):
        return raw.decode("gbk", errors="replace")
    return raw


def main():
    os.makedirs(OUT_DIR, exist_ok=True)
    if os.path.exists(OUT):
        os.remove(OUT)

    src = sqlite3.connect("file:%s?mode=ro" % SRC.replace("\\", "/"), uri=True)
    src.text_factory = g
    cur = src.cursor()

    # 按帧长各取 100 帧，均匀覆盖时间
    picked = []
    for bc in (420, 598):
        rows = cur.execute(
            "SELECT nTime, nByteCount, sData, sShuoMing, sGuid "
            "FROM RTYCTable WHERE nByteCount=? AND sData LIKE '083%' "
            "ORDER BY rowid LIMIT 2000",
            (bc,),
        ).fetchall()
        step = max(1, len(rows) // 100)
        picked.extend(rows[::step][:100])

    # API 测试用 2025-05-01 做区间查询，额外捞一批该日附近的帧，
    # 否则那些测试会拿到空结果。
    may = cur.execute(
        "SELECT nTime, nByteCount, sData, sShuoMing, sGuid "
        "FROM RTYCTable WHERE nTime LIKE '2025-5-1%' AND sData LIKE '083%' "
        "ORDER BY rowid LIMIT 200"
    ).fetchall()
    if not may:
        may = cur.execute(
            "SELECT nTime, nByteCount, sData, sShuoMing, sGuid "
            "FROM RTYCTable WHERE nTime LIKE '2025-05-01%' AND sData LIKE '083%' "
            "ORDER BY rowid LIMIT 200"
        ).fetchall()
    picked.extend(may[::2])

    src.close()

    dst = sqlite3.connect(OUT)
    dst.execute(
        "CREATE TABLE RTYCTable ("
        "nTime TEXT, nByteCount INTEGER, sData TEXT, sShuoMing TEXT, sGuid CHAR(80))"
    )
    dst.executemany("INSERT INTO RTYCTable VALUES (?,?,?,?,?)", picked)
    dst.commit()
    dst.close()

    print("已生成 %s" % OUT)
    print("  %d 帧，%.0f KB" % (len(picked), os.path.getsize(OUT) / 1024))
    from collections import Counter
    print("  帧长分布: %s" % dict(Counter(r[1] for r in picked)))


if __name__ == "__main__":
    main()
