package sourcepack

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"

	pluginmanifest "github.com/zane-xin/sparq-tool/internal/plugin/manifest"
)

// ReadVersion 读取并校验主题双清单中的当前版本。
func ReadVersion(sourceDir string) (string, error) {
	root, err := filepath.Abs(defaultValue(sourceDir, "."))
	if err != nil {
		return "", fmt.Errorf("解析主题目录失败: %w", err)
	}
	source, _, err := loadManifests(root)
	if err != nil {
		return "", err
	}
	return source.Metadata.Version, nil
}

// UpdateVersion 同时更新 template.json 和 theme.json，任一写入失败时恢复原文件。
func UpdateVersion(sourceDir, target string) error {
	root, err := filepath.Abs(defaultValue(sourceDir, "."))
	if err != nil {
		return fmt.Errorf("解析主题目录失败: %w", err)
	}
	if _, err := pluginmanifest.ParseVersion(target); err != nil {
		return err
	}
	source, runtime, err := loadManifests(root)
	if err != nil {
		return err
	}
	templatePath := filepath.Join(root, "template.json")
	themePath := filepath.Join(root, "theme.json")
	source.Metadata.Version = target
	runtime.Version = target
	templateBody, templateMode, err := encodeManifest(templatePath, source)
	if err != nil {
		return err
	}
	themeBody, themeMode, err := encodeManifest(themePath, runtime)
	if err != nil {
		return err
	}
	originalTemplate, err := os.ReadFile(templatePath)
	if err != nil {
		return fmt.Errorf("读取 template.json 失败: %w", err)
	}
	originalTheme, err := os.ReadFile(themePath)
	if err != nil {
		return fmt.Errorf("读取 theme.json 失败: %w", err)
	}
	if err := writeManifestAtomic(templatePath, templateBody, templateMode); err != nil {
		return fmt.Errorf("更新 template.json 版本失败: %w", err)
	}
	if err := writeManifestAtomic(themePath, themeBody, themeMode); err != nil {
		restoreErr := writeManifestAtomic(templatePath, originalTemplate, templateMode)
		if restoreErr != nil {
			return fmt.Errorf("更新 theme.json 版本失败: %w；恢复 template.json 失败: %v", err, restoreErr)
		}
		return fmt.Errorf("更新 theme.json 版本失败: %w", err)
	}
	if _, _, err := loadManifests(root); err != nil {
		_ = writeManifestAtomic(templatePath, originalTemplate, templateMode)
		_ = writeManifestAtomic(themePath, originalTheme, themeMode)
		return fmt.Errorf("更新主题版本后双清单校验失败: %w", err)
	}
	return nil
}

func encodeManifest(path string, manifest any) ([]byte, os.FileMode, error) {
	body, err := json.Marshal(manifest, jsontext.WithIndent("    "), json.Deterministic(true))
	if err != nil {
		return nil, 0, fmt.Errorf("编码 %s 失败: %w", filepath.Base(path), err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, 0, err
	}
	return append(body, '\n'), info.Mode().Perm(), nil
}

func writeManifestAtomic(path string, body []byte, mode os.FileMode) error {
	temporary, err := os.CreateTemp(filepath.Dir(path), ".theme-version-*.tmp")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err := temporary.Chmod(mode); err != nil {
		_ = temporary.Close()
		return err
	}
	if _, err := temporary.Write(body); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(temporaryPath, path)
}
