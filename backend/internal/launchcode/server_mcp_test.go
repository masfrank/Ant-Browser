package launchcode

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// MCP 端点挂载与鉴权的回归测试。
//
// 保护两条容易被改坏的性质：
//  1. /mcp 必须显式注册，否则会被兜底路由当成 CDP 请求转发到 Chrome
//  2. /mcp 必须纳入 API Key 鉴权，否则等于在同一个端口上留了绕过鉴权的后门

func newMCPTestServer(mcpPath string) *LaunchServer {
	server := NewLaunchServer(nil, nil, nil, 0)
	if mcpPath != "" {
		server.SetMCPHandler(mcpPath, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("mcp-ok"))
		}))
	}
	return server
}

func TestMCPEndpointIsRoutedNotProxiedToCDP(t *testing.T) {
	server := newMCPTestServer("/mcp")
	handler := NewTestHandler(server)

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/mcp", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; the MCP handler was not reached", recorder.Code)
	}
	if body := recorder.Body.String(); body != "mcp-ok" {
		t.Fatalf("body = %q, want mcp-ok", body)
	}
}

// 未启用 MCP 时行为必须不变：该路径仍归兜底的 CDP 反向代理处理。
func TestUnmountedMCPPathFallsThroughToCDP(t *testing.T) {
	server := newMCPTestServer("")
	handler := NewTestHandler(server)

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/mcp", nil))

	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 from the CDP fallback", recorder.Code)
	}
}

func TestMCPEndpointRequiresAPIKey(t *testing.T) {
	server := newMCPTestServer("/mcp")
	server.SetAPIAuthConfig(APIAuthConfig{Enabled: true, APIKey: "secret-key"})
	handler := NewTestHandler(server)

	unauthorized := httptest.NewRecorder()
	handler.ServeHTTP(unauthorized, httptest.NewRequest(http.MethodPost, "/mcp", nil))
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 without the api key", unauthorized.Code)
	}

	authorized := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	authorized.Header.Set(DefaultAPIKeyHeader, "secret-key")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, authorized)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 with the api key", recorder.Code)
	}
}

// 未开启鉴权时 /mcp 必须保持可直接访问，否则会破坏本地默认用法。
func TestMCPEndpointOpenWhenAuthDisabled(t *testing.T) {
	server := newMCPTestServer("/mcp")
	handler := NewTestHandler(server)

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/mcp", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}
}

// 自定义路径同样要挂载并被鉴权覆盖。
func TestMCPCustomPathMountedAndGuarded(t *testing.T) {
	server := newMCPTestServer("mcp-custom/")
	server.SetAPIAuthConfig(APIAuthConfig{Enabled: true, APIKey: "k"})
	handler := NewTestHandler(server)

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/mcp-custom", nil))
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 for the custom path", recorder.Code)
	}
}
