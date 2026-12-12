package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/zhangmanman/x-monitor/internal/config"
	"github.com/zhangmanman/x-monitor/internal/lockfile"
	"github.com/zhangmanman/x-monitor/internal/notify"
	"github.com/zhangmanman/x-monitor/internal/poller"
	"github.com/zhangmanman/x-monitor/internal/source"
	"github.com/zhangmanman/x-monitor/internal/state"
	"github.com/zhangmanman/x-monitor/internal/version"
)

// Exit codes.
const (
	exitOK       = 0
	exitError    = 1
	exitNotReady = 2 // config missing or unusable
)

// sourceFactory is swappable in tests.
var sourceFactory = func(baseURL string) source.Source { return source.NewFxSource(baseURL) }

// Run dispatches a subcommand and returns a process exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stdout)
		return exitOK
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "version", "--version", "-v":
		fmt.Fprintln(stdout, version.Short())
		return exitOK
	case "help", "--help", "-h":
		usage(stdout)
		return exitOK
	case "add":
		return cmdAdd(rest, stdout, stderr)
	case "remove", "rm":
		return cmdRemove(rest, stdout, stderr)
	case "list", "ls":
		return cmdList(stdout, stderr)
	case "webhook":
		return cmdWebhook(rest, stdout, stderr)
	case "test":
		return cmdTest(rest, stdout, stderr)
	case "once":
		return cmdOnce(stdout, stderr)
	case "run":
		return cmdRun(stdout, stderr)
	case "health":
		return cmdHealth(stdout, stderr)
	default:
		fmt.Fprintf(stderr, "unknown command: %s\n\n", cmd)
		usage(stderr)
		return exitError
	}
}

func usage(w io.Writer) {
	fmt.Fprint(w, `x-monitor — push new X posts to WeCom / Feishu / any webhook

Usage:
  x-monitor <command> [args]

Commands:
  add <screen_name>            Add an account to monitor
  remove <screen_name>         Stop monitoring an account
  list                         List monitored accounts and channels
  webhook <kind> <url>         Configure a channel (wecom|feishu|generic)
  test [--channel <name>]      Send a test message to configured channels
  once                         Run one polling cycle and exit
  run                          Poll continuously (used by brew services)
  health                       Check the data source and each account
  version                      Print version
`)
}

// hint prints the three commands a fresh install needs.
func hint(w io.Writer) {
	fmt.Fprint(w, `Not configured yet. Three commands and you're done:

  x-monitor webhook wecom "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=..."
  x-monitor add elonmusk
  x-monitor run
`)
}

func cmdAdd(args []string, stdout, stderr io.Writer) int {
	if len(args) < 1 || strings.HasPrefix(args[0], "-") {
		fmt.Fprintln(stderr, "usage: x-monitor add <screen_name> [--name \"Display Name\"] [--replies] [--retweets]")
		return exitError
	}
	name := ""
	includeReplies, includeRetweets := false, false
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--name":
			if i+1 < len(args) {
				name = args[i+1]
				i++
			}
		case "--replies":
			includeReplies = true
		case "--retweets":
			includeRetweets = true
		}
	}
	cfg, err := loadConfig()
	if err != nil {
		fmt.Fprintf(stderr, "load config: %v\n", err)
		return exitError
	}
	if err := cfg.AddFeed(config.Feed{
		ScreenName:      args[0],
		Name:            name,
		IncludeReplies:  includeReplies,
		IncludeRetweets: includeRetweets,
	}); err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return exitError
	}
	if err := cfg.Save(config.Path()); err != nil {
		fmt.Fprintf(stderr, "save config: %v\n", err)
		return exitError
	}
	fmt.Fprintf(stdout, "monitoring @%s\n", strings.ToLower(strings.TrimPrefix(args[0], "@")))
	return exitOK
}

func cmdRemove(args []string, stdout, stderr io.Writer) int {
	if len(args) < 1 {
		fmt.Fprintln(stderr, "usage: x-monitor remove <screen_name>")
		return exitError
	}
	cfg, err := loadConfig()
	if err != nil {
		fmt.Fprintf(stderr, "load config: %v\n", err)
		return exitError
	}
	if !cfg.RemoveFeed(args[0]) {
		fmt.Fprintf(stderr, "@%s is not being monitored\n", args[0])
		return exitError
	}
	if err := cfg.Save(config.Path()); err != nil {
		fmt.Fprintf(stderr, "save config: %v\n", err)
		return exitError
	}
	fmt.Fprintf(stdout, "removed @%s\n", strings.ToLower(strings.TrimPrefix(args[0], "@")))
	return exitOK
}

func cmdList(stdout, stderr io.Writer) int {
	cfg, err := loadConfig()
	if err != nil {
		fmt.Fprintf(stderr, "load config: %v\n", err)
		return exitError
	}
	if len(cfg.Feeds) == 0 {
		fmt.Fprintln(stdout, "accounts: (none)")
	} else {
		fmt.Fprintln(stdout, "accounts:")
		for _, f := range cfg.Feeds {
			label := f.ScreenName
			if f.Name != "" {
				label = fmt.Sprintf("%s (%s)", f.ScreenName, f.Name)
			}
			flags := []string{}
			if f.IncludeRetweets {
				flags = append(flags, "retweets")
			}
			if f.IncludeReplies {
				flags = append(flags, "replies")
			}
			if len(flags) > 0 {
				label += " [" + strings.Join(flags, ",") + "]"
			}
			fmt.Fprintf(stdout, "  @%s\n", label)
		}
	}
	fmt.Fprintln(stdout, "channels:")
	fmt.Fprintf(stdout, "  wecom   %s\n", mask(cfg.Notify.WecomWebhook))
	fmt.Fprintf(stdout, "  feishu  %s\n", mask(cfg.Notify.FeishuWebhook))
	fmt.Fprintf(stdout, "  generic %s\n", mask(cfg.Notify.GenericWebhook))
	return exitOK
}

// mask shows only the last 6 characters of a webhook URL.
func mask(url string) string {
	if url == "" {
		return "(not set)"
	}
	if len(url) <= 6 {
		return "…" + url
	}
	return "…" + url[len(url)-6:]
}

func cmdWebhook(args []string, stdout, stderr io.Writer) int {
	if len(args) < 2 {
		fmt.Fprintln(stderr, "usage: x-monitor webhook <wecom|feishu|generic> <url>")
		return exitError
	}
	cfg, err := loadConfig()
	if err != nil {
		fmt.Fprintf(stderr, "load config: %v\n", err)
		return exitError
	}
	if err := cfg.SetWebhook(args[0], args[1]); err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return exitError
	}
	if err := cfg.Save(config.Path()); err != nil {
		fmt.Fprintf(stderr, "save config: %v\n", err)
		return exitError
	}
	fmt.Fprintf(stdout, "%s channel configured\n", args[0])
	return exitOK
}

func cmdTest(args []string, stdout, stderr io.Writer) int {
	channel := ""
	for i := 0; i < len(args); i++ {
		if args[i] == "--channel" && i+1 < len(args) {
			channel = args[i+1]
			i++
		}
	}
	cfg, err := loadConfig()
	if err != nil {
		fmt.Fprintf(stderr, "load config: %v\n", err)
		return exitError
	}
	if !cfg.Notify.Configured() {
		fmt.Fprintln(stderr, "no channel configured")
		fmt.Fprintln(stderr, "run: x-monitor webhook wecom|feishu|generic <url>")
		return exitNotReady
	}
	ns := notify.Build(cfg.Notify)
	if channel != "" {
		ns = filterNotifiers(ns, channel)
		if len(ns) == 0 {
			fmt.Fprintf(stderr, "channel %q is not configured\n", channel)
			return exitError
		}
	}
	msg := notify.Message{
		Account:   "x-monitor",
		Text:      "Test message — if you can read this, delivery works.",
		CreatedAt: time.Now(),
	}
	ok, errs := notify.SendAll(context.Background(), ns, msg)
	for name, e := range errs {
		fmt.Fprintf(stderr, "%s: %v\n", name, e)
	}
	if !ok {
		fmt.Fprintln(stderr, "test failed on every channel")
		return exitError
	}
	fmt.Fprintln(stdout, "test message sent")
	if len(errs) > 0 {
		// Some channel failed: the user must not believe all channels work.
		fmt.Fprintf(stderr, "%d channel(s) failed\n", len(errs))
		return exitError
	}
	return exitOK
}

func filterNotifiers(ns []notify.Notifier, name string) []notify.Notifier {
	var out []notify.Notifier
	for _, n := range ns {
		if n.Name() == name {
			out = append(out, n)
		}
	}
	return out
}

// feedDelay spaces accounts in a real run; tests set it to zero.
var feedDelay = poller.DefaultFeedDelay

// buildPoller assembles a poller from config, wiring state and channels.
func buildPoller(cfg *config.Config, st *state.Store) *poller.Poller {
	return &poller.Poller{
		Cfg:       cfg,
		Src:       sourceFactory(cfg.Source.BaseURL),
		State:     st,
		StatePath: state.Path(),
		Notifiers: notify.Build(cfg.Notify),
		FeedDelay: feedDelay,
	}
}

func prepare(stderr io.Writer) (*config.Config, *state.Store, int) {
	cfg, err := loadConfig()
	if err != nil {
		fmt.Fprintf(stderr, "load config: %v\n", err)
		return nil, nil, exitNotReady
	}
	if err := cfg.Validate(); err != nil {
		fmt.Fprintf(stderr, "%v\n\n", err)
		hint(stderr)
		return nil, nil, exitNotReady
	}
	st, err := state.Load(state.Path())
	if err != nil {
		fmt.Fprintf(stderr, "state: %v (starting fresh)\n", err)
	}
	return cfg, st, exitOK
}

func cmdOnce(stdout, stderr io.Writer) int {
	cfg, st, code := prepare(stderr)
	if cfg == nil {
		return code
	}
	lock, ok := takeLock(stderr)
	if !ok {
		return exitError
	}
	defer lock.Release()
	p := buildPoller(cfg, st)
	stats, err := p.RunOnce(context.Background())
	if err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return exitError
	}
	fmt.Fprintf(stdout, "pushed %d, failed %d, skipped %d, first-run feeds %d\n",
		stats.Pushed, stats.Failed, stats.Skipped, stats.Firsts)
	if stats.FetchFailed > 0 && stats.FetchFailed == len(cfg.Feeds) {
		// Every account failed to fetch: a cron job must not read this as success.
		fmt.Fprintln(stderr, "every account failed to fetch this cycle")
		return exitError
	}
	return exitOK
}

func cmdRun(stdout, stderr io.Writer) int {
	cfg, st, code := prepare(stderr)
	if cfg == nil {
		return code
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	fmt.Fprintf(stdout, "x-monitor %s running, interval %ds\n", version.Short(), cfg.IntervalSeconds)
	return loop(ctx, cfg, st, stdout, stderr)
}

// loop polls until ctx is cancelled. It reloads the config every cycle so
// `x-monitor add` / `webhook` take effect without restarting the service; a
// broken config on disk keeps the last good one in memory.
func loop(ctx context.Context, cfg *config.Config, st *state.Store, stdout, stderr io.Writer) int {
	lock, ok := takeLock(stderr)
	if !ok {
		return exitError
	}
	defer lock.Release()
	for {
		cfg = reloadConfig(cfg, stderr)
		if err := cfg.Validate(); err != nil {
			fmt.Fprintf(stdout, "[%s] idle: %v\n", time.Now().Format("15:04:05"), err)
		} else {
			p := buildPoller(cfg, st)
			stats, err := p.RunOnce(ctx)
			if err != nil {
				fmt.Fprintf(stderr, "cycle error: %v\n", err)
			} else {
				fmt.Fprintf(stdout, "[%s] pushed %d, failed %d, skipped %d\n",
					time.Now().Format("15:04:05"), stats.Pushed, stats.Failed, stats.Skipped)
			}
		}
		select {
		case <-ctx.Done():
			fmt.Fprintln(stdout, "stopped")
			return exitOK
		case <-time.After(time.Duration(cfg.IntervalSeconds) * time.Second):
		}
	}
}

// reloadConfig returns the config on disk when it parses, otherwise the
// previous one. A valid config that became empty is adopted — `remove` the
// last account must stop polling, not keep the stale one alive.
func reloadConfig(prev *config.Config, stderr io.Writer) *config.Config {
	next, err := loadConfig()
	if err != nil {
		fmt.Fprintf(stderr, "config reload failed, keeping previous: %v\n", err)
		return prev
	}
	if err := next.Validate(); err != nil {
		fmt.Fprintf(stderr, "config note: %v (idling until configured)\n", err)
	}
	return next
}

func cmdHealth(stdout, stderr io.Writer) int {
	cfg, err := loadConfig()
	if err != nil {
		fmt.Fprintf(stderr, "load config: %v\n", err)
		return exitError
	}
	fmt.Fprintf(stdout, "source  %s\n", cfg.Source.BaseURL)
	if len(cfg.Feeds) == 0 {
		fmt.Fprintln(stdout, "  no accounts configured")
	}
	src := sourceFactory(cfg.Source.BaseURL)
	fail := false
	for _, f := range cfg.Feeds {
		tweets, err := src.Fetch(context.Background(), f.ScreenName, 1)
		if err != nil {
			fmt.Fprintf(stdout, "  @%-16s FAIL  %v\n", f.ScreenName, err)
			fail = true
			continue
		}
		if len(tweets) == 0 {
			fmt.Fprintf(stdout, "  @%-16s WARN  0 posts (account empty or private)\n", f.ScreenName)
			continue
		}
		fmt.Fprintf(stdout, "  @%-16s ok    %d posts\n", f.ScreenName, len(tweets))
	}
	if !cfg.Notify.Configured() {
		fmt.Fprintln(stdout, "channels (none configured)")
	} else {
		fmt.Fprintln(stdout, "channels")
		if cfg.Notify.WecomWebhook != "" {
			fmt.Fprintf(stdout, "  wecom   %s\n", mask(cfg.Notify.WecomWebhook))
		}
		if cfg.Notify.FeishuWebhook != "" {
			fmt.Fprintf(stdout, "  feishu  %s\n", mask(cfg.Notify.FeishuWebhook))
		}
		if cfg.Notify.GenericWebhook != "" {
			fmt.Fprintf(stdout, "  generic %s\n", mask(cfg.Notify.GenericWebhook))
		}
	}
	if fail {
		return exitError
	}
	return exitOK
}

func loadConfig() (*config.Config, error) {
	return config.Load(config.Path())
}

// takeLock prevents two processes (brew services' `run` plus a cron `once`)
// from reading the same state slice and double-pushing.
func takeLock(stderr io.Writer) (*lockfile.Lock, bool) {
	lock, err := lockfile.Acquire(filepath.Join(state.Dir(), "lock"))
	if err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return nil, false
	}
	return lock, true
}
