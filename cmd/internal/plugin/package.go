package plugincmd

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/spf13/cobra"
	protocolplugin "github.com/zane-xin/sparq-protocol/plugin"
	"github.com/zane-xin/sparq-tool/internal/plugin/buildpipeline"
	"github.com/zane-xin/sparq-tool/internal/plugin/manifest"
	"github.com/zane-xin/sparq-tool/internal/release/packager"
)

func newPackageCommand() *cobra.Command {
	var dir string
	var output string
	var manifestJSON string
	command := &cobra.Command{
		Use:   "package [path]",
		Short: "将已构建产物生成本地插件包",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			if len(args) > 0 {
				dir = args[0]
			}
			result, err := packagePlugin(command.Context(), pluginPackageOptions{Dir: dir, Output: output, ManifestJSON: manifestJSON})
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(command.OutOrStdout(), "插件包已生成: %s\n包内校验清单: %s\n", result.ArchivePath, result.ChecksumPath)
			return err
		},
	}
	command.Flags().StringVar(&dir, "dir", ".", "插件项目目录")
	command.Flags().StringVar(&output, "output", "release", "插件包输出目录")
	command.Flags().StringVar(&manifestJSON, "manifest-json", "", "使用已经构建并校验的完整协议 Manifest JSON")
	return command
}

type pluginPackageOptions struct {
	Dir          string
	Output       string
	ManifestJSON string
	DeliveryKind string
	Runtime      string
	TargetOS     string
	TargetArch   string
	BackendPath  string
	FrontendPath string
	FrontendOnly bool
}

type pluginPackageResult struct {
	ArchivePath  string
	ChecksumPath string
	Kind         string
	Runtime      string
	TargetOS     string
	TargetArch   string
}

func packagePlugin(ctx context.Context, options pluginPackageOptions) (pluginPackageResult, error) {
	dir := commandDefault(strings.TrimSpace(options.Dir), ".")
	output := commandDefault(strings.TrimSpace(options.Output), "release")
	root, err := filepath.Abs(dir)
	if err != nil {
		return pluginPackageResult{}, fmt.Errorf("解析插件目录失败: %w", err)
	}
	item, err := manifest.Load(filepath.Join(root, manifest.DefaultFileName))
	if err != nil {
		return pluginPackageResult{}, err
	}
	manifestJSON, err := packageManifestJSON(ctx, item, root, options)
	if err != nil {
		return pluginPackageResult{}, err
	}
	if item.HasFrontend() && !regularFile(filepath.Join(root, "go.mod")) {
		options.DeliveryKind = packager.DeliveryKindFrontendBundle
		options.FrontendOnly = true
		if options.FrontendPath == "" {
			options.FrontendPath = filepath.Join(root, "frontend", "dist")
		}
	}
	result, err := packager.PackagePlugin(packager.PluginPackageOptions{
		SourceDir:       root,
		OutputDir:       filepath.Join(root, output),
		Code:            item.Code,
		Name:            item.Name,
		Version:         item.Version,
		ProtocolRange:   item.Protocol.Range,
		ManifestJSON:    manifestJSON,
		ReferencedFiles: item.ReferencedFiles(),
		DeliveryKind:    options.DeliveryKind,
		Runtime:         options.Runtime,
		TargetOS:        options.TargetOS,
		TargetArch:      options.TargetArch,
		BackendPath:     options.BackendPath,
		FrontendPath:    options.FrontendPath,
		FrontendOnly:    options.FrontendOnly,
	})
	if err != nil {
		return pluginPackageResult{}, err
	}
	return pluginPackageResult{
		ArchivePath: result.ArchivePath, ChecksumPath: result.ChecksumPath,
		Kind: options.DeliveryKind, Runtime: options.Runtime,
		TargetOS: options.TargetOS, TargetArch: options.TargetArch,
	}, nil
}

func packageManifestJSON(ctx context.Context, item manifest.Manifest, root string, options pluginPackageOptions) ([]byte, error) {
	source := strings.TrimSpace(options.ManifestJSON)
	if source == "" {
		source = filepath.Join(root, "release", "manifest.json")
	}
	if !regularFile(source) {
		return nil, fmt.Errorf("插件缺少 %s，请先运行 plugin build --target all", source)
	}
	payload, err := os.ReadFile(source)
	if err != nil {
		return nil, fmt.Errorf("读取完整插件协议清单失败: %w", err)
	}
	var value protocolplugin.Manifest
	if err := json.Unmarshal(payload, &value, json.RejectUnknownMembers(true)); err != nil {
		return nil, fmt.Errorf("解析完整插件协议清单失败: %w", err)
	}
	if err := protocolplugin.ValidateManifest(value); err != nil {
		return nil, fmt.Errorf("校验完整插件协议清单失败: %w", err)
	}
	if string(value.Code) != item.Code || value.Version != item.Version || value.Protocol.Range != item.Protocol.Range {
		return nil, fmt.Errorf("完整插件协议清单身份不一致: 得到 %s@%s，主清单要求 %s@%s", value.Code, value.Version, item.Code, item.Version)
	}
	if options.FrontendOnly && value.Runtime != "" {
		return nil, fmt.Errorf("插件 %s 声明了后端，不允许按纯前端包交付", value.Code)
	}
	backend, frontend := options.BackendPath, options.FrontendPath
	if backend == "" && value.Runtime != "" {
		name := string(value.Code)
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		for _, dir := range []string{"release/bin", "bin"} {
			if path := filepath.Join(root, dir, name); regularFile(path) {
				backend = path
				break
			}
		}
	}
	// 发布矩阵只交付本次构建结果，不能从旧的默认目录补出一个前端。
	if frontend == "" && options.DeliveryKind != packager.DeliveryKindManagedRemote {
		if path := filepath.Join(root, "frontend", "dist"); isPackageDirectory(path) {
			frontend = path
		}
	}
	if err := buildpipeline.VerifyBuild(ctx, root, payload, value, backend, frontend); err != nil {
		return nil, err
	}
	result, err := json.Marshal(value, jsontext.WithIndentPrefix(""), jsontext.WithIndent("  "), json.Deterministic(true))
	if err != nil {
		return nil, fmt.Errorf("编码完整插件协议清单失败: %w", err)
	}
	return result, nil
}

func regularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func commandDefault(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func isPackageDirectory(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
