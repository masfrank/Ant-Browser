package mcpserver

import (
	"strings"
	"testing"
	"time"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/launchcode"
)

// fakeProvider 只实现实例能力，用来验证工具层的映射与校验，
// 不牵扯数据库、浏览器进程和代理内核。
type fakeProvider struct {
	profiles []browser.Profile
	found    *browser.Profile
	err      error

	lastSelector launchcode.LaunchSelector
	lastInput    browser.ProfileInput
	lastCode     string
	deleted      string
	stopped      string
}

func (f *fakeProvider) ListProfiles() ([]browser.Profile, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.profiles, nil
}

func (f *fakeProvider) FindProfiles(selector launchcode.LaunchSelector) ([]browser.Profile, error) {
	f.lastSelector = selector
	if f.err != nil {
		return nil, f.err
	}
	return f.profiles, nil
}

func (f *fakeProvider) FindProfile(selector launchcode.LaunchSelector) (*browser.Profile, error) {
	f.lastSelector = selector
	if f.err != nil {
		return nil, f.err
	}
	if f.found != nil {
		return f.found, nil
	}
	if len(f.profiles) > 0 {
		return &f.profiles[0], nil
	}
	return nil, newInputError("profile not found")
}

func (f *fakeProvider) CreateProfile(input browser.ProfileInput, requestedCode string) (*browser.Profile, string, error) {
	f.lastInput = input
	f.lastCode = requestedCode
	if f.err != nil {
		return nil, "", f.err
	}
	profile := browser.Profile{ProfileId: "created-id", ProfileName: input.ProfileName}
	return &profile, requestedCode, nil
}

func (f *fakeProvider) UpdateProfile(profileID string, input browser.ProfileInput, requestedCode string) (*browser.Profile, string, error) {
	f.lastInput = input
	f.lastCode = requestedCode
	if f.err != nil {
		return nil, "", f.err
	}
	profile := browser.Profile{ProfileId: profileID, ProfileName: input.ProfileName}
	return &profile, requestedCode, nil
}

func (f *fakeProvider) DeleteProfile(profileID string) error {
	f.deleted = profileID
	return f.err
}

func (f *fakeProvider) StartProfile(selector launchcode.LaunchSelector, params launchcode.LaunchRequestParams) (*browser.Profile, string, error) {
	f.lastSelector = selector
	if f.err != nil {
		return nil, "", f.err
	}
	profile := browser.Profile{ProfileId: "started-id", ProfileName: "started", Running: true, DebugPort: 19444}
	return &profile, "ABC123", nil
}

func (f *fakeProvider) StopProfile(profileID string) (*browser.Profile, error) {
	f.stopped = profileID
	if f.err != nil {
		return nil, f.err
	}
	profile := browser.Profile{ProfileId: profileID, ProfileName: "stopped"}
	return &profile, nil
}

func (f *fakeProvider) StatusProfile(profileID string) (*browser.Profile, error) {
	if f.err != nil {
		return nil, f.err
	}
	if f.found != nil {
		return f.found, nil
	}
	profile := browser.Profile{ProfileId: profileID, ProfileName: "status"}
	return &profile, nil
}

func (f *fakeProvider) OpenRuntimeSession(selector launchcode.LaunchSelector, params launchcode.LaunchRequestParams, timeout time.Duration) (*launchcode.RuntimeSession, error) {
	f.lastSelector = selector
	if f.err != nil {
		return nil, f.err
	}
	profile := browser.Profile{ProfileId: "session-id", ProfileName: "session", Running: true, DebugPort: 19445}
	return &launchcode.RuntimeSession{
		Profile:    &profile,
		Ready:      true,
		LaunchCode: "XYZ789",
		CDPURL:     "http://127.0.0.1:19876/cdp/session-id",
	}, nil
}

func (f *fakeProvider) ActiveRuntimeSession() (*launchcode.RuntimeSession, error) {
	if f.err != nil {
		return nil, f.err
	}
	profile := browser.Profile{ProfileId: "active-id", ProfileName: "active", Running: true, DebugPort: 19446}
	return &launchcode.RuntimeSession{Profile: &profile, Ready: true}, nil
}

func (f *fakeProvider) ProfileCDPURL(profileID string) string {
	if profileID == "" {
		return ""
	}
	return "http://127.0.0.1:19876/cdp/" + profileID
}

func TestToolCountMatchesRegistry(t *testing.T) {
	// 防漏改：新增工具时必须同步计数，否则对外宣称的能力数量会失真。
	instanceOnly := New(&fakeProvider{}, nil, "test")
	if got := instanceOnly.ToolCount(); got != 10 {
		t.Fatalf("ToolCount() = %d, want 10 without page provider", got)
	}

	withPages := New(&fakeProvider{}, &fakePages{}, "test")
	if got := withPages.ToolCount(); got != 16 {
		t.Fatalf("ToolCount() = %d, want 16 with page provider", got)
	}
}

// 只有运行中的实例才带 cdpUrl：给模型一个连不上的地址会让它反复重试。
func TestListInstancesOnlyExposesCDPURLWhenRunning(t *testing.T) {
	provider := &fakeProvider{profiles: []browser.Profile{
		{ProfileId: "p-run", ProfileName: "run", Running: true, DebugPort: 19001},
		{ProfileId: "p-idle", ProfileName: "idle", Running: false, DebugPort: 19002},
	}}
	server := New(provider, nil, "test")

	out, err := server.listInstances()
	if err != nil {
		t.Fatalf("listInstances returned error: %v", err)
	}
	if out.Count != 2 {
		t.Fatalf("count = %d, want 2", out.Count)
	}
	if out.Profiles[0].CDPURL == "" {
		t.Fatal("running instance must expose cdpUrl")
	}
	if out.Profiles[1].CDPURL != "" {
		t.Fatalf("stopped instance must not expose cdpUrl, got %q", out.Profiles[1].CDPURL)
	}
}

func TestFindInstancesForcesMatchAll(t *testing.T) {
	provider := &fakeProvider{profiles: []browser.Profile{{ProfileId: "p1"}}}
	server := New(provider, nil, "test")

	if _, err := server.findInstances(Selector{Keywords: []string{"k"}}, true); err != nil {
		t.Fatalf("findInstances returned error: %v", err)
	}
	if provider.lastSelector.MatchMode != "all" {
		t.Fatalf("matchMode = %q, want all", provider.lastSelector.MatchMode)
	}
}

func TestSelectorTrimsWhitespace(t *testing.T) {
	provider := &fakeProvider{profiles: []browser.Profile{{ProfileId: "p1"}}}
	server := New(provider, nil, "test")

	if _, err := server.getInstance(Selector{ProfileID: "  p1  ", ProfileName: " name "}); err != nil {
		t.Fatalf("getInstance returned error: %v", err)
	}
	if provider.lastSelector.ProfileID != "p1" || provider.lastSelector.ProfileName != "name" {
		t.Fatalf("selector not trimmed: %#v", provider.lastSelector)
	}
}

func TestCreateInstanceRequiresName(t *testing.T) {
	server := New(&fakeProvider{}, nil, "test")

	if _, err := server.createInstance(createInstanceInput{}); err == nil {
		t.Fatal("expected error for empty profileName")
	}
}

func TestCreateInstancePassesLaunchCode(t *testing.T) {
	provider := &fakeProvider{}
	server := New(provider, nil, "test")

	out, err := server.createInstance(createInstanceInput{
		LaunchCode:       "CUSTOM",
		ProfileInputView: ProfileInputView{ProfileName: "demo"},
	})
	if err != nil {
		t.Fatalf("createInstance returned error: %v", err)
	}
	if provider.lastCode != "CUSTOM" {
		t.Fatalf("launchCode = %q, want CUSTOM", provider.lastCode)
	}
	if provider.lastInput.ProfileName != "demo" {
		t.Fatalf("profileName = %q, want demo", provider.lastInput.ProfileName)
	}
	if out.Profile.ProfileID != "created-id" {
		t.Fatalf("profileId = %q, want created-id", out.Profile.ProfileID)
	}
}

// 更新时未填写的字段必须沿用原值，否则「只改标签」会清空代理绑定等配置。
func TestProfileInputKeepsExistingFieldsOnUpdate(t *testing.T) {
	existing := &browser.Profile{
		ProfileName:   "old",
		UserDataDir:   "/data/old",
		CoreId:        "core-1",
		ProxyId:       "proxy-1",
		ProxyMode:     "fixed",
		LaunchArgs:    []string{"--lang=zh-CN"},
		Tags:          []string{"a"},
		Keywords:      []string{"b"},
		GroupId:       "group-1",
		MemoryLimitMB: 512,
	}

	input := ProfileInputView{Tags: []string{"new-tag"}}.toProfileInput(existing)

	if input.ProxyId != "proxy-1" || input.CoreId != "core-1" || input.UserDataDir != "/data/old" {
		t.Fatalf("existing bindings lost: %#v", input)
	}
	if len(input.Tags) != 1 || input.Tags[0] != "new-tag" {
		t.Fatalf("tags = %#v, want the new tag", input.Tags)
	}
	if input.MemoryLimitMB != 512 {
		t.Fatalf("memoryLimit = %d, want 512", input.MemoryLimitMB)
	}
}

func TestUpdateInstanceKeepsExistingFields(t *testing.T) {
	// 只改标签不应该清空代理绑定、内核与启动参数。
	existing := &browser.Profile{
		ProfileId:   "p1",
		ProfileName: "old",
		UserDataDir: "/data/old",
		CoreId:      "core-1",
		ProxyId:     "proxy-1",
		ProxyMode:   "fixed",
		LaunchArgs:  []string{"--lang=zh-CN"},
		Tags:        []string{"old-tag"},
	}
	provider := &fakeProvider{found: existing}
	server := New(provider, nil, "test")

	if _, err := server.updateInstance(updateInstanceInput{
		ProfileID:        "p1",
		ProfileInputView: ProfileInputView{Tags: []string{"new-tag"}},
	}); err != nil {
		t.Fatalf("updateInstance returned error: %v", err)
	}
	if provider.lastInput.ProxyId != "proxy-1" || provider.lastInput.CoreId != "core-1" {
		t.Fatalf("existing bindings were cleared: %#v", provider.lastInput)
	}
	if len(provider.lastInput.Tags) != 1 || provider.lastInput.Tags[0] != "new-tag" {
		t.Fatalf("tags = %#v, want the new tag", provider.lastInput.Tags)
	}
	if provider.lastInput.UserDataDir != "/data/old" {
		t.Fatalf("userDataDir = %q, want /data/old", provider.lastInput.UserDataDir)
	}
}

func TestStopAndDeleteForwardProfileID(t *testing.T) {
	provider := &fakeProvider{}
	server := New(provider, nil, "test")

	if _, err := server.stopInstance("p-stop"); err != nil {
		t.Fatalf("stopInstance returned error: %v", err)
	}
	if provider.stopped != "p-stop" {
		t.Fatalf("stopped = %q, want p-stop", provider.stopped)
	}

	if _, err := server.deleteInstance("p-del"); err != nil {
		t.Fatalf("deleteInstance returned error: %v", err)
	}
	if provider.deleted != "p-del" {
		t.Fatalf("deleted = %q, want p-del", provider.deleted)
	}
}

func TestStartInstanceReturnsCDPURL(t *testing.T) {
	server := New(&fakeProvider{}, nil, "test")

	out, err := server.startInstance(StartInstanceInput{Selector: Selector{ProfileID: "p1"}})
	if err != nil {
		t.Fatalf("startInstance returned error: %v", err)
	}
	if out.Profile.CDPURL != "http://127.0.0.1:19876/cdp/session-id" {
		t.Fatalf("cdpUrl = %q, want the per-profile entry", out.Profile.CDPURL)
	}
	if out.LaunchCode != "XYZ789" {
		t.Fatalf("launchCode = %q, want XYZ789", out.LaunchCode)
	}
}

func TestDescribeErrorGivesActionableHint(t *testing.T) {
	notFound := &launchcode.ServiceError{Status: 404, Message: "profile not found"}
	got := describeError(notFound)
	if !strings.Contains(got, "ant_instance_list") {
		t.Fatalf("hint = %q, want it to point at ant_instance_list", got)
	}
}
