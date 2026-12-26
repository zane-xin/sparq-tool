package plugincmd

import (
	"fmt"

	"github.com/spf13/cobra"
	"github.com/zane-xin/sparq-tool/internal/plugin/scaffold"
)

// MakeCommands 每个命令只创建本次要求的声明和处理器，重建绑定时保留业务实现。
func MakeCommands() []*cobra.Command {
	var commands []*cobra.Command
	for _, kind := range []string{"cap", "job", "schedule", "hook", "hook-listener", "event", "event-listener"} {
		options := scaffold.MakeOptions{Kind: kind}
		command := &cobra.Command{
			Use: "make:" + kind + " <Name>", Short: "创建插件 " + kind + " 声明与实现", Args: cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				options.Name = args[0]
				if err := scaffold.Make(options); err != nil {
					return err
				}
				_, err := fmt.Fprintf(cmd.OutOrStdout(), "已创建 %s %s 并更新注册绑定\n", options.Kind, options.Name)
				return err
			},
		}
		if kind == "schedule" {
			command.Flags().StringVar(&options.Expression, "expression", "@daily", "计划表达式")
			command.Flags().StringVar(&options.Job, "job", "", "投递本插件无参数任务的局部名称")
		}
		if kind == "hook-listener" || kind == "event-listener" {
			command.Flags().StringVar(&options.Target, "target", "", "目标名称，例如 shop:order.paid。省略时使用本插件唯一的同类定义")
			command.Flags().StringVar(&options.Contract, "contract", "", "跨插件精确监听时指定目标公开 contract 包导入路径")
		}
		commands = append(commands, command)
	}
	return commands
}
