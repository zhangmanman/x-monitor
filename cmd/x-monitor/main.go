package main

import (
	"os"

	"github.com/zhangman01/x-monitor/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr))
}
