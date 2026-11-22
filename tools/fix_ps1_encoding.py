# -*- coding: utf-8 -*-
"""把 build_x64.ps1 生成为带 BOM 的 UTF-8，保证 PowerShell 5.1 正确识别中文。

Windows PowerShell 5.1 对无 BOM 的 UTF-8 会按 GBK 解读，中文全部乱码，
进而把 here-string 里的引号解析错。这里统一补 BOM。
"""
import io
import os

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
# 打包脚本已移到 scripts/ 下
PS1 = os.path.join(ROOT, "scripts", "build_x64.ps1")


def main() -> None:
    with io.open(PS1, "r", encoding="utf-8") as fh:
        text = fh.read()
    # 去掉可能已存在的 BOM 字符
    text = text.lstrip("\ufeff")
    with io.open(PS1, "w", encoding="utf-8-sig", newline="\r\n") as fh:
        fh.write(text)
    size = os.path.getsize(PS1)
    print("已写入 UTF-8 BOM: %s (%d 字节)" % (PS1, size))


if __name__ == "__main__":
    main()
