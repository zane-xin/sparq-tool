package manifestcmd

import (
	"fmt"

	"github.com/spf13/cobra"
	"github.com/zane-xin/sparq-tool/internal/plugin/buildpipeline"
	"github.com/zane-xin/sparq-tool/internal/plugin/manifest"
)

// New 创建 manifest 命令。
func New() *cobra.Command {
	command := &cobra.Command{
		Use:   "manifest",
		Short: "管理插件清单",
	}
	command.AddCommand(newGenerateCommand())
	command.AddCommand(newValidateCommand())
	return command
}

func newGenerateCommand() *cobra.Command {
	var file string
	var check bool
	command := &cobra.Command{
		Use:   "generate [plugin.json]",
		Short: "由 Go 声明生成处理器与 Provider 绑定",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			path, err := resolveManifestPath(file, args)
			if err != nil {
				return err
			}
			hasGo, err := manifest.UsesManifestModule(path)
			if err != nil {
				return err
			}
			if hasGo && check {
				result, err := manifest.GenerateGo(manifest.GoGenerateOptions{ManifestPath: path})
				if err != nil {
					return err
				}
				if err := manifest.CheckGo(result); err != nil {
					return err
				}
				_, err = fmt.Fprintf(command.OutOrStdout(), "插件绑定检查通过: %s\n", path)
				return err
			}
			if _, err := buildpipeline.ResolveManifest(command.Context(), path); err != nil {
				return err
			}
			if !hasGo {
				_, err = fmt.Fprintf(command.OutOrStdout(), "纯前端清单有效: %s，完整发布清单由 plugin build 生成\n", path)
				return err
			}
			_, err = fmt.Fprintf(command.OutOrStdout(), "插件绑定与清单已更新: %s\n", path)
			return err
		},
	}
	command.Flags().StringVarP(&file, "file", "f", "", "插件清单文件路径")
	command.Flags().BoolVar(&check, "check", false, "只检查已有绑定与 Go 声明是否一致")
	return command
}

func newValidateCommand() *cobra.Command {
	var file string
	command := &cobra.Command{
		Use:   "validate [plugin.json]",
		Short: "校验插件清单",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			path, err := resolveManifestPath(file, args)
			if err != nil {
				return err
			}
			item, err := manifest.Load(path)
			if err != nil {
				return fmt.Errorf("校验插件清单 %s 失败: %w", path, err)
			}
			if item.HasFrontend() {
				hasGo, err := manifest.UsesManifestModule(path)
				if err != nil {
					return err
				}
				if !hasGo {
					if _, err := buildpipeline.ResolveManifest(command.Context(), path); err != nil {
						return err
					}
				}
			}
			_, err = fmt.Fprintf(command.OutOrStdout(), "插件清单有效: %s (%s %s)\n", path, item.Code, item.Version)
			return err
		},
	}
	command.Flags().StringVarP(&file, "file", "f", "", "插件清单文件路径")
	return command
}

func resolveManifestPath(file string, args []string) (string, error) {
	if file != "" && len(args) > 0 {
		return "", fmt.Errorf("不能同时通过位置参数和 --file 指定插件清单")
	}
	if file != "" {
		return file, nil
	}
	if len(args) > 0 {
		return args[0], nil
	}
	return manifest.DefaultFileName, nil
}
