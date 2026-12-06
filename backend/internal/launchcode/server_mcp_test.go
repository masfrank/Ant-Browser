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

// 运行期挂载必须立即生效：配置重载后开启 MCP 不应该要求重启进程。
func TestMCPMountedAfterHandlerBuiltIsReachable(t *testing.T) {
	server := NewLaunchServer(nil, nil, nil, 0)
	handler := NewTestHandler(server)

	mcp := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("mcp-ok"))
	})
	server.SetMCPHandler("/mcp", mcp)

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/mcp", nil))
	if recorder.Code != http.StatusOK || recorder.Body.String() != "mcp-ok" {
		t.Fatalf("late mount not applied: status=%d body=%q", recorder.Code, recorder.Body.String())
	}

	// 改路径后旧路径必须回到兑底行为，新路径生效。
	server.SetMCPHandler("/mcp2", mcp)
	old := httptest.NewRecorder()
	handler.ServeHTTP(old, httptest.NewRequest(http.MethodPost, "/mcp", nil))
	if old.Code != http.StatusServiceUnavailable {
		t.Fatalf("old path status = %d, want 503 from the CDP fallback", old.Code)
	}
	fresh := httptest.NewRecorder()
	handler.ServeHTTP(fresh, httptest.NewRequest(http.MethodPost, "/mcp2", nil))
	if fresh.Code != http.StatusOK {
		t.Fatalf("new path status = %d, want 200", fresh.Code)
	}

	// 卸载后必须真的不可访问，避免“关掉开关仍然开放”。
	server.SetMCPHandler("", nil)
	unmounted := httptest.NewRecorder()
	handler.ServeHTTP(unmounted, httptest.NewRequest(http.MethodPost, "/mcp2", nil))
	if unmounted.Code != http.StatusServiceUnavailable {
		t.Fatalf("unmounted status = %d, want 503", unmounted.Code)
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
