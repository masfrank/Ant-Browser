# MCP 服务集成规划

> 目标：让 Codex、Claude、Cursor 等 AI 客户端通过 MCP 管理实例并独立驱动单个窗口。
> 主线：上游 PR #65（`feat/mcp-server`）。本文只记录我们的取舍与验收，不复制上游全文。

## 1. 问题与目标

现状是「有 HTTP API，但没有协议化的能力出口」：AI 客户端要调 `skills/ant-chrome-openclaw`
里手写的 HTTP 胶水，换客户端重写一遍；`/` 这个 CDP 入口只指向当前活动实例，多客户端互相抢。

要做到两件事：

1. **协议化出口**：应用内暴露 MCP 端点，客户端 `initialize` 后直接 `tools/list` / `tools/call`。
2. **每窗口独立**：每个实例有自己的 CDP 地址，客户端可以各自连各自的窗口，不共享「活动实例」状态。

## 2. 架构约束（第一性原理）

MCP 是协议适配层，不是第二套 API。能力本体已经在 `/api/*` 与 `/cdp/<id>/` 里，因此只有一种正确形状：

```
AI 客户端 ──MCP──▶ internal/mcpserver（tools）
                        │
                        ▼
              launchcode service facade（唯一业务层）
                        │
                        ▼
              现有 manager / DAO / 内核管理器

AI 客户端 ──CDP──▶ /cdp/<profileId>/ ──▶ 该实例自己的调试端口
```

硬约束：

- 工具层不写业务逻辑，只做参数校验与结果整形；业务只有一份，在 facade 里。
- 现有 `/api/*` 行为必须保持逐字节不变，由现有测试兜底。
- `/mcp` 必须自己校验 API key：现有 `apiAuthMiddleware` 只看 `/api/` 前缀。
- `/mcp` 与 `/cdp/` 共用同一个 LaunchServer 端口与 localhost 限制，不新开端口。

## 3. 已确认的决策

| 决策 | 选择 | 理由 |
|---|---|---|
| 首批工具范围 | 实例 + 页面 + CDP 地址（约 12 个） | 先交付「AI 能独立控制单窗口」的核心价值，代理池与自动化后置 |
| 协议依赖 | 升级 `go 1.25.0` + `modelcontextprotocol/go-sdk v1.7.0` | 跟主线一致；官方 SDK 最低也要 1.23，自研不划算 |
| 传输与界面 | 仅 Streamable HTTP（`/mcp`），设置走 `config.yaml` | 去掉 stdio 桥接与设置页，减少首批面积 |

## 4. 移植映射（#65 的 9 个提交）

| 提交 | 处理 | 说明 |
|---|---|---|
| `9890459` expose capabilities over MCP | **取** | 核心：`service_facade.go` + `internal/mcpserver` + `/mcp` 挂载 |
| `e4adfa7` cover proxy provider injection | 取（裁剪） | 只保留实例相关用例，代理用例随代理工具一起后置 |
| `5c7af96` drive pages over CDP with persistent sessions | **取** | 页面工具的持久会话，是多窗口隔离的前提 |
| `47a2c47` cover page session protocol | **取** | 页面会话单测 |
| `0262576` stdio bridge and settings UI | 弃 | 本期只做 HTTP + 配置文件 |
| `12e65ab` refresh MCP info after reset | 弃 | 依附于设置 UI |
| `c203340` / `2471de8` / `4df6b59` 文档 | 后置 | 接口稳定后一次性改写为我们自己的文档 |

裁剪：`tools_automation.go`、`tools_proxy.go`、`service_proxy.go`、`app_launchcode_proxy.go`
本期不引入，`Provider` 接口相应只留实例（与页面）能力。

## 5. 阶段与验收

### P0 工具链与依赖

- `go.mod` 抬到 `go 1.25.0`，加入 SDK。
- 验收：CI 双平台 `go vet` + 全量测试仍绿（确认抬版本没有破坏现有构建）。

### P1 服务门面

- `launchcode/service_facade.go`：把实例/运行时用例从 HTTP handler 抽出为协议无关方法。
- 验收：现有 `/api/*` 测试全绿，且新增 facade 单测。

### P2 MCP 协议层

- `internal/mcpserver`：`initialize` / `tools/list` / `tools/call`。
- `/mcp` 挂到 LaunchServer，内部调用 `authorizeAPIKey`。
- 首批工具：`ant_instance_list|get|create|update|delete|start|stop|status`、`ant_page_open|snapshot|click|type|eval|close`。
- 验收：curl JSON-RPC 冒烟（initialize → tools/list → tools/call）通过；单测覆盖鉴权与未鉴权两条路径。

### P3 每窗口 CDP 地址

- 实例与页面工具返回 `cdpUrl: http://127.0.0.1:<port>/cdp/<profileId>`，复用已合入的 `/cdp/` 入口。
- 不改变 `/` 绑定的活动实例语义。
- 验收：两个实例同时运行，两个客户端分别 `connectOverCDP` 各自的 `cdpUrl`，互不抢占。

### P4 文档与 skill

- `docs/mcp-server.md`：接入步骤、工具清单、鉴权、cdpUrl 用法。
- 改写 `skills/ant-chrome-openclaw`：优先走 MCP，保留 HTTP 作为兜底。

## 6. 风险与对策

| 风险 | 影响 | 对策 |
|---|---|---|
| `go 1.25` 抬版本 | 影响 Wails 构建与所有人工具链 | P0 单独一个提交，先让 CI 全绿再动功能代码 |
| facade 抽取碰现有 handler | `/api/*` 行为漂移 | 抽取期间不改 handler 语义，只把逻辑搬进 facade 并由 handler 调用 |
| 与已合入的 `/cdp`、`authorizeAPIKey` 冲突 | 6 个文件交叉（auth/server/server_http/config/app_startup） | 冲突以我们的实现为准（CDP 入口与鉴权已在用），SDK 只做增量 |
| 页面会话依赖 Node runner 资产 | CI 需能构建资源 | P2 前先确认 `runner_browser.cjs` 在 CI 中可编译 |

## 7. 验证方式

- 全部构建与测试走 GitHub Actions 双平台 CI（Windows 全量，Linux 跳过硬编码 Windows 产物的用例）。
- 每阶段先推分支跑 CI，绿了再快进合入 master。
- 功能冒烟不受本地构建限制：用 CI 产物或纯 curl 打 `/mcp` 的 JSON-RPC。

## 8. 不在本期范围

- stdio 桥接（`--mcp-stdio`）
- 应用内 MCP 设置页
- 代理池与自动化脚本工具
- Fish UI 相关改动
