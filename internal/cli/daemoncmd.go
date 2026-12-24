package cli

import (
	"context"
	"os"

	"github.com/spf13/cobra"

	"github.com/atif-1402/gitts/internal/config"
	"github.com/atif-1402/gitts/internal/daemon"
)

func newDaemonCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "daemon",
		Short: "Run the notification daemon (poll GitHub, send desktop notifications)",
		Long: `Run the gitts daemon in the foreground. It polls GitHub on a
schedule, stores what it finds, and sends desktop notifications with
clickable actions. systemd runs this as a user service; you can also run
it directly to watch it work.`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			cfgPath := app.configPath()
			storePath := config.StorePath()
			if p := os.Getenv("GITTS_DB"); p != "" {
				storePath = p
			}
			return daemon.Run(context.Background(), daemon.Options{
				ConfigPath: cfgPath,
				StorePath:  storePath,
				SocketPath: os.Getenv("GITTS_SOCKET"),
				Log:        app.Log,
			})
		},
	}
	return cmd
}
