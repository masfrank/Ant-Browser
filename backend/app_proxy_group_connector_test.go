package backend

import (
	"path/filepath"
	"testing"
	"time"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/config"
	"ant-chrome/backend/internal/database"
	"ant-chrome/backend/internal/proxy"
)

const ssObfsNodeYAML = `- cipher: aes-128-gcm
  name: flower-us
  password: secret
  plugin: obfs
  plugin-opts:
    host: cdn.example.com
    mode: http
  port: 10051
  server: node.example.com
  type: ss
  udp: false
`

func newGroupConnectorTestApp(t *testing.T) (*App, *browser.SQLiteProxyDAO) {
	t.Helper()
	db, err := database.NewDB(filepath.Join(t.TempDir(), "group-connector.db"))
	if err != nil {
		t.Fatalf("NewDB returned error: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(); err != nil {
		t.Fatalf("Migrate returned error: %v", err)
	}

	app := NewApp(t.TempDir())
	app.config = config.DefaultConfig()
	app.config.Browser.DefaultConnectorType = config.BrowserConnectorXray
	app.browserMgr = browser.NewManager(app.config, app.appRoot)
	storage := browser.NewSQLiteProxyDAO(db.GetConn())
	app.browserMgr.ProxyDAO = storage
	app.browserMgr.ProxyVirtualGroupMemberStateDAO = browser.NewSQLiteProxyVirtualGroupMemberStateDAO(db.GetConn())
	t.Cleanup(app.stopSpeedScheduler)
	return app, storage
}

func seedGroupConnectorProxies(t *testing.T, storage *browser.SQLiteProxyDAO) {
	t.Helper()
	proxies := []browser.Proxy{
		{
			ProxyId:     "flower-us",
			ProxyName:   "flower-us",
			ProxyConfig: ssObfsNodeYAML,
			GroupName:   "FlowerHUB",
		},
		{
			ProxyId:     "webshare-am",
			ProxyName:   "webshare-am",
			ProxyConfig: "socks5://user:pw@127.0.0.1:1080",
			GroupName:   "Webshare",
		},
	}
	for _, item := range proxies {
		if err := storage.Upsert(item); err != nil {
			t.Fatalf("Upsert proxy returned error: %v", err)
		}
	}
}

func TestGroupConnectorOverridesResolutionPerGroup(t *testing.T) {
	app, storage := newGroupConnectorTestApp(t)
	seedGroupConnectorProxies(t, storage)
	app.config.Browser.ProxyGroupConnectors = map[string]string{"FlowerHUB": config.BrowserConnectorMihomo}
	proxies := app.getLatestProxies()

	if got := app.connectorTypeForProxy(proxies, "flower-us"); got != config.BrowserConnectorMihomo {
		t.Fatalf("FlowerHUB connector = %q, want mihomo", got)
	}
	// 未覆盖的分组必须继续跟随全局默认，不能被覆盖污染。
	if got := app.connectorTypeForProxy(proxies, "webshare-am"); got != config.BrowserConnectorXray {
		t.Fatalf("Webshare connector = %q, want xray", got)
	}

	// 分组覆盖生效后，ss+obfs 必须能解析到 mihomo；用全局栈则仍然拒绝。
	resolution, err := proxy.ResolveProxyKernelForConnector(ssObfsNodeYAML, proxies, "flower-us", app.connectorTypeForProxy(proxies, "flower-us"))
	if err != nil {
		t.Fatalf("resolve under group connector returned error: %v", err)
	}
	if resolution.Kernel != proxy.ProxyKernelMihomo {
		t.Fatalf("kernel = %q, want mihomo", resolution.Kernel)
	}
	if _, err := proxy.ResolveProxyKernelForConnector(ssObfsNodeYAML, proxies, "flower-us", config.BrowserConnectorXray); err == nil {
		t.Fatal("global xray stack should still reject ss+obfs node")
	}
}

func TestSaveGroupConnectorsPersistsAndVerifies(t *testing.T) {
	app, storage := newGroupConnectorTestApp(t)
	seedGroupConnectorProxies(t, storage)

	result, err := app.SaveBrowserProxyGroupConnectors(map[string]string{"FlowerHUB": "mihomo"})
	if err != nil {
		t.Fatalf("SaveBrowserProxyGroupConnectors returned error: %v", err)
	}
	if !result.Persisted {
		t.Fatal("result.Persisted = false, want true")
	}
	if !result.PersistVerified {
		t.Fatalf("result.PersistVerified = false, want true (warnings: %v)", result.Warnings)
	}
	// 回读磁盘必须真的带上分组覆盖。
	reloaded, err := config.Load(app.resolveAppPath("config.yaml"))
	if err != nil {
		t.Fatalf("reload config returned error: %v", err)
	}
	if got := reloaded.Browser.ProxyGroupConnectors["FlowerHUB"]; got != config.BrowserConnectorMihomo {
		t.Fatalf("persisted override = %q, want mihomo", got)
	}

	found := false
	for _, group := range result.Groups {
		if group.GroupName != "FlowerHUB" {
			continue
		}
		found = true
		if group.Connector != config.BrowserConnectorMihomo {
			t.Fatalf("verified connector = %q, want mihomo", group.Connector)
		}
		if group.CompatibleCount != 1 || group.IncompatibleCount != 0 {
			t.Fatalf("compatible/incompatible = %d/%d, want 1/0", group.CompatibleCount, group.IncompatibleCount)
		}
	}
	if !found {
		t.Fatal("verification result has no FlowerHUB group")
	}
}

func TestSaveGroupConnectorsClearsConflictingPreferredKernel(t *testing.T) {
	app, storage := newGroupConnectorTestApp(t)
	seedGroupConnectorProxies(t, storage)
	// 节点级指定 xray，与分组目标 mihomo 冲突：不清就没法生效。
	if err := storage.UpdatePreferredKernel("flower-us", config.BrowserConnectorXray); err != nil {
		t.Fatalf("UpdatePreferredKernel returned error: %v", err)
	}

	result, err := app.SaveBrowserProxyGroupConnectors(map[string]string{"FlowerHUB": "mihomo"})
	if err != nil {
		t.Fatalf("SaveBrowserProxyGroupConnectors returned error: %v", err)
	}
	if result.ClearedKernels != 1 {
		t.Fatalf("ClearedKernels = %d, want 1 (warnings: %v)", result.ClearedKernels, result.Warnings)
	}

	rows, err := storage.List()
	if err != nil {
		t.Fatalf("List returned error: %v", err)
	}
	for _, row := range rows {
		if row.ProxyId == "flower-us" && row.PreferredKernel != "" {
			t.Fatalf("preferred kernel = %q, want cleared", row.PreferredKernel)
		}
	}
}

func TestDynamicCandidatesAcceptResultFromOtherGroupStack(t *testing.T) {
	// 同一个池子里，mihomo 分组的测速结果不能被全局 xray 栈误判为失效。
	app, storage := newGroupConnectorTestApp(t)
	seedGroupConnectorProxies(t, storage)
	app.config.Browser.ProxyGroupConnectors = map[string]string{"FlowerHUB": config.BrowserConnectorMihomo}
	proxies := app.getLatestProxies()
	for index := range proxies {
		if proxies[index].ProxyId != "flower-us" {
			continue
		}
		proxies[index].LastTestOk = true
		proxies[index].LastLatencyMs = 120
		proxies[index].LastTestConnectorType = config.BrowserConnectorMihomo
		proxies[index].LastTestedAt = time.Now().Format(time.RFC3339)
	}
	candidates := selectDynamicBrowserProxyCandidates(proxies, "FlowerHUB", defaultDynamicProxyMaxTestAge, app.connectorTypeForProxyRecord)
	if len(candidates) != 1 || candidates[0].ProxyId != "flower-us" {
		t.Fatalf("candidates = %#v, want [flower-us]", candidates)
	}
}

func TestNormalizeProxyGroupConnectorsDropsInvalidEntries(t *testing.T) {
	got := config.NormalizeProxyGroupConnectors(map[string]string{
		" FlowerHUB ": "MIHOMO",
		"Webshare":    "clash",
		"socks":       "xray",
		"":            "mihomo",
		"auto-group":  "auto",
		"bogus":       "quic",
	})
	if len(got) != 3 {
		t.Fatalf("normalized map = %#v, want 3 entries", got)
	}
	if got["FlowerHUB"] != config.BrowserConnectorMihomo || got["Webshare"] != config.BrowserConnectorMihomo || got["socks"] != config.BrowserConnectorXray {
		t.Fatalf("normalized values = %#v", got)
	}
}
