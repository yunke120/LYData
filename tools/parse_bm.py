# -*- coding: utf-8 -*-
"""解析现场采集器导出的 .bm 二进制遥测文件，导出无损原始数据。

实测格式（2025-09-13_14_25_46.bm），小端 uint16，定长 120 字节/帧：

  offset  size  内容
  ------  -----  --------------------------------------------------
  0       22     帧头/元信息（命令字、长度等）
  22      74     参数数据区（37 × uint16）
  96      6      固定标记 68 C5 7E E5 0E 00
  102     2      年  (uint16, 例 2025 = 0x07E9)
  104     2      月
  106     2      日
  108     2      时
  110     2      分
  112     2      秒
  114     2      毫秒
  116     2      附加参数 A
  118     2      附加参数 B
  ------------------------------------------------------------------

用法:
    python parse_bm.py <input.bm> --csv out.csv --json out.json
    python parse_bm.py <input.bm> --summary-only
"""
import argparse
import csv
import json
import struct
from collections import Counter

REC_SIZE = 120
DATA_OFF, DATA_LEN = 22, 74
DATA_U16 = DATA_LEN // 2


def u16(b, o):
    return struct.unpack_from("<H", b, o)[0]


def parse_frame(b, idx):
    o = idx * REC_SIZE
    rec = b[o:o + REC_SIZE]
    y, mo, d, h, mi, s, ms = (u16(rec, 102), u16(rec, 104), u16(rec, 106),
                              u16(rec, 108), u16(rec, 110), u16(rec, 112),
                              u16(rec, 114))
    ts = f"{y:04d}-{mo:02d}-{d:02d} {h:02d}:{mi:02d}:{s:02d}.{ms:03d}"
    return {
        "index": idx,
        "offset": o,
        "time": ts,
        "header_hex": rec[:DATA_OFF].hex().upper(),
        "data_hex": rec[DATA_OFF:DATA_OFF + DATA_LEN].hex().upper(),
        "tail_hex": rec[96:].hex().upper(),
        "frame_hex": rec.hex().upper(),
        "params_u16": [u16(rec, DATA_OFF + k * 2) for k in range(DATA_U16)],
        "flag_a": u16(rec, 116),
        "flag_b": u16(rec, 118),
        "_t": (y, mo, d, h, mi, s, ms),
    }


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("path")
    ap.add_argument("--csv")
    ap.add_argument("--json")
    ap.add_argument("--summary-only", action="store_true")
    args = ap.parse_args()

    with open(args.path, "rb") as f:
        b = f.read()
    total, rem = divmod(len(b), REC_SIZE)
    print(f"FILE  : {args.path}")
    print(f"SIZE  : {len(b)} bytes = {total} frames x {REC_SIZE}" +
          (f" (+{rem} residual)" if rem else ""))

    frames = [parse_frame(b, i) for i in range(total)]

    bad = [f for f in frames if not (2000 <= f["_t"][0] <= 2100 and
                                     1 <= f["_t"][1] <= 12 and 1 <= f["_t"][2] <= 31)]
    print(f"TIME  : valid {total - len(bad)}/{total}" +
          (f" (bad: {len(bad)})" if bad else ""))

    sig = Counter(f["header_hex"][:24] for f in frames)
    print("HEADER signatures (top 6):")
    for k, c in sig.most_common(6):
        print(f"  {k} : {c}")

    # 时间轴单调性（时间转成可比较元组）
    inc = sum(1 for i in range(1, total) if frames[i]["_t"] >= frames[i - 1]["_t"])
    print(f"TIME monotonic (non-decreasing): {inc}/{total - 1}")

    if frames:
        print(f"FIRST : #{frames[0]['index']} {frames[0]['time']}  {frames[0]['frame_hex'][:48]}...")
        print(f"LAST  : #{frames[-1]['index']} {frames[-1]['time']}  {frames[-1]['frame_hex'][:48]}...")
        # 每个签名类别的时间范围
        for k, _ in sig.most_common(6):
            sub = [f["time"] for f in frames if f["header_hex"][:24] == k]
            print(f"  sig {k[:12]}...  {sub[0]} -> {sub[-1]}")

    if args.summary_only:
        return

    for f in frames:
        del f["_t"]

    if args.csv:
        cols = (["frame_index", "offset", "time"] +
                [f"param[{k}]" for k in range(DATA_U16)] +
                ["flag_a", "flag_b", "header_hex", "data_hex", "tail_hex", "frame_hex"])
        with open(args.csv, "w", newline="", encoding="utf-8-sig") as fh:
            w = csv.writer(fh)
            w.writerow(cols)
            for fr in frames:
                w.writerow([fr["index"], fr["offset"], fr["time"]] +
                           fr["params_u16"] + [fr["flag_a"], fr["flag_b"],
                           fr["header_hex"], fr["data_hex"], fr["tail_hex"], fr["frame_hex"]])
        print(f"CSV   : {args.csv} ({total} rows)")

    if args.json:
        with open(args.json, "w", encoding="utf-8") as fh:
            json.dump({"source": args.path, "frame_size": REC_SIZE,
                       "frame_count": total, "frames": frames}, fh, ensure_ascii=False)
        print(f"JSON  : {args.json} ({total} frames)")


if __name__ == "__main__":
    main()
