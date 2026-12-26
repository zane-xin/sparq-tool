package scaffold

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"

	"github.com/zane-xin/sparq-tool/internal/plugin/localplugins"
	"github.com/zane-xin/sparq-tool/internal/plugin/manifest"
)

// FrontendAddOptions 描述向已有 Go 插件增加标准前端时的输入。
type FrontendAddOptions struct {
	Dir string
}

// AddFrontend 向已有 Go 插件增加独立前端脚手架。
// 已存在的前端声明会被拒绝，避免覆盖插件开发者的自定义实现。
func AddFrontend(options FrontendAddOptions) (string, error) {
	root, err := filepath.Abs(strings.TrimSpace(options.Dir))
	if err != nil {
		return "", fmt.Errorf("解析插件目录失败: %w", err)
	}
	root = filepath.Clean(root)
	info, err := os.Stat(root)
	if err != nil {
		return "", fmt.Errorf("读取插件目录 %s 失败: %w", root, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("插件路径不是目录: %s", root)
	}

	pluginManifest, err := manifest.Load(filepath.Join(root, manifest.DefaultFileName))
	if err != nil {
		return "", fmt.Errorf("读取插件清单失败: %w", err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		return "", fmt.Errorf("插件缺少 go.mod: %w", err)
	}
	relative, err := manifest.ResolveManifestDir(root)
	if err != nil {
		return "", err
	}
	if relative == "" {
		return "", fmt.Errorf("插件缺少 manifest/manifest.go: %s", root)
	}
	if err := ensureFrontendNotDeclared(filepath.Join(root, relative)); err != nil {
		return "", err
	}
	frontendDir := filepath.Join(root, "frontend")
	frontendExisted := false
	if info, statErr := os.Stat(frontendDir); statErr == nil {
		frontendExisted = true
		if !info.IsDir() {
			return "", fmt.Errorf("前端路径不是目录: %s", frontendDir)
		}
		notEmpty, readErr := directoryNotEmpty(frontendDir)
		if readErr != nil {
			return "", readErr
		}
		if notEmpty {
			return "", fmt.Errorf("前端目录非空，不会覆盖: %s", frontendDir)
		}
	} else if !os.IsNotExist(statErr) {
		return "", fmt.Errorf("检查前端目录失败: %w", statErr)
	}

	buildConfigPath := filepath.Join(root, "sparq.build.yaml")
	_, buildConfigErr := os.Stat(buildConfigPath)
	buildConfigExisted := buildConfigErr == nil
	if buildConfigErr != nil && !os.IsNotExist(buildConfigErr) {
		return "", fmt.Errorf("检查插件构建配置失败: %w", buildConfigErr)
	}

	originalGenerated, generatedErr := os.ReadFile(filepath.Join(root, manifest.DefaultGeneratedFileName))
	generatedExisted := generatedErr == nil
	if generatedErr != nil && !os.IsNotExist(generatedErr) {
		return "", fmt.Errorf("读取插件 Manifest 生成文件失败: %w", generatedErr)
	}

	rollback := func() {
		generatedPath := filepath.Join(root, manifest.DefaultGeneratedFileName)
		if generatedExisted {
			_ = os.WriteFile(generatedPath, originalGenerated, 0o644)
		} else {
			_ = os.Remove(generatedPath)
		}
		if frontendExisted {
			for relative := range map[string]struct{}{
				"manifest.json": {}, "package.json": {}, "tsconfig.json": {}, "vite.config.ts": {}, "README.md": {}, "index.html": {},
				filepath.Join("src", "App.vue"): {}, filepath.Join("src", "frontend.ts"): {},
				filepath.Join("src", "main.ts"): {}, filepath.Join("src", "bootstrap.ts"): {},
				filepath.Join("src", "style.scss"): {},
			} {
				_ = os.Remove(filepath.Join(frontendDir, relative))
			}
		} else {
			_ = os.RemoveAll(frontendDir)
		}
		if !buildConfigExisted {
			_ = os.Remove(buildConfigPath)
		}
	}

	mode, _ := localplugins.IndexedRuntime(root)
	if _, err := initFrontend(frontendOptions{name: pluginManifest.Metadata.Code, dir: frontendDir}); err != nil {
		rollback()
		return "", err
	}
	if !buildConfigExisted {
		if err := writeStaticFile(buildConfigPath, buildConfigTemplate); err != nil {
			rollback()
			return "", fmt.Errorf("写入插件构建配置失败: %w", err)
		}
	}
	generated, err := manifest.GenerateGo(manifest.GoGenerateOptions{ManifestPath: filepath.Join(root, manifest.DefaultFileName)})
	if err != nil {
		rollback()
		return "", fmt.Errorf("重新生成插件 Manifest 失败: %w", err)
	}
	if err := manifest.WriteGo(generated); err != nil {
		rollback()
		return "", fmt.Errorf("写入插件 Manifest 生成文件失败: %w", err)
	}
	if mode != "" {
		if err := localplugins.SaveIndex(root, mode); err != nil {
			rollback()
			return "", err
		}
	}
	return frontendDir, nil
}

// 前端入口由基础清单统一注入，已有 Go 自定义声明必须先手工迁移，避免 Compose 覆盖。
func ensureFrontendNotDeclared(dir string) error {
	packages, err := parser.ParseDir(token.NewFileSet(), dir, func(info os.FileInfo) bool { return !strings.HasSuffix(info.Name(), "_test.go") }, parser.SkipObjectResolution)
	if err != nil {
		return err
	}
	for _, pkg := range packages {
		for path, file := range pkg.Files {
			var field string
			ast.Inspect(file, func(n ast.Node) bool {
				if a, ok := n.(*ast.AssignStmt); ok {
					for _, lhs := range a.Lhs {
						if s, ok := lhs.(*ast.SelectorExpr); ok && (s.Sel.Name == "Frontend" || s.Sel.Name == "Entries" || s.Sel.Name == "Capabilities") {
							field = s.Sel.Name
						}
					}
				}
				return field == ""
			})
			if field != "" {
				return fmt.Errorf("%s 已包含前端声明 %s，请先迁入 frontend/manifest.json", path, field)
			}
		}
	}
	return nil
}
