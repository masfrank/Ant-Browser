package launchcode

import (
	"net/http"
	"testing"
)

// 门面本身不做业务，但有两件事必须守住：
//  1. 失败必须带上原始 HTTP 状态码，否则 MCP 侧无法区分「不存在」与「服务不可用」
//  2. 每个窗口的 CDP 地址必须指向 /cdp/<id>，不能落回统一入口 "/"

func TestServiceErrorCarriesStatus(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		message    string
		wantText   string
		wantNotify bool
	}{
		{name: "not found", status: http.StatusNotFound, message: "profile not found", wantText: "profile not found", wantNotify: true},
		{name: "conflict", status: http.StatusConflict, message: "ambiguous", wantNotify: false},
		{name: "unavailable", status: http.StatusServiceUnavailable, message: "", wantText: http.StatusText(http.StatusServiceUnavailable), wantNotify: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := newServiceError(tc.status, tc.message)
			if err.Status != tc.status {
				t.Fatalf("status = %d, want %d", err.Status, tc.status)
			}
			if tc.wantText != "" && err.Error() != tc.wantText {
				t.Fatalf("message = %q, want %q", err.Error(), tc.wantText)
			}
			if err.NotFound() != tc.wantNotify {
				t.Fatalf("NotFound() = %v, want %v", err.NotFound(), tc.wantNotify)
			}
		})
	}
}

func TestServiceErrorFromReturnsNilOnEmptyMessage(t *testing.T) {
	if err := serviceErrorFrom(http.StatusBadRequest, ""); err != nil {
		t.Fatalf("empty message must mean success, got %v", err)
	}
	if err := serviceErrorFrom(http.StatusBadRequest, "bad input"); err == nil {
		t.Fatal("expected error for non-empty message")
	}
}

func TestServiceErrorDefaultsToInternalServerError(t *testing.T) {
	err := newServiceError(0, "boom")
	if err.Status != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", err.Status)
	}
}

// ProfileCDPURL 必须给出 /cdp/<id> 形式的地址，
// 这样客户端各自连各自的窗口，不依赖统一入口绑定的活动实例。
func TestProfileCDPURLPointsAtPerProfileEntry(t *testing.T) {
	server := NewLaunchServer(nil, nil, nil, 19876)

	got := server.ProfileCDPURL("profile-abc")
	want := "http://127.0.0.1:19876/cdp/profile-abc"
	if got != want {
		t.Fatalf("ProfileCDPURL = %q, want %q", got, want)
	}
}

func TestProfileCDPURLEmptyWhenNotListening(t *testing.T) {
	server := NewLaunchServer(nil, nil, nil, 0)

	if got := server.ProfileCDPURL("profile-abc"); got != "" {
		t.Fatalf("ProfileCDPURL = %q, want empty when the server is not bound", got)
	}
	if got := server.ProfileCDPURL("  "); got != "" {
		t.Fatalf("ProfileCDPURL = %q, want empty for blank profile id", got)
	}
}
