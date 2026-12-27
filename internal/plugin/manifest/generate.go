package manifest

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	ManifestModuleDirName    = "manifest"
	appManifestModuleDirName = "app/manifest"
	ManifestComposeFuncName  = "Compose"
)

// GoGenerateOptions 指定绑定生成所用的声明和前端产物校验条件。
type GoGenerateOptions struct {
	ManifestPath             string
	RequireFrontendArtifacts bool
}

// GoGenerateResult 保存注册表及其 Provider 适配文件。手工装配的插件没有生成目标。
type GoGenerateResult struct {
	Output    string
	Content   []byte
	Providers []GoGenerateResult
}

// GenerateGo 只生成声明与处理器之间的静态绑定，根包 Manifest 入口由插件维护。
func GenerateGo(options GoGenerateOptions) (GoGenerateResult, error) {
	manifestPath := options.ManifestPath
	if manifestPath == "" {
		manifestPath = DefaultFileName
	}
	manifestPath, err := filepath.Abs(manifestPath)
	if err != nil {
		return GoGenerateResult{}, fmt.Errorf("解析插件清单路径: %w", err)
	}
	item, err := Load(manifestPath)
	if err != nil {
		return GoGenerateResult{}, err
	}
	protocolManifest := item.ProtocolManifest()
	if err := MergeFrontendArtifacts(&protocolManifest, manifestPath); err != nil {
		return GoGenerateResult{}, err
	}
	if options.RequireFrontendArtifacts && protocolManifest.Frontend != nil && protocolManifest.Frontend.Artifact == nil {
		return GoGenerateResult{}, fmt.Errorf("trusted frontend root 未找到 frontend/artifact.json，请先完成前端构建")
	}
	module, enabled, err := resolveManifestModule(filepath.Dir(manifestPath))
	if err != nil {
		return GoGenerateResult{}, err
	}
	if !enabled {
		return GoGenerateResult{}, fmt.Errorf("Go 插件缺少 manifest/Compose: %s", manifestPath)
	}
	registry, err := generateRegistry(filepath.Dir(manifestPath), strings.TrimSuffix(module, "/manifest"), item.Code)
	if err != nil {
		return GoGenerateResult{}, fmt.Errorf("生成插件 %s 的绑定失败: %w", item.Code, err)
	}
	if registry == nil {
		return GoGenerateResult{}, nil
	}
	return *registry, nil
}

// ResolveManifestDir 供清单生成和前端扩展共用，避免读写不同的清单。
func ResolveManifestDir(pluginDir string) (string, error) {
	selected := ""
	for _, relative := range []string{ManifestModuleDirName, appManifestModuleDirName} {
		dir := filepath.Join(pluginDir, filepath.FromSlash(relative))
		info, err := os.Stat(dir)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("检查插件 Manifest 模块 %s: %w", dir, err)
		}
		if !info.IsDir() {
			return "", fmt.Errorf("插件 Manifest 模块必须是目录: %s", dir)
		}
		if selected != "" {
			return "", fmt.Errorf("插件 %s 同时包含 manifest 和 app/manifest，请只保留一份清单", pluginDir)
		}
		selected = relative
	}
	if selected == appManifestModuleDirName {
		return "", fmt.Errorf("插件 %s 请将 app/manifest 移至 manifest/", pluginDir)
	}
	return selected, nil
}

func resolveManifestModule(pluginDir string) (string, bool, error) {
	relative, err := ResolveManifestDir(pluginDir)
	if err != nil || relative == "" {
		return "", false, err
	}
	if err := validateManifestComposeFunction(filepath.Join(pluginDir, filepath.FromSlash(relative))); err != nil {
		return "", false, err
	}
	modulePath, err := readGoModulePath(filepath.Join(pluginDir, "go.mod"))
	if err != nil {
		return "", false, err
	}
	return path.Join(modulePath, relative), true, nil
}

func isRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func validateManifestComposeFunction(manifestDir string) error {
	packages, err := parser.ParseDir(token.NewFileSet(), manifestDir, func(info os.FileInfo) bool {
		return !strings.HasSuffix(info.Name(), "_test.go")
	}, parser.SkipObjectResolution)
	if err != nil {
		return fmt.Errorf("解析插件 Manifest 模块 %s: %w", manifestDir, err)
	}
	for _, parsedPackage := range packages {
		for _, file := range parsedPackage.Files {
			for _, declaration := range file.Decls {
				function, ok := declaration.(*ast.FuncDecl)
				if !ok || function.Recv != nil || function.Name.Name != ManifestComposeFuncName {
					continue
				}
				if fieldCount(function.Type.Params) != 1 || fieldCount(function.Type.Results) != 2 {
					return fmt.Errorf("插件 Manifest 函数签名无效: %s.%s 必须接收一个参数并返回 Manifest 和 error", manifestDir, ManifestComposeFuncName)
				}
				return nil
			}
		}
	}
	return fmt.Errorf("插件 Manifest 模块缺少 %s 函数: %s", ManifestComposeFuncName, manifestDir)
}

func fieldCount(fields *ast.FieldList) int {
	if fields == nil {
		return 0
	}
	count := 0
	for _, field := range fields.List {
		if len(field.Names) == 0 {
			count++
		} else {
			count += len(field.Names)
		}
	}
	return count
}

func readGoModulePath(goModPath string) (string, error) {
	data, err := os.ReadFile(goModPath)
	if err != nil {
		return "", fmt.Errorf("读取插件 Go module %s: %w", goModPath, err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == "module" {
			return fields[1], nil
		}
	}
	return "", fmt.Errorf("插件 go.mod 缺少 module 声明: %s", goModPath)
}

// WriteGo 先核对全部写入目标归属。生成路径冲突或被手写文件占用时，所有已有文件均保持不变。
func WriteGo(result GoGenerateResult) error {
	if result.Output == "" {
		return nil
	}
	files := []GoGenerateResult{result}
	seen := map[string]bool{}
	var changed []GoGenerateResult
	for i := 0; i < len(files); i++ {
		file := files[i]
		files = append(files, file.Providers...)
		path := filepath.Clean(file.Output)
		if file.Output == "" || seen[path] {
			return fmt.Errorf("绑定生成路径为空或重复: %s", path)
		}
		seen[path] = true
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			changed = append(changed, file)
			continue
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("生成目标必须是普通文件: %s", path)
		}
		current, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !bytes.HasPrefix(current, []byte("// Code generated by sparq-tool manifest generate. DO NOT EDIT.")) {
			return fmt.Errorf("文件 %s 不属于 Tool，保留已有内容", path)
		}
		if !bytes.Equal(current, file.Content) {
			changed = append(changed, file)
		}
	}
	for _, file := range changed {
		if err := os.MkdirAll(filepath.Dir(file.Output), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(file.Output, file.Content, 0644); err != nil {
			return err
		}
	}
	return nil
}

// CheckGo 确认现有生成文件与 Manifest 主清单及其引用文件完全一致。
func CheckGo(result GoGenerateResult) error {
	for _, provider := range result.Providers {
		if err := CheckGo(provider); err != nil {
			return err
		}
	}
	if result.Output == "" {
		return nil
	}
	current, err := os.ReadFile(result.Output)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("插件绑定文件不存在: %s", result.Output)
		}
		return err
	}
	if !bytes.Equal(current, result.Content) {
		return fmt.Errorf("插件绑定文件已过期: %s，请运行 sparq-tool manifest generate", result.Output)
	}
	return nil
}
