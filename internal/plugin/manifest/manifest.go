package manifest

import (
	"encoding/json/v2"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/zane-xin/sparq-protocol/plugin"
	"github.com/zane-xin/sparq-protocol/protocol"
)

const (
	DefaultFileName  = plugin.MetadataFile
	FrontendFileName = plugin.FrontendFile
)

var pluginCodePattern = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// Manifest 仅包含插件作者维护的包信息与前端声明，构建产物在发布时单独合入。
type Manifest struct {
	plugin.PackageMetadata
	frontend plugin.FrontendDeclaration
}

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
	item.frontend, err = plugin.ReadFrontend(os.DirFS(root))
	if err != nil {
		return Manifest{}, err
	}
	if !item.HasFrontend() && isRegularFile(filepath.Join(root, "frontend/src/frontend.ts")) {
		return Manifest{}, fmt.Errorf("存在前端入口，缺少 %s", FrontendFileName)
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

// ValidateBase 在执行插件代码前校验静态包信息，纯前端插件共用这些约束。
func ValidateBase(item Manifest) error {
	issues := []Issue{}
	require(&issues, "code", item.Code)
	require(&issues, "name", item.Name)
	require(&issues, "version", item.Version)
	require(&issues, "protocol.range", item.Protocol.Range)
	if item.Code != "" && !pluginCodePattern.MatchString(item.Code) {
		issues = append(issues, Issue{Path: "code", Message: "必须匹配 ^[a-z][a-z0-9-]*$"})
	}
	if item.Protocol.Range != "" {
		if err := protocol.ValidateRange(item.Protocol.Range); err != nil {
			issues = append(issues, Issue{Path: "protocol.range", Message: err.Error()})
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
	if filepath.Base(path) != DefaultFileName {
		return Manifest{}, fmt.Errorf("插件清单必须为 %s: %s", DefaultFileName, path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Manifest{}, err
	}
	var item Manifest
	if err := json.Unmarshal(data, &item.PackageMetadata, json.RejectUnknownMembers(true)); err != nil {
		return Manifest{}, fmt.Errorf("解析 JSON 插件清单失败: %w", err)
	}
	return item, nil
}

// ProtocolManifest 创建可独立合入前端产物的基础清单，避免构建覆盖作者声明。
func (item Manifest) ProtocolManifest() plugin.Manifest {
	base := item.BaseManifest(item.frontend)
	base.Entries = append([]plugin.EntryManifest(nil), base.Entries...)
	base.Frontend = cloneFrontend(base.Frontend)
	return base
}

func cloneFrontend(frontend *plugin.FrontendManifest) *plugin.FrontendManifest {
	if frontend == nil {
		return nil
	}
	value := *frontend
	if frontend.Artifact != nil {
		artifact := *frontend.Artifact
		artifact.Styles = append([]string(nil), frontend.Artifact.Styles...)
		artifact.Files = maps.Clone(frontend.Artifact.Files)
		artifact.Icons = maps.Clone(frontend.Artifact.Icons)
		value.Artifact = &artifact
	}
	return &value
}

func require(issues *[]Issue, path string, value string) {
	if strings.TrimSpace(value) == "" {
		*issues = append(*issues, Issue{Path: path, Message: "不能为空"})
	}
}
