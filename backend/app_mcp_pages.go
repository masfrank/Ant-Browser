package backend

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"ant-chrome/backend/internal/mcpserver"
)

// MCP 页面工具的后端实现。
//
// 每个调用都定位到指定实例自己的调试端口，因此多客户端可以同时驱动不同窗口，
// 不依赖「当前活动实例」这个全局状态。CDP 通道复用已有的连接与消息结构，
// 不引入第二套协议实现。

// mcpCDPTarget 是 /json 返回的单个调试目标。
type mcpCDPTarget struct {
	ID                   string `json:"id"`
	Type                 string `json:"type"`
	URL                  string `json:"url"`
	Title                string `json:"title"`
	WebSocketDebuggerUrl string `json:"webSocketDebuggerUrl"`
}

// mcpPageCDPTimeout 是单次页面调用的读超时。
// 页面求值可能触发网络请求，比纯本地命令留更多余量。
const mcpPageCDPTimeout = 15 * time.Second

// mcpProfileDebugPort 返回实例自己的调试端口，未运行或未就绪时给出可操作的提示。
func (a *App) mcpProfileDebugPort(profileID string) (int, error) {
	if a == nil || a.browserMgr == nil {
		return 0, fmt.Errorf("浏览器管理器未初始化")
	}
	profile := a.browserMgr.Profiles[profileID]
	if profile == nil {
		return 0, fmt.Errorf("找不到实例 %s，请先用 ant_instance_list 确认", profileID)
	}
	if !profile.Running || profile.DebugPort <= 0 {
		return 0, fmt.Errorf("实例 %s 未运行，请先调用 ant_instance_start", profileID)
	}
	return profile.DebugPort, nil
}

// mcpListTargets 读取实例的调试目标列表。
func (a *App) mcpListTargets(debugPort int) ([]mcpCDPTarget, error) {
	body, err := cdpGetEndpointBody(debugPort, "/json")
	if err != nil {
		return nil, fmt.Errorf("读取调试目标失败: %w", err)
	}
	var targets []mcpCDPTarget
	if err := json.Unmarshal(body, &targets); err != nil {
		return nil, fmt.Errorf("解析调试目标失败: %w", err)
	}
	return targets, nil
}

// mcpPickTarget 按 tabId 选目标，为空时取第一个页面目标。
func mcpPickTarget(targets []mcpCDPTarget, tabID string) (mcpCDPTarget, error) {
	if id := strings.TrimSpace(tabID); id != "" {
		for _, target := range targets {
			if target.ID == id {
				return target, nil
			}
		}
		return mcpCDPTarget{}, fmt.Errorf("找不到标签页 %s，请先用 ant_page_tabs 查看", id)
	}
	for _, target := range targets {
		if target.Type == "page" && target.WebSocketDebuggerUrl != "" {
			return target, nil
		}
	}
	return mcpCDPTarget{}, fmt.Errorf("实例没有可操作的页面")
}

// mcpCDPCall 在指定目标的 WebSocket 上执行一次 CDP 调用。
//
// 与 cdpCall 的差别：这里按 id 匹配响应并跳过事件消息。
// 页面操作会持续收到事件，只读第一帧会拿到错误的响应。
func (a *App) mcpCDPCall(debugPort int, tabID string, method string, params map[string]any) (map[string]any, error) {
	targets, err := a.mcpListTargets(debugPort)
	if err != nil {
		return nil, err
	}
	target, err := mcpPickTarget(targets, tabID)
	if err != nil {
		return nil, err
	}

	conn, err := cdpDialWebSocket(target.WebSocketDebuggerUrl)
	if err != nil {
		return nil, fmt.Errorf("连接页面调试通道失败: %w", err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(mcpPageCDPTimeout))

	if err := conn.WriteJSON(cdpMessage{Id: 1, Method: method, Params: params}); err != nil {
		return nil, fmt.Errorf("发送 CDP 命令失败: %w", err)
	}

	for {
		var response cdpResponse
		if err := conn.ReadJSON(&response); err != nil {
			return nil, fmt.Errorf("读取 CDP 响应失败: %w", err)
		}
		if response.Id != 1 {
			// 事件消息没有 id，跳过继续等本次调用的响应。
			continue
		}
		if response.Error != nil {
			return nil, fmt.Errorf("CDP 错误: %s", response.Error.Message)
		}
		return response.Result, nil
	}
}

// mcpEvalValue 执行表达式并取回结果值。
func (a *App) mcpEvalValue(debugPort int, tabID string, expression string, awaitPromise bool) (any, error) {
	result, err := a.mcpCDPCall(debugPort, tabID, "Runtime.evaluate", map[string]any{
		"expression":    expression,
		"returnByValue": true,
		"awaitPromise":  awaitPromise,
	})
	if err != nil {
		return nil, err
	}
	if exception, ok := result["exceptionDetails"].(map[string]any); ok && exception != nil {
		if text, ok := exception["text"].(string); ok && strings.TrimSpace(text) != "" {
			return nil, fmt.Errorf("页面执行出错: %s", text)
		}
		return nil, fmt.Errorf("页面执行出错")
	}
	remote, ok := result["result"].(map[string]any)
	if !ok {
		return nil, nil
	}
	return remote["value"], nil
}

// PageTabs 列出实例窗口内的标签页。
func (a *App) PageTabs(profileID string) ([]mcpserver.TabView, error) {
	debugPort, err := a.mcpProfileDebugPort(strings.TrimSpace(profileID))
	if err != nil {
		return nil, err
	}
	targets, err := a.mcpListTargets(debugPort)
	if err != nil {
		return nil, err
	}
	tabs := make([]mcpserver.TabView, 0, len(targets))
	for _, target := range targets {
		if target.Type != "page" {
			continue
		}
		tabs = append(tabs, mcpserver.TabView{TabID: target.ID, URL: target.URL, Title: target.Title})
	}
	return tabs, nil
}

// PageOpen 在实例窗口内打开地址，返回打开后的标签页。
func (a *App) PageOpen(profileID string, url string) (mcpserver.TabView, error) {
	debugPort, err := a.mcpProfileDebugPort(strings.TrimSpace(profileID))
	if err != nil {
		return mcpserver.TabView{}, err
	}
	target := strings.TrimSpace(url)
	if target == "" {
		return mcpserver.TabView{}, fmt.Errorf("url 不能为空")
	}
	// 新建标签页而不是覆盖当前页：多客户端时各自保留自己的页面。
	created, err := a.mcpCDPCall(debugPort, "", "Target.createTarget", map[string]any{"url": target})
	if err != nil {
		// 某些内核对 browser 级命令支持不完整，退回在当前页导航。
		if _, navErr := a.mcpCDPCall(debugPort, "", "Page.navigate", map[string]any{"url": target}); navErr != nil {
			return mcpserver.TabView{}, navErr
		}
		return mcpserver.TabView{URL: target}, nil
	}
	tabID, _ := created["targetId"].(string)
	// 回读一次，拿到标题等运行态信息。
	if tabs, listErr := a.PageTabs(profileID); listErr == nil {
		for _, tab := range tabs {
			if tab.TabID == tabID {
				return tab, nil
			}
		}
	}
	return mcpserver.TabView{TabID: tabID, URL: target}, nil
}

// PageSnapshot 返回页面地址、标题与可见文本摘要。
func (a *App) PageSnapshot(profileID string, tabID string) (mcpserver.PageSnapshot, error) {
	debugPort, err := a.mcpProfileDebugPort(strings.TrimSpace(profileID))
	if err != nil {
		return mcpserver.PageSnapshot{}, err
	}
	value, err := a.mcpEvalValue(debugPort, tabID, `(() => {
		const text = (document.body ? document.body.innerText : '').replace(/\s+/g, ' ').trim();
		return { url: location.href, title: document.title, text };
	})()`, false)
	if err != nil {
		return mcpserver.PageSnapshot{}, err
	}
	snapshot := mcpserver.PageSnapshot{}
	if payload, ok := value.(map[string]any); ok {
		snapshot.URL, _ = payload["url"].(string)
		snapshot.Title, _ = payload["title"].(string)
		snapshot.Text, _ = payload["text"].(string)
	}
	// 摘要限制长度：整页文本会把模型上下文吃满。
	const limit = 4000
	if len(snapshot.Text) > limit {
		snapshot.Text = snapshot.Text[:limit]
		snapshot.Truncated = true
	}
	return snapshot, nil
}

// PageEval 在页面里执行表达式。
func (a *App) PageEval(profileID string, tabID string, expression string) (any, error) {
	debugPort, err := a.mcpProfileDebugPort(strings.TrimSpace(profileID))
	if err != nil {
		return nil, err
	}
	return a.mcpEvalValue(debugPort, tabID, expression, true)
}

// PageClick 点击选择器命中的第一个元素。
func (a *App) PageClick(profileID string, tabID string, selector string) (bool, error) {
	debugPort, err := a.mcpProfileDebugPort(strings.TrimSpace(profileID))
	if err != nil {
		return false, err
	}
	expression := fmt.Sprintf(`(() => {
		const el = document.querySelector(%s);
		if (!el) return false;
		el.click();
		return true;
	})()`, jsStringLiteral(selector))
	value, err := a.mcpEvalValue(debugPort, tabID, expression, false)
	if err != nil {
		return false, err
	}
	clicked, _ := value.(bool)
	return clicked, nil
}

// PageType 向输入框填值并派发 input/change 事件。
func (a *App) PageType(profileID string, tabID string, selector string, text string) (bool, error) {
	debugPort, err := a.mcpProfileDebugPort(strings.TrimSpace(profileID))
	if err != nil {
		return false, err
	}
	expression := fmt.Sprintf(`(() => {
		const el = document.querySelector(%s);
		if (!el) return false;
		el.focus();
		el.value = %s;
		el.dispatchEvent(new Event('input', { bubbles: true }));
		el.dispatchEvent(new Event('change', { bubbles: true }));
		return true;
	})()`, jsStringLiteral(selector), jsStringLiteral(text))
	value, err := a.mcpEvalValue(debugPort, tabID, expression, false)
	if err != nil {
		return false, err
	}
	typed, _ := value.(bool)
	return typed, nil
}

// jsStringLiteral 把字符串安全地嵌进 JS 表达式。
// 用 json 编码即可覆盖引号、换行与控制字符。
func jsStringLiteral(value string) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return `""`
	}
	return string(encoded)
}
