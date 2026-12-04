package mcpserver

import (
	"context"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// 页面工具：在指定实例自己的窗口里操作页面。
//
// 之所以按 profileId 而不是「当前活动实例」来定位，是因为活动实例是全局状态：
// 两个客户端同时驱动不同窗口时会互相抢。这里每个调用都必须指名道姓。

const pageToolCount = 6

// profilePageInput 是所有页面工具共用的定位参数。
type profilePageInput struct {
	ProfileID string `json:"profileId" jsonschema:"实例 ID，决定操作哪一个窗口"`
	TabID     string `json:"tabId,omitempty" jsonschema:"标签页 ID，留空表示该窗口的第一个页面"`
}

type pageOpenInput struct {
	ProfileID string `json:"profileId" jsonschema:"实例 ID，决定操作哪一个窗口"`
	URL       string `json:"url" jsonschema:"要打开的地址，需包含协议头"`
}

type pageEvalInput struct {
	ProfileID  string `json:"profileId" jsonschema:"实例 ID"`
	TabID      string `json:"tabId,omitempty" jsonschema:"标签页 ID，留空表示第一个页面"`
	Expression string `json:"expression" jsonschema:"要在页面里求值的 JavaScript 表达式"`
}

type pageClickInput struct {
	ProfileID string `json:"profileId" jsonschema:"实例 ID"`
	TabID     string `json:"tabId,omitempty" jsonschema:"标签页 ID，留空表示第一个页面"`
	Selector  string `json:"selector" jsonschema:"CSS 选择器，命中第一个元素并点击"`
}

type pageTypeInput struct {
	ProfileID string `json:"profileId" jsonschema:"实例 ID"`
	TabID     string `json:"tabId,omitempty" jsonschema:"标签页 ID，留空表示第一个页面"`
	Selector  string `json:"selector" jsonschema:"CSS 选择器，命中第一个输入元素"`
	Text      string `json:"text" jsonschema:"要填入的文本"`
}

type tabsOutput struct {
	Count int       `json:"count"`
	Tabs  []TabView `json:"tabs"`
}

func (s *Server) requirePages() error {
	if s.pages == nil {
		return newInputError("当前运行环境未启用页面驱动能力")
	}
	return nil
}

func (s *Server) pageTabs(profileID string) (tabsOutput, error) {
	if err := s.requirePages(); err != nil {
		return tabsOutput{}, err
	}
	id := strings.TrimSpace(profileID)
	if id == "" {
		return tabsOutput{}, newInputError("profileId 不能为空")
	}
	tabs, err := s.pages.PageTabs(id)
	if err != nil {
		return tabsOutput{}, err
	}
	return tabsOutput{Count: len(tabs), Tabs: tabs}, nil
}

func (s *Server) pageOpen(input pageOpenInput) (TabView, error) {
	if err := s.requirePages(); err != nil {
		return TabView{}, err
	}
	if strings.TrimSpace(input.ProfileID) == "" {
		return TabView{}, newInputError("profileId 不能为空")
	}
	target := strings.TrimSpace(input.URL)
	if target == "" {
		return TabView{}, newInputError("url 不能为空")
	}
	return s.pages.PageOpen(strings.TrimSpace(input.ProfileID), target)
}

func (s *Server) pageSnapshot(input profilePageInput) (PageSnapshot, error) {
	if err := s.requirePages(); err != nil {
		return PageSnapshot{}, err
	}
	if strings.TrimSpace(input.ProfileID) == "" {
		return PageSnapshot{}, newInputError("profileId 不能为空")
	}
	return s.pages.PageSnapshot(strings.TrimSpace(input.ProfileID), strings.TrimSpace(input.TabID))
}

func (s *Server) pageEval(input pageEvalInput) (map[string]any, error) {
	if err := s.requirePages(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(input.ProfileID) == "" {
		return nil, newInputError("profileId 不能为空")
	}
	if strings.TrimSpace(input.Expression) == "" {
		return nil, newInputError("expression 不能为空")
	}
	value, err := s.pages.PageEval(strings.TrimSpace(input.ProfileID), strings.TrimSpace(input.TabID), input.Expression)
	if err != nil {
		return nil, err
	}
	// 包一层对象：求值结果可能是个裸标量，包成对象才能给出稳定 schema。
	return map[string]any{"value": value}, nil
}

func (s *Server) pageClick(input pageClickInput) (map[string]any, error) {
	if err := s.requirePages(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(input.ProfileID) == "" {
		return nil, newInputError("profileId 不能为空")
	}
	if strings.TrimSpace(input.Selector) == "" {
		return nil, newInputError("selector 不能为空")
	}
	clicked, err := s.pages.PageClick(strings.TrimSpace(input.ProfileID), strings.TrimSpace(input.TabID), input.Selector)
	if err != nil {
		return nil, err
	}
	return map[string]any{"clicked": clicked, "selector": input.Selector}, nil
}

func (s *Server) pageType(input pageTypeInput) (map[string]any, error) {
	if err := s.requirePages(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(input.ProfileID) == "" {
		return nil, newInputError("profileId 不能为空")
	}
	if strings.TrimSpace(input.Selector) == "" {
		return nil, newInputError("selector 不能为空")
	}
	typed, err := s.pages.PageType(strings.TrimSpace(input.ProfileID), strings.TrimSpace(input.TabID), input.Selector, input.Text)
	if err != nil {
		return nil, err
	}
	return map[string]any{"typed": typed, "selector": input.Selector, "length": len(input.Text)}, nil
}

func registerPageTools(srv *mcp.Server, s *Server) {
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "ant_page_tabs",
		Description: "列出指定实例窗口内的标签页。多窗口并行操作时先用它拿到 tabId。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input profilePageInput) (*mcp.CallToolResult, tabsOutput, error) {
		out, err := s.pageTabs(input.ProfileID)
		if err != nil {
			return toolError(err), tabsOutput{}, nil
		}
		return nil, out, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "ant_page_open",
		Description: "在指定实例窗口内打开一个地址，返回该标签页信息。不影响其他窗口与其他客户端。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input pageOpenInput) (*mcp.CallToolResult, TabView, error) {
		tab, err := s.pageOpen(input)
		if err != nil {
			return toolError(err), TabView{}, nil
		}
		return nil, tab, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "ant_page_snapshot",
		Description: "读取页面当前地址、标题和可见文本摘要，用于了解页面结构后再决定点击或求值。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input profilePageInput) (*mcp.CallToolResult, PageSnapshot, error) {
		snapshot, err := s.pageSnapshot(input)
		if err != nil {
			return toolError(err), PageSnapshot{}, nil
		}
		return nil, snapshot, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "ant_page_eval",
		Description: "在页面里执行 JavaScript 表达式并返回结果。支持 Promise，返回值需可 JSON 序列化。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input pageEvalInput) (*mcp.CallToolResult, map[string]any, error) {
		value, err := s.pageEval(input)
		if err != nil {
			return toolError(err), nil, nil
		}
		return nil, value, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "ant_page_click",
		Description: "按 CSS 选择器点击页面元素（命中第一个）。元素不存在时返回 clicked=false，而不是报错。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input pageClickInput) (*mcp.CallToolResult, map[string]any, error) {
		out, err := s.pageClick(input)
		if err != nil {
			return toolError(err), nil, nil
		}
		return nil, out, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "ant_page_type",
		Description: "向输入框填入文本并触发 input/change 事件，适合填写表单。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input pageTypeInput) (*mcp.CallToolResult, map[string]any, error) {
		out, err := s.pageType(input)
		if err != nil {
			return toolError(err), nil, nil
		}
		return nil, out, nil
	})
}
