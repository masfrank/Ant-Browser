package backend

import (
	"strings"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/config"
)

// 分组连接栈解析的单一入口。
//
// 之前全应用只有一处全局 default_connector_type，导致同一池子里协议能力不同的
// 分组无法各用各的连接栈：把全局切到 mihomo 会连带影响所有节点，切回来又会让
// ss+obfs 这类 mihomo-only 节点全部失效。所有决定内核的调用点都必须走这里，
// 否则“按分组设置内核”只是配置里的一行装饰。

// connectorTypeForGroupName 返回分组的生效连接栈（分组覆盖优先，其次全局默认）。
func (a *App) connectorTypeForGroupName(group string) string {
	if a == nil || a.config == nil {
		return config.BrowserConnectorXray
	}
	return config.BrowserConnectorForGroup(a.config, browser.NormalizeProxyGroupName(group))
}

// connectorTypeForProxyRecord 返回单条代理记录的生效连接栈。
func (a *App) connectorTypeForProxyRecord(p BrowserProxy) string {
	return a.connectorTypeForGroupName(p.GroupName)
}

// connectorTypeForProxy 按代理 ID 查找记录并解析连接栈。
// 找不到记录（已删除、虚拟分组 ID、临时直连）时回落全局默认。
func (a *App) connectorTypeForProxy(proxies []BrowserProxy, proxyID string) string {
	if strings.TrimSpace(proxyID) == "" {
		return a.defaultProxyConnectorType()
	}
	for _, item := range proxies {
		if strings.EqualFold(strings.TrimSpace(item.ProxyId), strings.TrimSpace(proxyID)) {
			return a.connectorTypeForProxyRecord(item)
		}
	}
	return a.defaultProxyConnectorType()
}

// connectorTypeForProxyConfig 在没有 proxyId 时按配置文本反查记录，再解析连接栈。
// 临时代理（proxyId 为空、只有配置）依赖这条路径，否则会误用全局默认。
func (a *App) connectorTypeForProxyConfig(proxies []BrowserProxy, proxyID string, proxyConfig string) string {
	if strings.TrimSpace(proxyID) != "" {
		return a.connectorTypeForProxy(proxies, proxyID)
	}
	src := strings.TrimSpace(proxyConfig)
	if src == "" {
		return a.defaultProxyConnectorType()
	}
	for _, item := range proxies {
		if strings.TrimSpace(item.ProxyConfig) == src {
			return a.connectorTypeForProxyRecord(item)
		}
	}
	return a.defaultProxyConnectorType()
}

// connectorTypeForSpeedTarget 虚拟分组先映射到成员，再按成员所属分组解析连接栈。
// 虚拟分组本身不在 browser_proxies 里，直接按 ID 查会落回全局默认。
// 注意先查真实代理：批量测速时每个节点都会走这里，无谓的虚拟分组查询会拖慢整批。
func (a *App) connectorTypeForSpeedTarget(proxies []BrowserProxy, proxyID string) string {
	proxyID = strings.TrimSpace(proxyID)
	for _, item := range proxies {
		if strings.EqualFold(strings.TrimSpace(item.ProxyId), proxyID) {
			return a.connectorTypeForProxyRecord(item)
		}
	}
	if memberID, _, picked := a.resolveVirtualGroupProxyTarget(proxyID, proxies); picked {
		return a.connectorTypeForProxy(proxies, memberID)
	}
	return a.defaultProxyConnectorType()
}

// proxyGroupConnectorOverrides 返回当前分组连接栈覆盖的副本，避免调用方改到配置本体。
func (a *App) proxyGroupConnectorOverrides() map[string]string {
	if a == nil || a.config == nil || len(a.config.Browser.ProxyGroupConnectors) == 0 {
		return map[string]string{}
	}
	out := make(map[string]string, len(a.config.Browser.ProxyGroupConnectors))
	for key, value := range a.config.Browser.ProxyGroupConnectors {
		out[key] = value
	}
	return out
}
