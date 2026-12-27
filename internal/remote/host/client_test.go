package host

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (function roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return function(request)
}

func TestClientThemeLifecycleUsesThemeEndpoints(t *testing.T) {
	var paths []string
	client := NewClient(&http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.Header.Get("Authorization") != "Bearer test-token" || request.Header.Get("Cookie") != "" {
			t.Fatal("expected Bearer only")
		}
		paths = append(paths, request.Method+" "+request.URL.Path)
		switch request.URL.Path {
		case "/admin-api/site/themes/install-artifact", "/admin-api/site/themes/studio/rollback":
			return jsonResponse(`{"code":0,"data":{"id":"operation","code":"studio","status":"pending","stage":"pending"}}`), nil
		case "/admin-api/site/themes/studio/1.0.0/activate":
			return jsonResponse(`{"code":0,"data":{"code":"studio","version":"1.0.0","active":true}}`), nil
		case "/admin-api/site/themes/studio/1.0.0":
			return jsonResponse(`{"code":0,"data":{"uninstalled":true}}`), nil
		default:
			t.Fatalf("unexpected path %s", request.URL.Path)
			return nil, nil
		}
	})})
	credentials := Credentials{Endpoint: "https://host.example.com", Token: "test-token"}
	if _, err := client.InstallTheme(context.Background(), credentials, "spqig_test", false); err != nil {
		t.Fatal(err)
	}
	if theme, err := client.ActivateTheme(context.Background(), credentials, "studio", "1.0.0"); err != nil || !theme.Active {
		t.Fatalf("ActivateTheme() = %#v, %v", theme, err)
	}
	if err := client.RemoveTheme(context.Background(), credentials, "studio", "1.0.0"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.RollbackTheme(context.Background(), credentials, "studio"); err != nil {
		t.Fatal(err)
	}
	want := "POST /admin-api/site/themes/install-artifact,POST /admin-api/site/themes/studio/1.0.0/activate,DELETE /admin-api/site/themes/studio/1.0.0,POST /admin-api/site/themes/studio/rollback"
	if strings.Join(paths, ",") != want {
		t.Fatalf("paths = %v", paths)
	}
}

func jsonResponse(body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)),
	}
}

func TestWaitOperationUsesSubmittedKindAndAction(t *testing.T) {
	for _, test := range []struct{ kind, action, path string }{
		{"theme", "install", "/admin-api/site/themes/installation-operations/abc"},
		{"theme", "update", "/admin-api/site/themes/installation-operations/abc"},
		{"theme", "rollback", "/admin-api/site/themes/rollback-operations/abc"},
		{"plugin", "rollback", "/admin-api/installation-operations/abc"},
	} {
		t.Run(test.kind+"-"+test.action, func(t *testing.T) {
			client := NewClient(&http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.Method != http.MethodGet || req.URL.Path != test.path {
					t.Fatalf("查询任务使用了错误的接口 %s %s", req.Method, req.URL.Path)
				}
				return jsonResponse(`{"code":0,"data":{"id":"abc","status":"succeeded"}}`), nil
			})})
			result, err := client.WaitOperation(t.Context(), Credentials{Endpoint: "https://host.example.com", Token: "test-token"}, Operation{ID: "abc", Kind: test.kind, Action: test.action})
			if err != nil || result.Status != "succeeded" {
				t.Fatalf("查询结果 %+v，错误 %v", result, err)
			}
		})
	}
}

func TestPluginInstallRejectsInvalidTargetBeforeSending(t *testing.T) {
	client := NewClient(&http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("目标地址不符合官网约定时不能发送安装令牌")
		return nil, nil
	})})
	token := "spqii_" + strings.Repeat("a", 43)
	for _, endpoint := range []string{
		"", "host.example.com", "ftp://host.example.com", "https://user@host.example.com",
		"https://host.example.com/path", "https://host.example.com?foo=bar", "https://host.example.com#fragment",
	} {
		if _, err := client.InstallPluginToken(t.Context(), endpoint, "cms", token); err == nil || !strings.Contains(err.Error(), "--host-url") {
			t.Errorf("宿主地址 %q 未按预期拒绝，错误 %v", endpoint, err)
		}
	}
}

func TestPluginInstallRequiresSuccessfulMatchingOperation(t *testing.T) {
	token := "spqii_" + strings.Repeat("a", 43)
	for _, test := range []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"redirect", 307, `{"code":0}`, "HTTP 307"},
		{"rejected", 200, `{"code":40300,"message":"无效令牌 ` + token + `"}`, "40300"},
		{"wrong plugin", 200, `{"code":0,"data":{"kind":"plugin","id":"op","code":"other","status":"succeeded"}}`, "未确认"},
		{"wrong kind", 200, `{"code":0,"data":{"kind":"theme","id":"op","code":"cms","status":"succeeded"}}`, "未确认"},
		{"no operation", 200, `{"code":0,"data":{"kind":"plugin","code":"cms","status":"succeeded"}}`, "未确认"},
		{"pending", 200, `{"code":0,"data":{"kind":"plugin","id":"op","code":"cms","status":"pending"}}`, "未确认"},
		{"failed", 200, `{"code":0,"data":{"kind":"plugin","id":"op","code":"cms","status":"failed"}}`, "未确认"},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := 0
			client := NewClient(&http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				calls++
				response := jsonResponse(test.body)
				response.StatusCode = test.status
				response.Header.Set("Location", "https://other.example.com/")
				return response, nil
			})})
			_, err := client.InstallPluginToken(t.Context(), "https://host.example.com/", "cms", token)
			if err == nil || !strings.Contains(err.Error(), test.want) || strings.Contains(err.Error(), token) {
				t.Errorf("安装请求应失败并提示 %q，且不回显安装令牌", test.want)
			}
			if calls != 1 {
				t.Errorf("一次性令牌请求次数 %d，期望 1", calls)
			}
		})
	}
}
