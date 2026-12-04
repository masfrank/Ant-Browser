package launchcode

import (
	"net/http"
	"strings"
	"time"

	"ant-chrome/backend/internal/browser"
)

// 本文件是 LaunchServer 的协议无关服务门面。
//
// 现有 /api/* handler 把「解码 -> 校验 -> 执行 -> 写 JSON」耦合在一起，
// 非 HTTP 的调用方（例如 MCP）无法复用同一套业务逻辑。
// 这里只做纯增量封装：导出能力，不改任何既有 handler 行为，
// 因此 /api/* 的响应保持逐字节不变。

// ServiceError 表示一次服务调用失败，同时携带原始 HTTP 状态码。
// 保留状态码是为了让不同协议的调用方各自决定如何映射，
// 而不是在这一层就把语义压扁。
type ServiceError struct {
	Status  int
	Message string
}

func (e *ServiceError) Error() string {
	return e.Message
}

// NotFound 用于调用方区分「目标不存在」和其他失败。
func (e *ServiceError) NotFound() bool {
	return e.Status == http.StatusNotFound
}

// Ambiguous 表示 selector 命中多个实例且未声明 matchMode=first。
func (e *ServiceError) Ambiguous() bool {
	return e.Status == http.StatusConflict
}

// Unavailable 表示所需能力未注入（宿主未实现对应接口）。
func (e *ServiceError) Unavailable() bool {
	return e.Status == http.StatusServiceUnavailable
}

func newServiceError(status int, message string) *ServiceError {
	if strings.TrimSpace(message) == "" {
		message = http.StatusText(status)
	}
	if status <= 0 {
		status = http.StatusInternalServerError
	}
	return &ServiceError{Status: status, Message: message}
}

// serviceErrorFrom 把内部惯用的 (status, errMsg) 约定转换为 error。
// errMsg 为空表示成功。
func serviceErrorFrom(status int, errMsg string) error {
	if errMsg == "" {
		return nil
	}
	return newServiceError(status, errMsg)
}

// RuntimeSession 描述一次实例接管会话的结果。
type RuntimeSession struct {
	Profile *browser.Profile
	// Ready 为 true 表示 CDP 已可接管，可直接使用 CDPURL。
	Ready bool
	// LaunchCode 是本次解析到的快捷启动码。
	LaunchCode string
	// CDPURL 是统一 CDP 入口地址，Ready 为 false 时为空。
	CDPURL string
}

// ---------------------------------------------------------------------------
// 实例
// ---------------------------------------------------------------------------

// ListProfiles 返回全部实例快照。
func (s *LaunchServer) ListProfiles() ([]browser.Profile, error) {
	profiles, status, errMsg := s.listProfiles()
	if err := serviceErrorFrom(status, errMsg); err != nil {
		return nil, err
	}
	return profiles, nil
}

// FindProfiles 按 selector 返回匹配的实例列表。
func (s *LaunchServer) FindProfiles(selector LaunchSelector) ([]browser.Profile, error) {
	profiles, status, errMsg := s.findProfilesBySelector(selector)
	if err := serviceErrorFrom(status, errMsg); err != nil {
		return nil, err
	}
	return profiles, nil
}

// FindProfile 按 selector 返回唯一实例。
func (s *LaunchServer) FindProfile(selector LaunchSelector) (*browser.Profile, error) {
	profile, status, errMsg := s.findProfileBySelector(selector)
	if err := serviceErrorFrom(status, errMsg); err != nil {
		return nil, err
	}
	result := profile
	return &result, nil
}

// CreateProfile 创建实例并返回实际使用的启动码。
func (s *LaunchServer) CreateProfile(input browser.ProfileInput, requestedCode string) (*browser.Profile, string, error) {
	profile, code, status, errMsg := s.createProfile(input, requestedCode)
	if err := serviceErrorFrom(status, errMsg); err != nil {
		return nil, "", err
	}
	return profile, code, nil
}

// UpdateProfile 更新实例并返回实际使用的启动码。
func (s *LaunchServer) UpdateProfile(profileID string, input browser.ProfileInput, requestedCode string) (*browser.Profile, string, error) {
	// 更新需要上一版快照做回滚，先按 ID 取一次当前值。
	previous, status, errMsg := s.statusProfile(profileID)
	if err := serviceErrorFrom(status, errMsg); err != nil {
		return nil, "", err
	}
	profile, code, status, errMsg := s.updateProfile(profileID, input, requestedCode, previous)
	if err := serviceErrorFrom(status, errMsg); err != nil {
		return nil, "", err
	}
	return profile, code, nil
}

// DeleteProfile 删除实例。
func (s *LaunchServer) DeleteProfile(profileID string) error {
	if err := s.deleteProfileInternal(profileID); err != nil {
		return newServiceError(http.StatusInternalServerError, err.Error())
	}
	return nil
}

// StartProfile 按 selector 启动实例。
func (s *LaunchServer) StartProfile(selector LaunchSelector, params LaunchRequestParams) (*browser.Profile, string, error) {
	profile, code, status, errMsg := s.launchBySelector(selector, params)
	if err := serviceErrorFrom(status, errMsg); err != nil {
		return nil, "", err
	}
	return profile, code, nil
}

// StopProfile 停止实例。
func (s *LaunchServer) StopProfile(profileID string) (*browser.Profile, error) {
	profile, status, errMsg := s.stopProfile(profileID)
	if err := serviceErrorFrom(status, errMsg); err != nil {
		return nil, err
	}
	return profile, nil
}

// StatusProfile 返回实例当前状态。
func (s *LaunchServer) StatusProfile(profileID string) (*browser.Profile, error) {
	profile, status, errMsg := s.statusProfile(profileID)
	if err := serviceErrorFrom(status, errMsg); err != nil {
		return nil, err
	}
	return profile, nil
}

// ---------------------------------------------------------------------------
// 运行时会话
// ---------------------------------------------------------------------------

// OpenRuntimeSession 启动实例并等待调试端口就绪，返回可接管的会话。
func (s *LaunchServer) OpenRuntimeSession(selector LaunchSelector, params LaunchRequestParams, timeout time.Duration) (*RuntimeSession, error) {
	profile, launchCode, status, errMsg := s.launchBySelector(selector, normalizeLaunchRequestParams(params))
	if err := serviceErrorFrom(status, errMsg); err != nil {
		return nil, err
	}
	profile, ready, err := s.prepareRuntimeSession(profile, timeout)
	if err != nil {
		return nil, newServiceError(mapProfileWriteErrorStatus(err), err.Error())
	}
	if profile == nil {
		return nil, newServiceError(http.StatusServiceUnavailable, "runtime session is not available")
	}
	if launchCode != "" && profile.LaunchCode == "" {
		profile.LaunchCode = launchCode
	}
	session := &RuntimeSession{Profile: profile, Ready: ready, LaunchCode: launchCode}
	if ready {
		session.CDPURL = s.ProfileCDPURL(profile.ProfileId)
	}
	return session, nil
}

// ActiveRuntimeSession 返回当前 "/" 入口绑定的实例会话。
func (s *LaunchServer) ActiveRuntimeSession() (*RuntimeSession, error) {
	port, profileID, _ := s.activeTarget()
	if port <= 0 || strings.TrimSpace(profileID) == "" {
		return nil, newServiceError(http.StatusNotFound, "no active browser session")
	}
	profile, err := s.StatusProfile(profileID)
	if err != nil {
		return nil, err
	}
	return &RuntimeSession{Profile: profile, Ready: true, CDPURL: s.ProfileCDPURL(profileID)}, nil
}

// ---------------------------------------------------------------------------
// 每个窗口独立的 CDP 地址
// ---------------------------------------------------------------------------

// ProfileCDPURL 返回指定实例专属的 CDP 入口地址。
//
// 与统一入口 "/" 不同，它总是指向该实例自己的调试端口，
// 因此多个客户端可以各连各的窗口，不会互相抢占「活动实例」。
func (s *LaunchServer) ProfileCDPURL(profileID string) string {
	base := s.CDPURL()
	id := strings.TrimSpace(profileID)
	if base == "" || id == "" {
		return ""
	}
	return base + cdpProfilePrefix + id
}
