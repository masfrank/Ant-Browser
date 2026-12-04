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

// Provider 是 MCP 工具依赖的全部能力。
type Provider interface {
	InstanceProvider
}

// 编译期确认 LaunchServer 满足能力接口，避免签名漂移后才发现。
var _ Provider = (*launchcode.LaunchServer)(nil)
