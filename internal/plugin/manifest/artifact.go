package manifest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/zane-xin/sparq-protocol/plugin"
)

// MergeFrontendArtifacts 在发布前检查入口及样式与本次前端构建的文件摘要一致。
func MergeFrontendArtifacts(value *plugin.Manifest, manifestPath string) error {
	root := filepath.Dir(manifestPath)
	if err := value.LoadFrontendArtifacts(os.DirFS(root)); err != nil {
		return err
	}
	if value.Frontend == nil || value.Frontend.Artifact == nil {
		return nil
	}
	artifact := value.Frontend.Artifact
	artifactPath := filepath.Join(root, "frontend", "artifact.json")
	if strings.TrimSpace(artifact.Version) == "" || strings.TrimSpace(artifact.Entry) == "" || len(artifact.Files) == 0 {
		return fmt.Errorf("前端 artifact %s 缺少 version、entry 或 files", artifactPath)
	}
	if err := plugin.ValidateFrontendIcons(artifact.Icons, artifact.Files); err != nil {
		return fmt.Errorf("前端 artifact %s: %w", artifactPath, err)
	}
	entryDigest, ok := artifact.Files[artifact.Entry]
	if !ok || strings.TrimSpace(entryDigest) == "" {
		return fmt.Errorf("前端 artifact %s 未包含入口文件摘要 %s", artifactPath, artifact.Entry)
	}
	for _, style := range artifact.Styles {
		if filepath.Ext(style) != ".css" {
			return fmt.Errorf("前端 artifact %s 包含非 CSS 样式文件 %s", artifactPath, style)
		}
		if digest, exists := artifact.Files[style]; !exists || strings.TrimSpace(digest) == "" {
			return fmt.Errorf("前端 artifact %s 未包含样式文件摘要 %s", artifactPath, style)
		}
	}
	styles := make(map[string]bool, len(artifact.Styles))
	for _, style := range artifact.Styles {
		styles[style] = true
	}
	for file := range artifact.Files {
		if filepath.Ext(file) == ".css" && !styles[file] {
			return fmt.Errorf("前端 artifact %s 未声明 root 样式文件 %s", artifactPath, file)
		}
	}
	return nil
}
