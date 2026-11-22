# LYData —— 常用任务入口
#
# Windows 下没有 make 时，直接用 scripts\build.cmd。
# 需要 make 的 Windows 环境可用 choco install make 或 git-bash。

SHELL := /bin/sh
GO    ?= go
PNPM  ?= npm
OUT   ?= dist
VER   ?= 1.0.0

.PHONY: help
help:
	@echo "LYData 常用任务："
	@echo "  make dev        开发模式：前端热更新 + 后端（需另开终端跑 backend）"
	@echo "  make backend    只编译并启动后端（读 docs/ 与 data/）"
	@echo "  make web        构建前端到 web/dist"
	@echo "  make test       跑全部 Go 测试"
	@echo "  make vet        静态检查"
	@echo "  make bench      解析器基准"
	@echo "  make package    打 x64 发布包（不含日志）"
	@echo "  make package-data  打 x64 发布包（含 data/ 里的日志）"
	@echo "  make clean      清理构建产物"

# ---------- 开发 ----------

.PHONY: dev
dev:
	cd web && $(PNPM) run dev

.PHONY: backend
backend:
	cd server && CGO_ENABLED=0 $(GO) build -o ../bin/lydata-server ./cmd/server
	./bin/lydata-server -data ./data -web ./web/dist

.PHONY: web
web:
	cd web && $(PNPM) install --no-audit --no-fund && $(PNPM) run build

# ---------- 质量 ----------

.PHONY: test
test:
	cd server && $(GO) test ./... -count=1 -timeout 1800s

.PHONY: test-short
test-short:
	cd server && $(GO) test ./internal/frame ./internal/params ./cmd/server -count=1

.PHONY: vet
vet:
	cd server && $(GO) vet ./...

.PHONY: bench
bench:
	cd server && $(GO) test ./internal/frame -run '^$$' -bench . -benchtime 5000x

# ---------- 打包 ----------
# 打包逻辑在 scripts/build_x64.ps1（需要 PowerShell）：
#   - 构建前端并拷入 server/internal/assets
#   - 用 -tags bundled 把资源 embed 进 exe
#   - 组装 dist/ 并压缩成 zip

.PHONY: package
package:
	powershell -NoProfile -ExecutionPolicy Bypass -File scripts/build_x64.ps1 -Version $(VER)

.PHONY: package-data
package-data:
	powershell -NoProfile -ExecutionPolicy Bypass -File scripts/build_x64.ps1 -Version $(VER) -WithData

# ---------- 清理 ----------

.PHONY: clean
clean:
	rm -rf bin cache dist web/dist server/internal/assets/web server/internal/assets/params.xlsx
	@echo "已清理构建产物（git 跟踪的源码与 docs/ 未动）"
