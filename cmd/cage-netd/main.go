package main

import (
	"os"

	"github.com/wujun4code/cage-os-factory/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], true, os.Stdout, os.Stderr))
}
