# LYData

SQLite 日志库 → 参数解析 → 曲线分析。
后端 **Go 1.20**，前端 **Vue 3 + ECharts**，单文件分发。

---

## 快速开始

### 用发布包（现场人员）

```
解压 LYData-x.y.z-windows-x64.zip
把 SQLite 日志库（RTYC.db）放在 db\ 下
双击 启动.cmd
```

浏览器会自动打开 `http://127.0.0.1:8770`。**无需安装 Go、Node、数据库客户端或任何运行时**——
前端与参数表已通过 `go:embed` 打进 exe。

### 指定数据库

程序按以下顺序查找数据库：

1. 位置参数 / `-data`：`LYData.exe -data D:\data\RTYC.db`
2. 环境变量 `LYDATA_DATA_DIR`
3. 程序目录及逐级向上的 `db\RTYC.db`

### 从源码开发

```bash
cd server && go build -o ../bin/lydata-server ./cmd/server
../bin/lydata-server -data ../db/RTYC.db -web ../web/dist

cd web && npm install && npm run dev     # 前端热更新，/api 代理到后端
```

或用 `make help` 看全部任务。

---

## 目录结构

```
LYData/
├── docs/                      参考资料与配置
│   ├── 表单（公开）.xlsx        参数定义表（284 个参数的位置与公式）
│   └── EDS遥测处理公式填写说明.docx  处理公式规范（22 个 Func 定义）
│
├── db/                        SQLite 日志库（现场提供，不入库）
│   └── RTYC.db
│
├── server/                    Go 后端（单模块）
│   ├── cmd/server/            入口、参数、HTTP、浏览器
│   └── internal/
│       ├── api/               路由、曲线、单帧、xlsx/csv 导出
│       ├── assets/            前端与参数表的 embed（-tags bundled）
│       ├── dbstore/           SQLite 读取、帧布局、时间解析
│       ├── frame/             位切片解析、参数换算、基准比对
│       ├── params/            参数表 xlsx 解析 + 公式编译
│       ├── store/             索引、列缓存、区间查询
│       └── testutil/          测试用路径定位与小型 fixture
│
├── web/                       Vue 3 前端
│   ├── src/App.vue
│   ├── src/api.js
│   └── src/components/        ParamPicker / CurvePanel / FrameInspector
│
├── scripts/                   build.cmd、build_x64.ps1
├── tools/                     辅助脚本（基准提取、fixture 生成、编码修复）
├── dist/                      发布产物
├── Makefile
├── .gitignore
└── README.md
```

---

## SQLite 数据源

现场采集软件把每帧写成 `RTYCTable` 的一行：

```
RTYCTable(nTime TEXT, nByteCount INTEGER, sData TEXT, sShuoMing TEXT, sGuid CHAR(80))
```

三个坑都已在 `internal/dbstore` 里处理：

1. **TEXT 列是 GBK**，不是 UTF-8（`sShuoMing` 直接读会 decode 失败）。
   用 `modernc.org/sqlite`（纯 Go），本机没有 C 编译器也能跑。
2. **帧长有两种**，参数区偏移不同：

   | nByteCount | 帧长 | 参数区偏移 | 说明 |
   | --- | --- | --- | --- |
   | 420 | 420 字节 | 22 字节 | 标准遥测帧 |
   | 598 | 598 字节 | 16 字节 | DYC 遥测解析表，带 186 字节扩展段 |

   两类参数区都是 396 字节（= 参数表 3168 bit ÷ 8）。判定依据：
   拿参数表在整帧上滑动求偏移，两类各自在 300/300 帧上把 22 个单体电压
   全解到 2~5V、ZDN140 落在 85/170 枚举值上。现场库 13,009,481 行
   （100.0%）都属于这两类，仅 34 行例外。
3. **时间文本不补零**（`2026-11-18 8:1:38.234`），字典序不等于时间序，
   必须逐段解析成毫秒（`dbstore.ParseTime`）。

### 性能设计

`count(*)` 全表要 30 秒、扫一遍 sData 要 130 秒，所以绝不每次查询都扫全库：

- **建索引**：只读 `rowid / nTime / nByteCount`，1300 万行约 58 秒
- **区间查询**：`ColumnsRange` 按 rowid 过滤，查一天（10 万帧）约 1.5 秒
- **单帧查询**：按 rowid 精确取，6 ms

列缓存上限 8 列（1300 万帧 × 8 字节 = 104 MB/列）。同一批 code 一次请求完
（前端一次最多 8 条曲线）。不建数据库索引、不修改现场库。

### 帧格式

每帧的 396 字节参数区按参数表位切片，位宽 2/4/8/16 bit，**高位在前**。

处理公式对照 `docs/` 里的规范文档，本表用其中 3 个：

| Func | 文档定义 | 用量 | 实现 |
| --- | --- | --- | --- |
| `Func0001` | 直读为无符号整型 | 139 | 原值直出 |
| `Func0010` | 工程值 = k1 × 原值 + b | 118 | `raw*k1*k2 + b` |
| `Func0015` | 热敏电阻分压解温度，5 个系数 | 27 | `c·x² + b·x + (a−lnRt) = 0`，x=1/T |

未知 Func 直接拒载并报错——用 `-sheet` 换新表时尤其重要。

左侧参数分组来自 `docs\分组.xlsx`（8 组，按参数名称匹配，284 个参数一一对应）。
后端把它编进 `Param.Group` 随 `/api/meta` 返回，`GroupOrder` 决定显示顺序；
前端不再按名称前缀硬编码分组。改分组只改 `docs\分组.xlsx`，重新打包即可，
开发模式下重启即生效。

### 改了参数表却不生效？——务必改对文件

现场有三份表单，**只有对应的那一份生效**，改错文件是"改了没反应"的头号原因：

| 文件 | 谁在读 | 什么时候生效 |
| --- | --- | --- |
| `docs\表单（公开）.xlsx` | **开发模式**（`go run` / `go build` 不带 `-tags bundled`） | 改完重启即生效 |
| `server\internal\assets\params.xlsx` | **打包版 exe**（`-tags bundled`，embed 进二进制） | 改完必须**重新打包**才生效 |
| `dist\表单（公开）.xlsx` | 只是发布包里给现场看的副本，**程序不读** | 改它没有任何作用 |

打包脚本 `scripts\build_x64.ps1` 会自动把 `docs\表单（公开）.xlsx` 拷到
`assets\params.xlsx` 和 `dist\`——所以**始终只改 `docs\` 那份，然后重新打包**。

验证改没生效：启动日志会打印 `参数表 : <路径>`，看它是不是你改的那份；
或调 `/api/meta` 看对应参数的 `func` / `scale` / `offset`。

> 实例：ZDN261「恒压基准目标点」曾误填 `Func0001`（原值直出显示 1680），
> 正确应为 `Func0010`（系数1=0.00244、系数2=22,0 → 1680×0.00244×22=90.182）。
> 2026-12-02 在 `docs\` 表改正并同步各副本；`TestZDN261UsesTableFormula`
> 永久锁定该行为，防止再改错。改表单换算公式/系数后，用
> `tools/regen_baseline_temp_table.py` 重算 `baseline.json.gz` 再跑测试。

`Func0015` 的两个细节都有测试守着：

1. **取加号根**。权威公式 `T = 2c/(-b+√D) - 273.15`（D = b²−4c(a−lnRt)）。
   另一根 −b−√D 落在 −259℃ 附近，无物理意义。
2. **电压换算用 10/4095**（`V = raw × 10/4095`）。参数表里的 `k1=0.00244`
   就是 10/4095 的四舍五入，**实际计算必须用 10/4095**。
   用户给出的权威示例：V=2.2 → T=29.946℃，对应 raw≈901（raw×10/4095≈2.2002），
   实测电池温度 raw≈900 → 30.0℃，与示例吻合。
   早期实现误用 5/4096（约一半），会把温度整体抬高约 20℃、
   导致过温门限误报越限，现已修正。

回归基准 `testdata/baseline.json.gz` 的温度字段已按该权威公式重算
（`tools/regen_baseline_temp.py`），Func0001/Func0010 的 38.6 万字段仍是
历史产物独立核对；温度算法的独立对拍由 `TestMF501MatchesAuthorityFormula`
直接对用户给的 Python 算式负责。

21 个温度参数实际用了 3 组系数，**换算时逐行使用表单里该参数自己的系数**
（系数以表单为准，表单改了即跟随，不在程序里写死）。`params.UseTableCoefs`
默认 `true` 即此行为；只有现场临时需要恢复历史曲线时才置 `false`，
那时一律用 `MF501Default`（`5100,5,-5.721,4445.254,-59650.499`）。

> 历史背景：早期版本默认 `false`，把全部 27 个温度参数都按写死的那组系数算，
> 导致表单里另外两组系数（太阳翼高温 `5100,5,-2.327,…`、低温 `1100,5,-0.762,…`）
> 形同虚设。2026-11-26 改为默认跟随表单后，`baseline.json.gz` 里相应温度字段
> 已用 `tools/regen_baseline_temp_table.py` 按表单逐行系数重算（19526 个字段），
> 回归测试继续作为逐字段判据。

---

## HTTP API

| 接口 | 说明 |
| --- | --- |
| `GET /api/meta` | 参数表 + 数据概况 + 时间范围 |
| `GET /api/series?codes=…&from=&to=&maxPoints=` | 曲线数据（`maxPoints=0` 全量） |
| `GET /api/frame?index=` 或 `?time=` | 单帧 284 个参数明细 |
| `GET /api/table?codes=…&limit=&offset=` | 分页明细表 |
| `GET /api/stats` | 数据概况 |
| `POST /api/reload` | 重建索引（采集软件追加数据后） |
| `GET /api/fs/browse?path=` | 浏览目录（空=盘符根），列出子目录与 .db 及其绝对路径；"打开数据库"用 |
| `GET /api/db/open?path=` | 切换数据源到指定 .db（绝对路径） |
| `GET /api/db/split` / `/api/db/merge` | 数据库按时间切分 / 合并 |
| `GET /api/export/frame.csv?index=` | 导出单帧 CSV |
| `GET /api/export/series.csv?codes=…` | 导出区间序列 CSV |
| `GET /api/export/series.xlsx?codes=…` | 导出 Excel（两表） |

### Excel 导出

CSV 没有工作表概念，所以需要原始帧时导出 xlsx：

- **Sheet1「解析数据」**：时间、帧序号、各参数工程量
- **Sheet2「原始帧」**：帧序号、时间、rowid、完整 896 hex 字符帧

两张表行数一致（都按同一抽稀规则）。无效点留空，不是 0。

### 抽稀与统计

曲线按 `maxPoints` 抽稀，但 **min/max/avg 始终按全区间计算**。
25 万帧抽成 4000 点时 step≈63，单帧尖峰（过冲、掉零正是电池测试最关心的）
很可能既不在曲线上也不在统计里。实测某参数抽稀后曲线最大 4.007、
全量真实最大 **4.992**。

---

## 关键设计

### 单文件分发

前端产物与参数表通过 `go:embed` 打进 exe（`-tags bundled`），双击即用。
端口占用自动顺延。干净克隆不带这些资源也能 `go build` / `go test`：
`internal/assets` 有 `embed_bundled.go` / `embed_none.go` 两个构建标签实现，
未打包时返回空资源，程序退回磁盘查找。

### 位切片

参数表编译成预计算的 `(byteIdx, shift, mask)`，热路径无字符串比较、无反射。
`bitop_test.go` 用 `big.Int` 写参考实现对拍。

### 兼容历史

`params.Round` 复刻 Python `round()` 的舍入行为（`strconv.FormatFloat`）。
`TestAgainstPythonBaseline` 用 `testdata/baseline.json.gz`（1502 帧 × 284 参数的
参考值）逐字段比对：**426,568 个字段零差异**。这个 fixture 是从早期 Python
参考实现的 58,515 帧全量里分层抽样固化下来的，测试不再依赖 14 GB 现场库。

---

## 已知数据问题

### ZDN040 母线输出电压：系数分歧已裁定（2026-11-22）

曾发现 ZDN040 的两种系数不一致：

- 当前参数表（表单为准）：`Func0010 / 系数1=0.00244 / 系数2=30,0`，
  即 `0.0732×raw + 0`（工程值 = 系数1 × 系数2 × raw + 偏移）
- 旧 Python 产物固化的冻结基线：`0.074×raw + 0.238`，恒差约 1.32V

**用户裁定：以表单中的「公式系数1」列数据为准。** 该行另有
「校准公式=calibration02」列，但 EDS 文档无其定义、Go 从未读取，不参与换算。

处置：基线里 ZDN040 的 1502 个字段已按权威参数表重算
（`tools/regen_baseline_zdn040.py`），`TestAgainstPythonBaseline` 恢复严格断言，
现为 426,568 字段零差异。

### 其他行为说明

- **删除帧端点** `/api/frame/delete` 与 `/api/reload` 有同源校验：
  带 Origin/Referer 且与 Host 不同源的请求返回 403；curl 等无 Origin 的本机
  调用照常放行（不使用 CSRF token）。跨站页面无法静默删帧或触发全库重扫。
- **Excel/CSV 导出有行数护栏**：Excel 超 50 万行、CSV 超 200 万行直接 400，
  提示缩小时间范围或用 `maxPoints` 抽稀，避免 OOM 与静默截断。
- **抽稀保尖峰且有总预算**：多曲线时不再各自取点导致 8 倍膨胀，
  每列 min/max 必留，其余按时间均匀补到约 `maxPoints`。
- **删帧采用 copy-on-write**：在途的查询继续读旧索引快照，不产生数据竞争。

---

## 测试

```bash
cd server
go test ./... -count=1        # 全部（约 4 分钟）
go test ./internal/api -count=1   # API + 导出（秒级，用 200 帧 fixture）
```

API 测试用 `internal/store/testdata/fixture.db`（200 帧、覆盖两种帧长，
由 `tools/make_fixture.py` 生成），所以秒级完成。需要重新生成时跑那个脚本。

> 本机 `CGO_ENABLED=0`，`-race` 跑不了；并发靠多轮次 + 结果校验兜底。

## 打包踩过的坑

1. **ps1 必须有 UTF-8 BOM**：PowerShell 5.1 对无 BOM 的 UTF-8 按 GBK 读，
   中文注释会把 here-string 引号拆错。
2. **`build.cmd` 要存成 GBK**，否则 cmd 解析中文注释出错。
3. **`-ldflags` 含空格时必须作为单个参数传**。
4. **`go:embed` 不接受中文文件名**，参数表以 `params.xlsx` 嵌入。
5. **打包默认只留 zip**：解包目录含完整数据（1 GB+），加 `-KeepStaging` 才保留。

---

## 版本历史

版本号取 `主版本.次版本.修订号`，每次功能/修复递增并打对应 git tag：

| 版本 | tag | 主要内容 |
| --- | --- | --- |
| 1.3.0 | `v1.3.0` | "打开数据库"支持浏览任意文件夹选 .db，选中后显示并传递**绝对路径**（浏览器拿不到绝对路径，改由后端 `/api/fs/browse` 列目录） |
| 1.2.0 | `v1.2.0` | 左侧参数分组按 `docs\分组.xlsx` 重新组织（电压/电流/充放电/温度/继电器状态/单体电压/下位机/预留 8 组），随表变化不写死 |
| 1.1.0 | `v1.1.0` | 新增**数据库切片**（按时间一分为二）与**数据库组合**（两库合一）；两个按钮位于"打开数据库"和"bm2db"之间 |
| 1.0.0 | `v1.0.0` | 基线：bm2db 弹窗转换、打开数据库、Cursor 双光标测量、参数表系数按表单读取、ZDN261 公式修正、打包脚本修复 |

打包入口 `scripts\build.cmd` 的默认版本即当前版本（1.3.0），也可显式指定：
`scripts\build.cmd 1.2.0` 打任意版本。发布包文件名与 BUILD_INFO 里的版本随之变化，
不会永远停在 1.0.0。
