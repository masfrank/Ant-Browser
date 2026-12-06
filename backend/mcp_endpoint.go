package backend

import (
	"fmt"
	"strings"

	"ant-chrome/backend/internal/config"
	"ant-chrome/backend/internal/mcpserver"
)

// MCP 客户端连接信息。
//
// 这段解析逻辑放在 backend 包而不是 main 包：config 是 internal 包，
// 根包无法直接引用；同时也让「端点地址怎么算」在服务端与文档里只有一份实现。

// MCPClientEndpoint 描述连接本机 MCP 服务所需的信息。
type MCPClientEndpoint struct {
	// Enabled 为 false 时其余字段无意义。
	Enabled bool
	// URL 是 MCP 端点的完整地址。
	URL string
	// AuthHeader / AuthValue 为空表示无需鉴权。
	AuthHeader string
	AuthValue  string
}

// ResolveMCPClientEndpoint 从配置推导 MCP 端点信息。
//
// 这里用的是配置里的首选端口，而不是 LaunchServer 实际绑定的端口：
// 两者正常一致；不一致说明首选端口被占用导致启动回退，此时让客户端
// 连接失败并提示，比悄悄连到一个非预期端口更安全。
func ResolveMCPClientEndpoint(cfg *config.Config) MCPClientEndpoint {
	if cfg == nil || !cfg.MCP.Enabled {
		return MCPClientEndpoint{}
	}

	port := cfg.LaunchServer.Port
	if port <= 0 {
		port = config.DefaultLaunchServerPort
	}

	endpoint := MCPClientEndpoint{
		Enabled: true,
		URL:     fmt.Sprintf("http://127.0.0.1:%d%s", port, config.NormalizeMCPPath(cfg.MCP.Path)),
	}

	if cfg.LaunchServer.Auth.Enabled {
		if key := strings.TrimSpace(cfg.LaunchServer.Auth.APIKey); key != "" {
			header := strings.TrimSpace(cfg.LaunchServer.Auth.Header)
			if header == "" {
				header = config.DefaultLaunchServerAPIKeyHeader
			}
			endpoint.AuthHeader = header
			endpoint.AuthValue = key
		}
	}

	return endpoint
}

// 编译期确认 App 实现了页面驱动能力，签名漂移时立刻暴露。
var _ mcpserver.PageProvider = (*App)(nil)

// mountMCPServer 按配置把 MCP 端点挂到 LaunchServer 上。
//
// 未启用时显式卸载，保证「关掉开关」这件事真的生效，
// 而不是只在启动时判断一次。
func (a *App) mountMCPServer() {
	if a == nil || a.launchServer == nil || a.config == nil {
		return
	}
	if !a.config.MCP.Enabled {
		a.launchServer.SetMCPHandler("", nil)
		return
	}

	// 页面驱动能力由 App 提供：它掌握实例与管理器，能按 profileID 定位到具体窗口。
	server := mcpserver.New(a.launchServer, a, a.appVersion())
	a.launchServer.SetMCPHandler(config.NormalizeMCPPath(a.config.MCP.Path), server.Handler(mcpserver.Options{}))
}
