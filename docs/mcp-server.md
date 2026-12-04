# MCP 服务

Ant Browser 内置一个 MCP（Model Context Protocol）端点，AI 客户端可以像调用其他工具一样
管理浏览器实例、驱动页面，而不必为每个客户端手写一套 HTTP 调用。

## 开启

默认关闭。在 `config.yaml` 里打开：

```yaml
launch_server:
    port: 19876
    auth:
        enabled: false      # 打开时，MCP 请求也要带同一个 key
        api_key: ""
        header: X-Ant-Api-Key
mcp:
    enabled: true
    path: /mcp
```

端点复用 `launch_server` 的端口，不额外监听：地址是 `http://127.0.0.1:<port><path>`。
只有 127.0.0.1 能访问，远程请求一律被拒绝。

**鉴权**：`launch_server.auth.enabled=true` 时，MCP 请求必须带 `X-Ant-Api-Key`（或你配置的 header）。
它和 `/api/*` 用同一把 key——MCP 能做的事和 API 一样多，不存在「MCP 免鉴权」的口子。

## 接入客户端

Claude Code / Cursor 这类支持 Streamable HTTP 的客户端，直接填端点即可：

```json
{
  "mcpServers": {
    "ant-browser": {
      "type": "http",
      "url": "http://127.0.0.1:19876/mcp",
      "headers": { "X-Ant-Api-Key": "<你的 key>" }
    }
  }
}
```

没开鉴权时去掉 `headers`。

## 工具

### 实例（10 个）

| 工具 | 作用 |
|---|---|
| `ant_instance_list` | 列出全部实例与运行状态；运行中的实例带 `cdpUrl` |
| `ant_instance_get` | 按 code / profileId / profileName / tags 定位单个实例 |
| `ant_instance_find` | 按条件批量筛选（等价于 matchMode=all） |
| `ant_instance_status` | 查询单个实例实时状态 |
| `ant_runtime_active` | 当前统一入口绑定的活动实例 |
| `ant_instance_create` | 创建实例，只填 `profileName` 即可 |
| `ant_instance_update` | 更新实例；未填字段沿用原值 |
| `ant_instance_delete` | 删除实例（运行中会被拒绝） |
| `ant_instance_start` | 启动并等待调试端口就绪，返回 `cdpUrl` |
| `ant_instance_stop` | 停止实例（优先 CDP 优雅关闭） |

### 页面（6 个）

页面工具都要求 `profileId`——每个窗口独立，不依赖「活动实例」。

| 工具 | 作用 |
|---|---|
| `ant_page_tabs` | 列出该窗口内的标签页 |
| `ant_page_open` | 在该窗口打开地址 |
| `ant_page_snapshot` | 读取地址、标题与可见文本摘要（截断到 4000 字） |
| `ant_page_eval` | 执行 JavaScript，支持 Promise |
| `ant_page_click` | 按 CSS 选择器点击；未命中返回 `clicked=false` |
| `ant_page_type` | 向输入框填值并派发 input/change 事件 |

## 每个窗口独立：两种用法

**代驱动**：让 MCP 服务端在指定实例里执行。

```json
{ "name": "ant_page_snapshot", "arguments": { "profileId": "profile-a" } }
```

**直连 CDP**：自己接管那个窗口，适合需要连续交互的场景。

```js
// 从 ant_instance_list / ant_instance_start 拿到 cdpUrl
await chromium.connectOverCDP('http://127.0.0.1:19876/cdp/profile-a', {
  headers: { 'X-Ant-Api-Key': '<key>' }
})
```

`/cdp/<profileId>/` 只转发到该实例自己的调试端口，不会切换统一入口 `/` 绑定的活动实例。
所以两个客户端可以各连各的窗口，互不干扰。

## 排错

| 现象 | 原因 |
|---|---|
| 404 / 被当成 CDP 请求 | `mcp.enabled` 没开，或 `path` 与客户端填的不一致 |
| 401 | 开了 `launch_server.auth` 但没带 key，或 header 名不对 |
| `instance not running` | 先调 `ant_instance_start`；页面工具要求实例已运行 |
| 工具列表里没有 `ant_page_*` | 宿主没有注入页面驱动能力 |
