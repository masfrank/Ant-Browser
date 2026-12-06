package mcpserver

import (
	"context"
	"strings"
	"testing"

	"ant-chrome/backend/internal/browser"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// 这组测试用内存传输把客户端接到我们真正构造出来的 MCP 服务器上，
// 验证「工具确实注册成功、schema 能生成、调用能走通」这三件事。
//
// 之前的测试只测了业务方法，从没构造过 *mcp.Server；而 AddTool 在 schema
// 生成失败时不会 panic，只会让工具悄悄缺失——正是这种失败最难被发现。

func newTestClientSession(t *testing.T, server *Server) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()

	mcpServer := server.MCPServer()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1"}, nil)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()

	serverSession, err := mcpServer.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatalf("server.Connect failed: %v", err)
	}
	t.Cleanup(func() { _ = serverSession.Close() })

	clientSession, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("client.Connect failed: %v", err)
	}
	t.Cleanup(func() { _ = clientSession.Close() })

	return clientSession
}

func toolNames(t *testing.T, session *mcp.ClientSession) map[string]bool {
	t.Helper()
	result, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools failed: %v", err)
	}
	names := make(map[string]bool, len(result.Tools))
	for _, tool := range result.Tools {
		names[tool.Name] = true
		if tool.InputSchema == nil {
			t.Fatalf("tool %q has no input schema", tool.Name)
		}
	}
	return names
}

// 全量工具清单：少一个就说明对应的 AddTool 失败（schema 生成错误不会报错，只会丢工具）。
func TestAllToolsAreRegisteredOverProtocol(t *testing.T) {
	s := New(&fakeProvider{}, &fakePages{}, "test")
	session := newTestClientSession(t, s)
	names := toolNames(t, session)

	want := []string{
		"ant_instance_list", "ant_instance_get", "ant_instance_find",
		"ant_instance_status", "ant_runtime_active",
		"ant_instance_create", "ant_instance_update", "ant_instance_delete",
		"ant_instance_start", "ant_instance_stop",
		"ant_page_tabs", "ant_page_open", "ant_page_snapshot",
		"ant_page_eval", "ant_page_click", "ant_page_type",
	}
	for _, name := range want {
		if !names[name] {
			t.Errorf("tool %q is missing from tools/list", name)
		}
	}
	if len(names) != len(want) {
		t.Errorf("tool count = %d, want %d (%v)", len(names), len(want), names)
	}
}

// 没有页面能力时，页面工具必须不出现，避免客户端看到一个永远失败的入口。
func TestPageToolsAbsentWithoutProvider(t *testing.T) {
	s := New(&fakeProvider{}, nil, "test")
	session := newTestClientSession(t, s)
	names := toolNames(t, session)

	for name := range names {
		if strings.HasPrefix(name, "ant_page_") {
			t.Errorf("page tool %q must not be registered without a page provider", name)
		}
	}
}

// 端到端调用：客户端 -> 协议 -> 工具 -> 门面 -> 能力提供方。
func TestCallInstanceListEndToEnd(t *testing.T) {
	provider := &fakeProvider{profiles: []browser.Profile{
		{ProfileId: "p-run", ProfileName: "run", Running: true, DebugPort: 19001},
	}}
	s := New(provider, nil, "test")
	session := newTestClientSession(t, s)

	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "ant_instance_list",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("CallTool failed: %v", err)
	}
	if result.IsError {
		t.Fatalf("tool returned an error result: %v", result.Content)
	}
	if len(result.Content) == 0 {
		t.Fatal("tool returned no content")
	}
}

// 业务失败必须变成工具级错误（IsError），而不是协议级错误：
// 否则客户端会认为整个 MCP 服务不可用。
func TestCallToolFailureIsToolLevelError(t *testing.T) {
	provider := &fakeProvider{err: newInputError("找不到实例")}
	s := New(provider, nil, "test")
	session := newTestClientSession(t, s)

	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "ant_instance_status",
		Arguments: map[string]any{"profileId": "missing"},
	})
	if err != nil {
		t.Fatalf("expected a tool-level result, got protocol error: %v", err)
	}
	if !result.IsError {
		t.Fatal("expected IsError=true for a failed service call")
	}
}
