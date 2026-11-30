package cli

import (
	"fmt"
	"io"

	"github.com/zhangman01/x-monitor/internal/version"
)

// Run dispatches a subcommand and returns a process exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stdout)
		return 0
	}
	switch args[0] {
	case "version", "--version", "-v":
		fmt.Fprintln(stdout, version.Short())
		return 0
	case "help", "--help", "-h":
		usage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "unknown command: %s\n\n", args[0])
		usage(stderr)
		return 1
	}
}

func usage(w io.Writer) {
	fmt.Fprint(w, `x-monitor — push new X posts to WeCom / Feishu / any webhook

Usage:
  x-monitor <command> [args]

Commands:
  add <screen_name>        Add an account to monitor
  remove <screen_name>     Stop monitoring an account
  list                     List monitored accounts and channels
  webhook <kind> <url>     Configure a channel (wecom|feishu|generic)
  test                     Send a test message to configured channels
  once                     Run one polling cycle and exit
  run                      Poll continuously (used by brew services)
  health                   Check data source and each account
  version                  Print version
`)
}
