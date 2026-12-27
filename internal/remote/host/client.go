package host

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const maxResponseBytes = 1 << 20

var pluginCodePattern = regexp.MustCompile(`^[a-z][a-z0-9]*(?:[._-][a-z0-9]+)*$`)
var installTokenPattern = regexp.MustCompile(`^(?:spqii|spqla)_[A-Za-z0-9_-]{43}$`)

type Credentials struct {
	Endpoint string
	Token    string
}

type Artifact struct {
	Kind      string `json:"kind"`
	URL       string `json:"url"`
	SHA256    string `json:"sha256"`
	SizeBytes uint64 `json:"size_bytes"`
	ExpiresAt int64  `json:"expires_at,omitzero"`
	Format    string `json:"format,omitempty"`
}

type BuildManifest struct {
	InstanceID string `json:"instance_id"`
	TargetOS   string `json:"target_os"`
	TargetArch string `json:"target_arch"`
}

type Theme struct {
	Code        string `json:"code"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description,omitempty"`
	Active      bool   `json:"active"`
	Protected   bool   `json:"protected"`
}

type Operation struct {
	ID         string         `json:"id"`
	Kind       string         `json:"kind"`
	Code       string         `json:"code"`
	Action     string         `json:"action"`
	Status     string         `json:"status"`
	Stage      string         `json:"stage"`
	Error      string         `json:"error"`
	Result     map[string]any `json:"result"`
	CreatedAt  int64          `json:"created_at"`
	StartedAt  int64          `json:"started_at"`
	FinishedAt int64          `json:"finished_at"`
}

type Client struct {
	httpClient *http.Client
}

func NewClient(httpClient *http.Client) Client {
	if httpClient == nil {
		panic("host HTTP client is required")
	}
	return Client{httpClient: httpClient}
}

// InstallPluginToken 将令牌交给绑定的宿主兑换。宿主会等到安装结束才返回，无需管理员会话轮询。
func (client Client) InstallPluginToken(ctx context.Context, endpoint, code, token string) (Operation, error) {
	origin, err := url.Parse(endpoint)
	if err != nil || origin.Scheme != "https" && origin.Scheme != "http" || origin.Hostname() == "" ||
		origin.User != nil || origin.EscapedPath() != "" && origin.EscapedPath() != "/" ||
		origin.RawQuery != "" || origin.ForceQuery || origin.Fragment != "" {
		return Operation{}, fmt.Errorf("宿主 --host-url 必须是仅含协议、主机名和可选端口的 HTTP 或 HTTPS 地址")
	}
	if !pluginCodePattern.MatchString(code) {
		return Operation{}, fmt.Errorf("插件 code 无效")
	}
	if !installTokenPattern.MatchString(token) {
		return Operation{}, fmt.Errorf("插件安装令牌 --install-token 无效")
	}

	// 一次性令牌只发送给用户指定的宿主，禁止重定向重发请求体或附带其他登录态。
	httpClient := &http.Client{
		Transport:     client.httpClient.Transport,
		Timeout:       client.httpClient.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	origin.Path = "/admin-api/system/plugins/install-token"
	var result Operation
	err = requestJSON(ctx, httpClient, http.MethodPost, origin.String(), "", map[string]string{
		"code": code, "install_token": token,
	}, &result)
	if err != nil {
		if strings.Contains(err.Error(), token) {
			return Operation{}, fmt.Errorf("%s", strings.ReplaceAll(err.Error(), token, "[已隐藏]"))
		}
		return Operation{}, err
	}
	if result.Kind != "plugin" || result.Code != code || result.ID == "" || strings.Contains(result.ID, token) || result.Status != "succeeded" {
		return Operation{}, fmt.Errorf("宿主未确认插件 %s 安装成功", code)
	}
	return result, nil
}

func (client Client) InstallTheme(ctx context.Context, credentials Credentials, grant string, activate bool) (Operation, error) {
	var result Operation
	err := client.request(ctx, credentials, http.MethodPost, "/admin-api/site/themes/install-artifact", map[string]any{
		"grant": grant, "activate": activate,
	}, &result)
	return result, err
}

func (client Client) ActivateTheme(ctx context.Context, credentials Credentials, code, version string) (Theme, error) {
	var result Theme
	err := client.request(ctx, credentials, http.MethodPost, "/admin-api/site/themes/"+url.PathEscape(code)+"/"+url.PathEscape(version)+"/activate", map[string]any{}, &result)
	return result, err
}

func (client Client) RemoveTheme(ctx context.Context, credentials Credentials, code, version string) error {
	var result struct {
		Uninstalled bool `json:"uninstalled"`
	}
	if err := client.request(ctx, credentials, http.MethodDelete, "/admin-api/site/themes/"+url.PathEscape(code)+"/"+url.PathEscape(version), map[string]any{}, &result); err != nil {
		return err
	}
	if !result.Uninstalled {
		return fmt.Errorf("宿主未确认主题卸载完成")
	}
	return nil
}

func (client Client) RollbackTheme(ctx context.Context, credentials Credentials, code string) (Operation, error) {
	var result Operation
	err := client.request(ctx, credentials, http.MethodPost, "/admin-api/site/themes/"+url.PathEscape(code)+"/rollback", map[string]any{}, &result)
	return result, err
}

func (client Client) BuildManifest(ctx context.Context, credentials Credentials) (BuildManifest, error) {
	var result BuildManifest
	err := client.request(ctx, credentials, http.MethodGet, "/admin-api/build-manifest", nil, &result)
	if err == nil && result.InstanceID == "" {
		err = fmt.Errorf("宿主 Build Manifest 未返回 instance_id")
	}
	return result, err
}

func (client Client) operation(ctx context.Context, credentials Credentials, task Operation) (Operation, error) {
	path := "/admin-api/installation-operations/"
	if task.Kind == "theme" {
		path = "/admin-api/site/themes/installation-operations/"
		if task.Action == "rollback" {
			path = "/admin-api/site/themes/rollback-operations/"
		}
	}
	var result Operation
	err := client.request(ctx, credentials, http.MethodGet, path+url.PathEscape(task.ID), nil, &result)
	return result, err
}

func (client Client) WaitOperation(ctx context.Context, credentials Credentials, operation Operation) (Operation, error) {
	if operation.ID == "" {
		return Operation{}, fmt.Errorf("宿主未返回安装 operation ID")
	}
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		current, err := client.operation(ctx, credentials, operation)
		if err != nil {
			return Operation{}, err
		}
		switch current.Status {
		case "succeeded":
			return current, nil
		case "failed":
			if current.Error == "" {
				current.Error = "宿主安装操作失败"
			}
			return current, fmt.Errorf("%s", current.Error)
		}
		select {
		case <-ctx.Done():
			return current, ctx.Err()
		case <-ticker.C:
		}
	}
}

func (client Client) request(ctx context.Context, credentials Credentials, method string, path string, input any, output any) error {
	endpoint := strings.TrimRight(strings.TrimSpace(credentials.Endpoint), "/")
	if _, err := url.ParseRequestURI(endpoint); err != nil || endpoint == "" {
		return fmt.Errorf("宿主 URL 无效")
	}
	if credentials.Token == "" {
		return fmt.Errorf("宿主 Admin Bearer Token 不能为空")
	}
	return requestJSON(ctx, client.httpClient, method, endpoint+path, credentials.Token, input, output)
}

func requestJSON(ctx context.Context, httpClient *http.Client, method, address, bearerToken string, input, output any) error {
	var body io.Reader
	if input != nil {
		payload, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(payload)
	}
	request, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return err
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "sparq-tool")
	if bearerToken != "" {
		request.Header.Set("Authorization", "Bearer "+bearerToken)
	}
	if input != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := httpClient.Do(request)
	if err != nil {
		return fmt.Errorf("请求 Sparq 宿主管理 API 失败: %w", err)
	}
	defer response.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return err
	}
	if len(payload) > maxResponseBytes {
		return fmt.Errorf("宿主管理 API 响应过大")
	}
	var envelope struct {
		Code    int            `json:"code"`
		Data    jsontext.Value `json:"data"`
		Message string         `json:"message"`
	}
	if err := json.Unmarshal(payload, &envelope); err != nil {
		return fmt.Errorf("解析宿主管理 API 响应失败: %w", err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 || envelope.Code != 0 {
		return fmt.Errorf("宿主管理 API 请求失败: HTTP %d, code %d, %s", response.StatusCode, envelope.Code, envelope.Message)
	}
	if output != nil {
		if err := json.Unmarshal(envelope.Data, output); err != nil {
			return fmt.Errorf("解析宿主管理 API 数据失败: %w", err)
		}
	}
	return nil
}
