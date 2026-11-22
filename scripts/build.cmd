@echo off
rem LYData 打包入口。用法（在项目根或 scripts\ 下执行均可）:
rem   scripts\build.cmd                     打包 1.0.0（不含数据）
rem   scripts\build.cmd 1.2.0               指定版本
rem   scripts\build.cmd 1.2.0 --with-data   连同 data 里的日志一起打包
setlocal
rem 本脚本在 <root>\scripts\ 下，项目根是其上一级
cd /d "%~dp0.."
set VER=1.0.0
set EXTRA=
:parse
if "%~1"=="" goto :run
if /i "%~1"=="--with-data" (set EXTRA=-WithData) else (set VER=%~1)
shift
goto :parse
:run
python tools\fix_ps1_encoding.py >nul 2>&1
powershell -NoProfile -ExecutionPolicy Bypass -File "scripts\build_x64.ps1" -Version "%VER%" %EXTRA%
echo.
pause
endlocal
