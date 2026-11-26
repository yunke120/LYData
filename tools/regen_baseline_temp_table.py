# -*- coding: utf-8 -*-
"""按表单中的逐行公式系数重建 baseline.json.gz 里的 Func0015（温度）字段。

背景：
  用户要求「公式系数按表单 xlsx 读取，不写死在程序里」。
  params.UseTableCoefs 已改为默认 true，温度换算改用各行自己的
  「公式系数2」(R1,Vs,a,b,c)。baseline 里的温度字段原先是按写死的
  MF501Default 固化的，必须按表单系数重算，回归测试才能继续作为判据。

公式（与 params.MF501Coefs.Temp / ReadVolts 逐字对应）：
  V   = raw * 10 / 4095
  Rt  = V * R1 / (Vs - V)        （V<=0 或 V>=Vs 时返回 0）
  D   = b² - 4c(a - lnRt)        （Rt<=0 或 D<0 时返回 0）
  T   = 2c / (-b + √D) - 273.15
  最后按 params.Round 的规则保留 3 位（十进制字符串格式化，.5 取偶）。

raw 的位切片位置由参数表「长度(byte)」累加推出（高位在前，426 字节数据区），
与 tools/regen_baseline_zdn040.py 一致。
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


def load_layout():
    """返回 {code: (shift, bits, func, mf_coefs_or_None)}。"""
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
        mf = None
        if fn == "Func0015":
            c2 = str(r[ci["公式系数2"]] or "").strip()
            parts = [p.strip() for p in c2.split(",")]
            if len(parts) == 5:
                try:
                    mf = tuple(float(p) for p in parts)  # R1,Vs,a,b,c
                except ValueError:
                    mf = None
        out[code] = (PAYLOAD_BITS - pos - bits, bits, fn, mf)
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
    groups = {}
    for code, (_, _, _, mf) in temps.items():
        groups[mf] = groups.get(mf, 0) + 1
    print("Func0015 参数 %d 个，系数分组 %d:" % (len(temps), len(groups)))
    for mf, n in groups.items():
        print("  x%d: %s" % (n, mf))

    with gzip.open(BASELINE, "rt", encoding="utf-8") as fh:
        data = json.load(fh)

    changed = 0
    samples = []
    for case in data["cases"]:
        raw_hex = case["raw"][HEADER_HEX:]
        whole = int.from_bytes(bytes.fromhex(raw_hex), "big")
        for code, (shift, bits, _, mf) in temps.items():
            if code not in case["values"] or mf is None:
                continue
            raw = (whole >> shift) & ((1 << bits) - 1)
            val = round3(temp(raw, mf))
            old = case["values"][code]
            if old != val:
                if len(samples) < 6:
                    samples.append((code, raw, old, val))
                case["values"][code] = val
                changed += 1

    with gzip.open(BASELINE, "wt", encoding="utf-8", compresslevel=9) as fh:
        json.dump(data, fh, ensure_ascii=False, separators=(",", ":"))

    print("已按表单逐行系数更新 %d 个温度字段 -> %s" % (changed, BASELINE))
    for code, raw, old, new in samples:
        print("  %s raw=%d: %.3f -> %.3f" % (code, raw, old, new))


if __name__ == "__main__":
    main()
