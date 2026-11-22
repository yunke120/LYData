# -*- coding: utf-8 -*-
"""把 rexunhuan 里的回归基准压缩成小体积 fixture。

rexunhuan/parsed_data.db 是 Python 版产出的 58,515 帧 × 284 参数，
它是验证 Go 实现等价性的唯一基准。生成它的 Python 代码即将删除，
因此必须先把「判据」固化成不依赖数据库的小文件：

  server/internal/frame/testdata/baseline.json.gz

内容按帧分层抽样（覆盖整段时间），每帧存 raw_frame 与期望值。
"""
import gzip
import json
import os
import sqlite3

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
FRAMES_DB = os.path.join(ROOT, "rexunhuan", "zlq_raw_data.db")
PARSED_DB = os.path.join(ROOT, "rexunhuan", "parsed_data.db")
OUT_DIR = os.path.join(ROOT, "server", "internal", "frame", "testdata")
OUT = os.path.join(OUT_DIR, "baseline.json.gz")

# 抽多少帧：既要覆盖整段时间，又不能太大
TARGET = 1500


def main() -> None:
    os.makedirs(OUT_DIR, exist_ok=True)

    fcon = sqlite3.connect("file:%s?mode=ro" % FRAMES_DB.replace("\\", "/"), uri=True)
    total = fcon.execute("SELECT count(*) FROM frame_index").fetchone()[0]
    if total == 0:
        raise SystemExit("基准原始库为空")
    step = max(1, total // TARGET)
    print("基准共 %d 帧，每 %d 帧取 1，目标 %d 帧" % (total, step, TARGET))

    rows = fcon.execute(
        "SELECT id, raw_frame FROM frame_index ORDER BY id"
    ).fetchall()
    selected = rows[::step]
    if selected[-1] != rows[-1]:
        selected.append(rows[-1])  # 保证末帧在内
    fcon.close()
    print("实际选中 %d 帧" % len(selected))

    pcon = sqlite3.connect("file:%s?mode=ro" % PARSED_DB.replace("\\", "/"), uri=True)
    cols = [r[1] for r in pcon.execute('PRAGMA table_info("parsed_frames")')]
    codes = [c for c in cols if c.startswith("ZDN")]
    print("参数列 %d 个" % len(codes))

    sel_sql = "SELECT " + ", ".join('"%s"' % c for c in codes) + " FROM parsed_frames WHERE id=?"
    cases = []
    for fid, raw in selected:
        row = pcon.execute(sel_sql, (fid,)).fetchone()
        if row is None:
            continue
        # 只存非空值，缺省即"该帧该参数无数据"
        vals = {}
        for code, v in zip(codes, row):
            if v is None:
                continue
            vals[code] = v
        cases.append({"id": fid, "raw": raw, "values": vals})
    pcon.close()

    payload = {
        "note": "由 Python 参考实现产出，用作 Go 实现的等价性判据",
        "source": "rexunhuan/parsed_data.db（58,515 帧全量中的分层抽样）",
        "frameCount": len(cases),
        "paramCount": len(codes),
        "codes": codes,
        "cases": cases,
    }

    raw_json = json.dumps(payload, ensure_ascii=False, separators=(",", ":")).encode("utf-8")
    with gzip.open(OUT, "wb", compresslevel=9) as fh:
        fh.write(raw_json)

    size = os.path.getsize(OUT)
    print("已写入 %s" % OUT)
    print("  未压缩 %.1f MB -> 压缩 %.2f MB" % (len(raw_json) / 1e6, size / 1e6))
    print("  字段总数 %d" % sum(len(c["values"]) for c in cases))


if __name__ == "__main__":
    main()
