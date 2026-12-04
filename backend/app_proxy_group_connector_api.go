package backend

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"ant-chrome/backend/internal/config"
	"ant-chrome/backend/internal/logger"
	"ant-chrome/backend/internal/proxy"
)

// 分组连接栈：把“用哪个内核栈”从全局设置下放到代理分组。
//
// 背景：ss+obfs 这类节点只有 mihomo 能跑，hysteria2/tuic 在 xray 组合栈里由
// sing-box 承接，两者不可能同时用一个全局栈满足。分组级覆盖让每个分组各用
// 各的栈，同时保留全局默认作为兜底。
//
// “确实生效”在本文件里被拆成四件事，缺一不可：
//  1. 规范化后落盘，并回读磁盘确认值真的写进去了；
//  2. 按新栈重新解析每个节点，逐条报告能不能被解析；
//  3. 清掉与目标栈冲突的节点级内核指定（否则那个节点永远解析失败）；
//  4. 可选深验证：真的把内核进程拉起来，报告实际使用的内核。

// ProxyGroupConnectorState 分组连接栈的当前状态。
type ProxyGroupConnectorState struct {
	GroupName          string `json:"groupName"`
	OverrideConnector  string `json:"overrideConnector"`  // 空表示跟随全局
	EffectiveConnector string `json:"effectiveConnector"` // 实际生效的连接栈
	Inherited          bool   `json:"inherited"`
	ProxyCount         int    `json:"proxyCount"`
	CompatibleCount    int    `json:"compatibleCount"`
	IncompatibleCount  int    `json:"incompatibleCount"`
}

// ProxyGroupConnectorGroupResult 单个分组的验证结果。
type ProxyGroupConnectorGroupResult struct {
	GroupName         string         `json:"groupName"`
	Connector         string         `json:"connector"`
	ProxyCount        int            `json:"proxyCount"`
	CompatibleCount   int            `json:"compatibleCount"`
	IncompatibleCount int            `json:"incompatibleCount"`
	EngineCounts      map[string]int `json:"engineCounts"`
	Failures          []string       `json:"failures"`
	DeepChecked       int            `json:"deepChecked"`
	DeepFailures      []string       `json:"deepFailures"`
}

// ProxyGroupConnectorApplyResult 保存 / 验证的统一结果。
type ProxyGroupConnectorApplyResult struct {
	Saved            map[string]string                `json:"saved"`
	Persisted        bool                             `json:"persisted"`
	PersistVerified  bool                             `json:"persistVerified"`
	ClearedKernels   int                              `json:"clearedKernels"`
	ClearedProxyIDs  []string                         `json:"clearedProxyIds"`
	Groups           []ProxyGroupConnectorGroupResult `json:"groups"`
	Warnings         []string                         `json:"warnings"`
	VerifiedAt       string                           `json:"verifiedAt"`
	DeepVerified     bool                             `json:"deepVerified"`
	AllGroupsApplied bool                             `json:"allGroupsApplied"`
}

const deepVerifyLimitPerGroup = 2

// BrowserProxyGroupConnectors 返回全部分组的连接栈状态（含未覆盖的分组）。
func (a *App) BrowserProxyGroupConnectors() []ProxyGroupConnectorState {
	if a == nil || a.config == nil {
		return []ProxyGroupConnectorState{}
	}
	proxies := a.getLatestProxies()
	overrides := a.proxyGroupConnectorOverrides()
	states := make([]ProxyGroupConnectorState, 0, len(overrides)+4)
	for _, group := range a.knownProxyGroupNames(proxies, overrides) {
		connector := config.BrowserConnectorForGroup(a.config, group)
		override, hasOverride := config.LookupProxyGroupConnector(overrides, group)
		state := ProxyGroupConnectorState{
			GroupName:          group,
			EffectiveConnector: connector,
			Inherited:          !hasOverride,
		}
		if hasOverride {
			state.OverrideConnector = override
		}
		for _, item := range proxies {
			if !strings.EqualFold(strings.TrimSpace(item.GroupName), group) {
				continue
			}
			state.ProxyCount++
			if _, err := proxy.ResolveProxyKernelForConnector(item.ProxyConfig, proxies, item.ProxyId, connector); err != nil {
				state.IncompatibleCount++
			} else {
				state.CompatibleCount++
			}
		}
		states = append(states, state)
	}
	return states
}

// SaveBrowserProxyGroupConnectors 保存分组连接栈，并当场验证是否真的生效。
// overrides 为完整映射：未出现的分组表示跟随全局。
func (a *App) SaveBrowserProxyGroupConnectors(overrides map[string]string) (ProxyGroupConnectorApplyResult, error) {
	log := logger.New("ProxyConnector")
	result := ProxyGroupConnectorApplyResult{Saved: map[string]string{}}
	var persistWarnings []string
	if a == nil || a.config == nil {
		return result, fmt.Errorf("应用配置未初始化")
	}

	normalized := config.NormalizeProxyGroupConnectors(overrides)
	previous := a.proxyGroupConnectorOverrides()
	a.config.Browser.ProxyGroupConnectors = normalized
	if err := a.config.Save(a.resolveAppPath("config.yaml")); err != nil {
		// 落盘失败必须回滚内存，避免内存与磁盘不一致导致“看起来生效了”。
		a.config.Browser.ProxyGroupConnectors = previous
		return result, fmt.Errorf("分组连接栈保存失败: %w", err)
	}
	result.Persisted = true
	result.Saved = a.proxyGroupConnectorOverrides()

	// 回读磁盘：证明值确实写进了配置文件，而不是只改了内存。
	result.PersistVerified, persistWarnings = a.verifyPersistedConnectors(result.Saved)
	result.Warnings = append(result.Warnings, persistWarnings...)

	cleared, clearedIDs, warnings := a.clearConflictingPreferredKernels(normalized)
	result.ClearedKernels = cleared
	result.ClearedProxyIDs = clearedIDs
	result.Warnings = append(result.Warnings, warnings...)

	// 分组栈变化后，旧栈的健康状态不再可信：只清运行时派生状态，历史测速结果保留。
	if !sameConnectorMap(previous, normalized) {
		if err := a.invalidateProxyConnectorRuntimeState(); err != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("旧连接栈健康状态清理失败: %v", err))
		}
	}

	verify := a.verifyGroupConnectors(a.affectedGroupNames(previous, normalized), false)
	result.Groups = verify.Groups
	result.VerifiedAt = verify.VerifiedAt
	result.AllGroupsApplied = verify.AllGroupsApplied
	result.DeepVerified = false
	result.Warnings = append(result.Warnings, verify.Warnings...)

	log.Info("分组连接栈已保存并验证",
		logger.F("saved_groups", len(result.Saved)),
		logger.F("persist_verified", result.PersistVerified),
		logger.F("cleared_kernels", result.ClearedKernels),
		logger.F("all_applied", result.AllGroupsApplied),
	)
	return result, nil
}

// VerifyBrowserProxyGroupConnectors 重新验证指定分组（空表示全部分组）。
// deep=true 时会真的启动内核进程，确认内核能被拉起。
func (a *App) VerifyBrowserProxyGroupConnectors(groups []string, deep bool) ProxyGroupConnectorApplyResult {
	result := ProxyGroupConnectorApplyResult{Saved: a.proxyGroupConnectorOverrides(), Persisted: true}
	// 单独验证也要先证明磁盘上的配置和内存一致，否则“生效”只是内存里的幻觉。
	result.PersistVerified, result.Warnings = a.verifyPersistedConnectors(result.Saved)
	targets := groups
	if len(targets) == 0 {
		targets = a.knownProxyGroupNames(a.getLatestProxies(), result.Saved)
	}
	verify := a.verifyGroupConnectors(targets, deep)
	result.Groups = verify.Groups
	result.VerifiedAt = verify.VerifiedAt
	result.DeepVerified = verify.DeepVerified
	result.AllGroupsApplied = verify.AllGroupsApplied
	result.Warnings = append(result.Warnings, verify.Warnings...)
	return result
}

// verifyPersistedConnectors 重新从磁盘加载配置，确认分组覆盖真的写进去了。
func (a *App) verifyPersistedConnectors(expected map[string]string) (bool, []string) {
	loaded, err := config.Load(a.resolveAppPath("config.yaml"))
	if err != nil {
		return false, []string{fmt.Sprintf("配置回读失败，无法确认已持久化: %v", err)}
	}
	if !sameConnectorMap(loaded.Browser.ProxyGroupConnectors, expected) {
		return false, []string{"配置回读与保存内容不一致，请检查 config.yaml 是否被其他进程覆盖"}
	}
	return true, nil
}

func (a *App) verifyGroupConnectors(groups []string, deep bool) ProxyGroupConnectorApplyResult {
	result := ProxyGroupConnectorApplyResult{
		Saved:        a.proxyGroupConnectorOverrides(),
		Persisted:    true,
		DeepVerified: deep,
		VerifiedAt:   time.Now().Format(time.RFC3339),
	}
	proxies := a.getLatestProxies()
	allApplied := true
	for _, group := range groups {
		connector := config.BrowserConnectorForGroup(a.config, group)
		entry := ProxyGroupConnectorGroupResult{
			GroupName:    group,
			Connector:    connector,
			EngineCounts: map[string]int{},
		}
		members := make([]BrowserProxy, 0, 8)
		for _, item := range proxies {
			if strings.EqualFold(strings.TrimSpace(item.GroupName), group) {
				members = append(members, item)
			}
		}
		entry.ProxyCount = len(members)
		compatible := make([]BrowserProxy, 0, len(members))
		for _, item := range members {
			resolution, err := proxy.ResolveProxyKernelForConnector(item.ProxyConfig, proxies, item.ProxyId, connector)
			if err != nil {
				entry.IncompatibleCount++
				if len(entry.Failures) < 3 {
					entry.Failures = append(entry.Failures, fmt.Sprintf("%s：%s", proxyLabel(item), err.Error()))
				}
				continue
			}
			entry.CompatibleCount++
			entry.EngineCounts[resolution.Kernel]++
			compatible = append(compatible, item)
		}
		if deep {
			for _, item := range compatible {
				if entry.DeepChecked >= deepVerifyLimitPerGroup {
					break
				}
				entry.DeepChecked++
				warm := a.warmupProxyBridge(item.ProxyId, "", proxies)
				if !warm.Ok {
					entry.DeepFailures = append(entry.DeepFailures, fmt.Sprintf("%s：%s", proxyLabel(item), warm.Error))
				}
			}
		}
		if entry.IncompatibleCount > 0 || len(entry.DeepFailures) > 0 {
			allApplied = false
		}
		result.Groups = append(result.Groups, entry)
	}
	result.AllGroupsApplied = allApplied
	return result
}

// clearConflictingPreferredKernels 清空与分组目标栈冲突的节点级内核指定。
// 不清的话这些节点会一直报“代理指定内核 x 不属于当前连接栈”，看起来像设置没生效。
func (a *App) clearConflictingPreferredKernels(overrides map[string]string) (int, []string, []string) {
	if a == nil || a.config == nil || a.browserMgr == nil || a.browserMgr.ProxyDAO == nil {
		return 0, nil, []string{"代理存储不可用，跳过节点内核冲突清理"}
	}
	updater, ok := a.browserMgr.ProxyDAO.(interface {
		UpdatePreferredKernel(string, string) error
	})
	if !ok {
		return 0, nil, []string{"当前代理存储不支持修改节点内核指定，冲突项需手动处理"}
	}
	proxies := a.getLatestProxies()
	clearedIDs := make([]string, 0)
	warnings := make([]string, 0)
	for _, item := range proxies {
		if strings.TrimSpace(item.PreferredKernel) == "" {
			continue
		}
		connector := config.BrowserConnectorForGroup(a.config, item.GroupName)
		if _, err := proxy.ResolveProxyKernelForConnector(item.ProxyConfig, proxies, item.ProxyId, connector); err == nil {
			continue
		}
		// 清空前先确认清空后确实能解析，避免把本来就有问题的节点算成“已修复”。
		item.PreferredKernel = ""
		retry := make([]BrowserProxy, 0, len(proxies))
		for _, candidate := range proxies {
			if strings.EqualFold(candidate.ProxyId, item.ProxyId) {
				candidate.PreferredKernel = ""
			}
			retry = append(retry, candidate)
		}
		if _, err := proxy.ResolveProxyKernelForConnector(item.ProxyConfig, retry, item.ProxyId, connector); err != nil {
			warnings = append(warnings, fmt.Sprintf("%s 仍无法在当前连接栈解析：%s", proxyLabel(item), err.Error()))
			continue
		}
		if err := updater.UpdatePreferredKernel(item.ProxyId, ""); err != nil {
			warnings = append(warnings, fmt.Sprintf("%s 节点内核指定清理失败：%v", proxyLabel(item), err))
			continue
		}
		clearedIDs = append(clearedIDs, item.ProxyId)
	}
	if len(clearedIDs) > 0 {
		if err := a.loadProxies(); err != nil {
			warnings = append(warnings, fmt.Sprintf("代理列表刷新失败，界面可能仍显示旧内核指定: %v", err))
		}
	}
	return len(clearedIDs), clearedIDs, warnings
}

// affectedGroupNames 返回受本次变更影响的分组（新增、删除、改值）。
func (a *App) affectedGroupNames(previous map[string]string, next map[string]string) []string {
	seen := map[string]struct{}{}
	for key, value := range previous {
		if other, ok := next[key]; !ok || !strings.EqualFold(other, value) {
			seen[key] = struct{}{}
		}
	}
	for key, value := range next {
		if other, ok := previous[key]; !ok || !strings.EqualFold(other, value) {
			seen[key] = struct{}{}
		}
	}
	if len(seen) == 0 {
		// 没有实际变化时，仍然验证一次当前生效结果，避免用户以为“点了就生效了”。
		return a.knownProxyGroupNames(a.getLatestProxies(), next)
	}
	groups := make([]string, 0, len(seen))
	for key := range seen {
		groups = append(groups, key)
	}
	sort.Strings(groups)
	return groups
}

// knownProxyGroupNames 汇总数据库里的分组、配置覆盖里的分组与节点实际分组。
func (a *App) knownProxyGroupNames(proxies []BrowserProxy, overrides map[string]string) []string {
	seen := map[string]struct{}{}
	add := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" {
			return
		}
		if _, exists := seen[strings.ToLower(name)]; exists {
			return
		}
		seen[strings.ToLower(name)] = struct{}{}
	}
	if a != nil && a.browserMgr != nil && a.browserMgr.ProxyDAO != nil {
		if groups, err := a.browserMgr.ProxyDAO.ListGroups(); err == nil {
			for _, group := range groups {
				add(group)
			}
		}
	}
	for _, item := range proxies {
		add(item.GroupName)
	}
	for key := range overrides {
		add(key)
	}
	names := make([]string, 0, len(seen))
	for _, item := range proxies {
		name := strings.TrimSpace(item.GroupName)
		if name == "" {
			continue
		}
		if _, exists := seen[strings.ToLower(name)]; exists {
			names = append(names, name)
			delete(seen, strings.ToLower(name))
		}
	}
	for key := range overrides {
		name := strings.TrimSpace(key)
		if _, exists := seen[strings.ToLower(name)]; exists {
			names = append(names, name)
			delete(seen, strings.ToLower(name))
		}
	}
	for name := range seen {
		names = append(names, name)
	}
	sort.SliceStable(names, func(i, j int) bool {
		return strings.ToLower(names[i]) < strings.ToLower(names[j])
	})
	return names
}

func sameConnectorMap(left map[string]string, right map[string]string) bool {
	left = config.NormalizeProxyGroupConnectors(left)
	right = config.NormalizeProxyGroupConnectors(right)
	if len(left) != len(right) {
		return false
	}
	for key, value := range left {
		other, ok := right[key]
		if !ok || !strings.EqualFold(other, value) {
			return false
		}
	}
	return true
}

func proxyLabel(item BrowserProxy) string {
	if name := strings.TrimSpace(item.ProxyName); name != "" {
		return name
	}
	return strings.TrimSpace(item.ProxyId)
}
