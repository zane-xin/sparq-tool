package manifest

import (
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/zane-xin/sparq-protocol/plugin"
	"github.com/zane-xin/sparq-protocol/protocol"
)

const (
	// DefaultFileName 是插件清单默认文件名。
	DefaultFileName = "plugin.yaml"
	// APIVersion 是当前工具支持的插件清单版本。
	APIVersion = "sparq.io/v1"
	// KindPlugin 是插件清单资源类型。
	KindPlugin = "Plugin"
)

var pluginCodePattern = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// Manifest 描述 Sparq 插件清单。
type Manifest struct {
	APIVersion string   `json:"apiVersion" yaml:"apiVersion"`
	Kind       string   `json:"kind" yaml:"kind"`
	Metadata   Metadata `json:"metadata" yaml:"metadata"`
	Sparq      Sparq    `json:"sparq" yaml:"sparq"`
	frontend   frontendSource
}

// Metadata 描述插件元数据。
type Metadata struct {
	ID          string   `json:"id" yaml:"id"`
	Code        string   `json:"code" yaml:"code"`
	Name        string   `json:"name" yaml:"name"`
	Version     string   `json:"version" yaml:"version"`
	Description string   `json:"description,omitempty" yaml:"description,omitempty"`
	Authors     []Author `json:"authors,omitempty" yaml:"authors,omitempty"`
	Docs        string   `json:"docs,omitempty" yaml:"docs,omitempty"`
}

// Author 描述插件作者。
type Author struct {
	Name  string `json:"name" yaml:"name"`
	Email string `json:"email,omitempty" yaml:"email,omitempty"`
}

// Sparq 描述插件与 Sparq 宿主的兼容要求。
type Sparq struct {
	Protocol string `json:"protocol" yaml:"protocol"`
}

// frontendSource 只接收开发者维护的前端声明。插件身份和发布版本由 plugin.yaml 唯一确定。
type frontendSource struct {
	Frontend     *plugin.FrontendManifest    `json:"frontend"`
	Entries      []plugin.EntryManifest      `json:"entries,omitempty"`
	Capabilities []plugin.FrontendCapability `json:"capabilities,omitempty"`
}

const FrontendFileName = "frontend/manifest.json"

// Load 读取并校验插件清单。
func Load(path string) (Manifest, error) {
	if strings.TrimSpace(path) == "" {
		path = DefaultFileName
	}
	item, err := Read(path)
	if err != nil {
		return Manifest{}, err
	}
	if err := ValidateBase(item); err != nil {
		return Manifest{}, err
	}
	root := filepath.Dir(path)
	if _, _, err := resolveManifestModule(root); err != nil {
		return Manifest{}, err
	}
	file := filepath.Join(root, FrontendFileName)
	data, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		if isRegularFile(filepath.Join(root, "frontend/src/frontend.ts")) {
			return Manifest{}, fmt.Errorf("存在前端入口，缺少 %s", file)
		}
		return item, nil
	}
	if err != nil {
		return Manifest{}, err
	}
	if err := json.Unmarshal(data, &item.frontend, json.RejectUnknownMembers(true)); err != nil {
		return Manifest{}, fmt.Errorf("解析前端声明 %s 失败: %w", file, err)
	}
	if item.frontend.Frontend == nil || item.frontend.Frontend.Artifact != nil {
		return Manifest{}, fmt.Errorf("%s 必须声明 frontend，构建产物 artifact 由 Tool 生成", file)
	}
	for _, entry := range item.frontend.Entries {
		if entry.Artifact != nil {
			return Manifest{}, fmt.Errorf("%s 入口 %s 不允许手填 artifact", file, entry.Name)
		}
	}
	return item, nil
}

// HasFrontend 判断是否存在开发者维护的前端声明，纯前端和混合插件共用。
func (item Manifest) HasFrontend() bool { return item.frontend.Frontend != nil }

// UsesManifestModule 返回插件是否通过 Go manifest.Compose 组合运行时清单。
func UsesManifestModule(manifestPath string) (bool, error) {
	_, enabled, err := resolveManifestModule(filepath.Dir(manifestPath))
	return enabled, err
}

// ValidateBase 校验由 Go Manifest 模块继续组合的 YAML 基础元数据。
func ValidateBase(item Manifest) error {
	issues := []Issue{}
	requireEqual(&issues, "apiVersion", item.APIVersion, APIVersion)
	requireEqual(&issues, "kind", item.Kind, KindPlugin)
	require(&issues, "metadata.id", item.Metadata.ID)
	require(&issues, "metadata.code", item.Metadata.Code)
	require(&issues, "metadata.name", item.Metadata.Name)
	require(&issues, "metadata.version", item.Metadata.Version)
	require(&issues, "sparq.protocol", item.Sparq.Protocol)
	if item.Metadata.ID != "" && item.Metadata.Code != "" && item.Metadata.ID != item.Metadata.Code {
		issues = append(issues, Issue{Path: "metadata.code", Message: "必须与 metadata.id 保持一致"})
	}
	if item.Metadata.Code != "" && !pluginCodePattern.MatchString(item.Metadata.Code) {
		issues = append(issues, Issue{Path: "metadata.code", Message: "必须匹配 ^[a-z][a-z0-9-]*$"})
	}
	if item.Sparq.Protocol != "" {
		if err := protocol.ValidateRange(item.Sparq.Protocol); err != nil {
			issues = append(issues, Issue{Path: "sparq.protocol", Message: err.Error()})
		}
	}
	if len(issues) > 0 {
		return ValidationError{Issues: issues}
	}
	return nil
}

// ReferencedFiles 保证自定义忽略规则不能移除用于还原包的前端声明。
func (item Manifest) ReferencedFiles() []string {
	if item.HasFrontend() {
		return []string{FrontendFileName}
	}
	return nil
}

// Read 读取插件清单但不执行语义校验。
func Read(path string) (Manifest, error) {
	if strings.TrimSpace(path) == "" {
		path = DefaultFileName
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Manifest{}, err
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".json":
		var item Manifest
		if err := json.Unmarshal(data, &item, json.RejectUnknownMembers(true)); err != nil {
			return Manifest{}, fmt.Errorf("解析 JSON 插件清单失败: %w", err)
		}
		return item, nil
	case ".yaml", ".yml", "":
		return parseYAML(data)
	default:
		return Manifest{}, fmt.Errorf("不支持的插件清单扩展名: %s", filepath.Ext(path))
	}
}

// ProtocolManifest 将包清单转换为宿主和插件 runtime 共用的稳定协议模型。
func (item Manifest) ProtocolManifest() (plugin.Manifest, error) {
	authors := make([]plugin.Author, 0, len(item.Metadata.Authors))
	for _, author := range item.Metadata.Authors {
		authors = append(authors, plugin.Author{Name: author.Name, Email: author.Email})
	}
	return plugin.Manifest{
		ID: protocol.PluginID(item.Metadata.ID), Code: protocol.PluginID(item.Metadata.Code),
		Name: item.Metadata.Name, Version: item.Metadata.Version, Description: item.Metadata.Description,
		Authors: authors, DocsURL: item.Metadata.Docs, Protocol: protocol.Compatibility{Range: item.Sparq.Protocol},
		Entries:      append([]plugin.EntryManifest(nil), item.frontend.Entries...),
		Frontend:     cloneFrontend(item.frontend.Frontend),
		Capabilities: item.frontend.Capabilities,
	}, nil
}

func cloneFrontend(frontend *plugin.FrontendManifest) *plugin.FrontendManifest {
	if frontend == nil {
		return nil
	}
	value := *frontend
	if frontend.Artifact != nil {
		artifact := *frontend.Artifact
		artifact.Styles = append([]string(nil), frontend.Artifact.Styles...)
		artifact.Files = cloneStringMap(frontend.Artifact.Files)
		artifact.Icons = cloneStringMap(frontend.Artifact.Icons)
		value.Artifact = &artifact
	}
	return &value
}

func require(issues *[]Issue, path string, value string) {
	if strings.TrimSpace(value) == "" {
		*issues = append(*issues, Issue{Path: path, Message: "不能为空"})
	}
}

func requireEqual(issues *[]Issue, path string, value string, expected string) {
	require(issues, path, value)
	if strings.TrimSpace(value) != "" && value != expected {
		*issues = append(*issues, Issue{Path: path, Message: fmt.Sprintf("必须为 %q", expected)})
	}
}
