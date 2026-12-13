# Mora

纯 Go 原生双链大纲笔记软件，基于 [MyGo](https://github.com/egoist/mygo) 原生 GPU UI、[Lobe MyGo](https://github.com/lobehub/lobe-mygo) 组件与默认明暗主题，以及无 CGO SQLite (`modernc.org/sqlite`)。

## 环境要求

- Go 1.27.3+（当前验证版本 `go1.27.5`）

## 运行与测试

```bash
# 运行桌面应用
go run ./cmd/mora

# 运行单元测试与无头 UI 测试
go test ./...
```

## 本地数据

默认数据库位于 `~/.mora/mora.db`（WAL 模式 + FTS5 trigram 全文检索索引）。
