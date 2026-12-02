# -*- coding: utf-8 -*-
"""按表单 xlsx 中的公式与系数重建 baseline.json.gz 里的换算字段。

背景：
  用户要求「公式系数与函数按表单 xlsx 读取，不写死在程序里」。
  表单里参数的处理公式(Func0001/Func0010/Func0015)与系数可能调整，
  baseline 是回归判据，必须随之同步，否则严格测试会误报。

本脚本按表单逐行重算：
  - Func0010：工程值 = raw × 系数1 × 系数2前半 + 系数2后半
  - Func0015：MF501 温度（R1,Vs,a,b,c），用该行自己的 5 个系数
  Func0001（原值直出）不受系数影响，无需重算。

公式与 Go 实现（params.parseLinear / parseMF501 / MF501Coefs.Temp）逐字对应。
raw 的位切片位置由参数表「长度(byte)」累加推出（高位在前，426 字节数据区）。
"""
import gzip
import json
import math
import os

import openpyxl

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
XLSX = os.path.join(ROOT, "docs", "表单（公开）.xlsx")
BASELINE = os.path.join(ROOT, "server", "internal", "frame", "testdata", "baseline.json.gz")

PAYLOAD_BYTES = 426
PAYLOAD_BITS = PAYLOAD_BYTES * 8
HEADER_HEX = 44


def fnum(s, default=1.0):
    s = str(s or "").strip()
    if s in ("", "/"):
        return default
    return float(s)


def load_layout():
    """返回 {code: (shift, bits, func, coefs)}。

    coefs:
      Func0010 -> (scale, offset)
      Func0015 -> (R1,Vs,a,b,c)
      其它     -> None
    """
    wb = openpyxl.load_workbook(XLSX, read_only=True, data_only=True)
    ws = wb["Sheet1"]
    rows = list(ws.iter_rows(values_only=True))
    h = [str(x).strip() for x in rows[0]]
    ci = {name: i for i, name in enumerate(h)}
    out = {}
    pos = 0
    for r in rows[1:]:
        code = str(r[ci["参数代号"]] or "").strip()
        if not code:
            continue
        bits = int(round(float(r[ci["长度(byte)"]]) * 8))
        fn = str(r[ci["处理公式"]] or "").strip()
        coefs = None
        if fn == "Func0010":
            k1 = fnum(r[ci["公式系数1"]])
            c2 = str(r[ci["公式系数2"]] or "").strip()
            k2, b = 1.0, 0.0
            if c2 and c2 != "/":
                parts = [p.strip() for p in c2.split(",")]
                if len(parts) == 2:
                    k2 = float(parts[0])
                    b = float(parts[1])
            coefs = (k1 * k2, b)
        elif fn == "Func0015":
            c2 = str(r[ci["公式系数2"]] or "").strip()
            parts = [p.strip() for p in c2.split(",")]
            if len(parts) == 5:
                try:
                    coefs = tuple(float(p) for p in parts)  # R1,Vs,a,b,c
                except ValueError:
                    coefs = None
        out[code] = (PAYLOAD_BITS - pos - bits, bits, fn, coefs)
        pos += bits
    wb.close()
    return out


def round3(v):
    # 与 params.Round 一致：FormatFloat('f', 3) 再 parse（.5 取偶）
    return float(format(v, ".3f"))


def temp(raw, mf):
    R1, Vs, a, b, c = mf
    v = raw * 10.0 / 4095.0
    if v <= 0 or v >= Vs:
        return 0.0
    rt = v * R1 / (Vs - v)
    if rt <= 0:
        return 0.0
    lnRt = math.log(rt)
    d = b * b - 4 * c * (a - lnRt)
    if d < 0:
        return 0.0
    den = -b + math.sqrt(d)
    if den == 0:
        return 0.0
    t = 2 * c / den - 273.15
    if math.isnan(t) or math.isinf(t):
        return 0.0
    return t


def main():
    layout = load_layout()
    temps = {code: v for code, v in layout.items() if v[2] == "Func0015"}
    linears = {code: v for code, v in layout.items() if v[2] == "Func0010"}
    tgroups = {}
    for code, (_, _, _, mf) in temps.items():
        tgroups[mf] = tgroups.get(mf, 0) + 1
    print("Func0015 参数 %d 个，系数分组 %d:" % (len(temps), len(tgroups)))
    for mf, n in tgroups.items():
        print("  x%d: %s" % (n, mf))
    print("Func0010 参数 %d 个（逐行按表单系数重算）" % len(linears))

    with gzip.open(BASELINE, "rt", encoding="utf-8") as fh:
        data = json.load(fh)

    changed = 0
    samples = []
    for case in data["cases"]:
        raw_hex = case["raw"][HEADER_HEX:]
        whole = int.from_bytes(bytes.fromhex(raw_hex), "big")
        targets = list(temps.items()) + list(linears.items())
        for code, (shift, bits, fn, coefs) in targets:
            if code not in case["values"] or coefs is None:
                continue
            raw = (whole >> shift) & ((1 << bits) - 1)
            if fn == "Func0015":
                val = round3(temp(raw, coefs))
            else:  # Func0010
                scale, offset = coefs
                val = round3(raw * scale + offset)
            old = case["values"][code]
            if old != val:
                if len(samples) < 8:
                    samples.append((code, raw, old, val))
                case["values"][code] = val
                changed += 1

    with gzip.open(BASELINE, "wt", encoding="utf-8", compresslevel=9) as fh:
        json.dump(data, fh, ensure_ascii=False, separators=(",", ":"))

    print("已按表单公式/系数更新 %d 个字段 -> %s" % (changed, BASELINE))
    for code, raw, old, new in samples:
        print("  %s raw=%d: %.3f -> %.3f" % (code, raw, old, new))


if __name__ == "__main__":
    main()
