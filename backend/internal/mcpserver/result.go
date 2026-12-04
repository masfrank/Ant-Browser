package mcpserver

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/launchcode"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// 错误呈现策略。
//
// HTTP 层用状态码表达失败语义（404 找不到、409 selector 歧义、503 能力未注入），
// 但 agent 看不懂裸状态码。这里翻译成可操作的自然语言提示，
// 告诉模型「下一步该怎么做」，而不是只报告「出了什么错」。

// toolError 把服务层错误转换为 MCP 工具错误结果。
//
// 返回 nil error：MCP 约定工具级失败放进 CallToolResult.IsError，
// 而不是作为协议级错误抛出——后者会让客户端以为服务不可用。
func toolError(err error) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: describeError(err)}},
	}
}

func describeError(err error) string {
	if err == nil {
		return "unknown error"
	}

	var svcErr *launchcode.ServiceError
	if !errors.As(err, &svcErr) {
		return err.Error()
	}

	switch {
	case svcErr.NotFound():
		return fmt.Sprintf("%s。请先用 ant_instance_list 确认目标是否存在。", svcErr.Message)
	case svcErr.Ambiguous():
		// 409 同时用于 selector 歧义和状态冲突（例如删除运行中实例），
		// 靠消息内容区分，避免给出误导性的修复建议。
		if strings.Contains(svcErr.Message, "matched") || strings.Contains(svcErr.Message, "ambiguous") ||
			strings.Contains(svcErr.Message, "匹配") {
			return fmt.Sprintf("%s。请补充更精确的条件（code / profileId），或显式设置 matchMode=first。", svcErr.Message)
		}
		return svcErr.Message
	case svcErr.Unavailable():
		return fmt.Sprintf("%s。该能力在当前运行环境不可用。", svcErr.Message)
	case svcErr.Status == http.StatusBadRequest:
		return fmt.Sprintf("参数无效：%s", svcErr.Message)
	default:
		return svcErr.Message
	}
}

// statusOf 提取错误对应的 HTTP 状态码，非服务层错误统一按 500 处理。
func statusOf(err error) int {
	var svcErr *launchcode.ServiceError
	if errors.As(err, &svcErr) {
		return svcErr.Status
	}
	return http.StatusInternalServerError
}

// newInputError 构造参数校验失败错误。
// SDK 会按 schema 做类型校验，这里处理 schema 表达不了的约束。
func newInputError(message string) error {
	return &launchcode.ServiceError{Status: http.StatusBadRequest, Message: message}
}

// ProfileView 是实例的精简视图。
//
// 刻意不返回完整的 browser.Profile：它有 30+ 字段，其中启动参数、
// 指纹参数、代理绑定来源对模型决策没有帮助，只会挤占上下文。
type ProfileView struct {
	ProfileID   string   `json:"profileId" jsonschema:"实例稳定 ID"`
	ProfileName string   `json:"profileName" jsonschema:"实例名称"`
	LaunchCode  string   `json:"launchCode,omitempty" jsonschema:"快捷启动码"`
	GroupID     string   `json:"groupId,omitempty" jsonschema:"所属分组 ID"`
	Tags        []string `json:"tags,omitempty" jsonschema:"标签"`
	Keywords    []string `json:"keywords,omitempty" jsonschema:"关键字"`
	ProxyID     string   `json:"proxyId,omitempty" jsonschema:"绑定的代理 ID"`
	ProxyMode   string   `json:"proxyMode,omitempty" jsonschema:"代理模式"`
	CoreID      string   `json:"coreId,omitempty" jsonschema:"绑定的内核 ID"`
	Running     bool     `json:"running" jsonschema:"实例是否正在运行"`
	DebugPort   int      `json:"debugPort,omitempty" jsonschema:"实例自己的调试端口"`
	// CDPURL 是该实例专属的 CDP 入口，客户端可以直接连它驱动这一个窗口。
	CDPURL string `json:"cdpUrl,omitempty" jsonschema:"该实例专属的 CDP 入口地址，可直接 connectOverCDP"`
}

// viewOf 把内部实例结构压成对模型友好的视图。
// cdpURL 只在实例可用时给出，避免模型拿着一个连不上的地址去试。
func viewOf(profile *browser.Profile, cdpURL string) ProfileView {
	if profile == nil {
		return ProfileView{}
	}
	view := ProfileView{
		ProfileID:   profile.ProfileId,
		ProfileName: profile.ProfileName,
		LaunchCode:  profile.LaunchCode,
		GroupID:     profile.GroupId,
		Tags:        profile.Tags,
		Keywords:    profile.Keywords,
		ProxyID:     profile.ProxyId,
		ProxyMode:   profile.ProxyMode,
		CoreID:      profile.CoreId,
		Running:     profile.Running,
	}
	if profile.DebugPort > 0 {
		view.DebugPort = profile.DebugPort
	}
	if profile.Running && profile.DebugPort > 0 {
		view.CDPURL = cdpURL
	}
	return view
}

func viewsOf(profiles []browser.Profile, cdpURL func(string) string) []ProfileView {
	views := make([]ProfileView, 0, len(profiles))
	for i := range profiles {
		profile := profiles[i]
		views = append(views, viewOf(&profile, cdpURL(profile.ProfileId)))
	}
	return views
}
