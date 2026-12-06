# ============================================================
#  LYData 打包脚本 —— 生成 Windows x64 发布包
#  用法:
#     .\build_x64.ps1                  # 打包 1.0.0
#     .\build_x64.ps1 -Version 1.2.0   # 指定版本
#     .\build_x64.ps1 -SkipFrontend    # 沿用已有 web/dist
#  产物:
#     dist\LYData-<版本>-windows-x64\      发布目录
#     dist\LYData-<版本>-windows-x64.zip   压缩包
# ============================================================
param(
    [string]$Version = "1.0.0",
    [switch]$SkipFrontend,
    [switch]$WithData,
    # 保留解包后的发布目录（默认只留 zip）
    [switch]$KeepStaging
)

$ErrorActionPreference = 'Stop'
# 本脚本位于 <root>/scripts/，项目根是它的上一级
$root = Split-Path -Parent (Split-Path -Parent $MyInvocation.MyCommand.Path)
Set-Location $root

# Go 解释器：优先用 PATH 里的 go；找不到再依次尝试常见安装路径。
$goExe = 'go'
if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
    foreach ($candidate in @(
        'D:\tools\go1.20.14\bin\go.exe',
        'D:\go-tools\go\bin\go.exe',
        'C:\Go\bin\go.exe'
    )) {
        if (Test-Path $candidate) { $goExe = $candidate; break }
    }
}
if ($goExe -eq 'go' -and -not (Get-Command go -ErrorAction SilentlyContinue)) {
    Fail '找不到 Go 编译器，请安装 Go 或把它加入 PATH'
}
Write-Host "Go: $goExe" -ForegroundColor DarkGray

$name   = "LYData-$Version-windows-x64"
$out    = Join-Path $root "dist\$name"
$assets = Join-Path $root 'server\internal\assets'
$zip    = Join-Path $root "dist\$name.zip"

# 生成 GB2312 文本（给 cmd 与记事本看，避免乱码）
function Write-GBText([string]$path, [string[]]$lines) {
    $enc = [System.Text.Encoding]::GetEncoding('GB2312')
    [System.IO.File]::WriteAllText($path, ($lines -join "`r`n"), $enc)
}

# 写构建信息（UTF-8，方便脚本与工具读取）
function Write-BuildInfo([string]$path, [string]$ver, [string]$stamp, $len, [string]$sha) {
    $lines = @(
        "LYData $ver",
        "构建时间: $stamp",
        "目标平台: windows/amd64 (x64)",
        "文件: LYData.exe",
        "大小: $len 字节",
        "SHA256: $sha"
    )
    $enc = New-Object System.Text.UTF8Encoding($false)
    [System.IO.File]::WriteAllText($path, ($lines -join "`r`n"), $enc)
}

function Step($n, $text) { Write-Host "[$n/8] $text" -ForegroundColor Cyan }
function Fail($msg) {
    Write-Host "失败: $msg" -ForegroundColor Red
    exit 1
}

Write-Host "============================================" -ForegroundColor Green
Write-Host " 打包 LYData $Version (windows/amd64)" -ForegroundColor Green
Write-Host "============================================" -ForegroundColor Green
Write-Host ""

# ---------- 1. 清理 ----------
Step 1 '清理旧产物'
if (Test-Path $out) {
    Remove-Item $out -Recurse -Force -ErrorAction SilentlyContinue
    if (Test-Path $out) {
        # 目录可能被别的进程当作工作目录占着（例如残留的 shell）。
        # 内容已清空的话直接沿用，避免因为一个空壳目录整次打包失败。
        $left = @(Get-ChildItem $out -Force -ErrorAction SilentlyContinue)
        if ($left.Count -gt 0) {
            Fail "无法清理 $out（仍有 $($left.Count) 项，可能被占用）"
        }
        Write-Host '   目录被占用但已空，沿用'
    }
}
if (Test-Path $zip) { Remove-Item $zip -Force -ErrorAction SilentlyContinue }
New-Item -ItemType Directory -Force -Path $out, "$out\db" | Out-Null

# ---------- 2. 构建前端 ----------
Step 2 '构建前端'
if ($SkipFrontend -and (Test-Path "$root\web\dist\index.html")) {
    Write-Host '   跳过（沿用现有 web/dist）'
} else {
    Push-Location "$root\web"
    try {
        # npm 会把进度/警告写到 stderr，PowerShell 默认把 stderr 当错误抛。
        # 这里局部放宽，只看退出码。
        $prevEA = $ErrorActionPreference
        $ErrorActionPreference = 'Continue'
        try {
            if (-not (Test-Path 'node_modules')) {
                Write-Host '   安装依赖…'
                & npm install --no-audit --no-fund 2>&1 | Out-Null
                if ($LASTEXITCODE -ne 0) { Fail '前端依赖安装失败' }
            }
            & npm run build 2>&1 | Out-Null
            if ($LASTEXITCODE -ne 0) { Fail '前端构建失败' }
        } finally {
            $ErrorActionPreference = $prevEA
        }
    } finally { Pop-Location }
}
if (-not (Test-Path "$root\web\dist\index.html")) { Fail '前端产物缺失' }

# ---------- 3. 准备内置资源 ----------
Step 3 '准备内置资源（前端 + 参数表）'
$embedWeb = Join-Path $assets 'web'
if (Test-Path $embedWeb) { Remove-Item $embedWeb -Recurse -Force }
New-Item -ItemType Directory -Force -Path $embedWeb | Out-Null
Copy-Item "$root\web\dist\*" $embedWeb -Recurse -Force
Copy-Item "$root\docs\表单（公开）.xlsx" (Join-Path $assets 'params.xlsx') -Force
Copy-Item "$root\docs\分组.xlsx" (Join-Path $assets 'groups.xlsx') -Force

# ---------- 4. 编译 x64 ----------
Step 4 '编译 windows/amd64'
$env:GOOS = 'windows'
$env:GOARCH = 'amd64'
$env:CGO_ENABLED = '0'
$env:GOPROXY = 'https://goproxy.cn,direct'
$stamp = (Get-Date).ToString('yyyy-MM-dd HH:mm:ss')
$stampSafe = (Get-Date).ToString('yyyyMMdd-HHmmss')
Push-Location "$root\server"
try {
    # 注意：-ldflags 的值含空格，必须作为单个参数传递，
    # 否则 Go 会把它拆成多个 -d/-s 参数而报错。
    $stampArg = $stampSafe
    $ldflags = "-s -w -X main.version=$Version -X main.buildTime=$stampArg"
    # -tags bundled：把上一步拷进 internal/assets 的前端与参数表 embed 进 exe。
    # 不加该 tag 时 assets 包返回空资源，程序会退回磁盘查找（开发用）。
    $buildArgs = @('build', '-trimpath', '-tags', 'bundled',
        '-ldflags', $ldflags, '-o', "$out\LYData.exe", '.\cmd\server')
    & $goExe @buildArgs
    if ($LASTEXITCODE -ne 0) { Fail '编译失败' }
} finally { Pop-Location }

# ---------- 5. 组装发布目录 ----------
Step 5 '组装发布目录'
Copy-Item "$root\docs\表单（公开）.xlsx" "$out\表单（公开）.xlsx" -Force
Copy-Item "$root\docs\分组.xlsx" "$out\分组.xlsx" -Force
if (Test-Path "$root\README.md") { Copy-Item "$root\README.md" "$out\README.md" -Force }

Write-GBText "$out\启动.cmd" @(
    '@echo off',
    'cd /d "%~dp0"',
    'rem 数据库用本目录下 db\RTYC.db；如需换位置，改成 LYData.exe "D:\你的库.db"',
    'LYData.exe .\db\RTYC.db',
    'pause'
)

Write-GBText "$out\使用说明.txt" @(
    "LYData $Version  —— 电池测试数据分析",
    '================================================',
    '',
    '使用方法',
    '--------',
    '1. 把 SQLite 日志库（RTYC.db）放进 db 目录',
    '2. 双击「启动.cmd」，或在命令行执行：',
    '     LYData.exe .\db\RTYC.db',
    '3. 浏览器会自动打开 http://127.0.0.1:8770',
    '',
    '程序按以下顺序查找数据库：',
    '  1) 位置参数或 -data 指定的路径',
    '  2) 环境变量 LYDATA_DATA_DIR',
    '  3) 程序目录及逐级向上的 db\RTYC.db',
    '',
    '两种写法等价',
    '------------',
    '  LYData.exe .\db\RTYC.db        位置参数（推荐）',
    '  LYData.exe -data .\db\RTYC.db  用 -data 指定',
    '',
    '  位置参数可以写在任意位置，例如：',
    '  LYData.exe .\db\RTYC.db -addr :8770',
    '',
    '命令行参数',
    '----------',
    '  -addr 0.0.0.0:8770    对局域网开放（默认只监听本机）',
    '  -sheet 参数表.xlsx    用外部参数表替换内置的',
    '  -web 目录             用外部前端替换内置的',
    '  -warm 0               启动时预热前 N 个参数列（大库建议 0）',
    '  -info                 只打印数据概况后退出',
    '  -version              打印版本号',
    '  -open=false           不自动打开浏览器',
    '  -h                    显示完整用法',
    '',
    '示例',
    '----',
    '  LYData.exe .\db\RTYC.db',
    '  LYData.exe D:\data\RTYC.db -addr :8770',
    '  LYData.exe .\db\RTYC.db -info > 概况.txt',
    '',
    '导出 Excel',
    '----------',
    '  曲线工具栏的「导出 Excel」会生成两张工作表：',
    '  「解析数据」是时间 + 各参数工程量；',
    '  「原始帧」是帧序号、时间、rowid 与完整 896 hex 字符帧。',
    '',
    '系统要求',
    '--------',
    'Windows 10/11 x64，无需安装任何运行时（已静态链接）。',
    '前端与参数表已内置在 exe 中，单文件即可运行。',
    '',
    '注意：数据库很大（14 GB）时，首次建索引约需 1 分钟；',
    '之后区间查询很快。端口被占用会自动顺延，以窗口里打印的地址为准。'
)

# 可选：把仓库 db 里的日志库一起打进去（14 GB，慎用）
if ($WithData) {
    $srcDb = Join-Path $root 'db\RTYC.db'
    if (-not (Test-Path $srcDb)) { Fail "找不到 $srcDb" }
    $dbInfo = Get-Item $srcDb
    Write-Host ("   打包日志库 {0:N0} MB（这会让压缩包很大）" -f ($dbInfo.Length / 1MB))
    Copy-Item $srcDb (Join-Path "$out\db\RTYC.db") -Force
} else {
    Write-Host '   未包含数据库（需要时加 --with-data，约 14 GB）'
}
# ---------- 6. 计算校验和 ----------
Step 6 '计算 SHA256'
$exe = Join-Path $out 'LYData.exe'
# 不用 Get-FileHash：精简版 PowerShell 可能没有这个 cmdlet
$sha = [System.Security.Cryptography.SHA256]::Create()
try {
    $fs = [System.IO.File]::OpenRead($exe)
    try {
        $hash = ([BitConverter]::ToString($sha.ComputeHash($fs))).Replace('-', '')
    } finally { $fs.Dispose() }
} finally { $sha.Dispose() }
$exeLen = (Get-Item $exe).Length
Write-BuildInfo (Join-Path $out 'BUILD_INFO.txt') $Version $stamp $exeLen $hash

# ---------- 7. 打包 zip ----------
Step 7 '压缩'
if (Test-Path $zip) { Remove-Item $zip -Force }
Compress-Archive -Path "$out\*" -DestinationPath $zip -CompressionLevel Optimal -Force
if (-not (Test-Path $zip)) { Fail '压缩失败' }

# ---------- 8. 校验 ----------
Step 8 '校验产物'
$zipSize = [math]::Round((Get-Item $zip).Length / 1MB, 2)
$exeSize = [math]::Round($exeLen / 1MB, 2)

# 读回 PE 头确认是 x64
$bytes = [System.IO.File]::ReadAllBytes($exe)
$peOff = [BitConverter]::ToInt32($bytes, 0x3C)
$machine = [BitConverter]::ToUInt16($bytes, $peOff + 4)
$machineName = switch ($machine) {
    0x8664 { 'x64 (AMD64)' }
    0x014c { 'x86 (i386)' }
    0xAA64 { 'ARM64' }
    default { "未知(0x{0:X4})" -f $machine }
}

Write-Host ''
Write-Host '--- 发布目录 ---'
Get-ChildItem $out -Recurse | Where-Object { -not $_.PSIsContainer } |
    ForEach-Object { Write-Host ("   {0,-24} {1,12:N0} 字节" -f $_.Name, $_.Length) }
Write-Host ''
Write-Host '============================================' -ForegroundColor Green
Write-Host " 完成" -ForegroundColor Green
Write-Host "   架构: $machineName" -ForegroundColor Green
Write-Host "   exe : $exe  ($exeSize MB)" -ForegroundColor Green
Write-Host "   zip : $zip  ($zipSize MB)" -ForegroundColor Green
Write-Host "   SHA : $hash" -ForegroundColor Green
Write-Host '============================================' -ForegroundColor Green
Write-Host ''
# 默认只保留 zip：展开目录含完整的 db（14 GB），
# 留着没有额外价值，反而让 dist/ 膨胀。需要直接运行发布目录时加 -KeepStaging。
if ($KeepStaging) {
    Write-Host "发布目录已保留: $out" -ForegroundColor DarkGray
} else {
    Remove-Item $out -Recurse -Force -ErrorAction SilentlyContinue
    if (Test-Path $out) {
        Write-Host "发布目录被占用，未能删除: $out" -ForegroundColor DarkYellow
    } else {
        Write-Host "已清理发布目录（加 -KeepStaging 可保留）" -ForegroundColor DarkGray
    }
}
