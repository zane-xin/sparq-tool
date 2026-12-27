package rootcmd

import (
	"bytes"
	"encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWebsitePluginInstallCommand(t *testing.T) {
	t.Setenv("SPARQ_HOST_TOKEN", "unused-admin-token")
	token := "spqii_" + strings.Repeat("a", 43)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost || request.URL.RequestURI() != "/admin-api/system/plugins/install-token" {
			t.Errorf("安装命令请求了错误的接口 %s %s", request.Method, request.URL)
		}
		if request.Header.Get("Authorization") != "" || request.Header.Get("Cookie") != "" || request.Header.Get("Content-Type") != "application/json" {
			t.Error("安装命令必须使用独立的 JSON 请求，不能携带登录态")
		}
		var input map[string]string
		if err := json.UnmarshalRead(request.Body, &input); err != nil || len(input) != 2 || input["code"] != "cms" || input["install_token"] != token {
			t.Errorf("安装请求与宿主契约不符，解码错误 %v", err)
		}
		_, _ = io.WriteString(writer, `{"code":0,"data":{"kind":"plugin","code":"cms","id":"op-123","status":"succeeded"}}`)
	}))
	defer server.Close()

	command := New()
	var output bytes.Buffer
	command.SetOut(&output)
	command.SetErr(&output)
	command.SetArgs([]string{"plugin", "install", "cms", "--host-url", server.URL, "--install-token", token})
	if err := command.ExecuteContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "cms 安装成功") || !strings.Contains(output.String(), "op-123") || strings.Contains(output.String(), token) {
		t.Fatal("安装结果应包含插件编码和操作 ID，且不能回显令牌")
	}
}

func TestPluginInstallRequiresWebsiteArguments(t *testing.T) {
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"cms", "--host-url", "https://host.example.com"}, "install-token"},
		{[]string{"cms", "--install-token", "invalid"}, "host-url"},
		{[]string{"cms", "--host-url", "https://host.example.com", "--install-token", "invalid"}, "令牌"},
	} {
		command := New()
		command.SetErr(io.Discard)
		command.SetArgs(append([]string{"plugin", "install"}, test.args...))
		if err := command.ExecuteContext(t.Context()); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("缺失或错误参数应提示 %q，实际 %v", test.want, err)
		}
	}
}
