package mcpserver

import (
	"testing"
)

// fakePages 记录页面调用参数，用来验证工具层是否把 profileId / tabId 正确透传。
// 多窗口隔离的关键就在于这两个参数不能丢。
type fakePages struct {
	tabs       []TabView
	snapshot   PageSnapshot
	evalValue  any
	clicked    bool
	typed      bool

	lastProfile string
	lastTab     string
	lastArg     string
	openURL     string
}

func (f *fakePages) PageTabs(profileID string) ([]TabView, error) {
	f.lastProfile = profileID
	return f.tabs, nil
}

func (f *fakePages) PageOpen(profileID string, url string) (TabView, error) {
	f.lastProfile, f.openURL = profileID, url
	return TabView{TabID: "new-tab", URL: url}, nil
}

func (f *fakePages) PageSnapshot(profileID string, tabID string) (PageSnapshot, error) {
	f.lastProfile, f.lastTab = profileID, tabID
	return f.snapshot, nil
}

func (f *fakePages) PageEval(profileID string, tabID string, expression string) (any, error) {
	f.lastProfile, f.lastTab, f.lastArg = profileID, tabID, expression
	return f.evalValue, nil
}

func (f *fakePages) PageClick(profileID string, tabID string, selector string) (bool, error) {
	f.lastProfile, f.lastTab, f.lastArg = profileID, tabID, selector
	return f.clicked, nil
}

func (f *fakePages) PageType(profileID string, tabID string, selector string, text string) (bool, error) {
	f.lastProfile, f.lastTab, f.lastArg = profileID, tabID, selector+"|"+text
	return f.typed, nil
}

// 页面工具必须把 profileId 与 tabId 原样透传：
// 任何一次丢失都会让操作落到错误的窗口/标签页上。
func TestPageToolsForwardProfileAndTab(t *testing.T) {
	pages := &fakePages{snapshot: PageSnapshot{URL: "https://example.com", Title: "t"}}
	server := New(&fakeProvider{}, pages, "test")

	if _, err := server.pageSnapshot(profilePageInput{ProfileID: " p-1 ", TabID: " tab-9 "}); err != nil {
		t.Fatalf("pageSnapshot returned error: %v", err)
	}
	if pages.lastProfile != "p-1" || pages.lastTab != "tab-9" {
		t.Fatalf("forwarded (%q, %q), want (p-1, tab-9)", pages.lastProfile, pages.lastTab)
	}
}

func TestPageOpenRequiresURL(t *testing.T) {
	server := New(&fakeProvider{}, &fakePages{}, "test")

	if _, err := server.pageOpen(pageOpenInput{ProfileID: "p-1"}); err == nil {
		t.Fatal("expected error for empty url")
	}
}

func TestPageEvalRequiresExpression(t *testing.T) {
	server := New(&fakeProvider{}, &fakePages{}, "test")

	if _, err := server.pageEval(pageEvalInput{ProfileID: "p-1"}); err == nil {
		t.Fatal("expected error for empty expression")
	}
}

func TestPageClickReportsMissAsFalse(t *testing.T) {
	pages := &fakePages{clicked: false}
	server := New(&fakeProvider{}, pages, "test")

	out, err := server.pageClick(pageClickInput{ProfileID: "p-1", Selector: "#missing"})
	if err != nil {
		t.Fatalf("pageClick returned error: %v", err)
	}
	if clicked, _ := out["clicked"].(bool); clicked {
		t.Fatal("clicked = true, want false when the selector misses")
	}
}

func TestPageToolsUnavailableWithoutProvider(t *testing.T) {
	server := New(&fakeProvider{}, nil, "test")

	if _, err := server.pageTabs("p-1"); err == nil {
		t.Fatal("expected an explicit error when page capability is absent")
	}
}

func TestPageTypeForwardsText(t *testing.T) {
	pages := &fakePages{typed: true}
	server := New(&fakeProvider{}, pages, "test")

	out, err := server.pageType(pageTypeInput{ProfileID: "p-1", TabID: "t-1", Selector: "#q", Text: "hello"})
	if err != nil {
		t.Fatalf("pageType returned error: %v", err)
	}
	if pages.lastArg != "#q|hello" {
		t.Fatalf("forwarded %q, want #q|hello", pages.lastArg)
	}
	if length, _ := out["length"].(int); length != 5 {
		t.Fatalf("length = %v, want 5", out["length"])
	}
}
