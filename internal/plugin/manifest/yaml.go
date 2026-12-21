package manifest

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
	"io"

	settingsprotocol "github.com/zane-xin/sparq-protocol/contracts/settings"
	"gopkg.in/yaml.v3"
)

// SettingsDeclarations 让 YAML 配置和模板共用协议字段，schema.data 保持为 JSON 载荷。
type SettingsDeclarations[T settingsprotocol.Contribution | settingsprotocol.TemplateContribution] []T

// UnmarshalYAML 在写入原始 JSON 载荷前固定对象键顺序，避免相同输入生成不同的清单摘要。
func (declarations *SettingsDeclarations[T]) UnmarshalYAML(node *yaml.Node) error {
	var items []map[string]any
	if err := node.Decode(&items); err != nil {
		return err
	}
	data, err := json.Marshal(items, json.Deterministic(true))
	if err != nil {
		return fmt.Errorf("编码第 %d 行配置声明: %w", node.Line, err)
	}
	if err := json.Unmarshal(data, declarations, json.RejectUnknownMembers(true)); err != nil {
		return fmt.Errorf("解析第 %d 行配置声明: %w", node.Line, err)
	}
	return nil
}

func parseYAML(data []byte) (Manifest, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	var item Manifest
	if err := decoder.Decode(&item); err != nil {
		return Manifest{}, fmt.Errorf("解析 YAML 插件清单失败: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return Manifest{}, fmt.Errorf("解析 YAML 插件清单失败: 只能包含一个文档")
		}
		return Manifest{}, fmt.Errorf("解析 YAML 插件清单失败: %w", err)
	}
	return item, nil
}
