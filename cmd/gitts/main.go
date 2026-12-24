// Command gitts is a fast, good-looking GitHub notification daemon, CLI and TUI.
package main

import (
	"os"

	"github.com/atif-1402/gitts/internal/cli"
)

func main() {
	os.Exit(cli.Execute(os.Args[1:]))
}
