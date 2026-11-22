# -*- coding: utf-8 -*-
"""生成 build.cmd（GBK 编码）。

cmd 按系统代码页（GBK）解析批处理，所以文件本身要存成 GBK，
否则中文注释会被拆成乱码进而报语法错。
"""
import os

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
OUT = os.path.join(ROOT, "build.cmd")

LINES = [
    "@echo off",
    "rem LYData 打包入口。用法:",
    "rem   build.cmd                     打包 1.0.0（不含数据）",
    "rem   build.cmd 1.2.0               指定版本",
    "rem   build.cmd 1.2.0 --with-data   连同 data 里的日志一起打包",
    "setlocal",
    'cd /d "%~dp0"',
    "set VER=1.0.0",
    "set EXTRA=",
    ":parse",
    'if "%~1"=="" goto :run',
    'if /i "%~1"=="--with-data" (set EXTRA=-WithData) else (set VER=%~1)',
    "shift",
    "goto :parse",
    ":run",
    "python tools\\fix_ps1_encoding.py >nul 2>&1",
    'powershell -NoProfile -ExecutionPolicy Bypass -File "build_x64.ps1" -Version "%VER%" %EXTRA%',
    "echo.",
    "pause",
    "endlocal",
]


def main() -> None:
    text = "\r\n".join(LINES) + "\r\n"
    with open(OUT, "wb") as fh:
        fh.write(text.encode("gbk"))
    print("已写入 %s (%d 字节, GBK)" % (OUT, os.path.getsize(OUT)))


if __name__ == "__main__":
    main()
