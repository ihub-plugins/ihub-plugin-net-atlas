# Net Atlas (网络地球仪)

Standalone pure-Go ihub plugin for live outbound network inspection, offline-first GeoIP/ASN lookup, throughput sparklines, an interactive 3D globe panel, and a wall cell.

纯标准库实现的 ihub 独立外部插件：本机外连套接字采集、离线优先 GeoIP/ASN 解析、实时上下行速率、3D 地球仪面板与墙卡。

## English

### Features
- Reads active TCP/UDP connections via `lsof -nP -iTCP -iUDP` and interface counters via `netstat -ib` (macOS) or `/proc/net/dev` (Linux).
- Offline-first GeoIP resolution (built-in CIDR database + persistent cache in `<config>/net-atlas-geocache.json`), with optional background `ip-api.com/batch` enrichment when not in offline mode.
- Non-blocking reverse DNS cache and non-standard-port / unidentified-host heuristics.
- Serves the WebGL globe panel under `panel/` and the `net-atlas.live` wall card.

### HTTP Endpoints
- `GET /api/net-atlas/snapshot?include_local=&process=&offline=`
- `GET /api/net-atlas/audit?offline=`
- `GET /api/net-atlas/options`
- `POST /api/net-atlas/options`
- `GET /api/net-atlas/assets/{name}` — serves whitelisted files from `<IHUB_PLUGIN_DIR>/panel/` (default `IHUB_PLUGIN_DIR=.`)
- `GET /tile/cells` — returns `{"cells":[...]}` containing card `net-atlas.live`
- `GET /api/settings` — `{"ok":true,"settings":{"ui_language":...}}`
- `GET /health` — provided by `kit`

### Build & Test
```sh
make vet
make test
make build
```
Build output is placed in `dist/net-atlas/` (binary `net-atlas`, `manifest.json`, `panel/`, `locales/`). Unit tests run offline with isolated `IHUB_CONFIG_DIR` directories and stubbed `lsof` commands — never touching `~/.ihub`.

Install manually via CLI (never via HTTP):
```sh
make install IHUB_BIN=/path/to/ihub
# or: ihub plugin install --force ./dist/net-atlas
```

Configuration is stored in `net-atlas.json` under `IHUB_CONFIG_DIR` (default `~/.ihub`). Environment variables:
- `IHUB_LISTEN`, `IHUB_TOKEN`: provided by ihub host (`kit`).
- `IHUB_PLUGIN_DIR`: directory containing `panel/` assets (defaults to `.`).
- `IHUB_NET_ATLAS_LSOF`, `IHUB_NET_ATLAS_NETSTAT`: optional binary path overrides.

## 中文说明

### 功能特性
- 通过 `lsof -nP -iTCP -iUDP` 读取活跃 TCP/UDP 外连，通过 `netstat -ib`（macOS）或 `/proc/net/dev`（Linux）统计吞吐速率。
- 离线优先 GeoIP 解析（内置 CIDR 前缀库 + `<配置目录>/net-atlas-geocache.json` 持久缓存）；非离线模式下可后台批量查询 `ip-api.com/batch` 补全。
- 非阻塞反向 DNS 缓存，以及非常规端口 / 未知主机「需关注」启发式识别。
- 提供 3D WebGL 地球仪面板（`panel/`）和墙卡 `net-atlas.live`。

### 接口列表
- `GET /api/net-atlas/snapshot`：实时快照（参数 `include_local`、`process`、`offline`）。
- `GET /api/net-atlas/audit`：外连安全审计摘要。
- `GET /api/net-atlas/options` / `POST /api/net-atlas/options`：读取与保存选项。
- `GET /api/net-atlas/assets/{name}`：从 `IHUB_PLUGIN_DIR`（默认 `.`）下的 `panel/` 读取白名单静态资源。
- `GET /tile/cells`：返回 `{"cells":[...]}`，卡片 ID 为 `net-atlas.live`。
- `GET /api/settings`：返回界面语言配置。

### 构建与测试
```sh
make vet
make test
make build
```
构建产物位于 `dist/net-atlas/`（含二进制 `net-atlas`、`manifest.json`、`panel/`、`locales/`）。所有单元测试均使用 `t.TempDir()` 隔离配置目录、桩脚本替代 `lsof`、本地 `httptest` 模拟 GeoIP 服务，完全离线运行且不读写真实 `~/.ihub`。

手动安装（仅允许 CLI）：
```sh
make install IHUB_BIN=/path/to/ihub
```

用户配置保存在 `IHUB_CONFIG_DIR`（默认 `~/.ihub`）下的 `net-atlas.json`；主题读取 `wall.yaml` 的 `theme` 字段。
