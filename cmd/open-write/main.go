// Command open-write lets AI agents create, modify and remove file contents safely.
package main

import (
	"os"

	"github.com/spekGod/open-write/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdin, os.Stdout, os.Getwd))
}
