package mcpserver

import (
	"time"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/launchcode"
)

// 能力接口按域拆分，方便测试只实现用得到的那部分。
// 这些签名与 launchcode 的协议无关门面（service_facade.go）保持一致，
// *launchcode.LaunchServer 天然满足，无需适配层。

// InstanceProvider 提供实例与运行时会话能力。
type InstanceProvider interface {
	ListProfiles() ([]browser.Profile, error)
	FindProfiles(selector launchcode.LaunchSelector) ([]browser.Profile, error)
	FindProfile(selector launchcode.LaunchSelector) (*browser.Profile, error)
	CreateProfile(input browser.ProfileInput, requestedCode string) (*browser.Profile, string, error)
	UpdateProfile(profileID string, input browser.ProfileInput, requestedCode string) (*browser.Profile, string, error)
	DeleteProfile(profileID string) error
	StartProfile(selector launchcode.LaunchSelector, params launchcode.LaunchRequestParams) (*browser.Profile, string, error)
	StopProfile(profileID string) (*browser.Profile, error)
	StatusProfile(profileID string) (*browser.Profile, error)
	OpenRuntimeSession(selector launchcode.LaunchSelector, params launchcode.LaunchRequestParams, timeout time.Duration) (*launchcode.RuntimeSession, error)
	ActiveRuntimeSession() (*launchcode.RuntimeSession, error)
	// ProfileCDPURL 返回实例专属的 CDP 入口地址，客户端可各自连接自己的窗口。
	ProfileCDPURL(profileID string) string
}

// TabView 是一个标签页的精简描述。
type TabView struct {
	TabID string `json:"tabId"`
	URL   string `json:"url,omitempty"`
	Title string `json:"title,omitempty"`
}

// PageSnapshot 是页面内容摘要。
type PageSnapshot struct {
	URL       string `json:"url"`
	Title     string `json:"title"`
	Text      string `json:"text"`
	Truncated bool   `json:"truncated,omitempty"`
}

// PageProvider 提供在指定实例窗口内驱页面的能力。
//
// 每个方法都按 profileID 隔离：实现方必须操作该实例自己的调试端口，
// 不能回落到「当前活动实例」，否则多客户端会互相抢窗口。
type PageProvider interface {
	PageTabs(profileID string) ([]TabView, error)
	PageOpen(profileID string, url string) (TabView, error)
	PageSnapshot(profileID string, tabID string) (PageSnapshot, error)
	PageEval(profileID string, tabID string, expression string) (any, error)
	PageClick(profileID string, tabID string, selector string) (bool, error)
	PageType(profileID string, tabID string, selector string, text string) (bool, error)
}

// Provider 是 MCP 工具依赖的实例能力。
type Provider interface {
	InstanceProvider
}

// 编译期确认 LaunchServer 满足实例能力接口，避免签名漂移后才发现。
var _ Provider = (*launchcode.LaunchServer)(nil)
