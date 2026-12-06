package mcpserver

import (
	"context"
	"strings"
	"time"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/launchcode"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Selector 是暴露给模型的实例选择条件。
//
// 只保留语义清晰的字段：内部的 Key/Tag 单数形式是历史兼容项，
// 与复数形式重复，会让模型困惑。
type Selector struct {
	Code        string   `json:"code,omitempty" jsonschema:"快捷启动码，最精确的定位方式"`
	ProfileID   string   `json:"profileId,omitempty" jsonschema:"实例的稳定 ID"`
	ProfileName string   `json:"profileName,omitempty" jsonschema:"实例名称，需完全匹配（忽略大小写）"`
	Keywords    []string `json:"keywords,omitempty" jsonschema:"关键字，全部命中才算匹配"`
	Tags        []string `json:"tags,omitempty" jsonschema:"标签，全部命中才算匹配"`
	GroupID     string   `json:"groupId,omitempty" jsonschema:"分组 ID"`
	MatchMode   string   `json:"matchMode,omitempty" jsonschema:"命中多个实例时的处理方式：unique 报错（默认），first 取第一个"`
}

func (s Selector) toLaunchSelector() launchcode.LaunchSelector {
	return launchcode.LaunchSelector{
		Code:        strings.TrimSpace(s.Code),
		ProfileID:   strings.TrimSpace(s.ProfileID),
		ProfileName: strings.TrimSpace(s.ProfileName),
		Keywords:    s.Keywords,
		Tags:        s.Tags,
		GroupID:     strings.TrimSpace(s.GroupID),
		MatchMode:   strings.TrimSpace(s.MatchMode),
	}
}

// ProfileInputView 是创建/更新实例时模型要填的字段。
// 只暴露常用项，避免模型被迫理解整个内部配置面。
type ProfileInputView struct {
	ProfileName    string   `json:"profileName,omitempty" jsonschema:"实例名称，创建时必填"`
	UserDataDir    string   `json:"userDataDir,omitempty" jsonschema:"用户数据目录，留空自动分配"`
	CoreID         string   `json:"coreId,omitempty" jsonschema:"绑定的浏览器内核 ID"`
	ProxyID        string   `json:"proxyId,omitempty" jsonschema:"绑定的代理 ID"`
	ProxyMode      string   `json:"proxyMode,omitempty" jsonschema:"代理模式：direct / fixed / dynamic"`
	ProxyGroupName string   `json:"proxyGroupName,omitempty" jsonschema:"动态代理分组名"`
	LaunchArgs     []string `json:"launchArgs,omitempty" jsonschema:"额外启动参数"`
	Tags           []string `json:"tags,omitempty" jsonschema:"标签"`
	Keywords       []string `json:"keywords,omitempty" jsonschema:"关键字"`
	GroupID        string   `json:"groupId,omitempty" jsonschema:"分组 ID"`
}

func (v ProfileInputView) toProfileInput(existing *browser.Profile) browser.ProfileInput {
	input := browser.ProfileInput{
		ProfileName:    strings.TrimSpace(v.ProfileName),
		UserDataDir:    strings.TrimSpace(v.UserDataDir),
		CoreId:         strings.TrimSpace(v.CoreID),
		ProxyId:        strings.TrimSpace(v.ProxyID),
		ProxyMode:      strings.TrimSpace(v.ProxyMode),
		ProxyGroupName: strings.TrimSpace(v.ProxyGroupName),
		LaunchArgs:     v.LaunchArgs,
		Tags:           v.Tags,
		Keywords:       v.Keywords,
		GroupId:        strings.TrimSpace(v.GroupID),
	}
	// 更新时未填写的字段沿用原值，避免模型只改一个字段却把其他配置清空。
	if existing != nil {
		if input.ProfileName == "" {
			input.ProfileName = existing.ProfileName
		}
		if input.UserDataDir == "" {
			input.UserDataDir = existing.UserDataDir
		}
		if input.CoreId == "" {
			input.CoreId = existing.CoreId
		}
		if input.ProxyId == "" {
			input.ProxyId = existing.ProxyId
		}
		if input.ProxyMode == "" {
			input.ProxyMode = existing.ProxyMode
		}
		if input.ProxyGroupName == "" {
			input.ProxyGroupName = existing.ProxyGroupName
		}
		if len(input.LaunchArgs) == 0 {
			input.LaunchArgs = existing.LaunchArgs
		}
		if len(input.Tags) == 0 {
			input.Tags = existing.Tags
		}
		if len(input.Keywords) == 0 {
			input.Keywords = existing.Keywords
		}
		if input.GroupId == "" {
			input.GroupId = existing.GroupId
		}
		input.RestoreLastSession = existing.RestoreLastSession
		input.FingerprintArgs = existing.FingerprintArgs
		input.ProxyConfig = existing.ProxyConfig
		input.MemoryLimitMB = existing.MemoryLimitMB
	}
	return input
}

// ProfileListOutput 是实例列表结果。
type ProfileListOutput struct {
	Count    int           `json:"count"`
	Profiles []ProfileView `json:"profiles"`
}

// ProfileWriteOutput 是创建/更新/启动后的结果。
type ProfileWriteOutput struct {
	Profile ProfileView `json:"profile"`
	// LaunchCode 是本次实际使用的启动码，模型可直接用它定位实例。
	LaunchCode string `json:"launchCode,omitempty"`
}

// InstanceIDInput 只需要实例 ID 的操作共用。
type InstanceIDInput struct {
	ProfileID string `json:"profileId" jsonschema:"实例的稳定 ID"`
}

// StartInstanceInput 复用选择器，避免模型记忆两种定位方式。
type StartInstanceInput struct {
	Selector
}

// runtimeReadyTimeout 是启动时等待调试端口就绪的上限。
const runtimeReadyTimeout = 60 * time.Second

// ---------------------------------------------------------------------------
// 业务方法（与 MCP 协议解耦，便于直接单测）
// ---------------------------------------------------------------------------

func (s *Server) listInstances() (ProfileListOutput, error) {
	profiles, err := s.provider.ListProfiles()
	if err != nil {
		return ProfileListOutput{}, err
	}
	views := viewsOf(profiles, s.provider.ProfileCDPURL)
	return ProfileListOutput{Count: len(views), Profiles: views}, nil
}

func (s *Server) findInstances(selector Selector, matchAll bool) (ProfileListOutput, error) {
	ls := selector.toLaunchSelector()
	if matchAll {
		ls.MatchMode = "all"
	}
	profiles, err := s.provider.FindProfiles(ls)
	if err != nil {
		return ProfileListOutput{}, err
	}
	views := viewsOf(profiles, s.provider.ProfileCDPURL)
	return ProfileListOutput{Count: len(views), Profiles: views}, nil
}

func (s *Server) getInstance(selector Selector) (ProfileView, error) {
	profile, err := s.provider.FindProfile(selector.toLaunchSelector())
	if err != nil {
		return ProfileView{}, err
	}
	return viewOf(profile, s.provider.ProfileCDPURL(profile.ProfileId)), nil
}

func (s *Server) instanceStatus(profileID string) (ProfileView, error) {
	id := strings.TrimSpace(profileID)
	if id == "" {
		return ProfileView{}, newInputError("profileId 不能为空")
	}
	status, err := s.provider.StatusProfile(id)
	if err != nil {
		return ProfileView{}, err
	}
	return viewOf(status, s.provider.ProfileCDPURL(status.ProfileId)), nil
}

func (s *Server) activeSession() (ProfileView, error) {
	session, err := s.provider.ActiveRuntimeSession()
	if err != nil {
		return ProfileView{}, err
	}
	return viewOf(session.Profile, s.sessionCDPURL(session)), nil
}

// sessionCDPURL 优先用会话自带地址，缺失时回落到实例专属入口。
func (s *Server) sessionCDPURL(session *launchcode.RuntimeSession) string {
	if session == nil {
		return ""
	}
	if session.CDPURL != "" {
		return session.CDPURL
	}
	if session.Profile != nil {
		return s.provider.ProfileCDPURL(session.Profile.ProfileId)
	}
	return ""
}

func (s *Server) createInstance(input createInstanceInput) (ProfileWriteOutput, error) {
	if strings.TrimSpace(input.ProfileName) == "" {
		return ProfileWriteOutput{}, newInputError("profileName 不能为空")
	}
	profile, code, err := s.provider.CreateProfile(input.toProfileInput(nil), input.LaunchCode)
	if err != nil {
		return ProfileWriteOutput{}, err
	}
	return ProfileWriteOutput{
		Profile:    viewOf(profile, s.provider.ProfileCDPURL(profile.ProfileId)),
		LaunchCode: code,
	}, nil
}

func (s *Server) updateInstance(input updateInstanceInput) (ProfileWriteOutput, error) {
	profileID := strings.TrimSpace(input.ProfileID)
	if profileID == "" {
		return ProfileWriteOutput{}, newInputError("profileId 不能为空")
	}
	// 先取当前值，未填写的字段才可能沿用原值。
	// 不传 previous 会把代理绑定、内核、启动参数等全部清空。
	current, err := s.provider.StatusProfile(profileID)
	if err != nil {
		return ProfileWriteOutput{}, err
	}
	profile, code, err := s.provider.UpdateProfile(profileID, input.toProfileInput(current), input.LaunchCode)
	if err != nil {
		return ProfileWriteOutput{}, err
	}
	return ProfileWriteOutput{
		Profile:    viewOf(profile, s.provider.ProfileCDPURL(profile.ProfileId)),
		LaunchCode: code,
	}, nil
}

func (s *Server) deleteInstance(profileID string) (map[string]any, error) {
	id := strings.TrimSpace(profileID)
	if id == "" {
		return nil, newInputError("profileId 不能为空")
	}
	if err := s.provider.DeleteProfile(id); err != nil {
		return nil, err
	}
	return map[string]any{"deleted": id}, nil
}

func (s *Server) startInstance(input StartInstanceInput) (ProfileWriteOutput, error) {
	session, err := s.provider.OpenRuntimeSession(input.toLaunchSelector(), launchcode.LaunchRequestParams{}, runtimeReadyTimeout)
	if err != nil {
		return ProfileWriteOutput{}, err
	}
	return ProfileWriteOutput{
		Profile:    viewOf(session.Profile, s.sessionCDPURL(session)),
		LaunchCode: session.LaunchCode,
	}, nil
}

func (s *Server) stopInstance(profileID string) (ProfileView, error) {
	id := strings.TrimSpace(profileID)
	if id == "" {
		return ProfileView{}, newInputError("profileId 不能为空")
	}
	profile, err := s.provider.StopProfile(id)
	if err != nil {
		return ProfileView{}, err
	}
	return viewOf(profile, s.provider.ProfileCDPURL(id)), nil
}

// ---------------------------------------------------------------------------
// 工具注册
// ---------------------------------------------------------------------------

type createInstanceInput struct {
	LaunchCode string `json:"launchCode,omitempty" jsonschema:"自定义快捷启动码，留空自动生成"`
	ProfileInputView
}

type updateInstanceInput struct {
	ProfileID  string `json:"profileId" jsonschema:"要更新的实例 ID"`
	LaunchCode string `json:"launchCode,omitempty" jsonschema:"修改快捷启动码，留空保持不变"`
	ProfileInputView
}

func registerInstanceTools(srv *mcp.Server, s *Server) {
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "ant_instance_list",
		Description: "列出本机全部浏览器实例及其运行状态。运行中的实例会带上专属 cdpUrl，可直接用于 connectOverCDP。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, ProfileListOutput, error) {
		out, err := s.listInstances()
		if err != nil {
			return toolError(err), ProfileListOutput{}, nil
		}
		return nil, out, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "ant_instance_get",
		Description: "按 code / profileId / profileName / tags 定位单个实例并返回其配置与运行状态。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input Selector) (*mcp.CallToolResult, ProfileView, error) {
		view, err := s.getInstance(input)
		if err != nil {
			return toolError(err), ProfileView{}, nil
		}
		return nil, view, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "ant_instance_find",
		Description: "按条件批量筛选实例，返回所有命中的实例。用于「找出所有运行中的实例」这类查询。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input Selector) (*mcp.CallToolResult, ProfileListOutput, error) {
		out, err := s.findInstances(input, true)
		if err != nil {
			return toolError(err), ProfileListOutput{}, nil
		}
		return nil, out, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "ant_instance_status",
		Description: "查询单个实例的实时状态（是否运行、调试端口、cdpUrl）。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input InstanceIDInput) (*mcp.CallToolResult, ProfileView, error) {
		view, err := s.instanceStatus(input.ProfileID)
		if err != nil {
			return toolError(err), ProfileView{}, nil
		}
		return nil, view, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "ant_runtime_active",
		Description: "返回当前统一入口绑定的活动实例。多客户端场景请优先使用各实例的 cdpUrl，不要依赖活动实例。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, ProfileView, error) {
		view, err := s.activeSession()
		if err != nil {
			return toolError(err), ProfileView{}, nil
		}
		return nil, view, nil
	})
}

// registerWriteTools 注册创建、更新、删除、启动、停止。
// 与只读工具分开，便于后续按需收窄权限。
func registerWriteTools(srv *mcp.Server, s *Server) {
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "ant_instance_create",
		Description: "创建一个新的浏览器实例。只填 profileName 即可，其余字段留空使用默认值。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input createInstanceInput) (*mcp.CallToolResult, ProfileWriteOutput, error) {
		out, err := s.createInstance(input)
		if err != nil {
			return toolError(err), ProfileWriteOutput{}, nil
		}
		return nil, out, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "ant_instance_update",
		Description: "更新实例配置。未填写的字段沿用原值，只改需要改的那几项即可。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input updateInstanceInput) (*mcp.CallToolResult, ProfileWriteOutput, error) {
		out, err := s.updateInstance(input)
		if err != nil {
			return toolError(err), ProfileWriteOutput{}, nil
		}
		return nil, out, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "ant_instance_delete",
		Description: "删除实例。运行中的实例会被拒绝删除，请先调用 ant_instance_stop。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input InstanceIDInput) (*mcp.CallToolResult, map[string]any, error) {
		out, err := s.deleteInstance(input.ProfileID)
		if err != nil {
			return toolError(err), nil, nil
		}
		return nil, out, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "ant_instance_start",
		Description: "按选择器启动实例，并等待调试端口就绪，返回可直接使用的 cdpUrl。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input StartInstanceInput) (*mcp.CallToolResult, ProfileWriteOutput, error) {
		out, err := s.startInstance(input)
		if err != nil {
			return toolError(err), ProfileWriteOutput{}, nil
		}
		return nil, out, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "ant_instance_stop",
		Description: "停止实例。停止前会先尝试通过 CDP 优雅关闭，保证会话数据落盘。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input InstanceIDInput) (*mcp.CallToolResult, ProfileView, error) {
		view, err := s.stopInstance(input.ProfileID)
		if err != nil {
			return toolError(err), ProfileView{}, nil
		}
		return nil, view, nil
	})
}
