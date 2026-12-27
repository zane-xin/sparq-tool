package plugincmd

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/zane-xin/sparq-tool/internal/remote/host"
)

// 官网签发的命令已指定目标宿主，不从本机配置补充宿主地址或管理员凭证。
func newInstallCommand() *cobra.Command {
	var hostURL, token string
	command := &cobra.Command{
		Use:   "install <code>",
		Short: "向指定宿主提交官网签发的插件安装令牌",
		Args:  cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			client := host.NewClient(&http.Client{Timeout: 15 * time.Minute})
			operation, err := client.InstallPluginToken(command.Context(), strings.TrimSpace(hostURL), strings.TrimSpace(args[0]), strings.TrimSpace(token))
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(command.OutOrStdout(), "插件 %s 安装成功，操作 ID %s\n", operation.Code, operation.ID)
			return err
		},
	}
	command.Flags().StringVar(&hostURL, "host-url", "", "官网签发安装命令时指定的宿主地址")
	command.Flags().StringVar(&token, "install-token", "", "官网签发的一次性插件安装令牌")
	for _, name := range []string{"host-url", "install-token"} {
		if err := command.MarkFlagRequired(name); err != nil {
			panic(err)
		}
	}
	return command
}
