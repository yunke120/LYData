# -*- coding: utf-8 -*-
"""按用户裁定（表单公式系数1列权威）重建基线的 ZDN040 字段。

背景：2026-11-22 用户裁定「以表单中的公式系数1列数据为准」。
当前参数表 ZDN040 = Func0010，系数1=0.00244，系数2=30,0
→ 工程值 = raw × 0.00244 × 30 = 0.0732×raw，offset 0。

冻结基线（旧 Python 产物）里 ZDN040 是 0.074×raw+0.238，
现已过时。本脚本用当前参数表的权威公式重算 baseline.json.gz 里的
ZDN040 字段；其余字段原样保留。

raw 的位切片位置由参数表「长度(byte)」累加推出（高位在前，426 字节数据区）。
"""
import gzip
import json
import os

import openpyxl

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
XLSX = os.path.join(ROOT, "docs", "表单（公开）.xlsx")
BASELINE = os.path.join(ROOT, "server", "internal", "frame", "testdata", "baseline.json.gz")

PAYLOAD_BYTES = 426
PAYLOAD_BITS = PAYLOAD_BYTES * 8


def load_layout():
    """返回 [(code, shift, bits, k1, k2, b, func)]，按参数表顺序。"""
    wb = openpyxl.load_workbook(XLSX, read_only=True, data_only=True)
    ws = wb["Sheet1"]
    rows = list(ws.iter_rows(values_only=True))
    h = [str(x).strip() for x in rows[0]]
    ci = {name: i for i, name in enumerate(h)}
    out = []
    pos = 0
    for r in rows[1:]:
        code = str(r[ci["参数代号"]] or "").strip()
        if not code:
            continue
        bits = int(round(float(r[ci["长度(byte)"]]) * 8))
        fn = str(r[ci["处理公式"]] or "").strip()

        def fnum(name, default=1.0):
            s = str(r[ci[name]] or "").strip()
            if s in ("", "/"):
                return default
            return float(s)

        k1 = fnum("公式系数1")
        c2 = str(r[ci["公式系数2"]] or "").strip()
        k2, b = 1.0, 0.0
        if c2 and c2 != "/":
            parts = c2.split(",")
            if len(parts) == 2:
                try:
                    k2 = float(parts[0].strip())
                    b = float(parts[1].strip())
                except ValueError:
                    pass
        out.append((code, PAYLOAD_BITS - pos - bits, bits, k1 * k2, b, fn))
        pos += bits
    wb.close()
    return out


def round3(v):
    # params.Round：FormatFloat 'f' 3 位再 parse，.5 取偶
    return float(format(v, ".3f"))


def main():
    layout = load_layout()
    z = next(x for x in layout if x[0] == "ZDN040")
    _, shift, bits, scale, offset, fn = z
    print("ZDN040: shift=%d bits=%d func=%s scale=%.6f offset=%.4f" %
          (shift, bits, fn, scale, offset))

    with gzip.open(BASELINE, "rt", encoding="utf-8") as fh:
        data = json.load(fh)

    changed = 0
    samples = []
    for case in data["cases"]:
        raw_hex = case["raw"][44:]  # 去掉 44 hex 帧头
        whole = int.from_bytes(bytes.fromhex(raw_hex), "big")
        raw = (whole >> shift) & ((1 << bits) - 1)
        val = round3(raw * scale + offset)
        if "ZDN040" in case["values"]:
            old = case["values"]["ZDN040"]
            if old != val:
                if len(samples) < 4:
                    samples.append((raw, old, val))
                case["values"]["ZDN040"] = val
                changed += 1

    with gzip.open(BASELINE, "wt", encoding="utf-8", compresslevel=9) as fh:
        json.dump(data, fh, ensure_ascii=False, separators=(",", ":"))

    print("已按权威参数表更新 %d 个 ZDN040 字段 -> %s" % (changed, BASELINE))
    for raw, old, new in samples:
        print("  raw=%d: %.3f -> %.3f" % (raw, old, new))


if __name__ == "__main__":
    main()
