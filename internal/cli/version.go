package cli

import (
	"fmt"
	"runtime"

	"github.com/spf13/cobra"
)

// modulePath is gitts' module path (kept here so version output and the
// ldflags -X target live next to each other).
const modulePath = "github.com/atif-1402/gitts"

// Version is the build version. Release builds overwrite it with
//
//	-ldflags "-X github.com/atif-1402/gitts/internal/cli.Version=v1.2.3"
//
// Local builds report "dev".
var Version = "dev"

// newVersionCmd builds `gitts version`.
func newVersionCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the gitts version",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if app.JSON {
				return printJSON(app.Out, map[string]string{
					"version": Version,
					"go":      runtime.Version(),
					"goos":    runtime.GOOS,
					"goarch":  runtime.GOARCH,
					"module":  modulePath,
				})
			}
			_, err := fmt.Fprintf(app.Out, "gitts %s\n", Version)
			return err
		},
	}
}
